package ffmpeg

import "strings"

// AudioSummary is one audio track, as shown to the user.
type AudioSummary struct {
	Lang     string `json:"lang,omitempty"`
	Codec    string `json:"codec"`
	Channels int    `json:"channels,omitempty"`
	Layout   string `json:"layout,omitempty"`
	BitRate  int64  `json:"bitRate,omitempty"` // bits per second, 0 when the file does not say
}

// Summary is the short description of a media file that the dashboard shows beside its size.
type Summary struct {
	Container    string         `json:"container"`
	Size         int64          `json:"size"`
	Duration     float64        `json:"duration,omitempty"`
	BitRate      int64          `json:"bitRate,omitempty"` // the whole file, bits per second
	VideoCodec   string         `json:"videoCodec,omitempty"`
	Width        int            `json:"width,omitempty"`
	Height       int            `json:"height,omitempty"`
	BitDepth     int            `json:"bitDepth,omitempty"`
	HDR          string         `json:"hdr,omitempty"` // "", "HDR10" or "Dolby Vision"
	VideoBitRate int64          `json:"videoBitRate,omitempty"`
	FPS          float64        `json:"fps,omitempty"`
	Audio        []AudioSummary `json:"audio"`
	Subtitles    int            `json:"subtitles"`
}

// Summarize reduces what ffprobe found to what the dashboard shows. size is the file's size on disk
// (the container's own figure is used when it is 0).
func (i *Info) Summarize(size int64) *Summary {
	if size <= 0 {
		size = i.Size
	}
	s := &Summary{Container: firstName(i.Container), Size: size, Duration: i.Duration, BitRate: i.BitRate, Audio: []AudioSummary{}, Subtitles: len(i.Subtitles())}
	if s.BitRate == 0 && i.Duration > 0 {
		s.BitRate = int64(float64(size) * 8 / i.Duration)
	}
	if v := i.MainVideo(); v != nil {
		s.VideoCodec, s.Width, s.Height, s.BitDepth, s.VideoBitRate, s.FPS = v.Codec, v.Width, v.Height, v.BitDepth, v.BitRate, v.FPS
		switch {
		case v.DolbyVision:
			s.HDR = "Dolby Vision"
		case v.HDR10():
			s.HDR = "HDR10"
		}
	}
	for _, a := range i.Audio() {
		s.Audio = append(s.Audio, AudioSummary{Lang: a.Lang, Codec: a.Codec, Channels: a.Channels, Layout: a.Layout, BitRate: a.BitRate})
	}
	return s
}

// firstName shortens ffprobe's format list ("matroska,webm", "mov,mp4,m4a,3gp,3g2,mj2") to one name.
func firstName(f string) string {
	switch {
	case strings.HasPrefix(f, "matroska"):
		return "mkv"
	case strings.HasPrefix(f, "mov,mp4"):
		return "mp4"
	}
	n, _, _ := strings.Cut(f, ",")
	return n
}
