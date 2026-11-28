package sab_test

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"testing"

	"holytranscode/internal/backend/sab"
	"holytranscode/internal/testutil"
)

func TestVersionCategoriesAndJobs(t *testing.T) {
	fake := testutil.NewFakeSab()
	defer fake.Close()
	cl, err := sab.New(fake.URL+"/", testutil.SabKey)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	if v, err := cl.Version(ctx); err != nil || v != "4.3.2" {
		t.Fatalf("version: %q %v", v, err)
	}
	cats, err := cl.Categories(ctx)
	if err != nil || strings.Join(cats, ",") != "movies,tv" {
		t.Fatalf("categories must drop the * catch-all and be sorted: %v %v", cats, err)
	}

	tv, err := cl.JobsInCategory(ctx, "tv")
	if err != nil || len(tv) != 1 || tv[0].Name != "Show.S01E01.1080p" || tv[0].Progress != 0.42 || tv[0].Done {
		t.Fatalf("queue job: %+v %v", tv, err)
	}
	mv, err := cl.JobsInCategory(ctx, "movies")
	if err != nil || len(mv) != 2 {
		t.Fatalf("history jobs: %+v %v", mv, err)
	}
	if !mv[0].Done || mv[0].Progress != 1 || mv[0].Size != 2147483648 || mv[0].Storage != "/downloads/complete/movies/Movie.2024.1080p" {
		t.Fatalf("completed job: %+v", mv[0])
	}
	if mv[1].Done || mv[1].State != "Failed" {
		t.Fatalf("failed job must not count as done: %+v", mv[1])
	}
	if none, _ := cl.JobsInCategory(ctx, "nope"); len(none) != 0 {
		t.Fatalf("exact category match only: %+v", none)
	}
}

func TestWrongKeyAndBadURL(t *testing.T) {
	fake := testutil.NewFakeSab()
	defer fake.Close()
	cl, _ := sab.New(fake.URL, "wrong")
	if _, err := cl.Version(context.Background()); err == nil || !strings.Contains(err.Error(), "API Key Incorrect") {
		t.Fatalf("a wrong key must be reported by SABnzbd's own words: %v", err)
	}
	if _, err := sab.New("", "k"); err == nil {
		t.Fatal("empty URL accepted")
	}
	if _, err := sab.New("ftp://x", "k"); err == nil {
		t.Fatal("non-http URL accepted")
	}
	// a URL base such as /sabnzbd works
	cl2, _ := sab.New(fake.URL+"/sabnzbd", testutil.SabKey)
	if v, err := cl2.Version(context.Background()); err != nil || v == "" {
		t.Fatalf("url base: %q %v", v, err)
	}
}

// SABnzbd takes its key in the address, so a network error must never carry it out.
func TestErrorsNeverCarryTheAPIKey(t *testing.T) {
	const key = "super-secret-sab-key-1234"
	cl, _ := sab.New("http://127.0.0.1:1", key) // nothing listens there
	for name, err := range map[string]error{
		"version":    func() error { _, e := cl.Version(context.Background()); return e }(),
		"categories": func() error { _, e := cl.Categories(context.Background()); return e }(),
		"jobs":       func() error { _, e := cl.JobsInCategory(context.Background(), "x"); return e }(),
	} {
		if err == nil || strings.Contains(err.Error(), key) || !strings.Contains(err.Error(), "cannot reach SABnzbd") {
			t.Errorf("%s: %v", name, err)
		}
	}
	resp, err := cl.Forward(context.Background(), "GET", url.Values{"mode": {"queue"}}, nil, nil)
	if resp != nil {
		resp.Body.Close()
	}
	if err == nil || strings.Contains(err.Error(), key) {
		t.Fatalf("forward: %v", err)
	}
	// and the original error is still there for errors.Is
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := cl.Version(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("the cause must stay reachable: %v", err)
	}
}
