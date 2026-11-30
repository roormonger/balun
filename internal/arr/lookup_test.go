package arr

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestLookupSonarr(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v3/history" || r.URL.Query().Get("downloadId") != "ABC123" {
			http.NotFound(w, r)
			return
		}
		w.Write([]byte(`{"records":[
		 {"downloadId":"ABC123","sourceTitle":"Show.S01.1080p-GRP","data":{"indexer":"Idx","releaseGroup":"GRP"},
		  "series":{"title":"Show","year":2020,"tvdbId":7},"episode":{"seasonNumber":1,"episodeNumber":1,"title":"Pilot"}},
		 {"downloadId":"ABC123","series":{"title":"Show"},"episode":{"seasonNumber":1,"episodeNumber":2,"title":"Two"}},
		 {"downloadId":"OTHER","series":{"title":"Nope"}}]}`))
	}))
	defer srv.Close()
	c, _ := New(Sonarr, srv.URL, "k")
	o, err := c.Lookup(context.Background(), "ABC123")
	if err != nil || o == nil {
		t.Fatalf("lookup: %v %v", o, err)
	}
	if o.Title != "Show" || o.Year != 2020 || o.TvdbID != 7 || o.Indexer != "Idx" || o.ReleaseGroup != "GRP" ||
		len(o.Episodes) != 2 || o.Episodes[0] != "S01E01 Pilot" {
		t.Fatalf("got %+v", o)
	}
}

func TestLookupNoMatch(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"records":[{"downloadId":"OTHER","movie":{"title":"X"}}]}`))
	}))
	defer srv.Close()
	c, _ := New(Radarr, srv.URL, "k")
	if o, err := c.Lookup(context.Background(), "ABC"); err != nil || o != nil {
		t.Fatalf("want no match, got %+v %v", o, err)
	}
}

func TestLookupUppercasesHash(t *testing.T) {
	hash := "0123456789abcdef0123456789abcdef01234567"
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.URL.Query().Get("downloadId")
		w.Write([]byte(`{"records":[]}`))
	}))
	defer srv.Close()
	c, _ := New(Radarr, srv.URL, "k")
	_, _ = c.Lookup(context.Background(), hash)
	if got != "0123456789ABCDEF0123456789ABCDEF01234567" {
		t.Fatalf("sent %q", got)
	}
}
