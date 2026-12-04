package holyarrs

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Origin is what HolyArrs says a download is for: the title (show or movie) and, for a show,
// the episodes. HolyArrs is what sends the downloads, so it is the one to ask. A download is
// found by its id, the torrent hash or the SABnzbd job id, which HolyArrs keeps as its "hash".
type Origin struct {
	TitleID     int      `json:"titleId"`
	Kind        string   `json:"kind"` // show | movie
	Title       string   `json:"title"`
	Year        int      `json:"year,omitempty"`
	Version     string   `json:"version,omitempty"`
	Season      int      `json:"season,omitempty"`
	Episodes    []string `json:"episodes,omitempty"` // "S01E02 Name"
	Release     string   `json:"release,omitempty"`  // the release it grabbed
	Source      string   `json:"source,omitempty"`   // the indexer
	RequestedBy string   `json:"requestedBy,omitempty"`
}

type viewItem struct {
	Hash        string `json:"hash"`
	LiveKey     string `json:"live_key"` // "<downloader id>:<download id>"; the hash is only filled in once a download is done
	Name        string `json:"name"`
	TitleID     int    `json:"title_id"`
	Title       string `json:"title"`
	Year        int    `json:"year"`
	Kind        string `json:"kind"`
	Version     string `json:"version"`
	Source      string `json:"source_name"`
	RequestedBy string `json:"requested_by"`
	Episodes    []struct {
		Season  int    `json:"season"`
		Episode int    `json:"episode"`
		Name    string `json:"name"`
	} `json:"episodes"`
}

// Origins returns what HolyArrs says about its newest downloads, by lowercase download id.
func (c *Client) Origins(ctx context.Context) (map[string]*Origin, error) {
	status, body, err := c.get(ctx, "/downloads/view?limit=1000")
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("HolyArrs answered HTTP %d when listing downloads", status)
	}
	var v struct {
		Downloads []viewItem `json:"downloads"`
	}
	if err := json.Unmarshal(body, &v); err != nil {
		return nil, fmt.Errorf("unexpected answer from HolyArrs when listing downloads")
	}
	out := make(map[string]*Origin, len(v.Downloads))
	for _, d := range v.Downloads {
		id := d.Hash
		if id == "" {
			// A download that is not "done" yet (finished, queued, failed) has no hash, only its live key.
			_, id, _ = strings.Cut(d.LiveKey, ":")
		}
		if id == "" || d.TitleID == 0 {
			continue
		}
		o := &Origin{TitleID: d.TitleID, Kind: d.Kind, Title: d.Title, Year: d.Year, Version: d.Version,
			Release: d.Name, Source: d.Source, RequestedBy: d.RequestedBy}
		for _, e := range d.Episodes {
			if o.Season == 0 {
				o.Season = e.Season
			}
			l := fmt.Sprintf("S%02dE%02d", e.Season, e.Episode)
			if e.Name != "" {
				l += " " + e.Name
			}
			o.Episodes = append(o.Episodes, l)
		}
		out[strings.ToLower(id)] = o
	}
	return out, nil
}

// Imported is one file HolyArrs put in its library: the path it took it from, as HolyArrs sees
// it, and when.
type Imported struct {
	Source string
	At     time.Time
}

// Placed returns the files of HolyArrs' newest imports that are in the library. Only a file that
// was placed counts: skipped and refused ones are left out.
func (c *Client) Placed(ctx context.Context) ([]Imported, error) {
	status, body, err := c.getUpTo(ctx, "/imports?limit=200", 32<<20)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("HolyArrs answered HTTP %d when listing imports", status)
	}
	var v struct {
		Imports []struct {
			CreatedAt time.Time
			UpdatedAt time.Time
			Result    []struct {
				Source   string `json:"source_file"`
				Outcome  string `json:"outcome"`
				PlacedBy string `json:"placed_by"`
			}
		} `json:"imports"`
	}
	if err := json.Unmarshal(body, &v); err != nil {
		return nil, fmt.Errorf("unexpected answer from HolyArrs when listing imports")
	}
	var out []Imported
	for _, i := range v.Imports {
		at := i.UpdatedAt
		if at.IsZero() {
			at = i.CreatedAt
		}
		for _, r := range i.Result {
			// copy, hardlink and move each leave the library with a file of its own.
			if r.Outcome == "placed" && (r.PlacedBy == "copy" || r.PlacedBy == "hardlink" || r.PlacedBy == "move") {
				out = append(out, Imported{Source: r.Source, At: at})
			}
		}
	}
	return out, nil
}

// PosterPath returns where HolyArrs serves the poster of a title ("/api/v1/artwork/<name>.jpg").
func (c *Client) PosterPath(ctx context.Context, titleID int) (string, error) {
	status, body, err := c.get(ctx, "/titles/"+strconv.Itoa(titleID))
	if err != nil {
		return "", err
	}
	if status != http.StatusOK {
		return "", fmt.Errorf("HolyArrs answered HTTP %d for title %d", status, titleID)
	}
	var t struct {
		Artwork []json.RawMessage `json:"artwork"`
	}
	if err := json.Unmarshal(body, &t); err != nil || len(t.Artwork) == 0 {
		return "", fmt.Errorf("HolyArrs has no poster for title %d", titleID)
	}
	// Each entry is a path, or an object that names the path and what kind of picture it is.
	var first string
	for _, raw := range t.Artwork {
		var p, kind string
		var str string
		if json.Unmarshal(raw, &str) == nil {
			p = str
		} else {
			var o map[string]any
			if json.Unmarshal(raw, &o) != nil {
				continue
			}
			for _, k := range []string{"path", "url", "src", "file"} {
				if v, ok := o[k].(string); ok && v != "" {
					p = v
					break
				}
			}
			kind, _ = o["kind"].(string)
			if kind == "" {
				kind, _ = o["type"].(string)
			}
		}
		if p = artworkPath(p); p == "" {
			continue
		}
		if kind == "poster" || strings.Contains(strings.ToLower(p), "poster") {
			return p, nil
		}
		if first == "" && kind != "backdrop" && kind != "fanart" {
			first = p
		}
	}
	if first == "" {
		return "", fmt.Errorf("HolyArrs has no poster for title %d", titleID)
	}
	return first, nil
}

// Overview returns the summary of a title ("" when HolyArrs keeps none).
func (c *Client) Overview(ctx context.Context, titleID int) (string, error) {
	status, body, err := c.get(ctx, "/titles/"+strconv.Itoa(titleID))
	if err != nil {
		return "", err
	}
	if status != http.StatusOK {
		return "", fmt.Errorf("HolyArrs answered HTTP %d for title %d", status, titleID)
	}
	var t struct {
		Overview    string `json:"overview"`
		Summary     string `json:"summary"`
		Description string `json:"description"`
		Plot        string `json:"plot"`
	}
	if err := json.Unmarshal(body, &t); err != nil {
		return "", fmt.Errorf("unexpected answer from HolyArrs for title %d", titleID)
	}
	for _, s := range []string{t.Overview, t.Summary, t.Description, t.Plot} {
		if s != "" {
			return s, nil
		}
	}
	return "", nil
}

// Image fetches a picture HolyArrs serves under /api/v1/artwork/. Nothing else is fetched.
func (c *Client) Image(ctx context.Context, path string) ([]byte, string, error) {
	if !strings.HasPrefix(path, "/api/v1/artwork/") || strings.Contains(path, "..") {
		return nil, "", fmt.Errorf("not a picture")
	}
	if u, err := url.Parse(path); err != nil || u.Host != "" {
		return nil, "", fmt.Errorf("not a picture")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+path, nil)
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("X-Api-Key", c.key)
	resp, err := c.hc.Do(req)
	if err != nil {
		return nil, "", fmt.Errorf("cannot reach HolyArrs at %s: %w", c.base, stripKey(err, c.key))
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if resp.StatusCode != http.StatusOK || len(b) == 0 {
		return nil, "", fmt.Errorf("HolyArrs answered HTTP %d for a picture", resp.StatusCode)
	}
	ct := resp.Header.Get("Content-Type")
	if ct == "" {
		ct = http.DetectContentType(b)
	}
	return b, ct, nil
}

// artworkPath turns what HolyArrs gives for a picture (a path, or a full address) into a path
// under /api/v1/artwork/.
func artworkPath(p string) string {
	p = strings.TrimSpace(p)
	if u, err := url.Parse(p); err == nil && u.Host != "" {
		p = u.Path
	}
	if p != "" && !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	if !strings.HasPrefix(p, "/api/v1/") && strings.HasPrefix(p, "/artwork/") {
		p = "/api/v1" + p
	}
	return p
}
