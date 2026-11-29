package ffmpeg

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"regexp"
	"strconv"
	"time"
)

var cropRe = regexp.MustCompile(`crop=(\d+):(\d+):(\d+):(\d+)`)

// Crop is a picture area: width, height and the offset of its top-left corner.
type Crop struct{ W, H, X, Y int }

// Filter returns the ffmpeg crop filter for c.
func (c Crop) Filter() string { return fmt.Sprintf("crop=%d:%d:%d:%d", c.W, c.H, c.X, c.Y) }

// lastCrop returns the final crop that cropdetect reported in its log output.
func lastCrop(log string) (Crop, bool) {
	m := cropRe.FindAllStringSubmatch(log, -1)
	if len(m) == 0 {
		return Crop{}, false
	}
	l := m[len(m)-1]
	n := func(i int) int { v, _ := strconv.Atoi(l[i]); return v }
	return Crop{n(1), n(2), n(3), n(4)}, true
}

// unionCrop is the smallest area that holds every crop given, so a dark scene that makes
// one sample look too tight cannot cut into the picture.
func unionCrop(cs []Crop) Crop {
	left, top := 1<<30, 1<<30
	right, bottom := 0, 0
	for _, c := range cs {
		left, top = min(left, c.X), min(top, c.Y)
		right, bottom = max(right, c.X+c.W), max(bottom, c.Y+c.H)
	}
	return Crop{W: right - left, H: bottom - top, X: left, Y: top}
}

// MinCropPixels is how much picture has to go for a crop to be worth applying.
const MinCropPixels = 16

// DetectCrop samples a few short windows of the video with ffmpeg's cropdetect and
// returns the area to keep, or ok=false when there are no black bars worth removing
// (or detection failed, which is never fatal).
func (t *Tools) DetectCrop(ctx context.Context, src string, duration float64, w, h int) (Crop, bool) {
	ctx, cancel := context.WithTimeout(ctx, 120*time.Second)
	defer cancel()
	points := []float64{0.1, 0.3, 0.5, 0.7, 0.9}
	if duration < 120 {
		points = []float64{0.3, 0.7}
	}
	var found []Crop
	for _, p := range points {
		args := []string{"-hide_banner", "-nostdin", "-v", "info", "-ss", strconv.FormatFloat(duration*p, 'f', 0, 64), "-t", "8",
			"-i", src, "-map", "0:v:0", "-vf", "cropdetect=limit=24:round=2:reset=0", "-an", "-sn", "-dn", "-f", "null", "-"}
		cmd := exec.CommandContext(ctx, t.FFmpeg, args...)
		var errb bytes.Buffer
		cmd.Stderr = &errb
		if cmd.Run() != nil {
			if ctx.Err() != nil {
				return Crop{}, false
			}
			continue
		}
		if c, ok := lastCrop(errb.String()); ok {
			found = append(found, c)
		}
	}
	if len(found) < 2 {
		return Crop{}, false
	}
	u := unionCrop(found)
	if u.W <= 0 || u.H <= 0 || u.X < 0 || u.Y < 0 || u.X+u.W > w || u.Y+u.H > h {
		return Crop{}, false
	}
	if w-u.W < MinCropPixels && h-u.H < MinCropPixels {
		return Crop{}, false
	}
	u.W, u.H = u.W&^1, u.H&^1
	return u, true
}
