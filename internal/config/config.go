// Package config holds user settings, persisted in SQLite and edited in the GUI.
package config

import (
	"fmt"
	"strings"
	"sync"

	"balun/internal/pathmap"
	"balun/internal/secrets"
	"balun/internal/store"
)

const section = "clients"

// Qbit is the connection to the REAL qBittorrent.
type Qbit struct {
	URL string `json:"url"`
	// Disabled keeps the saved connection but stops using it.
	Disabled bool `json:"disabled"`
	// Either a username and password, or (qBittorrent 5.2 and newer) an API key.
	Username string `json:"username"`
	Password string `json:"password"`
	APIKey   string `json:"apiKey"`
	// PathMap translates folders as the client reports them into folders as this
	// app sees them (they differ when containers mount the same folder differently).
	PathMap []pathmap.Rule `json:"pathMap"`
}

// Sab is the connection to the REAL SABnzbd.
type Sab struct {
	URL      string `json:"url"`
	APIKey   string `json:"apiKey"`
	Disabled bool   `json:"disabled"`
	// PathMap translates folders as SABnzbd reports them into folders as this app sees them.
	PathMap []pathmap.Rule `json:"pathMap"`
}

// EmulatedSab is the API key the connected apps are given for the emulated SABnzbd.
type EmulatedSab struct {
	APIKey string `json:"apiKey"`
}

// EmulatedQbit are the credentials the connected apps are given for the emulated client.
type EmulatedQbit struct {
	Username string `json:"username"`
	Password string `json:"password"`
	// APIKey is an alternative to the username and password: HolyArrs can sign in to the
	// emulated qBittorrent with a key (sent as "Authorization: Bearer <key>").
	APIKey string `json:"apiKey"`
}

// HolyArrs is this app's own access to the HolyArrs API, optional.
type HolyArrs struct {
	URL    string `json:"url"`
	APIKey string `json:"apiKey"`
}

// App is this app's access to a Sonarr or Radarr, optional.
type App struct {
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
	Sonarr      App          `json:"sonarr"`
	Radarr      App          `json:"radarr"`
}

// secretFields lists every stored credential: they are encrypted in the database.
func (s *Settings) secretFields() []*string {
	return []*string{&s.Qbit.Password, &s.Qbit.APIKey, &s.Emulated.Password, &s.Emulated.APIKey,
		&s.Sab.APIKey, &s.EmulatedSab.APIKey, &s.HolyArrs.APIKey, &s.Sonarr.APIKey, &s.Radarr.APIKey}
}

// sealed returns a copy with every credential encrypted (a nil box stores them as they are).
func (s Settings) sealed(box *secrets.Box) Settings {
	if box == nil {
		return s
	}
	for _, f := range s.secretFields() {
		if !secrets.IsSealed(*f) {
			*f = box.Seal(*f)
		}
	}
	return s
}

// Service gives concurrent-safe access to the settings.
type Service struct {
	mu  sync.RWMutex
	st  *store.Store
	cur Settings
	box *secrets.Box
	// secretsErr is set when saved credentials could not be decrypted (the key changed).
	secretsErr string
	// orphans holds, per credential field, an encrypted value that could not be opened. It is
	// written back untouched while the user has not entered a new value, so editing another
	// setting does not destroy credentials that the old key could still recover.
	orphans []string

	profiles []Profile
	engine   Engine
	logs     Logs
}

// Load reads the settings from the store (defaults if none are saved yet). Credentials
// are kept as they are; use LoadWithSecrets to encrypt them at rest.
func Load(st *store.Store) (*Service, error) { return LoadWithSecrets(st, nil) }

// LoadWithSecrets is Load with the credentials encrypted in the database by box. Credentials
// saved earlier in plain text are encrypted now. A credential that cannot be decrypted
// (the key is different) is left empty and reported by SecretsError.
func LoadWithSecrets(st *store.Store, box *secrets.Box) (*Service, error) {
	s := &Service{st: st, box: box, engine: DefaultEngine(), profiles: []Profile{}, logs: DefaultLogs()}
	if _, err := st.GetJSON(section, &s.cur); err != nil {
		return nil, err
	}
	if err := s.unsealCredentials(); err != nil {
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
	for i := range s.profiles {
		s.profiles[i].upgrade()
	}
	// Unmarshalling into the defaults keeps defaults for any field missing in older saves.
	if _, err := st.GetJSON(engineSection, &s.engine); err != nil {
		return nil, err
	}
	return s, nil
}

// unsealCredentials decrypts what was saved, and encrypts anything still in plain text.
func (s *Service) unsealCredentials() error {
	fields := s.cur.secretFields()
	s.orphans = make([]string, len(fields))
	resave := false
	for i, f := range fields {
		switch {
		case *f == "":
		case secrets.IsSealed(*f):
			raw := *f
			*f = ""
			if s.box == nil {
				s.orphans[i] = raw
				continue
			}
			plain, err := s.box.Open(raw)
			if err != nil {
				s.orphans[i] = raw
				continue
			}
			*f = plain
		default:
			resave = true // saved before encryption existed
		}
	}
	s.updateSecretsErr()
	if s.secretsErr != "" {
		return nil // keep running with those fields empty, and leave the sealed values as they are
	}
	if resave && s.box != nil {
		return s.st.SetJSON(section, s.cur.sealed(s.box))
	}
	return nil
}

// updateSecretsErr recomputes the message about credentials that could not be decrypted.
func (s *Service) updateSecretsErr() {
	n := 0
	for _, o := range s.orphans {
		if o != "" {
			n++
		}
	}
	if n == 0 {
		s.secretsErr = ""
		return
	}
	s.secretsErr = fmt.Sprintf("%d saved credential%s could not be decrypted (the secret key is not the one they were saved with). Enter them again in Settings; "+
		"if you changed SECRET_KEY on purpose, put the old value back to recover them.", n, map[bool]string{true: "", false: "s"}[n == 1])
}

// SecretsSource says where the encryption key came from, or "" when credentials are not encrypted.
func (s *Service) SecretsSource() string {
	if s.box == nil {
		return ""
	}
	return string(s.box.Source)
}

// SecretKey returns the encryption key and its file path, but only when the key lives in the
// key file (when it comes from SECRET_KEY the user already has it).
func (s *Service) SecretKey() (hex, file string, ok bool) {
	if s.box == nil || s.box.Source != secrets.FromFile {
		return "", "", false
	}
	return s.box.KeyHex(), s.box.KeyFile, true
}

// SecretsError says why saved credentials could not be used, or is empty.
func (s *Service) SecretsError() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.secretsErr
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
	toSave := next.sealed(s.box)
	for i, f := range toSave.secretFields() {
		if *f == "" && s.orphans[i] != "" {
			*f = s.orphans[i] // still the old, undecryptable value
		}
	}
	if err := s.st.SetJSON(section, toSave); err != nil {
		return err
	}
	s.cur = next
	for i, f := range next.secretFields() {
		if *f != "" {
			s.orphans[i] = "" // replaced by something the user entered
		}
	}
	s.updateSecretsErr()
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
	s.Sonarr.APIKey = strings.TrimSpace(s.Sonarr.APIKey)
	s.Radarr.APIKey = strings.TrimSpace(s.Radarr.APIKey)
	s.Qbit.APIKey = strings.TrimSpace(s.Qbit.APIKey)
	s.Emulated.APIKey = strings.TrimSpace(s.Emulated.APIKey)
}
