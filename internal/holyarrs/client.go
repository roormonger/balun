// Package holyarrs is a small client for the HolyArrs API (/api/v1, key in X-Api-Key).
// It is read-only: this app only looks at what HolyArrs knows about downloads and imports.
// The key is sent in the header only, never in an address, and never put in an error.
package holyarrs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// ErrNotConfigured means no HolyArrs address has been saved.
var ErrNotConfigured = errors.New("HolyArrs is not configured")

// Client talks to one HolyArrs.
type Client struct {
	base string // http://host:6262 or http://host:6262/holyarrs, without /api/v1
	key  string
	hc   *http.Client
}

// Normalize cleans an address the user typed: whitespace and trailing slashes go, and a
// pasted /api/v1 is cut off (it is added back when calling).
func Normalize(raw string) string {
	raw = strings.TrimRight(strings.TrimSpace(raw), "/")
	raw = strings.TrimSuffix(raw, "/api/v1")
	return strings.TrimRight(raw, "/")
}

// Host returns the host part of an address, for telling whether it changed.
func Host(raw string) string {
	u, err := url.Parse(Normalize(raw))
	if err != nil {
		return ""
	}
	return strings.ToLower(u.Host)
}

// New builds a client for a HolyArrs address (with its URL base, if it has one) and an API key.
func New(rawURL, key string) (*Client, error) {
	base := Normalize(rawURL)
	if base == "" {
		return nil, ErrNotConfigured
	}
	u, err := url.Parse(base)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("invalid HolyArrs address %q (use http://host:6262)", base)
	}
	return &Client{
		base: base,
		key:  strings.TrimSpace(key),
		hc: &http.Client{
			Timeout: 15 * time.Second,
			// A redirect could carry the key somewhere else: never follow one.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}, nil
}

// get calls GET /api/v1<path> and returns the status and (a limited part of) the body.
func (c *Client) get(ctx context.Context, path string) (int, []byte, error) {
	return c.getUpTo(ctx, path, 1<<20)
}

// getUpTo is get for an answer that may be longer than usual.
func (c *Client) getUpTo(ctx context.Context, path string, limit int64) (int, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+"/api/v1"+path, nil)
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("X-Api-Key", c.key)
	req.Header.Set("Accept", "application/json")
	resp, err := c.hc.Do(req)
	if err != nil {
		return 0, nil, fmt.Errorf("cannot reach HolyArrs at %s: %w", c.base, stripKey(err, c.key))
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, limit))
	return resp.StatusCode, b, nil
}

// stripKey makes sure an error never carries the key.
func stripKey(err error, key string) error {
	if key == "" {
		return err
	}
	return errors.New(strings.ReplaceAll(err.Error(), key, "<key>"))
}

// Probe is one read call and whether this key may make it.
type Probe struct {
	Name   string `json:"name"`
	Path   string `json:"path"`
	OK     bool   `json:"ok"`
	Status int    `json:"status"`
	Detail string `json:"detail,omitempty"`
}

// Report is the result of checking the connection.
type Report struct {
	Connected bool    `json:"connected"`
	Version   string  `json:"version,omitempty"`
	Error     string  `json:"error,omitempty"`
	Probes    []Probe `json:"probes"`
}

// apiError reads {"error": "plain words"} from a failed call.
func apiError(body []byte) string {
	var e struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(body, &e) == nil {
		return e.Error
	}
	return ""
}

// Ping checks that HolyArrs answers and accepts the key (the health route). It is cheap
// enough to run whenever a page is shown.
func (c *Client) Ping(ctx context.Context) Report {
	rep := Report{Probes: []Probe{}}
	status, body, err := c.get(ctx, "/health")
	if err != nil {
		rep.Error = err.Error()
		return rep
	}
	switch {
	case status == http.StatusOK:
		rep.Connected = true
		var h map[string]any
		if json.Unmarshal(body, &h) == nil {
			if v, ok := h["version"].(string); ok {
				rep.Version = v
			}
		}
	case status == http.StatusUnauthorized:
		rep.Error = "HolyArrs refused the API key (HTTP 401). Make a new key under Settings > API in HolyArrs."
	case status == http.StatusNotFound:
		rep.Error = "HolyArrs answered 404. If it runs under a URL base (such as /holyarrs), add it to the address."
	default:
		rep.Error = fmt.Sprintf("HolyArrs answered HTTP %d", status)
		if m := apiError(body); m != "" {
			rep.Error += ": " + m
		}
	}
	return rep
}

// The read routes this app plans to use, and what each is for.
var probes = []Probe{
	{Name: "Downloads", Path: "/downloads"},
	{Name: "Imports", Path: "/imports"},
	{Name: "History events", Path: "/events"},
	{Name: "Downloader settings", Path: "/settings/downloaders"},
	{Name: "Import folders", Path: "/settings/import-folders"},
}

// Check pings HolyArrs and then tries each read route once, to tell the user which parts
// of the API this key may use.
func (c *Client) Check(ctx context.Context) Report {
	rep := c.Ping(ctx)
	if !rep.Connected {
		return rep
	}
	for _, p := range probes {
		status, body, err := c.get(ctx, p.Path)
		p.Status = status
		switch {
		case err != nil:
			p.Detail = err.Error()
		case status == http.StatusOK:
			p.OK = true
		case status == http.StatusUnauthorized || status == http.StatusForbidden:
			p.Detail = "this key is not allowed to read this (check its scope, and that its owner may manage the library or settings)"
		case status == http.StatusNotFound:
			p.Detail = "HolyArrs has no such route (a different HolyArrs version?)"
		default:
			p.Detail = fmt.Sprintf("HTTP %d", status)
			if m := apiError(body); m != "" {
				p.Detail += ": " + m
			}
		}
		rep.Probes = append(rep.Probes, p)
	}
	return rep
}
