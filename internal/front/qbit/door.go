// Package qbit is the emulated qBittorrent API that the media manager talks to.
//
// Phase 1: pure passthrough. Only login/logout are answered locally (the manager
// authenticates against us with the credentials set in the GUI); every other call
// is forwarded to the real qBittorrent and logged, so the log page shows which
// endpoints the manager actually uses.
package qbit

import (
	"bytes"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	backend "holytranscode/internal/backend/qbit"
	"holytranscode/internal/config"
	"holytranscode/internal/store"
)

// Source is the value stored in the request log for this front door.
const Source = "qbit-front"

const (
	sessionTTL   = time.Hour
	maxBodyBytes = 64 << 20
)

// Door is the http.Handler for the emulated qBittorrent.
type Door struct {
	cfg  *config.Service
	prov *backend.Provider
	st   *store.Store

	mu       sync.Mutex
	sessions map[string]time.Time
}

// New creates the front door.
func New(cfg *config.Service, prov *backend.Provider, st *store.Store) *Door {
	return &Door{cfg: cfg, prov: prov, st: st, sessions: map[string]time.Time{}}
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(code int) {
	w.status = code
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(b)
}

// ServeHTTP implements http.Handler.
func (d *Door) ServeHTTP(rw http.ResponseWriter, r *http.Request) {
	start := time.Now()
	w := &statusWriter{ResponseWriter: rw}

	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	if err != nil {
		http.Error(w, "request body too large or unreadable", http.StatusBadRequest)
		d.log(r, w.status, start, "bad body", "")
		return
	}

	note, detail := "", ""
	switch {
	case !strings.HasPrefix(r.URL.Path, "/api/v2/"):
		http.NotFound(w, r)
		note = "not an API path"
	case r.URL.Path == "/api/v2/auth/login":
		note, detail = d.handleLogin(w, r, body)
	case r.URL.Path == "/api/v2/auth/logout":
		d.dropSession(r)
		w.WriteHeader(http.StatusOK)
		note = "emulated"
	case !d.validSession(r):
		http.Error(w, "Forbidden", http.StatusForbidden)
		note = "no session"
	default:
		note = "passthrough"
		detail = summarize(r, body)
		if msg := d.forward(w, r, body); msg != "" {
			note = msg
		}
	}
	d.log(r, w.status, start, note, detail)
}

func (d *Door) log(r *http.Request, status int, start time.Time, note, detail string) {
	_ = d.st.AddRequest(store.RequestLog{
		Source: Source,
		Method: r.Method,
		Path:   r.URL.Path,
		Query:  truncate(r.URL.RawQuery, 300),
		Status: status,
		MS:     time.Since(start).Milliseconds(),
		Note:   note,
		Detail: detail,
	})
}

func (d *Door) handleLogin(w http.ResponseWriter, r *http.Request, body []byte) (note, detail string) {
	form, _ := url.ParseQuery(string(body))
	user, pass := form.Get("username"), form.Get("password")
	e := d.cfg.Get().Emulated
	ok := e.Username != "" && e.Password != "" &&
		subtle.ConstantTimeCompare([]byte(user), []byte(e.Username)) == 1 &&
		subtle.ConstantTimeCompare([]byte(pass), []byte(e.Password)) == 1
	detail = "username=" + truncate(user, 40)
	w.Header().Set("Content-Type", "text/plain; charset=UTF-8")
	if !ok {
		// qBittorrent answers 200 with "Fails." for bad credentials.
		_, _ = w.Write([]byte("Fails."))
		if e.Username == "" || e.Password == "" {
			return "login refused: emulated credentials not set in the GUI", detail
		}
		return "login failed", detail
	}
	tok := d.newSession()
	http.SetCookie(w, &http.Cookie{Name: "SID", Value: tok, Path: "/", HttpOnly: true, SameSite: http.SameSiteLaxMode})
	_, _ = w.Write([]byte("Ok."))
	return "login ok", detail
}

func (d *Door) newSession() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	tok := hex.EncodeToString(b)
	d.mu.Lock()
	defer d.mu.Unlock()
	now := time.Now()
	for k, exp := range d.sessions { // sweep expired sessions
		if now.After(exp) {
			delete(d.sessions, k)
		}
	}
	d.sessions[tok] = now.Add(sessionTTL)
	return tok
}

func (d *Door) validSession(r *http.Request) bool {
	c, err := r.Cookie("SID")
	if err != nil {
		return false
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	exp, ok := d.sessions[c.Value]
	if !ok || time.Now().After(exp) {
		delete(d.sessions, c.Value)
		return false
	}
	d.sessions[c.Value] = time.Now().Add(sessionTTL) // sliding expiry
	return true
}

func (d *Door) dropSession(r *http.Request) {
	if c, err := r.Cookie("SID"); err == nil {
		d.mu.Lock()
		delete(d.sessions, c.Value)
		d.mu.Unlock()
	}
}

// forward relays the request to the real qBittorrent. It returns a non-empty
// note only when something went wrong.
func (d *Door) forward(w http.ResponseWriter, r *http.Request, body []byte) string {
	cl, err := d.prov.Client()
	if err != nil {
		http.Error(w, "backend not configured: "+err.Error(), http.StatusServiceUnavailable)
		return "backend: " + err.Error()
	}
	resp, err := cl.Do(r.Context(), r.Method, r.URL.RequestURI(), r.Header, body)
	if err != nil {
		http.Error(w, "backend error: "+err.Error(), http.StatusBadGateway)
		return "backend error: " + truncate(err.Error(), 120)
	}
	defer resp.Body.Close()
	for k, vv := range resp.Header {
		if backend.SkipHeader(k) || strings.EqualFold(k, "Set-Cookie") { // never leak the real client's session
			continue
		}
		for _, v := range vv {
			w.Header().Add(k, v)
		}
	}
	if resp.ContentLength >= 0 {
		w.Header().Set("Content-Length", strconv.FormatInt(resp.ContentLength, 10))
	}
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, resp.Body)
	return ""
}

// summarize returns a short, secret-free description of a request body for the log.
// URLs/magnets are reduced to their length (they can carry tracker passkeys) and
// uploaded files to their name and size.
func summarize(r *http.Request, body []byte) string {
	if len(body) == 0 {
		return ""
	}
	mt, params, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	var parts []string
	switch {
	case mt == "application/x-www-form-urlencoded":
		form, err := url.ParseQuery(string(body))
		if err != nil {
			return "unparseable form"
		}
		keys := make([]string, 0, len(form))
		for k := range form {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			parts = append(parts, k+"="+safeValue(k, form.Get(k)))
		}
	case strings.HasPrefix(mt, "multipart/") && params["boundary"] != "":
		mr := multipart.NewReader(bytes.NewReader(body), params["boundary"])
		for i := 0; i < 50; i++ {
			p, err := mr.NextPart()
			if err != nil {
				break
			}
			data, _ := io.ReadAll(io.LimitReader(p, 1<<20))
			if p.FileName() != "" {
				parts = append(parts, p.FormName()+"=<file "+truncate(p.FileName(), 60)+", "+strconv.Itoa(len(data))+" bytes>")
			} else {
				parts = append(parts, p.FormName()+"="+safeValue(p.FormName(), string(data)))
			}
		}
	default:
		return mt + ", " + strconv.Itoa(len(body)) + " bytes"
	}
	return truncate(strings.Join(parts, " "), 600)
}

func safeValue(key, v string) string {
	switch strings.ToLower(key) {
	case "password", "urls", "url", "cookie":
		return "<" + strconv.Itoa(len(v)) + " chars>"
	}
	return truncate(v, 80)
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
