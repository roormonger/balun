// Package pipeline turns a media file and a profile into a verified transcoded file:
// probe, plan, one ffmpeg run, verify. Publishing the result (moving it to its final
// place) is left to the caller, because that differs between job kinds.
package pipeline

import (
	"fmt"
	"sort"
	"strings"

	"holytranscode/internal/config"
	"holytranscode/internal/ffmpeg"
)

// Skip reasons.
const (
	SkipDolbyVision = "dolby_vision"
	SkipNoVideo     = "no_video"
	SkipHEVCSource  = "hevc_source"
	SkipNothingToDo = "nothing_to_do"
)

// Plan says what the output file will contain.
type Plan struct {
	Skip       bool       `json:"skip"`
	SkipReason string     `json:"skipReason,omitempty"`
	Video      VideoPlan  `json:"video"`
	Audio      []AudioOut `json:"audio"`
	Subs       []SubOut   `json:"subs"`
	Attach     []int      `json:"attach"` // source stream indexes of fonts to keep
	Notes      []string   `json:"notes,omitempty"`
}

// VideoPlan is what happens to the video stream.
type VideoPlan struct {
	SrcIndex int    `json:"srcIndex"`
	Encode   bool   `json:"encode"` // false means copy
	HDR      bool   `json:"hdr"`
	Profile  string `json:"profile"` // main | main10
	PixFmt   string `json:"pixFmt"`  // yuv420p | p010le
	QP       int    `json:"qp"`
	Preset   string `json:"preset"`
	// Filters on the picture (only when Encode is true).
	Deinterlace bool   `json:"deinterlace,omitempty"`
	Crop        string `json:"crop,omitempty"` // a crop filter, set after black bars are detected
	MaxHeight   int    `json:"maxHeight,omitempty"`
	// ToneMap converts HDR to SDR; SrcTransfer/SrcPrimaries/SrcMatrix describe the source.
	ToneMap      bool   `json:"toneMap,omitempty"`
	Tonemapper   string `json:"tonemapper,omitempty"`
	SrcTransfer  string `json:"srcTransfer,omitempty"`
	SrcPrimaries string `json:"srcPrimaries,omitempty"`
	SrcMatrix    string `json:"srcMatrix,omitempty"`
	// Colour tags carried over for HDR.
	ColorPrimaries string `json:"colorPrimaries,omitempty"`
	ColorTransfer  string `json:"colorTransfer,omitempty"`
	ColorSpace     string `json:"colorSpace,omitempty"`
}

// AudioOut is one audio stream of the output, in output order.
type AudioOut struct {
	SrcIndex int    `json:"srcIndex"`
	Mode     string `json:"mode"` // copy | stereo_aac
	Title    string `json:"title,omitempty"`
	Lang     string `json:"lang,omitempty"`
	Default  bool   `json:"default"`
	// Source details, for the downmix filter and the description.
	Layout   string `json:"layout,omitempty"`
	Channels int    `json:"channels"`
	Codec    string `json:"codec"`
}

// SubOut is one subtitle stream of the output.
type SubOut struct {
	SrcIndex int    `json:"srcIndex"`
	Convert  string `json:"convert,omitempty"` // "srt" when the source codec cannot go into mkv as is
	Default  bool   `json:"default"`
	Forced   bool   `json:"forced"`
	Lang     string `json:"lang,omitempty"`
}

func lang(s ffmpeg.Stream) string {
	if s.Lang == "" {
		return "und"
	}
	return s.Lang
}

func inList(l string, keep []string) bool {
	for _, k := range keep {
		if k == l {
			return true
		}
	}
	return false
}

// keepTracks selects the tracks whose language is wanted; when none match and the
// profile says so, every track is kept (so a foreign film is not left silent).
func keepTracks(all []ffmpeg.Stream, keep []string, keepAll bool) []ffmpeg.Stream {
	var out []ffmpeg.Stream
	for _, s := range all {
		if inList(lang(s), keep) {
			out = append(out, s)
		}
	}
	if len(out) == 0 && keepAll {
		return all
	}
	return out
}

func isCommentary(s ffmpeg.Stream) bool {
	return s.Comment || strings.Contains(strings.ToLower(s.Title), "commentary")
}

// imageSub reports whether a subtitle codec is made of pictures rather than text.
func imageSub(codec string) bool {
	switch codec {
	case "hdmv_pgs_subtitle", "dvd_subtitle", "dvb_subtitle", "xsub":
		return true
	}
	return false
}

func lossless(s ffmpeg.Stream) bool {
	switch s.Codec {
	case "truehd", "flac", "alac", "mlp":
		return true
	}
	if strings.HasPrefix(s.Codec, "pcm_") {
		return true
	}
	return s.Codec == "dts" && strings.Contains(strings.ToLower(s.Profile), "ma")
}

// stereoSource picks the best multichannel English track to downmix: most channels,
// then lossless over lossy, then the highest bitrate, preferring the default track.
// Tracks with no language tag count as English only when no tagged English track exists.
func stereoSource(kept []ffmpeg.Stream) (ffmpeg.Stream, bool) {
	pick := func(want string) []ffmpeg.Stream {
		var c []ffmpeg.Stream
		for _, s := range kept {
			if lang(s) == want && s.Channels > 2 {
				c = append(c, s)
			}
		}
		return c
	}
	c := pick("eng")
	if len(c) == 0 {
		c = pick("und")
	}
	if len(c) == 0 {
		return ffmpeg.Stream{}, false
	}
	sort.SliceStable(c, func(i, j int) bool {
		a, b := c[i], c[j]
		switch {
		case a.Channels != b.Channels:
			return a.Channels > b.Channels
		case lossless(a) != lossless(b):
			return lossless(a)
		case a.BitRate != b.BitRate:
			return a.BitRate > b.BitRate
		case a.Default != b.Default:
			return a.Default
		}
		return a.Index < b.Index
	})
	return c[0], true
}

func hasEnglishStereo(kept []ffmpeg.Stream) bool {
	for _, s := range kept {
		if lang(s) == "eng" && s.Channels == 2 {
			return true
		}
	}
	return false
}

// MakePlan decides what to do with a file. It never touches the disk.
func MakePlan(info *ffmpeg.Info, p config.Profile) Plan {
	var plan Plan
	skip := func(reason string) Plan {
		plan.Skip, plan.SkipReason = true, reason
		return plan
	}

	v := info.MainVideo()
	if v == nil {
		return skip(SkipNoVideo)
	}
	if v.DolbyVision && p.Video.DolbyVision == "skip" {
		return skip(SkipDolbyVision)
	}

	// Video.
	plan.Video = VideoPlan{SrcIndex: v.Index, Encode: true, QP: p.Video.QP, Preset: p.Video.Preset}
	if v.Codec == "hevc" {
		if p.Video.HEVCSource == "skip" {
			return skip(SkipHEVCSource)
		}
		plan.Video.Encode = false
		if limit := p.Video.HEVCReencodeAboveMbps; limit > 0 {
			rate := v.BitRate
			if rate == 0 {
				rate = info.BitRate
			}
			if float64(rate) > float64(limit)*1e6 {
				plan.Video.Encode = true
				plan.Notes = append(plan.Notes, fmt.Sprintf("HEVC source above %d Mbps is re-encoded", limit))
			}
		}
	}
	if p.Video.MaxHeight > 0 && v.Height > p.Video.MaxHeight {
		plan.Video.MaxHeight = p.Video.MaxHeight
		if !plan.Video.Encode {
			plan.Video.Encode = true
			plan.Notes = append(plan.Notes, fmt.Sprintf("HEVC source taller than %dp is re-encoded to shrink it", p.Video.MaxHeight))
		}
	}
	isHDR := v.HDR10() || v.ColorTransfer == "arib-std-b67"
	if isHDR && p.Video.HDRMode == "tonemap" {
		plan.Video.ToneMap, plan.Video.Tonemapper = true, p.Video.Tonemapper
		plan.Video.SrcTransfer = v.ColorTransfer
		plan.Video.SrcPrimaries = firstNonEmpty(v.ColorPrimaries, "bt2020")
		plan.Video.SrcMatrix = firstNonEmpty(v.ColorSpace, "bt2020nc")
		if !plan.Video.Encode {
			plan.Video.Encode = true
			plan.Notes = append(plan.Notes, "HDR source is re-encoded to be tone-mapped to SDR")
		}
	}
	if plan.Video.Encode && p.Video.Deinterlace && v.Interlaced {
		plan.Video.Deinterlace = true
	}
	if isHDR && !plan.Video.ToneMap {
		plan.Video.HDR = true
		plan.Video.Profile, plan.Video.PixFmt = "main10", "p010le"
		plan.Video.ColorPrimaries = firstNonEmpty(v.ColorPrimaries, "bt2020")
		plan.Video.ColorTransfer = firstNonEmpty(v.ColorTransfer, "smpte2084")
		plan.Video.ColorSpace = firstNonEmpty(v.ColorSpace, "bt2020nc")
	} else {
		plan.Video.Profile, plan.Video.PixFmt = "main", "yuv420p"
		if p.Video.TenBitSDR {
			plan.Video.Profile, plan.Video.PixFmt = "main10", "p010le"
		}
	}

	// Audio.
	allAudio := info.Audio()
	keptAudio := keepTracks(allAudio, p.Languages.Keep, p.Languages.KeepAllIfNoMatch)
	if p.Audio.DropCommentary {
		var main []ffmpeg.Stream
		for _, a := range keptAudio {
			if !isCommentary(a) {
				main = append(main, a)
			}
		}
		if len(main) > 0 && len(main) < len(keptAudio) {
			plan.Notes = append(plan.Notes, fmt.Sprintf("%d commentary track(s) dropped", len(keptAudio)-len(main)))
			keptAudio = main
		}
	}
	var out []AudioOut
	for _, a := range keptAudio {
		out = append(out, AudioOut{SrcIndex: a.Index, Mode: "copy", Lang: lang(a), Layout: a.Layout, Channels: a.Channels, Codec: a.Codec})
	}
	stereoAdded := false
	if p.Stereo.Enabled && !(p.Stereo.SkipIfEnglishExist && hasEnglishStereo(keptAudio)) {
		if src, ok := stereoSource(keptAudio); ok {
			st := AudioOut{SrcIndex: src.Index, Mode: "stereo_aac", Title: p.Stereo.Title, Lang: lang(src), Layout: src.Layout, Channels: src.Channels, Codec: src.Codec}
			if p.Stereo.PlaceFirst {
				out = append([]AudioOut{st}, out...)
			} else {
				out = append(out, st)
			}
			stereoAdded = true
		}
	}
	if len(out) > 0 {
		def := 0
		if stereoAdded && p.Stereo.MakeDefault {
			for i, a := range out {
				if a.Mode == "stereo_aac" {
					def = i
				}
			}
		}
		out[def].Default = true
	}
	plan.Audio = out

	// Subtitles.
	allSubs := info.Subtitles()
	var subs []SubOut
	keptSubs := keepTracks(allSubs, p.Languages.Keep, p.Languages.KeepAllIfNoMatch)
	if p.Subtitles.Mode == "none" {
		keptSubs = nil
	}
	for _, s := range keptSubs {
		if p.Subtitles.Mode == "text_only" && imageSub(s.Codec) {
			plan.Notes = append(plan.Notes, fmt.Sprintf("picture subtitle track %d (%s) dropped", s.Index, s.Codec))
			continue
		}
		switch s.Codec {
		case "eia_608", "cc_dec", "dvb_teletext", "bin_data":
			plan.Notes = append(plan.Notes, fmt.Sprintf("subtitle track %d (%s) cannot go into mkv and was dropped", s.Index, s.Codec))
			continue
		}
		so := SubOut{SrcIndex: s.Index, Forced: s.Forced, Lang: lang(s)}
		if s.Codec == "mov_text" {
			so.Convert = "srt"
		}
		subs = append(subs, so)
	}
	// The default flag survives only on the first English forced track.
	for i := range subs {
		if subs[i].Forced && subs[i].Lang == "eng" {
			subs[i].Default = true
			break
		}
	}
	plan.Subs = subs

	// Attachments: keep fonts (ASS subtitles need them), drop cover images.
	droppedAttach := 0
	for _, s := range info.Streams {
		if s.Type != "attachment" {
			continue
		}
		if strings.Contains(s.MimeType, "font") || s.Codec == "ttf" || s.Codec == "otf" {
			plan.Attach = append(plan.Attach, s.Index)
		} else {
			droppedAttach++
		}
	}

	// A copy that would change nothing is not worth doing.
	if !plan.Video.Encode && !stereoAdded && strings.Contains(info.Container, "matroska") &&
		len(plan.Audio) == len(allAudio) && len(plan.Subs) == len(allSubs) && droppedAttach == 0 {
		return skip(SkipNothingToDo)
	}
	return plan
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// Describe returns short human-readable lines about the plan, for the GUI.
func (p Plan) Describe() []string {
	if p.Skip {
		return []string{"skipped: " + SkipText(p.SkipReason)}
	}
	var out []string
	v := p.Video
	switch {
	case !v.Encode:
		out = append(out, "video: copied as it is (already HEVC)")
	case v.ToneMap:
		out = append(out, fmt.Sprintf("video: tone-map HDR to SDR (%s), encode to HEVC %s, QP %d, preset %s", v.Tonemapper, map[bool]string{true: "10-bit", false: "8-bit"}[v.PixFmt == "p010le"], v.QP, v.Preset))
	case v.HDR:
		out = append(out, fmt.Sprintf("video: encode to HEVC 10-bit HDR, QP %d, preset %s", v.QP, v.Preset))
	case v.PixFmt == "p010le":
		out = append(out, fmt.Sprintf("video: encode to HEVC 10-bit SDR, QP %d, preset %s", v.QP, v.Preset))
	default:
		out = append(out, fmt.Sprintf("video: encode to HEVC 8-bit SDR, QP %d, preset %s", v.QP, v.Preset))
	}
	var fx []string
	if v.Encode {
		if v.Deinterlace {
			fx = append(fx, "deinterlace")
		}
		if v.Crop != "" {
			fx = append(fx, "crop black bars ("+v.Crop+")")
		}
		if v.MaxHeight > 0 {
			fx = append(fx, fmt.Sprintf("limit to %dp", v.MaxHeight))
		}
	}
	if len(fx) > 0 {
		out = append(out, "video filters: "+strings.Join(fx, ", "))
	}
	for _, a := range p.Audio {
		switch a.Mode {
		case "stereo_aac":
			out = append(out, fmt.Sprintf("audio: new stereo AAC track from the %s %d-channel %s track", a.Lang, a.Channels, a.Codec))
		default:
			out = append(out, fmt.Sprintf("audio: keep %s %d-channel %s", a.Lang, a.Channels, a.Codec))
		}
	}
	if len(p.Subs) > 0 {
		langs := make([]string, len(p.Subs))
		for i, s := range p.Subs {
			langs[i] = s.Lang
		}
		out = append(out, fmt.Sprintf("subtitles: keep %d (%s)", len(p.Subs), strings.Join(langs, ", ")))
	}
	return append(out, p.Notes...)
}

// SkipText explains a skip reason in plain words.
func SkipText(reason string) string {
	switch reason {
	case SkipDolbyVision:
		return "Dolby Vision (left as it is)"
	case SkipNoVideo:
		return "no video stream"
	case SkipHEVCSource:
		return "already HEVC (the profile skips those)"
	case SkipNothingToDo:
		return "nothing to change (already HEVC in mkv with the wanted tracks)"
	}
	return reason
}
