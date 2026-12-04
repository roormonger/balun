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
	// Problems says, for each profile that has any, what keeps it from being on: what is missing from
	// it, and the profiles that are on and watch the same category.
	Problems map[string][]string `json:"problems"`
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
		Problems:       map[string][]string{},
	}
	for _, p := range v.Profiles {
		if probs := s.cfg.ProfileProblems(p); len(probs) > 0 {
			v.Problems[p.ID] = probs
		}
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
	// A profile that watches categories has them checked against the clients when it becomes automatic
	// too, not only when a category changes.
	becomesAuto := probe.Mode == config.ModeAuto && old.Mode != config.ModeAuto
	if probe.Category != "" && (probe.Category != old.Category || becomesAuto) {
		if err := s.categoryExists(r, probe.Category); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	if probe.SabCategory != "" && (probe.SabCategory != old.SabCategory || becomesAuto) {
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

// setProfileEnabled turns a profile on or off. Turning one on checks everything that can be checked:
// that it is complete, that no profile that is on watches the same category, that its categories
// exist in the download clients, and that its output folder can be written to.
func (s *Server) setProfileEnabled(w http.ResponseWriter, r *http.Request) {
	var f struct {
		Enabled bool `json:"enabled"`
	}
	if !readJSON(w, r, &f) {
		return
	}
	id := r.PathValue("id")
	p, ok := s.cfg.Profile(id)
	if !ok {
		writeErr(w, http.StatusNotFound, config.ErrNotFound.Error())
		return
	}
	if f.Enabled && p.Disabled {
		if probs := s.cfg.ProfileProblems(p); len(probs) > 0 {
			writeErr(w, http.StatusBadRequest, (&config.NotReadyError{Name: p.Name, Problems: probs}).Error())
			return
		}
		if p.Category != "" {
			if err := s.categoryExists(r, p.Category); err != nil {
				writeErr(w, http.StatusBadRequest, "“"+p.Name+"” cannot be turned on: "+err.Error())
				return
			}
		}
		if p.SabCategory != "" {
			if err := s.sabCategoryExists(r, p.SabCategory); err != nil {
				writeErr(w, http.StatusBadRequest, "“"+p.Name+"” cannot be turned on: "+err.Error())
				return
			}
		}
		if d := s.dirCheck(p.Paths.OutputDir, true); !d.Exists || !d.IsDir || !d.Writable {
			msg := d.Error
			if msg == "" {
				msg = "it cannot be written to"
			}
			writeErr(w, http.StatusBadRequest, "“"+p.Name+"” cannot be turned on: the output folder "+p.Paths.OutputDir+" is not usable ("+msg+")")
			return
		}
	}
	if _, err := s.cfg.SetProfileEnabled(id, f.Enabled); err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, config.ErrNotFound) {
			status = http.StatusNotFound
		} else if !errors.As(err, new(*config.NotReadyError)) {
			status = http.StatusInternalServerError
		}
		writeErr(w, status, err.Error())
		return
	}
	s.manual.Kick()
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

// queueLimit is how many jobs run at once.
func (s *Server) getQueue(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]int{"limit": s.cfg.Engine().Queue.Concurrency})
}

func (s *Server) putQueue(w http.ResponseWriter, r *http.Request) {
	var f struct {
		Limit int `json:"limit"`
	}
	if !readJSON(w, r, &f) {
		return
	}
	e := s.cfg.Engine()
	e.Queue.Concurrency = f.Limit
	if err := s.cfg.SetEngine(e); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.manual.Kick() // a raised limit lets waiting jobs start now
	s.getQueue(w, r)
}

// The share of the progress bar the real download fills, as the connected apps see it.
func (s *Server) getProgress(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]float64{"downloadShare": s.cfg.Engine().Progress.DownloadShare})
}

func (s *Server) putProgress(w http.ResponseWriter, r *http.Request) {
	var f struct {
		DownloadShare float64 `json:"downloadShare"`
	}
	if !readJSON(w, r, &f) {
		return
	}
	e := s.cfg.Engine()
	e.Progress.DownloadShare = f.DownloadShare
	if err := s.cfg.SetEngine(e); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.getProgress(w, r)
}

// Whether only the downloads a connected app sent are processed.
func (s *Server) getScope(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]bool{"onlyArrDownloads": s.cfg.Engine().OnlyArrDownloads})
}

func (s *Server) putScope(w http.ResponseWriter, r *http.Request) {
	var f struct {
		OnlyArrDownloads bool `json:"onlyArrDownloads"`
	}
	if !readJSON(w, r, &f) {
		return
	}
	e := s.cfg.Engine()
	e.OnlyArrDownloads = f.OnlyArrDownloads
	if err := s.cfg.SetEngine(e); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.getScope(w, r)
}

// Whether transcoded files are deleted once they were imported.
func (s *Server) getCleanup(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]bool{"removeImported": s.cfg.Engine().RemoveImported})
}

func (s *Server) putCleanup(w http.ResponseWriter, r *http.Request) {
	var f struct {
		RemoveImported bool `json:"removeImported"`
	}
	if !readJSON(w, r, &f) {
		return
	}
	e := s.cfg.Engine()
	e.RemoveImported = f.RemoveImported
	if err := s.cfg.SetEngine(e); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.getCleanup(w, r)
}

func (s *Server) putEngine(w http.ResponseWriter, r *http.Request) {
	var e config.Engine
	if !readJSON(w, r, &e) {
		return
	}
	e.WorkDir = s.cfg.Engine().WorkDir                   // the working folder is set by WORK_DIR, not from the GUI
	e.OnlyArrDownloads = s.cfg.Engine().OnlyArrDownloads // it has its own card and endpoint
	e.RemoveImported = s.cfg.Engine().RemoveImported     // so does this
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
	for _, p := range s.cfg.ActiveProfiles() {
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
	for _, p := range s.cfg.ActiveProfiles() {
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
