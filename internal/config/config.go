// Package config holds user settings, persisted in SQLite and edited in the GUI.
package config

import (
	"strings"
	"sync"

	"holytranscode/internal/pathmap"
	"holytranscode/internal/store"
)

const section = "clients"

// Qbit is the connection to the REAL qBittorrent.
type Qbit struct {
	URL      string `json:"url"`
	Username string `json:"username"`
	Password string `json:"password"`
	// PathMap translates folders as the client reports them into folders as this
	// app sees them (they differ when containers mount the same folder differently).
	PathMap []pathmap.Rule `json:"pathMap"`
	// Category is the one category HolyArrs uses. Chosen from the real client's
	// own list in the GUI, never typed. Empty means setup is incomplete.
	Category string `json:"category"`
}

// EmulatedQbit are the credentials HolyArrs is given for the emulated client.
type EmulatedQbit struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

// Settings is everything configurable in phase 1.
type Settings struct {
	Qbit     Qbit         `json:"qbit"`
	Emulated EmulatedQbit `json:"emulated_qbit"`
}

// Service gives concurrent-safe access to the settings.
type Service struct {
	mu  sync.RWMutex
	st  *store.Store
	cur Settings
	tc  Transcode
}

// Load reads the settings from the store (defaults if none are saved yet).
func Load(st *store.Store) (*Service, error) {
	s := &Service{st: st, tc: DefaultTranscode()}
	if _, err := st.GetJSON(section, &s.cur); err != nil {
		return nil, err
	}
	// Unmarshalling into the defaults keeps defaults for any field missing in older saves.
	if _, err := st.GetJSON(transcodeSection, &s.tc); err != nil {
		return nil, err
	}
	return s, nil
}

// Get returns a copy of the current settings.
func (s *Service) Get() Settings {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.cur
}

// Update applies fn to a copy of the settings, normalises, saves and swaps it in.
func (s *Service) Update(fn func(*Settings)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := s.cur
	fn(&next)
	normalize(&next)
	if err := s.st.SetJSON(section, next); err != nil {
		return err
	}
	s.cur = next
	return nil
}

func normalize(s *Settings) {
	s.Qbit.URL = strings.TrimRight(strings.TrimSpace(s.Qbit.URL), "/")
	s.Qbit.Username = strings.TrimSpace(s.Qbit.Username)
	s.Qbit.Category = strings.TrimSpace(s.Qbit.Category)
	s.Emulated.Username = strings.TrimSpace(s.Emulated.Username)
}
