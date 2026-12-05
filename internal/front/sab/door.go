// Package sab is the emulated SABnzbd API that the media manager talks to.
//
// Like the qBittorrent door, this is a passthrough for now: the manager authenticates
// against us with the API key set in the GUI, and every call is forwarded to the real
// SABnzbd with the real key swapped in (the real key never leaves this app). Every call
// is logged, so the log page shows which API modes the manager actually uses.
package sab

import (
	"crypto/subtle"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	backend "balun/internal/backend/sab"
	"balun/internal/config"
	"balun/internal/front/frontutil"
	"balun/internal/report"
	"balun/internal/store"
)

// Source is the value stored in the request log for this front door.
const Source = "sab-front"

const maxBodyBytes = 64 << 20

// Door is the http.Handler for the emulated SABnzbd.
type Door struct {
	cfg  *config.Service
	prov *backend.Provider
	st   *store.Store
	rep  *report.Reporter

	mu   sync.Mutex
	held map[string]heldSlot // queue entries shown for downloads being transcoded, by client and id
}

// SetReporter makes the door report progress that includes the transcode (see package report).
func (d *Door) SetReporter(r *report.Reporter) { d.rep = r }

// New creates the front door.
func New(cfg *config.Service, prov *backend.Provider, st *store.Store) *Door {
	return &Door{cfg: cfg, prov: prov, st: st}
}

// apiPath reports whether the path is SABnzbd's API (with or without its usual /sabnzbd base).
func apiPath(p string) bool {
	p = strings.TrimRight(p, "/")
	return p == "/api" || p == "/sabnzbd/api"
}

// route splits a leading download client id off the path ("/<id>/api", "/<id>/sabnzbd/api"): it
// is the way to reach one particular SABnzbd when there are several. Without one, requests go
// to the first enabled SABnzbd.
func (d *Door) route(p string) (id, rest string) {
	first, after, found := strings.Cut(strings.TrimPrefix(p, "/"), "/")
	if found && first != "api" && first != "sabnzbd" {
		if _, ok := d.cfg.Get().SabByID(first); ok && apiPath("/"+after) {
			return first, "/" + after
		}
	}
	return "", p
}

// ServeHTTP implements http.Handler.
func (d *Door) ServeHTTP(rw http.ResponseWriter, r *http.Request) {
	start := time.Now()
	w := &frontutil.StatusWriter{ResponseWriter: rw}

	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	if err != nil {
		http.Error(w, "request body too large or unreadable", http.StatusBadRequest)
		d.log(r, "", w.Status, start, "bad body", "")
		return
	}

	id, rest := d.route(r.URL.Path)
	if id != "" {
		r2 := *r
		u := *r.URL
		u.Path, u.RawPath = rest, ""
		r2.URL = &u
		r = &r2
	}

	// SABnzbd reads its parameters from the query and from the body's form fields.
	params := r.URL.Query()
	for k, vv := range frontutil.FormFields(r.Header.Get("Content-Type"), body) {
		if !params.Has(k) {
			params[k] = vv
		}
	}
	mode := params.Get("mode")

	note, detail := "", ""
	switch {
	case !apiPath(r.URL.Path):
		http.NotFound(w, r)
		note = "not an API path"
	case mode == "auth":
		// Answered here so the real SABnzbd's own sign-in setup is not revealed.
		writeJSON(w, http.StatusOK, `{"auth": "apikey"}`)
		note = "emulated"
	case mode != "version" && !d.keyOK(params.Get("apikey")):
		note = "api key refused"
		if d.cfg.Get().EmulatedSab.APIKey == "" {
			note = "api key refused: emulated key not set in the GUI"
		}
		writeJSON(w, http.StatusForbidden, `{"status": false, "error": "API Key Incorrect"}`)
	default:
		note = "passthrough"
		detail = describe(r, body)
		if msg := d.forward(w, r, body, id); msg != "" {
			note = msg
		}
	}
	if id != "" {
		note += " (" + id + ")"
	}
	d.log(r, mode, w.Status, start, note, detail)
}

func writeJSON(w http.ResponseWriter, status int, body string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write([]byte(body))
}

func (d *Door) keyOK(given string) bool {
	want := d.cfg.Get().EmulatedSab.APIKey
	return want != "" && subtle.ConstantTimeCompare([]byte(given), []byte(want)) == 1
}

// forward relays the request to the real SABnzbd. It returns a non-empty note only
// when something went wrong.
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
	query := r.URL.Query()
	if d.rep != nil && d.rep.On() {
		cid := id
		if cid == "" {
			cid = d.prov.DefaultID()
		}
		// Removing the results that were imported is not removing the real download.
		var rest bool
		if query, rest = d.withoutOurs(query, cid); !rest {
			writeJSON(w, http.StatusOK, `{"status": true}`)
			return "removed the results; the real download is kept"
		}
		// An app that passes the history's change counter is told "nothing changed" until the real
		// SABnzbd's history moves, and a transcode finishing does not move it: the download would
		// stay missing from the app's copy of the history. So the whole history is always asked for.
		if query.Get("mode") == "history" {
			query.Del("last_history_update")
		}
	}
	resp, err := cl.Forward(r.Context(), r.Method, query, r.Header, body)
	if err != nil {
		http.Error(w, "backend error: "+err.Error(), http.StatusBadGateway)
		return "backend error: " + frontutil.Truncate(err.Error(), 120)
	}
	defer resp.Body.Close()
	var patched []byte
	if mode := r.URL.Query().Get("mode"); (mode == "queue" || mode == "history") && resp.StatusCode == http.StatusOK && d.rep != nil && d.rep.On() {
		if raw, err := io.ReadAll(io.LimitReader(resp.Body, maxBodyBytes)); err == nil {
			cid := id
			if cid == "" {
				cid = d.prov.DefaultID()
			}
			if mode == "queue" {
				patched = d.patchQueue(r.Context(), cl, raw, cid)
			} else {
				patched = d.patchHistory(raw, cid)
			}
			if patched == nil {
				patched = raw // read it, so send what was read
			}
		}
	}
	for k, vv := range resp.Header {
		if backend.SkipHeader(k) { // never leak the real SABnzbd's session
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

// log records a request. SABnzbd has one endpoint and chooses the action with ?mode=, so
// the mode is part of the logged path: that is what makes the endpoint summary useful.
func (d *Door) log(r *http.Request, mode string, status int, start time.Time, note, detail string) {
	path := r.URL.Path
	if mode != "" {
		path += " [mode=" + frontutil.Truncate(mode, 40) + "]"
	}
	_ = d.st.AddRequest(store.RequestLog{
		Source: Source,
		Method: r.Method,
		Path:   path,
		Query:  safeQuery(r.URL.Query()),
		Status: status,
		MS:     time.Since(start).Milliseconds(),
		Note:   note,
		Detail: detail,
	})
}

// safeQuery renders a query for the log without secrets: the API key is hidden, and for
// addurl the "name" parameter (an NZB link that can carry the indexer's key) is reduced
// to its length.
func safeQuery(q url.Values) string {
	keys := make([]string, 0, len(q))
	for k := range q {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	mode := q.Get("mode")
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		v := q.Get(k)
		switch {
		case strings.EqualFold(k, "apikey"), strings.EqualFold(k, "ma_password"), strings.EqualFold(k, "ma_username"), strings.EqualFold(k, "nzbkey"):
			v = "<hidden>"
		case k == "name" && mode == "addurl":
			v = "<" + strconv.Itoa(len(v)) + " chars>"
		default:
			v = frontutil.Truncate(v, 80)
		}
		parts = append(parts, k+"="+v)
	}
	return frontutil.Truncate(strings.Join(parts, "&"), 300)
}

func describe(r *http.Request, body []byte) string { return frontutil.Summarize(r, body) }
