package pipeline

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"balun/internal/config"
	"balun/internal/ffmpeg"
)

func profile() config.Profile {
	p := config.DefaultProfile()
	p.Name, p.Category = "t", "t"
	return p
}

func info(streams ...ffmpeg.Stream) *ffmpeg.Info {
	for i := range streams {
		streams[i].Index = i
	}
	return &ffmpeg.Info{Container: "mov,mp4,m4a,3gp,3g2,mj2", Duration: 100, Streams: streams}
}

var (
	h264  = ffmpeg.Stream{Type: "video", Codec: "h264", Width: 1920, Height: 1080, PixFmt: "yuv420p"}
	hevcV = ffmpeg.Stream{Type: "video", Codec: "hevc", Width: 1920, Height: 1080, PixFmt: "yuv420p"}
)

func audio(codec, lang string, ch int, layout string) ffmpeg.Stream {
	return ffmpeg.Stream{Type: "audio", Codec: codec, Lang: lang, Channels: ch, Layout: layout}
}

func TestOutputName(t *testing.T) {
	// The default profile encodes on the GPU, which release names call H.265, not x265.
	for in, want := range map[string]string{
		"/d/Movie.2024.1080p.BluRay.x264-GRP.mkv":  "Movie.2024.1080p.BluRay.H.265-GRP.mkv",
		"/d/Movie.2024.1080p.WEB-DL.H.264-GRP.mp4": "Movie.2024.1080p.WEB-DL.H.265-GRP.mkv",
		"/d/Movie.2024.AVC.REMUX-GRP.mkv":          "Movie.2024.H.265.REMUX-GRP.mkv",
		"/d/Movie.2024.1080p.WEB-GRP.mkv":          "Movie.2024.1080p.WEB.H.265-GRP.mkv",
		"/d/Plain Name.avi":                        "Plain Name.H.265.mkv",
		"/d/Movie.2024.2160p.x265-GRP.mkv":         "Movie.2024.2160p.H.265-GRP.mkv",
		"/d/Movie.2024.HEVC-GRP.mkv":               "Movie.2024.HEVC-GRP.mkv",
		"/d/Movie.2024.H265-GRP.mkv":               "Movie.2024.H265-GRP.mkv",
	} {
		if got := OutputName(in, config.DefaultProfile().Video); got != want {
			t.Errorf("OutputName(%s) = %q, want %q", in, got, want)
		}
	}
	// The CPU encoders are the ones that say x265 and x264.
	cpu := withEncoder("libx265").Video
	for in, want := range map[string]string{
		"/d/Movie.2024.1080p.BluRay.x264-GRP.mkv": "Movie.2024.1080p.BluRay.x265-GRP.mkv",
		"/d/Movie.2024.1080p.WEB-GRP.mkv":         "Movie.2024.1080p.WEB.x265-GRP.mkv",
	} {
		if got := OutputName(in, cpu); got != want {
			t.Errorf("CPU OutputName(%s) = %q, want %q", in, got, want)
		}
	}
	gpu264 := withEncoder("h264_nvenc").Video
	for in, want := range map[string]string{
		"/d/Movie.2024.x264-GRP.mkv": "Movie.2024.H.264-GRP.mkv",
		"/d/Movie.2024.WEB-GRP.mkv":  "Movie.2024.WEB.H.264-GRP.mkv",
	} {
		if got := OutputName(in, gpu264); got != want {
			t.Errorf("GPU H.264 OutputName(%s) = %q, want %q", in, got, want)
		}
	}
}

func TestPlanSDRWithStereoTrack(t *testing.T) {
	in := info(h264,
		audio("truehd", "eng", 8, "7.1"), audio("ac3", "eng", 6, "5.1(side)"), audio("ac3", "fre", 6, "5.1"),
		ffmpeg.Stream{Type: "subtitle", Codec: "subrip", Lang: "eng"},
		ffmpeg.Stream{Type: "subtitle", Codec: "subrip", Lang: "fre"},
		ffmpeg.Stream{Type: "attachment", Codec: "ttf", MimeType: "font/ttf"},
		ffmpeg.Stream{Type: "attachment", Codec: "mjpeg", MimeType: "image/jpeg"})
	pl := MakePlan(in, profile())
	if pl.Skip || !pl.Video.Encode || pl.Video.Profile != "main" || pl.Video.PixFmt != "yuv420p" || pl.Video.HDR {
		t.Fatalf("video: %+v", pl.Video)
	}
	// French is dropped; the new stereo track comes first, from the nearest higher track (the 6-channel
	// one, not the 8-channel one), and is the default
	if len(pl.Audio) != 3 || pl.Audio[0].Mode != "encode" || pl.Audio[0].SrcIndex != 2 || !pl.Audio[0].Default {
		t.Fatalf("audio: %+v", pl.Audio)
	}
	if pl.Audio[1].Default || pl.Audio[2].Default || pl.Audio[1].Mode != "copy" {
		t.Fatalf("only the first track is default: %+v", pl.Audio)
	}
	if len(pl.Subs) != 1 || pl.Subs[0].SrcIndex != 4 {
		t.Fatalf("subs: %+v", pl.Subs)
	}
	if len(pl.Attach) != 1 || pl.Attach[0] != 6 {
		t.Fatalf("only the font is kept: %+v", pl.Attach)
	}
}

func TestPlanStereoRules(t *testing.T) {
	p := profile()
	// an English stereo track already exists: it is used as it is, nothing is encoded
	pl := MakePlan(info(h264, audio("ac3", "eng", 6, "5.1"), audio("aac", "eng", 2, "stereo")), p)
	if len(pl.Audio) != 2 || pl.Audio[0].Mode != "copy" || pl.Audio[0].Channels != 2 || !pl.Audio[0].Default {
		t.Fatalf("existing stereo: %+v", pl.Audio)
	}
	// ...unless the entry says to encode it again
	p2 := profile()
	p2.Audio.Tracks[0].UseExisting = false
	if pl = MakePlan(info(h264, audio("ac3", "eng", 6, "5.1"), audio("aac", "eng", 2, "stereo")), p2); len(pl.Audio) != 2 || pl.Audio[0].Mode != "encode" || pl.Audio[0].Channels != 2 {
		t.Fatalf("forced stereo: %+v", pl.Audio)
	}
	// no entries: the original tracks only
	p3 := profile()
	p3.Audio.Tracks = []config.AudioTrack{}
	if pl = MakePlan(info(h264, audio("ac3", "eng", 6, "5.1")), p3); len(pl.Audio) != 1 || pl.Audio[0].Mode != "copy" {
		t.Fatalf("no entries: %+v", pl.Audio)
	}
	// untagged tracks are used when nothing tagged is left
	pl = MakePlan(info(h264, audio("dts", "", 6, "5.1")), p)
	if len(pl.Audio) != 2 || pl.Audio[0].Mode != "encode" {
		t.Fatalf("untagged: %+v", pl.Audio)
	}
	// a foreign film with no wanted language keeps everything and gets its own stereo track
	pl = MakePlan(info(h264, audio("ac3", "jpn", 6, "5.1")), p)
	if len(pl.Audio) != 2 || pl.Audio[0].Lang != "jpn" || pl.Audio[0].Mode != "encode" || pl.Audio[1].Mode != "copy" {
		t.Fatalf("foreign: %+v", pl.Audio)
	}
	if pl.Audio[0].Title != "Japanese Stereo (AAC)" {
		t.Fatalf("title: %q", pl.Audio[0].Title)
	}
	// ...but with keep-all off, there is no audio kept
	p5 := p
	p5.Languages.KeepAllIfNoMatch = false
	if pl = MakePlan(info(h264, audio("ac3", "jpn", 6, "5.1")), p5); len(pl.Audio) != 0 {
		t.Fatalf("no match, no keep-all: %+v", pl.Audio)
	}
}

func TestPlanAudioTrackList(t *testing.T) {
	p := profile()
	p.Audio.KeepOthers = false
	p.Audio.Tracks = []config.AudioTrack{
		{Layout: "7.1", Codec: "aac", UseExisting: true, Downmix: "plain"},
		{Layout: "5.1", Codec: "ac3", UseExisting: true, Downmix: "plain", Default: true},
		{Layout: "stereo", Codec: "aac", UseExisting: true, Downmix: "dialogue_boost"},
	}
	// 5.1 and stereo only: no 7.1 is made up; 5.1 is used as it is; stereo is built from 5.1
	pl := MakePlan(info(h264, audio("eac3", "eng", 6, "5.1")), p)
	if len(pl.Audio) != 2 || pl.Audio[0].Mode != "copy" || pl.Audio[0].Channels != 6 || !pl.Audio[0].Default ||
		pl.Audio[1].Mode != "encode" || pl.Audio[1].OutChannels != 2 || pl.Audio[1].SrcIndex != 1 {
		t.Fatalf("5.1 source: %+v", pl.Audio)
	}
	if len(pl.Notes) != 1 || !strings.Contains(pl.Notes[0], "7.1") {
		t.Errorf("notes: %v", pl.Notes)
	}
	// 7.1 source: 7.1 as it is, 5.1 built from it (re-encoded to AC3), stereo built from the 5.1... no, from the nearest higher: the 7.1
	pl = MakePlan(info(h264, audio("truehd", "eng", 8, "7.1")), p)
	if len(pl.Audio) != 3 || pl.Audio[0].Mode != "copy" || pl.Audio[1].Mode != "encode" || pl.Audio[1].OutCodec != "ac3" ||
		pl.Audio[1].BitrateK != 448 || pl.Audio[2].OutChannels != 2 {
		t.Fatalf("7.1 source: %+v", pl.Audio)
	}
	if pl.Audio[0].Default || !pl.Audio[1].Default || pl.Audio[2].Default {
		t.Errorf("default is the 5.1 entry: %+v", pl.Audio)
	}
	// stereo only: nothing can be built upwards, the stereo track is used as it is
	pl = MakePlan(info(h264, audio("aac", "eng", 2, "stereo")), p)
	if len(pl.Audio) != 1 || pl.Audio[0].Mode != "copy" || len(pl.Notes) != 2 {
		t.Fatalf("stereo source: %+v %v", pl.Audio, pl.Notes)
	}
	// a 5.1 entry with a 7.1 and a 6.1 source takes the nearest higher one
	pl = MakePlan(info(h264, audio("truehd", "eng", 8, "7.1"), audio("dts", "eng", 7, "6.1")), p)
	if pl.Audio[1].SrcIndex != 2 {
		t.Errorf("nearest higher for 5.1 should be the 7-channel track: %+v", pl.Audio)
	}
	// two languages each get the set, grouped by language in the profile's order
	p.Languages.Keep = []string{"eng", "fre"}
	pl = MakePlan(info(h264, audio("ac3", "fre", 6, "5.1"), audio("ac3", "eng", 6, "5.1")), p)
	if len(pl.Audio) != 4 || pl.Audio[0].Lang != "eng" || pl.Audio[2].Lang != "fre" || pl.Audio[1].Title != "English Stereo (AAC)" {
		t.Fatalf("two languages: %+v", pl.Audio)
	}
}

func TestPlanHDRSkipsAndCopies(t *testing.T) {
	hdr := h264
	hdr.ColorTransfer, hdr.ColorPrimaries, hdr.ColorSpace = "smpte2084", "bt2020", "bt2020nc"
	pl := MakePlan(info(hdr, audio("ac3", "eng", 2, "stereo")), profile())
	if !pl.Video.HDR || pl.Video.Profile != "main10" || pl.Video.PixFmt != "p010le" || pl.Video.ColorTransfer != "smpte2084" {
		t.Fatalf("hdr: %+v", pl.Video)
	}
	dv := hdr
	dv.DolbyVision = true
	if pl = MakePlan(info(dv), profile()); !pl.Skip || pl.SkipReason != SkipDolbyVision {
		t.Fatalf("dolby vision: %+v", pl)
	}
	if pl = MakePlan(info(ffmpeg.Stream{Type: "audio", Codec: "aac", Channels: 2}), profile()); !pl.Skip || pl.SkipReason != SkipNoVideo {
		t.Fatalf("no video: %+v", pl)
	}

	// HEVC: the video is copied, and a file that would not change is skipped
	hv := info(hevcV, audio("ac3", "eng", 2, "stereo"))
	hv.Container = "matroska,webm"
	if pl = MakePlan(hv, profile()); !pl.Skip || pl.SkipReason != SkipNothingToDo {
		t.Fatalf("nothing to do: %+v", pl)
	}
	hv.Streams = append(hv.Streams, audio("ac3", "fre", 2, "stereo"))
	hv.Streams[2].Index = 2
	if pl = MakePlan(hv, profile()); pl.Skip || pl.Video.Encode || len(pl.Audio) != 1 {
		t.Fatalf("hevc remux that drops a track: %+v", pl)
	}
	// a skip policy for HEVC, and a re-encode threshold
	p := profile()
	p.Video.HEVCSource = "skip"
	if pl = MakePlan(hv, p); !pl.Skip || pl.SkipReason != SkipHEVCSource {
		t.Fatalf("hevc skip: %+v", pl)
	}
	p = profile()
	p.Video.HEVCReencodeAboveMbps = 20
	big := hevcV
	big.BitRate = 40_000_000
	if pl = MakePlan(info(big, audio("ac3", "eng", 2, "stereo")), p); pl.Skip || !pl.Video.Encode {
		t.Fatalf("hevc above the threshold is re-encoded: %+v", pl)
	}
}

func TestPlanSubtitleDetails(t *testing.T) {
	in := info(h264, audio("aac", "eng", 2, "stereo"),
		ffmpeg.Stream{Type: "subtitle", Codec: "mov_text", Lang: "eng"},
		ffmpeg.Stream{Type: "subtitle", Codec: "hdmv_pgs_subtitle", Lang: "eng", Forced: true},
		ffmpeg.Stream{Type: "subtitle", Codec: "eia_608", Lang: "eng"})
	pl := MakePlan(in, profile())
	if len(pl.Subs) != 2 || pl.Subs[0].Convert != "srt" || pl.Subs[1].Convert != "" {
		t.Fatalf("subs: %+v", pl.Subs)
	}
	if pl.Subs[0].Default || !pl.Subs[1].Default || !pl.Subs[1].Forced {
		t.Fatalf("default goes to the first English forced track only: %+v", pl.Subs)
	}
	if len(pl.Notes) != 1 || !strings.Contains(pl.Notes[0], "eia_608") {
		t.Fatalf("notes: %v", pl.Notes)
	}
}

func TestBuildArgs(t *testing.T) {
	in := info(h264, audio("ac3", "eng", 6, "5.1(side)"), ffmpeg.Stream{Type: "subtitle", Codec: "subrip", Lang: "eng"})
	p := profile()
	pl := MakePlan(in, p)
	args := strings.Join(BuildArgs("in.mp4", "out.mkv", pl, p, Options{Encoder: EncoderNVENC, HWDecode: true}), " ")
	for _, want := range []string{
		"-hwaccel cuda -i in.mp4", "-map 0:0 -map 0:1 -map 0:1 -map 0:2",
		"-c:v hevc_nvenc -preset p5 -rc constqp -qp 22 -profile:v main -pix_fmt yuv420p",
		"-c:a:0 aac -b:a:0 192k -filter:a:0 pan=stereo|FL=0.5*FC+0.707*FL+0.707*SL", // 5.1(side) uses side channels
		"-metadata:s:a:0 title=English Stereo (AAC)", "-disposition:a:0 default", "-c:a:1 copy", "-disposition:a:1 0",
		"-c:s:0 copy", "-disposition:s:0 0", "-map_chapters 0",
	} {
		if !strings.Contains(args, want) {
			t.Errorf("missing %q in\n%s", want, args)
		}
	}
	if !strings.HasSuffix(args, "out.mkv") {
		t.Errorf("output last: %s", args)
	}
	// software encoder never uses CUDA; copy mode never re-encodes video
	sw := strings.Join(BuildArgs("in.mp4", "out.mkv", pl, p, Options{Encoder: EncoderSoftware, HWDecode: true}), " ")
	if strings.Contains(sw, "cuda") || !strings.Contains(sw, "libx265") {
		t.Errorf("software: %s", sw)
	}
	cp := pl
	cp.Video.Encode = false
	if c := strings.Join(BuildArgs("in.mp4", "out.mkv", cp, p, Options{Encoder: EncoderNVENC, HWDecode: true}), " "); !strings.Contains(c, "-c:v copy") || strings.Contains(c, "cuda") {
		t.Errorf("copy: %s", c)
	}
	// the plain mode lets ffmpeg fold the channels down
	p.Audio.Tracks[0].Downmix = "plain"
	pl = MakePlan(in, p)
	if pa := strings.Join(BuildArgs("in.mp4", "out.mkv", pl, p, Options{Encoder: EncoderNVENC}), " "); !strings.Contains(pa, "-filter:a:0 aformat=channel_layouts=stereo") || strings.Contains(pa, "pan=") {
		t.Errorf("plain: %s", pa)
	}
	// a 7.1 source built into 5.1 AC3 and Opus with loudness normalisation
	p.Audio.Tracks = []config.AudioTrack{{Layout: "5.1", Codec: "ac3", Normalize: true, Downmix: "plain"}, {Layout: "stereo", Codec: "opus", Downmix: "plain"}}
	pl = MakePlan(info(h264, audio("truehd", "eng", 8, "7.1")), p)
	pa := strings.Join(BuildArgs("in.mp4", "out.mkv", pl, p, Options{Encoder: EncoderNVENC}), " ")
	for _, want := range []string{"-c:a:0 ac3 -b:a:0 448k -filter:a:0 aformat=channel_layouts=5.1,loudnorm=I=-16", "-c:a:1 libopus -b:a:1 128k -filter:a:1 aformat=channel_layouts=stereo"} {
		if !strings.Contains(pa, want) {
			t.Errorf("missing %q in %s", want, pa)
		}
	}
}

// ---- end to end with a real ffmpeg (software encoder, so no GPU is needed) ----

func haveFFmpeg(t *testing.T) *ffmpeg.Tools {
	t.Helper()
	tools := ffmpeg.FromEnv()
	if c := tools.Capabilities(); c.Error != "" {
		t.Skipf("ffmpeg is not available here: %s", c.Error)
	}
	out, err := exec.Command(tools.FFmpeg, "-hide_banner", "-encoders").Output()
	if err != nil || !strings.Contains(string(out), "libx265") || !strings.Contains(string(out), "libx264") {
		t.Skip("this ffmpeg has no libx264/libx265")
	}
	return tools
}

// makeSource builds a short H.264 mkv with a 5.1 English track, a French track and an English subtitle.
func makeSource(t *testing.T, tools *ffmpeg.Tools, dir, name string) string {
	t.Helper()
	srt := filepath.Join(dir, "s.srt")
	if err := os.WriteFile(srt, []byte("1\n00:00:00,000 --> 00:00:02,000\nHello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(dir, name)
	args := []string{"-hide_banner", "-v", "error", "-y",
		"-f", "lavfi", "-i", "testsrc2=size=640x360:rate=24:duration=4",
		"-f", "lavfi", "-i", "anoisesrc=d=4:c=pink:r=48000",
		"-f", "lavfi", "-i", "anoisesrc=d=4:c=brown:r=48000",
		"-i", srt,
		"-filter_complex", "[1:a]aformat=channel_layouts=mono,pan=5.1|c0=c0|c1=c0|c2=c0|c3=c0|c4=c0|c5=c0[a51];[2:a]aformat=channel_layouts=mono,pan=stereo|c0=c0|c1=c0[afr]",
		"-map", "0:v", "-map", "[a51]", "-map", "[afr]", "-map", "3:s",
		"-c:v", "libx264", "-preset", "ultrafast", "-b:v", "3M", "-pix_fmt", "yuv420p",
		"-c:a", "ac3", "-b:a", "384k", "-c:s", "srt",
		"-metadata:s:a:0", "language=eng", "-metadata:s:a:1", "language=fre", "-metadata:s:s:0", "language=eng",
		src}
	if out, err := exec.Command(tools.FFmpeg, args...).CombinedOutput(); err != nil {
		t.Fatalf("could not make the test source: %v\n%s", err, out)
	}
	return src
}

func TestProcessEndToEnd(t *testing.T) {
	tools := haveFFmpeg(t)
	dir := t.TempDir()
	src := makeSource(t, tools, dir, "Test.Movie.2024.1080p.BluRay.x264-GRP.mkv")

	var stages []string
	var last float64
	res, err := Process(context.Background(), tools, Request{
		Src: src, JobDir: filepath.Join(dir, "work", "1"), Profile: profile(),
		Opt: Options{Encoder: EncoderSoftware},
		OnProgress: func(f float64, stage string) {
			if f < last-1e-9 {
				t.Errorf("progress went backwards: %v -> %v", last, f)
			}
			last = f
			if len(stages) == 0 || stages[len(stages)-1] != stage {
				stages = append(stages, stage)
			}
		},
	})
	if err != nil {
		t.Fatalf("process: %v", err)
	}
	if res.Skipped || res.OutName != "Test.Movie.2024.1080p.BluRay.H.265-GRP.mkv" || res.OutSize == 0 || res.OutSize >= res.SrcSize {
		t.Fatalf("result: %+v", res)
	}
	if strings.Join(stages, ",") != "probing,encoding,verifying,done" || last != 1 {
		t.Fatalf("stages %v, last progress %v", stages, last)
	}

	// read the output back: HEVC, a new stereo AAC track first and default, the English 5.1 kept, French dropped
	oi, err := tools.Probe(context.Background(), res.TempPath)
	if err != nil {
		t.Fatal(err)
	}
	v := oi.MainVideo()
	au := oi.Audio()
	if v.Codec != "hevc" || len(au) != 2 || len(oi.Subtitles()) != 1 {
		t.Fatalf("output streams: %+v", oi.Streams)
	}
	if au[0].Codec != "aac" || au[0].Channels != 2 || !au[0].Default || au[1].Codec != "ac3" || au[1].Channels != 6 || au[1].Default {
		t.Fatalf("audio: %+v", au)
	}
	if au[0].Title != "English Stereo (AAC)" || au[0].Lang != "eng" {
		t.Fatalf("the new track's title and language: %+v", au[0])
	}
}

// A CPU encoder chosen by the profile, in an mp4 container.
func TestProcessCPUEncoderMP4(t *testing.T) {
	tools := haveFFmpeg(t)
	dir := t.TempDir()
	src := makeSource(t, tools, dir, "Test.Movie.2024.1080p.BluRay.x264-GRP.mkv")
	p := profile()
	p.Video = config.DefaultVideoFor(p.Video, "libx265")
	p.Video.Container, p.Video.Preset, p.Video.Quality = "mp4", "ultrafast", 30
	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}
	res, err := Process(context.Background(), tools, Request{Src: src, JobDir: filepath.Join(dir, "work", "1"), Profile: p, Opt: Options{Encoder: EncoderNVENC, HWDecode: true}})
	if err != nil {
		t.Fatalf("process: %v", err)
	}
	if res.OutName != "Test.Movie.2024.1080p.BluRay.x265-GRP.mp4" || res.UsedHWDecode {
		t.Fatalf("result: %+v", res)
	}
	oi, err := tools.Probe(context.Background(), res.TempPath)
	if err != nil {
		t.Fatal(err)
	}
	subs := oi.Subtitles()
	if oi.MainVideo().Codec != "hevc" || len(oi.Audio()) != 2 || len(subs) != 1 || subs[0].Codec != "mov_text" || !strings.Contains(oi.Container, "mp4") {
		t.Fatalf("output: %s %+v", oi.Container, oi.Streams)
	}
}
func TestProcessSkipsAndFailuresLeaveNothingBehind(t *testing.T) {
	tools := haveFFmpeg(t)
	dir := t.TempDir()

	// a file that is not media fails with a readable message and creates no work folder
	junk := filepath.Join(dir, "junk.mkv")
	os.WriteFile(junk, []byte("this is not a video"), 0o644)
	job := filepath.Join(dir, "work", "junk")
	if _, err := Process(context.Background(), tools, Request{Src: junk, JobDir: job, Profile: profile(), Opt: Options{Encoder: EncoderSoftware}}); err == nil {
		t.Fatal("junk accepted")
	}
	if _, err := os.Stat(job); err == nil {
		t.Fatal("a failed job left its work folder behind")
	}
	if _, err := Process(context.Background(), tools, Request{Src: filepath.Join(dir, "missing.mkv"), JobDir: job, Profile: profile()}); err == nil {
		t.Fatal("missing file accepted")
	}

	// a cancelled run stops and cleans up
	src := makeSource(t, tools, dir, "Cancel.Me.2024.x264-GRP.mkv")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	job2 := filepath.Join(dir, "work", "cancelled")
	if _, err := Process(ctx, tools, Request{Src: src, JobDir: job2, Profile: profile(), Opt: Options{Encoder: EncoderSoftware}}); err == nil {
		t.Fatal("a cancelled run succeeded")
	}
	if _, err := os.Stat(job2); err == nil {
		t.Fatal("a cancelled job left its work folder behind")
	}
}
