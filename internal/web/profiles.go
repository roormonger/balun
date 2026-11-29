package web

import (
	"errors"
	"net/http"
	"strings"

	backend "balun/internal/backend/qbit"
	"balun/internal/config"
)

// profilesView is everything the Profiles page needs in one response.
type profilesView struct {
	Profiles       []config.Profile `json:"profiles"`
	Engine         config.Engine    `json:"engine"`
	DefaultProfile config.Profile   `json:"defaultProfile"`
	DefaultEngine  config.Engine    `json:"defaultEngine"`
	// Encoders is the catalogue of video encoders; Available lists the ones this ffmpeg has.
	Encoders  []config.Encoder `json:"encoders"`
	Available []string         `json:"availableEncoders"`
	// Categories are the real clients' own, so a profile's category is picked, never typed.
	Connected          bool     `json:"connected"`
	Categories         []string `json:"categories"`
	CategoriesError    string   `json:"categoriesError,omitempty"`
	SabConnected       bool     `json:"sabConnected"`
	SabCategories      []string `json:"sabCategories"`
	SabCategoriesError string   `json:"sabCategoriesError,omitempty"`
}

func (s *Server) buildProfiles(r *http.Request) profilesView {
	v := profilesView{
		Profiles:       s.cfg.Profiles(),
		Engine:         s.cfg.Engine(),
		DefaultProfile: config.DefaultProfile(),
		DefaultEngine:  config.DefaultEngine(),
		Encoders:       config.Encoders,
		Available:      append([]string{}, s.tools.Capabilities().Encoders...),
		Categories:     []string{},
		SabCategories:  []string{},
	}
	c, cancel := ctx(r)
	defer cancel()

	q := s.qbitCategories(c)
	if v.CategoriesError = q.problem("Connect qBittorrent in Settings to pick torrent categories."); v.CategoriesError == "" {
		v.Connected, v.Categories = true, q.Names
	}
	sb := s.sabCategories(c)
	if v.SabCategoriesError = sb.problem("Connect SABnzbd in Settings to pick usenet categories."); v.SabCategoriesError == "" {
		v.SabConnected, v.SabCategories = true, sb.Names
	}
	return v
}

func (s *Server) getProfiles(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.buildProfiles(r))
}

// categoryExists checks a category against the real qBittorrents' lists (one client having it is enough).
func (s *Server) categoryExists(r *http.Request, name string) error {
	c, cancel := ctx(r)
	defer cancel()
	l := s.qbitCategories(c)
	if msg := l.problem("connect qBittorrent first (in Settings) so the category can be chosen from its list"); msg != "" {
		return errors.New(strings.ToLower(msg[:1]) + msg[1:])
	}
	if !l.has(name) {
		return errors.New("the category “" + name + "” does not exist in qBittorrent")
	}
	return nil
}

// sabCategoryExists checks a category against the real SABnzbds' lists (one client having it is enough).
func (s *Server) sabCategoryExists(r *http.Request, name string) error {
	c, cancel := ctx(r)
	defer cancel()
	l := s.sabCategories(c)
	if msg := l.problem("connect SABnzbd first (in Settings) so the usenet category can be chosen from its list"); msg != "" {
		return errors.New(strings.ToLower(msg[:1]) + msg[1:])
	}
	if !l.has(name) {
		return errors.New("the usenet category “" + name + "” does not exist in SABnzbd (create it there first, under Config > Categories)")
	}
	return nil
}

func (s *Server) addProfile(w http.ResponseWriter, r *http.Request) {
	var p config.Profile
	if !readJSON(w, r, &p) {
		return
	}
	p.ID = ""
	s.storeProfile(w, r, p, config.Profile{})
}

func (s *Server) putProfile(w http.ResponseWriter, r *http.Request) {
	var p config.Profile
	if !readJSON(w, r, &p) {
		return
	}
	p.ID = r.PathValue("id")
	old, ok := s.cfg.Profile(p.ID)
	if !ok {
		writeErr(w, http.StatusNotFound, config.ErrNotFound.Error())
		return
	}
	s.storeProfile(w, r, p, old)
}

// storeProfile validates and saves a profile. A category is only checked against its
// client when it is new or changed (`old` holds the saved profile, empty for a new one),
// so other fields can still be edited while a client is unreachable.
func (s *Server) storeProfile(w http.ResponseWriter, r *http.Request, p, old config.Profile) {
	probe := p
	if err := probe.Validate(); err != nil { // friendly messages before anything else
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if probe.Category != "" && probe.Category != old.Category {
		if err := s.categoryExists(r, probe.Category); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	if probe.SabCategory != "" && probe.SabCategory != old.SabCategory {
		if err := s.sabCategoryExists(r, probe.SabCategory); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	if _, err := s.cfg.SaveProfile(p); err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, config.ErrNotFound) {
			status = http.StatusNotFound
		}
		writeErr(w, status, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.buildProfiles(r))
}

func (s *Server) deleteProfile(w http.ResponseWriter, r *http.Request) {
	if err := s.cfg.DeleteProfile(r.PathValue("id")); err != nil {
		status := http.StatusInternalServerError
		if errors.Is(err, config.ErrNotFound) {
			status = http.StatusNotFound
		}
		writeErr(w, status, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.buildProfiles(r))
}

func (s *Server) putEngine(w http.ResponseWriter, r *http.Request) {
	var e config.Engine
	if !readJSON(w, r, &e) {
		return
	}
	if err := s.cfg.SetEngine(e); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.manual.Kick() // a raised job limit lets waiting jobs start now
	writeJSON(w, http.StatusOK, s.buildProfiles(r))
}

// createCategory adds a category to every enabled qBittorrent (the connected apps may reach any
// of them, and a category is matched by name). It is not assigned to anything: the profile form
// picks it from the refreshed list. (SABnzbd categories are made in SABnzbd itself, like the
// connected apps require.)
func (s *Server) createCategory(w http.ResponseWriter, r *http.Request) {
	var f struct {
		Name string `json:"name"`
	}
	if !readJSON(w, r, &f) {
		return
	}
	f.Name = strings.TrimSpace(f.Name)
	if f.Name == "" || strings.ContainsAny(f.Name, "\r\n") {
		writeErr(w, http.StatusBadRequest, "enter a category name")
		return
	}
	all := s.prov.All()
	if len(all) == 0 {
		writeErr(w, http.StatusBadRequest, backend.ErrNotConfigured.Error())
		return
	}
	c, cancel := ctx(r)
	defer cancel()
	for _, nc := range all {
		if err := nc.Client.CreateCategory(c, f.Name, ""); err != nil {
			writeErr(w, http.StatusBadGateway, nc.Name+": "+err.Error())
			return
		}
	}
	writeJSON(w, http.StatusOK, s.buildProfiles(r))
}

// profileHealth adds one health row per profile with a torrent category, checking the category
// still exists in at least one of the qBittorrents.
func (s *Server) profileHealth(l categoryList, add func(ok bool, name, detail string)) {
	for _, p := range s.cfg.Profiles() {
		if p.Category == "" {
			continue
		}
		if l.has(p.Category) {
			add(true, "Profile “"+p.Name+"”", "category “"+p.Category+"” exists in qBittorrent")
		} else {
			add(false, "Profile “"+p.Name+"”", "category “"+p.Category+"” no longer exists in qBittorrent; edit the profile and pick another")
		}
	}
}

// sabProfileHealth is profileHealth for the usenet category of each profile.
func (s *Server) sabProfileHealth(l categoryList, add func(ok bool, name, detail string)) {
	for _, p := range s.cfg.Profiles() {
		if p.SabCategory == "" {
			continue
		}
		if l.has(p.SabCategory) {
			add(true, "Profile “"+p.Name+"” (usenet)", "category “"+p.SabCategory+"” exists in SABnzbd")
		} else {
			add(false, "Profile “"+p.Name+"” (usenet)", "category “"+p.SabCategory+"” no longer exists in SABnzbd; edit the profile and pick another")
		}
	}
}
