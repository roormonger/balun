// Package config holds user settings, persisted in SQLite and edited in the GUI.
package config

import (
	"fmt"
	"os"
	"strings"
	"sync"

	"balun/internal/pathmap"
	"balun/internal/secrets"
	"balun/internal/store"
)

const section = "clients"

// Qbit is the connection to one REAL qBittorrent. There can be several.
type Qbit struct {
	// ID never changes once made: it is also the URL base the connected apps use to reach this
	// client through Balun (http://balun:8081/<id>).
	ID   string `json:"id"`
	Name string `json:"name"`
	URL  string `json:"url"`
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

// Sab is the connection to one REAL SABnzbd. There can be several.
type Sab struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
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

// App is this app's access to one Sonarr or Radarr instance, optional.
type App struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	URL    string `json:"url"`
	APIKey string `json:"apiKey"`
}

// Settings is everything configurable about the download clients and the connected apps.
type Settings struct {
	Qbits       []Qbit       `json:"qbits"`
	Emulated    EmulatedQbit `json:"emulated_qbit"`
	Sabs        []Sab        `json:"sabs"`
	EmulatedSab EmulatedSab  `json:"emulated_sab"`
	HolyArrs    HolyArrs     `json:"holyarrs"`
	Sonarrs     []App        `json:"sonarrs"`
	Radarrs     []App        `json:"radarrs"`

	// What older versions saved: one of each. Read once on load, turned into the lists, then dropped.
	LegacyQbit   *Qbit `json:"qbit,omitempty"`
	LegacySab    *Sab  `json:"sab,omitempty"`
	LegacySonarr *App  `json:"sonarr,omitempty"`
	LegacyRadarr *App  `json:"radarr,omitempty"`
}

// Active says whether the client is set up and switched on.
func (q Qbit) Active() bool { return strings.TrimSpace(q.URL) != "" && !q.Disabled }

// Active says whether the client is set up and switched on.
func (s Sab) Active() bool { return strings.TrimSpace(s.URL) != "" && !s.Disabled }

// QbitByID finds a download client by its id.
func (s Settings) QbitByID(id string) (Qbit, bool) {
	for _, q := range s.Qbits {
		if q.ID == id {
			return q, true
		}
	}
	return Qbit{}, false
}

// SabByID finds a download client by its id.
func (s Settings) SabByID(id string) (Sab, bool) {
	for _, c := range s.Sabs {
		if c.ID == id {
			return c, true
		}
	}
	return Sab{}, false
}

// Apps returns the saved instances of "sonarr" or "radarr".
func (s Settings) Apps(kind string) []App {
	if kind == "radarr" {
		return s.Radarrs
	}
	return s.Sonarrs
}

// AppByID finds a Sonarr or Radarr by its id.
func (s Settings) AppByID(kind, id string) (App, bool) {
	for _, a := range s.Apps(kind) {
		if a.ID == id {
			return a, true
		}
	}
	return App{}, false
}

// item is what the three kinds of instance have in common.
type item interface {
	ident() *string
	label() *string
}

func (q *Qbit) ident() *string { return &q.ID }
func (q *Qbit) label() *string { return &q.Name }
func (s *Sab) ident() *string  { return &s.ID }
func (s *Sab) label() *string  { return &s.Name }
func (a *App) ident() *string  { return &a.ID }
func (a *App) label() *string  { return &a.Name }

// upsert replaces the entry with v's id, or appends v as a new entry (made an id and a name when
// it has none). It returns the list and the id.
func upsert[T any, P interface {
	*T
	item
}](list []T, v T, defaultName string) ([]T, string) {
	p := P(&v)
	if *p.ident() != "" {
		for i := range list {
			if *P(&list[i]).ident() == *p.ident() {
				if strings.TrimSpace(*p.label()) == "" {
					*p.label() = *P(&list[i]).label()
				}
				list[i] = v
				return list, *p.ident()
			}
		}
	}
	taken := func(f func(P) string, want string) bool {
		for i := range list {
			if strings.EqualFold(f(P(&list[i])), want) {
				return true
			}
		}
		return false
	}
	name := strings.TrimSpace(*p.label())
	if name == "" {
		name = defaultName
		for n := 2; taken(func(x P) string { return *x.label() }, name); n++ {
			name = fmt.Sprintf("%s %d", defaultName, n)
		}
	}
	*p.label() = name
	if *p.ident() == "" {
		base := slug(name)
		id := base
		for n := 2; taken(func(x P) string { return *x.ident() }, id); n++ {
			id = fmt.Sprintf("%s-%d", base, n)
		}
		*p.ident() = id
	}
	return append(list, v), *p.ident()
}

// slug turns a name into an id that is safe as a URL path segment. It is never one of the names
// the emulated clients already use for their own API paths.
func slug(name string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(name) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
			dash = false
		case !dash && b.Len() > 0:
			b.WriteByte('-')
			dash = true
		}
	}
	out := strings.Trim(b.String(), "-")
	switch out {
	case "":
		return "client"
	case "api":
		return "client-api"
	case "sabnzbd":
		return "sab"
	}
	return out
}

// PutQbit saves a download client: a new one when ID is empty. It returns the id.
func (s *Settings) PutQbit(q Qbit) string {
	var id string
	s.Qbits, id = upsert(s.Qbits, q, "qBittorrent")
	return id
}

// PutSab saves a download client: a new one when ID is empty. It returns the id.
func (s *Settings) PutSab(c Sab) string {
	var id string
	s.Sabs, id = upsert(s.Sabs, c, "SABnzbd")
	return id
}

// PutApp saves a Sonarr or Radarr: a new one when ID is empty. It returns the id.
func (s *Settings) PutApp(kind string, a App) string {
	var id string
	if kind == "radarr" {
		s.Radarrs, id = upsert(s.Radarrs, a, "Radarr")
	} else {
		s.Sonarrs, id = upsert(s.Sonarrs, a, "Sonarr")
	}
	return id
}

func without[T any, P interface {
	*T
	item
}](list []T, id string) []T {
	out := make([]T, 0, len(list))
	for i := range list {
		if *P(&list[i]).ident() != id {
			out = append(out, list[i])
		}
	}
	return out
}

// DeleteQbit forgets a download client.
func (s *Settings) DeleteQbit(id string) { s.Qbits = without[Qbit](s.Qbits, id) }

// DeleteSab forgets a download client.
func (s *Settings) DeleteSab(id string) { s.Sabs = without[Sab](s.Sabs, id) }

// DeleteApp forgets a Sonarr or Radarr.
func (s *Settings) DeleteApp(kind, id string) {
	if kind == "radarr" {
		s.Radarrs = without[App](s.Radarrs, id)
	} else {
		s.Sonarrs = without[App](s.Sonarrs, id)
	}
}

// clone copies the lists, so a copy can be changed without touching the original.
func (s Settings) clone() Settings {
	s.Qbits = append([]Qbit(nil), s.Qbits...)
	for i := range s.Qbits {
		s.Qbits[i].PathMap = append([]pathmap.Rule(nil), s.Qbits[i].PathMap...)
	}
	s.Sabs = append([]Sab(nil), s.Sabs...)
	for i := range s.Sabs {
		s.Sabs[i].PathMap = append([]pathmap.Rule(nil), s.Sabs[i].PathMap...)
	}
	s.Sonarrs = append([]App(nil), s.Sonarrs...)
	s.Radarrs = append([]App(nil), s.Radarrs...)
	return s
}

// migrateLegacy turns the single qBittorrent, SABnzbd, Sonarr and Radarr older versions saved
// into the lists. The ids are fixed, so doing it again on the next start gives the same result.
func (s *Settings) migrateLegacy() bool {
	changed := false
	if q := s.LegacyQbit; q != nil {
		if strings.TrimSpace(q.URL) != "" {
			q.ID, q.Name = "qbittorrent", "qBittorrent"
			s.Qbits = append(s.Qbits, *q)
		}
		s.LegacyQbit, changed = nil, true
	}
	if c := s.LegacySab; c != nil {
		if strings.TrimSpace(c.URL) != "" {
			c.ID, c.Name = "sab", "SABnzbd"
			s.Sabs = append(s.Sabs, *c)
		}
		s.LegacySab, changed = nil, true
	}
	if a := s.LegacySonarr; a != nil {
		if strings.TrimSpace(a.URL) != "" {
			a.ID, a.Name = "sonarr", "Sonarr"
			s.Sonarrs = append(s.Sonarrs, *a)
		}
		s.LegacySonarr, changed = nil, true
	}
	if a := s.LegacyRadarr; a != nil {
		if strings.TrimSpace(a.URL) != "" {
			a.ID, a.Name = "radarr", "Radarr"
			s.Radarrs = append(s.Radarrs, *a)
		}
		s.LegacyRadarr, changed = nil, true
	}
	return changed
}

// secretField is one stored credential. Its key says which credential it is, and stays the same
// when other entries are added or removed.
type secretField struct {
	key string
	p   *string
}

// secretFields lists every stored credential: they are encrypted in the database.
func (s *Settings) secretFields() []secretField {
	var out []secretField
	add := func(k string, p *string) { out = append(out, secretField{k, p}) }
	for i := range s.Qbits {
		q := &s.Qbits[i]
		add("qbit/"+q.ID+"/password", &q.Password)
		add("qbit/"+q.ID+"/apikey", &q.APIKey)
	}
	for i := range s.Sabs {
		add("sab/"+s.Sabs[i].ID+"/apikey", &s.Sabs[i].APIKey)
	}
	for i := range s.Sonarrs {
		add("sonarr/"+s.Sonarrs[i].ID+"/apikey", &s.Sonarrs[i].APIKey)
	}
	for i := range s.Radarrs {
		add("radarr/"+s.Radarrs[i].ID+"/apikey", &s.Radarrs[i].APIKey)
	}
	add("emulated/password", &s.Emulated.Password)
	add("emulated/apikey", &s.Emulated.APIKey)
	add("emulated-sab/apikey", &s.EmulatedSab.APIKey)
	add("holyarrs/apikey", &s.HolyArrs.APIKey)
	return out
}

// sealed returns a copy with every credential encrypted (a nil box stores them as they are).
func (s Settings) sealed(box *secrets.Box) Settings {
	if box == nil {
		return s
	}
	s = s.clone()
	for _, f := range s.secretFields() {
		if !secrets.IsSealed(*f.p) {
			*f.p = box.Seal(*f.p)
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
	// orphans holds, per credential (by its key), an encrypted value that could not be opened. It
	// is written back untouched while the user has not entered a new value, so editing another
	// setting does not destroy credentials that the old key could still recover.
	orphans map[string]string
	// resave is set when what was loaded should be written back in the current format.
	resave bool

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
	// Written only now: the profile migration below still reads the old settings.
	if !found {
		if err := s.migrate(); err != nil {
			return nil, err
		}
		s.applyEnv()
		return s, s.saveIfNeeded()
	}
	if err := s.saveIfNeeded(); err != nil {
		return nil, err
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
	if err := s.upgradeProfileSettings(); err != nil {
		return nil, err
	}
	s.applyEnv()
	return s, nil
}

// applyEnv takes the settings that come from the environment, not from the GUI.
func (s *Service) applyEnv() {
	if v := strings.TrimSpace(os.Getenv("WORK_DIR")); v != "" {
		s.engine.WorkDir = v
	}
}

// upgradeProfileSettings gives profiles saved before they had a type and a failure policy what
// the shared settings said then: automatic when automatic processing was on, and the shared policy.
func (s *Service) upgradeProfileSettings() error {
	changed := false
	for i := range s.profiles {
		p := &s.profiles[i]
		if p.Mode == "" {
			p.Mode = ModeManual
			if s.engine.AutoProcess && (p.Category != "" || p.SabCategory != "") {
				p.Mode = ModeAuto
			}
			changed = true
		}
		if p.OnFailure == "" {
			p.OnFailure = "fail_open"
			if s.engine.Queue.FailurePolicy == "fail_closed" {
				p.OnFailure = "fail_closed"
			}
			changed = true
		}
	}
	if !changed {
		return nil
	}
	return s.st.SetJSON(profilesSection, s.profiles)
}

// unsealCredentials decrypts what was saved, and encrypts anything still in plain text.
func (s *Service) unsealCredentials() error {
	s.orphans = map[string]string{}
	resave := s.cur.migrateLegacy()
	for _, f := range s.cur.secretFields() {
		switch {
		case *f.p == "":
		case secrets.IsSealed(*f.p):
			raw := *f.p
			*f.p = ""
			if s.box == nil {
				s.orphans[f.key] = raw
				continue
			}
			plain, err := s.box.Open(raw)
			if err != nil {
				s.orphans[f.key] = raw
				continue
			}
			*f.p = plain
		default:
			resave = s.box != nil || resave // saved before encryption existed
		}
	}
	s.updateSecretsErr()
	// With credentials that could not be decrypted, keep running with those fields empty and leave
	// what is stored as it is: it migrates the same way on the next start.
	s.resave = resave && s.secretsErr == ""
	return nil
}

// saveIfNeeded writes the settings back when loading changed their form (older layout, or
// credentials that were in plain text).
func (s *Service) saveIfNeeded() error {
	if !s.resave {
		return nil
	}
	s.resave = false
	return s.st.SetJSON(section, s.cur.sealed(s.box))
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
	return s.cur.clone()
}

// Update applies fn to a copy of the settings, normalises, saves and swaps it in.
func (s *Service) Update(fn func(*Settings)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := s.cur.clone()
	fn(&next)
	normalize(&next)
	toSave := next.sealed(s.box)
	if s.box == nil {
		toSave = toSave.clone()
	}
	for _, f := range toSave.secretFields() {
		if *f.p == "" && s.orphans[f.key] != "" {
			*f.p = s.orphans[f.key] // still the old, undecryptable value
		}
	}
	if err := s.st.SetJSON(section, toSave); err != nil {
		return err
	}
	s.cur = next
	live := map[string]bool{}
	for _, f := range next.secretFields() {
		live[f.key] = true
		if *f.p != "" {
			delete(s.orphans, f.key) // replaced by something the user entered
		}
	}
	for k := range s.orphans {
		if !live[k] {
			delete(s.orphans, k) // its entry was removed
		}
	}
	s.updateSecretsErr()
	return nil
}

func normalize(s *Settings) {
	for i := range s.Qbits {
		q := &s.Qbits[i]
		q.URL = strings.TrimRight(strings.TrimSpace(q.URL), "/")
		q.Username = strings.TrimSpace(q.Username)
		q.APIKey = strings.TrimSpace(q.APIKey)
		q.Name = strings.TrimSpace(q.Name)
	}
	for i := range s.Sabs {
		c := &s.Sabs[i]
		c.URL = strings.TrimRight(strings.TrimSpace(c.URL), "/")
		c.APIKey = strings.TrimSpace(c.APIKey)
		c.Name = strings.TrimSpace(c.Name)
	}
	for _, list := range [][]App{s.Sonarrs, s.Radarrs} {
		for i := range list {
			list[i].APIKey = strings.TrimSpace(list[i].APIKey)
			list[i].Name = strings.TrimSpace(list[i].Name)
		}
	}
	s.Emulated.Username = strings.TrimSpace(s.Emulated.Username)
	s.EmulatedSab.APIKey = strings.TrimSpace(s.EmulatedSab.APIKey)
	s.HolyArrs.APIKey = strings.TrimSpace(s.HolyArrs.APIKey)
	s.Emulated.APIKey = strings.TrimSpace(s.Emulated.APIKey)
}
