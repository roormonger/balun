package web

import (
	"errors"
	"net/http"

	"balun/internal/config"
	"balun/internal/holyarrs"
)

// holyView is this app's connection to the HolyArrs API, without the key.
type holyView struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Kind       string `json:"kind"`
	URL        string `json:"url"`
	HasKey     bool   `json:"hasKey"`
	Configured bool   `json:"configured"`
	Connected  bool   `json:"connected"`
	Version    string `json:"version"`
	Error      string `json:"error"`
}

func (s *Server) buildHolyArrs(r *http.Request) holyView {
	h := s.cfg.Get().HolyArrs
	v := holyView{ID: "holyarrs", Name: "HolyArrs", Kind: "holyarrs", URL: h.URL, HasKey: h.APIKey != "", Configured: h.URL != ""}
	if !v.Configured {
		return v
	}
	if h.APIKey == "" {
		v.Error = "Enter an API key."
		return v
	}
	c, err := holyarrs.New(h.URL, h.APIKey)
	if err != nil {
		v.Error = err.Error()
		return v
	}
	cx, cancel := ctx(r)
	defer cancel()
	rep := c.Ping(cx)
	v.Connected, v.Version, v.Error = rep.Connected, rep.Version, rep.Error
	return v
}

func (s *Server) getHolyArrs(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.buildHolyArrs(r))
}

type holyForm struct {
	ID     string `json:"id"` // the saved app to take a blank key from (when testing)
	Name   string `json:"name"`
	URL    string `json:"url"`
	APIKey string `json:"apiKey"`
}

// resolve cleans the address and decides which key to use. A blank key means "keep the
// saved one", but only for the same host: a saved key is never sent to a new address.
func (f *holyForm) resolve(saved config.HolyArrs) error {
	f.URL = holyarrs.Normalize(f.URL)
	if f.URL == "" {
		return nil
	}
	if f.APIKey == "" {
		switch {
		case saved.APIKey == "":
			return errors.New("enter the API key (make one under Settings > API in HolyArrs)")
		case holyarrs.Host(f.URL) != holyarrs.Host(saved.URL):
			return errors.New("type the API key again when you change the address to another host")
		}
		f.APIKey = saved.APIKey
	}
	return nil
}

func (s *Server) testHolyArrs(w http.ResponseWriter, r *http.Request) {
	var f holyForm
	if !readJSON(w, r, &f) {
		return
	}
	if err := f.resolve(s.cfg.Get().HolyArrs); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	c, err := holyarrs.New(f.URL, f.APIKey)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	cx, cancel := ctx(r)
	defer cancel()
	writeJSON(w, http.StatusOK, c.Check(cx))
}

// saveHolyArrs stores the address and key. An empty address removes the connection.
func (s *Server) saveHolyArrs(w http.ResponseWriter, r *http.Request) {
	var f holyForm
	if !readJSON(w, r, &f) {
		return
	}
	if err := f.resolve(s.cfg.Get().HolyArrs); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if f.URL == "" {
		f.APIKey = ""
	} else if _, err := holyarrs.New(f.URL, f.APIKey); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.cfg.Update(func(c *config.Settings) { c.HolyArrs.URL, c.HolyArrs.APIKey = f.URL, f.APIKey }); err != nil {
		writeErr(w, http.StatusInternalServerError, "could not save: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.buildHolyArrs(r))
}
