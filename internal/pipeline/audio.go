package pipeline

import (
	"fmt"
	"sort"
	"strings"

	"balun/internal/config"
	"balun/internal/ffmpeg"
)

// Audio modes of an output track.
const (
	AudioCopy   = "copy"
	AudioEncode = "encode"
)

var languageNames = map[string]string{
	"eng": "English", "fre": "French", "fra": "French", "ger": "German", "deu": "German", "spa": "Spanish",
	"ita": "Italian", "por": "Portuguese", "rus": "Russian", "jpn": "Japanese", "kor": "Korean",
	"chi": "Chinese", "zho": "Chinese", "dut": "Dutch", "nld": "Dutch", "swe": "Swedish", "nor": "Norwegian",
	"dan": "Danish", "fin": "Finnish", "pol": "Polish", "tur": "Turkish", "ara": "Arabic", "hin": "Hindi",
	"heb": "Hebrew", "cze": "Czech", "ces": "Czech", "hun": "Hungarian", "gre": "Greek", "ell": "Greek",
	"tha": "Thai", "vie": "Vietnamese", "und": "Unknown",
}

// languageName is the English name of an ISO 639-2 code, or the code in capitals.
func languageName(code string) string {
	if n, ok := languageNames[code]; ok {
		return n
	}
	return strings.ToUpper(code)
}

// outCodecName is how the layouts and codecs of the profile appear in the output file.
func outCodecLabel(codec string) string {
	switch codec {
	case "ac3":
		return "AC3"
	case "eac3":
		return "E-AC3"
	case "opus":
		return "Opus"
	}
	return "AAC"
}

// defaultBitrate is the bitrate (kbps) used when a track says "automatic".
func defaultBitrate(codec, layout string) int {
	switch codec {
	case "ac3":
		return map[string]int{"mono": 96, "stereo": 192, "5.1": 448}[layout]
	case "eac3":
		return map[string]int{"mono": 96, "stereo": 192, "5.1": 640}[layout]
	case "opus":
		return map[string]int{"mono": 64, "stereo": 128, "5.1": 384, "7.1": 512}[layout]
	}
	return map[string]int{"mono": 96, "stereo": 192, "5.1": 384, "7.1": 512}[layout]
}

// bestTrack picks the best of several candidates: lossless first, then the higher
// bitrate, then the default track, then the earlier one.
func bestTrack(c []ffmpeg.Stream) ffmpeg.Stream {
	sort.SliceStable(c, func(i, j int) bool {
		a, b := c[i], c[j]
		switch {
		case lossless(a) != lossless(b):
			return lossless(a)
		case a.BitRate != b.BitRate:
			return a.BitRate > b.BitRate
		case a.Default != b.Default:
			return a.Default
		}
		return a.Index < b.Index
	})
	return c[0]
}

// pickSource finds the source track for a wanted channel count: one with exactly that
// many channels, else the nearest one with more (to be downmixed). ok is false when the
// source has nothing at or above it.
func pickSource(tracks []ffmpeg.Stream, want int) (src ffmpeg.Stream, exact, ok bool) {
	var same []ffmpeg.Stream
	nearest := 0
	for _, s := range tracks {
		switch {
		case s.Channels == want:
			same = append(same, s)
		case s.Channels > want && (nearest == 0 || s.Channels < nearest):
			nearest = s.Channels
		}
	}
	if len(same) > 0 {
		return bestTrack(same), true, true
	}
	if nearest == 0 {
		return ffmpeg.Stream{}, false, false
	}
	var up []ffmpeg.Stream
	for _, s := range tracks {
		if s.Channels == nearest {
			up = append(up, s)
		}
	}
	return bestTrack(up), false, true
}

// mp4Audio reports whether an audio codec can be copied into an mp4 file.
func mp4Audio(codec string) bool {
	switch codec {
	case "aac", "ac3", "eac3", "mp3", "opus", "flac", "alac":
		return true
	}
	return false
}

// languageGroups splits the kept tracks by language, in the order the profile lists the
// languages. Untagged ("und") tracks form a group only when nothing tagged is left, so a
// stray untagged track does not get a full set of outputs of its own.
func languageGroups(kept []ffmpeg.Stream, order []string) [][]ffmpeg.Stream {
	byLang := map[string][]ffmpeg.Stream{}
	var seen []string
	for _, s := range kept {
		l := lang(s)
		if _, ok := byLang[l]; !ok {
			seen = append(seen, l)
		}
		byLang[l] = append(byLang[l], s)
	}
	var langs []string
	done := map[string]bool{}
	for _, l := range order {
		if _, ok := byLang[l]; ok && l != "und" && !done[l] {
			langs = append(langs, l)
			done[l] = true
		}
	}
	for _, l := range seen { // languages kept only because nothing matched the list
		if l != "und" && !done[l] {
			langs = append(langs, l)
			done[l] = true
		}
	}
	if len(langs) == 0 {
		if _, ok := byLang["und"]; ok {
			langs = []string{"und"}
		}
	}
	out := make([][]ffmpeg.Stream, 0, len(langs))
	for _, l := range langs {
		out = append(out, byLang[l])
	}
	return out
}

func expandTitle(tpl, language, layout, codec string) string {
	if tpl == "" {
		label := layout
		if layout == "stereo" || layout == "mono" {
			label = strings.ToUpper(layout[:1]) + layout[1:]
		}
		tpl = "{language} " + label + " (" + outCodecLabel(codec) + ")"
	}
	return strings.ReplaceAll(tpl, "{language}", language)
}

// planAudio builds the output audio tracks: for each kept language, each wanted track of
// the profile in list order, then (optionally) the source tracks no entry replaced.
func planAudio(kept []ffmpeg.Stream, p config.Profile, notes *[]string) []AudioOut {
	var out []AudioOut
	var wantDefault []bool
	consumed := map[int]bool{}
	copied := map[int]bool{}
	mp4 := p.Video.Container == "mp4"

	for _, group := range languageGroups(kept, p.Languages.Keep) {
		for _, t := range p.Audio.Tracks {
			want := config.Channels(t.Layout)
			src, exact, ok := pickSource(group, want)
			l := lang(src)
			if !ok {
				*notes = append(*notes, fmt.Sprintf("no %s %s track: the source has nothing with that many channels or more", languageName(l), t.Layout))
				continue
			}
			au := AudioOut{SrcIndex: src.Index, Lang: l, Layout: src.Layout, Channels: src.Channels, Codec: src.Codec}
			if exact {
				consumed[src.Index] = true
			}
			if exact && t.UseExisting && (!mp4 || mp4Audio(src.Codec)) {
				if copied[src.Index] {
					continue
				}
				copied[src.Index] = true
				au.Mode = AudioCopy
			} else {
				au.Mode = AudioEncode
				au.OutLayout, au.OutChannels, au.OutCodec = t.Layout, want, t.Codec
				au.BitrateK = t.BitrateK
				if au.BitrateK == 0 {
					au.BitrateK = defaultBitrate(t.Codec, t.Layout)
				}
				au.Downmix, au.Normalize = t.Downmix, t.Normalize
				au.Title = expandTitle(t.Title, languageName(l), t.Layout, t.Codec)
			}
			out = append(out, au)
			wantDefault = append(wantDefault, t.Default)
		}
	}
	if p.Audio.KeepOthers {
		for _, s := range kept {
			if consumed[s.Index] {
				continue
			}
			if mp4 && !mp4Audio(s.Codec) {
				*notes = append(*notes, fmt.Sprintf("%s %s track %d cannot go into an mp4 file and was dropped", languageName(lang(s)), s.Codec, s.Index))
				continue
			}
			out = append(out, AudioOut{SrcIndex: s.Index, Mode: AudioCopy, Lang: lang(s), Layout: s.Layout, Channels: s.Channels, Codec: s.Codec})
			wantDefault = append(wantDefault, false)
		}
	}
	if len(out) > 0 {
		def := 0
		for i, w := range wantDefault {
			if w {
				def = i
				break
			}
		}
		out[def].Default = true
	}
	return out
}

// audioUnchanged reports whether the output audio is exactly the source audio.
func audioUnchanged(out []AudioOut, all []ffmpeg.Stream) bool {
	if len(out) != len(all) {
		return false
	}
	for i, a := range out {
		if a.Mode != AudioCopy || a.SrcIndex != all[i].Index {
			return false
		}
	}
	return true
}

// describeAudio is one line of the plan for an output audio track.
func describeAudio(a AudioOut) string {
	if a.Mode == AudioCopy {
		return fmt.Sprintf("audio: keep %s %d-channel %s", a.Lang, a.Channels, a.Codec)
	}
	how := "from the"
	if a.Channels == a.OutChannels {
		how = "re-encoded from the"
	}
	return fmt.Sprintf("audio: %s %s %s %d kbps, %s %d-channel %s track", a.Lang, a.OutLayout, outCodecLabel(a.OutCodec), a.BitrateK, how, a.Channels, a.Codec)
}
