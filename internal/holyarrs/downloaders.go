package holyarrs

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
)

// Downloader is one downloader as HolyArrs lists it (its secret is masked there).
type Downloader struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	Kind     string `json:"kind"`
	URL      string `json:"url"`
	Category string `json:"category"`
	Health   struct {
		State string `json:"state"`
	} `json:"health"`
}

// SeedingChoice is "Remove after seeding".
type SeedingChoice struct {
	Remove      bool `json:"remove"`
	DeleteFiles bool `json:"delete_files"`
}

// PathPair says that a folder the downloader reports (Theirs) is the folder Ours for HolyArrs.
type PathPair struct {
	Theirs string `json:"theirs"`
	Ours   string `json:"ours"`
}

// DownloaderInput is what is sent to create or change a downloader. Every field is
// always sent, so an update leaves HolyArrs with exactly these settings.
type DownloaderInput struct {
	Name          string         `json:"name"`
	Kind          string         `json:"kind"`
	URL           string         `json:"url"`
	Username      string         `json:"username"`
	Secret        string         `json:"secret"`
	Category      string         `json:"category"`
	Priority      int            `json:"priority"`
	AllowLocal    bool           `json:"allow_local_network"`
	Writable      bool           `json:"writable"`
	ClearFinished bool           `json:"clear_finished"`
	OwnOnly       bool           `json:"own_only"`
	PathMap       []PathPair     `json:"path_map"`
	AfterSeeding  *SeedingChoice `json:"after_seeding,omitempty"`
}

// send calls a write route with a JSON body and returns the status and body.
func (c *Client) send(ctx context.Context, method, path string, in any) (int, []byte, error) {
	var rd *bytes.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return 0, nil, err
		}
		rd = bytes.NewReader(b)
	} else {
		rd = bytes.NewReader(nil)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+"/api/v1"+path, rd)
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("X-Api-Key", c.key)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.hc.Do(req)
	if err != nil {
		return 0, nil, fmt.Errorf("cannot reach HolyArrs at %s: %w", c.base, stripKey(err, c.key))
	}
	defer resp.Body.Close()
	var buf bytes.Buffer
	_, _ = buf.ReadFrom(http.MaxBytesReader(nil, resp.Body, 1<<20))
	return resp.StatusCode, buf.Bytes(), nil
}

// failure turns a non-success answer into words for the user, with no secret in them.
func failure(what string, status int, body []byte) error {
	switch status {
	case http.StatusUnauthorized, http.StatusForbidden:
		msg := apiError(body)
		if msg == "" {
			msg = "this key may not change settings"
		}
		return fmt.Errorf("%s: HolyArrs refused (HTTP %d: %s). The key needs the write scope and an owner or admin account", what, status, msg)
	case http.StatusNotFound:
		return fmt.Errorf("%s: HolyArrs has no such route or downloader (HTTP 404)", what)
	}
	if m := apiError(body); m != "" {
		return fmt.Errorf("%s: HTTP %d: %s", what, status, m)
	}
	return fmt.Errorf("%s: HTTP %d", what, status)
}

// Downloaders lists the downloaders HolyArrs has.
func (c *Client) Downloaders(ctx context.Context) ([]Downloader, error) {
	status, body, err := c.get(ctx, "/downloaders")
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, failure("listing downloaders", status, body)
	}
	var out struct {
		Downloaders []Downloader `json:"downloaders"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, fmt.Errorf("listing downloaders: unexpected answer from HolyArrs")
	}
	return out.Downloaders, nil
}

// SaveDownloader creates a downloader (id 0) or changes one, and returns it as HolyArrs
// now has it.
func (c *Client) SaveDownloader(ctx context.Context, id int64, in DownloaderInput) (Downloader, error) {
	method, path, what := http.MethodPost, "/downloaders", "adding the downloader"
	if id != 0 {
		method, path, what = http.MethodPut, fmt.Sprintf("/downloaders/%d", id), "updating the downloader"
	}
	status, body, err := c.send(ctx, method, path, in)
	if err != nil {
		return Downloader{}, err
	}
	if status != http.StatusOK && status != http.StatusCreated {
		return Downloader{}, failure(what, status, body)
	}
	var d Downloader
	_ = json.Unmarshal(body, &d)
	if id != 0 {
		d.ID = id
	}
	return d, nil
}

// TestDownloader asks HolyArrs to connect to a downloader, and says whether it could. The body is
// the downloader's definition, as when saving it: HolyArrs checks it (an empty body is refused
// with "give the Downloader a name") and its docs do not say that anything less is accepted.
func (c *Client) TestDownloader(ctx context.Context, id int64, in DownloaderInput) (bool, string) {
	status, body, err := c.send(ctx, http.MethodPost, fmt.Sprintf("/downloaders/%d/test", id), in)
	if err != nil {
		return false, err.Error()
	}
	if status != http.StatusOK {
		return false, failure("testing", status, body).Error()
	}
	var r map[string]any
	_ = json.Unmarshal(body, &r)
	// The shape of the answer is not documented: read the usual fields and otherwise trust the 200.
	for _, k := range []string{"ok", "success", "connected"} {
		if v, ok := r[k].(bool); ok {
			return v, textOf(r)
		}
	}
	if s, ok := r["state"].(string); ok {
		return s == "ok" || s == "healthy" || s == "connected", s
	}
	return true, textOf(r)
}

func textOf(r map[string]any) string {
	for _, k := range []string{"message", "error", "detail", "state"} {
		if s, ok := r[k].(string); ok && s != "" {
			return s
		}
	}
	return ""
}

// FindDownloader picks the downloader this app manages: the one with this name, or else
// one of the same kind that already points at this address.
func FindDownloader(list []Downloader, name, kind, url string) *Downloader {
	norm := func(s string) string { return strings.ToLower(strings.TrimRight(strings.TrimSpace(s), "/")) }
	for i := range list {
		if list[i].Name == name {
			return &list[i]
		}
	}
	for i := range list {
		if list[i].Kind == kind && norm(list[i].URL) == norm(url) {
			return &list[i]
		}
	}
	return nil
}
