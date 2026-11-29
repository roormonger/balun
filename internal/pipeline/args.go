package pipeline

import (
	"strconv"
	"strings"

	"holytranscode/internal/config"
)

// Encoder names.
const (
	EncoderNVENC    = "nvenc"
	EncoderSoftware = "software" // libx265: for development machines without an NVIDIA GPU
)

// Options are the run-time choices that do not come from the profile.
type Options struct {
	Encoder  string // nvenc (default) | software
	HWDecode bool   // try CUDA decoding first (nvenc only)
}

// downmixFilter returns the audio filter that folds a multichannel layout down to stereo
// with the dialogue (centre) channel lifted, or "" when the layout is unknown and the
// plain `-ac 2` downmix should be used. UNVERIFIED: tune by ear.
func downmixFilter(layout, mode string, normalize bool) string {
	// loudnorm resamples to 192 kHz internally, so bring it back down afterwards.
	const loud = ",loudnorm=I=-16:LRA=11:TP=-1.5,aresample=48000"
	if mode != "dialogue_boost" {
		if normalize {
			return "aformat=channel_layouts=stereo" + loud
		}
		return ""
	}
	norm := ",dynaudnorm=f=150:g=15"
	if normalize {
		norm = loud
	}
	l := strings.ToLower(layout)
	switch {
	case strings.HasPrefix(l, "5.1(side)"):
		return "pan=stereo|FL=0.5*FC+0.707*FL+0.707*SL+0.5*LFE|FR=0.5*FC+0.707*FR+0.707*SR+0.5*LFE" + norm
	case strings.HasPrefix(l, "5.1"):
		return "pan=stereo|FL=0.5*FC+0.707*FL+0.707*BL+0.5*LFE|FR=0.5*FC+0.707*FR+0.707*BR+0.5*LFE" + norm
	case strings.HasPrefix(l, "7.1"):
		return "pan=stereo|FL=0.5*FC+0.707*FL+0.5*BL+0.5*SL+0.5*LFE|FR=0.5*FC+0.707*FR+0.5*BR+0.5*SR+0.5*LFE" + norm
	}
	return ""
}

// BuildArgs returns the ffmpeg arguments that write plan's output file. Streams are
// mapped by their absolute source index; per-output-stream options use the output's own
// type-relative index (a:0, s:1, ...), which follows the order of plan.Audio / plan.Subs.
func BuildArgs(src, dst string, plan Plan, p config.Profile, opt Options) []string {
	a := []string{"-hide_banner", "-nostdin", "-y", "-v", "error", "-progress", "pipe:1", "-stats_period", "1"}
	hw := opt.HWDecode && opt.Encoder != EncoderSoftware && plan.Video.Encode
	if hw {
		a = append(a, "-hwaccel", "cuda")
	}
	if p.Tidy.FixTimestamps {
		a = append(a, "-fflags", "+genpts")
	}
	a = append(a, "-i", src)

	m := func(idx int) { a = append(a, "-map", "0:"+strconv.Itoa(idx)) }
	m(plan.Video.SrcIndex)
	for _, au := range plan.Audio {
		m(au.SrcIndex)
	}
	for _, s := range plan.Subs {
		m(s.SrcIndex)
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
	case opt.Encoder == EncoderSoftware:
		if vf := videoFilters(v); vf != "" {
			a = append(a, "-vf", vf)
		}
		a = append(a, "-c:v", "libx265", "-preset", "ultrafast", "-crf", "30", "-pix_fmt", pixFmtSoftware(v.PixFmt),
			"-x265-params", "log-level=error")
	default:
		if vf := videoFilters(v); vf != "" {
			a = append(a, "-vf", vf)
		}
		a = append(a, "-c:v", "hevc_nvenc", "-preset", v.Preset, "-rc", "constqp", "-qp", strconv.Itoa(v.QP),
			"-profile:v", v.Profile, "-pix_fmt", v.PixFmt)
	}
	if v.Encode && v.HDR {
		a = append(a, "-color_primaries", v.ColorPrimaries, "-color_trc", v.ColorTransfer, "-colorspace", v.ColorSpace)
	}

	// Audio.
	for i, au := range plan.Audio {
		idx := strconv.Itoa(i)
		if au.Mode == "stereo_aac" {
			a = append(a, "-c:a:"+idx, "aac", "-b:a:"+idx, strconv.Itoa(p.Stereo.BitrateK)+"k")
			if f := downmixFilter(au.Layout, p.Stereo.Downmix, p.Stereo.Normalize); f != "" {
				a = append(a, "-filter:a:"+idx, f)
			} else {
				a = append(a, "-ac:a:"+idx, "2")
			}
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
	if len(plan.Attach) > 0 {
		a = append(a, "-c:t", "copy")
	}
	return append(a, dst)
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
	return strings.Join(f, ",")
}

// pixFmtSoftware maps the NVENC pixel format name to the one libx265 takes.
func pixFmtSoftware(pf string) string {
	if pf == "p010le" {
		return "yuv420p10le"
	}
	return pf
}
