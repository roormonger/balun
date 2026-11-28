package ffmpeg

import (
	"context"
	"os/exec"
	"strings"
	"testing"
)

const sampleProbe = `{
 "streams": [
  {"index":0,"codec_type":"video","codec_name":"h264","profile":"High","width":1920,"height":1080,
   "pix_fmt":"yuv420p","color_transfer":"bt709","bit_rate":"8000000","disposition":{"default":1}},
  {"index":1,"codec_type":"audio","codec_name":"eac3","channels":6,"channel_layout":"5.1(side)",
   "bit_rate":"640000","tags":{"language":"ENG","title":"Surround"},"disposition":{"default":1}},
  {"index":2,"codec_type":"audio","codec_name":"aac","channels":2,"tags":{"language":"jpn"},"disposition":{"default":0}},
  {"index":3,"codec_type":"subtitle","codec_name":"subrip","tags":{"language":"eng"},"disposition":{"default":0}},
  {"index":4,"codec_type":"video","codec_name":"mjpeg","width":600,"height":900,"pix_fmt":"yuvj420p","disposition":{"attached_pic":1}}
 ],
 "format": {"format_name":"matroska,webm","duration":"5400.5","size":"5000000000","bit_rate":"7400000"}
}`

func TestParseProbe(t *testing.T) {
	info, err := ParseProbe([]byte(sampleProbe))
	if err != nil {
		t.Fatal(err)
	}
	if info.Container != "matroska,webm" || info.Duration != 5400.5 || info.Size != 5000000000 {
		t.Fatalf("format: %+v", info)
	}
	v := info.MainVideo()
	if v == nil || v.Codec != "h264" || v.Width != 1920 || v.BitDepth != 8 || v.HDR10() || v.DolbyVision {
		t.Fatalf("main video should skip the cover art: %+v", v)
	}
	au := info.Audio()
	if len(au) != 2 || au[0].Lang != "eng" || au[0].Channels != 6 || !au[0].Default || au[1].Default {
		t.Fatalf("audio: %+v", au)
	}
	if len(info.Subtitles()) != 1 {
		t.Fatalf("subtitles: %+v", info.Subtitles())
	}
}

func TestParseProbeHDRAndDolbyVision(t *testing.T) {
	hdr := `{"streams":[{"index":0,"codec_type":"video","codec_name":"hevc","pix_fmt":"yuv420p10le",
	  "color_transfer":"smpte2084","color_primaries":"bt2020","bits_per_raw_sample":"10",
	  "side_data_list":[{"side_data_type":"DOVI configuration record"}]}],"format":{}}`
	info, err := ParseProbe([]byte(hdr))
	if err != nil {
		t.Fatal(err)
	}
	v := info.MainVideo()
	if v.BitDepth != 10 || !v.HDR10() || !v.DolbyVision || v.Codec != "hevc" {
		t.Fatalf("hdr stream: %+v", v)
	}
	if _, err := ParseProbe([]byte("not json")); err == nil {
		t.Fatal("garbage accepted")
	}
}

func TestBitDepth(t *testing.T) {
	for _, c := range []struct {
		raw, fmt string
		want     int
	}{{"", "yuv420p", 8}, {"", "yuv420p10le", 10}, {"", "p010le", 10}, {"12", "", 12}, {"", "", 8}} {
		if got := bitDepth(c.raw, c.fmt); got != c.want {
			t.Errorf("bitDepth(%q,%q)=%d want %d", c.raw, c.fmt, got, c.want)
		}
	}
}

func TestVersionOf(t *testing.T) {
	if v := versionOf("ffmpeg version 7.1-static https://x\nbuilt with gcc"); v != "7.1-static" {
		t.Fatalf("got %q", v)
	}
}

func TestMissingProgramsGiveClearAnswers(t *testing.T) {
	tl := &Tools{FFmpeg: "definitely-not-ffmpeg", FFprobe: "definitely-not-ffprobe"}
	if c := tl.Capabilities(); c.OK() || !strings.Contains(c.Error, "not found") {
		t.Fatalf("caps: %+v", c)
	}
	rep := tl.TestGPU(context.Background())
	if rep.OK || len(rep.Steps) == 0 || rep.Steps[0].OK {
		t.Fatalf("gpu report: %+v", rep)
	}
	if _, err := tl.Probe(context.Background(), "x.mkv"); err == nil {
		t.Fatal("probe of a missing tool should fail")
	}
}

// With a real ffmpeg on this machine the capability check must at least find the versions.
func TestRealFFmpegCapabilities(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg is not installed here")
	}
	c := FromEnv().Capabilities()
	if c.Error != "" || c.FFmpegVersion == "" || c.FFprobeVersion == "" {
		t.Fatalf("caps: %+v", c)
	}
}

func TestExplainNamesTheCause(t *testing.T) {
	stderr := "Stream mapping\n[hevc_nvenc @ 0x1] Cannot load nvcuda.dll\n[vost#0:0 @ 0x2] Could not open encoder before EOF\n[out#0 @ 0x3] Nothing was written\n"
	got := Explain(stderr)
	if !strings.HasPrefix(got, "Cannot load nvcuda.dll") || !strings.Contains(got, "driver is not available") || !strings.Contains(got, "Nothing was written") {
		t.Fatalf("explain: %q", got)
	}
	if got := Explain("just an error\n"); got != "just an error" {
		t.Fatalf("plain: %q", got)
	}
}
