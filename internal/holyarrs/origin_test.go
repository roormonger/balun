package holyarrs

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestOriginsAndPoster(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Api-Key") != "k" {
			http.Error(w, "no", http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/api/v1/downloads/view":
			w.Write([]byte(`{"downloads":[
			 {"hash":"ABCDEF","name":"Show.S01E02","title_id":7,"title":"Show","year":2020,"kind":"show","version":"Main","source_name":"Idx","requested_by":"Me",
			  "episodes":[{"season":1,"episode":2,"name":"Two"}]},
			 {"live_key":"5:6347B59E-aaaa","state":"finished","name":"Show.S01E03","title_id":7,"title":"Show","kind":"show"},
			 {"hash":"nohash","title_id":0,"title":"x"}]}`))
		case "/api/v1/titles/7":
			w.Write([]byte(`{"artwork":["/api/v1/artwork/abc.jpg"]}`))
		case "/api/v1/artwork/abc.jpg":
			w.Header().Set("Content-Type", "image/jpeg")
			w.Write([]byte("JPEG"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	c, _ := New(srv.URL, "k")
	m, err := c.Origins(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	o := m["abcdef"]
	if o == nil || o.Title != "Show" || o.TitleID != 7 || o.Season != 1 || len(o.Episodes) != 1 || o.Episodes[0] != "S01E02 Two" || o.Source != "Idx" {
		t.Fatalf("got %+v", o)
	}
	if len(m) != 2 {
		t.Fatalf("a download with no title must be skipped, got %d", len(m))
	}
	if o := m["6347b59e-aaaa"]; o == nil || o.TitleID != 7 {
		t.Fatalf("a download without a hash must be found by its live key, got %+v", o)
	}
	p, err := c.PosterPath(context.Background(), 7)
	if err != nil || p != "/api/v1/artwork/abc.jpg" {
		t.Fatalf("poster path %q %v", p, err)
	}
	b, ct, err := c.Image(context.Background(), p)
	if err != nil || string(b) != "JPEG" || ct != "image/jpeg" {
		t.Fatalf("image %q %q %v", b, ct, err)
	}
	if _, _, err := c.Image(context.Background(), "/api/v1/settings/secret"); err == nil {
		t.Fatal("only artwork may be fetched")
	}
}
