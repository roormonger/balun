package pipeline

import (
	"path/filepath"
	"regexp"
	"strings"

	"balun/internal/config"
)

var (
	// The tokens a release name uses for each video codec.
	x265Re     = regexp.MustCompile(`(?i)\bx265\b`)
	h265Re     = regexp.MustCompile(`(?i)\b(h\.?265|hevc)\b`)
	x264Re     = regexp.MustCompile(`(?i)\bx264\b`)
	h264Re     = regexp.MustCompile(`(?i)\b(h\.?264|avc)\b`)
	hevcNameRe = regexp.MustCompile(`(?i)\b(x265|h\.?265|hevc)\b`)
	h264NameRe = regexp.MustCompile(`(?i)\b(x264|h\.?264|avc)\b`)
	av1NameRe  = regexp.MustCompile(`(?i)\bav1\b`)
	otherRe    = regexp.MustCompile(`(?i)\b(xvid|divx|mpeg-?2)\b`)
	groupRe    = regexp.MustCompile(`-[A-Za-z0-9]+$`)
)

// OutputName returns the output file name for a source file: the video codec token in the
// name becomes the one of the output, or is added before the release group tag, and the
// extension becomes the profile's container. Release names say x265 and x264 only for the CPU
// encoders (the x265 and x264 libraries); a GPU encode is called H.265 or H.264. AV1 is AV1.
func OutputName(srcPath string, v config.Video) string {
	enc, _ := config.EncoderByID(v.Encoder)
	token, own := "x265", hevcNameRe
	others := []*regexp.Regexp{h264NameRe, av1NameRe, otherRe}
	switch enc.Codec {
	case config.CodecH264:
		token, own, others = "x264", h264NameRe, []*regexp.Regexp{hevcNameRe, av1NameRe, otherRe}
		if enc.Hardware {
			token, own, others = "H.264", h264Re, []*regexp.Regexp{x264Re, hevcNameRe, av1NameRe, otherRe}
		}
	case config.CodecAV1:
		token, own, others = "AV1", av1NameRe, []*regexp.Regexp{hevcNameRe, h264NameRe, otherRe}
	default:
		if enc.Hardware {
			token, own, others = "H.265", h265Re, []*regexp.Regexp{x265Re, h264NameRe, av1NameRe, otherRe}
		}
	}
	base := filepath.Base(srcPath)
	name := strings.TrimSuffix(base, filepath.Ext(base))
	replaced := false
	for _, re := range others {
		if re.MatchString(name) {
			name = re.ReplaceAllString(name, token)
			replaced = true
			break
		}
	}
	switch {
	case replaced || own.MatchString(name):
		// the name now says (or already said) the right codec
	case groupRe.MatchString(name):
		loc := groupRe.FindStringIndex(name)
		name = name[:loc[0]] + "." + token + name[loc[0]:]
	default:
		name += "." + token
	}
	ext := ".mkv"
	if v.Container == "mp4" {
		ext = ".mp4"
	}
	return name + ext
}
