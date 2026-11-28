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
}

// Sab is the connection to the REAL SABnzbd.
type Sab struct {
	URL    string `json:"url"`
	APIKey string `json:"apiKey"`
	// PathMap translates folders as SABnzbd reports them into folders as this app sees them.
	PathMap []pathmap.Rule `json:"pathMap"`
}

// EmulatedSab is the API key HolyArrs is given for the emulated SABnzbd.
type EmulatedSab struct {
	APIKey string `json:"apiKey"`
}

// EmulatedQbit are the credentials HolyArrs is given for the emulated client.
type EmulatedQbit struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

// HolyArrs is this app's own (read-only) access to the HolyArrs API, optional.
type HolyArrs struct {
	URL    string `json:"url"`
	APIKey string `json:"apiKey"`
}

// Settings is everything configurable about the download clients.
type Settings struct {
	Qbit        Qbit         `json:"qbit"`
	Emulated    EmulatedQbit `json:"emulated_qbit"`
	Sab         Sab          `json:"sab"`
	EmulatedSab EmulatedSab  `json:"emulated_sab"`
	HolyArrs    HolyArrs     `json:"holyarrs"`
}

// Service gives concurrent-safe access to the settings.
type Service struct {
	mu  sync.RWMutex
	st  *store.Store
	cur Settings

	profiles []Profile
	engine   Engine
	logs     Logs
}

// Load reads the settings from the store (defaults if none are saved yet).
func Load(st *store.Store) (*Service, error) {
	s := &Service{st: st, engine: DefaultEngine(), profiles: []Profile{}, logs: DefaultLogs()}
	if _, err := st.GetJSON(section, &s.cur); err != nil {
		return nil, err
	}
	if _, err := st.GetJSON(logsSection, &s.logs); err != nil {
		return nil, err
	}
	found, err := st.GetJSON(profilesSection, &s.profiles)
	if err != nil {
		return nil, err
	}
	if !found {
		return s, s.migrate()
	}
	if s.profiles == nil {
		s.profiles = []Profile{}
	}
	// Unmarshalling into the defaults keeps defaults for any field missing in older saves.
	if _, err := st.GetJSON(engineSection, &s.engine); err != nil {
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
	s.Emulated.Username = strings.TrimSpace(s.Emulated.Username)
	s.Sab.URL = strings.TrimRight(strings.TrimSpace(s.Sab.URL), "/")
	s.Sab.APIKey = strings.TrimSpace(s.Sab.APIKey)
	s.EmulatedSab.APIKey = strings.TrimSpace(s.EmulatedSab.APIKey)
	s.HolyArrs.APIKey = strings.TrimSpace(s.HolyArrs.APIKey)
}
