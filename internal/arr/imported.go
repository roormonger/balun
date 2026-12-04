package arr

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Imported is one file the app put in its library: the path it took it from, as the app sees it,
// and when.
type Imported struct {
	Source string
	At     time.Time
}

// Imports returns the files of one download that the app's history says it imported.
func (c *Client) Imports(ctx context.Context, downloadID string) ([]Imported, error) {
	downloadID = strings.TrimSpace(downloadID)
	if downloadID == "" {
		return nil, nil
	}
	if isHash(downloadID) {
		downloadID = strings.ToUpper(downloadID)
	}
	q := url.Values{}
	q.Set("page", "1")
	q.Set("pageSize", "250")
	q.Set("eventType", "3") // downloadFolderImported, in Sonarr and Radarr alike
	q.Set("downloadId", downloadID)
	status, body, err := c.call(ctx, http.MethodGet, "/history?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, c.failure("looking up imports", status, body)
	}
	var page struct {
		Records []struct {
			DownloadID string    `json:"downloadId"`
			EventType  string    `json:"eventType"`
			Date       time.Time `json:"date"`
			Data       struct {
				DroppedPath string `json:"droppedPath"`
			} `json:"data"`
		} `json:"records"`
	}
	if err := json.Unmarshal(body, &page); err != nil {
		return nil, fmt.Errorf("unexpected answer from %s when looking up imports", c.kind.Label())
	}
	var out []Imported
	for _, r := range page.Records {
		// checked again here: an app that ignores a filter must not vouch for another download
		if strings.EqualFold(r.DownloadID, downloadID) && r.EventType == "downloadFolderImported" && r.Data.DroppedPath != "" {
			out = append(out, Imported{Source: r.Data.DroppedPath, At: r.Date})
		}
	}
	return out, nil
}
