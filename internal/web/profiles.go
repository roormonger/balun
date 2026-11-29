package web

import (
	"context"
	"errors"
	"net/http"
	"strings"

	backend "balun/internal/backend/qbit"
	sabbackend "balun/internal/backend/sab"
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

	if cl, err := s.prov.Client(); err != nil {
		v.CategoriesError = "Connect qBittorrent in Settings to pick torrent categories."
	} else if cats, err := cl.Categories(c); err != nil {
		v.CategoriesError = "Could not read the categories from qBittorrent: " + err.Error()
	} else {
		v.Connected, v.Categories = true, cats
	}

	if cl, err := s.sabProv.Client(); err != nil {
		v.SabCategoriesError = "Connect SABnzbd in Settings to pick usenet categories."
	} else if cats, err := cl.Categories(c); err != nil {
		v.SabCategoriesError = "Could not read the categories from SABnzbd: " + err.Error()
	} else {
		v.SabConnected, v.SabCategories = true, cats
	}
	return v
}

func (s *Server) getProfiles(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.buildProfiles(r))
}

// categoryExists checks a category against the real qBittorrent's list.
func (s *Server) categoryExists(r *http.Request, name string) error {
	cl, err := s.prov.Client()
	if err != nil {
		return errors.New("connect qBittorrent first (in Settings) so the category can be chosen from its list")
	}
	c, cancel := ctx(r)
	defer cancel()
	cats, err := cl.Categories(c)
	if err != nil {
		return errors.New("could not read the categories from qBittorrent: " + err.Error())
	}
	for _, n := range cats {
		if n == name {
			return nil
		}
	}
	return errors.New("the category “" + name + "” does not exist in qBittorrent")
}

// sabCategoryExists checks a category against the real SABnzbd's list.
func (s *Server) sabCategoryExists(r *http.Request, name string) error {
	cl, err := s.sabProv.Client()
	if err != nil {
		return errors.New("connect SABnzbd first (in Settings) so the usenet category can be chosen from its list")
	}
	c, cancel := ctx(r)
	defer cancel()
	cats, err := cl.Categories(c)
	if err != nil {
		return errors.New("could not read the categories from SABnzbd: " + err.Error())
	}
	for _, n := range cats {
		if n == name {
			return nil
		}
	}
	return errors.New("the usenet category “" + name + "” does not exist in SABnzbd (create it there first, under Config > Categories)")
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

// createCategory adds a category to the real qBittorrent. It is not assigned to anything:
// the profile form picks it from the refreshed list. (SABnzbd categories are made in
// SABnzbd itself, like the connected apps require.)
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
	cl, err := s.prov.Client()
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	c, cancel := ctx(r)
	defer cancel()
	if err := cl.CreateCategory(c, f.Name, ""); err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.buildProfiles(r))
}

// profileHealth adds one health row per profile with a torrent category, checking the
// category still exists in qBittorrent.
func (s *Server) profileHealth(cl *backend.Client, c context.Context, add func(ok bool, name, detail string)) {
	cats, err := cl.Categories(c)
	if err != nil {
		add(false, "qBittorrent categories", err.Error())
		return
	}
	have := map[string]bool{}
	for _, n := range cats {
		have[n] = true
	}
	for _, p := range s.cfg.Profiles() {
		if p.Category == "" {
			continue
		}
		if have[p.Category] {
			add(true, "Profile “"+p.Name+"”", "category “"+p.Category+"” exists in qBittorrent")
		} else {
			add(false, "Profile “"+p.Name+"”", "category “"+p.Category+"” no longer exists in qBittorrent; edit the profile and pick another")
		}
	}
}

// sabProfileHealth is profileHealth for the usenet category of each profile.
func (s *Server) sabProfileHealth(cl *sabbackend.Client, c context.Context, add func(ok bool, name, detail string)) {
	cats, err := cl.Categories(c)
	if err != nil {
		add(false, "SABnzbd categories", err.Error())
		return
	}
	have := map[string]bool{}
	for _, n := range cats {
		have[n] = true
	}
	for _, p := range s.cfg.Profiles() {
		if p.SabCategory == "" {
			continue
		}
		if have[p.SabCategory] {
			add(true, "Profile “"+p.Name+"” (usenet)", "category “"+p.SabCategory+"” exists in SABnzbd")
		} else {
			add(false, "Profile “"+p.Name+"” (usenet)", "category “"+p.SabCategory+"” no longer exists in SABnzbd; edit the profile and pick another")
		}
	}
}
