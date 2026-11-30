package ffmpeg

import "testing"

func TestSummarize(t *testing.T) {
	info := &Info{Container: "matroska,webm", Duration: 100, Streams: []Stream{
		{Type: "video", Codec: "hevc", Width: 1920, Height: 1080, BitDepth: 10, BitRate: 4_000_000, ColorTransfer: "smpte2084"},
		{Type: "audio", Codec: "eac3", Channels: 6, Lang: "eng", BitRate: 640_000},
		{Type: "audio", Codec: "aac", Channels: 2, Lang: "fre"},
		{Type: "subtitle", Codec: "subrip"},
	}}
	s := info.Summarize(50_000_000)
	if s.Container != "mkv" || s.VideoCodec != "hevc" || s.HDR != "HDR10" || len(s.Audio) != 2 || s.Subtitles != 1 || s.Size != 50_000_000 {
		t.Fatalf("got %+v", s)
	}
	if s.BitRate != 4_000_000 { // 50 MB over 100 s
		t.Fatalf("overall bit rate %d", s.BitRate)
	}
}
