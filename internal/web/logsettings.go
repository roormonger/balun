package web

import (
	"net/http"

	"holytranscode/internal/config"
	"holytranscode/internal/store"
)

type logSettingsView struct {
	Settings config.Logs      `json:"settings"`
	Defaults config.Logs      `json:"defaults"`
	Stats    store.EventStats `json:"stats"`
	Purged   int              `json:"purged"` // logs removed by the request that returned this view
}

func (s *Server) buildLogSettings() (logSettingsView, error) {
	stats, err := s.st.JobEventStats()
	return logSettingsView{Settings: s.cfg.Logs(), Defaults: config.DefaultLogs(), Stats: stats}, err
}

func (s *Server) getLogSettings(w http.ResponseWriter, r *http.Request) {
	v, err := s.buildLogSettings()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// putLogSettings saves the purge rules and applies them right away.
func (s *Server) putLogSettings(w http.ResponseWriter, r *http.Request) {
	var l config.Logs
	if !readJSON(w, r, &l) {
		return
	}
	if err := s.cfg.SetLogs(l); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	n, err := s.manual.PurgeLogs()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "saved, but the purge failed: "+err.Error())
		return
	}
	v, err := s.buildLogSettings()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	v.Purged = n
	writeJSON(w, http.StatusOK, v)
}

// purgeLogs applies the saved rules now.
func (s *Server) purgeLogs(w http.ResponseWriter, r *http.Request) {
	n, err := s.manual.PurgeLogs()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	v, err := s.buildLogSettings()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	v.Purged = n
	writeJSON(w, http.StatusOK, v)
}
