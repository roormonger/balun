package web

import (
	"errors"
	"net/http"
	"strconv"

	"holytranscode/internal/auth"
)

type authStatus struct {
	Required      bool   `json:"required"`
	Authenticated bool   `json:"authenticated"`
	Source        string `json:"source"`    // env | db | none
	CanChange     bool   `json:"canChange"` // false when the password comes from the environment
}

func (s *Server) buildAuthStatus(r *http.Request) authStatus {
	st := s.auth.Status()
	return authStatus{Required: st.Required, Authenticated: s.auth.Authenticated(r), Source: st.Source, CanChange: st.Source != "env"}
}

func (s *Server) authStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.buildAuthStatus(r))
}

func (s *Server) authLogin(w http.ResponseWriter, r *http.Request) {
	var f struct {
		Password string `json:"password"`
	}
	if !readJSON(w, r, &f) {
		return
	}
	token, err := s.auth.Login(r.RemoteAddr, f.Password)
	var locked *auth.LockedError
	switch {
	case errors.As(err, &locked):
		w.Header().Set("Retry-After", strconv.Itoa(int(locked.RetryAfter.Seconds())+1))
		writeErr(w, http.StatusTooManyRequests, err.Error())
		return
	case errors.Is(err, auth.ErrWrongPassword):
		writeErr(w, http.StatusUnauthorized, "wrong password")
		return
	case err != nil:
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	auth.SetCookie(w, r, token)
	writeJSON(w, http.StatusOK, authStatus{Required: true, Authenticated: true, Source: s.auth.Status().Source, CanChange: s.auth.Status().Source != "env"})
}

func (s *Server) authLogout(w http.ResponseWriter, r *http.Request) {
	s.auth.Logout(auth.Token(r))
	auth.ClearCookie(w, r)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// authError maps a password-change error to a status code and message.
func authError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, auth.ErrWrongPassword):
		writeErr(w, http.StatusForbidden, "the current password is wrong")
	case errors.Is(err, auth.ErrManagedByEnv):
		writeErr(w, http.StatusConflict, err.Error())
	default:
		writeErr(w, http.StatusBadRequest, err.Error())
	}
}

// authSetPassword sets the password (when none is set) or changes it (the current one is
// required). Every session ends, and the caller gets a fresh one so they stay signed in.
func (s *Server) authSetPassword(w http.ResponseWriter, r *http.Request) {
	var f struct {
		Current  string `json:"current"`
		Password string `json:"password"`
	}
	if !readJSON(w, r, &f) {
		return
	}
	if err := s.auth.SetPassword(f.Current, f.Password); err != nil {
		authError(w, err)
		return
	}
	token, err := s.auth.NewSession()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	auth.SetCookie(w, r, token)
	st := s.auth.Status()
	writeJSON(w, http.StatusOK, authStatus{Required: st.Required, Authenticated: true, Source: st.Source, CanChange: st.Source != "env"})
}

// authRemovePassword turns the protection off (the current password is required).
func (s *Server) authRemovePassword(w http.ResponseWriter, r *http.Request) {
	var f struct {
		Current string `json:"current"`
	}
	if !readJSON(w, r, &f) {
		return
	}
	if err := s.auth.RemovePassword(f.Current); err != nil {
		authError(w, err)
		return
	}
	auth.ClearCookie(w, r)
	writeJSON(w, http.StatusOK, s.buildAuthStatus(r))
}
