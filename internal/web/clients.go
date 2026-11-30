package web

import (
	"errors"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"

	backend "balun/internal/backend/qbit"
	sabbackend "balun/internal/backend/sab"
	"balun/internal/config"
	"balun/internal/pathmap"
)

// ---- client setup ------------------------------------------------------

// The oldest versions of the download clients this app is written for.
const (
	minQbit = "4.1"
	minSab  = "3.0"
)

// clientView is one saved download client (a real qBittorrent or SABnzbd) and whether it answers.
// Secrets are never included, only whether they are set.
type clientView struct {
	ID          string         `json:"id"`
	Name        string         `json:"name"`
	Kind        string         `json:"kind"` // qbit | sab
	URL         string         `json:"url"`
	Enabled     bool           `json:"enabled"`
	MinVersion  string         `json:"minVersion"`
	VersionNote string         `json:"versionNote"`
	Method      string         `json:"method,omitempty"` // qbit: password | key
	Username    string         `json:"username,omitempty"`
	HasPassword bool           `json:"hasPassword"`
	HasAPIKey   bool           `json:"hasApiKey"` // qbit
	HasKey      bool           `json:"hasKey"`    // sab
	Connected   bool           `json:"connected"`
	Version     string         `json:"version"`
	ConnError   string         `json:"connError"`
	PathMap     []pathmap.Rule `json:"pathMap"`
	// Base is what the connected apps add to this app's address to reach this client in particular.
	Base string `json:"base"`
}

type clientsView struct {
	Clients  []clientView `json:"clients"`
	Emulated struct {
		Username    string `json:"username"`
		HasPassword bool   `json:"hasPassword"`
		HasAPIKey   bool   `json:"hasApiKey"`
	} `json:"emulated"`
	EmulatedSab struct {
		HasKey bool `json:"hasKey"`
	} `json:"emulatedSab"`
	Front struct {
		Host string `json:"host"`
		Port string `json:"port"`
	} `json:"front"`
	SetupDone bool `json:"setupDone"`
	// Pushed is what became of sending new credentials to the connected apps this app is installed in
	// (set only in the answer to saving them).
	Pushed []pushResult `json:"pushed,omitempty"`
	// SavedID is the id of the client the request just saved (set only in that answer).
	SavedID string `json:"savedId,omitempty"`
}

// buildClients assembles the setup view.
func (s *Server) buildClients(r *http.Request) clientsView {
	cfg := s.cfg.Get()
	v := clientsView{Clients: []clientView{}}
	for _, q := range cfg.Qbits {
		c := clientView{ID: q.ID, Name: q.Name, Kind: "qbit", URL: q.URL, Enabled: !q.Disabled, MinVersion: minQbit, Username: q.Username,
			HasPassword: q.Password != "", HasAPIKey: q.APIKey != "", Method: "password", PathMap: append([]pathmap.Rule{}, q.PathMap...), Base: "/" + q.ID}
		if c.HasAPIKey {
			c.Method = "key"
		}
		v.Clients = append(v.Clients, c)
	}
	for _, sb := range cfg.Sabs {
		v.Clients = append(v.Clients, clientView{ID: sb.ID, Name: sb.Name, Kind: "sab", URL: sb.URL, Enabled: !sb.Disabled, MinVersion: minSab,
			HasKey: sb.APIKey != "", PathMap: append([]pathmap.Rule{}, sb.PathMap...), Base: "/" + sb.ID})
	}
	v.Emulated.Username = cfg.Emulated.Username
	v.Emulated.HasPassword, v.Emulated.HasAPIKey = cfg.Emulated.Password != "", cfg.Emulated.APIKey != ""
	v.EmulatedSab.HasKey = cfg.EmulatedSab.APIKey != ""
	v.Front.Port = s.backPort
	if p := os.Getenv("BACKEND_PUBLIC_PORT"); p != "" {
		// Docker publishes the backend port as another one: the apps outside the container use that.
		v.Front.Port = p
	}
	v.Front.Host = r.Host
	if h, _, err := net.SplitHostPort(r.Host); err == nil {
		v.Front.Host = h
	}

	// Ask every enabled client at the same time: one slow one must not hold up the page.
	c, cancel := ctx(r)
	defer cancel()
	var wg sync.WaitGroup
	for i := range v.Clients {
		cv := &v.Clients[i]
		if !cv.Enabled || cv.URL == "" {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			var version string
			var err error
			name, min := "SABnzbd", minSab
			if cv.Kind == "qbit" {
				name, min = "qBittorrent", minQbit
				var cl *backend.Client
				if cl, err = s.prov.ByID(cv.ID); err == nil {
					version, err = cl.Version(c)
				}
			} else {
				var cl *sabbackend.Client
				if cl, err = s.sabProv.ByID(cv.ID); err == nil {
					version, err = cl.Version(c)
				}
			}
			if err != nil {
				cv.ConnError = err.Error()
				return
			}
			cv.Connected, cv.Version, cv.VersionNote = true, version, versionNote(name, version, min)
		}()
	}
	wg.Wait()

	ready := false
	for _, cv := range v.Clients {
		if cv.Connected && ((cv.Kind == "qbit" && emulatedQbitSet(cfg.Emulated)) || (cv.Kind == "sab" && cfg.EmulatedSab.APIKey != "")) {
			ready = true
		}
	}
	v.SetupDone = ready && len(s.cfg.Profiles()) > 0
	return v
}

func (s *Server) clients(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.buildClients(r))
}

// clientKind reads {kind} from the path: qbit or sab.
func clientKind(w http.ResponseWriter, r *http.Request) (string, bool) {
	k := r.PathValue("kind")
	if k != "qbit" && k != "sab" {
		writeErr(w, http.StatusNotFound, "no such download client")
		return "", false
	}
	return k, true
}

// savedClient says whether a download client of this kind and id is saved.
func savedClient(cfg config.Settings, kind, id string) bool {
	if kind == "qbit" {
		_, ok := cfg.QbitByID(id)
		return ok
	}
	_, ok := cfg.SabByID(id)
	return ok
}

// nameTaken says whether an entry other than id already has the name (any case).
func nameTaken(names map[string]string, id, name string) bool {
	for other, n := range names {
		if other != id && strings.EqualFold(n, name) {
			return true
		}
	}
	return false
}

func clientNames(cfg config.Settings, kind string) map[string]string {
	out := map[string]string{}
	if kind == "qbit" {
		for _, q := range cfg.Qbits {
			out[q.ID] = q.Name
		}
	} else {
		for _, c := range cfg.Sabs {
			out[c.ID] = c.Name
		}
	}
	return out
}

// hostOf returns the lower-case host:port of an address, to tell when it changed.
func hostOf(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return ""
	}
	return strings.ToLower(u.Host)
}

type qbitForm struct {
	ID       string `json:"id"` // the saved client to take blank credentials from (when testing)
	Name     string `json:"name"`
	URL      string `json:"url"`
	Method   string `json:"method"` // password (default) | key
	Username string `json:"username"`
	Password string `json:"password"`
	APIKey   string `json:"apiKey"`
}

// resolve fills a blank credential from the saved settings ("keep the saved one"), but only
// for the same host: a saved credential is never sent to a new address.
func (f *qbitForm) resolve(saved config.Qbit) error {
	f.URL = strings.TrimSpace(f.URL)
	f.Username = strings.TrimSpace(f.Username)
	f.APIKey = strings.TrimSpace(f.APIKey)
	if f.Method == "key" {
		f.Username, f.Password = "", ""
		if f.APIKey == "" {
			switch {
			case saved.APIKey == "":
				return errors.New("enter qBittorrent's API key (Options > Web UI in qBittorrent 5.2 or newer)")
			case hostOf(f.URL) != hostOf(saved.URL):
				return errors.New("type the API key again when you change the address to another host")
			}
			f.APIKey = saved.APIKey
		}
		return nil
	}
	f.Method, f.APIKey = "password", ""
	if f.Password == "" && saved.Password != "" {
		if hostOf(f.URL) != hostOf(saved.URL) {
			return errors.New("type the password again when you change the address to another host")
		}
		f.Password = saved.Password
	}
	return nil
}

// client builds the real-client adapter for the form's credentials.
func (f *qbitForm) client() (*backend.Client, error) {
	if f.Method == "key" {
		return backend.NewWithKey(f.URL, f.APIKey)
	}
	return backend.New(f.URL, f.Username, f.Password)
}

type sabForm struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	URL    string `json:"url"`
	APIKey string `json:"apiKey"`
}

// resolve fills a blank key from the saved settings ("keep the saved one"), but only for the
// same host: a saved key is never sent to a new address.
func (f *sabForm) resolve(saved config.Sab) error {
	f.URL = strings.TrimSpace(f.URL)
	f.APIKey = strings.TrimSpace(f.APIKey)
	if f.APIKey == "" && saved.APIKey != "" {
		if hostOf(f.URL) != hostOf(saved.URL) {
			return errors.New("type the API key again when you change the address to another host")
		}
		f.APIKey = saved.APIKey
	}
	return nil
}

// testClient connects with the form's settings (nothing is saved) and reports the version.
func (s *Server) testClient(w http.ResponseWriter, r *http.Request) {
	kind, ok := clientKind(w, r)
	if !ok {
		return
	}
	cfg := s.cfg.Get()
	var version func(c *http.Request) (string, error)
	if kind == "qbit" {
		var f qbitForm
		if !readJSON(w, r, &f) {
			return
		}
		saved, _ := cfg.QbitByID(f.ID)
		cl, err := func() (*backend.Client, error) {
			if err := f.resolve(saved); err != nil {
				return nil, err
			}
			return f.client()
		}()
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		version = func(rq *http.Request) (string, error) {
			c, cancel := ctx(rq)
			defer cancel()
			return cl.Version(c)
		}
	} else {
		var f sabForm
		if !readJSON(w, r, &f) {
			return
		}
		saved, _ := cfg.SabByID(f.ID)
		if err := f.resolve(saved); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		cl, err := sabbackend.New(f.URL, f.APIKey)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		version = func(rq *http.Request) (string, error) {
			c, cancel := ctx(rq)
			defer cancel()
			return cl.Version(c)
		}
	}
	v, err := version(r)
	if err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"version": v})
}

// saveClient saves a download client: a new one when {id} is "new", otherwise changes that one.
func (s *Server) saveClient(w http.ResponseWriter, r *http.Request) {
	kind, ok := clientKind(w, r)
	if !ok {
		return
	}
	cfg := s.cfg.Get()
	id := r.PathValue("id")
	if id == "new" {
		id = ""
	} else if !savedClient(cfg, kind, id) {
		writeErr(w, http.StatusNotFound, "no such download client")
		return
	}
	var name string
	var apply func(*config.Settings) string
	if kind == "qbit" {
		var f qbitForm
		if !readJSON(w, r, &f) {
			return
		}
		saved, _ := cfg.QbitByID(id)
		if err := f.resolve(saved); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		if _, err := f.client(); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		name = strings.TrimSpace(f.Name)
		apply = func(c *config.Settings) string {
			old, _ := c.QbitByID(id)
			return c.PutQbit(config.Qbit{ID: id, Name: name, URL: f.URL, Username: f.Username, Password: f.Password, APIKey: f.APIKey,
				Disabled: old.Disabled, PathMap: old.PathMap})
		}
	} else {
		var f sabForm
		if !readJSON(w, r, &f) {
			return
		}
		saved, _ := cfg.SabByID(id)
		if err := f.resolve(saved); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		if _, err := sabbackend.New(f.URL, f.APIKey); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		if f.APIKey == "" {
			writeErr(w, http.StatusBadRequest, "SABnzbd's API key is required (Config > General in SABnzbd)")
			return
		}
		name = strings.TrimSpace(f.Name)
		apply = func(c *config.Settings) string {
			old, _ := c.SabByID(id)
			return c.PutSab(config.Sab{ID: id, Name: name, URL: f.URL, APIKey: f.APIKey, Disabled: old.Disabled, PathMap: old.PathMap})
		}
	}
	if name != "" && nameTaken(clientNames(cfg, kind), id, name) {
		writeErr(w, http.StatusBadRequest, "another download client of this kind is already called “"+name+"”")
		return
	}
	var savedID string
	if err := s.cfg.Update(func(c *config.Settings) { savedID = apply(c) }); err != nil {
		writeErr(w, http.StatusInternalServerError, "could not save: "+err.Error())
		return
	}
	v := s.buildClients(r)
	v.SavedID = savedID
	writeJSON(w, http.StatusOK, v)
}

// setClientEnabled turns a saved download client on or off without forgetting its settings.
func (s *Server) setClientEnabled(w http.ResponseWriter, r *http.Request) {
	kind, ok := clientKind(w, r)
	if !ok {
		return
	}
	var f struct {
		Enabled bool `json:"enabled"`
	}
	if !readJSON(w, r, &f) {
		return
	}
	id := r.PathValue("id")
	if !savedClient(s.cfg.Get(), kind, id) {
		writeErr(w, http.StatusNotFound, "no such download client")
		return
	}
	err := s.cfg.Update(func(c *config.Settings) {
		for i := range c.Qbits {
			if kind == "qbit" && c.Qbits[i].ID == id {
				c.Qbits[i].Disabled = !f.Enabled
			}
		}
		for i := range c.Sabs {
			if kind == "sab" && c.Sabs[i].ID == id {
				c.Sabs[i].Disabled = !f.Enabled
			}
		}
	})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "could not save: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.buildClients(r))
}

// deleteClient forgets a download client: its address, credentials and folder mapping.
func (s *Server) deleteClient(w http.ResponseWriter, r *http.Request) {
	kind, ok := clientKind(w, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	if !savedClient(s.cfg.Get(), kind, id) {
		writeErr(w, http.StatusNotFound, "no such download client")
		return
	}
	err := s.cfg.Update(func(c *config.Settings) {
		if kind == "qbit" {
			c.DeleteQbit(id)
		} else {
			c.DeleteSab(id)
		}
	})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "could not save: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.buildClients(r))
}

func (s *Server) saveEmulatedSab(w http.ResponseWriter, r *http.Request) {
	var f struct {
		APIKey string `json:"apiKey"`
	}
	if !readJSON(w, r, &f) {
		return
	}
	f.APIKey = strings.TrimSpace(f.APIKey)
	if f.APIKey == "" {
		f.APIKey = s.cfg.Get().EmulatedSab.APIKey
	}
	switch {
	case f.APIKey == "":
		writeErr(w, http.StatusBadRequest, "API key is required")
		return
	case len(f.APIKey) < 8:
		writeErr(w, http.StatusBadRequest, "make the API key at least 8 characters (use Generate)")
		return
	case strings.ContainsAny(f.APIKey, " &=?#%+\r\n"):
		writeErr(w, http.StatusBadRequest, "the API key may only use letters, digits and - _ . characters")
		return
	}
	if err := s.cfg.Update(func(c *config.Settings) { c.EmulatedSab.APIKey = f.APIKey }); err != nil {
		writeErr(w, http.StatusInternalServerError, "could not save: "+err.Error())
		return
	}
	v := s.buildClients(r)
	v.Pushed = s.pushInstalls("sab") // the apps that were given the old key get the new one
	writeJSON(w, http.StatusOK, v)
}

// emulatedQbitSet says whether the connected apps have some way to sign in to the emulated qBittorrent.
func emulatedQbitSet(e config.EmulatedQbit) bool {
	return (e.Username != "" && e.Password != "") || e.APIKey != ""
}

func (s *Server) saveEmulated(w http.ResponseWriter, r *http.Request) {
	var f struct {
		Username string `json:"username"`
		Password string `json:"password"`
		APIKey   string `json:"apiKey"`
	}
	if !readJSON(w, r, &f) {
		return
	}
	saved := s.cfg.Get().Emulated
	f.Username = strings.TrimSpace(f.Username)
	f.APIKey = strings.TrimSpace(f.APIKey)
	if f.Password == "" {
		f.Password = saved.Password
	}
	if f.APIKey == "" {
		f.APIKey = saved.APIKey
	}
	switch {
	case f.Username == "" && f.Password != "" && f.APIKey == "":
		writeErr(w, http.StatusBadRequest, "username is required")
		return
	case f.Username != "" && f.Password == "":
		writeErr(w, http.StatusBadRequest, "password is required")
		return
	case f.APIKey != "" && len(f.APIKey) < 8:
		writeErr(w, http.StatusBadRequest, "make the API key at least 8 characters (use Generate)")
		return
	case strings.ContainsAny(f.APIKey, " \r\n"):
		writeErr(w, http.StatusBadRequest, "the API key cannot contain spaces")
		return
	case !emulatedQbitSet(config.EmulatedQbit{Username: f.Username, Password: f.Password, APIKey: f.APIKey}):
		writeErr(w, http.StatusBadRequest, "set a username and password, an API key, or both")
		return
	}
	if err := s.cfg.Update(func(c *config.Settings) {
		c.Emulated.Username, c.Emulated.Password, c.Emulated.APIKey = f.Username, f.Password, f.APIKey
	}); err != nil {
		writeErr(w, http.StatusInternalServerError, "could not save: "+err.Error())
		return
	}
	v := s.buildClients(r)
	v.Pushed = s.pushInstalls("qbit") // the apps that were given the old credentials get the new ones
	writeJSON(w, http.StatusOK, v)
}

// versionNote warns when a download client reports a version older than the minimum.
func versionNote(name, version, min string) string {
	have, ok := versionParts(version)
	if !ok {
		return ""
	}
	want, _ := versionParts(min)
	for i := range want {
		if have[i] != want[i] {
			if have[i] < want[i] {
				return name + " " + version + " is older than the minimum, " + min + ". Update it, or some calls may fail."
			}
			return ""
		}
	}
	return ""
}

// versionParts reads the first two numbers of a version such as "v5.0.1" or "4.6.2".
func versionParts(v string) ([2]int, bool) {
	var out [2]int
	v = strings.TrimLeft(strings.TrimSpace(v), "vV")
	parts := strings.SplitN(v, ".", 3)
	if len(parts) < 2 {
		return out, false
	}
	for i := 0; i < 2; i++ {
		n := 0
		digits := 0
		for _, ch := range parts[i] {
			if ch < '0' || ch > '9' {
				break
			}
			n = n*10 + int(ch-'0')
			digits++
		}
		if digits == 0 {
			return out, false
		}
		out[i] = n
	}
	return out, true
}
