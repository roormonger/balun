package config

import (
	"errors"
	"fmt"
	"regexp"
	"strings"

	"holytranscode/internal/pathmap"
)

const transcodeSection = "transcode"

// Transcode is the single global transcoding policy (see SPEC.md section 3).
// Phase 1 only stores and validates it; the pipeline reads it in a later phase.
type Transcode struct {
	Paths struct {
		// OutputDir holds finished transcodes (mounted into HolyArrs as well).
		OutputDir string `json:"outputDir"`
		// WorkDir is scratch space while ffmpeg runs. It can be on a separate drive.
		WorkDir string `json:"workDir"`
		// ReportedOutputDir is the output folder as HolyArrs sees it. Empty means HolyArrs
		// mounts it at the same path as this app.
		ReportedOutputDir string `json:"reportedOutputDir"`
	} `json:"paths"`

	Files struct {
		// Extensions are lowercase, without the dot.
		Extensions []string `json:"extensions"`
	} `json:"files"`

	Languages struct {
		// Keep lists ISO 639-2 codes (eng, und, ...) of audio/subtitle tracks to keep.
		Keep             []string `json:"keep"`
		KeepAllIfNoMatch bool     `json:"keepAllIfNoMatch"`
	} `json:"languages"`

	Video struct {
		Preset                string `json:"preset"`    // NVENC preset p1..p7
		QP                    int    `json:"qp"`        // constant QP, lower = better quality
		Container             string `json:"container"` // mkv
		DolbyVision           string `json:"dolbyVision"`
		HEVCSource            string `json:"hevcSource"` // copy | skip
		HEVCReencodeAboveMbps int    `json:"hevcReencodeAboveMbps"`
	} `json:"video"`

	Stereo struct {
		Enabled            bool   `json:"enabled"`
		BitrateK           int    `json:"bitrateK"`
		Title              string `json:"title"`
		MakeDefault        bool   `json:"makeDefault"`
		PlaceFirst         bool   `json:"placeFirst"`
		SkipIfEnglishExist bool   `json:"skipIfEnglishExists"`
		Downmix            string `json:"downmix"` // dialogue_boost | plain
	} `json:"stereo"`

	Progress struct {
		// DownloadShare is the part of the progress bar (0..1) the real download fills;
		// the encode fills the rest.
		DownloadShare float64 `json:"downloadShare"`
	} `json:"progress"`

	Queue struct {
		Concurrency      int    `json:"concurrency"`
		RemuxConcurrency int    `json:"remuxConcurrency"`
		FailurePolicy    string `json:"failurePolicy"` // fail_open | fail_closed
	} `json:"queue"`

	Verify struct {
		FullDecode string `json:"fullDecode"` // full | sample | off
	} `json:"verify"`
}

// DefaultTranscode returns the defaults decided in the design discussion.
func DefaultTranscode() Transcode {
	var t Transcode
	t.Paths.OutputDir = "/transcoded"
	t.Paths.WorkDir = "/transcoded/.work"
	t.Files.Extensions = []string{"mkv", "mp4", "m4v", "avi", "ts"}
	t.Languages.Keep = []string{"eng", "und"}
	t.Languages.KeepAllIfNoMatch = true
	t.Video.Preset = "p5"
	t.Video.QP = 22
	t.Video.Container = "mkv"
	t.Video.DolbyVision = "skip"
	t.Video.HEVCSource = "copy"
	t.Video.HEVCReencodeAboveMbps = 0
	t.Stereo.Enabled = true
	t.Stereo.BitrateK = 192
	t.Stereo.Title = "English Stereo (AAC)"
	t.Stereo.MakeDefault = true
	t.Stereo.PlaceFirst = true
	t.Stereo.SkipIfEnglishExist = true
	t.Stereo.Downmix = "dialogue_boost"
	t.Progress.DownloadShare = 0.90
	t.Queue.Concurrency = 2
	t.Queue.RemuxConcurrency = 2
	t.Queue.FailurePolicy = "fail_open"
	t.Verify.FullDecode = "full"
	return t
}

var (
	extRe    = regexp.MustCompile(`^[a-z0-9]{1,8}$`)
	langRe   = regexp.MustCompile(`^[a-z]{2,3}$`)
	presetRe = regexp.MustCompile(`^p[1-7]$`)
)

func oneOf(v string, allowed ...string) bool {
	for _, a := range allowed {
		if v == a {
			return true
		}
	}
	return false
}

// cleanList lowercases, trims, drops empty entries and duplicates (keeping order).
func cleanList(in []string, strip string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, s := range in {
		s = strings.ToLower(strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(s), strip)))
		if s != "" && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

// Validate normalises t in place and returns the first problem found, phrased for the user.
func (t *Transcode) Validate() error {
	t.Paths.OutputDir = strings.TrimSpace(t.Paths.OutputDir)
	t.Paths.WorkDir = strings.TrimSpace(t.Paths.WorkDir)
	t.Paths.ReportedOutputDir = strings.TrimSpace(t.Paths.ReportedOutputDir)
	t.Files.Extensions = cleanList(t.Files.Extensions, ".")
	t.Languages.Keep = cleanList(t.Languages.Keep, "")
	t.Stereo.Title = strings.TrimSpace(t.Stereo.Title)

	switch {
	case t.Paths.OutputDir == "" || t.Paths.WorkDir == "":
		return errors.New("output and working folders are required")
	case !pathmap.IsAbs(t.Paths.OutputDir) || !pathmap.IsAbs(t.Paths.WorkDir):
		return errors.New("folders must be absolute paths (starting with /)")
	case strings.EqualFold(strings.TrimRight(t.Paths.OutputDir, `/\`), strings.TrimRight(t.Paths.WorkDir, `/\`)):
		return errors.New("the working folder must be different from the output folder (it can be a sub-folder of it)")
	case t.Paths.ReportedOutputDir != "" && !pathmap.IsAbs(t.Paths.ReportedOutputDir):
		return errors.New("the output folder as HolyArrs sees it must be an absolute path, or left blank")
	case len(t.Files.Extensions) == 0:
		return errors.New("list at least one file extension to process")
	case len(t.Languages.Keep) == 0:
		return errors.New("list at least one language to keep (for example eng, und)")
	case !presetRe.MatchString(t.Video.Preset):
		return errors.New("preset must be p1 (fastest) to p7 (best quality)")
	case t.Video.QP < 10 || t.Video.QP > 40:
		return errors.New("QP must be between 10 and 40 (lower is better quality and a bigger file)")
	case !oneOf(t.Video.Container, "mkv"):
		return errors.New("only the mkv container is supported")
	case !oneOf(t.Video.DolbyVision, "skip"):
		return errors.New("Dolby Vision files can only be skipped for now")
	case !oneOf(t.Video.HEVCSource, "copy", "skip"):
		return errors.New("HEVC sources must be 'copy' or 'skip'")
	case t.Video.HEVCReencodeAboveMbps < 0 || t.Video.HEVCReencodeAboveMbps > 500:
		return errors.New("the HEVC re-encode threshold must be between 0 (never) and 500 Mbps")
	case t.Stereo.BitrateK < 64 || t.Stereo.BitrateK > 640:
		return errors.New("stereo bitrate must be between 64 and 640 kbps")
	case t.Stereo.Enabled && t.Stereo.Title == "":
		return errors.New("give the stereo track a title")
	case !oneOf(t.Stereo.Downmix, "dialogue_boost", "plain"):
		return errors.New("downmix must be 'dialogue_boost' or 'plain'")
	case t.Progress.DownloadShare < 0.5 || t.Progress.DownloadShare > 0.98:
		return errors.New("the download share of the progress bar must be between 50% and 98%")
	case t.Queue.Concurrency < 1 || t.Queue.Concurrency > 8:
		return errors.New("concurrent encodes must be between 1 and 8")
	case t.Queue.RemuxConcurrency < 1 || t.Queue.RemuxConcurrency > 8:
		return errors.New("concurrent remuxes must be between 1 and 8")
	case !oneOf(t.Queue.FailurePolicy, "fail_open", "fail_closed"):
		return errors.New("failure policy must be 'fail_open' or 'fail_closed'")
	case !oneOf(t.Verify.FullDecode, "full", "sample", "off"):
		return errors.New("verify mode must be 'full', 'sample' or 'off'")
	}
	for _, e := range t.Files.Extensions {
		if !extRe.MatchString(e) {
			return fmt.Errorf("“%s” is not a valid file extension (use letters and digits, like mkv)", e)
		}
	}
	for _, l := range t.Languages.Keep {
		if !langRe.MatchString(l) {
			return fmt.Errorf("“%s” is not a language code (use 2-3 letters like eng, jpn, und)", l)
		}
	}
	return nil
}

// Transcode returns a copy of the current transcode settings.
func (s *Service) Transcode() Transcode {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return cloneTranscode(s.tc)
}

// SetTranscode validates, saves and applies new transcode settings.
func (s *Service) SetTranscode(t Transcode) error {
	if err := t.Validate(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.st.SetJSON(transcodeSection, t); err != nil {
		return err
	}
	s.tc = cloneTranscode(t)
	return nil
}

// cloneTranscode copies the slices so callers cannot mutate shared state.
func cloneTranscode(t Transcode) Transcode {
	t.Files.Extensions = append([]string(nil), t.Files.Extensions...)
	t.Languages.Keep = append([]string(nil), t.Languages.Keep...)
	return t
}
