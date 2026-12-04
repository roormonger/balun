// Package web serves the GUI: a JSON API under /api and the built React app
// (embedded from dist/, produced by `npm run build` in the web/ folder).
package web

import (
	"context"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"strconv"
	"strings"
	"sync"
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
	"balun/internal/origin"
	"balun/internal/report"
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
	rep      *report.Reporter
	auth     *auth.Service
	origins  *origin.Resolver

	installsMu sync.Mutex // the remembered installs in the connected apps
}

// New builds the GUI server. backendAddr is the listen address of the emulated qBittorrent and
// SABnzbd (used only to tell the user which port to give the connected apps).
func New(cfg *config.Service, st *store.Store, prov *backend.Provider, sabProv *sabbackend.Provider, backendAddr string) (*Server, error) {
	sub, err := fs.Sub(distFS, "dist")
	if err != nil {
		return nil, err
	}
	s := &Server{cfg: cfg, st: st, prov: prov, sabProv: sabProv, static: sub, tools: ffmpeg.FromEnv()}
	s.origins = origin.NewResolver(cfg)
	s.manual = manual.New(cfg, st, s.tools)
	s.rep = report.New(cfg, st, s.manual)
	if s.auth, err = auth.New(st, os.Getenv("GUI_PASSWORD")); err != nil {
		return nil, err
	}
	if _, port, err := net.SplitHostPort(backendAddr); err == nil {
		s.backPort = port
	}
	return s, nil
}

// Reporter decides what the emulated download clients tell the connected apps about a download. The
// emulated clients and the Dashboard share it, so the Dashboard shows what the apps were told.
func (s *Server) Reporter() *report.Reporter { return s.rep }

// Origins tells which connected app sent a download and what it is for. The watcher shares it.
func (s *Server) Origins() *origin.Resolver { return s.origins }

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
	mux.HandleFunc("GET /api/poster/{app}/{id}/{media}", s.poster)
	mux.HandleFunc("GET /api/overview/{app}/{id}/{media}", s.overview)
	mux.HandleFunc("GET /api/stats", s.stats)
	mux.HandleFunc("GET /api/clients", s.clients)
	mux.HandleFunc("POST /api/clients/{kind}/test", s.testClient)
	mux.HandleFunc("PUT /api/clients/{kind}/{id}", s.saveClient)
	mux.HandleFunc("PUT /api/clients/{kind}/{id}/enabled", s.setClientEnabled)
	mux.HandleFunc("PUT /api/clients/{kind}/{id}/pathmap", s.savePathMap)
	mux.HandleFunc("DELETE /api/clients/{kind}/{id}", s.deleteClient)
	mux.HandleFunc("PUT /api/clients/emulated-sab", s.saveEmulatedSab)
	mux.HandleFunc("GET /api/holyarrs", s.getHolyArrs)
	mux.HandleFunc("PUT /api/holyarrs", s.saveHolyArrs)
	mux.HandleFunc("POST /api/holyarrs/test", s.testHolyArrs)
	mux.HandleFunc("POST /api/holyarrs/downloader", s.installDownloader)
	mux.HandleFunc("GET /api/apps", s.listApps)
	mux.HandleFunc("POST /api/apps/{kind}/test", s.testApp)
	mux.HandleFunc("PUT /api/apps/{kind}/{id}", s.saveApp)
	mux.HandleFunc("DELETE /api/apps/{kind}/{id}", s.deleteApp)
	mux.HandleFunc("POST /api/apps/{kind}/{id}/downloader", s.installApp)
	mux.HandleFunc("POST /api/paths/check", s.checkPaths)
	mux.HandleFunc("PUT /api/clients/emulated", s.saveEmulated)
	mux.HandleFunc("GET /api/profiles", s.getProfiles)
	mux.HandleFunc("POST /api/profiles", s.addProfile)
	mux.HandleFunc("PUT /api/profiles/{id}", s.putProfile)
	mux.HandleFunc("GET /api/queue", s.getQueue)
	mux.HandleFunc("PUT /api/queue", s.putQueue)
	mux.HandleFunc("GET /api/progress", s.getProgress)
	mux.HandleFunc("PUT /api/progress", s.putProgress)
	mux.HandleFunc("GET /api/scope", s.getScope)
	mux.HandleFunc("PUT /api/scope", s.putScope)
	mux.HandleFunc("GET /api/cleanup", s.getCleanup)
	mux.HandleFunc("PUT /api/cleanup", s.putCleanup)
	mux.HandleFunc("PUT /api/profiles/{id}/enabled", s.setProfileEnabled)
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
	mux.HandleFunc("GET /api/manual/jobs/{id}/media", s.mediaManual)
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
	Client     string  `json:"client"` // qbit | sab
	ClientID   string  `json:"clientId"`
	ClientName string  `json:"clientName"`
	ID         string  `json:"hash"`
	Name       string  `json:"name"`
	Category   string  `json:"category"`
	State      string  `json:"state"`
	Progress   float64 `json:"progress"`
	Size       int64   `json:"size"`
	DLSpeed    int64   `json:"dlspeed"`
	Profile    string  `json:"profile"`
	ProfileID  string  `json:"profileId"`
	// What the connected apps are told: a progress (null when it is the real one, passed through)
	// and, in a few words, why.
	// Arr is what the app that sent the download says about it, when one does.
	Arr           *origin.Origin `json:"arr,omitempty"`
	Reported      *float64       `json:"reported"`
	ReportedState string         `json:"reportedState"` // passthrough | downloading | transcoding | ready | failed | removed
}

// reported fills in what the connected apps are told about a download.
func (s *Server) reported(j *job, done bool) {
	j.ReportedState = "passthrough"
	d := s.rep.Decide(j.Client, j.ClientID, j.ID, j.Category, j.Progress, done)
	set := func(state string, p float64) {
		j.ReportedState, j.Reported = state, &p
	}
	switch d.Mode {
	case report.Downloading:
		set("downloading", d.Progress)
	case report.Processing:
		set("transcoding", d.Progress)
	case report.Published:
		set("ready", 1)
	case report.Failed:
		j.ReportedState = "failed"
	case report.Hide:
		j.ReportedState = "removed"
	}
}

// jobs lists only the downloads in a category that an automatic profile that is on watches: those
// are the ones this app will transcode. Everything else in the download clients is not our concern.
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

	qcls, scls := s.prov.All(), s.sabProv.All()
	out.Configured = len(qcls) > 0 || len(scls) > 0
	if !out.Configured {
		errs = append(errs, backend.ErrNotConfigured.Error())
	}
	for _, p := range s.cfg.ActiveProfiles() { // only automatic profiles that are on follow downloads
		if p.Category != "" {
			for _, nc := range qcls {
				ts, err := nc.Client.TorrentsInCategory(c, p.Category)
				if err != nil {
					errs = append(errs, nc.Name+": "+err.Error())
				}
				for _, t := range ts {
					j := job{Client: "qbit", ClientID: nc.ID, ClientName: nc.Name, ID: t.Hash, Name: t.Name, Category: t.Category, State: t.State,
						Progress: t.Progress, Size: t.Size, DLSpeed: t.DLSpeed, Profile: p.Name, ProfileID: p.ID}
					s.reported(&j, report.QbitDone(t.State, t.Progress))
					out.Jobs = append(out.Jobs, j)
				}
			}
		}
		if p.SabCategory != "" {
			for _, nc := range scls {
				js, err := nc.Client.JobsInCategory(c, p.SabCategory)
				if err != nil {
					errs = append(errs, nc.Name+": "+err.Error())
				}
				for _, sj := range js {
					j := job{Client: "sab", ClientID: nc.ID, ClientName: nc.Name, ID: sj.ID, Name: sj.Name, Category: sj.Category, State: sj.State,
						Progress: sj.Progress, Size: sj.Size, Profile: p.Name, ProfileID: p.ID}
					s.reported(&j, sj.Done && sj.Storage != "")
					out.Jobs = append(out.Jobs, j)
				}
			}
		}
	}
	for i := range out.Jobs {
		out.Jobs[i].Arr = s.origins.Find(c, out.Jobs[i].ID)
	}
	out.Error = strings.Join(errs, "; ")
	writeJSON(w, http.StatusOK, out)
}

// poster passes on the poster of a show or movie from the app that sent the download.
func (s *Server) poster(w http.ResponseWriter, r *http.Request) {
	media, err := strconv.Atoi(r.PathValue("media"))
	if err != nil || media <= 0 {
		writeErr(w, http.StatusNotFound, "no such poster")
		return
	}
	c, cancel := ctx(r)
	defer cancel()
	b, ct, err := s.origins.Poster(c, r.PathValue("app"), r.PathValue("id"), media)
	if err != nil {
		log.Printf("poster: %s title %s: %v", r.PathValue("app"), r.PathValue("media"), err)
		writeErr(w, http.StatusNotFound, "no such poster")
		return
	}
	sum := sha256.Sum256(b)
	etag := `"` + hex.EncodeToString(sum[:8]) + `"`
	w.Header().Set("ETag", etag)
	w.Header().Set("Cache-Control", "private, max-age=604800")
	if r.Header.Get("If-None-Match") == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Content-Type", ct)
	_, _ = w.Write(b)
}

// overview passes on the summary of a show or movie from the app that sent the download.
func (s *Server) overview(w http.ResponseWriter, r *http.Request) {
	media, err := strconv.Atoi(r.PathValue("media"))
	if err != nil || media <= 0 {
		writeErr(w, http.StatusNotFound, "no such title")
		return
	}
	c, cancel := ctx(r)
	defer cancel()
	text, err := s.origins.Overview(c, r.PathValue("app"), r.PathValue("id"), media)
	if err != nil {
		writeErr(w, http.StatusNotFound, "no summary")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"overview": text})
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
	reqs, err := s.st.ListRequestsFor(source, 2000)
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

	// Every saved download client, each asked once; the profiles' categories are checked against
	// what all the clients of a kind have together.
	qcats, scats := categoryList{Names: []string{}}, categoryList{Names: []string{}}
	for _, q := range cfg.Qbits {
		name := "Real " + q.Name
		if !q.Active() {
			add(true, name, "disabled")
			continue
		}
		cl, err := s.prov.ByID(q.ID)
		if err != nil {
			add(false, name, err.Error())
			continue
		}
		c, cancel := ctx(r)
		if v, err := cl.Version(c); err != nil {
			add(false, name, err.Error())
		} else {
			add(true, name, "connected, version "+v)
			cats, err := cl.Categories(c)
			qcats.merge(q.Name, cats, err)
		}
		cancel()
	}
	if len(qcats.Errors) > 0 {
		add(false, "qBittorrent categories", strings.Join(qcats.Errors, " "))
	}
	if qcats.Connected > 0 {
		s.profileHealth(qcats, add)
	}
	for _, sb := range cfg.Sabs {
		name := "Real " + sb.Name
		if !sb.Active() {
			add(true, name, "disabled")
			continue
		}
		cl, err := s.sabProv.ByID(sb.ID)
		if err != nil {
			add(false, name, err.Error())
			continue
		}
		c, cancel := ctx(r)
		if v, err := cl.Version(c); err != nil {
			add(false, name, err.Error())
		} else {
			add(true, name, "connected, version "+v)
			cats, err := cl.Categories(c)
			scats.merge(sb.Name, cats, err)
		}
		cancel()
	}
	if len(scats.Errors) > 0 {
		add(false, "SABnzbd categories", strings.Join(scats.Errors, " "))
	}
	if scats.Connected > 0 {
		s.sabProfileHealth(scats, add)
	}
	if len(cfg.Sabs) > 0 {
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
		for _, a := range cfg.Apps(k) {
			if a.URL == "" {
				continue
			}
			c, cancel := ctx(r)
			if ac, err := arr.New(arr.Kind(k), a.URL, a.APIKey); err != nil {
				add(false, a.Name, err.Error())
			} else if rep := ac.Check(c); rep.Connected {
				add(true, a.Name, "connected"+map[bool]string{true: ", version " + rep.Version, false: ""}[rep.Version != ""])
			} else {
				add(false, a.Name, rep.Error)
			}
			cancel()
		}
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
