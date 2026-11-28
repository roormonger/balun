// Package web serves the GUI: a JSON API under /api and the built React app
// (embedded from dist/, produced by `npm run build` in the web/ folder).
package web

import (
	"context"
	"embed"
	"encoding/json"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"

	backend "holytranscode/internal/backend/qbit"
	"holytranscode/internal/config"
	"holytranscode/internal/ffmpeg"
	front "holytranscode/internal/front/qbit"
	"holytranscode/internal/pathmap"
	"holytranscode/internal/store"
)

//go:embed all:dist
var distFS embed.FS

// Server serves the GUI and its API.
type Server struct {
	cfg       *config.Service
	st        *store.Store
	prov      *backend.Provider
	frontPort string
	static    fs.FS
	tools     *ffmpeg.Tools
}

// New builds the GUI server. frontAddr is the listen address of the emulated
// qBittorrent (used only to tell the user which port to give HolyArrs).
func New(cfg *config.Service, st *store.Store, prov *backend.Provider, frontAddr string) (*Server, error) {
	sub, err := fs.Sub(distFS, "dist")
	if err != nil {
		return nil, err
	}
	s := &Server{cfg: cfg, st: st, prov: prov, static: sub, tools: ffmpeg.FromEnv()}
	if _, port, err := net.SplitHostPort(frontAddr); err == nil {
		s.frontPort = port
	}
	return s, nil
}

// Handler returns the GUI's http.Handler.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/jobs", s.jobs)
	mux.HandleFunc("GET /api/clients", s.clients)
	mux.HandleFunc("PUT /api/clients/qbit", s.saveQbit)
	mux.HandleFunc("POST /api/clients/qbit/test", s.testQbit)
	mux.HandleFunc("PUT /api/clients/pathmap", s.savePathMap)
	mux.HandleFunc("POST /api/paths/check", s.checkPaths)
	mux.HandleFunc("PUT /api/clients/emulated", s.saveEmulated)
	mux.HandleFunc("PUT /api/clients/category", s.saveCategory)
	mux.HandleFunc("POST /api/clients/category", s.createCategory)
	mux.HandleFunc("GET /api/transcode", s.getTranscode)
	mux.HandleFunc("PUT /api/transcode", s.putTranscode)
	mux.HandleFunc("GET /api/requests", s.requests)
	mux.HandleFunc("GET /api/health", s.health)
	mux.HandleFunc("POST /api/gpu/test", s.gpuTest)
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeErr(w, http.StatusNotFound, "no such API endpoint")
	})
	mux.HandleFunc("/", s.spa)
	return sameOrigin(mux)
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

// jobs lists only the downloads in the category chosen during setup: those are
// the ones this app will transcode. Everything else in qBittorrent is not our concern.
func (s *Server) jobs(w http.ResponseWriter, r *http.Request) {
	out := struct {
		Configured bool              `json:"configured"`
		Category   string            `json:"category"`
		Error      string            `json:"error,omitempty"`
		Jobs       []backend.Torrent `json:"jobs"`
	}{Category: s.cfg.Get().Qbit.Category, Jobs: []backend.Torrent{}}

	cl, err := s.prov.Client()
	if err != nil {
		out.Error = err.Error()
		writeJSON(w, http.StatusOK, out)
		return
	}
	out.Configured = true
	if out.Category == "" { // setup is incomplete: nothing is being tracked yet
		writeJSON(w, http.StatusOK, out)
		return
	}
	c, cancel := ctx(r)
	defer cancel()
	ts, err := cl.TorrentsInCategory(c, out.Category)
	if err != nil {
		out.Error = err.Error()
	} else {
		out.Jobs = ts
	}
	writeJSON(w, http.StatusOK, out)
}

// ---- client setup ------------------------------------------------------

type clientsView struct {
	Qbit struct {
		URL             string         `json:"url"`
		Username        string         `json:"username"`
		HasPassword     bool           `json:"hasPassword"`
		Connected       bool           `json:"connected"`
		Version         string         `json:"version"`
		ConnError       string         `json:"connError"`
		Categories      []string       `json:"categories"`
		CategoryError   string         `json:"categoryError"`
		Category        string         `json:"category"`
		CategoryMissing bool           `json:"categoryMissing"`
		PathMap         []pathmap.Rule `json:"pathMap"`
	} `json:"qbit"`
	Emulated struct {
		Username    string `json:"username"`
		HasPassword bool   `json:"hasPassword"`
	} `json:"emulated"`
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
	v.Qbit.HasPassword = cfg.Qbit.Password != ""
	v.Qbit.Category = cfg.Qbit.Category
	v.Qbit.Categories = []string{}
	v.Qbit.PathMap = append([]pathmap.Rule{}, cfg.Qbit.PathMap...)
	v.Emulated.Username = cfg.Emulated.Username
	v.Emulated.HasPassword = cfg.Emulated.Password != ""
	v.Front.Port = s.frontPort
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
			if cats, err := cl.Categories(c); err != nil {
				v.Qbit.CategoryError = err.Error()
			} else {
				v.Qbit.Categories = cats
				if cfg.Qbit.Category != "" {
					v.Qbit.CategoryMissing = true
					for _, n := range cats {
						if n == cfg.Qbit.Category {
							v.Qbit.CategoryMissing = false
						}
					}
				}
			}
		}
	}
	v.SetupDone = v.Qbit.Connected && cfg.Qbit.Category != "" && !v.Qbit.CategoryMissing &&
		cfg.Emulated.Username != "" && cfg.Emulated.Password != ""
	return v
}

func (s *Server) clients(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.buildClients(r))
}

type qbitForm struct {
	URL      string `json:"url"`
	Username string `json:"username"`
	Password string `json:"password"`
}

// resolve fills a blank password from the saved settings ("keep the saved one").
func (f *qbitForm) resolve(saved config.Qbit) {
	f.URL = strings.TrimSpace(f.URL)
	f.Username = strings.TrimSpace(f.Username)
	if f.Password == "" {
		f.Password = saved.Password
	}
}

func (s *Server) testQbit(w http.ResponseWriter, r *http.Request) {
	var f qbitForm
	if !readJSON(w, r, &f) {
		return
	}
	f.resolve(s.cfg.Get().Qbit)
	cl, err := backend.New(f.URL, f.Username, f.Password)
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
	f.resolve(s.cfg.Get().Qbit)
	if _, err := backend.New(f.URL, f.Username, f.Password); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	err := s.cfg.Update(func(c *config.Settings) {
		changed := strings.TrimRight(f.URL, "/") != c.Qbit.URL
		c.Qbit.URL, c.Qbit.Username, c.Qbit.Password = f.URL, f.Username, f.Password
		if changed {
			c.Qbit.Category = "" // categories belong to one specific client: pick again
		}
	})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "could not save: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.buildClients(r))
}

func (s *Server) saveEmulated(w http.ResponseWriter, r *http.Request) {
	var f struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if !readJSON(w, r, &f) {
		return
	}
	f.Username = strings.TrimSpace(f.Username)
	if f.Password == "" {
		f.Password = s.cfg.Get().Emulated.Password
	}
	if f.Username == "" {
		writeErr(w, http.StatusBadRequest, "username is required")
		return
	}
	if f.Password == "" {
		writeErr(w, http.StatusBadRequest, "password is required")
		return
	}
	if err := s.cfg.Update(func(c *config.Settings) { c.Emulated.Username, c.Emulated.Password = f.Username, f.Password }); err != nil {
		writeErr(w, http.StatusInternalServerError, "could not save: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.buildClients(r))
}

func (s *Server) saveCategory(w http.ResponseWriter, r *http.Request) {
	var f struct {
		Category string `json:"category"`
	}
	if !readJSON(w, r, &f) {
		return
	}
	cl, err := s.prov.Client()
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	c, cancel := ctx(r)
	defer cancel()
	cats, err := cl.Categories(c)
	if err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	found := false
	for _, n := range cats { // only accept a category that really exists
		found = found || n == f.Category
	}
	if !found {
		writeErr(w, http.StatusBadRequest, "that category does not exist in qBittorrent")
		return
	}
	if err := s.cfg.Update(func(c *config.Settings) { c.Qbit.Category = f.Category }); err != nil {
		writeErr(w, http.StatusInternalServerError, "could not save: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.buildClients(r))
}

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
	if err := s.cfg.Update(func(c *config.Settings) { c.Qbit.Category = f.Name }); err != nil {
		writeErr(w, http.StatusInternalServerError, "created, but could not save: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.buildClients(r))
}

// ---- transcode settings -----------------------------------------------

type transcodeView struct {
	Settings config.Transcode `json:"settings"`
	Defaults config.Transcode `json:"defaults"`
}

func (s *Server) getTranscode(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, transcodeView{Settings: s.cfg.Transcode(), Defaults: config.DefaultTranscode()})
}

func (s *Server) putTranscode(w http.ResponseWriter, r *http.Request) {
	var t config.Transcode
	if !readJSON(w, r, &t) {
		return
	}
	if err := s.cfg.SetTranscode(t); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, transcodeView{Settings: s.cfg.Transcode(), Defaults: config.DefaultTranscode()})
}

// ---- request log -------------------------------------------------------

func (s *Server) requests(w http.ResponseWriter, r *http.Request) {
	eps, err := s.st.EndpointSummaries(front.Source)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	reqs, err := s.st.ListRequests(200)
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
	if err != nil {
		add(false, "Real qBittorrent", err.Error())
	} else {
		c, cancel := ctx(r)
		defer cancel()
		if v, err := cl.Version(c); err != nil {
			add(false, "Real qBittorrent", err.Error())
		} else {
			add(true, "Real qBittorrent", "connected, version "+v)
			switch cats, err := cl.Categories(c); {
			case err != nil:
				add(false, "Category", err.Error())
			case cfg.Qbit.Category == "":
				add(false, "Category", "none selected: nothing will be processed. Pick one under Download clients.")
			default:
				found := false
				for _, n := range cats {
					found = found || n == cfg.Qbit.Category
				}
				if found {
					add(true, "Category", "“"+cfg.Qbit.Category+"” exists in qBittorrent")
				} else {
					add(false, "Category", "“"+cfg.Qbit.Category+"” no longer exists in qBittorrent; pick again")
				}
			}
		}
	}
	if cfg.Emulated.Username == "" || cfg.Emulated.Password == "" {
		add(false, "Emulated qBittorrent", "credentials for HolyArrs are not set; logins will be refused")
	} else {
		add(true, "Emulated qBittorrent", "credentials set; listening on port "+s.frontPort)
	}
	caps := s.tools.Capabilities()
	switch {
	case caps.Error != "":
		add(false, "ffmpeg", caps.Error)
	case !caps.HEVCNvenc:
		add(false, "ffmpeg", "version "+caps.FFmpegVersion+" has no NVENC (hevc_nvenc) encoder, so GPU encoding is not possible with it")
	case !caps.CUDA:
		add(false, "ffmpeg", "version "+caps.FFmpegVersion+" has no CUDA decoding")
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
