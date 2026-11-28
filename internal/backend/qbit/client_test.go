package qbit_test

import (
	"context"
	"strings"
	"testing"

	backend "holytranscode/internal/backend/qbit"
	"holytranscode/internal/testutil"
)

func TestSigningInWithAnAPIKey(t *testing.T) {
	fake := testutil.NewFakeQbit()
	defer fake.Close()
	fake.APIKey = "qbt_realkey"
	ctx := context.Background()

	cl, err := backend.NewWithKey(fake.URL, "qbt_realkey")
	if err != nil {
		t.Fatal(err)
	}
	if v, err := cl.Version(ctx); err != nil || v != "v5.0.0" {
		t.Fatalf("version: %q %v", v, err)
	}
	if cats, err := cl.Categories(ctx); err != nil || len(cats) == 0 {
		t.Fatalf("categories: %v %v", cats, err)
	}
	if ts, err := cl.TorrentsInCategory(ctx, "holyarrs"); err != nil || len(ts) != 1 {
		t.Fatalf("torrents: %v %v", ts, err)
	}
	if fake.LoginCount() != 0 {
		t.Fatal("with an API key there is no login")
	}
	for _, a := range fake.Authorizations() {
		if a != "Bearer qbt_realkey" {
			t.Fatalf("Authorization header: %q", a)
		}
	}

	// a manager's own Authorization header is replaced by ours, never passed along
	resp, err := cl.Do(ctx, "GET", "/api/v2/app/version", map[string][]string{"Authorization": {"Bearer the-managers-key"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("status %d", resp.StatusCode)
	}

	// a wrong key is explained
	bad, _ := backend.NewWithKey(fake.URL, "wrong")
	if _, err := bad.Version(ctx); err == nil || !strings.Contains(err.Error(), "refused the API key") {
		t.Fatalf("wrong key: %v", err)
	}
	if _, err := backend.NewWithKey(fake.URL, "  "); err == nil {
		t.Fatal("an empty key was accepted")
	}
}
