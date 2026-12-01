package web

import (
	"net/http"
	"time"

	"balun/internal/config"
	"balun/internal/store"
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

// pruneArtCache drops the cached posters and summaries not used within the logs' age limit, as the
// logs are purged (30 days when the logs have no age limit).
func (s *Server) pruneArtCache() {
	age := 30 * 24 * time.Hour
	if d := s.cfg.Logs().MaxAgeDays; d > 0 {
		age = time.Duration(d) * 24 * time.Hour
	}
	s.origins.PruneCache(age)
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
	s.pruneArtCache()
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
	s.pruneArtCache()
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
