package web

import (
	"context"
	"net/http"
	"sync"
	"time"
)

// Where this app has been installed as a download client, remembered so that when the credentials the
// connected apps sign in with change, the change goes out to them (see pushInstalls).
const installsSection = "installs"

type installRecord struct {
	App   string      `json:"app"`   // sonarr | radarr | holyarrs
	AppID string      `json:"appId"` // the connected app
	Form  installForm `json:"form"`  // what was sent: the address, category, name, priority and folders
}

func sameInstall(a, b installRecord) bool {
	return a.App == b.App && a.AppID == b.AppID && a.Form.Kind == b.Form.Kind && a.Form.ClientID == b.Form.ClientID
}

func (s *Server) loadInstalls() []installRecord {
	var recs []installRecord
	_, _ = s.st.GetJSON(installsSection, &recs)
	return recs
}

// rememberInstall notes that this app was installed in a connected app, replacing an earlier install
// of the same download client there.
func (s *Server) rememberInstall(app, appID string, f installForm) {
	f.Apply = false
	rec := installRecord{App: app, AppID: appID, Form: f}
	s.installsMu.Lock()
	defer s.installsMu.Unlock()
	recs := s.loadInstalls()
	for i, o := range recs {
		if sameInstall(o, rec) {
			recs[i] = rec
			_ = s.st.SetJSON(installsSection, recs)
			return
		}
	}
	_ = s.st.SetJSON(installsSection, append(recs, rec))
}

// forgetInstalls drops what is remembered about a connected app that was removed.
func (s *Server) forgetInstalls(app, appID string) {
	s.installsMu.Lock()
	defer s.installsMu.Unlock()
	var keep []installRecord
	for _, o := range s.loadInstalls() {
		if o.App != app || o.AppID != appID {
			keep = append(keep, o)
		}
	}
	_ = s.st.SetJSON(installsSection, keep)
}

// pushResult is the outcome of sending new credentials to one connected app.
type pushResult struct {
	App     string `json:"app"` // the app's name, as the GUI shows it
	Kind    string `json:"kind"`
	OK      bool   `json:"ok"`
	Message string `json:"message,omitempty"`
}

// pushInstalls sends the saved credentials of the emulated qBittorrent ("qbit") or SABnzbd ("sab") to
// every connected app this app was installed in as that client, by updating the download client there
// with what was sent before. The apps are asked at the same time, each with a time limit.
func (s *Server) pushInstalls(kind string) []pushResult {
	s.installsMu.Lock()
	var todo []installRecord
	for _, o := range s.loadInstalls() {
		if o.Form.Kind == kind {
			todo = append(todo, o)
		}
	}
	s.installsMu.Unlock()
	out := make([]pushResult, len(todo))
	var wg sync.WaitGroup
	for i, rec := range todo {
		wg.Add(1)
		go func() {
			defer wg.Done()
			name := appLabel(rec.App)
			if a, ok := s.cfg.Get().AppByID(rec.App, rec.AppID); ok && a.Name != "" {
				name = a.Name
			}
			r := pushResult{App: name, Kind: rec.App}
			cx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			f := rec.Form
			f.Apply = true
			res, status, err := s.install(cx, rec.App, rec.AppID, f)
			switch {
			case err != nil && status == http.StatusNotFound:
				s.forgetInstalls(rec.App, rec.AppID) // the app was removed
				r.Message = "not connected any more"
			case err != nil:
				r.Message = err.Error()
			case !res.TestOK:
				r.Message = "updated, but " + name + " could not connect" + map[bool]string{true: ": " + res.TestMsg, false: ""}[res.TestMsg != ""]
			default:
				r.OK = true
			}
			out[i] = r
		}()
	}
	wg.Wait()
	return out
}
