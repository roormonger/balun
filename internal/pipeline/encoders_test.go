package pipeline

import (
	"strings"
	"testing"

	"balun/internal/config"
	"balun/internal/ffmpeg"
)

func argsFor(p config.Profile, opt Options, src ffmpeg.Stream) string {
	pl := MakePlan(info(src, audio("ac3", "eng", 2, "stereo")), p)
	return strings.Join(BuildArgs("in.mkv", "out.mkv", pl, p, opt), " ")
}

func withEncoder(id string) config.Profile {
	p := profile()
	p.Video = config.DefaultVideoFor(p.Video, id)
	return p
}

func TestEncoderArgs(t *testing.T) {
	src := ffmpeg.Stream{Type: "video", Codec: "mpeg2video", Width: 1920, Height: 1080, PixFmt: "yuv420p"}
	cases := []struct {
		name  string
		tweak func(*config.Profile)
		id    string
		want  []string
		not   []string
	}{
		{"nvenc cq", func(p *config.Profile) { p.Video.RateControl, p.Video.Quality = config.RateCQ, 24 }, "hevc_nvenc",
			[]string{"-c:v hevc_nvenc", "-preset p5", "-rc vbr -cq 24 -b:v 0", "-profile:v main", "-pix_fmt yuv420p"}, []string{"constqp"}},
		{"nvenc bitrate", func(p *config.Profile) { p.Video.RateControl, p.Video.BitrateK = config.RateBitrate, 6000 }, "hevc_nvenc",
			[]string{"-rc vbr -b:v 6000k -maxrate 9000k -bufsize 12000k"}, []string{"-qp", "-cq"}},
		{"nvenc aq", func(p *config.Profile) { p.Video.AQ = true }, "h264_nvenc",
			[]string{"-c:v h264_nvenc", "-rc constqp -qp 21", "-spatial-aq 1 -temporal-aq 1", "-profile:v high"}, nil},
		{"av1 nvenc", nil, "av1_nvenc", []string{"-c:v av1_nvenc", "-rc vbr -cq 28 -b:v 0"}, []string{"-profile:v"}},
		{"x265", func(p *config.Profile) { p.Video.Tune = "grain" }, "libx265",
			[]string{"-c:v libx265", "-preset medium", "-tune grain", "-crf 24", "-profile:v main", "-x265-params log-level=error"}, []string{"cuda"}},
		{"x264 bitrate", func(p *config.Profile) { p.Video.RateControl, p.Video.BitrateK = config.RateBitrate, 4000 }, "libx264",
			[]string{"-c:v libx264", "-b:v 4000k", "-profile:v high"}, []string{"-crf"}},
		{"svt-av1", nil, "libsvtav1", []string{"-c:v libsvtav1", "-preset 8", "-crf 30", "-pix_fmt yuv420p"}, []string{"-profile:v"}},
	}
	for _, c := range cases {
		p := withEncoder(c.id)
		if c.tweak != nil {
			c.tweak(&p)
		}
		if err := p.Validate(); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		got := argsFor(p, Options{Encoder: EncoderNVENC, HWDecode: true}, src)
		for _, w := range c.want {
			if !strings.Contains(got, w) {
				t.Errorf("%s: missing %q in %s", c.name, w, got)
			}
		}
		for _, n := range c.not {
			if strings.Contains(got, n) {
				t.Errorf("%s: unexpected %q in %s", c.name, n, got)
			}
		}
	}

	// CUDA decoding only goes with a GPU encoder
	if !strings.Contains(argsFor(withEncoder("hevc_nvenc"), Options{Encoder: EncoderNVENC, HWDecode: true}, src), "-hwaccel cuda") {
		t.Error("nvenc should decode with CUDA")
	}
	if strings.Contains(argsFor(withEncoder("libx265"), Options{Encoder: EncoderNVENC, HWDecode: true}, src), "-hwaccel cuda") {
		t.Error("a CPU encoder must not ask for CUDA")
	}

	// the development switch swaps a GPU encoder for its CPU twin, and leaves CPU ones alone
	dev := argsFor(withEncoder("h264_nvenc"), Options{Encoder: EncoderSoftware, HWDecode: true}, src)
	if !strings.Contains(dev, "-c:v libx264 -preset ultrafast -crf 30") || strings.Contains(dev, "cuda") {
		t.Errorf("dev stand-in: %s", dev)
	}
	if got := argsFor(withEncoder("libx265"), Options{Encoder: EncoderSoftware}, src); !strings.Contains(got, "-preset medium -crf 24") {
		t.Errorf("a CPU profile keeps its settings: %s", got)
	}
}

func TestEncoderValidation(t *testing.T) {
	bad := []func(*config.Profile){
		func(p *config.Profile) { p.Video.Encoder = "hevc_qsv" },
		func(p *config.Profile) { p.Video.RateControl = config.RateCRF }, // nvenc has no CRF
		func(p *config.Profile) { p.Video.Preset = "medium" },            // x264 name on an NVENC encoder
		func(p *config.Profile) { p.Video.Quality = 5 },
		func(p *config.Profile) { p.Video.RateControl, p.Video.BitrateK = config.RateBitrate, 10 },
		func(p *config.Profile) { p.Video.Tune = "grain" }, // NVENC has no tunings
		func(p *config.Profile) { p.Video.Container = "avi" },
	}
	for i, f := range bad {
		p := profile()
		f(&p)
		if p.Validate() == nil {
			t.Errorf("case %d should be refused", i)
		}
	}
}

func TestOtherCodecsAndContainers(t *testing.T) {
	h264v := withEncoder("libx264").Video
	av1 := withEncoder("libsvtav1").Video
	mp4 := withEncoder("libx265").Video
	mp4.Container = "mp4"
	names := []struct {
		in   string
		v    config.Video
		want string
	}{
		{"/d/Movie.2024.1080p.BluRay.x265-GRP.mkv", h264v, "Movie.2024.1080p.BluRay.x264-GRP.mkv"},
		{"/d/Movie.2024.1080p-GRP.mkv", av1, "Movie.2024.1080p.AV1-GRP.mkv"},
		{"/d/Movie.2024.x264-GRP.mkv", av1, "Movie.2024.AV1-GRP.mkv"},
		{"/d/Movie.2024.x264-GRP.mkv", mp4, "Movie.2024.x265-GRP.mp4"},
		{"/d/Movie.2024.H.264-GRP.avi", h264v, "Movie.2024.H.264-GRP.mkv"},
	}
	for _, n := range names {
		if got := OutputName(n.in, n.v); got != n.want {
			t.Errorf("OutputName(%s) = %q, want %q", n.in, got, n.want)
		}
	}

	// an H.264 source is already what an H.264 profile wants, so it is copied
	src := ffmpeg.Stream{Type: "video", Codec: "h264", Width: 1920, Height: 1080, PixFmt: "yuv420p"}
	p := profile()
	p.Video = h264v
	if pl := MakePlan(info(src, audio("aac", "eng", 2, "stereo")), p); pl.Video.Encode || pl.Video.Codec != "h264" {
		t.Errorf("h264 copy: %+v", pl.Video)
	}
	// HDR cannot stay HDR in 8-bit H.264: it is tone-mapped, with a note
	hdr := ffmpeg.Stream{Type: "video", Codec: "hevc", Width: 3840, Height: 2160, PixFmt: "yuv420p10le",
		ColorTransfer: "smpte2084", ColorPrimaries: "bt2020", ColorSpace: "bt2020nc"}
	if pl := MakePlan(info(hdr, audio("aac", "eng", 2, "stereo")), p); !pl.Video.ToneMap || pl.Video.PixFmt != "yuv420p" || len(pl.Notes) == 0 {
		t.Errorf("h264 tone-map: %+v %v", pl.Video, pl.Notes)
	}
	// an mp4 target converts text subtitles, drops pictures and fonts, and cannot copy DTS
	in := info(h264,
		ffmpeg.Stream{Type: "audio", Codec: "dts", Lang: "eng", Channels: 6, Layout: "5.1"},
		ffmpeg.Stream{Type: "subtitle", Codec: "subrip", Lang: "eng"},
		ffmpeg.Stream{Type: "subtitle", Codec: "hdmv_pgs_subtitle", Lang: "eng"},
		ffmpeg.Stream{Type: "attachment", Codec: "ttf", MimeType: "font/ttf"})
	q := profile()
	q.Video = mp4
	q.Audio.Tracks = []config.AudioTrack{{Layout: "5.1", Codec: "ac3", UseExisting: true}}
	pl := MakePlan(in, q)
	if len(pl.Subs) != 1 || pl.Subs[0].Convert != "mov_text" || len(pl.Attach) != 0 {
		t.Errorf("mp4 tracks: subs %+v attach %v", pl.Subs, pl.Attach)
	}
	if len(pl.Audio) != 1 || pl.Audio[0].Mode != AudioEncode {
		t.Errorf("DTS should be encoded for mp4: %+v", pl.Audio)
	}
	args := strings.Join(BuildArgs("in.mkv", "out.mp4", pl, q, Options{Encoder: EncoderSoftware}), " ")
	if !strings.Contains(args, "-movflags +faststart") || !strings.Contains(args, "-tag:v hvc1") || !strings.Contains(args, "-c:s:0 mov_text") {
		t.Errorf("mp4 args: %s", args)
	}
}
