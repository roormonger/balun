package qbit_test

import (
	"net/http"
	"strings"
	"testing"

	"holytranscode/internal/config"
)

// HolyArrs can sign in with an API key (qBittorrent 5.2 and newer) instead of a login.
func TestDoorAcceptsABearerKey(t *testing.T) {
	e := setup(t)
	e.cfg.Update(func(s *config.Settings) { s.Emulated.APIKey = "holy-bearer-key-1" })

	call := func(auth string) int {
		req, _ := http.NewRequest("GET", e.door.URL+"/api/v2/app/version", nil)
		if auth != "" {
			req.Header.Set("Authorization", auth)
		}
		resp, err := http.DefaultClient.Do(req) // no cookie jar: only the header can authenticate
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	if c := call("Bearer holy-bearer-key-1"); c != 200 {
		t.Fatalf("right key: %d", c)
	}
	for _, bad := range []string{"", "Bearer wrong", "Bearer ", "holy-bearer-key-1", "Basic aG9seTpwdw=="} {
		if c := call(bad); c != http.StatusForbidden {
			t.Fatalf("%q: %d", bad, c)
		}
	}
	// the manager's key is its own business: the real qBittorrent (which here uses a login)
	// never sees it
	for _, a := range e.fake.Authorizations() {
		if strings.Contains(a, "holy-bearer-key-1") {
			t.Fatalf("the manager's API key was forwarded to the real client: %q", a)
		}
	}
	// with no key set, an empty "Bearer " never matches
	e.cfg.Update(func(s *config.Settings) { s.Emulated.APIKey = "" })
	if c := call("Bearer "); c != http.StatusForbidden {
		t.Fatalf("empty key: %d", c)
	}
}
