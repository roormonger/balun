package arr

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// Origin is what a Sonarr or Radarr knows about the download it sent: the title it grabbed it
// for and where it came from. It is found by the download id (the torrent hash or the SABnzbd
// job id), so it needs no category of its own.
type Origin struct {
	App          string   `json:"app"` // sonarr | radarr
	AppID        string   `json:"appId"`
	AppName      string   `json:"appName"`
	MediaID      int      `json:"mediaId"` // the series or movie id in the app
	Title        string   `json:"title"`   // series or movie title
	Year         int      `json:"year,omitempty"`
	TvdbID       int      `json:"tvdbId,omitempty"`
	TmdbID       int      `json:"tmdbId,omitempty"`
	ImdbID       string   `json:"imdbId,omitempty"`
	Season       int      `json:"season,omitempty"`
	Episodes     []string `json:"episodes,omitempty"` // "S01E02 Title" for each episode in the download
	Release      string   `json:"release,omitempty"`  // the release title it grabbed
	Indexer      string   `json:"indexer,omitempty"`
	ReleaseGroup string   `json:"releaseGroup,omitempty"`
}

type historyRecord struct {
	SeriesID    int            `json:"seriesId"`
	MovieID     int            `json:"movieId"`
	DownloadID  string         `json:"downloadId"`
	SourceTitle string         `json:"sourceTitle"`
	EventType   string         `json:"eventType"`
	Data        map[string]any `json:"data"`
	Series      *struct {
		Title  string `json:"title"`
		Year   int    `json:"year"`
		TvdbID int    `json:"tvdbId"`
		TmdbID int    `json:"tmdbId"`
		ImdbID string `json:"imdbId"`
	} `json:"series"`
	Episode *struct {
		Season int    `json:"seasonNumber"`
		Number int    `json:"episodeNumber"`
		Title  string `json:"title"`
	} `json:"episode"`
	Movie *struct {
		Title  string `json:"title"`
		Year   int    `json:"year"`
		TmdbID int    `json:"tmdbId"`
		ImdbID string `json:"imdbId"`
	} `json:"movie"`
}

// Lookup finds the grab of a download in the app's history. It returns nil when this app did
// not send it. History keeps the grab after the app has imported the download and dropped it
// from its queue.
func (c *Client) Lookup(ctx context.Context, downloadID string) (*Origin, error) {
	downloadID = strings.TrimSpace(downloadID)
	if downloadID == "" {
		return nil, nil
	}
	// The apps store a torrent hash in capitals, while qBittorrent reports it in lower case.
	if isHash(downloadID) {
		downloadID = strings.ToUpper(downloadID)
	}
	q := url.Values{}
	q.Set("page", "1")
	q.Set("pageSize", "50")
	q.Set("eventType", "1") // grabbed
	q.Set("downloadId", downloadID)
	if c.kind == Sonarr {
		q.Set("includeSeries", "true")
		q.Set("includeEpisode", "true")
	} else {
		q.Set("includeMovie", "true")
	}
	status, body, err := c.call(ctx, http.MethodGet, "/history?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, c.failure("looking up a download", status, body)
	}
	var page struct {
		Records []historyRecord `json:"records"`
	}
	if err := json.Unmarshal(body, &page); err != nil {
		return nil, nil
	}
	var o *Origin
	for _, r := range page.Records {
		// An older app may ignore the filter: only trust a record that names this download.
		if !strings.EqualFold(r.DownloadID, downloadID) {
			continue
		}
		if o == nil {
			o = &Origin{App: string(c.kind), Release: r.SourceTitle, MediaID: max(r.SeriesID, r.MovieID)}
			o.Indexer, _ = r.Data["indexer"].(string)
			o.ReleaseGroup, _ = r.Data["releaseGroup"].(string)
			if s := r.Series; s != nil {
				o.Title, o.Year, o.TvdbID, o.TmdbID, o.ImdbID = s.Title, s.Year, s.TvdbID, s.TmdbID, s.ImdbID
			}
			if m := r.Movie; m != nil {
				o.Title, o.Year, o.TmdbID, o.ImdbID = m.Title, m.Year, m.TmdbID, m.ImdbID
			}
		}
		if e := r.Episode; e != nil {
			if o.Season == 0 {
				o.Season = e.Season
			}
			o.Episodes = append(o.Episodes, episodeLabel(e.Season, e.Number, e.Title))
		}
	}
	return o, nil
}

func episodeLabel(season, number int, title string) string {
	l := fmt.Sprintf("S%02dE%02d", season, number)
	if title != "" {
		l += " " + title
	}
	return l
}

// isHash says whether an id is a torrent info hash (40 hex digits, or 64 for v2).
func isHash(id string) bool {
	if len(id) != 40 && len(id) != 64 {
		return false
	}
	for _, r := range id {
		if !strings.ContainsRune("0123456789abcdefABCDEF", r) {
			return false
		}
	}
	return true
}
