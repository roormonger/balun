// Package arr is a small client for Sonarr and Radarr (API v3, key in X-Api-Key). It checks
// the connection and adds or updates this app as a download client in them.
// The key is sent in a header only, never in an address, and never put in an error.
package arr

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Kind is which app a client talks to.
type Kind string

const (
	Sonarr Kind = "sonarr"
	Radarr Kind = "radarr"
)

// Label is the app's name as shown to the user.
func (k Kind) Label() string {
	if k == Sonarr {
		return "Sonarr"
	}
	return "Radarr"
}

// categoryField is the name of the category setting in this app's download client form.
func (k Kind) categoryField() string {
	if k == Sonarr {
		return "tvCategory"
	}
	return "movieCategory"
}

// Normalize cleans an address the user typed: whitespace and trailing slashes go, and a
// pasted /api/v3 is cut off (it is added back when calling).
func Normalize(raw string) string {
	raw = strings.TrimRight(strings.TrimSpace(raw), "/")
	raw = strings.TrimSuffix(raw, "/api/v3")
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

// Client talks to one Sonarr or Radarr.
type Client struct {
	kind Kind
	base string // http://host:8989, with its URL base if it has one, without /api/v3
	key  string
	hc   *http.Client
}

// New builds a client for an address and an API key.
func New(kind Kind, rawURL, key string) (*Client, error) {
	base := Normalize(rawURL)
	if base == "" {
		return nil, fmt.Errorf("%s is not configured", kind.Label())
	}
	u, err := url.Parse(base)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("invalid %s address %q (use http://host:port)", kind.Label(), base)
	}
	return &Client{
		kind: kind, base: base, key: strings.TrimSpace(key),
		hc: &http.Client{
			Timeout: 15 * time.Second,
			// A redirect could carry the key somewhere else: never follow one.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}, nil
}

func (c *Client) call(ctx context.Context, method, path string, in any) (int, []byte, error) {
	var rd io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return 0, nil, err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+"/api/v3"+path, rd)
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("X-Api-Key", c.key)
	req.Header.Set("Accept", "application/json")
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		return 0, nil, fmt.Errorf("cannot reach %s at %s: %w", c.kind.Label(), c.base, stripKey(err, c.key))
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	return resp.StatusCode, b, nil
}

func stripKey(err error, key string) error {
	if key == "" {
		return err
	}
	return errors.New(strings.ReplaceAll(err.Error(), key, "<key>"))
}

// Report is the result of checking the connection (same shape as the HolyArrs one).
type Report struct {
	Connected bool     `json:"connected"`
	Version   string   `json:"version,omitempty"`
	Error     string   `json:"error,omitempty"`
	Probes    []string `json:"probes"`
}

// Check asks for the system status, which needs a valid key.
func (c *Client) Check(ctx context.Context) Report {
	rep := Report{Probes: []string{}}
	status, body, err := c.call(ctx, http.MethodGet, "/system/status", nil)
	if err != nil {
		rep.Error = err.Error()
		return rep
	}
	switch status {
	case http.StatusOK:
		var st struct {
			Version string `json:"version"`
		}
		_ = json.Unmarshal(body, &st)
		rep.Connected, rep.Version = true, st.Version
	case http.StatusUnauthorized, http.StatusForbidden:
		rep.Error = fmt.Sprintf("%s refused the API key (HTTP %d). Copy it from Settings > General in %s.", c.kind.Label(), status, c.kind.Label())
	case http.StatusNotFound:
		rep.Error = fmt.Sprintf("%s answered 404. If it runs under a URL base, add it to the address.", c.kind.Label())
	default:
		rep.Error = fmt.Sprintf("%s answered HTTP %d", c.kind.Label(), status)
	}
	return rep
}

// DownloadClient is one download client as the app lists it. The whole resource is kept as
// it came, so an update leaves every setting we do not manage alone.
type DownloadClient map[string]any

// ID is the app's id for it (0 for a form that was not saved yet).
func (d DownloadClient) ID() int64 {
	f, _ := d["id"].(float64)
	return int64(f)
}

func (d DownloadClient) str(k string) string {
	s, _ := d[k].(string)
	return s
}

// Name is the name shown in the app.
func (d DownloadClient) Name() string { return d.str("name") }

// Implementation is "QBittorrent" or "Sabnzbd".
func (d DownloadClient) Implementation() string { return d.str("implementation") }

func (d DownloadClient) field(name string) (any, bool) {
	fs, _ := d["fields"].([]any)
	for _, f := range fs {
		m, _ := f.(map[string]any)
		if m["name"] == name {
			return m["value"], true
		}
	}
	return nil, false
}

// SetField sets a field, and reports whether the form has it.
func (d DownloadClient) SetField(name string, value any) bool {
	fs, _ := d["fields"].([]any)
	for _, f := range fs {
		if m, _ := f.(map[string]any); m["name"] == name {
			m["value"] = value
			return true
		}
	}
	return false
}

// Address is the address the client points at, as host:port.
func (d DownloadClient) Address() string {
	h, _ := d.field("host")
	p, _ := d.field("port")
	pn, _ := p.(float64)
	return fmt.Sprintf("%v:%d", h, int(pn))
}

// URLBase is the path after the address ("" when there is none), without slashes at the ends.
func (d DownloadClient) URLBase() string {
	v, _ := d.field("urlBase")
	s, _ := v.(string)
	return strings.Trim(s, "/")
}

// Category is the category this download client uses in the given app.
func (d DownloadClient) Category(k Kind) string {
	v, _ := d.field(k.categoryField())
	s, _ := v.(string)
	return s
}

// Enabled says whether the app uses it.
func (d DownloadClient) Enabled() bool {
	b, _ := d["enable"].(bool)
	return b
}

// failure turns a non-success answer into words, including the app's own validation messages.
func (c *Client) failure(what string, status int, body []byte) error {
	switch status {
	case http.StatusUnauthorized, http.StatusForbidden:
		return fmt.Errorf("%s: %s refused the API key (HTTP %d)", what, c.kind.Label(), status)
	}
	var msgs []string
	var vs []struct {
		Message string `json:"errorMessage"`
	}
	if json.Unmarshal(body, &vs) == nil {
		for _, v := range vs {
			if v.Message != "" {
				msgs = append(msgs, v.Message)
			}
		}
	}
	var one struct {
		Message string `json:"message"`
	}
	if len(msgs) == 0 && json.Unmarshal(body, &one) == nil && one.Message != "" {
		msgs = append(msgs, one.Message)
	}
	if len(msgs) > 0 {
		return fmt.Errorf("%s: HTTP %d: %s", what, status, strings.Join(msgs, "; "))
	}
	return fmt.Errorf("%s: HTTP %d", what, status)
}

func (c *Client) list(ctx context.Context, path, what string) ([]DownloadClient, error) {
	status, body, err := c.call(ctx, http.MethodGet, path, nil)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, c.failure(what, status, body)
	}
	var out []DownloadClient
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, fmt.Errorf("%s: unexpected answer from %s", what, c.kind.Label())
	}
	return out, nil
}

// DownloadClients lists what the app has.
func (c *Client) DownloadClients(ctx context.Context) ([]DownloadClient, error) {
	return c.list(ctx, "/downloadclient", "listing download clients")
}

// Schema returns the empty form of the download client with this implementation.
func (c *Client) Schema(ctx context.Context, implementation string) (DownloadClient, error) {
	all, err := c.list(ctx, "/downloadclient/schema", "reading the download client forms")
	if err != nil {
		return nil, err
	}
	for _, s := range all {
		if s.Implementation() == implementation {
			return s, nil
		}
	}
	return nil, fmt.Errorf("%s has no %s download client", c.kind.Label(), implementation)
}

// Save creates a download client (id 0) or changes one. forceSave keeps it even when the
// app's own connection test fails (we run the test afterwards and report it).
func (c *Client) Save(ctx context.Context, id int64, d DownloadClient) (DownloadClient, error) {
	method, path, what := http.MethodPost, "/downloadclient?forceSave=true", "adding the download client"
	if id != 0 {
		method, path, what = http.MethodPut, "/downloadclient/"+strconv.FormatInt(id, 10)+"?forceSave=true", "updating the download client"
		d["id"] = id
	}
	status, body, err := c.call(ctx, method, path, d)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK && status != http.StatusCreated && status != http.StatusAccepted {
		return nil, c.failure(what, status, body)
	}
	var out DownloadClient
	_ = json.Unmarshal(body, &out)
	if out == nil {
		out = DownloadClient{}
	}
	return out, nil
}

// Test asks the app to connect to the download client described by d, and says whether it could.
func (c *Client) Test(ctx context.Context, d DownloadClient) (bool, string) {
	status, body, err := c.call(ctx, http.MethodPost, "/downloadclient/test", d)
	if err != nil {
		return false, err.Error()
	}
	if status == http.StatusOK {
		return true, ""
	}
	return false, c.failure("testing", status, body).Error()
}

// Spec says what download client to add.
type Spec struct {
	Name           string
	Implementation string // QBittorrent | Sabnzbd
	URL            string // where the app reaches this one
	Category       string
	Username       string
	Password       string // the qBittorrent password
	APIKey         string // the SABnzbd key
}

// URLBasePath returns the path of an address without slashes at the ends: the URL base.
func URLBasePath(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return strings.Trim(u.Path, "/")
}

// HostPort returns host:port of an address, the way Address reports a client's.
func HostPort(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%s:%d", u.Hostname(), portOf(u))
}

func portOf(u *url.URL) int {
	if p := u.Port(); p != "" {
		n, _ := strconv.Atoi(p)
		return n
	}
	if u.Scheme == "https" {
		return 443
	}
	return 80
}

// Build fills a download client form from a spec. base is the schema, or an existing
// client to change.
func (c *Client) Build(base DownloadClient, sp Spec) (DownloadClient, error) {
	u, err := url.Parse(sp.URL)
	if err != nil || u.Host == "" {
		return nil, errors.New("invalid address")
	}
	d := DownloadClient{}
	for k, v := range base {
		d[k] = v
	}
	d["name"], d["enable"], d["priority"] = sp.Name, true, 1
	d["removeCompletedDownloads"], d["removeFailedDownloads"] = true, true
	if _, ok := d["tags"]; !ok {
		d["tags"] = []any{}
	}
	d.SetField("host", u.Hostname())
	d.SetField("port", portOf(u))
	d.SetField("useSsl", u.Scheme == "https")
	d.SetField("urlBase", strings.Trim(u.Path, "/"))
	d.SetField("username", sp.Username)
	d.SetField("password", sp.Password)
	d.SetField("apiKey", sp.APIKey)
	if !d.SetField(c.kind.categoryField(), sp.Category) {
		return nil, fmt.Errorf("%s's %s form has no category field", c.kind.Label(), sp.Implementation)
	}
	return d, nil
}

// Find picks the download client this app manages: the one with this name, or else one of the
// same implementation that already points at this address (and URL base: one app can have
// several clients on the same host, told apart by the base).
func Find(list []DownloadClient, name, implementation, hostPort, urlBase string) DownloadClient {
	for _, d := range list {
		if d.Name() == name {
			return d
		}
	}
	for _, d := range list {
		if d.Implementation() == implementation && strings.EqualFold(d.Address(), hostPort) && d.URLBase() == strings.Trim(urlBase, "/") {
			return d
		}
	}
	return nil
}
