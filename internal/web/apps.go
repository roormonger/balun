package web

import (
	"errors"
	"net/http"
	"net/url"
	"strings"
	"sync"

	"balun/internal/arr"
	"balun/internal/config"
)

// The apps that can be connected, in the order the GUI offers them.
var appKinds = []string{"sonarr", "radarr", "holyarrs"}

func validApp(kind string) bool {
	for _, k := range appKinds {
		if k == kind {
			return true
		}
	}
	return false
}

// appSaved returns the saved address and key of a connected app.
func appSaved(cfg config.Settings, kind string) (url, key string) {
	switch kind {
	case "sonarr":
		return cfg.Sonarr.URL, cfg.Sonarr.APIKey
	case "radarr":
		return cfg.Radarr.URL, cfg.Radarr.APIKey
	}
	return cfg.HolyArrs.URL, cfg.HolyArrs.APIKey
}

func setApp(c *config.Settings, kind, url, key string) {
	switch kind {
	case "sonarr":
		c.Sonarr = config.App{URL: url, APIKey: key}
	case "radarr":
		c.Radarr = config.App{URL: url, APIKey: key}
	default:
		c.HolyArrs = config.HolyArrs{URL: url, APIKey: key}
	}
}

func appLabel(kind string) string {
	switch kind {
	case "sonarr":
		return "Sonarr"
	case "radarr":
		return "Radarr"
	}
	return "HolyArrs"
}

func (s *Server) appKind(w http.ResponseWriter, r *http.Request) (string, bool) {
	kind := r.PathValue("kind")
	if !validApp(kind) {
		writeErr(w, http.StatusNotFound, "no such app")
		return "", false
	}
	return kind, true
}

// buildApp is the saved connection to one app and whether it answers, without the key.
func (s *Server) buildApp(r *http.Request, kind string) holyView {
	if kind == "holyarrs" {
		return s.buildHolyArrs(r)
	}
	u, key := appSaved(s.cfg.Get(), kind)
	v := holyView{Kind: kind, URL: u, HasKey: key != "", Configured: u != ""}
	if !v.Configured {
		return v
	}
	if key == "" {
		v.Error = "Enter an API key."
		return v
	}
	c, err := arr.New(arr.Kind(kind), u, key)
	if err != nil {
		v.Error = err.Error()
		return v
	}
	cx, cancel := ctx(r)
	defer cancel()
	rep := c.Check(cx)
	v.Connected, v.Version, v.Error = rep.Connected, rep.Version, rep.Error
	return v
}

// listApps returns every app (configured or not), checked at the same time.
func (s *Server) listApps(w http.ResponseWriter, r *http.Request) {
	views := make([]holyView, len(appKinds))
	var wg sync.WaitGroup
	for i, k := range appKinds {
		wg.Add(1)
		go func() {
			defer wg.Done()
			views[i] = s.buildApp(r, k)
		}()
	}
	wg.Wait()
	writeJSON(w, http.StatusOK, map[string]any{"apps": views})
}

func (s *Server) getApp(w http.ResponseWriter, r *http.Request) {
	if kind, ok := s.appKind(w, r); ok {
		writeJSON(w, http.StatusOK, s.buildApp(r, kind))
	}
}

// resolveApp cleans the address and decides which key to use. A blank key means "keep the
// saved one", but only for the same host: a saved key is never sent to a new address.
func resolveApp(kind string, f *holyForm, savedURL, savedKey string) error {
	if kind == "holyarrs" {
		return f.resolve(config.HolyArrs{URL: savedURL, APIKey: savedKey})
	}
	f.URL = arr.Normalize(f.URL)
	f.APIKey = strings.TrimSpace(f.APIKey)
	if f.URL == "" {
		return nil
	}
	if f.APIKey == "" {
		switch {
		case savedKey == "":
			return errors.New("enter the API key (Settings > General in " + appLabel(kind) + ")")
		case arr.Host(f.URL) != arr.Host(savedURL):
			return errors.New("type the API key again when you change the address to another host")
		}
		f.APIKey = savedKey
	}
	return nil
}

func (s *Server) testApp(w http.ResponseWriter, r *http.Request) {
	kind, ok := s.appKind(w, r)
	if !ok {
		return
	}
	if kind == "holyarrs" {
		s.testHolyArrs(w, r)
		return
	}
	var f holyForm
	if !readJSON(w, r, &f) {
		return
	}
	u, key := appSaved(s.cfg.Get(), kind)
	if err := resolveApp(kind, &f, u, key); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	c, err := arr.New(arr.Kind(kind), f.URL, f.APIKey)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	cx, cancel := ctx(r)
	defer cancel()
	writeJSON(w, http.StatusOK, c.Check(cx))
}

// saveApp stores the address and key. An empty address removes the connection.
func (s *Server) saveApp(w http.ResponseWriter, r *http.Request) {
	kind, ok := s.appKind(w, r)
	if !ok {
		return
	}
	if kind == "holyarrs" {
		s.saveHolyArrs(w, r)
		return
	}
	var f holyForm
	if !readJSON(w, r, &f) {
		return
	}
	u, key := appSaved(s.cfg.Get(), kind)
	if err := resolveApp(kind, &f, u, key); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if f.URL == "" {
		f.APIKey = ""
	} else if _, err := arr.New(arr.Kind(kind), f.URL, f.APIKey); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.cfg.Update(func(c *config.Settings) { setApp(c, kind, f.URL, f.APIKey) }); err != nil {
		writeErr(w, http.StatusInternalServerError, "could not save: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.buildApp(r, kind))
}

// deleteApp forgets the connection to an app.
func (s *Server) deleteApp(w http.ResponseWriter, r *http.Request) {
	kind, ok := s.appKind(w, r)
	if !ok {
		return
	}
	if err := s.cfg.Update(func(c *config.Settings) { setApp(c, kind, "", "") }); err != nil {
		writeErr(w, http.StatusInternalServerError, "could not save: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.buildApp(r, kind))
}

// installApp adds (or updates) this app as a download client in the connected app.
func (s *Server) installApp(w http.ResponseWriter, r *http.Request) {
	kind, ok := s.appKind(w, r)
	if !ok {
		return
	}
	if kind == "holyarrs" {
		s.installDownloader(w, r)
		return
	}
	var f installForm
	if !readJSON(w, r, &f) {
		return
	}
	cfg := s.cfg.Get()
	label := appLabel(kind)
	appURL, key := appSaved(cfg, kind)
	if appURL == "" || key == "" {
		writeErr(w, http.StatusBadRequest, "connect to "+label+" first (address and API key, under Connected apps)")
		return
	}
	f.URL = strings.TrimRight(strings.TrimSpace(f.URL), "/")
	f.Category = strings.TrimSpace(f.Category)
	if u, err := url.Parse(f.URL); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
		writeErr(w, http.StatusBadRequest, "enter the address "+label+" uses to reach this app, such as http://balun:8081 (no name or password in it)")
		return
	}
	if f.Category == "" || strings.ContainsAny(f.Category, "/\\") {
		writeErr(w, http.StatusBadRequest, "choose a category (1 to 64 characters, no slashes)")
		return
	}
	sp := arr.Spec{URL: f.URL, Category: f.Category}
	sent := installSent{Category: f.Category, URL: f.URL, Priority: 1, Writable: true, Extra: "Remove completed downloads: on"}
	switch f.Kind {
	case "qbit":
		e := cfg.Emulated
		if e.Username == "" || e.Password == "" {
			writeErr(w, http.StatusBadRequest, label+" signs in to qBittorrent with a user name and password. Set them under Connection and save first")
			return
		}
		sp.Name, sp.Implementation, sp.Username, sp.Password = "Balun (qBittorrent)", "QBittorrent", e.Username, e.Password
		sent.Kind, sent.SignIn = "qbittorrent", "the user name and password"
	case "sab":
		if cfg.EmulatedSab.APIKey == "" {
			writeErr(w, http.StatusBadRequest, "set an API key for the connected apps (under Connection) and save it first")
			return
		}
		sp.Name, sp.Implementation, sp.APIKey = "Balun (SABnzbd)", "Sabnzbd", cfg.EmulatedSab.APIKey
		sent.Kind, sent.SignIn = "sabnzbd", "the API key"
	default:
		writeErr(w, http.StatusBadRequest, "kind must be qbit or sab")
		return
	}
	sent.Name = sp.Name

	c, err := arr.New(arr.Kind(kind), appURL, key)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	cx, cancel := ctx(r)
	defer cancel()
	list, err := c.DownloadClients(cx)
	if err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	res := installResult{Action: "create", Sent: sent}
	var id int64
	base := arr.Find(list, sp.Name, sp.Implementation, arr.HostPort(f.URL))
	if base != nil {
		id, res.Action = base.ID(), "update"
		res.Existing = &installExisting{ID: id, URL: base.Address(), Category: base.Category(arr.Kind(kind)), Health: map[bool]string{true: "enabled", false: "disabled"}[base.Enabled()]}
	} else if base, err = c.Schema(cx, sp.Implementation); err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	form, err := c.Build(base, sp)
	if err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	if !f.Apply {
		writeJSON(w, http.StatusOK, res)
		return
	}
	saved, err := c.Save(cx, id, form)
	if err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	res.Applied, res.Tested = true, true
	if saved.ID() != 0 {
		form["id"] = saved.ID()
	}
	res.TestOK, res.TestMsg = c.Test(cx, form)
	writeJSON(w, http.StatusOK, res)
}
