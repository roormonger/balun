package web

import (
	"net/http"
	"os"
	"path"
	"strings"

	"holytranscode/internal/config"
	"holytranscode/internal/fsutil"
	"holytranscode/internal/pathmap"
)

// savePathMap stores the client-to-app folder mapping rules.
func (s *Server) savePathMap(w http.ResponseWriter, r *http.Request) {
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
	if err := s.cfg.Update(func(c *config.Settings) { c.Qbit.PathMap = rules }); err != nil {
		writeErr(w, http.StatusInternalServerError, "could not save: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.buildClients(r))
}

type mappingCheck struct {
	Client string         `json:"client"`
	App    string         `json:"app"`
	Info   fsutil.DirInfo `json:"info"`
}

type sampleCheck struct {
	Name       string `json:"name"`
	ClientPath string `json:"clientPath"`
	AppPath    string `json:"appPath"`
	Mapped     bool   `json:"mapped"` // a mapping rule applied
	Exists     bool   `json:"exists"`
	Error      string `json:"error,omitempty"`
}

type pathsReport struct {
	Mappings    []mappingCheck `json:"mappings"`
	Samples     []sampleCheck  `json:"samples"`
	SamplesNote string         `json:"samplesNote,omitempty"`
	Output      fsutil.DirInfo `json:"output"`
	Work        fsutil.DirInfo `json:"work"`
	PublishMode string         `json:"publishMode"` // rename | copy | unknown
	PublishNote string         `json:"publishNote"`
	// ReportedOutput is the folder HolyArrs will be told finished files are in.
	ReportedOutput string `json:"reportedOutput"`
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
	tc := s.cfg.Transcode()
	rep := pathsReport{Mappings: []mappingCheck{}, Samples: []sampleCheck{}}

	for _, m := range cfg.Qbit.PathMap {
		rep.Mappings = append(rep.Mappings, mappingCheck{Client: m.Client, App: m.App, Info: fsutil.Stat(m.App)})
	}

	// Real jobs make the best test: translate the path qBittorrent reports for them.
	switch cl, err := s.prov.Client(); {
	case err != nil:
		rep.SamplesNote = "Connect qBittorrent first to test with real downloads."
	case cfg.Qbit.Category == "":
		rep.SamplesNote = "Pick a category first to test with real downloads."
	default:
		c, cancel := ctx(r)
		defer cancel()
		ts, err := cl.TorrentsInCategory(c, cfg.Qbit.Category)
		if err != nil {
			rep.SamplesNote = "Could not read qBittorrent: " + err.Error()
			break
		}
		if len(ts) == 0 {
			rep.SamplesNote = "No jobs in the category yet, so only the folders above were checked."
		}
		for i, t := range ts {
			if i == 5 {
				break
			}
			cp := t.ContentPath
			if cp == "" {
				cp = strings.TrimRight(t.SavePath, `/\`) + "/" + t.Name
			}
			ap, mapped := pathmap.Map(cfg.Qbit.PathMap, cp)
			sc := sampleCheck{Name: t.Name, ClientPath: cp, AppPath: ap, Mapped: mapped}
			if _, err := os.Stat(ap); err != nil {
				sc.Error = "not found at this path from inside the app"
				if !mapped {
					sc.Error += " (no mapping rule matched; add one if the client uses a different path)"
				}
			} else {
				sc.Exists = true
			}
			rep.Samples = append(rep.Samples, sc)
		}
	}

	rep.Output = s.dirCheck(tc.Paths.OutputDir, req.Create)
	rep.Work = s.dirCheck(tc.Paths.WorkDir, req.Create)

	rep.PublishMode, rep.PublishNote = "unknown", "Check again once both folders exist."
	if rep.Output.Exists && rep.Work.Exists {
		if same, err := fsutil.SameFilesystem(tc.Paths.WorkDir, tc.Paths.OutputDir); err == nil {
			if same {
				rep.PublishMode = "rename"
				rep.PublishNote = "Working and output folders share a filesystem: finished files are published with an instant rename."
			} else {
				rep.PublishMode = "copy"
				rep.PublishNote = "Working and output folders are on different filesystems: each finished file is copied into the output folder before it is published (one extra write per job)."
			}
		}
	}

	rep.ReportedOutput = tc.Paths.ReportedOutputDir
	if rep.ReportedOutput == "" {
		rep.ReportedOutput = path.Clean(strings.ReplaceAll(tc.Paths.OutputDir, `\`, "/"))
	}
	writeJSON(w, http.StatusOK, rep)
}

// dirCheck probes a folder this app owns. Missing folders are only created on request.
func (s *Server) dirCheck(p string, create bool) fsutil.DirInfo {
	if _, err := os.Stat(p); err == nil || create {
		return fsutil.Prepare(p)
	}
	return fsutil.Stat(p)
}
