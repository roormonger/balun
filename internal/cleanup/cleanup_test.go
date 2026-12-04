package cleanup_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"balun/internal/cleanup"
	"balun/internal/config"
	"balun/internal/origin"
	"balun/internal/store"
)

type origins map[string]*origin.Origin

func (o origins) Find(_ context.Context, id string) *origin.Origin { return o[id] }

type result struct {
	Source   string `json:"source_file"`
	Outcome  string `json:"outcome"`
	PlacedBy string `json:"placed_by"`
}

func TestOnlyImportedFilesAreDeleted(t *testing.T) {
	out := t.TempDir()
	write := func(rel string) {
		p := filepath.Join(out, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	there := func(rel string) bool {
		_, err := os.Stat(filepath.Join(out, filepath.FromSlash(rel)))
		return err == nil
	}
	pack := []string{"Pack/e1.mkv", "Pack/e1.eng.srt", "Pack/e2.mkv", "Pack/e3.mkv"}
	for _, f := range append(pack, "Single/s.mkv", "Old/o.mkv", "Same/x265.mkv", "Movie/m.mkv", "Busy/b.mkv") {
		write(f)
	}

	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	publish := func(id, top string, files ...string) {
		if err := st.SetPublished("qbit", "q", id, store.Published{OutDir: out, Top: top, Files: files}); err != nil {
			t.Fatal(err)
		}
	}
	publish("pack", "Pack", pack...)
	publish("single", "Single", "Single/s.mkv")
	publish("old", "Old", "Old/o.mkv")
	publish("same", "Same", "Same/x265.mkv")
	publish("movie", "Movie", "Movie/m.mkv")
	publish("busy", "Busy", "Busy/b.mkv")
	job := func(id, src, status string) {
		if err := st.AddManualJob(&store.ManualJob{Origin: store.OriginAuto, ClientKind: "qbit", ClientID: "q", ItemID: id, SrcPath: src, Status: status}); err != nil {
			t.Fatal(err)
		}
	}
	job("same", "/torrents/holyarrs/Same/x265.mkv", store.JobDone)
	job("busy", "/torrents/holyarrs/Busy/b.mkv", store.JobRunning)

	now, before := time.Now().Add(time.Second), time.Now().Add(-time.Hour)
	holy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/imports" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"imports": []map[string]any{
			{"UpdatedAt": now, "Result": []result{
				{"/downloads/Pack/e1.mkv", "placed", "copy"},
				{"/downloads/Pack/e2.mkv", "skipped", "none"},
				{"/downloads/Pack/e3.mkv", "refused", "none"},
				{"/downloads/Busy/b.mkv", "placed", "copy"},
				// taken from the torrent's own folder, where the name is the same
				{"/downloads/Torrents/holyarrs/Same/x265.mkv", "placed", "copy"},
			}},
			// an earlier download of the same release, imported before this transcode
			{"UpdatedAt": before, "Result": []result{{"/downloads/Old/o.mkv", "placed", "copy"}}},
			{"UpdatedAt": now, "Result": []result{{"/downloads/Single/s.mkv", "placed", "hardlink"}}},
		}})
	}))
	defer holy.Close()
	radarr := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v3/history" || r.URL.Query().Get("eventType") != "3" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"records": []map[string]any{{
			"downloadId": strings.ToUpper(r.URL.Query().Get("downloadId")), "eventType": "downloadFolderImported",
			"date": now, "data": map[string]string{"droppedPath": "/data/transcoded/Movie/m.mkv"},
		}}})
	}))
	defer radarr.Close()

	cfg, _ := config.Load(st)
	var radarrID string
	cfg.Update(func(s *config.Settings) {
		s.HolyArrs.URL, s.HolyArrs.APIKey = holy.URL, "k"
		radarrID = s.PutApp("radarr", config.App{Name: "Radarr", URL: radarr.URL, APIKey: "k"})
	})
	c := cleanup.New(cfg, st, origins{"movie": {App: "radarr", AppID: radarrID}})

	c.Sweep(context.Background())
	if !there("Pack/e1.mkv") || !there("Single/s.mkv") {
		t.Fatal("switched off, nothing is deleted")
	}

	e := cfg.Engine()
	e.RemoveImported = true
	if err := cfg.SetEngine(e); err != nil {
		t.Fatal(err)
	}
	c.Sweep(context.Background())
	for _, gone := range []string{"Pack/e1.mkv", "Pack/e1.eng.srt", "Single", "Movie"} {
		if there(gone) {
			t.Errorf("%s was imported and is still there", gone)
		}
	}
	for _, kept := range []string{"Pack/e2.mkv", "Pack/e3.mkv", "Old/o.mkv", "Same/x265.mkv", "Busy/b.mkv"} {
		if !there(kept) {
			t.Errorf("%s was not imported and was deleted", kept)
		}
	}
	if !there(".") {
		t.Fatal("the output folder itself stays")
	}
}
