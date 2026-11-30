package web

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"balun/internal/config"
	"balun/internal/holyarrs"
)

// installForm asks to add (or update) this app's downloader in HolyArrs.
type installForm struct {
	Kind     string `json:"kind"`     // qbit | sab
	URL      string `json:"url"`      // the address HolyArrs uses to reach this app
	Category string `json:"category"` // the category HolyArrs sends downloads with
	ClientID string `json:"clientId"` // the download client of this app to send to ("" is the first enabled one)
	Name     string `json:"name"`     // the downloader's name in HolyArrs ("" is "Balun (<client>)")
	Priority int    `json:"priority"` // 1 to 50 (0 is 1)
	// The folder this app reports (its results) and the same folder as HolyArrs sees it.
	TheirPath string `json:"theirPath"`
	OurPath   string `json:"ourPath"`
	Apply     bool   `json:"apply"` // false only shows what would be sent
}

// installSent is what would be (or was) sent, without the secret.
type installSent struct {
	Name       string `json:"name"`
	Kind       string `json:"kind"`
	URL        string `json:"url"`
	Category   string `json:"category"`
	SignIn     string `json:"signIn"` // plain words: which credentials go along
	Priority   int    `json:"priority"`
	Writable   bool   `json:"writable"`
	Extra      string `json:"extra"`
	AllowLocal bool   `json:"allowLocal"`
}

type installExisting struct {
	ID       int64  `json:"id"`
	URL      string `json:"url"`
	Category string `json:"category"`
	Health   string `json:"health"`
}

type installResult struct {
	Action   string           `json:"action"` // create | update
	Existing *installExisting `json:"existing"`
	Sent     installSent      `json:"sent"`
	Applied  bool             `json:"applied"`
	Tested   bool             `json:"tested"`
	TestOK   bool             `json:"testOk"`
	TestMsg  string           `json:"testMsg"`
}

// buildInstall decides what to send for a form, from the saved settings.
func buildInstall(f installForm, cfg config.Settings) (holyarrs.DownloaderInput, installSent, error) {
	var in holyarrs.DownloaderInput
	var sent installSent
	f.URL = strings.TrimRight(strings.TrimSpace(f.URL), "/")
	f.Category = strings.TrimSpace(f.Category)
	f.Name = strings.TrimSpace(f.Name)
	f.TheirPath = strings.TrimRight(strings.TrimSpace(f.TheirPath), "/")
	f.OurPath = strings.TrimRight(strings.TrimSpace(f.OurPath), "/")
	if f.Priority == 0 {
		f.Priority = 1
	}
	if f.Priority < 1 || f.Priority > 50 || len(f.Name) > 80 {
		return in, sent, errors.New("the priority is 1 to 50 and the name at most 80 characters")
	}
	if (f.TheirPath == "") != (f.OurPath == "") {
		return in, sent, errors.New("fill in both folders, or neither")
	}
	if u, err := url.Parse(f.URL); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
		return in, sent, errors.New("enter the address HolyArrs uses to reach this app, such as http://balun:8080/qbit (no name or password in it)")
	}
	if f.Category == "" || strings.ContainsAny(f.Category, "/\\") {
		return in, sent, errors.New("choose a category (1 to 64 characters, no slashes)")
	}
	in = holyarrs.DownloaderInput{
		URL: f.URL, Category: f.Category, Priority: f.Priority, PathMap: []holyarrs.PathPair{},
		// This app sits on the local network, and HolyArrs may only write to what it may change.
		AllowLocal: true, Writable: true, OwnOnly: true,
	}
	label, base, err := clientTarget(cfg, f.Kind, f.ClientID)
	if err != nil {
		return in, sent, err
	}
	in.URL += base
	if f.TheirPath != "" {
		in.PathMap = []holyarrs.PathPair{{Theirs: f.TheirPath, Ours: f.OurPath}}
	}
	switch f.Kind {
	case "qbit":
		in.Name, in.Kind = "Balun ("+label+")", "qbittorrent"
		e := cfg.Emulated
		switch {
		case e.APIKey != "":
			in.Secret, sent.SignIn = e.APIKey, "the API key"
		case e.Password != "":
			in.Username, in.Secret, sent.SignIn = e.Username, e.Password, "the user name and password"
		default:
			return in, sent, errors.New("set an API key or a password for the connected apps (under Connection) and save it first")
		}
		in.AfterSeeding = &holyarrs.SeedingChoice{Remove: true}
		sent.Extra = "Remove after seeding: on"
	case "sab":
		in.Name, in.Kind = "Balun ("+label+")", "sabnzbd"
		if cfg.EmulatedSab.APIKey == "" {
			return in, sent, errors.New("set an API key for the connected apps (under Connection) and save it first")
		}
		in.Secret, sent.SignIn = cfg.EmulatedSab.APIKey, "the API key"
		in.ClearFinished = true
		sent.Extra = "Clear finished jobs: on"
	default:
		return in, sent, errors.New("kind must be qbit or sab")
	}
	if f.Name != "" {
		in.Name = f.Name
	}
	sent.Name, sent.Kind, sent.URL, sent.Category = in.Name, in.Kind, in.URL, in.Category
	sent.Priority, sent.Writable, sent.AllowLocal = in.Priority, in.Writable, in.AllowLocal
	return in, sent, nil
}

// installHolyArrs previews or applies "add this app to HolyArrs as a downloader". It finds an
// existing one (by name, or the same kind at the same address) and updates it, otherwise creates it.
// On failure it returns the HTTP status to answer with.
func (s *Server) installHolyArrs(cx context.Context, f installForm) (installResult, int, error) {
	cfg := s.cfg.Get()
	if cfg.HolyArrs.URL == "" || cfg.HolyArrs.APIKey == "" {
		return installResult{}, http.StatusBadRequest, errors.New("connect to HolyArrs first (address and API key, under Connected apps)")
	}
	in, sent, err := buildInstall(f, cfg)
	if err != nil {
		return installResult{}, http.StatusBadRequest, err
	}
	c, err := holyarrs.New(cfg.HolyArrs.URL, cfg.HolyArrs.APIKey)
	if err != nil {
		return installResult{}, http.StatusBadRequest, err
	}
	list, err := c.Downloaders(cx)
	if err != nil {
		return installResult{}, http.StatusBadGateway, err
	}
	res := installResult{Action: "create", Sent: sent}
	var id int64
	if ex := holyarrs.FindDownloader(list, in.Name, in.Kind, in.URL); ex != nil {
		id, res.Action = ex.ID, "update"
		res.Existing = &installExisting{ID: ex.ID, URL: ex.URL, Category: ex.Category, Health: ex.Health.State}
	}
	if !f.Apply {
		return res, http.StatusOK, nil
	}
	d, err := c.SaveDownloader(cx, id, in)
	if err != nil {
		return installResult{}, http.StatusBadGateway, err
	}
	res.Applied = true
	if d.ID != 0 {
		res.Tested = true
		res.TestOK, res.TestMsg = c.TestDownloader(cx, d.ID, in)
	}
	return res, http.StatusOK, nil
}

// installDownloader is the older address of the HolyArrs install (the app routes cover it now).
func (s *Server) installDownloader(w http.ResponseWriter, r *http.Request) {
	var f installForm
	if !readJSON(w, r, &f) {
		return
	}
	cx, cancel := ctx(r)
	defer cancel()
	res, status, err := s.installHolyArrs(cx, f)
	if err != nil {
		writeErr(w, status, err.Error())
		return
	}
	if res.Applied {
		s.rememberInstall("holyarrs", "holyarrs", f)
	}
	writeJSON(w, http.StatusOK, res)
}
