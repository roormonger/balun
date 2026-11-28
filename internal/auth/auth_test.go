package auth_test

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"holytranscode/internal/auth"
	"holytranscode/internal/store"
)

func init() { auth.Iterations = 1000 } // fast hashing for tests

func open(t *testing.T, env string) (*auth.Service, *store.Store, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "t.db")
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	s, err := auth.New(st, env)
	if err != nil {
		t.Fatal(err)
	}
	return s, st, path
}

const ip = "192.0.2.10:5555"

func TestNoPasswordMeansOpen(t *testing.T) {
	s, _, _ := open(t, "")
	if st := s.Status(); st.Required || st.Source != "none" {
		t.Fatalf("status: %+v", st)
	}
	if _, err := s.Login(ip, "x"); err != auth.ErrNoPassword {
		t.Fatalf("login with no password set: %v", err)
	}
	h := s.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) }))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/jobs", nil))
	if rec.Code != 200 {
		t.Fatalf("an unprotected GUI answers: %d", rec.Code)
	}
}

func TestSetLoginChangeRemove(t *testing.T) {
	s, st, _ := open(t, "")
	if err := s.SetPassword("", "short"); err == nil {
		t.Fatal("a short password was accepted")
	}
	if err := s.SetPassword("", "correct horse"); err != nil {
		t.Fatal(err)
	}
	if got := s.Status(); !got.Required || got.Source != "db" {
		t.Fatalf("status: %+v", got)
	}
	// the password is stored hashed, never as typed
	var raw map[string]string
	st.GetJSON("auth", &raw)
	if !strings.HasPrefix(raw["hash"], "pbkdf2-sha256$") || strings.Contains(raw["hash"], "correct horse") {
		t.Fatalf("stored: %q", raw["hash"])
	}

	if _, err := s.Login(ip, "wrong"); err != auth.ErrWrongPassword {
		t.Fatalf("wrong password: %v", err)
	}
	tok, err := s.Login(ip, "correct horse")
	if err != nil || !s.Valid(tok) || s.Valid("nonsense") || s.Valid("") {
		t.Fatalf("login: %v", err)
	}

	// changing it needs the current one, and ends every session
	if err := s.SetPassword("wrong", "another password"); err != auth.ErrWrongPassword {
		t.Fatalf("change with a wrong current password: %v", err)
	}
	if !s.Valid(tok) {
		t.Fatal("a refused change must not sign anyone out")
	}
	if err := s.SetPassword("correct horse", "another password"); err != nil {
		t.Fatal(err)
	}
	if s.Valid(tok) {
		t.Fatal("changing the password must end the old sessions")
	}
	if _, err := s.Login(ip, "correct horse"); err == nil {
		t.Fatal("the old password still works")
	}
	tok2, err := s.Login(ip, "another password")
	if err != nil || !s.Valid(tok2) {
		t.Fatalf("new password: %v", err)
	}

	// removing it turns the protection off, and needs the current password
	if err := s.RemovePassword("nope"); err != auth.ErrWrongPassword {
		t.Fatalf("remove with a wrong password: %v", err)
	}
	if err := s.RemovePassword("another password"); err != nil {
		t.Fatal(err)
	}
	if s.Status().Required || s.Valid(tok2) {
		t.Fatal("after removal the GUI is open and sessions are gone")
	}
}

func TestSessionsSurviveARestartAndOnlyHashesAreStored(t *testing.T) {
	s, st, path := open(t, "")
	s.SetPassword("", "correct horse")
	tok, _ := s.Login(ip, "correct horse")
	st.Close()

	st2, _ := store.Open(path)
	defer st2.Close()
	s2, err := auth.New(st2, "")
	if err != nil {
		t.Fatal(err)
	}
	if !s2.Status().Required || !s2.Valid(tok) {
		t.Fatal("a restart must keep the password and the sessions")
	}
	// the token itself is not in the database
	hashes := 0
	for _, h := range []string{tok, "x"} {
		if _, ok, _ := st2.GetSession(h, 0); ok {
			hashes++
		}
	}
	if hashes != 0 {
		t.Fatal("the raw token is stored: only its hash may be")
	}
}

func TestSessionsExpireAndAreKeptAliveWhileUsed(t *testing.T) {
	s, _, _ := open(t, "")
	s.SetPassword("", "correct horse")
	now := time.Now()
	s.SetClock(func() time.Time { return now })
	tok, _ := s.Login(ip, "correct horse")

	now = now.Add(13 * 24 * time.Hour)
	if !s.Valid(tok) { // still inside 14 days; using it extends it
		t.Fatal("expired too early")
	}
	now = now.Add(13 * 24 * time.Hour) // 26 days after login, but only 13 since the last use
	if !s.Valid(tok) {
		t.Fatal("an active session must be kept alive")
	}
	now = now.Add(15 * 24 * time.Hour)
	if s.Valid(tok) {
		t.Fatal("a session unused for more than 14 days must expire")
	}
}

func TestWrongPasswordsLockTheClientOut(t *testing.T) {
	s, _, _ := open(t, "")
	s.SetPassword("", "correct horse")
	now := time.Now()
	s.SetClock(func() time.Time { return now })

	for i := 0; i < 5; i++ {
		if _, err := s.Login(ip, "wrong"); err != auth.ErrWrongPassword {
			t.Fatalf("attempt %d: %v", i, err)
		}
	}
	// now even the right password is refused for a while, for that client only
	_, err := s.Login(ip, "correct horse")
	var locked *auth.LockedError
	if e, ok := err.(*auth.LockedError); !ok {
		t.Fatalf("expected a lockout, got %v", err)
	} else {
		locked = e
	}
	if locked.RetryAfter <= 0 || locked.RetryAfter > time.Minute || !strings.Contains(locked.Error(), "try again") {
		t.Fatalf("lockout: %+v", locked)
	}
	if _, err := s.Login("198.51.100.7:1111", "correct horse"); err != nil {
		t.Fatalf("another client is not locked out: %v", err)
	}
	now = now.Add(61 * time.Second)
	if _, err := s.Login(ip, "correct horse"); err != nil {
		t.Fatalf("after the lockout: %v", err)
	}
	// a success clears the count: four more failures do not lock again
	for i := 0; i < 4; i++ {
		s.Login(ip, "wrong")
	}
	if _, err := s.Login(ip, "correct horse"); err != nil {
		t.Fatalf("four failures after a success must not lock: %v", err)
	}
}

func TestEnvironmentPasswordWins(t *testing.T) {
	s, _, _ := open(t, "from-the-environment")
	if got := s.Status(); !got.Required || got.Source != "env" {
		t.Fatalf("status: %+v", got)
	}
	if _, err := s.Login(ip, "wrong"); err != auth.ErrWrongPassword {
		t.Fatal(err)
	}
	if tok, err := s.Login(ip, "from-the-environment"); err != nil || !s.Valid(tok) {
		t.Fatalf("env password login: %v", err)
	}
	// it cannot be changed or removed from the GUI
	if err := s.SetPassword("from-the-environment", "something else"); err != auth.ErrManagedByEnv {
		t.Fatalf("set: %v", err)
	}
	if err := s.RemovePassword("from-the-environment"); err != auth.ErrManagedByEnv {
		t.Fatalf("remove: %v", err)
	}
}

func TestMiddlewareProtectsTheAPIOnly(t *testing.T) {
	s, _, _ := open(t, "")
	s.SetPassword("", "correct horse")
	h := s.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) }))
	get := func(path, cookie string) int {
		req := httptest.NewRequest("GET", path, nil)
		if cookie != "" {
			req.AddCookie(&http.Cookie{Name: auth.CookieName, Value: cookie})
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code
	}
	tok, _ := s.Login(ip, "correct horse")

	for _, p := range []string{"/api/jobs", "/api/fs/list", "/api/manual/jobs", "/api/clients", "/api/auth/password"} {
		if c := get(p, ""); c != 401 {
			t.Errorf("%s without a session: %d", p, c)
		}
		if c := get(p, "bad"); c != 401 {
			t.Errorf("%s with a bad session: %d", p, c)
		}
		if c := get(p, tok); c != 200 {
			t.Errorf("%s with a session: %d", p, c)
		}
	}
	// sign-in itself, and the page, are public
	for _, p := range []string{"/api/auth/status", "/api/auth/login", "/", "/settings", "/assets/index.js"} {
		if c := get(p, ""); c != 200 {
			t.Errorf("%s must be public: %d", p, c)
		}
	}
}

func TestPasswordRules(t *testing.T) {
	for pw, ok := range map[string]bool{"": false, "1234567": false, "12345678": true, strings.Repeat("x", 200): true, strings.Repeat("x", 201): false} {
		if err := auth.ValidateNew(pw); (err == nil) != ok {
			t.Errorf("ValidateNew(%d chars) = %v", len(pw), err)
		}
	}
}
