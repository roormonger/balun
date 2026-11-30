package arr

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
)

// Overview returns the summary (plot) of a series or movie.
func (c *Client) Overview(ctx context.Context, mediaID int) (string, error) {
	path := "/movie/"
	if c.kind == Sonarr {
		path = "/series/"
	}
	status, body, err := c.call(ctx, http.MethodGet, path+strconv.Itoa(mediaID), nil)
	if err != nil {
		return "", err
	}
	if status != http.StatusOK {
		return "", c.failure("reading a summary", status, body)
	}
	var t struct {
		Overview string `json:"overview"`
	}
	if err := json.Unmarshal(body, &t); err != nil {
		return "", fmt.Errorf("unexpected answer from %s when reading a summary", c.kind.Label())
	}
	return t.Overview, nil
}
