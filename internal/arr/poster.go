package arr

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strconv"
)

// Poster fetches the poster image of a series or movie. The app serves it behind its key, so
// the browser cannot ask for it directly: this app passes it on.
func (c *Client) Poster(ctx context.Context, mediaID int) (data []byte, contentType string, err error) {
	for _, name := range []string{"poster-250.jpg", "poster.jpg"} {
		req, e := http.NewRequestWithContext(ctx, http.MethodGet, c.base+"/MediaCover/"+strconv.Itoa(mediaID)+"/"+name, nil)
		if e != nil {
			return nil, "", e
		}
		req.Header.Set("X-Api-Key", c.key)
		resp, e := c.hc.Do(req)
		if e != nil {
			return nil, "", fmt.Errorf("cannot reach %s: %w", c.kind.Label(), stripKey(e, c.key))
		}
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
		resp.Body.Close()
		if resp.StatusCode == http.StatusOK && len(b) > 0 {
			ct := resp.Header.Get("Content-Type")
			if ct == "" {
				ct = http.DetectContentType(b)
			}
			return b, ct, nil
		}
	}
	return nil, "", fmt.Errorf("%s has no poster for %d", c.kind.Label(), mediaID)
}
