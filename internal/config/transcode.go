package config

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"balun/internal/pathmap"
)

// What a profile does: it watches its categories (auto) or is used by hand (manual).
const (
	ModeAuto   = "auto"
	ModeManual = "manual"
)

const (
	profilesSection = "profiles"
	engineSection   = "engine"
	// legacySection held the single global policy before profiles existed.
	legacySection = "transcode"
)

// ErrNotFound is returned when a profile id does not exist.
var ErrNotFound = errors.New("that profile no longer exists")

// Files says which files in a job are processed.
type Files struct {
	// Extensions are lowercase, without the dot.
	Extensions []string `json:"extensions"`
}

// Languages says which audio and subtitle tracks stay.
type Languages struct {
	// Keep lists ISO 639-2 codes (eng, und, ...) of audio/subtitle tracks to keep.
	Keep             []string `json:"keep"`
	KeepAllIfNoMatch bool     `json:"keepAllIfNoMatch"`
}

// Video is the video policy.
type Video struct {
	// Encoder is the ffmpeg video encoder (see Encoders). Empty means a profile saved
	// before encoders could be chosen: hevc_nvenc with the old QP setting.
	Encoder string `json:"encoder"`
	// RateControl is qp | cq | crf | bitrate, whatever the encoder offers.
	RateControl string `json:"rateControl"`
	// Quality is the QP, CQ or CRF value of the mode above (lower = better and bigger).
	Quality int `json:"quality"`
	// BitrateK is the target video bitrate in kbps (bitrate mode only).
	BitrateK int `json:"bitrateK"`
	// Preset trades speed for efficiency; its values depend on the encoder.
	Preset string `json:"preset"`
	// Tune is an encoder tuning for the kind of picture ("" for none).
	Tune string `json:"tune"`
	// AQ turns on adaptive quantisation (NVENC): better quality in flat areas.
	AQ bool `json:"aq"`
	// LegacyQP is read from profiles saved before Quality existed.
	LegacyQP              int    `json:"qp,omitempty"`
	Container             string `json:"container"` // mkv | mp4
	DolbyVision           string `json:"dolbyVision"`
	HEVCSource            string `json:"hevcSource"` // copy | skip
	HEVCReencodeAboveMbps int    `json:"hevcReencodeAboveMbps"`
	// MaxHeight shrinks anything taller (0 = leave the size alone). Sources taller than
	// this are always re-encoded, HEVC ones included.
	MaxHeight int `json:"maxHeight"`
	// CropBars removes black bars found by sampling the picture (encoded files only).
	CropBars bool `json:"cropBars"`
	// Deinterlace runs yadif on sources flagged as interlaced (encoded files only).
	Deinterlace bool `json:"deinterlace"`
	// HDRMode is what happens to HDR10 / HLG video: keep (stay HDR) or tonemap (convert
	// to SDR for screens and clients that cannot show HDR). Empty means keep.
	HDRMode string `json:"hdrMode"`
	// Tonemapper is the tone-mapping curve used when HDRMode is tonemap.
	Tonemapper string `json:"tonemapper"` // hable | mobius | reinhard
	// TenBitSDR encodes SDR as 10-bit too: less banding, slightly smaller files.
	TenBitSDR bool `json:"tenBitSdr"`
}

// AudioTrack is one wanted audio track of the output. For every language that is kept,
// the file gets this track if the source can supply it: a source track with exactly this
// many channels is used, otherwise the nearest track with more channels is downmixed.
// A layout the source cannot supply (nothing at or above it) is skipped, never made up.
type AudioTrack struct {
	Layout string `json:"layout"` // 7.1 | 5.1 | stereo | mono
	Codec  string `json:"codec"`  // aac | ac3 | eac3 | opus
	// BitrateK is the encoder bitrate; 0 picks a sensible one for the codec and layout.
	BitrateK int `json:"bitrateK"`
	// Title may contain {language}, replaced by the language's name (English, French, ...).
	Title string `json:"title"`
	// Default marks this as the track players start with (the first one so marked wins).
	Default bool `json:"default"`
	// UseExisting uses a source track that already has this layout untouched, instead of
	// encoding it again.
	UseExisting bool `json:"useExisting"`
	// Downmix and Normalize apply to a track that is built (not used as it is).
	Downmix   string `json:"downmix"`   // dialogue_boost | plain (stereo built from surround)
	Normalize bool   `json:"normalize"` // loudness to -16 LUFS (EBU R128)
}

// Audio is the policy for the audio tracks.
type Audio struct {
	// Tracks are the wanted output tracks, in output order. Nil means "not set up yet"
	// (a profile saved before this list existed); an empty list means none.
	Tracks []AudioTrack `json:"tracks"`
	// KeepOthers also keeps the source tracks (in the wanted languages) that no entry
	// replaced, after the listed tracks.
	KeepOthers bool `json:"keepOthers"`
	// DropCommentary removes director/cast commentary tracks (when another track remains).
	DropCommentary bool `json:"dropCommentary"`
}

// Channels returns how many channels a layout has.
func Channels(layout string) int {
	switch layout {
	case "7.1":
		return 8
	case "5.1":
		return 6
	case "stereo":
		return 2
	}
	return 1
}

// Subtitles says what happens to the subtitle tracks that match the languages.
type Subtitles struct {
	Mode string `json:"mode"` // keep | text_only | none
	// External is what happens to subtitle files that sit next to the video: ignore them, keep
	// them as files beside the result, or embed the text ones in the result (the rest are kept).
	External string `json:"external"` // ignore | keep | embed
}

// Tidy is housekeeping on the container.
type Tidy struct {
	FixTimestamps bool `json:"fixTimestamps"` // regenerate broken timestamps while reading
	DropChapters  bool `json:"dropChapters"`
}

// Stereo is the extra stereo track setting that profiles had before the audio track list
// existed. It is only read from old saves and turned into an AudioTrack.
type Stereo struct {
	Enabled            bool   `json:"enabled"`
	BitrateK           int    `json:"bitrateK"`
	Title              string `json:"title"`
	MakeDefault        bool   `json:"makeDefault"`
	PlaceFirst         bool   `json:"placeFirst"`
	SkipIfEnglishExist bool   `json:"skipIfEnglishExists"`
	Downmix            string `json:"downmix"` // dialogue_boost | plain
	// Normalize evens out the loudness of the stereo track (EBU R128, -16 LUFS).
	Normalize bool `json:"normalize"`
}

// Verify is how a finished file is checked.
type Verify struct {
	FullDecode string `json:"fullDecode"` // full | sample | off
	// IfLarger is what happens when the result is not smaller than the source: fail the job (the
	// original is imported when failures are let through), use the original (the job is skipped), or
	// keep the result, up to LargerLimit percent larger than the source (0 is no limit); beyond that
	// the original is used.
	IfLarger    string `json:"ifLarger"` // fail | original | keep
	LargerLimit int    `json:"largerLimit"`
}

// Profile is one transcode policy, linked to one download category. A job gets the
// policy of the profile whose category it was downloaded with (see SPEC.md section 3).
type Profile struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Category is the real qBittorrent category this profile applies to, and SabCategory
	// the real SABnzbd one. Each is chosen from the client's own list in the GUI, never
	// typed, and may be empty, but not both. Two profiles that are on cannot share a category.
	Category    string `json:"category"`
	SabCategory string `json:"sabCategory"`
	// Mode is "auto" (the profile watches its categories and transcodes downloads as they finish; it
	// needs at least one category) or "manual" (only jobs started by hand use it; categories are not
	// used). A new profile is manual, so it can be tried before it is let loose.
	Mode string `json:"mode"`
	// OnFailure is what happens to a download whose transcode fails: "fail_open" imports the original
	// file anyway, "fail_closed" holds it and shows the error.
	OnFailure string `json:"onFailure"`
	// Disabled turns the profile off: it watches nothing. (Off is the saved value, so profiles saved
	// before the switch existed are on.) A profile can only be on when it is complete and shares no
	// category with another that is on.
	Disabled bool `json:"disabled"`

	Paths struct {
		// OutputDir holds this profile's finished transcodes (mounted into Sonarr or Radarr as well).
		OutputDir string `json:"outputDir"`
		// ReportedOutputDir is the output folder as the connected app sees it. Empty means the app
		// mounts it at the same path as this app.
		ReportedOutputDir string `json:"reportedOutputDir"`
	} `json:"paths"`

	Files     Files     `json:"files"`
	Languages Languages `json:"languages"`
	Video     Video     `json:"video"`
	Audio     Audio     `json:"audio"`
	Subtitles Subtitles `json:"subtitles"`
	Tidy      Tidy      `json:"tidy"`
	Verify    Verify    `json:"verify"`

	// LegacyStereo is read from profiles saved before the audio track list; upgrade turns
	// it into Audio.Tracks and clears it.
	LegacyStereo *Stereo `json:"stereo,omitempty"`
}

// Queue limits how much work runs at once: one limit for every kind of job (encodes and
// remuxes alike), shared by all profiles because there is one GPU.
type Queue struct {
	Concurrency int `json:"concurrency"`
	// FailurePolicy is how the failure policy was saved before it belonged to each profile; it is
	// only read, to give profiles saved then their policy.
	FailurePolicy string `json:"failurePolicy,omitempty"`
}

// Engine is the part of the policy shared by every profile.
type Engine struct {
	// WorkDir is scratch space while ffmpeg runs. It can be on a separate drive. It comes from the
	// WORK_DIR environment variable (when set), not from the GUI.
	WorkDir  string `json:"workDir"`
	Progress struct {
		// DownloadShare is the part of the progress bar (0..1) the real download fills;
		// the encode fills the rest.
		DownloadShare float64 `json:"downloadShare"`
	} `json:"progress"`
	Queue Queue `json:"queue"`
	// OnlyArrDownloads makes the watcher process only downloads that a connected app (HolyArrs,
	// Sonarr or Radarr) sent. Anything else that finishes in a watched category is left alone.
	OnlyArrDownloads bool `json:"onlyArrDownloads"`
	// RemoveImported deletes a transcoded file from the output folder once the app that sent the
	// download says it imported it.
	RemoveImported bool `json:"removeImported"`
	// AutoProcess is how automatic processing was switched on for every profile before each profile
	// had its own type; it is only read, to give profiles saved then their type.
	AutoProcess bool `json:"autoProcess,omitempty"`
}

// DefaultProfile returns the defaults decided in the design discussion. Name and
// Category are left empty for the user to fill in.
func DefaultProfile() Profile {
	var p Profile
	p.Mode, p.OnFailure = ModeManual, "fail_open"
	p.Paths.OutputDir = "/transcoded"
	p.Files.Extensions = []string{"mkv", "mp4", "m4v", "avi", "ts"}
	p.Languages.Keep = []string{"eng", "und"}
	p.Languages.KeepAllIfNoMatch = true
	p.Video = DefaultVideoFor(Video{Container: "mkv", DolbyVision: "skip", HEVCSource: "copy"}, "hevc_nvenc")
	p.Subtitles.Mode, p.Subtitles.External = "keep", "keep"
	p.Video.HDRMode, p.Video.Tonemapper = "keep", "hable"
	p.Audio.KeepOthers = true
	p.Audio.Tracks = []AudioTrack{{
		Layout: "stereo", Codec: "aac", BitrateK: 192, Title: "{language} Stereo (AAC)",
		Default: true, UseExisting: true, Downmix: "dialogue_boost",
	}}
	p.Verify.FullDecode, p.Verify.IfLarger = "full", "fail"
	return p
}

// DefaultEngine returns the shared defaults.
func DefaultEngine() Engine {
	var e Engine
	e.WorkDir = "/transcoded/.work"
	e.Progress.DownloadShare = 0.90
	e.Queue = Queue{Concurrency: 2}
	return e
}

var (
	extRe  = regexp.MustCompile(`^[a-z0-9]{1,8}$`)
	langRe = regexp.MustCompile(`^[a-z]{2,3}$`)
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

func trimSep(p string) string { return strings.TrimRight(p, `/\`) }

// Validate normalises p in place and returns the first problem found, phrased for the user.
// Rules that involve other profiles or the shared settings are checked by the Service.
func (p *Profile) Validate() error {
	p.upgrade()
	p.Name = strings.TrimSpace(p.Name)
	p.Category = strings.TrimSpace(p.Category)
	p.SabCategory = strings.TrimSpace(p.SabCategory)
	p.Paths.OutputDir = strings.TrimSpace(p.Paths.OutputDir)
	p.Paths.ReportedOutputDir = strings.TrimSpace(p.Paths.ReportedOutputDir)
	p.Files.Extensions = cleanList(p.Files.Extensions, ".")
	p.Languages.Keep = cleanList(p.Languages.Keep, "")
	if p.Mode == "" {
		p.Mode = ModeManual
	}
	if p.OnFailure == "" {
		p.OnFailure = "fail_open"
	}
	if p.Mode == ModeManual { // a manual profile watches nothing, so categories mean nothing to it
		p.Category, p.SabCategory = "", ""
	}
	if p.Subtitles.Mode == "" { // profiles saved before these settings existed
		p.Subtitles.Mode = "keep"
	}
	if p.Subtitles.External == "" {
		p.Subtitles.External = "keep"
	}
	if p.Verify.IfLarger == "" {
		p.Verify.IfLarger = "fail"
	}
	if p.Video.HDRMode == "" {
		p.Video.HDRMode = "keep"
	}
	if p.Video.Tonemapper == "" {
		p.Video.Tonemapper = "hable"
	}

	switch {
	case p.Name == "":
		return errors.New("give the profile a name")
	case len([]rune(p.Name)) > 60:
		return errors.New("the profile name is too long (60 characters at most)")
	case !oneOf(p.Mode, ModeAuto, ModeManual):
		return errors.New("the type must be automatic or manual")
	case !oneOf(p.OnFailure, "fail_open", "fail_closed"):
		return errors.New("what to do when a transcode fails must be 'fail_open' or 'fail_closed'")
	case p.Mode == ModeAuto && p.Category == "" && p.SabCategory == "":
		return errors.New("an automatic profile needs a download category (torrent, usenet, or both)")
	case strings.ContainsAny(p.Category+p.SabCategory, "\r\n"):
		return errors.New("that is not a valid category name")
	case p.Paths.OutputDir == "":
		return errors.New("the output folder is required")
	case !pathmap.IsAbs(p.Paths.OutputDir):
		return errors.New("the output folder must be an absolute path (starting with /)")
	case p.Paths.ReportedOutputDir != "" && !pathmap.IsAbs(p.Paths.ReportedOutputDir):
		return errors.New("the output folder as Sonarr or Radarr sees it must be an absolute path, or left blank")
	case len(p.Files.Extensions) == 0:
		return errors.New("list at least one file extension to process")
	case len(p.Languages.Keep) == 0:
		return errors.New("list at least one language to keep (for example eng, und)")
	case !oneOf(p.Video.Container, "mkv", "mp4"):
		return errors.New("the container must be mkv or mp4")
	case !oneOf(p.Video.DolbyVision, "skip"):
		return errors.New("Dolby Vision files can only be skipped for now")
	case !oneOf(p.Video.HEVCSource, "copy", "skip"):
		return errors.New("HEVC sources must be 'copy' or 'skip'")
	case p.Video.HEVCReencodeAboveMbps < 0 || p.Video.HEVCReencodeAboveMbps > 500:
		return errors.New("the HEVC re-encode threshold must be between 0 (never) and 500 Mbps")
	case !oneOf(strconv.Itoa(p.Video.MaxHeight), "0", "480", "576", "720", "1080", "1440", "2160"):
		return errors.New("the maximum height must be one of 480, 576, 720, 1080, 1440, 2160, or 0 for no limit")
	case !oneOf(p.Video.HDRMode, "keep", "tonemap"):
		return errors.New("HDR handling must be 'keep' or 'tonemap'")
	case !oneOf(p.Video.Tonemapper, "hable", "mobius", "reinhard"):
		return errors.New("the tone-mapping curve must be hable, mobius or reinhard")
	case !oneOf(p.Subtitles.Mode, "keep", "text_only", "none"):
		return errors.New("subtitles must be 'keep', 'text_only' or 'none'")
	case !oneOf(p.Verify.IfLarger, "fail", "original", "keep"):
		return errors.New("a result that is not smaller must be 'fail', 'original' or 'keep'")
	case p.Verify.LargerLimit < 0 || p.Verify.LargerLimit > 1000:
		return errors.New("the limit for a larger result must be between 0 and 1000 percent")
	case !oneOf(p.Subtitles.External, "ignore", "keep", "embed"):
		return errors.New("external subtitle files must be 'ignore', 'keep' or 'embed'")
	case len(p.Audio.Tracks) == 0 && !p.Audio.KeepOthers:
		return errors.New("list at least one audio track, or keep the original tracks")
	case len(p.Audio.Tracks) > 8:
		return errors.New("at most 8 audio tracks can be listed")
	case !oneOf(p.Verify.FullDecode, "full", "sample", "off"):
		return errors.New("verify mode must be 'full', 'sample' or 'off'")
	}
	if err := p.Video.validateEncoder(); err != nil {
		return err
	}
	for i := range p.Audio.Tracks {
		if err := p.Audio.Tracks[i].validate(i + 1); err != nil {
			return err
		}
	}
	for _, e := range p.Files.Extensions {
		if !extRe.MatchString(e) {
			return fmt.Errorf("“%s” is not a valid file extension (use letters and digits, like mkv)", e)
		}
	}
	for _, l := range p.Languages.Keep {
		if !langRe.MatchString(l) {
			return fmt.Errorf("“%s” is not a language code (use 2-3 letters like eng, jpn, und)", l)
		}
	}
	return nil
}

func (v *Video) validateEncoder() error {
	enc, ok := EncoderByID(v.Encoder)
	if !ok {
		return errors.New("choose a video encoder from the list")
	}
	switch {
	case !enc.HasMode(v.RateControl):
		return fmt.Errorf("%s does not offer the “%s” rate control", enc.Label, v.RateControl)
	case v.RateControl != RateBitrate && (v.Quality < 10 || v.Quality > enc.MaxQuality):
		return fmt.Errorf("quality must be between 10 and %d (lower is better quality and a bigger file)", enc.MaxQuality)
	case v.RateControl == RateBitrate && (v.BitrateK < 200 || v.BitrateK > 200000):
		return errors.New("the video bitrate must be between 200 and 200000 kbps")
	case !oneOf(v.Preset, enc.Presets...):
		return fmt.Errorf("“%s” is not a preset of %s", v.Preset, enc.Label)
	case v.Tune != "" && !oneOf(v.Tune, enc.Tunes...):
		return fmt.Errorf("“%s” is not a tuning of %s", v.Tune, enc.Label)
	}
	return nil
}

// upgrade fills in what profiles saved before the encoder choice lack.
func (v *Video) upgrade() {
	if v.Encoder == "" {
		def := DefaultVideoFor(*v, "hevc_nvenc")
		v.Encoder, v.RateControl = def.Encoder, RateQP
		v.Preset = firstOr(v.Preset, def.Preset)
		v.Quality = def.Quality
	}
	if v.LegacyQP != 0 { // an old policy saved on top of the defaults
		v.Quality = v.LegacyQP
	}
	v.LegacyQP = 0
	if v.Container == "" {
		v.Container = "mkv"
	}
}

func firstOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func (t *AudioTrack) validate(n int) error {
	t.Title = strings.TrimSpace(t.Title)
	if t.Downmix == "" {
		t.Downmix = "dialogue_boost"
	}
	switch {
	case !oneOf(t.Layout, "7.1", "5.1", "stereo", "mono"):
		return fmt.Errorf("audio track %d: choose 7.1, 5.1, stereo or mono", n)
	case !oneOf(t.Codec, "aac", "ac3", "eac3", "opus"):
		return fmt.Errorf("audio track %d: choose AAC, AC3, E-AC3 or Opus", n)
	case t.Layout == "7.1" && (t.Codec == "ac3" || t.Codec == "eac3"):
		return fmt.Errorf("audio track %d: AC3 and E-AC3 cannot hold 7.1 (use AAC or Opus)", n)
	case t.BitrateK != 0 && (t.BitrateK < 32 || t.BitrateK > 1536):
		return fmt.Errorf("audio track %d: the bitrate must be between 32 and 1536 kbps (or 0 for automatic)", n)
	case t.Codec == "ac3" && t.BitrateK > 640:
		return fmt.Errorf("audio track %d: AC3 tops out at 640 kbps", n)
	case len([]rune(t.Title)) > 80:
		return fmt.Errorf("audio track %d: the title is too long (80 characters at most)", n)
	case !oneOf(t.Downmix, "dialogue_boost", "plain"):
		return fmt.Errorf("audio track %d: downmix must be 'dialogue_boost' or 'plain'", n)
	}
	return nil
}

// Upgrade fills in settings that profiles saved by older versions lack.
func (p *Profile) Upgrade() { p.upgrade() }

// upgrade turns the old single stereo setting into an audio track list: the same behaviour
// as before (the original tracks stay, one stereo AAC track is added first).
func (p *Profile) upgrade() {
	p.Video.upgrade()
	if p.Audio.Tracks != nil {
		p.LegacyStereo = nil
		return
	}
	p.Audio.Tracks = []AudioTrack{}
	p.Audio.KeepOthers = true
	if st := p.LegacyStereo; st != nil && st.Enabled {
		t := AudioTrack{
			Layout: "stereo", Codec: "aac", BitrateK: st.BitrateK, Title: st.Title, Default: st.MakeDefault,
			UseExisting: st.SkipIfEnglishExist, Downmix: st.Downmix, Normalize: st.Normalize,
		}
		if t.BitrateK < 32 || t.BitrateK > 640 {
			t.BitrateK = 192
		}
		p.Audio.Tracks = append(p.Audio.Tracks, t)
	}
	p.LegacyStereo = nil
}

// Validate normalises e in place and returns the first problem found.
func (e *Engine) Validate() error {
	e.WorkDir = strings.TrimSpace(e.WorkDir)
	switch {
	case e.WorkDir == "":
		return errors.New("the working folder is required")
	case !pathmap.IsAbs(e.WorkDir):
		return errors.New("the working folder must be an absolute path (starting with /)")
	case e.Progress.DownloadShare < 0.5 || e.Progress.DownloadShare > 0.98:
		return errors.New("the download share of the progress bar must be between 50% and 98%")
	case e.Queue.Concurrency < 1 || e.Queue.Concurrency > 8:
		return errors.New("jobs at once must be between 1 and 8")
	}
	return nil
}

func sameDir(a, b string) bool {
	return strings.EqualFold(trimSep(strings.ReplaceAll(a, `\`, "/")), trimSep(strings.ReplaceAll(b, `\`, "/")))
}

func newID() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func cloneProfile(p Profile) Profile {
	p.Files.Extensions = append([]string(nil), p.Files.Extensions...)
	p.Languages.Keep = append([]string(nil), p.Languages.Keep...)
	if p.Audio.Tracks != nil {
		p.Audio.Tracks = append([]AudioTrack{}, p.Audio.Tracks...)
	}
	return p
}

// Profiles returns copies of all profiles, in the order they were created.
func (s *Service) Profiles() []Profile {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]Profile, len(s.profiles))
	for i, p := range s.profiles {
		out[i] = cloneProfile(p)
	}
	return out
}

// Profile returns a copy of one profile.
func (s *Service) Profile(id string) (Profile, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, p := range s.profiles {
		if p.ID == id {
			return cloneProfile(p), true
		}
	}
	return Profile{}, false
}

// ProfileForCategory returns the profile a download in this category belongs to.
func (s *Service) ProfileForCategory(category string) (Profile, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, p := range s.profiles {
		if category != "" && p.Category == category && !p.Disabled && p.Mode == ModeAuto {
			return cloneProfile(p), true
		}
	}
	return Profile{}, false
}

// ProfileForSabCategory returns the profile a SABnzbd download in this category belongs to.
func (s *Service) ProfileForSabCategory(category string) (Profile, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, p := range s.profiles {
		if category != "" && p.SabCategory == category && !p.Disabled && p.Mode == ModeAuto {
			return cloneProfile(p), true
		}
	}
	return Profile{}, false
}

// SaveProfile validates and stores a profile. An empty ID adds a new one; otherwise the
// profile with that ID is replaced. The saved profile (with its ID) is returned.
func (s *Service) SaveProfile(p Profile) (Profile, error) {
	if err := p.Validate(); err != nil {
		return Profile{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	if sameDir(p.Paths.OutputDir, s.engine.WorkDir) {
		return Profile{}, errors.New("the output folder must be different from the working folder (the working folder can be a sub-folder of it)")
	}
	idx := -1
	for i, o := range s.profiles {
		if o.ID == p.ID && p.ID != "" {
			idx = i
		}
	}
	if p.ID != "" && idx < 0 {
		return Profile{}, ErrNotFound
	}
	for i, o := range s.profiles {
		if i == idx {
			continue
		}
		if strings.EqualFold(o.Name, p.Name) {
			return Profile{}, fmt.Errorf("another profile is already called “%s”", o.Name)
		}
	}
	// A profile is only on when it is complete and shares no category with another that is on;
	// otherwise it is saved off, and says why on its card.
	if !p.Disabled && (len(p.Incomplete()) > 0 || len(conflicts(p, s.profiles)) > 0) {
		p.Disabled = true
	}

	next := append([]Profile(nil), s.profiles...)
	if idx < 0 {
		p.ID = newID()
		next = append(next, cloneProfile(p))
	} else {
		next[idx] = cloneProfile(p)
	}
	if err := s.st.SetJSON(profilesSection, next); err != nil {
		return Profile{}, err
	}
	s.profiles = next
	return cloneProfile(p), nil
}

// DeleteProfile removes a profile. Downloads in its category are no longer processed.
func (s *Service) DeleteProfile(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := make([]Profile, 0, len(s.profiles))
	found := false
	for _, p := range s.profiles {
		if p.ID == id {
			found = true
			continue
		}
		next = append(next, p)
	}
	if !found {
		return ErrNotFound
	}
	if err := s.st.SetJSON(profilesSection, next); err != nil {
		return err
	}
	s.profiles = next
	return nil
}

// Engine returns the shared settings.
func (s *Service) Engine() Engine {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.engine
}

// SetEngine validates, saves and applies the shared settings.
func (s *Service) SetEngine(e Engine) error {
	if err := e.Validate(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, p := range s.profiles {
		if sameDir(p.Paths.OutputDir, e.WorkDir) {
			return fmt.Errorf("the working folder must be different from the output folder of the profile “%s”", p.Name)
		}
	}
	if err := s.st.SetJSON(engineSection, e); err != nil {
		return err
	}
	s.engine = e
	return nil
}

// legacy is the single global policy saved before profiles existed.
type legacy struct {
	Paths struct {
		OutputDir         string `json:"outputDir"`
		WorkDir           string `json:"workDir"`
		ReportedOutputDir string `json:"reportedOutputDir"`
	} `json:"paths"`
	Files     Files     `json:"files"`
	Languages Languages `json:"languages"`
	Video     Video     `json:"video"`
	Stereo    Stereo    `json:"stereo"`
	Progress  struct {
		DownloadShare float64 `json:"downloadShare"`
	} `json:"progress"`
	Queue  Queue  `json:"queue"`
	Verify Verify `json:"verify"`
}

// migrate turns the pre-profiles settings (one global policy plus one category in the
// client settings) into a profile called "Default" and the shared settings, so an
// existing install keeps working after an upgrade.
func (s *Service) migrate() error {
	d, e := DefaultProfile(), DefaultEngine()
	old := legacy{Files: d.Files, Languages: d.Languages, Video: d.Video, Stereo: Stereo{
		Enabled: true, BitrateK: 192, Title: "English Stereo (AAC)",
		MakeDefault: true, PlaceFirst: true, SkipIfEnglishExist: true, Downmix: "dialogue_boost",
	}, Verify: d.Verify, Queue: e.Queue}
	old.Paths.OutputDir, old.Paths.WorkDir = d.Paths.OutputDir, e.WorkDir
	old.Progress.DownloadShare = e.Progress.DownloadShare
	hadPolicy, err := s.st.GetJSON(legacySection, &old)
	if err != nil {
		return err
	}
	var oldClients struct {
		Qbit struct {
			Category string `json:"category"`
		} `json:"qbit"`
	}
	if _, err := s.st.GetJSON(section, &oldClients); err != nil {
		return err
	}

	s.profiles = []Profile{}
	s.engine = DefaultEngine()
	if hadPolicy {
		s.engine.WorkDir = old.Paths.WorkDir
		s.engine.Progress.DownloadShare = old.Progress.DownloadShare
		s.engine.Queue = old.Queue
	}
	if cat := strings.TrimSpace(oldClients.Qbit.Category); cat != "" {
		// Automatic, but off: it keeps its category and starts only when the user turns it on.
		p := Profile{ID: newID(), Name: "Default", Category: cat, Mode: ModeAuto, Disabled: true, OnFailure: "fail_open", Files: old.Files, Languages: old.Languages, Video: old.Video, LegacyStereo: &old.Stereo, Verify: old.Verify}
		if old.Queue.FailurePolicy == "fail_closed" {
			p.OnFailure = "fail_closed"
		}
		p.Paths.OutputDir, p.Paths.ReportedOutputDir = old.Paths.OutputDir, old.Paths.ReportedOutputDir
		if p.Validate() == nil {
			s.profiles = append(s.profiles, cloneProfile(p))
		}
	}
	if err := s.st.SetJSON(engineSection, s.engine); err != nil {
		return err
	}
	return s.st.SetJSON(profilesSection, s.profiles)
}
