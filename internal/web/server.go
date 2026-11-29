// Package web serves the GUI: a JSON API under /api and the built React app
// (embedded from dist/, produced by `npm run build` in the web/ folder).
package web

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"strings"
	"time"

	"balun/internal/arr"
	"balun/internal/auth"
	backend "balun/internal/backend/qbit"
	sabbackend "balun/internal/backend/sab"
	"balun/internal/config"
	"balun/internal/ffmpeg"
	front "balun/internal/front/qbit"
	sabfront "balun/internal/front/sab"
	"balun/internal/holyarrs"
	"balun/internal/manual"
	"balun/internal/pathmap"
	"balun/internal/store"
)

//go:embed all:dist
var distFS embed.FS

// Server serves the GUI and its API.
type Server struct {
	cfg      *config.Service
	st       *store.Store
	prov     *backend.Provider
	sabProv  *sabbackend.Provider
	backPort string
	static   fs.FS
	tools    *ffmpeg.Tools
	manual   *manual.Manager
	auth     *auth.Service
}

// New builds the GUI server. backendAddr is the listen address of the emulated qBittorrent and
// SABnzbd (used only to tell the user which port to give the connected apps).
func New(cfg *config.Service, st *store.Store, prov *backend.Provider, sabProv *sabbackend.Provider, backendAddr string) (*Server, error) {
	sub, err := fs.Sub(distFS, "dist")
	if err != nil {
		return nil, err
	}
	s := &Server{cfg: cfg, st: st, prov: prov, sabProv: sabProv, static: sub, tools: ffmpeg.FromEnv()}
	s.manual = manual.New(cfg, st, s.tools)
	if s.auth, err = auth.New(st, os.Getenv("GUI_PASSWORD")); err != nil {
		return nil, err
	}
	if _, port, err := net.SplitHostPort(backendAddr); err == nil {
		s.backPort = port
	}
	return s, nil
}

// Handler returns the GUI's http.Handler.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/auth/status", s.authStatus)
	mux.HandleFunc("POST /api/auth/login", s.authLogin)
	mux.HandleFunc("POST /api/auth/logout", s.authLogout)
	mux.HandleFunc("PUT /api/auth/password", s.authSetPassword)
	mux.HandleFunc("POST /api/auth/password/remove", s.authRemovePassword)
	mux.HandleFunc("GET /api/secrets", s.getSecretKeyStatus)
	mux.HandleFunc("POST /api/secrets/reveal", s.revealSecretKey)
	mux.HandleFunc("POST /api/secrets/reveal-all", s.revealAllSecrets)
	mux.HandleFunc("GET /api/jobs", s.jobs)
	mux.HandleFunc("GET /api/clients", s.clients)
	mux.HandleFunc("PUT /api/clients/qbit", s.saveQbit)
	mux.HandleFunc("POST /api/clients/qbit/test", s.testQbit)
	mux.HandleFunc("PUT /api/clients/sab", s.saveSab)
	mux.HandleFunc("POST /api/clients/sab/test", s.testSab)
	mux.HandleFunc("PUT /api/clients/emulated-sab", s.saveEmulatedSab)
	mux.HandleFunc("GET /api/holyarrs", s.getHolyArrs)
	mux.HandleFunc("PUT /api/holyarrs", s.saveHolyArrs)
	mux.HandleFunc("POST /api/holyarrs/test", s.testHolyArrs)
	mux.HandleFunc("POST /api/holyarrs/downloader", s.installDownloader)
	mux.HandleFunc("GET /api/apps", s.listApps)
	mux.HandleFunc("GET /api/apps/{kind}", s.getApp)
	mux.HandleFunc("PUT /api/apps/{kind}", s.saveApp)
	mux.HandleFunc("DELETE /api/apps/{kind}", s.deleteApp)
	mux.HandleFunc("POST /api/apps/{kind}/test", s.testApp)
	mux.HandleFunc("POST /api/apps/{kind}/downloader", s.installApp)
	mux.HandleFunc("PUT /api/clients/{kind}/enabled", s.setClientEnabled)
	mux.HandleFunc("DELETE /api/clients/{kind}", s.deleteClient)
	mux.HandleFunc("PUT /api/clients/pathmap", s.savePathMap)
	mux.HandleFunc("POST /api/paths/check", s.checkPaths)
	mux.HandleFunc("PUT /api/clients/emulated", s.saveEmulated)
	mux.HandleFunc("GET /api/profiles", s.getProfiles)
	mux.HandleFunc("POST /api/profiles", s.addProfile)
	mux.HandleFunc("PUT /api/profiles/{id}", s.putProfile)
	mux.HandleFunc("DELETE /api/profiles/{id}", s.deleteProfile)
	mux.HandleFunc("PUT /api/engine", s.putEngine)
	mux.HandleFunc("GET /api/logs/settings", s.getLogSettings)
	mux.HandleFunc("PUT /api/logs/settings", s.putLogSettings)
	mux.HandleFunc("POST /api/logs/purge", s.purgeLogs)
	mux.HandleFunc("GET /api/fs/list", s.listFolder)
	mux.HandleFunc("GET /api/manual/jobs", s.listManual)
	mux.HandleFunc("POST /api/manual/jobs", s.enqueueManual)
	mux.HandleFunc("POST /api/manual/scan", s.scanManual)
	mux.HandleFunc("GET /api/manual/jobs/{id}/log", s.logManual)
	mux.HandleFunc("POST /api/manual/jobs/{id}/cancel", s.cancelManual)
	mux.HandleFunc("POST /api/manual/jobs/{id}/retry", s.retryManual)
	mux.HandleFunc("DELETE /api/manual/jobs/{id}", s.removeManual)
	mux.HandleFunc("POST /api/manual/clear", s.clearManual)
	mux.HandleFunc("POST /api/categories", s.createCategory)
	mux.HandleFunc("GET /api/requests", s.requests)
	mux.HandleFunc("GET /api/health", s.health)
	mux.HandleFunc("POST /api/gpu/test", s.gpuTest)
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeErr(w, http.StatusNotFound, "no such API endpoint")
	})
	mux.HandleFunc("/", s.spa)
	return s.auth.Middleware(sameOrigin(mux))
}

// sameOrigin rejects cross-site writes (a basic CSRF guard for a LAN GUI).
func sameOrigin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			if o := r.Header.Get("Origin"); o != "" {
				u, err := url.Parse(o)
				if err != nil || u.Host != r.Host {
					writeErr(w, http.StatusForbidden, "cross-origin request refused")
					return
				}
			}
		}
		next.ServeHTTP(w, r)
	})
}

// spa serves the built React app, falling back to index.html for client-side routes.
func (s *Server) spa(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
	if name != "" {
		if f, err := s.static.Open(name); err == nil {
			st, _ := f.Stat()
			f.Close()
			if st != nil && !st.IsDir() {
				if strings.HasPrefix(name, "assets/") { // Vite hashes these file names
					w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
				}
				http.ServeFileFS(w, r, s.static, name)
				return
			}
		}
	}
	if _, err := fs.Stat(s.static, "index.html"); err != nil {
		http.Error(w, "The web UI has not been built. Run `npm install && npm run build` in the web/ folder, or use `npm run dev`.", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Cache-Control", "no-cache")
	http.ServeFileFS(w, r, s.static, "index.html")
}

// ---- helpers -----------------------------------------------------------

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return false
	}
	return true
}

// readJSONOptional decodes a JSON body if there is one; an empty body is fine.
func readJSONOptional(r *http.Request, v any) error {
	if r.Body == nil || r.ContentLength == 0 {
		return nil
	}
	return json.NewDecoder(http.MaxBytesReader(nil, r.Body, 1<<20)).Decode(v)
}

func ctx(r *http.Request) (context.Context, context.CancelFunc) {
	return context.WithTimeout(r.Context(), 15*time.Second)
}

// ---- jobs --------------------------------------------------------------

// job is a download being tracked, with the profile it belongs to.
type job struct {
	Client    string  `json:"client"` // qbit | sab
	ID        string  `json:"hash"`
	Name      string  `json:"name"`
	Category  string  `json:"category"`
	State     string  `json:"state"`
	Progress  float64 `json:"progress"`
	Size      int64   `json:"size"`
	DLSpeed   int64   `json:"dlspeed"`
	Profile   string  `json:"profile"`
	ProfileID string  `json:"profileId"`
}

// jobs lists only the downloads in a category that has a profile: those are the ones
// this app will transcode. Everything else in the download clients is not our concern.
func (s *Server) jobs(w http.ResponseWriter, r *http.Request) {
	profiles := s.cfg.Profiles()
	out := struct {
		Configured bool   `json:"configured"`
		Profiles   int    `json:"profiles"`
		Error      string `json:"error,omitempty"`
		Jobs       []job  `json:"jobs"`
	}{Profiles: len(profiles), Jobs: []job{}}

	var errs []string
	c, cancel := ctx(r)
	defer cancel()

	qcl, qerr := s.prov.Client()
	scl, serr := s.sabProv.Client()
	out.Configured = qerr == nil || serr == nil
	if !out.Configured {
		errs = append(errs, qerr.Error())
	}
	for _, p := range profiles {
		if qerr == nil && p.Category != "" {
			ts, err := qcl.TorrentsInCategory(c, p.Category)
			if err != nil {
				errs = append(errs, err.Error())
			}
			for _, t := range ts {
				out.Jobs = append(out.Jobs, job{Client: "qbit", ID: t.Hash, Name: t.Name, Category: t.Category, State: t.State,
					Progress: t.Progress, Size: t.Size, DLSpeed: t.DLSpeed, Profile: p.Name, ProfileID: p.ID})
			}
		}
		if serr == nil && p.SabCategory != "" {
			js, err := scl.JobsInCategory(c, p.SabCategory)
			if err != nil {
				errs = append(errs, err.Error())
			}
			for _, j := range js {
				out.Jobs = append(out.Jobs, job{Client: "sab", ID: j.ID, Name: j.Name, Category: j.Category, State: j.State,
					Progress: j.Progress, Size: j.Size, Profile: p.Name, ProfileID: p.ID})
			}
		}
	}
	out.Error = strings.Join(errs, "; ")
	writeJSON(w, http.StatusOK, out)
}

// ---- client setup ------------------------------------------------------

type clientsView struct {
	Qbit struct {
		URL         string         `json:"url"`
		Enabled     bool           `json:"enabled"`
		MinVersion  string         `json:"minVersion"`
		VersionNote string         `json:"versionNote"`
		Method      string         `json:"method"` // password | key
		Username    string         `json:"username"`
		HasPassword bool           `json:"hasPassword"`
		HasAPIKey   bool           `json:"hasApiKey"`
		Connected   bool           `json:"connected"`
		Version     string         `json:"version"`
		ConnError   string         `json:"connError"`
		PathMap     []pathmap.Rule `json:"pathMap"`
	} `json:"qbit"`
	Emulated struct {
		Username    string `json:"username"`
		HasPassword bool   `json:"hasPassword"`
		HasAPIKey   bool   `json:"hasApiKey"`
	} `json:"emulated"`
	Sab struct {
		URL         string         `json:"url"`
		Enabled     bool           `json:"enabled"`
		MinVersion  string         `json:"minVersion"`
		VersionNote string         `json:"versionNote"`
		HasKey    bool           `json:"hasKey"`
		Connected bool           `json:"connected"`
		Version   string         `json:"version"`
		ConnError string         `json:"connError"`
		PathMap   []pathmap.Rule `json:"pathMap"`
	} `json:"sab"`
	EmulatedSab struct {
		HasKey bool `json:"hasKey"`
	} `json:"emulatedSab"`
	Front struct {
		Host string `json:"host"`
		Port string `json:"port"`
	} `json:"front"`
	SetupDone bool `json:"setupDone"`
}

// buildClients assembles the setup view. Secrets are never included, only whether they are set.
func (s *Server) buildClients(r *http.Request) clientsView {
	cfg := s.cfg.Get()
	var v clientsView
	v.Qbit.URL, v.Qbit.Username = cfg.Qbit.URL, cfg.Qbit.Username
	v.Qbit.Enabled, v.Qbit.MinVersion = !cfg.Qbit.Disabled, minQbit
	v.Sab.Enabled, v.Sab.MinVersion = !cfg.Sab.Disabled, minSab
	v.Qbit.HasPassword, v.Qbit.HasAPIKey = cfg.Qbit.Password != "", cfg.Qbit.APIKey != ""
	v.Qbit.Method = "password"
	if v.Qbit.HasAPIKey {
		v.Qbit.Method = "key"
	}
	v.Qbit.PathMap = append([]pathmap.Rule{}, cfg.Qbit.PathMap...)
	v.Emulated.Username = cfg.Emulated.Username
	v.Emulated.HasPassword, v.Emulated.HasAPIKey = cfg.Emulated.Password != "", cfg.Emulated.APIKey != ""
	v.Sab.URL, v.Sab.HasKey = cfg.Sab.URL, cfg.Sab.APIKey != ""
	v.Sab.PathMap = append([]pathmap.Rule{}, cfg.Sab.PathMap...)
	v.EmulatedSab.HasKey = cfg.EmulatedSab.APIKey != ""
	v.Front.Port = s.backPort
	v.Front.Host = r.Host
	if h, _, err := net.SplitHostPort(r.Host); err == nil {
		v.Front.Host = h
	}

	if cl, err := s.prov.Client(); err == nil {
		c, cancel := ctx(r)
		defer cancel()
		if ver, err := cl.Version(c); err != nil {
			v.Qbit.ConnError = err.Error()
		} else {
			v.Qbit.Connected, v.Qbit.Version = true, ver
			v.Qbit.VersionNote = versionNote("qBittorrent", ver, minQbit)
		}
	}
	if cl, err := s.sabProv.Client(); err == nil {
		c, cancel := ctx(r)
		defer cancel()
		if ver, err := cl.Version(c); err != nil {
			v.Sab.ConnError = err.Error()
		} else {
			v.Sab.Connected, v.Sab.Version = true, ver
			v.Sab.VersionNote = versionNote("SABnzbd", ver, minSab)
		}
	}
	qbitReady := v.Qbit.Connected && emulatedQbitSet(cfg.Emulated)
	sabReady := v.Sab.Connected && cfg.EmulatedSab.APIKey != ""
	v.SetupDone = (qbitReady || sabReady) && len(s.cfg.Profiles()) > 0
	return v
}

func (s *Server) clients(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.buildClients(r))
}

type qbitForm struct {
	URL      string `json:"url"`
	Method   string `json:"method"` // password (default) | key
	Username string `json:"username"`
	Password string `json:"password"`
	APIKey   string `json:"apiKey"`
}

// hostOf returns the lower-case host:port of an address, to tell when it changed.
func hostOf(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return ""
	}
	return strings.ToLower(u.Host)
}

// resolve fills a blank credential from the saved settings ("keep the saved one"), but only
// for the same host: a saved credential is never sent to a new address.
func (f *qbitForm) resolve(saved config.Qbit) error {
	f.URL = strings.TrimSpace(f.URL)
	f.Username = strings.TrimSpace(f.Username)
	f.APIKey = strings.TrimSpace(f.APIKey)
	if f.Method == "key" {
		f.Username, f.Password = "", ""
		if f.APIKey == "" {
			switch {
			case saved.APIKey == "":
				return errors.New("enter qBittorrent's API key (Options > Web UI in qBittorrent 5.2 or newer)")
			case hostOf(f.URL) != hostOf(saved.URL):
				return errors.New("type the API key again when you change the address to another host")
			}
			f.APIKey = saved.APIKey
		}
		return nil
	}
	f.Method, f.APIKey = "password", ""
	if f.Password == "" && saved.Password != "" {
		if hostOf(f.URL) != hostOf(saved.URL) {
			return errors.New("type the password again when you change the address to another host")
		}
		f.Password = saved.Password
	}
	return nil
}

// client builds the real-client adapter for the form's credentials.
func (f *qbitForm) client() (*backend.Client, error) {
	if f.Method == "key" {
		return backend.NewWithKey(f.URL, f.APIKey)
	}
	return backend.New(f.URL, f.Username, f.Password)
}

func (s *Server) testQbit(w http.ResponseWriter, r *http.Request) {
	var f qbitForm
	if !readJSON(w, r, &f) {
		return
	}
	if err := f.resolve(s.cfg.Get().Qbit); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	cl, err := f.client()
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	c, cancel := ctx(r)
	defer cancel()
	v, err := cl.Version(c)
	if err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"version": v})
}

func (s *Server) saveQbit(w http.ResponseWriter, r *http.Request) {
	var f qbitForm
	if !readJSON(w, r, &f) {
		return
	}
	if err := f.resolve(s.cfg.Get().Qbit); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if _, err := f.client(); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	err := s.cfg.Update(func(c *config.Settings) {
		c.Qbit.URL, c.Qbit.Username, c.Qbit.Password, c.Qbit.APIKey = f.URL, f.Username, f.Password, f.APIKey
	})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "could not save: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.buildClients(r))
}

type sabForm struct {
	URL    string `json:"url"`
	APIKey string `json:"apiKey"`
}

// resolve fills a blank key from the saved settings ("keep the saved one"), but only for the
// same host: a saved key is never sent to a new address.
func (f *sabForm) resolve(saved config.Sab) error {
	f.URL = strings.TrimSpace(f.URL)
	f.APIKey = strings.TrimSpace(f.APIKey)
	if f.APIKey == "" && saved.APIKey != "" {
		if hostOf(f.URL) != hostOf(saved.URL) {
			return errors.New("type the API key again when you change the address to another host")
		}
		f.APIKey = saved.APIKey
	}
	return nil
}

func (s *Server) testSab(w http.ResponseWriter, r *http.Request) {
	var f sabForm
	if !readJSON(w, r, &f) {
		return
	}
	if err := f.resolve(s.cfg.Get().Sab); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	cl, err := sabbackend.New(f.URL, f.APIKey)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	c, cancel := ctx(r)
	defer cancel()
	v, err := cl.Version(c)
	if err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"version": v})
}

func (s *Server) saveSab(w http.ResponseWriter, r *http.Request) {
	var f sabForm
	if !readJSON(w, r, &f) {
		return
	}
	if err := f.resolve(s.cfg.Get().Sab); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if _, err := sabbackend.New(f.URL, f.APIKey); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if f.APIKey == "" {
		writeErr(w, http.StatusBadRequest, "SABnzbd's API key is required (Config > General in SABnzbd)")
		return
	}
	if err := s.cfg.Update(func(c *config.Settings) { c.Sab.URL, c.Sab.APIKey = f.URL, f.APIKey }); err != nil {
		writeErr(w, http.StatusInternalServerError, "could not save: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.buildClients(r))
}

func (s *Server) saveEmulatedSab(w http.ResponseWriter, r *http.Request) {
	var f struct {
		APIKey string `json:"apiKey"`
	}
	if !readJSON(w, r, &f) {
		return
	}
	f.APIKey = strings.TrimSpace(f.APIKey)
	if f.APIKey == "" {
		f.APIKey = s.cfg.Get().EmulatedSab.APIKey
	}
	switch {
	case f.APIKey == "":
		writeErr(w, http.StatusBadRequest, "API key is required")
		return
	case len(f.APIKey) < 8:
		writeErr(w, http.StatusBadRequest, "make the API key at least 8 characters (use Generate)")
		return
	case strings.ContainsAny(f.APIKey, " &=?#%+\r\n"):
		writeErr(w, http.StatusBadRequest, "the API key may only use letters, digits and - _ . characters")
		return
	}
	if err := s.cfg.Update(func(c *config.Settings) { c.EmulatedSab.APIKey = f.APIKey }); err != nil {
		writeErr(w, http.StatusInternalServerError, "could not save: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.buildClients(r))
}

// emulatedQbitSet says whether the connected apps have some way to sign in to the emulated qBittorrent.
func emulatedQbitSet(e config.EmulatedQbit) bool {
	return (e.Username != "" && e.Password != "") || e.APIKey != ""
}

func (s *Server) saveEmulated(w http.ResponseWriter, r *http.Request) {
	var f struct {
		Username string `json:"username"`
		Password string `json:"password"`
		APIKey   string `json:"apiKey"`
	}
	if !readJSON(w, r, &f) {
		return
	}
	saved := s.cfg.Get().Emulated
	f.Username = strings.TrimSpace(f.Username)
	f.APIKey = strings.TrimSpace(f.APIKey)
	if f.Password == "" {
		f.Password = saved.Password
	}
	if f.APIKey == "" {
		f.APIKey = saved.APIKey
	}
	switch {
	case f.Username == "" && f.Password != "" && f.APIKey == "":
		writeErr(w, http.StatusBadRequest, "username is required")
		return
	case f.Username != "" && f.Password == "":
		writeErr(w, http.StatusBadRequest, "password is required")
		return
	case f.APIKey != "" && len(f.APIKey) < 8:
		writeErr(w, http.StatusBadRequest, "make the API key at least 8 characters (use Generate)")
		return
	case strings.ContainsAny(f.APIKey, " \r\n"):
		writeErr(w, http.StatusBadRequest, "the API key cannot contain spaces")
		return
	case !emulatedQbitSet(config.EmulatedQbit{Username: f.Username, Password: f.Password, APIKey: f.APIKey}):
		writeErr(w, http.StatusBadRequest, "set a username and password, an API key, or both")
		return
	}
	if err := s.cfg.Update(func(c *config.Settings) {
		c.Emulated.Username, c.Emulated.Password, c.Emulated.APIKey = f.Username, f.Password, f.APIKey
	}); err != nil {
		writeErr(w, http.StatusInternalServerError, "could not save: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.buildClients(r))
}

// setClientEnabled turns a saved download client on or off without forgetting its settings.
func (s *Server) setClientEnabled(w http.ResponseWriter, r *http.Request) {
	var f struct {
		Enabled bool `json:"enabled"`
	}
	if !readJSON(w, r, &f) {
		return
	}
	kind := r.PathValue("kind")
	if kind != "qbit" && kind != "sab" {
		writeErr(w, http.StatusNotFound, "no such download client")
		return
	}
	err := s.cfg.Update(func(c *config.Settings) {
		if kind == "qbit" {
			c.Qbit.Disabled = !f.Enabled
		} else {
			c.Sab.Disabled = !f.Enabled
		}
	})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "could not save: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.buildClients(r))
}

// deleteClient forgets a download client: its address, credentials and folder mapping.
func (s *Server) deleteClient(w http.ResponseWriter, r *http.Request) {
	kind := r.PathValue("kind")
	if kind != "qbit" && kind != "sab" {
		writeErr(w, http.StatusNotFound, "no such download client")
		return
	}
	err := s.cfg.Update(func(c *config.Settings) {
		if kind == "qbit" {
			c.Qbit = config.Qbit{}
		} else {
			c.Sab = config.Sab{}
		}
	})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "could not save: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.buildClients(r))
}

// The oldest versions of the download clients this app is written for.
const (
	minQbit = "4.1"
	minSab  = "3.0"
)

// versionNote warns when a download client reports a version older than the minimum.
func versionNote(name, version, min string) string {
	have, ok := versionParts(version)
	if !ok {
		return ""
	}
	want, _ := versionParts(min)
	for i := range want {
		if have[i] != want[i] {
			if have[i] < want[i] {
				return name + " " + version + " is older than the minimum, " + min + ". Update it, or some calls may fail."
			}
			return ""
		}
	}
	return ""
}

// versionParts reads the first two numbers of a version such as "v5.0.1" or "4.6.2".
func versionParts(v string) ([2]int, bool) {
	var out [2]int
	v = strings.TrimLeft(strings.TrimSpace(v), "vV")
	parts := strings.SplitN(v, ".", 3)
	if len(parts) < 2 {
		return out, false
	}
	for i := 0; i < 2; i++ {
		n := 0
		digits := 0
		for _, ch := range parts[i] {
			if ch < '0' || ch > '9' {
				break
			}
			n = n*10 + int(ch-'0')
			digits++
		}
		if digits == 0 {
			return out, false
		}
		out[i] = n
	}
	return out, true
}

// ---- request log -------------------------------------------------------

func (s *Server) requests(w http.ResponseWriter, r *http.Request) {
	source := front.Source
	if r.URL.Query().Get("source") == "sab" {
		source = sabfront.Source
	}
	eps, err := s.st.EndpointSummaries(source)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	reqs, err := s.st.ListRequestsFor(source, 200)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if eps == nil {
		eps = []store.EndpointSummary{}
	}
	if reqs == nil {
		reqs = []store.RequestLog{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"endpoints": eps, "requests": reqs})
}

// portNote adds " (port N)" when the port is known.
func portNote(port string) string {
	if port == "" {
		return ""
	}
	return " (port " + port + ")"
}

// ---- health ------------------------------------------------------------

type healthItem struct {
	OK     bool   `json:"ok"`
	Name   string `json:"name"`
	Detail string `json:"detail"`
}

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	cfg := s.cfg.Get()
	items := []healthItem{}
	add := func(ok bool, name, detail string) { items = append(items, healthItem{ok, name, detail}) }

	cl, err := s.prov.Client()
	if cfg.Qbit.Disabled && cfg.Qbit.URL != "" {
		add(true, "Real qBittorrent", "disabled")
	} else if err != nil {
		add(false, "Real qBittorrent", err.Error())
	} else {
		c, cancel := ctx(r)
		defer cancel()
		if v, err := cl.Version(c); err != nil {
			add(false, "Real qBittorrent", err.Error())
		} else {
			add(true, "Real qBittorrent", "connected, version "+v)
			s.profileHealth(cl, c, add)
		}
	}
	if scl, err := s.sabProv.Client(); err == nil {
		c, cancel := ctx(r)
		defer cancel()
		if v, err := scl.Version(c); err != nil {
			add(false, "Real SABnzbd", err.Error())
		} else {
			add(true, "Real SABnzbd", "connected, version "+v)
			s.sabProfileHealth(scl, c, add)
		}
		if cfg.EmulatedSab.APIKey == "" {
			add(false, "Emulated SABnzbd", "the API key for the connected apps is not set; requests will be refused")
		} else {
			add(true, "Emulated SABnzbd", "API key set; reachable on the backend port"+portNote(s.backPort))
		}
	}
	if h := cfg.HolyArrs; h.URL != "" {
		c, cancel := ctx(r)
		defer cancel()
		if hc, err := holyarrs.New(h.URL, h.APIKey); err != nil {
			add(false, "HolyArrs API", err.Error())
		} else if rep := hc.Ping(c); rep.Connected {
			add(true, "HolyArrs API", "connected"+map[bool]string{true: ", version " + rep.Version, false: ""}[rep.Version != ""])
		} else {
			add(false, "HolyArrs API", rep.Error)
		}
	}
	for _, k := range []string{"sonarr", "radarr"} {
		u, key := appSaved(cfg, k)
		if u == "" {
			continue
		}
		c, cancel := ctx(r)
		if ac, err := arr.New(arr.Kind(k), u, key); err != nil {
			add(false, appLabel(k), err.Error())
		} else if rep := ac.Check(c); rep.Connected {
			add(true, appLabel(k), "connected"+map[bool]string{true: ", version " + rep.Version, false: ""}[rep.Version != ""])
		} else {
			add(false, appLabel(k), rep.Error)
		}
		cancel()
	}
	if len(s.cfg.Profiles()) == 0 {
		add(false, "Profiles", "none yet: nothing will be processed. Add one under Profiles.")
	}
	if !emulatedQbitSet(cfg.Emulated) {
		add(false, "Emulated qBittorrent", "credentials for the connected apps are not set; logins will be refused")
	} else {
		add(true, "Emulated qBittorrent", "credentials set; reachable on the backend port"+portNote(s.backPort))
	}
	if u := os.Geteuid(); u >= 0 { // Unix only
		who := fmt.Sprintf("user %d:%d", u, os.Getegid())
		if u == 0 {
			who += " (root). To run as another user, set PUID and PGID; with rootless Docker, root is already your own user"
		}
		add(true, "Runs as", who)
	}
	switch st := s.auth.Status(); {
	case !st.Required:
		add(false, "GUI password", "none is set: anyone who can reach this port can change settings and replace files. Set one under Settings > Security.")
	case st.Source == "env":
		add(true, "GUI password", "set by the GUI_PASSWORD environment variable")
	default:
		add(true, "GUI password", "set (stored as a salted hash)")
	}
	if e := s.cfg.SecretsError(); e != "" {
		add(false, "Stored credentials", e)
	}
	switch src := s.cfg.SecretsSource(); {
	case src == "":
		add(false, "Credential encryption", "saved passwords and API keys are stored as they are (no encryption key)")
	case strings.Contains(src, "environment"):
		add(true, "Credential encryption", "saved passwords and API keys are encrypted with the key from the "+src)
	default:
		add(true, "Credential encryption", "saved passwords and API keys are encrypted with the "+src+". That keeps them out of a copy of the database alone; to keep the key outside the data folder as well, set the SECRET_KEY environment variable.")
	}
	caps := s.tools.Capabilities()
	// A machine without an NVIDIA card is fine as long as no profile asks for a GPU encoder.
	var missing []string
	for _, p := range s.cfg.Profiles() {
		if e, ok := config.EncoderByID(p.Video.Encoder); ok && !caps.HasEncoder(e.ID) {
			missing = append(missing, p.Name+" ("+e.ID+")")
		}
	}
	switch {
	case caps.Error != "":
		add(false, "ffmpeg", caps.Error)
	case len(missing) > 0:
		add(false, "ffmpeg", "version "+caps.FFmpegVersion+" lacks the video encoder chosen by: "+strings.Join(missing, ", "))
	case !caps.HEVCNvenc:
		add(true, "ffmpeg", "version "+caps.FFmpegVersion+" has no NVENC encoders, so only the CPU encoders (x265, x264, SVT-AV1) can be used")
	case !caps.CUDA:
		add(true, "ffmpeg", "version "+caps.FFmpegVersion+" has no CUDA decoding: NVENC encoders will decode on the CPU")
	default:
		add(true, "ffmpeg", "version "+caps.FFmpegVersion+" with NVENC and CUDA support. Use “Test the GPU” to prove the card works.")
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

// gpuTest really encodes and decodes a short clip on the GPU. It takes a few seconds,
// so it only runs on request.
func (s *Server) gpuTest(w http.ResponseWriter, r *http.Request) {
	c, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	writeJSON(w, http.StatusOK, s.tools.TestGPU(c))
}
