// Package auth protects the GUI with a password. The password is stored as a salted
// PBKDF2 hash (never the password itself), or comes from the GUI_PASSWORD environment
// variable, which then takes precedence. A sign-in gives a random session token in a
// cookie; only a hash of the token is stored, so sessions survive a restart and a copy of
// the database cannot be used to sign in. Failed sign-ins are slowed down by a lockout.
//
// Only the GUI's JSON API is protected. The built page itself is public (it holds no
// secrets and has to be able to show the sign-in form), and the emulated qBittorrent and
// SABnzbd have their own credentials.
package auth

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"holytranscode/internal/store"
)

// Iterations is the PBKDF2 work factor for new hashes (tests lower it to run fast).
var Iterations = 600_000

const (
	// CookieName is the session cookie.
	CookieName  = "ht_session"
	sessionTTL  = 14 * 24 * time.Hour
	extendAfter = 24 * time.Hour
	section     = "auth"

	maxFailures = 5
	failWindow  = 10 * time.Minute
	lockFor     = time.Minute
)

// Errors a caller can show to the user.
var (
	ErrWrongPassword = errors.New("wrong password")
	ErrManagedByEnv  = errors.New("the password is set by the GUI_PASSWORD environment variable: change or remove it there")
	ErrNoPassword    = errors.New("no password is set")
)

// LockedError means too many wrong passwords were tried.
type LockedError struct{ RetryAfter time.Duration }

func (e *LockedError) Error() string {
	return fmt.Sprintf("too many wrong passwords: try again in %d seconds", int(e.RetryAfter.Seconds())+1)
}

type failure struct {
	count       int
	first       time.Time
	lockedUntil time.Time
}

// Service is the GUI's sign-in.
type Service struct {
	st          *store.Store
	envPassword string

	mu    sync.Mutex
	hash  string // the stored password hash ("" when none)
	fails map[string]*failure
	now   func() time.Time
}

// New loads the password setting. GUI_PASSWORD in the environment wins over a stored password.
func New(st *store.Store, envPassword string) (*Service, error) {
	s := &Service{st: st, envPassword: envPassword, fails: map[string]*failure{}, now: time.Now}
	var saved struct {
		Hash string `json:"hash"`
	}
	if _, err := st.GetJSON(section, &saved); err != nil {
		return nil, err
	}
	s.hash = saved.Hash
	_ = st.PurgeExpiredSessions(s.now().UnixMilli())
	return s, nil
}

// SetClock replaces the clock (for tests).
func (s *Service) SetClock(now func() time.Time) {
	s.mu.Lock()
	s.now = now
	s.mu.Unlock()
}

// Status says whether a sign-in is needed and where the password comes from.
type Status struct {
	Required bool   `json:"required"`
	Source   string `json:"source"` // env | db | none
}

// Status reports the current protection.
func (s *Service) Status() Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case s.envPassword != "":
		return Status{true, "env"}
	case s.hash != "":
		return Status{true, "db"}
	}
	return Status{false, "none"}
}

// ---- hashing -----------------------------------------------------------

func hashPassword(pw string) (string, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key, err := pbkdf2.Key(sha256.New, pw, salt, Iterations, 32)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("pbkdf2-sha256$%d$%s$%s", Iterations, base64.RawStdEncoding.EncodeToString(salt), base64.RawStdEncoding.EncodeToString(key)), nil
}

func verifyHash(stored, pw string) bool {
	parts := strings.Split(stored, "$")
	if len(parts) != 4 || parts[0] != "pbkdf2-sha256" {
		return false
	}
	iter, err := strconv.Atoi(parts[1])
	if err != nil || iter < 1 {
		return false
	}
	salt, err1 := base64.RawStdEncoding.DecodeString(parts[2])
	want, err2 := base64.RawStdEncoding.DecodeString(parts[3])
	if err1 != nil || err2 != nil {
		return false
	}
	got, err := pbkdf2.Key(sha256.New, pw, salt, iter, len(want))
	return err == nil && subtle.ConstantTimeCompare(got, want) == 1
}

// check compares a typed password with the active one (the environment's, else the stored one).
func (s *Service) check(pw string) bool {
	s.mu.Lock()
	env, hash := s.envPassword, s.hash
	s.mu.Unlock()
	switch {
	case env != "":
		return subtle.ConstantTimeCompare([]byte(env), []byte(pw)) == 1
	case hash != "":
		return verifyHash(hash, pw)
	}
	return false
}

func tokenHash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// ---- sign in and out ---------------------------------------------------

func clientIP(addr string) string {
	if h, _, err := net.SplitHostPort(addr); err == nil {
		return h
	}
	return addr
}

// attempt checks a typed password for a client, counting wrong tries: five in a row lock
// that client out for a minute.
func (s *Service) attempt(remoteAddr, password string) error {
	if !s.Status().Required {
		return ErrNoPassword
	}
	ip := clientIP(remoteAddr)
	s.mu.Lock()
	now := s.now()
	if f := s.fails[ip]; f != nil && now.Before(f.lockedUntil) {
		wait := f.lockedUntil.Sub(now)
		s.mu.Unlock()
		return &LockedError{RetryAfter: wait}
	}
	s.mu.Unlock()

	if !s.check(password) {
		s.mu.Lock()
		f := s.fails[ip]
		if f == nil || now.Sub(f.first) > failWindow {
			f = &failure{first: now}
			s.fails[ip] = f
		}
		f.count++
		if f.count >= maxFailures {
			f.lockedUntil, f.count = now.Add(lockFor), 0
			f.first = now
		}
		s.mu.Unlock()
		return ErrWrongPassword
	}
	s.mu.Lock()
	delete(s.fails, ip)
	s.mu.Unlock()
	return nil
}

// Login checks the password for a client and starts a session, returning its token.
func (s *Service) Login(remoteAddr, password string) (string, error) {
	if err := s.attempt(remoteAddr, password); err != nil {
		return "", err
	}
	return s.newSession()
}

// Confirm asks a signed-in user for the password again before something sensitive (no
// session is created). Wrong tries count toward the same lockout as signing in.
func (s *Service) Confirm(remoteAddr, password string) error { return s.attempt(remoteAddr, password) }

func (s *Service) newSession() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	token := base64.RawURLEncoding.EncodeToString(b)
	s.mu.Lock()
	now := s.now()
	s.mu.Unlock()
	if err := s.st.AddSession(tokenHash(token), now.UnixMilli(), now.Add(sessionTTL).UnixMilli()); err != nil {
		return "", err
	}
	return token, nil
}

// Valid reports whether a session token is good, and keeps an active session alive.
func (s *Service) Valid(token string) bool {
	if token == "" {
		return false
	}
	s.mu.Lock()
	now := s.now()
	s.mu.Unlock()
	h := tokenHash(token)
	ss, ok, err := s.st.GetSession(h, now.UnixMilli())
	if err != nil || !ok {
		return false
	}
	if ss.Expires-now.UnixMilli() < (sessionTTL - extendAfter).Milliseconds() {
		_ = s.st.ExtendSession(h, now.Add(sessionTTL).UnixMilli())
	}
	return true
}

// Logout ends one session.
func (s *Service) Logout(token string) {
	if token != "" {
		_ = s.st.DeleteSession(tokenHash(token))
	}
}

// ---- changing the password ---------------------------------------------

// ValidateNew checks a new password against the rules.
func ValidateNew(pw string) error {
	switch n := utf8.RuneCountInString(pw); {
	case n < 8:
		return errors.New("the password must be at least 8 characters")
	case n > 200:
		return errors.New("the password is too long (200 characters at most)")
	}
	return nil
}

// SetPassword sets or changes the stored password. When one is already set, the current
// password must be given. Every session is ended: the caller signs in again (or is given a
// new session by the handler).
func (s *Service) SetPassword(current, next string) error {
	s.mu.Lock()
	env, hash := s.envPassword, s.hash
	s.mu.Unlock()
	if env != "" {
		return ErrManagedByEnv
	}
	if err := ValidateNew(next); err != nil {
		return err
	}
	if hash != "" && !verifyHash(hash, current) {
		return ErrWrongPassword
	}
	h, err := hashPassword(next)
	if err != nil {
		return err
	}
	return s.store(h)
}

// RemovePassword turns the protection off (the current password is required).
func (s *Service) RemovePassword(current string) error {
	s.mu.Lock()
	env, hash := s.envPassword, s.hash
	s.mu.Unlock()
	if env != "" {
		return ErrManagedByEnv
	}
	if hash == "" {
		return nil
	}
	if !verifyHash(hash, current) {
		return ErrWrongPassword
	}
	return s.store("")
}

func (s *Service) store(hash string) error {
	if err := s.st.SetJSON(section, map[string]string{"hash": hash}); err != nil {
		return err
	}
	if err := s.st.DeleteAllSessions(); err != nil {
		return err
	}
	s.mu.Lock()
	s.hash = hash
	s.mu.Unlock()
	return nil
}

// NewSession starts a session without a password check, for a caller who has just proved
// who they are another way (they set or changed the password).
func (s *Service) NewSession() (string, error) { return s.newSession() }

// ---- http --------------------------------------------------------------

// SetCookie gives the browser its session cookie.
func SetCookie(w http.ResponseWriter, r *http.Request, token string) {
	http.SetCookie(w, &http.Cookie{Name: CookieName, Value: token, Path: "/", HttpOnly: true,
		SameSite: http.SameSiteLaxMode, Secure: isHTTPS(r), MaxAge: int(sessionTTL.Seconds())})
}

// ClearCookie removes the session cookie.
func ClearCookie(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{Name: CookieName, Value: "", Path: "/", HttpOnly: true,
		SameSite: http.SameSiteLaxMode, Secure: isHTTPS(r), MaxAge: -1})
}

func isHTTPS(r *http.Request) bool {
	return r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}

// Token returns the session token a request carries, or "".
func Token(r *http.Request) string {
	if c, err := r.Cookie(CookieName); err == nil {
		return c.Value
	}
	return ""
}

// Authenticated reports whether the request may use the protected API.
func (s *Service) Authenticated(r *http.Request) bool {
	return !s.Status().Required || s.Valid(Token(r))
}

// open lists the API paths that work without signing in.
func open(path string) bool { return path == "/api/auth/status" || path == "/api/auth/login" }

// Middleware refuses the GUI's API (everything under /api/) until the browser has signed
// in, when a password is set. The page and its scripts stay public.
func (s *Service) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") && !open(r.URL.Path) && !s.Authenticated(r) {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Cache-Control", "no-store")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":"sign in required"}`))
			return
		}
		next.ServeHTTP(w, r)
	})
}
