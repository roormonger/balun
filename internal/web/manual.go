package web

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	"balun/internal/manual"
	"balun/internal/store"
)

// Start begins running queued manual jobs until ctx is cancelled.
func (s *Server) Start(ctx context.Context) error { return s.manual.Start(ctx) }

// Manager is the job queue, for the watcher that queues finished downloads.
func (s *Server) Manager() *manual.Manager { return s.manual }

// Close stops running manual jobs (they start over next time) and waits for them.
func (s *Server) Close() { s.manual.Stop() }

func jobID(r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	return id, err == nil
}

func jobError(w http.ResponseWriter, err error) {
	status := http.StatusBadRequest
	if errors.Is(err, store.ErrNoJob) {
		status = http.StatusNotFound
	}
	writeErr(w, status, err.Error())
}

func (s *Server) listManual(w http.ResponseWriter, r *http.Request) {
	jobs, err := s.manual.List()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"jobs": jobs, "limit": s.cfg.Engine().Queue.Concurrency})
}

func (s *Server) scanManual(w http.ResponseWriter, r *http.Request) {
	var f struct {
		Paths     []string `json:"paths"`
		ProfileID string   `json:"profileId"`
	}
	if !readJSON(w, r, &f) {
		return
	}
	res, err := s.manual.Scan(f.Paths, f.ProfileID)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) enqueueManual(w http.ResponseWriter, r *http.Request) {
	var req manual.EnqueueRequest
	if !readJSON(w, r, &req) {
		return
	}
	res, err := s.manual.Enqueue(req)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) logManual(w http.ResponseWriter, r *http.Request) {
	id, ok := jobID(r)
	if !ok {
		writeErr(w, http.StatusBadRequest, "bad job id")
		return
	}
	events, err := s.manual.Log(id)
	if err != nil {
		jobError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"events": events})
}

func (s *Server) cancelManual(w http.ResponseWriter, r *http.Request) {
	id, ok := jobID(r)
	if !ok {
		writeErr(w, http.StatusBadRequest, "bad job id")
		return
	}
	if err := s.manual.Cancel(id); err != nil {
		jobError(w, err)
		return
	}
	s.listManual(w, r)
}

func (s *Server) retryManual(w http.ResponseWriter, r *http.Request) {
	id, ok := jobID(r)
	if !ok {
		writeErr(w, http.StatusBadRequest, "bad job id")
		return
	}
	if err := s.manual.Retry(id); err != nil {
		jobError(w, err)
		return
	}
	s.listManual(w, r)
}

func (s *Server) removeManual(w http.ResponseWriter, r *http.Request) {
	id, ok := jobID(r)
	if !ok {
		writeErr(w, http.StatusBadRequest, "bad job id")
		return
	}
	if err := s.manual.Remove(id); err != nil {
		jobError(w, err)
		return
	}
	s.listManual(w, r)
}

func (s *Server) clearManual(w http.ResponseWriter, r *http.Request) {
	if _, err := s.manual.ClearFinished(); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.listManual(w, r)
}

// stats returns the dashboard totals.
func (s *Server) stats(w http.ResponseWriter, r *http.Request) {
	t, err := s.st.Stats()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]int64{
		"files":        t[store.StatFiles],
		"bytesSaved":   t[store.StatBytesSaved],
		"audioRemoved": t[store.StatAudioRemoved],
		"subsRemoved":  t[store.StatSubsRemoved],
	})
}
