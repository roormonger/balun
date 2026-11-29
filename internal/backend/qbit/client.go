// Package qbit is the adapter for the REAL qBittorrent Web API (v2).
//
// UNVERIFIED against a live instance: the endpoint shapes below come from
// general knowledge of the qBittorrent WebAPI. Phase 1 testing must confirm them.
package qbit

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"balun/internal/config"
)

// ErrNotConfigured means no real qBittorrent URL has been saved yet.
var ErrNotConfigured = errors.New("qBittorrent is not configured")

// Client talks to one real qBittorrent. It logs in lazily and re-logs in on 403.
type Client struct {
	baseStr string
	user    string
	pass    string
	// apiKey, when set, replaces the username and password: every request carries
	// "Authorization: Bearer <apiKey>" (qBittorrent 5.2 and newer) and there is no login.
	apiKey string
	hc     *http.Client

	mu     sync.Mutex
	authed bool
}

// NewWithKey builds a client that signs in with an API key instead of a login.
func NewWithKey(rawURL, apiKey string) (*Client, error) {
	c, err := New(rawURL, "", "")
	if err != nil {
		return nil, err
	}
	c.apiKey = strings.TrimSpace(apiKey)
	if c.apiKey == "" {
		return nil, errors.New("qBittorrent's API key is empty")
	}
	return c, nil
}

// New builds a client for the given qBittorrent URL and credentials.
func New(rawURL, user, pass string) (*Client, error) {
	rawURL = strings.TrimRight(strings.TrimSpace(rawURL), "/")
	if rawURL == "" {
		return nil, ErrNotConfigured
	}
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("invalid qBittorrent URL %q (use http://host:port)", rawURL)
	}
	jar, _ := cookiejar.New(nil)
	return &Client{
		baseStr: rawURL,
		user:    user,
		pass:    pass,
		hc: &http.Client{
			Jar:     jar,
			Timeout: 5 * time.Minute,
			// Pass redirects through to the caller instead of following them.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}, nil
}

func (c *Client) login(ctx context.Context) error {
	form := url.Values{"username": {c.user}, "password": {c.pass}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseStr+"/api/v2/auth/login", strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Referer", c.baseStr)
	resp, err := c.hc.Do(req)
	if err != nil {
		return fmt.Errorf("cannot reach qBittorrent: %w", err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
	body := strings.TrimSpace(string(b))
	switch {
	case resp.StatusCode == http.StatusNoContent:
		// Some qBittorrent versions answer a successful login with 204 and no body.
		return nil
	case resp.StatusCode == http.StatusForbidden:
		return errors.New("qBittorrent refused the login (HTTP 403; too many failed attempts bans the IP for a while)")
	case resp.StatusCode == http.StatusUnauthorized:
		return errors.New("qBittorrent rejected the username or password (HTTP 401)")
	case resp.StatusCode != http.StatusOK:
		return fmt.Errorf("qBittorrent login returned HTTP %d", resp.StatusCode)
	case !strings.HasPrefix(body, "Ok."):
		return errors.New("qBittorrent rejected the username or password")
	}
	return nil
}

func (c *Client) ensureLogin(ctx context.Context, force bool) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.authed && !force {
		return nil
	}
	c.authed = false
	if err := c.login(ctx); err != nil {
		return err
	}
	c.authed = true
	return nil
}

// Headers never copied to the real client or back from it.
var skipHeaders = map[string]bool{
	"Connection": true, "Keep-Alive": true, "Proxy-Authenticate": true, "Proxy-Authorization": true,
	"Te": true, "Trailer": true, "Transfer-Encoding": true, "Upgrade": true,
	"Cookie": true, "Origin": true, "Referer": true, "Host": true,
	// the manager's own credentials for this app must never reach the real client
	"Authorization":   true,
	"Accept-Encoding": true, "Content-Length": true,
}

// Do sends a request to the real qBittorrent with its own session, retrying once
// after a fresh login if the session has expired (403). pathAndQuery looks like
// "/api/v2/torrents/info?filter=all". The caller must close the response body.
func (c *Client) Do(ctx context.Context, method, pathAndQuery string, hdr http.Header, body []byte) (*http.Response, error) {
	if c.apiKey != "" {
		return c.doWithKey(ctx, method, pathAndQuery, hdr, body)
	}
	for attempt := 0; attempt < 2; attempt++ {
		if err := c.ensureLogin(ctx, attempt > 0); err != nil {
			return nil, err
		}
		req, err := http.NewRequestWithContext(ctx, method, c.baseStr+pathAndQuery, bytes.NewReader(body))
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
		if err != nil {
			return nil, err
		}
		if resp.StatusCode == http.StatusForbidden && attempt == 0 {
			resp.Body.Close()
			continue
		}
		return resp, nil
	}
	return nil, errors.New("qBittorrent session could not be re-established")
}

// doWithKey is Do for API key mode: one attempt, with the key in the Authorization header.
func (c *Client) doWithKey(ctx context.Context, method, pathAndQuery string, hdr http.Header, body []byte) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.baseStr+pathAndQuery, bytes.NewReader(body))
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
	req.Header.Set("Authorization", "Bearer "+c.apiKey)
	return c.hc.Do(req)
}

// SkipHeader reports whether a header must not be copied across the proxy.
func SkipHeader(name string) bool { return skipHeaders[http.CanonicalHeaderKey(name)] }

func (c *Client) get(ctx context.Context, path string) ([]byte, error) {
	resp, err := c.Do(ctx, http.MethodGet, path, nil, nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil {
		return nil, err
	}
	if c.apiKey != "" && (resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden) {
		return nil, fmt.Errorf("qBittorrent refused the API key (HTTP %d). Is it qBittorrent 5.2 or newer, and is the key right?", resp.StatusCode)
	}
	if resp.StatusCode/100 != 2 {
		return nil, fmt.Errorf("qBittorrent %s returned HTTP %d", path, resp.StatusCode)
	}
	return b, nil
}

// Version returns qBittorrent's version string (also serves as a connection test).
func (c *Client) Version(ctx context.Context) (string, error) {
	b, err := c.get(ctx, "/api/v2/app/version")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(b)), nil
}

// Categories returns the category names defined in the real client, sorted.
func (c *Client) Categories(ctx context.Context) ([]string, error) {
	b, err := c.get(ctx, "/api/v2/torrents/categories")
	if err != nil {
		return nil, err
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, fmt.Errorf("unexpected categories response: %w", err)
	}
	names := make([]string, 0, len(m))
	for k := range m {
		names = append(names, k)
	}
	sort.Strings(names)
	return names, nil
}

// CreateCategory creates a category (savePath may be empty).
func (c *Client) CreateCategory(ctx context.Context, name, savePath string) error {
	form := url.Values{"category": {name}, "savePath": {savePath}}
	h := http.Header{"Content-Type": {"application/x-www-form-urlencoded"}}
	resp, err := c.Do(ctx, http.MethodPost, "/api/v2/torrents/createCategory", h, []byte(form.Encode()))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("create category failed (HTTP %d): %s", resp.StatusCode, strings.TrimSpace(string(b)))
	}
	return nil
}

// Torrent is the subset of /torrents/info the GUI shows.
type Torrent struct {
	Hash        string  `json:"hash"`
	Name        string  `json:"name"`
	Category    string  `json:"category"`
	State       string  `json:"state"`
	Progress    float64 `json:"progress"`
	Size        int64   `json:"size"`
	DLSpeed     int64   `json:"dlspeed"`
	SavePath    string  `json:"save_path"`
	ContentPath string  `json:"content_path"`
}

// TorrentsInCategory lists the torrents whose category is exactly `category`.
// The category is passed to qBittorrent as a filter and then matched exactly again
// here, because qBittorrent's filter can also return sub-categories ("a/b" for "a").
func (c *Client) TorrentsInCategory(ctx context.Context, category string) ([]Torrent, error) {
	b, err := c.get(ctx, "/api/v2/torrents/info?category="+url.QueryEscape(category))
	if err != nil {
		return nil, err
	}
	var all []Torrent
	if err := json.Unmarshal(b, &all); err != nil {
		return nil, fmt.Errorf("unexpected torrents response: %w", err)
	}
	out := make([]Torrent, 0, len(all))
	for _, t := range all {
		if t.Category == category {
			out = append(out, t)
		}
	}
	return out, nil
}

// ErrNoSuchClient means no download client has the id the request named.
var ErrNoSuchClient = errors.New("no such qBittorrent")

// Provider hands out a Client for each saved qBittorrent that always matches the current
// settings, rebuilding it (and so its session) when the URL or credentials change.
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

func (p *Provider) build(q config.Qbit) (*Client, error) {
	key := q.URL + "\x00" + q.Username + "\x00" + q.Password + "\x00" + q.APIKey
	p.mu.Lock()
	defer p.mu.Unlock()
	if c, ok := p.cache[q.ID]; ok && c.key == key {
		return c.cl, nil
	}
	var cl *Client
	var err error
	if q.APIKey != "" {
		cl, err = NewWithKey(q.URL, q.APIKey)
	} else {
		cl, err = New(q.URL, q.Username, q.Password)
	}
	if err != nil {
		return nil, err
	}
	p.cache[q.ID] = cached{key, cl}
	return cl, nil
}

// Client returns the client of the first saved, enabled qBittorrent (the one requests without
// an id go to), or ErrNotConfigured.
func (p *Provider) Client() (*Client, error) {
	for _, q := range p.cfg.Get().Qbits {
		if q.Active() {
			return p.build(q)
		}
	}
	return nil, ErrNotConfigured
}

// DefaultID is the id of the client that plain requests go to ("" when there is none).
func (p *Provider) DefaultID() string {
	for _, c := range p.cfg.Get().Qbits {
		if c.Active() {
			return c.ID
		}
	}
	return ""
}

// ByID returns the client with this id. A disabled or unknown one is an error.
func (p *Provider) ByID(id string) (*Client, error) {
	q, ok := p.cfg.Get().QbitByID(id)
	switch {
	case !ok:
		return nil, ErrNoSuchClient
	case !q.Active():
		return nil, ErrNotConfigured
	}
	return p.build(q)
}

// All returns every saved, enabled qBittorrent. One that cannot be built (a bad address) is skipped.
func (p *Provider) All() []Named {
	var out []Named
	for _, q := range p.cfg.Get().Qbits {
		if !q.Active() {
			continue
		}
		if cl, err := p.build(q); err == nil {
			out = append(out, Named{q.ID, q.Name, cl})
		}
	}
	return out
}
