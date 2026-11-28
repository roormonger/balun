package config

import "errors"

const logsSection = "logs"

// Logs says when the per-job processing logs are purged automatically. Each job's log is
// one "item". The oldest are deleted first. A limit of 0 turns that rule off.
type Logs struct {
	// MaxItems keeps the logs of the newest N jobs.
	MaxItems int `json:"maxItems"`
	// MaxAgeDays deletes the logs of jobs whose last activity is older than this.
	MaxAgeDays int `json:"maxAgeDays"`
}

// DefaultLogs keeps the logs of the newest 500 jobs and never purges by age.
func DefaultLogs() Logs { return Logs{MaxItems: 500} }

// Validate returns the first problem found, phrased for the user.
func (l *Logs) Validate() error {
	switch {
	case l.MaxItems < 0 || l.MaxItems > 100000:
		return errors.New("the number of job logs to keep must be between 0 (no limit) and 100000")
	case l.MaxAgeDays < 0 || l.MaxAgeDays > 3650:
		return errors.New("the age limit must be between 0 (never) and 3650 days")
	}
	return nil
}

// Logs returns the log purge settings.
func (s *Service) Logs() Logs {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.logs
}

// SetLogs validates, saves and applies the log purge settings.
func (s *Service) SetLogs(l Logs) error {
	if err := l.Validate(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.st.SetJSON(logsSection, l); err != nil {
		return err
	}
	s.logs = l
	return nil
}
