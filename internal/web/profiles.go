package web

import (
	"context"
	"errors"
	"net/http"
	"strings"

	backend "holytranscode/internal/backend/qbit"
	"holytranscode/internal/config"
)

// profilesView is everything the Profiles page needs in one response.
type profilesView struct {
	Profiles       []config.Profile `json:"profiles"`
	Engine         config.Engine    `json:"engine"`
	DefaultProfile config.Profile   `json:"defaultProfile"`
	DefaultEngine  config.Engine    `json:"defaultEngine"`
	// Categories are the real client's own, so a profile's category is picked, never typed.
	Connected       bool     `json:"connected"`
	Categories      []string `json:"categories"`
	CategoriesError string   `json:"categoriesError,omitempty"`
}

func (s *Server) buildProfiles(r *http.Request) profilesView {
	v := profilesView{
		Profiles:       s.cfg.Profiles(),
		Engine:         s.cfg.Engine(),
		DefaultProfile: config.DefaultProfile(),
		DefaultEngine:  config.DefaultEngine(),
		Categories:     []string{},
	}
	cl, err := s.prov.Client()
	if err != nil {
		v.CategoriesError = "Connect qBittorrent under Download clients to pick categories."
		return v
	}
	c, cancel := ctx(r)
	defer cancel()
	cats, err := cl.Categories(c)
	if err != nil {
		v.CategoriesError = "Could not read the categories from qBittorrent: " + err.Error()
		return v
	}
	v.Connected, v.Categories = true, cats
	return v
}

func (s *Server) getProfiles(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.buildProfiles(r))
}

// categoryExists checks a category against the real client's list.
func (s *Server) categoryExists(r *http.Request, name string) error {
	cl, err := s.prov.Client()
	if err != nil {
		return errors.New("connect qBittorrent first (under Download clients) so the category can be chosen from its list")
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

func (s *Server) addProfile(w http.ResponseWriter, r *http.Request) {
	var p config.Profile
	if !readJSON(w, r, &p) {
		return
	}
	p.ID = ""
	s.storeProfile(w, r, p, true)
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
	// A category that is already saved is not re-checked, so other fields can still be
	// edited while qBittorrent is unreachable.
	s.storeProfile(w, r, p, strings.TrimSpace(p.Category) != old.Category)
}

func (s *Server) storeProfile(w http.ResponseWriter, r *http.Request, p config.Profile, checkCategory bool) {
	probe := p
	if err := probe.Validate(); err != nil { // friendly messages before anything else
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if checkCategory {
		if err := s.categoryExists(r, probe.Category); err != nil {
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
	writeJSON(w, http.StatusOK, s.buildProfiles(r))
}

// createCategory adds a category to the real client. It is not assigned to anything:
// the profile form picks it from the refreshed list.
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

// profileHealth adds one health row per profile, checking its category still exists.
func (s *Server) profileHealth(cl *backend.Client, c context.Context, add func(ok bool, name, detail string)) {
	cats, err := cl.Categories(c)
	if err != nil {
		add(false, "Categories", err.Error())
		return
	}
	have := map[string]bool{}
	for _, n := range cats {
		have[n] = true
	}
	for _, p := range s.cfg.Profiles() {
		if have[p.Category] {
			add(true, "Profile “"+p.Name+"”", "category “"+p.Category+"” exists in qBittorrent")
		} else {
			add(false, "Profile “"+p.Name+"”", "category “"+p.Category+"” no longer exists in qBittorrent; edit the profile and pick another")
		}
	}
}
