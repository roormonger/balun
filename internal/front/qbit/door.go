// Package qbit is the emulated qBittorrent API that the media manager talks to.
//
// Phase 1: pure passthrough. Only login/logout are answered locally (the manager
// authenticates against us with the credentials set in the GUI); every other call
// is forwarded to the real qBittorrent and logged, so the log page shows which
// endpoints the manager actually uses.
package qbit

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	backend "balun/internal/backend/qbit"
	"balun/internal/config"
	"balun/internal/front/frontutil"
	"balun/internal/report"
	"balun/internal/store"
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
	rep  *report.Reporter

	stopped   map[string]string // per client: the state of a finished, no longer seeding download
	stoppedAt map[string]time.Time

	mu       sync.Mutex
	sessions map[string]time.Time
}

// New creates the front door.
func New(cfg *config.Service, prov *backend.Provider, st *store.Store) *Door {
	return &Door{cfg: cfg, prov: prov, st: st, sessions: map[string]time.Time{}, stopped: map[string]string{}, stoppedAt: map[string]time.Time{}}
}

// SetReporter makes the door report progress that includes the transcode (see package report).
func (d *Door) SetReporter(r *report.Reporter) { d.rep = r }

// ServeHTTP implements http.Handler.
func (d *Door) ServeHTTP(rw http.ResponseWriter, r *http.Request) {
	start := time.Now()
	w := &frontutil.StatusWriter{ResponseWriter: rw}

	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	if err != nil {
		http.Error(w, "request body too large or unreadable", http.StatusBadRequest)
		d.log(r, w.Status, start, "bad body", "")
		return
	}

	// "/<id>/api/v2/..." is the way to reach one particular qBittorrent when there are several.
	id, rest := d.route(r.URL.Path)
	if id != "" {
		r2 := *r
		u := *r.URL
		u.Path, u.RawPath = rest, ""
		r2.URL = &u
		r = &r2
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
	case !d.validSession(r) && !d.validBearer(r):
		http.Error(w, "Forbidden", http.StatusForbidden)
		note = "no session"
	default:
		note = "passthrough"
		detail = frontutil.Summarize(r, body)
		if msg := d.forward(w, r, body, id); msg != "" {
			note = msg
		}
	}
	if id != "" {
		note += " (" + id + ")"
	}
	d.log(r, w.Status, start, note, detail)
}

// route splits a leading download client id off the path. Without one, requests go to the first
// enabled qBittorrent.
func (d *Door) route(p string) (id, rest string) {
	first, after, found := strings.Cut(strings.TrimPrefix(p, "/"), "/")
	if found && first != "api" {
		if _, ok := d.cfg.Get().QbitByID(first); ok {
			return first, "/" + after
		}
	}
	return "", p
}

func (d *Door) log(r *http.Request, status int, start time.Time, note, detail string) {
	_ = d.st.AddRequest(store.RequestLog{
		Source: Source,
		Method: r.Method,
		Path:   r.URL.Path,
		Query:  frontutil.Truncate(r.URL.RawQuery, 300),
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
	detail = "username=" + frontutil.Truncate(user, 40)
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

// validBearer accepts "Authorization: Bearer <key>" with the emulated API key, the way
// qBittorrent 5.2 and newer let clients sign in without a login.
func (d *Door) validBearer(r *http.Request) bool {
	want := d.cfg.Get().Emulated.APIKey
	if want == "" {
		return false
	}
	h := r.Header.Get("Authorization")
	given, ok := strings.CutPrefix(h, "Bearer ")
	return ok && subtle.ConstantTimeCompare([]byte(given), []byte(want)) == 1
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
func (d *Door) forward(w http.ResponseWriter, r *http.Request, body []byte, id string) string {
	var cl *backend.Client
	var err error
	if id == "" {
		cl, err = d.prov.Client()
	} else {
		cl, err = d.prov.ByID(id)
	}
	if err != nil {
		http.Error(w, "backend not configured: "+err.Error(), http.StatusServiceUnavailable)
		return "backend: " + err.Error()
	}
	cid := id
	if cid == "" {
		cid = d.prov.DefaultID()
	}
	reporting := d.rep != nil && d.rep.On()
	if reporting && r.Method == http.MethodPost && r.URL.Path == "/api/v2/torrents/delete" {
		// Removing the results that were imported is not removing the real download.
		var rest bool
		if body, rest = d.withoutOurs(body, cid); !rest {
			w.WriteHeader(http.StatusOK)
			return "removed the results; the real download is kept"
		}
	}
	resp, err := cl.Do(r.Context(), r.Method, r.URL.RequestURI(), r.Header, body)
	if err != nil {
		http.Error(w, "backend error: "+err.Error(), http.StatusBadGateway)
		return "backend error: " + frontutil.Truncate(err.Error(), 120)
	}
	defer resp.Body.Close()
	var patched []byte
	if reporting && resp.StatusCode == http.StatusOK {
		switch r.URL.Path {
		case "/api/v2/torrents/info":
			if raw, err := io.ReadAll(io.LimitReader(resp.Body, maxBodyBytes)); err == nil {
				if patched = d.patchTorrents(raw, cid, d.stoppedState(r.Context(), cl, cid)); patched == nil {
					patched = raw // read it, so send what was read
				}
			}
		case "/api/v2/sync/maindata":
			// Sending this on unchanged would tell the app a torrent is done before its transcode
			// is, so when it cannot be rewritten the app is left to ask again.
			raw, err := io.ReadAll(io.LimitReader(resp.Body, maxBodyBytes))
			if err == nil {
				var list []byte
				if list, err = torrentList(r.Context(), cl); err == nil {
					patched, err = d.patchMainData(raw, list, cid, d.stoppedState(r.Context(), cl, cid))
				}
			}
			if err != nil {
				http.Error(w, "backend error: "+err.Error(), http.StatusBadGateway)
				return "backend error: " + frontutil.Truncate(err.Error(), 120)
			}
		case "/api/v2/torrents/files":
			patched = d.patchFiles(r.URL.Query().Get("hash"), cid)
		case "/api/v2/torrents/properties":
			if raw, err := io.ReadAll(io.LimitReader(resp.Body, maxBodyBytes)); err == nil {
				if patched = d.patchProperties(raw, r.URL.Query().Get("hash"), cid); patched == nil {
					patched = raw
				}
			}
		}
	}
	for k, vv := range resp.Header {
		if backend.SkipHeader(k) || strings.EqualFold(k, "Set-Cookie") { // never leak the real client's session
			continue
		}
		if patched != nil && strings.EqualFold(k, "Content-Length") {
			continue
		}
		for _, v := range vv {
			w.Header().Add(k, v)
		}
	}
	if patched != nil {
		w.Header().Set("Content-Length", strconv.Itoa(len(patched)))
		w.WriteHeader(resp.StatusCode)
		_, _ = w.Write(patched)
		return ""
	}
	if resp.ContentLength >= 0 {
		w.Header().Set("Content-Length", strconv.FormatInt(resp.ContentLength, 10))
	}
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, resp.Body)
	return ""
}

// torrentList reads the real client's whole torrent list.
func torrentList(ctx context.Context, cl *backend.Client) ([]byte, error) {
	resp, err := cl.Do(ctx, http.MethodGet, "/api/v2/torrents/info", nil, nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("the torrent list answered HTTP %d", resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, maxBodyBytes))
}
