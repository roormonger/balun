package pipeline

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"

	"balun/internal/config"
)

// ExternalSub is a subtitle file that sits next to a video (or in its Subs folder) instead of
// inside it.
type ExternalSub struct {
	Path      string // the file
	Companion string // the .idx that goes with a .sub, if any
	Ext       string // lower case, without the dot: srt, ass, ssa, vtt, sub, sup
	Lang      string // ISO 639-2 (bibliographic, as ffprobe reports), "und" when the name does not say
	Forced    bool
	SDH       bool // for the deaf and hard of hearing
}

// ExtSubOut is an external subtitle that is embedded in the result.
type ExtSubOut struct {
	Path    string `json:"path"`
	Lang    string `json:"lang"`
	Forced  bool   `json:"forced"`
	Title   string `json:"title,omitempty"`
	Convert string `json:"convert"` // the codec to write it as: srt, ass or mov_text
}

// Subtitle file types, and which of them are text (and so can be embedded).
var (
	subExts  = map[string]bool{"srt": true, "ass": true, "ssa": true, "vtt": true, "sub": true, "sup": true}
	textExts = map[string]bool{"srt": true, "ass": true, "ssa": true, "vtt": true}
)

// videoExts are what counts as "a video" when looking for the subtitles of the only video in a folder.
var videoExts = map[string]bool{"mkv": true, "mp4": true, "m4v": true, "avi": true, "ts": true, "mov": true, "wmv": true}

var subFolders = map[string]bool{"subs": true, "subtitles": true, "sub": true, "subtitle": true}

var splitRe = regexp.MustCompile(`[^a-zA-Z0-9]+`)

// languages maps what a subtitle file name can call a language (a name, an ISO 639-1 or 639-2
// code) to the 3-letter code that ffprobe reports for tracks inside a file.
var languages = func() map[string]string {
	m := map[string]string{}
	for _, row := range [][]string{
		{"eng", "english", "en"}, {"fre", "french", "fr", "fra", "francais"}, {"ger", "german", "de", "deu", "deutsch"},
		{"spa", "spanish", "es", "espanol", "castellano", "latino"}, {"ita", "italian", "it", "italiano"},
		{"por", "portuguese", "pt", "ptbr", "brazilian"}, {"dut", "dutch", "nl", "nld", "nederlands"},
		{"rus", "russian", "ru"}, {"jpn", "japanese", "ja", "jp"}, {"kor", "korean", "ko"},
		{"chi", "chinese", "zh", "zho", "mandarin", "cantonese"}, {"ara", "arabic", "ar"}, {"swe", "swedish", "sv"},
		{"nor", "norwegian", "no", "nb", "nob"}, {"dan", "danish", "da"}, {"fin", "finnish", "fi"}, {"pol", "polish", "pl"},
		{"cze", "czech", "cs", "ces"}, {"hun", "hungarian", "hu"}, {"tur", "turkish", "tr"}, {"gre", "greek", "el", "ell"},
		{"heb", "hebrew", "he"}, {"hin", "hindi", "hi"}, {"tha", "thai", "th"}, {"vie", "vietnamese", "vi"},
		{"ind", "indonesian", "id"}, {"rum", "romanian", "ro", "ron"}, {"bul", "bulgarian", "bg"}, {"hrv", "croatian", "hr"},
		{"srp", "serbian", "sr"}, {"slo", "slovak", "sk", "slk"}, {"slv", "slovenian", "sl"}, {"ukr", "ukrainian", "uk"},
		{"cat", "catalan", "ca"}, {"baq", "basque", "eu", "eus"}, {"glg", "galician", "gl"}, {"fil", "filipino", "tagalog"},
		{"may", "malay", "ms", "msa"}, {"per", "persian", "fa", "fas"}, {"ice", "icelandic", "is", "isl"},
		{"est", "estonian", "et"}, {"lav", "latvian", "lv"}, {"lit", "lithuanian", "lt"},
	} {
		for _, name := range row[1:] {
			m[name] = row[0]
		}
		m[row[0]] = row[0]
	}
	return m
}()

// parseSubName reads the language and the flags a subtitle file's name carries: "en", "eng",
// "English", "forced", "sdh", "hi", "cc" (the rest of the name is ignored).
func parseSubName(name string) (lang string, forced, sdh bool) {
	lang = "und"
	found := false
	for _, tok := range splitRe.Split(strings.ToLower(name), -1) {
		switch tok {
		case "":
		case "forced", "foreign":
			forced = true
		case "sdh", "hi", "cc", "hearing", "impaired":
			sdh = true
		default:
			if l, ok := languages[tok]; ok && !found {
				lang, found = l, true
			}
		}
	}
	return lang, forced, sdh
}

// FindExternalSubs lists the subtitle files that belong to a video: next to it with its name as
// the start of theirs ("Movie.mkv", "Movie.en.srt"), or in a Subs folder beside it, in a folder
// named like the video or, when the video is the only one in its folder, directly.
func FindExternalSubs(video string) []ExternalSub {
	dir := filepath.Dir(video)
	stem := strings.TrimSuffix(filepath.Base(video), filepath.Ext(video))
	var out []ExternalSub
	seen := map[string]bool{}
	add := func(path, rest string) {
		ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(path), "."))
		if !subExts[ext] || seen[path] {
			return
		}
		seen[path] = true
		l, f, s := parseSubName(rest)
		e := ExternalSub{Path: path, Ext: ext, Lang: l, Forced: f, SDH: s}
		if ext == "sub" {
			idx := strings.TrimSuffix(path, filepath.Ext(path)) + ".idx"
			if _, err := os.Stat(idx); err == nil {
				e.Companion = idx
			}
		}
		out = append(out, e)
	}

	entries, _ := os.ReadDir(dir)
	videos := 0
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() {
			continue
		}
		if videoExts[strings.ToLower(strings.TrimPrefix(filepath.Ext(name), "."))] {
			videos++
			continue
		}
		if strings.HasPrefix(name, ".") {
			continue
		}
		if strings.HasPrefix(strings.ToLower(name), strings.ToLower(stem)+".") {
			add(filepath.Join(dir, name), strings.TrimSuffix(name[len(stem):], filepath.Ext(name)))
		}
	}
	for _, e := range entries {
		if !e.IsDir() || !subFolders[strings.ToLower(e.Name())] {
			continue
		}
		sub := filepath.Join(dir, e.Name())
		inner, _ := os.ReadDir(sub)
		for _, f := range inner {
			switch {
			case f.IsDir() && strings.EqualFold(f.Name(), stem):
				files, _ := os.ReadDir(filepath.Join(sub, f.Name()))
				for _, g := range files {
					if !g.IsDir() {
						add(filepath.Join(sub, f.Name(), g.Name()), strings.TrimSuffix(g.Name(), filepath.Ext(g.Name())))
					}
				}
			case !f.IsDir() && videos == 1:
				add(filepath.Join(sub, f.Name()), strings.TrimSuffix(f.Name(), filepath.Ext(f.Name())))
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out
}

// SidecarName is the name an external subtitle gets beside a result called outStem: the language
// and flags follow the name, which is how Sonarr, Radarr and media players read them. n counts
// files that would otherwise share a name (1 for the first).
func SidecarName(outStem string, e ExternalSub, n int) string {
	name := outStem
	if e.Lang != "und" {
		name += "." + e.Lang
	}
	if e.Forced {
		name += ".forced"
	}
	if e.SDH {
		name += ".sdh"
	}
	if n > 1 {
		name += fmt.Sprintf(".%d", n)
	}
	return name + "." + e.Ext
}

// SidecarNames gives every subtitle file its name beside a result called outStem, numbering the
// ones that would collide. The names are in the order of ext.
func SidecarNames(outStem string, ext []ExternalSub) []string {
	used := map[string]int{}
	out := make([]string, len(ext))
	for i, e := range ext {
		base := SidecarName(outStem, e, 1)
		used[base]++
		out[i] = SidecarName(outStem, e, used[base])
	}
	return out
}

func extLabel(e ExternalSub) string {
	s := e.Lang
	if e.Forced {
		s += " forced"
	}
	if e.SDH {
		s += " SDH"
	}
	return s
}

// pickExternal decides what to do with the external subtitles of a video: embed the ones the
// result should carry, copy the rest beside it, or neither. Only subtitles in a language the
// profile keeps are used (all of them if none match and the profile keeps everything then).
func pickExternal(ext []ExternalSub, p config.Profile, mp4 bool, embedded []SubOut, notes *[]string) (embed []ExtSubOut, keep []ExternalSub) {
	mode := p.Subtitles.External
	if mode == "" || mode == "ignore" || len(ext) == 0 {
		return nil, nil
	}
	var matched []ExternalSub
	for _, e := range ext {
		if inList(e.Lang, p.Languages.Keep) {
			matched = append(matched, e)
		}
	}
	if len(matched) == 0 && p.Languages.KeepAllIfNoMatch {
		matched = ext
	}
	if mode == "keep" {
		return nil, matched
	}
	have := map[string]bool{}
	for _, s := range embedded {
		have[fmt.Sprintf("%s|%v", s.Lang, s.Forced)] = true
	}
	for _, e := range matched {
		switch {
		case !textExts[e.Ext]:
			keep = append(keep, e) // pictures cannot be written into the result: leave them beside it
		case have[fmt.Sprintf("%s|%v", e.Lang, e.Forced)] && !e.SDH:
			*notes = append(*notes, fmt.Sprintf("external subtitle %s (%s) skipped: the file already has one", filepath.Base(e.Path), extLabel(e)))
		case !validText(e.Path):
			keep = append(keep, e) // not UTF-8: ffmpeg would garble the accents, so it stays a file
			*notes = append(*notes, fmt.Sprintf("external subtitle %s is not UTF-8, so it is kept beside the result instead of embedded", filepath.Base(e.Path)))
		default:
			out := ExtSubOut{Path: e.Path, Lang: e.Lang, Forced: e.Forced, Convert: "srt"}
			switch {
			case mp4:
				out.Convert = "mov_text"
			case e.Ext == "ass" || e.Ext == "ssa":
				out.Convert = "ass"
			}
			if e.SDH {
				out.Title = "SDH"
			}
			embed = append(embed, out)
		}
	}
	return embed, keep
}

// validText says whether a file is valid UTF-8 (a UTF-8 byte order mark is fine).
func validText(path string) bool {
	b, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	return utf8.Valid(b)
}

// IsSubtitleFile says whether a file name is one of the subtitle file types (a .idx counts: it
// goes with a .sub).
func IsSubtitleFile(name string) bool {
	ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(name), "."))
	return subExts[ext] || ext == "idx"
}
