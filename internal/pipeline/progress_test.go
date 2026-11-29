package pipeline

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"

	"balun/internal/config"
	"balun/internal/ffmpeg"
)

// TestHelperFFmpeg is not a test: runFFmpeg starts this test binary as a stand-in for ffmpeg. It
// reports a timestamp that never moves (as ffmpeg does while the muxer waits for a sparse
// subtitle stream) while the frame count climbs.
func TestHelperFFmpeg(t *testing.T) {
	if os.Getenv("BALUN_FAKE_FFMPEG") != "1" {
		t.Skip("helper process")
	}
	for frame := 100; frame <= 1000; frame += 100 {
		fmt.Printf("frame=%d\nout_time_us=0\nprogress=continue\n", frame)
	}
	fmt.Print("frame=1000\nout_time_us=0\nprogress=end\n")
	os.Exit(0)
}

func TestProgressFollowsFramesWhenTheTimestampStandsStill(t *testing.T) {
	t.Setenv("BALUN_FAKE_FFMPEG", "1")
	var got []float64
	err := runFFmpeg(context.Background(), os.Args[0], []string{"-test.run=^TestHelperFFmpeg$"}, 100, 1000, func(f float64) { got = append(got, f) })
	if err != nil {
		t.Fatal(err)
	}
	if len(got) < 10 || got[0] != 0.1 || got[len(got)-1] != 1 {
		t.Fatalf("progress: %v", got)
	}
	for i := 1; i < len(got); i++ {
		if got[i] <= got[i-1] {
			t.Fatalf("progress must only go forward: %v", got)
		}
	}
}

func TestStepsNameEveryTrack(t *testing.T) {
	info := &ffmpeg.Info{Streams: []ffmpeg.Stream{
		{Index: 0, Type: "video", Codec: "h264", Width: 1920, Height: 1080},
		{Index: 1, Type: "audio", Codec: "eac3", Channels: 6, Lang: "eng"},
		{Index: 2, Type: "audio", Codec: "ac3", Channels: 6, Lang: "fra"},
		{Index: 3, Type: "subtitle", Codec: "subrip", Lang: "eng"},
		{Index: 4, Type: "subtitle", Codec: "subrip", Lang: "fra"},
		{Index: 5, Type: "subtitle", Codec: "subrip", Lang: "fra"},
	}}
	plan := Plan{
		Video: VideoPlan{Encode: true, Codec: config.CodecHEVC, Rate: "QP 22"},
		Audio: []AudioOut{
			{SrcIndex: 1, Mode: AudioEncode, Title: "English Stereo (AAC)", Lang: "eng", Channels: 6, Codec: "eac3", OutLayout: "stereo", OutCodec: "aac", BitrateK: 192},
			{SrcIndex: 1, Mode: AudioCopy, Lang: "eng", Channels: 6, Codec: "eac3"},
		},
		Subs: []SubOut{{SrcIndex: 3, Lang: "eng"}},
	}
	text := strings.Join(plan.Steps(info), "\n")
	for _, want := range []string{
		"removing 1 audio track(s): fra 6-channel ac3",
		"removing 2 subtitle track(s): fra ×2",
		"encoding video: h264 1920x1080 → HEVC, QP 22",
		"encoding audio: English Stereo (AAC), stereo AAC 192 kbps (from 6-channel eac3)",
		"copying audio: eng, 6-channel eac3",
		"copying subtitles: eng",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in:\n%s", want, text)
		}
	}
}

func TestShortStepsAndRemovedCounts(t *testing.T) {
	info := &ffmpeg.Info{Streams: []ffmpeg.Stream{
		{Index: 0, Type: "video", Codec: "h264"},
		{Index: 1, Type: "audio", Codec: "eac3", Channels: 6, Lang: "eng"},
		{Index: 2, Type: "audio", Codec: "ac3", Channels: 6, Lang: "fra"},
		{Index: 3, Type: "subtitle", Codec: "subrip", Lang: "eng"},
		{Index: 4, Type: "subtitle", Codec: "subrip", Lang: "fra"},
		{Index: 5, Type: "subtitle", Codec: "mov_text", Lang: "spa"},
	}}
	plan := Plan{
		Video: VideoPlan{Encode: true, Codec: config.CodecHEVC},
		Audio: []AudioOut{
			{SrcIndex: 1, Mode: AudioEncode, Title: "English Stereo (AAC)", Lang: "eng"},
			{SrcIndex: 1, Mode: AudioCopy, Lang: "eng", Channels: 6, Codec: "eac3"},
		},
		Subs: []SubOut{{SrcIndex: 3, Lang: "eng"}, {SrcIndex: 5, Lang: "spa", Convert: "srt"}},
	}
	// the source audio track used twice counts once; the French track and subtitle are removed
	if a, s := plan.Removed(info); a != 1 || s != 1 {
		t.Fatalf("removed: %d audio, %d subtitles", a, s)
	}
	got := strings.Join(plan.ShortSteps(info), "|")
	want := "Removing 1 audio track|Removing 1 subtitle track|Encoding video to HEVC|Encoding audio: English Stereo (AAC)|Copying audio: eng, 6-channel eac3|Copying 1 subtitle track|Converting 1 subtitle track"
	if got != want {
		t.Fatalf("steps:\n got %s\nwant %s", got, want)
	}
}
