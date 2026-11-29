// Package sab is the adapter for the REAL SABnzbd API.
//
// UNVERIFIED against a live instance: the endpoint shapes below come from general
// knowledge of the SABnzbd API (mode=version, get_cats, queue, history). Testing on a
// real server must confirm them.
package sab

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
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

	"balun/internal/config"
)

// ErrNotConfigured means no real SABnzbd URL has been saved yet.
var ErrNotConfigured = errors.New("SABnzbd is not configured")

// Client talks to one real SABnzbd.
type Client struct {
	base string
	key  string
	hc   *http.Client
}

// New builds a client for the given SABnzbd address (with or without /sabnzbd) and API key.
func New(rawURL, apiKey string) (*Client, error) {
	rawURL = strings.TrimRight(strings.TrimSpace(rawURL), "/")
	if rawURL == "" {
		return nil, ErrNotConfigured
	}
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("invalid SABnzbd URL %q (use http://host:port)", rawURL)
	}
	return &Client{
		base: rawURL,
		key:  strings.TrimSpace(apiKey),
		hc: &http.Client{
			Timeout: 5 * time.Minute,
			// Pass redirects through to the caller instead of following them.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}, nil
}

// Headers never copied to the real SABnzbd or back from it.
var skipHeaders = map[string]bool{
	"Connection": true, "Keep-Alive": true, "Proxy-Authenticate": true, "Proxy-Authorization": true,
	"Te": true, "Trailer": true, "Transfer-Encoding": true, "Upgrade": true,
	"Cookie": true, "Set-Cookie": true, "Origin": true, "Referer": true, "Host": true,
	"Accept-Encoding": true, "Content-Length": true,
}

// SkipHeader reports whether a header must not be copied across the proxy.
func SkipHeader(name string) bool { return skipHeaders[http.CanonicalHeaderKey(name)] }

// Forward relays a request to the real SABnzbd. The caller's API key is replaced by the
// real one, in the query and in a form-encoded body (SABnzbd accepts it in either).
// The caller must close the response body.
func (c *Client) Forward(ctx context.Context, method string, query url.Values, hdr http.Header, body []byte) (*http.Response, error) {
	q := url.Values{}
	for k, vv := range query {
		q[k] = append([]string(nil), vv...)
	}
	q.Set("apikey", c.key)

	mt, params, _ := mime.ParseMediaType(hdr.Get("Content-Type"))
	switch {
	case mt == "application/x-www-form-urlencoded" && len(body) > 0:
		if form, err := url.ParseQuery(string(body)); err == nil && form.Has("apikey") {
			form.Set("apikey", c.key)
			body = []byte(form.Encode())
		}
	case strings.HasPrefix(mt, "multipart/") && params["boundary"] != "":
		body = swapMultipartKey(body, params["boundary"], c.key)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+"/api?"+q.Encode(), bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	for k, vv := range hdr {
		if skipHeaders[http.CanonicalHeaderKey(k)] {
			continue
		}
		for _, v := range vv {
			req.Header.Add(k, v)
		}
	}
	resp, err := c.hc.Do(req)
	return resp, c.hideKey(err)
}

// keyHidden is an error whose text has the API key taken out. SABnzbd takes its key in the
// query string, so a network error would otherwise carry it (it names the whole address).
type keyHidden struct {
	msg string
	err error
}

func (e *keyHidden) Error() string { return e.msg }
func (e *keyHidden) Unwrap() error { return e.err }

// hideKey removes the real API key from an error before it can reach a log, the GUI or the manager.
func (c *Client) hideKey(err error) error {
	if err == nil || c.key == "" {
		return err
	}
	msg := err.Error()
	for _, k := range []string{c.key, url.QueryEscape(c.key)} {
		msg = strings.ReplaceAll(msg, k, "<key>")
	}
	return &keyHidden{msg: msg, err: err}
}

// swapMultipartKey replaces an "apikey" form field inside a multipart body with the real
// key, leaving every other part (including uploaded NZB files) byte for byte as it was.
// The boundary is kept, so the request's Content-Type header stays valid.
func swapMultipartKey(body []byte, boundary, key string) []byte {
	mr := multipart.NewReader(bytes.NewReader(body), boundary)
	var out bytes.Buffer
	mw := multipart.NewWriter(&out)
	if mw.SetBoundary(boundary) != nil {
		return body
	}
	for {
		p, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			return body // not parseable: send it unchanged rather than damage it
		}
		w, err := mw.CreatePart(p.Header)
		if err != nil {
			return body
		}
		if p.FileName() == "" && p.FormName() == "apikey" {
			_, _ = io.Copy(io.Discard, p)
			_, _ = w.Write([]byte(key))
			continue
		}
		if _, err := io.Copy(w, p); err != nil {
			return body
		}
	}
	if mw.Close() != nil {
		return body
	}
	return out.Bytes()
}

// call runs an API mode and decodes its JSON answer. SABnzbd reports many errors
// (like a wrong key) as JSON {"status": false, "error": "..."} instead of a status code.
func (c *Client) call(ctx context.Context, mode string, extra url.Values, out any) error {
	q := url.Values{"mode": {mode}, "output": {"json"}}
	for k, vv := range extra {
		q[k] = vv
	}
	resp, err := c.Forward(ctx, http.MethodGet, q, nil, nil)
	if err != nil {
		return fmt.Errorf("cannot reach SABnzbd: %w", err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil {
		return err
	}
	var e struct {
		Status json.RawMessage `json:"status"`
		Error  string          `json:"error"`
	}
	if json.Unmarshal(b, &e) == nil && e.Error != "" {
		return fmt.Errorf("SABnzbd says: %s", e.Error)
	}
	switch {
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return errors.New("SABnzbd refused the API key (HTTP " + strconv.Itoa(resp.StatusCode) + ")")
	case resp.StatusCode/100 != 2:
		return fmt.Errorf("SABnzbd returned HTTP %d", resp.StatusCode)
	}
	if err := json.Unmarshal(b, out); err != nil {
		return fmt.Errorf("unexpected SABnzbd response (is the URL really SABnzbd?): %w", err)
	}
	return nil
}

// Version returns SABnzbd's version. It uses the queue call first, because that one
// needs a valid API key, so a wrong key is noticed (mode=version works without one).
func (c *Client) Version(ctx context.Context) (string, error) {
	var q struct {
		Queue json.RawMessage `json:"queue"`
	}
	if err := c.call(ctx, "queue", url.Values{"limit": {"1"}}, &q); err != nil {
		return "", err
	}
	var v struct {
		Version string `json:"version"`
	}
	if err := c.call(ctx, "version", nil, &v); err != nil {
		return "", err
	}
	if v.Version == "" {
		return "", errors.New("SABnzbd did not report a version")
	}
	return v.Version, nil
}

// Categories returns the category names defined in SABnzbd, sorted. The built-in
// catch-all "*" is left out: a profile must name a real category.
func (c *Client) Categories(ctx context.Context) ([]string, error) {
	var r struct {
		Categories []string `json:"categories"`
	}
	if err := c.call(ctx, "get_cats", nil, &r); err != nil {
		return nil, err
	}
	names := make([]string, 0, len(r.Categories))
	for _, n := range r.Categories {
		if n != "*" && n != "" {
			names = append(names, n)
		}
	}
	sort.Strings(names)
	return names, nil
}

// num reads a number that SABnzbd sometimes sends as a string ("45.5").
type num float64

func (n *num) UnmarshalJSON(b []byte) error {
	s := strings.Trim(strings.TrimSpace(string(b)), `"`)
	if s == "" || s == "null" {
		*n = 0
		return nil
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil {
		*n = 0
		return nil // an odd value is not worth failing the whole list for
	}
	*n = num(f)
	return nil
}

// Job is one download in SABnzbd, from its queue or its history.
type Job struct {
	ID       string  `json:"id"`
	Name     string  `json:"name"`
	Category string  `json:"category"`
	State    string  `json:"state"`
	Progress float64 `json:"progress"` // 0..1
	Size     int64   `json:"size"`     // bytes
	Storage  string  `json:"storage"`  // completed folder (history only)
	Done     bool    `json:"done"`     // in the history with status Completed
}

// JobsInCategory lists the queue and history entries whose category is exactly `category`.
func (c *Client) JobsInCategory(ctx context.Context, category string) ([]Job, error) {
	var q struct {
		Queue struct {
			Slots []struct {
				ID       string `json:"nzo_id"`
				Name     string `json:"filename"`
				Status   string `json:"status"`
				Percent  num    `json:"percentage"`
				MB       num    `json:"mb"`
				Category string `json:"cat"`
			} `json:"slots"`
		} `json:"queue"`
	}
	if err := c.call(ctx, "queue", url.Values{"limit": {"500"}}, &q); err != nil {
		return nil, err
	}
	out := []Job{}
	for _, s := range q.Queue.Slots {
		if s.Category != category {
			continue
		}
		out = append(out, Job{ID: s.ID, Name: s.Name, Category: s.Category, State: s.Status,
			Progress: float64(s.Percent) / 100, Size: int64(float64(s.MB) * 1024 * 1024)})
	}

	var h struct {
		History struct {
			Slots []struct {
				ID       string `json:"nzo_id"`
				Name     string `json:"name"`
				Status   string `json:"status"`
				Bytes    num    `json:"bytes"`
				Category string `json:"category"`
				Storage  string `json:"storage"`
			} `json:"slots"`
		} `json:"history"`
	}
	if err := c.call(ctx, "history", url.Values{"limit": {"500"}}, &h); err != nil {
		return nil, err
	}
	for _, s := range h.History.Slots {
		if s.Category != category {
			continue
		}
		j := Job{ID: s.ID, Name: s.Name, Category: s.Category, State: s.Status, Size: int64(s.Bytes), Storage: s.Storage}
		if strings.EqualFold(s.Status, "Completed") {
			j.Done, j.Progress = true, 1
		} else if !strings.EqualFold(s.Status, "Failed") {
			j.Progress = 1 // post-processing: the download itself is finished
		}
		out = append(out, j)
	}
	return out, nil
}

// ErrNoSuchClient means no download client has the id the request named.
var ErrNoSuchClient = errors.New("no such SABnzbd")

// Provider hands out a Client for each saved SABnzbd that always matches the current settings.
type Provider struct {
	cfg *config.Service

	mu    sync.Mutex
	cache map[string]cached
}

type cached struct {
	key string
	cl  *Client
}

// Named is a download client with the name it is saved under.
type Named struct {
	ID, Name string
	Client   *Client
}

// NewProvider creates a Provider.
func NewProvider(cfg *config.Service) *Provider {
	return &Provider{cfg: cfg, cache: map[string]cached{}}
}

func (p *Provider) build(s config.Sab) (*Client, error) {
	key := s.URL + "\x00" + s.APIKey
	p.mu.Lock()
	defer p.mu.Unlock()
	if c, ok := p.cache[s.ID]; ok && c.key == key {
		return c.cl, nil
	}
	cl, err := New(s.URL, s.APIKey)
	if err != nil {
		return nil, err
	}
	p.cache[s.ID] = cached{key, cl}
	return cl, nil
}

// Client returns the client of the first saved, enabled SABnzbd (the one requests without an id
// go to), or ErrNotConfigured.
func (p *Provider) Client() (*Client, error) {
	for _, s := range p.cfg.Get().Sabs {
		if s.Active() {
			return p.build(s)
		}
	}
	return nil, ErrNotConfigured
}

// DefaultID is the id of the client that plain requests go to ("" when there is none).
func (p *Provider) DefaultID() string {
	for _, c := range p.cfg.Get().Sabs {
		if c.Active() {
			return c.ID
		}
	}
	return ""
}

// ByID returns the client with this id. A disabled or unknown one is an error.
func (p *Provider) ByID(id string) (*Client, error) {
	s, ok := p.cfg.Get().SabByID(id)
	switch {
	case !ok:
		return nil, ErrNoSuchClient
	case !s.Active():
		return nil, ErrNotConfigured
	}
	return p.build(s)
}

// All returns every saved, enabled SABnzbd. One that cannot be built (a bad address) is skipped.
func (p *Provider) All() []Named {
	var out []Named
	for _, s := range p.cfg.Get().Sabs {
		if !s.Active() {
			continue
		}
		if cl, err := p.build(s); err == nil {
			out = append(out, Named{s.ID, s.Name, cl})
		}
	}
	return out
}
