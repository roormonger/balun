package pipeline

import (
	"strings"
	"testing"

	"holytranscode/internal/config"

	"holytranscode/internal/ffmpeg"
)

func TestVideoOptionsInPlanAndArgs(t *testing.T) {
	big := ffmpeg.Stream{Type: "video", Codec: "h264", Width: 3840, Height: 2160, PixFmt: "yuv420p", Interlaced: true}
	p := profile()
	p.Video.MaxHeight, p.Video.Deinterlace, p.Video.TenBitSDR = 1080, true, true
	pl := MakePlan(info(big, audio("ac3", "eng", 2, "stereo")), p)
	if !pl.Video.Deinterlace || pl.Video.MaxHeight != 1080 || pl.Video.PixFmt != "p010le" || pl.Video.Profile != "main10" {
		t.Fatalf("plan: %+v", pl.Video)
	}
	pl.Video.Crop = "crop=1920:800:0:140"
	args := strings.Join(BuildArgs("in.mkv", "out.mkv", pl, p, Options{Encoder: EncoderNVENC}), " ")
	if !strings.Contains(args, "-vf yadif=mode=0:deint=interlaced,crop=1920:800:0:140,scale=-2:'min(ih,1080)'") ||
		!strings.Contains(args, "-pix_fmt p010le") {
		t.Errorf("args: %s", args)
	}

	// a tall HEVC source is re-encoded only when a limit is set
	tall := ffmpeg.Stream{Type: "video", Codec: "hevc", Width: 3840, Height: 2160, PixFmt: "yuv420p10le"}
	if pl := MakePlan(info(tall, audio("ac3", "eng", 2, "stereo")), profile()); pl.Video.Encode {
		t.Error("HEVC copied with no limit")
	}
	if pl := MakePlan(info(tall, audio("ac3", "eng", 2, "stereo")), p); !pl.Video.Encode {
		t.Error("tall HEVC should be re-encoded under a limit")
	}
}

func TestTrackOptions(t *testing.T) {
	in := info(h264,
		audio("ac3", "eng", 6, "5.1"),
		ffmpeg.Stream{Type: "audio", Codec: "ac3", Lang: "eng", Channels: 2, Layout: "stereo", Title: "Director's Commentary"},
		ffmpeg.Stream{Type: "subtitle", Codec: "subrip", Lang: "eng"},
		ffmpeg.Stream{Type: "subtitle", Codec: "hdmv_pgs_subtitle", Lang: "eng"})
	p := profile()
	p.Audio.Tracks = []config.AudioTrack{}
	p.Audio.DropCommentary = true
	if pl := MakePlan(in, p); len(pl.Audio) != 1 {
		t.Errorf("commentary kept: %+v", pl.Audio)
	}
	p.Subtitles.Mode = "text_only"
	if pl := MakePlan(in, p); len(pl.Subs) != 1 || pl.Subs[0].SrcIndex != 3 {
		t.Errorf("text only: %+v", pl.Subs)
	}
	p.Subtitles.Mode = "none"
	if pl := MakePlan(in, p); len(pl.Subs) != 0 {
		t.Errorf("none: %+v", pl.Subs)
	}
}

func TestTidyAndNormalizeArgs(t *testing.T) {
	p := profile()
	p.Tidy.FixTimestamps, p.Tidy.DropChapters, p.Audio.Tracks[0].Normalize = true, true, true
	pl := MakePlan(info(h264, audio("ac3", "eng", 6, "5.1")), p)
	args := strings.Join(BuildArgs("in.mp4", "out.mkv", pl, p, Options{Encoder: EncoderNVENC}), " ")
	for _, want := range []string{"-fflags +genpts -i in.mp4", "-map_chapters -1", "loudnorm=I=-16", "aresample=48000"} {
		if !strings.Contains(args, want) {
			t.Errorf("missing %q in %s", want, args)
		}
	}
	if strings.Contains(args, "dynaudnorm") {
		t.Errorf("both normalisers: %s", args)
	}
}

func TestToneMap(t *testing.T) {
	hdr := ffmpeg.Stream{Type: "video", Codec: "hevc", Width: 3840, Height: 2160, PixFmt: "yuv420p10le",
		ColorTransfer: "smpte2084", ColorPrimaries: "bt2020", ColorSpace: "bt2020nc"}
	in := info(hdr, audio("ac3", "eng", 2, "stereo"))
	if pl := MakePlan(in, profile()); pl.Video.Encode || !pl.Video.HDR || pl.Video.ToneMap {
		t.Fatalf("default keeps HDR: %+v", pl.Video)
	}
	p := profile()
	p.Video.HDRMode, p.Video.Tonemapper = "tonemap", "mobius"
	pl := MakePlan(in, p)
	if !pl.Video.ToneMap || pl.Video.HDR || !pl.Video.Encode || pl.Video.PixFmt != "yuv420p" || pl.Video.Profile != "main" {
		t.Fatalf("tonemap plan: %+v", pl.Video)
	}
	args := strings.Join(BuildArgs("in.mkv", "out.mkv", pl, p, Options{Encoder: EncoderNVENC}), " ")
	for _, want := range []string{"setparams=color_primaries=bt2020:color_trc=smpte2084:colorspace=bt2020nc", "tonemap=tonemap=mobius", "format=yuv420p ", "-color_trc bt709", "-pix_fmt yuv420p"} {
		if !strings.Contains(args, want) {
			t.Errorf("missing %q in %s", want, args)
		}
	}
	if strings.Contains(args, "smpte2084 -colorspace") {
		t.Errorf("HDR tags kept: %s", args)
	}
}
