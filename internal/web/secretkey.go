package web

import (
	"errors"
	"log"
	"net/http"
	"strconv"

	"balun/internal/auth"
)

type secretKeyStatus struct {
	// Source is "env" when the key comes from SECRET_KEY, "file" when it lives in a key file, "" when
	// credentials are not encrypted.
	Source  string `json:"source"`
	KeyFile string `json:"keyFile,omitempty"`
	// CanReveal is true when the key is in a file and a GUI password is set, so it can be shown
	// to a signed-in user who types that password again.
	CanReveal bool `json:"canReveal"`
}

func (s *Server) buildSecretKeyStatus() secretKeyStatus {
	_, file, inFile := s.cfg.SecretKey()
	st := secretKeyStatus{Source: "", KeyFile: file}
	switch {
	case inFile:
		st.Source = "file"
		st.CanReveal = s.auth.Status().Required
	case s.cfg.SecretsSource() != "":
		st.Source = "env"
	}
	return st
}

func (s *Server) getSecretKeyStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.buildSecretKeyStatus())
}

// confirmPassword asks for the GUI password again before something sensitive is shown. It
// writes the error response itself and reports whether to go on. A GUI password must be set:
// without one, the GUI is open to anyone who can reach it, and secrets are never shown there.
func (s *Server) confirmPassword(w http.ResponseWriter, r *http.Request, password string) bool {
	if !s.auth.Status().Required {
		writeErr(w, http.StatusForbidden, "set a GUI password first: stored keys and passwords are only shown to a signed-in user who confirms it")
		return false
	}
	err := s.auth.Confirm(r.RemoteAddr, password)
	var locked *auth.LockedError
	switch {
	case errors.As(err, &locked):
		w.Header().Set("Retry-After", strconv.Itoa(int(locked.RetryAfter.Seconds())+1))
		writeErr(w, http.StatusTooManyRequests, err.Error())
		return false
	case errors.Is(err, auth.ErrWrongPassword):
		writeErr(w, http.StatusForbidden, "wrong password")
		return false
	case err != nil:
		writeErr(w, http.StatusBadRequest, err.Error())
		return false
	}
	return true
}

// revealSecretKey shows the encryption key to a signed-in user who confirms the GUI password.
// The key is never written to a log, and the answer is not cached.
func (s *Server) revealSecretKey(w http.ResponseWriter, r *http.Request) {
	var f struct {
		Password string `json:"password"`
	}
	if !readJSON(w, r, &f) {
		return
	}
	key, _, inFile := s.cfg.SecretKey()
	if !inFile {
		writeErr(w, http.StatusBadRequest, "the key comes from the SECRET_KEY environment variable, so you already have it")
		return
	}
	if !s.confirmPassword(w, r, f.Password) {
		return
	}
	log.Printf("the encryption key was shown to %s", clientAddr(r))
	writeJSON(w, http.StatusOK, map[string]string{"key": key, "line": "SECRET_KEY=" + key})
}

func clientAddr(r *http.Request) string { return r.RemoteAddr }

type revealedQbit struct {
	Password string `json:"password"`
	APIKey   string `json:"apiKey"`
}

// revealedSecrets is every stored credential in plain text, for the Settings page's "Reveal keys".
type revealedSecrets struct {
	// Qbit, Sab, Sonarr and Radarr hold the credentials of each saved entry, by its id.
	Qbit              map[string]revealedQbit `json:"qbit"`
	Sab               map[string]string       `json:"sab"`
	Sonarr            map[string]string       `json:"sonarr"`
	Radarr            map[string]string       `json:"radarr"`
	EmulatedPassword  string                  `json:"emulatedPassword"`
	EmulatedAPIKey    string                  `json:"emulatedApiKey"`
	EmulatedSabAPIKey string                  `json:"emulatedSabApiKey"`
	HolyArrsAPIKey    string                  `json:"holyarrsApiKey"`
	// EncryptionKey is set only when the key lives in the key file (otherwise the user has it already).
	EncryptionKey string `json:"encryptionKey,omitempty"`
}

// revealAllSecrets returns every stored password and key after the GUI password is confirmed.
// The response is not cached, and nothing but the fact of the request is logged.
func (s *Server) revealAllSecrets(w http.ResponseWriter, r *http.Request) {
	var f struct {
		Password string `json:"password"`
	}
	if !readJSON(w, r, &f) {
		return
	}
	if !s.confirmPassword(w, r, f.Password) {
		return
	}
	c := s.cfg.Get()
	out := revealedSecrets{
		Qbit: map[string]revealedQbit{}, Sab: map[string]string{}, Sonarr: map[string]string{}, Radarr: map[string]string{},
		EmulatedPassword: c.Emulated.Password, EmulatedAPIKey: c.Emulated.APIKey,
		EmulatedSabAPIKey: c.EmulatedSab.APIKey, HolyArrsAPIKey: c.HolyArrs.APIKey,
	}
	for _, q := range c.Qbits {
		out.Qbit[q.ID] = revealedQbit{q.Password, q.APIKey}
	}
	for _, sb := range c.Sabs {
		out.Sab[sb.ID] = sb.APIKey
	}
	for _, a := range c.Sonarrs {
		out.Sonarr[a.ID] = a.APIKey
	}
	for _, a := range c.Radarrs {
		out.Radarr[a.ID] = a.APIKey
	}
	if key, _, ok := s.cfg.SecretKey(); ok {
		out.EncryptionKey = key
	}
	log.Printf("the stored keys and passwords were shown to %s", clientAddr(r))
	writeJSON(w, http.StatusOK, out)
}
