package web

import (
	"net/http"
	"os"
	"path"
	"strings"

	backend "balun/internal/backend/qbit"
	sabbackend "balun/internal/backend/sab"
	"balun/internal/config"
	"balun/internal/fsutil"
	"balun/internal/pathmap"
)

// savePathMap stores the folder mapping rules of one download client.
func (s *Server) savePathMap(w http.ResponseWriter, r *http.Request) {
	kind, ok := clientKind(w, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	if !savedClient(s.cfg.Get(), kind, id) {
		writeErr(w, http.StatusNotFound, "no such download client")
		return
	}
	var f struct {
		Rules []pathmap.Rule `json:"rules"`
	}
	if !readJSON(w, r, &f) {
		return
	}
	rules, err := pathmap.Normalize(f.Rules)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	err = s.cfg.Update(func(c *config.Settings) {
		for i := range c.Qbits {
			if kind == "qbit" && c.Qbits[i].ID == id {
				c.Qbits[i].PathMap = rules
			}
		}
		for i := range c.Sabs {
			if kind == "sab" && c.Sabs[i].ID == id {
				c.Sabs[i].PathMap = rules
			}
		}
	})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "could not save: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.buildClients(r))
}

type mappingCheck struct {
	Source string         `json:"source"` // which download client the rule belongs to
	Client string         `json:"client"`
	App    string         `json:"app"`
	Info   fsutil.DirInfo `json:"info"`
}

type sampleCheck struct {
	Source     string `json:"source"`
	Name       string `json:"name"`
	ClientPath string `json:"clientPath"`
	AppPath    string `json:"appPath"`
	Mapped     bool   `json:"mapped"` // a mapping rule applied
	Exists     bool   `json:"exists"`
	Error      string `json:"error,omitempty"`
}

// profileCheck is the folder check for one profile.
type profileCheck struct {
	ID          string         `json:"id"`
	Name        string         `json:"name"`
	Category    string         `json:"category"`
	Samples     []sampleCheck  `json:"samples"`
	SamplesNote string         `json:"samplesNote,omitempty"`
	Output      fsutil.DirInfo `json:"output"`
	PublishMode string         `json:"publishMode"` // rename | copy | unknown
	PublishNote string         `json:"publishNote"`
	// ReportedOutput is the folder the connected app will be told this profile's finished files are in.
	ReportedOutput string `json:"reportedOutput"`
}

type pathsReport struct {
	Mappings []mappingCheck `json:"mappings"`
	Work     fsutil.DirInfo `json:"work"`
	Profiles []profileCheck `json:"profiles"`
}

// checkPaths verifies the folder setup against reality: do mapped client paths
// resolve to real files, are the output and working folders writable, and will a
// finished file be published by an instant rename or by a copy.
func (s *Server) checkPaths(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Create bool `json:"create"` // create the output/working folders if they are missing
	}
	_ = readJSONOptional(r, &req)

	cfg := s.cfg.Get()
	eng := s.cfg.Engine()
	rep := pathsReport{Mappings: []mappingCheck{}, Profiles: []profileCheck{}}

	for _, q := range cfg.Qbits {
		for _, m := range q.PathMap {
			rep.Mappings = append(rep.Mappings, mappingCheck{Source: q.Name, Client: m.Client, App: m.App, Info: fsutil.Stat(m.App)})
		}
	}
	for _, sb := range cfg.Sabs {
		for _, m := range sb.PathMap {
			rep.Mappings = append(rep.Mappings, mappingCheck{Source: sb.Name, Client: m.Client, App: m.App, Info: fsutil.Stat(m.App)})
		}
	}
	rep.Work = s.dirCheck(eng.WorkDir, req.Create)

	qcls, scls := s.prov.All(), s.sabProv.All()
	for _, p := range s.cfg.Profiles() {
		pc := profileCheck{ID: p.ID, Name: p.Name, Category: p.Category, Samples: []sampleCheck{}}
		if p.Category == "" {
			pc.Category = p.SabCategory
		}
		notes := []string{}

		// Real jobs make the best test: translate the path the client reports for them.
		if p.Category != "" {
			if len(qcls) == 0 {
				notes = append(notes, "Connect qBittorrent first to test with real downloads.")
			}
			for _, nc := range qcls {
				q, _ := cfg.QbitByID(nc.ID)
				ss, note := s.sampleJobs(r, nc, p.Category, q.PathMap)
				pc.Samples = append(pc.Samples, ss...)
				if note != "" {
					notes = append(notes, note)
				}
			}
		}
		if p.SabCategory != "" {
			if len(scls) == 0 {
				notes = append(notes, "Connect SABnzbd first to test with real downloads.")
			}
			for _, nc := range scls {
				sb, _ := cfg.SabByID(nc.ID)
				ss, note := s.sampleSabJobs(r, nc, p.SabCategory, sb.PathMap)
				pc.Samples = append(pc.Samples, ss...)
				if note != "" {
					notes = append(notes, note)
				}
			}
		}
		pc.SamplesNote = strings.Join(notes, " ")

		pc.Output = s.dirCheck(p.Paths.OutputDir, req.Create)
		pc.PublishMode, pc.PublishNote = "unknown", "Check again once both folders exist."
		if pc.Output.Exists && rep.Work.Exists {
			if same, err := fsutil.SameFilesystem(eng.WorkDir, p.Paths.OutputDir); err == nil {
				if same {
					pc.PublishMode = "rename"
					pc.PublishNote = "Working and output folders share a filesystem: finished files are published with an instant rename."
				} else {
					pc.PublishMode = "copy"
					pc.PublishNote = "Working and output folders are on different filesystems: each finished file is copied into the output folder before it is published (one extra write per job)."
				}
			}
		}
		pc.ReportedOutput = p.Paths.ReportedOutputDir
		if pc.ReportedOutput == "" {
			pc.ReportedOutput = path.Clean(strings.ReplaceAll(p.Paths.OutputDir, `\`, "/"))
		}
		rep.Profiles = append(rep.Profiles, pc)
	}
	writeJSON(w, http.StatusOK, rep)
}

// sampleJobs resolves up to five of a category's real jobs through the folder mapping.
func (s *Server) sampleJobs(r *http.Request, nc backend.Named, category string, rules []pathmap.Rule) ([]sampleCheck, string) {
	out := []sampleCheck{}
	c, cancel := ctx(r)
	defer cancel()
	ts, err := nc.Client.TorrentsInCategory(c, category)
	if err != nil {
		return out, "Could not read " + nc.Name + ": " + err.Error()
	}
	note := ""
	if len(ts) == 0 {
		note = "No jobs in " + nc.Name + " in this category yet, so only the folders were checked."
	}
	for i, t := range ts {
		if i == 5 {
			break
		}
		cp := t.ContentPath
		if cp == "" {
			cp = strings.TrimRight(t.SavePath, `/\`) + "/" + t.Name
		}
		ap, mapped := pathmap.Map(rules, cp)
		sc := sampleCheck{Source: nc.Name, Name: t.Name, ClientPath: cp, AppPath: ap, Mapped: mapped}
		if _, err := os.Stat(ap); err != nil {
			sc.Error = "not found at this path from inside the app"
			if !mapped {
				sc.Error += " (no mapping rule matched; add one if the client uses a different path)"
			}
		} else {
			sc.Exists = true
		}
		out = append(out, sc)
	}
	return out, note
}

// sampleSabJobs resolves up to five finished downloads of a SABnzbd category through the
// folder mapping. Only finished downloads have a folder on disk to check.
func (s *Server) sampleSabJobs(r *http.Request, nc sabbackend.Named, category string, rules []pathmap.Rule) ([]sampleCheck, string) {
	out := []sampleCheck{}
	c, cancel := ctx(r)
	defer cancel()
	js, err := nc.Client.JobsInCategory(c, category)
	if err != nil {
		return out, "Could not read " + nc.Name + ": " + err.Error()
	}
	for _, j := range js {
		if j.Storage == "" {
			continue
		}
		if len(out) == 5 {
			break
		}
		ap, mapped := pathmap.Map(rules, j.Storage)
		sc := sampleCheck{Source: nc.Name, Name: j.Name, ClientPath: j.Storage, AppPath: ap, Mapped: mapped}
		if _, err := os.Stat(ap); err != nil {
			sc.Error = "not found at this path from inside the app"
			if !mapped {
				sc.Error += " (no mapping rule matched; add one if " + nc.Name + " uses a different path)"
			}
		} else {
			sc.Exists = true
		}
		out = append(out, sc)
	}
	if len(out) == 0 {
		return out, "No finished downloads in the usenet category in " + nc.Name + " yet, so there is no folder to check."
	}
	return out, ""
}

// dirCheck probes a folder this app owns. Missing folders are only created on request.
func (s *Server) dirCheck(p string, create bool) fsutil.DirInfo {
	if _, err := os.Stat(p); err == nil || create {
		return fsutil.Prepare(p)
	}
	return fsutil.Stat(p)
}
