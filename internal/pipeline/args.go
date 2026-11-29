package pipeline

import (
	"strconv"
	"strings"

	"balun/internal/config"
)

// Encoder names.
const (
	EncoderNVENC    = "nvenc"
	EncoderSoftware = "software" // libx265: for development machines without an NVIDIA GPU
)

// Options are the run-time choices that do not come from the profile.
type Options struct {
	// Encoder is nvenc (default) or software: software swaps every GPU encoder for its CPU
	// counterpart, so development machines without an NVIDIA card can still encode.
	Encoder  string
	HWDecode bool // try CUDA decoding first (GPU encoders only)
}

// softwareStandIn is the CPU encoder that replaces a GPU one on a development machine.
var softwareStandIn = map[string]string{"hevc_nvenc": "libx265", "h264_nvenc": "libx264", "av1_nvenc": "libsvtav1"}

// effectiveEncoder is the ffmpeg encoder that really runs for a profile; standIn says it
// is the development substitute for a GPU encoder.
func effectiveEncoder(p config.Profile, opt Options) (id string, standIn bool) {
	id = p.Video.Encoder
	if opt.Encoder == EncoderSoftware {
		if sw, ok := softwareStandIn[id]; ok {
			return sw, true
		}
	}
	return id, false
}

// useCUDA says whether CUDA decoding is tried: only when a GPU encoder is the one running.
func useCUDA(p config.Profile, opt Options) bool {
	if !opt.HWDecode {
		return false
	}
	enc, ok := config.EncoderByID(p.Video.Encoder)
	_, standIn := effectiveEncoder(p, opt)
	return ok && enc.Hardware && !standIn
}

// stereoFold returns the filter that folds a surround layout down to stereo with the
// dialogue (centre) channel lifted, or "" when the layout is unknown. UNVERIFIED: tune by ear.
func stereoFold(layout string) string {
	l := strings.ToLower(layout)
	switch {
	case strings.HasPrefix(l, "5.1(side)"):
		return "pan=stereo|FL=0.5*FC+0.707*FL+0.707*SL+0.5*LFE|FR=0.5*FC+0.707*FR+0.707*SR+0.5*LFE"
	case strings.HasPrefix(l, "5.1"):
		return "pan=stereo|FL=0.5*FC+0.707*FL+0.707*BL+0.5*LFE|FR=0.5*FC+0.707*FR+0.707*BR+0.5*LFE"
	case strings.HasPrefix(l, "7.1"):
		return "pan=stereo|FL=0.5*FC+0.707*FL+0.5*BL+0.5*SL+0.5*LFE|FR=0.5*FC+0.707*FR+0.5*BR+0.5*SR+0.5*LFE"
	}
	return ""
}

// audioFilter returns the -filter:a chain for an encoded audio track: bring the source to
// the wanted layout (folding down when it has more channels), then optionally even out
// the loudness. aformat also turns variants like 5.1(side) into the plain layout every
// encoder accepts.
func audioFilter(au AudioOut) string {
	// loudnorm resamples to 192 kHz internally, so bring it back down afterwards.
	const loud = "loudnorm=I=-16:LRA=11:TP=-1.5,aresample=48000"
	var f []string
	boost := false
	if au.OutLayout == "stereo" && au.Channels > 2 && au.Downmix == "dialogue_boost" {
		if fold := stereoFold(au.Layout); fold != "" {
			f = append(f, fold)
			boost = true
		}
	}
	if !boost {
		f = append(f, "aformat=channel_layouts="+au.OutLayout)
	}
	switch {
	case au.Normalize:
		f = append(f, loud)
	case boost:
		f = append(f, "dynaudnorm=f=150:g=15")
	}
	return strings.Join(f, ",")
}

// audioEncoder is ffmpeg's name for an output codec.
func audioEncoder(codec string) string {
	if codec == "opus" {
		return "libopus"
	}
	return codec
}

// BuildArgs returns the ffmpeg arguments that write plan's output file. Streams are
// mapped by their absolute source index; per-output-stream options use the output's own
// type-relative index (a:0, s:1, ...), which follows the order of plan.Audio / plan.Subs.
func BuildArgs(src, dst string, plan Plan, p config.Profile, opt Options) []string {
	a := []string{"-hide_banner", "-nostdin", "-y", "-v", "error", "-progress", "pipe:1", "-stats_period", "1"}
	if plan.Video.Encode && useCUDA(p, opt) {
		a = append(a, "-hwaccel", "cuda")
	}
	if p.Tidy.FixTimestamps {
		a = append(a, "-fflags", "+genpts")
	}
	a = append(a, "-i", src)
	for _, x := range plan.ExtSubs {
		a = append(a, "-i", x.Path)
	}

	m := func(idx int) { a = append(a, "-map", "0:"+strconv.Itoa(idx)) }
	m(plan.Video.SrcIndex)
	for _, au := range plan.Audio {
		m(au.SrcIndex)
	}
	for _, s := range plan.Subs {
		m(s.SrcIndex)
	}
	for i := range plan.ExtSubs {
		a = append(a, "-map", strconv.Itoa(i+1)+":0") // each external file is its own input
	}
	for _, t := range plan.Attach {
		m(t)
	}
	chapters := "0"
	if p.Tidy.DropChapters {
		chapters = "-1"
	}
	a = append(a, "-map_chapters", chapters, "-map_metadata", "0")

	// Video.
	v := plan.Video
	switch {
	case !v.Encode:
		a = append(a, "-c:v", "copy")
	default:
		if vf := videoFilters(v); vf != "" {
			a = append(a, "-vf", vf)
		}
		a = append(a, videoEncoderArgs(v, p.Video, opt)...)
	}
	if v.Container == "mp4" {
		a = append(a, "-movflags", "+faststart")
		if v.Codec == config.CodecHEVC {
			a = append(a, "-tag:v", "hvc1") // the tag Apple players need
		}
	}
	if v.Encode && v.HDR {
		a = append(a, "-color_primaries", v.ColorPrimaries, "-color_trc", v.ColorTransfer, "-colorspace", v.ColorSpace)
	}
	if v.Encode && v.ToneMap {
		a = append(a, "-color_primaries", "bt709", "-color_trc", "bt709", "-colorspace", "bt709")
	}

	// Audio.
	for i, au := range plan.Audio {
		idx := strconv.Itoa(i)
		if au.Mode == AudioEncode {
			a = append(a, "-c:a:"+idx, audioEncoder(au.OutCodec), "-b:a:"+idx, strconv.Itoa(au.BitrateK)+"k",
				"-filter:a:"+idx, audioFilter(au))
			if au.Title != "" {
				a = append(a, "-metadata:s:a:"+idx, "title="+au.Title)
			}
			a = append(a, "-metadata:s:a:"+idx, "language="+au.Lang)
		} else {
			a = append(a, "-c:a:"+idx, "copy")
		}
		if au.Default {
			a = append(a, "-disposition:a:"+idx, "default")
		} else {
			a = append(a, "-disposition:a:"+idx, "0")
		}
	}

	// Subtitles and attachments.
	for i, s := range plan.Subs {
		idx := strconv.Itoa(i)
		if s.Convert != "" {
			a = append(a, "-c:s:"+idx, s.Convert)
		} else {
			a = append(a, "-c:s:"+idx, "copy")
		}
		disp := "0"
		switch {
		case s.Default && s.Forced:
			disp = "default+forced"
		case s.Default:
			disp = "default"
		case s.Forced:
			disp = "forced"
		}
		a = append(a, "-disposition:s:"+idx, disp)
	}
	for k, x := range plan.ExtSubs {
		idx := strconv.Itoa(len(plan.Subs) + k)
		a = append(a, "-c:s:"+idx, x.Convert, "-metadata:s:s:"+idx, "language="+x.Lang)
		if x.Title != "" {
			a = append(a, "-metadata:s:s:"+idx, "title="+x.Title)
		}
		disp := "0"
		if x.Forced {
			disp = "forced"
		}
		a = append(a, "-disposition:s:"+idx, disp)
	}
	if len(plan.Attach) > 0 {
		a = append(a, "-c:t", "copy")
	}
	return append(a, dst)
}

// videoEncoderArgs are the options of the video encoder: its name, then the settings of
// the profile that this encoder understands. Pixel formats are named the NVENC way in the
// plan (p010le) and translated for the CPU encoders.
func videoEncoderArgs(v VideoPlan, pv config.Video, opt Options) []string {
	p := config.Profile{Video: pv}
	id, standIn := effectiveEncoder(p, opt)
	a := []string{"-c:v", id}
	pix := v.PixFmt
	if !strings.HasSuffix(id, "_nvenc") {
		pix = pixFmtSoftware(pix)
	}
	profile := func() {
		if v.Profile != "" {
			a = append(a, "-profile:v", v.Profile)
		}
	}
	bitrate := strconv.Itoa(pv.BitrateK) + "k"
	switch id {
	case "hevc_nvenc", "h264_nvenc", "av1_nvenc":
		a = append(a, "-preset", pv.Preset)
		switch pv.RateControl {
		case config.RateQP:
			a = append(a, "-rc", "constqp", "-qp", strconv.Itoa(pv.Quality))
		case config.RateCQ:
			a = append(a, "-rc", "vbr", "-cq", strconv.Itoa(pv.Quality), "-b:v", "0")
		default:
			a = append(a, "-rc", "vbr", "-b:v", bitrate, "-maxrate", strconv.Itoa(pv.BitrateK*3/2)+"k", "-bufsize", strconv.Itoa(pv.BitrateK*2)+"k")
		}
		if pv.AQ {
			a = append(a, "-spatial-aq", "1", "-temporal-aq", "1")
		}
		profile()
	case "libx265", "libx264":
		preset, crf := pv.Preset, strconv.Itoa(pv.Quality)
		if standIn {
			preset, crf = "ultrafast", "30"
		}
		a = append(a, "-preset", preset)
		if pv.Tune != "" && !standIn {
			a = append(a, "-tune", pv.Tune)
		}
		if pv.RateControl == config.RateBitrate && !standIn {
			a = append(a, "-b:v", bitrate)
		} else {
			a = append(a, "-crf", crf)
		}
		profile()
		if id == "libx265" {
			a = append(a, "-x265-params", "log-level=error")
		}
	case "libsvtav1":
		preset, crf := pv.Preset, strconv.Itoa(pv.Quality)
		if standIn {
			preset, crf = "12", "35"
		}
		a = append(a, "-preset", preset)
		if pv.RateControl == config.RateBitrate && !standIn {
			a = append(a, "-b:v", bitrate)
		} else {
			a = append(a, "-crf", crf)
		}
	}
	return append(a, "-pix_fmt", pix)
}

// videoFilters returns the -vf chain for an encoded video: deinterlace first, then crop
// the bars, then shrink (never enlarging).
func videoFilters(v VideoPlan) string {
	var f []string
	if v.Deinterlace {
		f = append(f, "yadif=mode=0:deint=interlaced")
	}
	if v.Crop != "" {
		f = append(f, v.Crop)
	}
	if v.MaxHeight > 0 {
		f = append(f, "scale=-2:'min(ih,"+strconv.Itoa(v.MaxHeight)+")'")
	}
	if v.ToneMap {
		f = append(f, toneMapFilter(v))
	}
	return strings.Join(f, ",")
}

// toneMapFilter converts HDR (PQ or HLG, BT.2020) to SDR BT.709 in linear light, which
// needs ffmpeg's zscale (libzimg) and tonemap filters. It runs last so crop and scale
// have already shrunk the picture.
func toneMapFilter(v VideoPlan) string {
	tin := v.SrcTransfer
	if tin == "" {
		tin = "smpte2084"
	}
	out := "yuv420p"
	if v.PixFmt == "p010le" {
		out = "yuv420p10le"
	}
	// setparams makes sure zscale knows the source colours even when the file's tags are partial.
	return "setparams=color_primaries=" + v.SrcPrimaries + ":color_trc=" + tin + ":colorspace=" + v.SrcMatrix + "," +
		"zscale=t=linear:npl=100,format=gbrpf32le,zscale=p=bt709,tonemap=tonemap=" + v.Tonemapper + ":desat=0," +
		"zscale=t=bt709:m=bt709:r=tv,format=" + out
}

// pixFmtSoftware maps the NVENC pixel format name to the one libx265 takes.
func pixFmtSoftware(pf string) string {
	if pf == "p010le" {
		return "yuv420p10le"
	}
	return pf
}
