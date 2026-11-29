package pipeline

import (
	"context"
	"errors"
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

func TestHeadlineAndRemovedCounts(t *testing.T) {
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
	if got := plan.Headline(); got != "Encoding video to HEVC, encoding audio" {
		t.Fatalf("headline: %q", got)
	}
	plan.Video.Encode = false
	plan.Audio = plan.Audio[1:]
	if got := plan.Headline(); got != "Copying video" {
		t.Fatalf("a remux: %q", got)
	}
}

func TestWhatToDoWithAResultThatIsNotSmaller(t *testing.T) {
	enc := Plan{Video: VideoPlan{Encode: true}}
	mk := func(ifLarger string, limit int) config.Verify {
		return config.Verify{IfLarger: ifLarger, LargerLimit: limit}
	}
	const src = int64(1000)

	// smaller by enough: fine under every setting
	for _, v := range []config.Verify{mk("fail", 0), mk("keep", 0), mk("original", 0)} {
		if err := sizeCheck(700, src, enc, v); err != nil {
			t.Fatalf("a smaller result: %v", err)
		}
	}
	// 5% larger: a problem unless the profile keeps larger results up to a limit that allows it
	var se *SizeError
	for _, c := range []struct {
		v    config.Verify
		keep bool
	}{
		{mk("fail", 0), false}, {mk("original", 0), false}, {mk("keep", 0), true},
		{mk("keep", 10), true}, {mk("keep", 5), true}, {mk("keep", 4), false},
	} {
		err := sizeCheck(1050, src, enc, c.v)
		if (err == nil) != c.keep {
			t.Errorf("5%% larger with %+v: kept=%v, err=%v", c.v, err == nil, err)
		}
		if err != nil && (!errors.As(err, &se) || se.Larger() < 4.99 || se.Larger() > 5.01) {
			t.Errorf("the error says how much larger: %v", err)
		}
	}
	// a result only 1% smaller is not worth having either (under 2% saved)
	if err := sizeCheck(990, src, enc, mk("fail", 0)); err == nil {
		t.Error("barely smaller")
	}
	if err := sizeCheck(990, src, enc, mk("keep", 0)); err != nil {
		t.Errorf("barely smaller is kept when the profile keeps it: %v", err)
	}
	// a copy of the video (a remux) may be a little larger without it being a problem
	if err := sizeCheck(1040, src, Plan{}, mk("fail", 0)); err != nil {
		t.Errorf("a remux 4%% larger: %v", err)
	}
	if err := sizeCheck(1100, src, Plan{}, mk("fail", 0)); err == nil {
		t.Error("a remux 10% larger")
	}
	if sizeWords(&SizeError{Out: 1050, Src: 1000}) != "5% larger than the source" || sizeWords(&SizeError{Out: 990, Src: 1000}) != "only 1% smaller than the source" {
		t.Error("words")
	}
}

func TestHWDecodeBroken(t *testing.T) {
	if !hwDecodeBroken("[av1 @ 0x1] Your platform doesn't support hardware accelerated AV1 decoding.\n") {
		t.Fatal("the AV1 message must be recognised")
	}
	if hwDecodeBroken("[mp4 @ 0x1] moov atom not found\n") {
		t.Fatal("an unrelated error is not a decoder problem")
	}
}
