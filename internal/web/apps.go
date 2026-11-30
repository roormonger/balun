package web

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"sync"

	"balun/internal/arr"
	"balun/internal/config"
)

// The kinds of app that can be connected, in the order the GUI offers them. There can be several
// Sonarrs and several Radarrs; HolyArrs is one.
var appKinds = []string{"sonarr", "radarr", "holyarrs"}

func validApp(kind string) bool {
	for _, k := range appKinds {
		if k == kind {
			return true
		}
	}
	return false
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

// appSaved returns the address and key of a saved Sonarr or Radarr.
func appSaved(cfg config.Settings, kind, id string) (config.App, bool) {
	return cfg.AppByID(kind, id)
}

// clientTarget says which download client of this app the connected app should use: the label
// for its name, and the path to add to this app's address ("" for the first enabled one).
func clientTarget(cfg config.Settings, kind, clientID string) (label, base string, err error) {
	label = "qBittorrent"
	if kind == "sab" {
		label = "SABnzbd"
	}
	if clientID == "" {
		return label, "", nil
	}
	switch kind {
	case "qbit":
		if q, ok := cfg.QbitByID(clientID); ok {
			return q.Name, "/" + q.ID, nil
		}
	case "sab":
		if c, ok := cfg.SabByID(clientID); ok {
			return c.Name, "/" + c.ID, nil
		}
	}
	return "", "", errors.New("that download client is no longer saved")
}

// appRef reads {kind} (and {id}) from the path.
func (s *Server) appRef(w http.ResponseWriter, r *http.Request) (kind, id string, ok bool) {
	kind, id = r.PathValue("kind"), r.PathValue("id")
	if !validApp(kind) {
		writeErr(w, http.StatusNotFound, "no such app")
		return "", "", false
	}
	return kind, id, true
}

// buildApp is the saved connection to one app and whether it answers, without the key.
func (s *Server) buildApp(r *http.Request, kind string, a config.App) holyView {
	v := holyView{ID: a.ID, Name: a.Name, Kind: kind, URL: a.URL, HasKey: a.APIKey != "", Configured: a.URL != ""}
	if !v.Configured {
		return v
	}
	if a.APIKey == "" {
		v.Error = "Enter an API key."
		return v
	}
	c, err := arr.New(arr.Kind(kind), a.URL, a.APIKey)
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

// listApps returns every connected app, and HolyArrs whether connected or not, all checked at the
// same time.
func (s *Server) listApps(w http.ResponseWriter, r *http.Request) {
	cfg := s.cfg.Get()
	type entry struct {
		kind string
		app  config.App
	}
	var entries []entry
	for _, a := range cfg.Sonarrs {
		entries = append(entries, entry{"sonarr", a})
	}
	for _, a := range cfg.Radarrs {
		entries = append(entries, entry{"radarr", a})
	}
	entries = append(entries, entry{"holyarrs", config.App{}})
	views := make([]holyView, len(entries))
	var wg sync.WaitGroup
	for i, e := range entries {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if e.kind == "holyarrs" {
				views[i] = s.buildHolyArrs(r)
			} else {
				views[i] = s.buildApp(r, e.kind, e.app)
			}
		}()
	}
	wg.Wait()
	writeJSON(w, http.StatusOK, map[string]any{"apps": views})
}

// resolveApp cleans the address and decides which key to use. A blank key means "keep the
// saved one", but only for the same host: a saved key is never sent to a new address.
func resolveApp(kind string, f *holyForm, savedURL, savedKey string) error {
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

// testApp connects with the form's address and key (nothing is saved).
func (s *Server) testApp(w http.ResponseWriter, r *http.Request) {
	kind, _, ok := s.appRef(w, r)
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
	saved, _ := appSaved(s.cfg.Get(), kind, f.ID)
	if err := resolveApp(kind, &f, saved.URL, saved.APIKey); err != nil {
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

// saveApp saves a connection: a new one when {id} is "new". It answers with that app.
func (s *Server) saveApp(w http.ResponseWriter, r *http.Request) {
	kind, id, ok := s.appRef(w, r)
	if !ok {
		return
	}
	if kind == "holyarrs" {
		s.saveHolyArrs(w, r)
		return
	}
	cfg := s.cfg.Get()
	var saved config.App
	if id == "new" {
		id = ""
	} else if saved, ok = appSaved(cfg, kind, id); !ok {
		writeErr(w, http.StatusNotFound, "no such app")
		return
	}
	var f holyForm
	if !readJSON(w, r, &f) {
		return
	}
	if err := resolveApp(kind, &f, saved.URL, saved.APIKey); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if f.URL == "" {
		writeErr(w, http.StatusBadRequest, "enter the address of "+appLabel(kind))
		return
	}
	if _, err := arr.New(arr.Kind(kind), f.URL, f.APIKey); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	name := strings.TrimSpace(f.Name)
	names := map[string]string{}
	for _, a := range cfg.Apps(kind) {
		names[a.ID] = a.Name
	}
	if name != "" && nameTaken(names, id, name) {
		writeErr(w, http.StatusBadRequest, "another "+appLabel(kind)+" is already called “"+name+"”")
		return
	}
	var savedID string
	if err := s.cfg.Update(func(c *config.Settings) {
		savedID = c.PutApp(kind, config.App{ID: id, Name: name, URL: f.URL, APIKey: f.APIKey})
	}); err != nil {
		writeErr(w, http.StatusInternalServerError, "could not save: "+err.Error())
		return
	}
	a, _ := appSaved(s.cfg.Get(), kind, savedID)
	writeJSON(w, http.StatusOK, s.buildApp(r, kind, a))
}

// deleteApp forgets the connection to an app.
func (s *Server) deleteApp(w http.ResponseWriter, r *http.Request) {
	kind, id, ok := s.appRef(w, r)
	if !ok {
		return
	}
	if kind == "holyarrs" {
		if err := s.cfg.Update(func(c *config.Settings) { c.HolyArrs = config.HolyArrs{} }); err != nil {
			writeErr(w, http.StatusInternalServerError, "could not save: "+err.Error())
			return
		}
		s.forgetInstalls(kind, id)
		writeJSON(w, http.StatusOK, s.buildHolyArrs(r))
		return
	}
	if _, ok := appSaved(s.cfg.Get(), kind, id); !ok {
		writeErr(w, http.StatusNotFound, "no such app")
		return
	}
	if err := s.cfg.Update(func(c *config.Settings) { c.DeleteApp(kind, id) }); err != nil {
		writeErr(w, http.StatusInternalServerError, "could not save: "+err.Error())
		return
	}
	s.forgetInstalls(kind, id)
	writeJSON(w, http.StatusOK, map[string]string{"removed": id})
}

// installApp adds (or updates) this app as a download client in the connected app.
func (s *Server) installApp(w http.ResponseWriter, r *http.Request) {
	kind, id, ok := s.appRef(w, r)
	if !ok {
		return
	}
	var f installForm
	if !readJSON(w, r, &f) {
		return
	}
	cx, cancel := ctx(r)
	defer cancel()
	res, status, err := s.install(cx, kind, id, f)
	if err != nil {
		writeErr(w, status, err.Error())
		return
	}
	if res.Applied {
		s.rememberInstall(kind, id, f)
	}
	writeJSON(w, http.StatusOK, res)
}

// install adds this app to one connected app (HolyArrs, Sonarr or Radarr), or only shows what would
// be sent when f.Apply is false.
func (s *Server) install(cx context.Context, kind, id string, f installForm) (installResult, int, error) {
	if kind == "holyarrs" {
		return s.installHolyArrs(cx, f)
	}
	cfg := s.cfg.Get()
	label := appLabel(kind)
	app, found := appSaved(cfg, kind, id)
	if !found {
		return installResult{}, http.StatusNotFound, errors.New("no such app")
	}
	if app.URL == "" || app.APIKey == "" {
		return installResult{}, http.StatusBadRequest, errors.New("connect to " + label + " first (address and API key, under Connected apps)")
	}
	f.URL = strings.TrimRight(strings.TrimSpace(f.URL), "/")
	f.Category = strings.TrimSpace(f.Category)
	if u, err := url.Parse(f.URL); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
		return installResult{}, http.StatusBadRequest, errors.New("enter the address " + label + " uses to reach this app, such as http://balun:8081 (no name or password in it)")
	}
	if f.Category == "" || strings.ContainsAny(f.Category, "/\\") {
		return installResult{}, http.StatusBadRequest, errors.New("choose a category (1 to 64 characters, no slashes)")
	}
	clientLabel, base, err := clientTarget(cfg, f.Kind, f.ClientID)
	if err != nil {
		return installResult{}, http.StatusBadRequest, err
	}
	// A client other than the first is reached through its own path on this app's address.
	f.URL += base
	sp := arr.Spec{URL: f.URL, Category: f.Category}
	sent := installSent{Category: f.Category, URL: f.URL, Priority: 1, Writable: true, Extra: "Remove completed downloads: on"}
	switch f.Kind {
	case "qbit":
		e := cfg.Emulated
		if e.Username == "" || e.Password == "" {
			return installResult{}, http.StatusBadRequest, errors.New(label + " signs in to qBittorrent with a user name and password. Set them under Connection and save first")
		}
		sp.Name, sp.Implementation, sp.Username, sp.Password = "Balun ("+clientLabel+")", "QBittorrent", e.Username, e.Password
		sent.Kind, sent.SignIn = "qbittorrent", "the user name and password"
	case "sab":
		if cfg.EmulatedSab.APIKey == "" {
			return installResult{}, http.StatusBadRequest, errors.New("set an API key for the connected apps (under Connection) and save it first")
		}
		sp.Name, sp.Implementation, sp.APIKey = "Balun ("+clientLabel+")", "Sabnzbd", cfg.EmulatedSab.APIKey
		sent.Kind, sent.SignIn = "sabnzbd", "the API key"
	default:
		return installResult{}, http.StatusBadRequest, errors.New("kind must be qbit or sab")
	}
	sent.Name = sp.Name

	c, err := arr.New(arr.Kind(kind), app.URL, app.APIKey)
	if err != nil {
		return installResult{}, http.StatusBadRequest, err
	}
	list, err := c.DownloadClients(cx)
	if err != nil {
		return installResult{}, http.StatusBadGateway, err
	}
	res := installResult{Action: "create", Sent: sent}
	var cid int64
	existing := arr.Find(list, sp.Name, sp.Implementation, arr.HostPort(f.URL), arr.URLBasePath(f.URL))
	if existing != nil {
		cid, res.Action = existing.ID(), "update"
		res.Existing = &installExisting{ID: cid, URL: existing.Address(), Category: existing.Category(arr.Kind(kind)), Health: map[bool]string{true: "enabled", false: "disabled"}[existing.Enabled()]}
	} else if existing, err = c.Schema(cx, sp.Implementation); err != nil {
		return installResult{}, http.StatusBadGateway, err
	}
	form, err := c.Build(existing, sp)
	if err != nil {
		return installResult{}, http.StatusBadGateway, err
	}
	if !f.Apply {
		return res, http.StatusOK, nil
	}
	saved, err := c.Save(cx, cid, form)
	if err != nil {
		return installResult{}, http.StatusBadGateway, err
	}
	res.Applied, res.Tested = true, true
	if saved.ID() != 0 {
		form["id"] = saved.ID()
	}
	res.TestOK, res.TestMsg = c.Test(cx, form)
	return res, http.StatusOK, nil
}
