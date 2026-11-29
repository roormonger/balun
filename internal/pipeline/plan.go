// Package pipeline turns a media file and a profile into a verified transcoded file:
// probe, plan, one ffmpeg run, verify. Publishing the result (moving it to its final
// place) is left to the caller, because that differs between job kinds.
package pipeline

import (
	"fmt"
	"strings"

	"balun/internal/config"
	"balun/internal/ffmpeg"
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
	// External subtitle files: ExtSubs are embedded in the result (after Subs), ExtKeep are copied
	// beside it.
	ExtSubs []ExtSubOut   `json:"extSubs,omitempty"`
	ExtKeep []ExternalSub `json:"extKeep,omitempty"`
	Attach  []int         `json:"attach"` // source stream indexes of fonts to keep
	Notes   []string      `json:"notes,omitempty"`
}

// VideoPlan is what happens to the video stream.
type VideoPlan struct {
	SrcIndex int    `json:"srcIndex"`
	Encode   bool   `json:"encode"` // false means copy
	HDR      bool   `json:"hdr"`
	Profile  string `json:"profile"` // main | main10 | high (empty for AV1)
	PixFmt   string `json:"pixFmt"`  // yuv420p | p010le (10-bit, whichever encoder)
	// Codec is what the output video is: hevc | h264 | av1. Container is mkv | mp4.
	Codec     string `json:"codec"`
	Container string `json:"container"`
	// Rate is a short text of the encoder settings, for the plan lines.
	Rate string `json:"rate,omitempty"`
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
	Mode     string `json:"mode"` // copy | encode
	Title    string `json:"title,omitempty"`
	Lang     string `json:"lang,omitempty"`
	Default  bool   `json:"default"`
	// Source details, for the downmix filter and the description.
	Layout   string `json:"layout,omitempty"`
	Channels int    `json:"channels"`
	Codec    string `json:"codec"`
	// What an encoded track becomes.
	OutLayout   string `json:"outLayout,omitempty"` // 7.1 | 5.1 | stereo | mono
	OutChannels int    `json:"outChannels,omitempty"`
	OutCodec    string `json:"outCodec,omitempty"` // aac | ac3 | eac3 | opus
	BitrateK    int    `json:"bitrateK,omitempty"`
	Downmix     string `json:"downmix,omitempty"`
	Normalize   bool   `json:"normalize,omitempty"`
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

// MakePlan decides what to do with a file. It never touches the disk.
func MakePlan(info *ffmpeg.Info, p config.Profile) Plan { return MakePlanWith(info, p, nil) }

// MakePlanWith is MakePlan for a file that has these external subtitle files.
func MakePlanWith(info *ffmpeg.Info, p config.Profile, ext []ExternalSub) Plan {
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
	enc, _ := config.EncoderByID(p.Video.Encoder)
	mp4 := p.Video.Container == "mp4"
	plan.Video = VideoPlan{SrcIndex: v.Index, Encode: true, Codec: enc.Codec, Container: p.Video.Container, Rate: rateText(p.Video, enc)}
	if v.Codec == enc.Codec {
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
				plan.Notes = append(plan.Notes, fmt.Sprintf("%s source above %d Mbps is re-encoded", codecLabel(enc.Codec), limit))
			}
		}
	}
	if p.Video.MaxHeight > 0 && v.Height > p.Video.MaxHeight {
		plan.Video.MaxHeight = p.Video.MaxHeight
		if !plan.Video.Encode {
			plan.Video.Encode = true
			plan.Notes = append(plan.Notes, fmt.Sprintf("%s source taller than %dp is re-encoded to shrink it", codecLabel(enc.Codec), p.Video.MaxHeight))
		}
	}
	isHDR := v.HDR10() || v.ColorTransfer == "arib-std-b67"
	if isHDR && p.Video.HDRMode != "tonemap" && !enc.TenBit {
		plan.Notes = append(plan.Notes, fmt.Sprintf("%s output is 8-bit, so the HDR picture is tone-mapped to SDR", codecLabel(enc.Codec)))
	}
	if isHDR && (p.Video.HDRMode == "tonemap" || !enc.TenBit) {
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
		plan.Video.Profile, plan.Video.PixFmt = profileFor(enc.Codec, true), "p010le"
		plan.Video.ColorPrimaries = firstNonEmpty(v.ColorPrimaries, "bt2020")
		plan.Video.ColorTransfer = firstNonEmpty(v.ColorTransfer, "smpte2084")
		plan.Video.ColorSpace = firstNonEmpty(v.ColorSpace, "bt2020nc")
	} else {
		plan.Video.Profile, plan.Video.PixFmt = profileFor(enc.Codec, false), "yuv420p"
		if p.Video.TenBitSDR && enc.TenBit {
			plan.Video.Profile, plan.Video.PixFmt = profileFor(enc.Codec, true), "p010le"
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
	plan.Audio = planAudio(keptAudio, p, &plan.Notes)

	// Subtitles.
	allSubs := info.Subtitles()
	var subs []SubOut
	keptSubs := keepTracks(allSubs, p.Languages.Keep, p.Languages.KeepAllIfNoMatch)
	if p.Subtitles.Mode == "none" {
		keptSubs = nil
	}
	for _, s := range keptSubs {
		if (p.Subtitles.Mode == "text_only" || mp4) && imageSub(s.Codec) {
			plan.Notes = append(plan.Notes, fmt.Sprintf("picture subtitle track %d (%s) dropped%s", s.Index, s.Codec, map[bool]string{true: " (mp4 holds text subtitles only)", false: ""}[mp4]))
			continue
		}
		switch s.Codec {
		case "eia_608", "cc_dec", "dvb_teletext", "bin_data":
			plan.Notes = append(plan.Notes, fmt.Sprintf("subtitle track %d (%s) cannot go into %s and was dropped", s.Index, s.Codec, p.Video.Container))
			continue
		}
		so := SubOut{SrcIndex: s.Index, Forced: s.Forced, Lang: lang(s)}
		switch {
		case mp4 && s.Codec != "mov_text":
			so.Convert = "mov_text"
		case !mp4 && s.Codec == "mov_text":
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
	plan.ExtSubs, plan.ExtKeep = pickExternal(ext, p, mp4, subs, &plan.Notes)

	// Attachments: keep fonts (ASS subtitles need them), drop cover images.
	droppedAttach := 0
	for _, s := range info.Streams {
		if s.Type != "attachment" {
			continue
		}
		if mp4 {
			droppedAttach++
			continue
		}
		if strings.Contains(s.MimeType, "font") || s.Codec == "ttf" || s.Codec == "otf" {
			plan.Attach = append(plan.Attach, s.Index)
		} else {
			droppedAttach++
		}
	}

	// A copy that would change nothing is not worth doing.
	if !plan.Video.Encode && audioUnchanged(plan.Audio, allAudio) && containerIs(info.Container, p.Video.Container) && len(plan.Subs) == len(allSubs) && !subsConverted(plan.Subs) && droppedAttach == 0 && len(plan.ExtSubs) == 0 && len(plan.ExtKeep) == 0 {
		return skip(SkipNothingToDo)
	}
	return plan
}

// containerIs reports whether ffprobe's format name is the wanted container.
func containerIs(format, want string) bool {
	if want == "mp4" {
		return strings.Contains(format, "mp4")
	}
	return strings.Contains(format, "matroska")
}

func subsConverted(subs []SubOut) bool {
	for _, s := range subs {
		if s.Convert != "" {
			return true
		}
	}
	return false
}

// codecLabel is how a video codec is named in plan lines.
func codecLabel(codec string) string {
	switch codec {
	case config.CodecH264:
		return "H.264"
	case config.CodecAV1:
		return "AV1"
	}
	return "HEVC"
}

// profileFor is the -profile:v value for a codec: none for AV1 (the encoder works it out).
func profileFor(codec string, tenBit bool) string {
	switch codec {
	case config.CodecH264:
		return "high"
	case config.CodecAV1:
		return ""
	}
	if tenBit {
		return "main10"
	}
	return "main"
}

// rateText summarises the quality settings for the plan lines.
func rateText(v config.Video, enc config.Encoder) string {
	switch v.RateControl {
	case config.RateBitrate:
		return fmt.Sprintf("%d kbps, preset %s", v.BitrateK, v.Preset)
	case config.RateQP:
		return fmt.Sprintf("QP %d, preset %s", v.Quality, v.Preset)
	case config.RateCQ:
		return fmt.Sprintf("CQ %d, preset %s", v.Quality, v.Preset)
	}
	return fmt.Sprintf("CRF %d, preset %s", v.Quality, v.Preset)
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
	depth := map[bool]string{true: "10-bit", false: "8-bit"}[v.PixFmt == "p010le"]
	label := codecLabel(v.Codec)
	switch {
	case !v.Encode:
		out = append(out, fmt.Sprintf("video: copied as it is (already %s)", label))
	case v.ToneMap:
		out = append(out, fmt.Sprintf("video: tone-map HDR to SDR (%s), encode to %s %s, %s", v.Tonemapper, label, depth, v.Rate))
	case v.HDR:
		out = append(out, fmt.Sprintf("video: encode to %s 10-bit HDR, %s", label, v.Rate))
	default:
		out = append(out, fmt.Sprintf("video: encode to %s %s SDR, %s", label, depth, v.Rate))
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
		out = append(out, describeAudio(a))
	}
	if len(p.Subs) > 0 {
		langs := make([]string, len(p.Subs))
		for i, s := range p.Subs {
			langs[i] = s.Lang
		}
		out = append(out, fmt.Sprintf("subtitles: keep %d (%s)", len(p.Subs), strings.Join(langs, ", ")))
	}
	if n := len(p.ExtSubs); n > 0 {
		langs := make([]string, n)
		for i, s := range p.ExtSubs {
			langs[i] = s.Lang
		}
		out = append(out, fmt.Sprintf("external subtitles: embed %d (%s)", n, strings.Join(langs, ", ")))
	}
	if n := len(p.ExtKeep); n > 0 {
		out = append(out, fmt.Sprintf("external subtitles: keep %d as files beside the result", n))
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
		return "already in the wanted video codec (the profile skips those)"
	case SkipNothingToDo:
		return "nothing to change (already the wanted codec and container, with the wanted tracks)"
	}
	return reason
}

// trackName is how a track is called in the log: its title, else its language.
func trackName(title, lang string) string {
	if strings.TrimSpace(title) != "" {
		return title
	}
	if lang == "" {
		return "und"
	}
	return lang
}

// Steps lists, in plain words and in the order ffmpeg does them, what is about to happen to each
// track: what is removed, what is encoded and what is copied. It is for the job log.
func (p Plan) Steps(info *ffmpeg.Info) []string {
	var out []string
	usedAudio, usedSub := map[int]bool{}, map[int]bool{}
	for _, a := range p.Audio {
		usedAudio[a.SrcIndex] = true
	}
	for _, s := range p.Subs {
		usedSub[s.SrcIndex] = true
	}

	var dropped []string
	for _, a := range info.Audio() {
		if !usedAudio[a.Index] {
			dropped = append(dropped, fmt.Sprintf("%s %d-channel %s", trackName(a.Title, a.Lang), a.Channels, a.Codec))
		}
	}
	if len(dropped) > 0 {
		out = append(out, fmt.Sprintf("removing %d audio track(s): %s", len(dropped), strings.Join(dropped, "; ")))
	}
	count, order := map[string]int{}, []string{}
	total := 0
	for _, s := range info.Subtitles() {
		if usedSub[s.Index] {
			continue
		}
		l := lang(s)
		if count[l] == 0 {
			order = append(order, l)
		}
		count[l]++
		total++
	}
	if total > 0 {
		parts := make([]string, len(order))
		for i, l := range order {
			parts[i] = fmt.Sprintf("%s ×%d", l, count[l])
		}
		out = append(out, fmt.Sprintf("removing %d subtitle track(s): %s", total, strings.Join(parts, ", ")))
	}

	v := p.Video
	if v.Encode {
		src := ""
		if mv := info.MainVideo(); mv != nil {
			src = fmt.Sprintf("%s %dx%d → ", mv.Codec, mv.Width, mv.Height)
		}
		out = append(out, "encoding video: "+src+codecLabel(v.Codec)+", "+v.Rate)
	} else {
		out = append(out, "copying video as it is")
	}
	for _, a := range p.Audio {
		name := trackName(a.Title, a.Lang)
		if a.Mode == AudioCopy {
			out = append(out, fmt.Sprintf("copying audio: %s, %d-channel %s", name, a.Channels, a.Codec))
		} else {
			out = append(out, fmt.Sprintf("encoding audio: %s, %s %s %d kbps (from %d-channel %s)", name, a.OutLayout, outCodecLabel(a.OutCodec), a.BitrateK, a.Channels, a.Codec))
		}
	}
	for _, s := range p.Subs {
		how := "copying"
		if s.Convert != "" {
			how = "converting to " + s.Convert + ":"
		}
		out = append(out, fmt.Sprintf("%s subtitles: %s", how, lang(ffmpeg.Stream{Lang: s.Lang})))
	}
	for _, s := range p.ExtSubs {
		out = append(out, fmt.Sprintf("embedding external subtitles: %s", s.Lang))
	}
	if n := len(p.ExtKeep); n > 0 {
		out = append(out, fmt.Sprintf("copying %d external subtitle file(s) beside the result", n))
	}
	if len(p.Attach) > 0 {
		out = append(out, fmt.Sprintf("copying %d font attachment(s)", len(p.Attach)))
	}
	return out
}

// Removed counts the audio and subtitle tracks of the source that the result leaves out.
func (p Plan) Removed(info *ffmpeg.Info) (audio, subs int) {
	used := map[int]bool{}
	for _, a := range p.Audio {
		used[a.SrcIndex] = true
	}
	audio = len(info.Audio()) - len(used)
	subs = len(info.Subtitles()) - len(p.Subs)
	if audio < 0 {
		audio = 0
	}
	if subs < 0 {
		subs = 0
	}
	return audio, subs
}

func plural(n int, one, many string) string {
	if n == 1 {
		return fmt.Sprintf("%d %s", n, one)
	}
	return fmt.Sprintf("%d %s", n, many)
}

// ShortSteps is Steps in a few words each, for the line under a job's progress bar. ffmpeg does
// all of it in one pass, so these are what that pass is doing, not a sequence.
func (p Plan) ShortSteps(info *ffmpeg.Info) []string {
	var out []string
	audio, subs := p.Removed(info)
	if audio > 0 {
		out = append(out, "Removing "+plural(audio, "audio track", "audio tracks"))
	}
	if subs > 0 {
		out = append(out, "Removing "+plural(subs, "subtitle track", "subtitle tracks"))
	}
	if p.Video.Encode {
		out = append(out, "Encoding video to "+codecLabel(p.Video.Codec))
	} else {
		out = append(out, "Copying video")
	}
	for _, a := range p.Audio {
		name := trackName(a.Title, a.Lang)
		if a.Mode == AudioCopy {
			out = append(out, fmt.Sprintf("Copying audio: %s, %d-channel %s", name, a.Channels, a.Codec))
		} else {
			out = append(out, fmt.Sprintf("Encoding audio: %s", name))
		}
	}
	if n := len(p.ExtSubs); n > 0 {
		out = append(out, "Embedding "+plural(n, "external subtitle file", "external subtitle files"))
	}
	if n := len(p.ExtKeep); n > 0 {
		out = append(out, "Copying "+plural(n, "external subtitle file", "external subtitle files"))
	}
	convert := 0
	for _, s := range p.Subs {
		if s.Convert != "" {
			convert++
		}
	}
	if n := len(p.Subs) - convert; n > 0 {
		out = append(out, "Copying "+plural(n, "subtitle track", "subtitle tracks"))
	}
	if convert > 0 {
		out = append(out, "Converting "+plural(convert, "subtitle track", "subtitle tracks"))
	}
	return out
}
