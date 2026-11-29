package ffmpeg

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Stream is one track of a media file.
type Stream struct {
	Index          int     `json:"index"`
	Type           string  `json:"type"` // video | audio | subtitle | attachment | data
	Codec          string  `json:"codec"`
	Profile        string  `json:"profile,omitempty"`
	Width          int     `json:"width,omitempty"`
	Height         int     `json:"height,omitempty"`
	PixFmt         string  `json:"pixFmt,omitempty"`
	BitDepth       int     `json:"bitDepth,omitempty"`
	ColorTransfer  string  `json:"colorTransfer,omitempty"`
	ColorPrimaries string  `json:"colorPrimaries,omitempty"`
	ColorSpace     string  `json:"colorSpace,omitempty"`
	BitRate        int64   `json:"bitRate,omitempty"`
	Channels       int     `json:"channels,omitempty"`
	Layout         string  `json:"layout,omitempty"`
	Lang           string  `json:"lang,omitempty"`
	Title          string  `json:"title,omitempty"`
	Default        bool    `json:"default,omitempty"`
	Forced         bool    `json:"forced,omitempty"`
	MimeType       string  `json:"mimeType,omitempty"` // attachments: font/ttf, image/jpeg, ...
	CoverArt       bool    `json:"coverArt,omitempty"` // a picture stored as a video stream
	DolbyVision    bool    `json:"dolbyVision,omitempty"`
	Interlaced     bool    `json:"interlaced,omitempty"`
	Comment        bool    `json:"comment,omitempty"` // flagged as a commentary track
	FPS            float64 `json:"fps,omitempty"`     // video: average frames per second
}

// Info is what ffprobe found in a file.
type Info struct {
	Container string   `json:"container"`
	Duration  float64  `json:"durationSeconds"`
	Size      int64    `json:"size"`
	BitRate   int64    `json:"bitRate"`
	Streams   []Stream `json:"streams"`
}

// MainVideo returns the real video stream (not cover art), or nil.
func (i *Info) MainVideo() *Stream {
	for k := range i.Streams {
		if s := &i.Streams[k]; s.Type == "video" && !s.CoverArt {
			return s
		}
	}
	return nil
}

// Audio returns the audio streams in file order.
func (i *Info) Audio() []Stream { return i.byType("audio") }

// Subtitles returns the subtitle streams in file order.
func (i *Info) Subtitles() []Stream { return i.byType("subtitle") }

func (i *Info) byType(t string) []Stream {
	var out []Stream
	for _, s := range i.Streams {
		if s.Type == t {
			out = append(out, s)
		}
	}
	return out
}

// HDR10 reports whether the video uses the HDR10 (PQ) transfer function.
func (s *Stream) HDR10() bool { return s.ColorTransfer == "smpte2084" }

type rawProbe struct {
	Streams []struct {
		Index          int               `json:"index"`
		CodecType      string            `json:"codec_type"`
		CodecName      string            `json:"codec_name"`
		Profile        string            `json:"profile"`
		Width          int               `json:"width"`
		Height         int               `json:"height"`
		PixFmt         string            `json:"pix_fmt"`
		FieldOrder     string            `json:"field_order"`
		BitsPerRaw     string            `json:"bits_per_raw_sample"`
		ColorTransfer  string            `json:"color_transfer"`
		ColorPrimaries string            `json:"color_primaries"`
		ColorSpace     string            `json:"color_space"`
		BitRate        string            `json:"bit_rate"`
		AvgFrameRate   string            `json:"avg_frame_rate"`
		Channels       int               `json:"channels"`
		ChannelLayout  string            `json:"channel_layout"`
		Tags           map[string]string `json:"tags"`
		Disposition    map[string]int    `json:"disposition"`
		SideData       []struct {
			Type string `json:"side_data_type"`
		} `json:"side_data_list"`
	} `json:"streams"`
	Format struct {
		FormatName string `json:"format_name"`
		Duration   string `json:"duration"`
		Size       string `json:"size"`
		BitRate    string `json:"bit_rate"`
	} `json:"format"`
}

// ParseProbe turns ffprobe's JSON output into Info.
func ParseProbe(data []byte) (*Info, error) {
	var r rawProbe
	if err := json.Unmarshal(data, &r); err != nil {
		return nil, fmt.Errorf("could not read ffprobe output: %w", err)
	}
	info := &Info{Container: r.Format.FormatName}
	info.Duration, _ = strconv.ParseFloat(r.Format.Duration, 64)
	info.Size, _ = strconv.ParseInt(r.Format.Size, 10, 64)
	info.BitRate, _ = strconv.ParseInt(r.Format.BitRate, 10, 64)

	for _, rs := range r.Streams {
		s := Stream{
			Index: rs.Index, Type: rs.CodecType, Codec: rs.CodecName, Profile: rs.Profile,
			Width: rs.Width, Height: rs.Height, PixFmt: rs.PixFmt,
			ColorTransfer: rs.ColorTransfer, ColorPrimaries: rs.ColorPrimaries, ColorSpace: rs.ColorSpace,
			Channels: rs.Channels, Layout: rs.ChannelLayout,
			Lang: strings.ToLower(rs.Tags["language"]), Title: rs.Tags["title"],
			Default:    rs.Disposition["default"] == 1,
			Forced:     rs.Disposition["forced"] == 1,
			MimeType:   strings.ToLower(rs.Tags["mimetype"]),
			CoverArt:   rs.Disposition["attached_pic"] == 1,
			Comment:    rs.Disposition["comment"] == 1,
			Interlaced: oneOfStr(rs.FieldOrder, "tt", "bb", "tb", "bt"),
		}
		s.BitRate, _ = strconv.ParseInt(rs.BitRate, 10, 64)
		s.FPS = parseRate(rs.AvgFrameRate)
		if s.Type == "video" {
			s.BitDepth = bitDepth(rs.BitsPerRaw, rs.PixFmt)
		}
		for _, sd := range rs.SideData {
			if strings.Contains(strings.ToLower(sd.Type), "dovi") {
				s.DolbyVision = true
			}
		}
		info.Streams = append(info.Streams, s)
	}
	return info, nil
}

// bitDepth reads the depth from the raw-sample field, falling back to the pixel format
// name (yuv420p10le, p010le, ...). No hint means 8-bit.
func bitDepth(raw, pixFmt string) int {
	if n, err := strconv.Atoi(raw); err == nil && n > 0 {
		return n
	}
	switch {
	case strings.Contains(pixFmt, "p010"), strings.Contains(pixFmt, "10le"), strings.Contains(pixFmt, "10be"):
		return 10
	case strings.Contains(pixFmt, "12le"), strings.Contains(pixFmt, "12be"):
		return 12
	}
	return 8
}

// Probe reads the streams and container details of a media file.
func (t *Tools) Probe(ctx context.Context, path string) (*Info, error) {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	out, err := run(ctx, t.FFprobe, "-v", "error", "-print_format", "json", "-show_format", "-show_streams", path)
	if err != nil {
		return nil, fmt.Errorf("ffprobe could not read the file: %w", err)
	}
	return ParseProbe(out)
}

func oneOfStr(v string, allowed ...string) bool {
	for _, a := range allowed {
		if v == a {
			return true
		}
	}
	return false
}

// parseRate reads a frame rate such as "24000/1001" or "25" (0 when unknown, like "0/0").
func parseRate(v string) float64 {
	num, den, found := strings.Cut(strings.TrimSpace(v), "/")
	n, err := strconv.ParseFloat(num, 64)
	if err != nil || n <= 0 {
		return 0
	}
	if !found {
		return n
	}
	d, err := strconv.ParseFloat(den, 64)
	if err != nil || d <= 0 {
		return 0
	}
	return n / d
}
