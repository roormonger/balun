package web

import (
	"errors"
	"net/http"
	"strconv"

	"holytranscode/internal/auth"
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
	switch {
	case !inFile:
		writeErr(w, http.StatusBadRequest, "the key comes from the SECRET_KEY environment variable, so you already have it")
		return
	case !s.auth.Status().Required:
		writeErr(w, http.StatusForbidden, "set a GUI password first: the key is only shown to a signed-in user who confirms it (or read the key file on the host)")
		return
	}
	err := s.auth.Confirm(r.RemoteAddr, f.Password)
	var locked *auth.LockedError
	switch {
	case errors.As(err, &locked):
		w.Header().Set("Retry-After", strconv.Itoa(int(locked.RetryAfter.Seconds())+1))
		writeErr(w, http.StatusTooManyRequests, err.Error())
		return
	case errors.Is(err, auth.ErrWrongPassword):
		writeErr(w, http.StatusForbidden, "wrong password")
		return
	case err != nil:
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"key": key, "line": "SECRET_KEY=" + key})
}
