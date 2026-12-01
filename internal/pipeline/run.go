package pipeline

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"balun/internal/ffmpeg"
)

// tailBuffer keeps the last bytes written to it (ffmpeg's error explanation is at the end).
type tailBuffer struct {
	mu  sync.Mutex
	buf []byte
}

const tailMax = 16 << 10

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.buf = append(t.buf, p...)
	if len(t.buf) > tailMax {
		t.buf = t.buf[len(t.buf)-tailMax:]
	}
	return len(p), nil
}

func (t *tailBuffer) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return string(t.buf)
}

// lastLines keeps the final few non-empty lines of ffmpeg's stderr.
func lastLines(s string, n int, sep ...string) string {
	joiner := " | "
	if len(sep) > 0 {
		joiner = sep[0]
	}
	var lines []string
	for _, l := range strings.Split(strings.ReplaceAll(s, "\r", ""), "\n") {
		if l = strings.TrimSpace(l); l != "" {
			lines = append(lines, l)
		}
	}
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, joiner)
}

// runError is an ffmpeg failure: msg is the short explanation and tail the last lines it printed.
type runError struct {
	msg  string
	tail string
}

func (e *runError) Error() string { return e.msg }

// runFFmpeg runs ffmpeg with the given arguments (which must include "-progress pipe:1")
// and reports the fraction done (0..1) while it runs. It is judged by the output timestamp
// against durationSec, and by the frames encoded against totalFrames (0 when unknown),
// whichever is further: the timestamp can stand still for minutes while the muxer waits for a
// sparse stream (many subtitle tracks), but the frame count keeps moving. It stops when ctx is cancelled.
func runFFmpeg(ctx context.Context, ffmpegPath string, args []string, durationSec, totalFrames float64, onProgress func(float64)) error {
	return runFFmpegWatch(ctx, ffmpegPath, args, durationSec, totalFrames, onProgress, nil)
}

// hwDecodeBroken says whether ffmpeg's messages show that the GPU cannot decode this video. ffmpeg
// keeps going after printing them, failing every packet, and gives up only at the end of the file.
func hwDecodeBroken(stderr string) bool {
	for _, m := range []string{
		"doesn't support hardware accelerated",
		"Hardware is lacking required capabilities",
		"hwaccel initialisation returned error",
		"Failed setup for format cuda",
	} {
		if strings.Contains(stderr, m) {
			return true
		}
	}
	return false
}

// runFFmpegWatch is runFFmpeg that also stops ffmpeg as soon as stop(stderr so far) says so, which
// is then reported as a failure with what ffmpeg had said.
func runFFmpegWatch(ctx context.Context, ffmpegPath string, args []string, durationSec, totalFrames float64, onProgress func(float64), stop func(stderr string) bool) error {
	cctx, cancelRun := context.WithCancel(ctx)
	defer cancelRun()
	name, full := lowPriority(ffmpegPath, args)
	cmd := exec.CommandContext(cctx, name, full...)
	stderr := &tailBuffer{}
	cmd.Stderr = stderr
	var stopped atomic.Bool
	if stop != nil {
		go func() {
			t := time.NewTicker(500 * time.Millisecond)
			defer t.Stop()
			for {
				select {
				case <-cctx.Done():
					return
				case <-t.C:
					if stop(stderr.String()) {
						stopped.Store(true)
						cancelRun()
						return
					}
				}
			}
		}()
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return errors.New("ffmpeg was not found")
		}
		return err
	}
	sc := bufio.NewScanner(stdout)
	best := 0.0
	report := func(f float64) {
		if f > 1 {
			f = 1
		}
		if f > best && onProgress != nil {
			best = f
			onProgress(f)
		}
	}
	for sc.Scan() {
		line := sc.Text()
		if v, ok := strings.CutPrefix(line, "out_time_us="); ok && durationSec > 0 {
			if us, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64); err == nil && us >= 0 {
				report(float64(us) / 1e6 / durationSec)
			}
		} else if v, ok := strings.CutPrefix(line, "frame="); ok && totalFrames > 0 {
			if n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64); err == nil && n >= 0 {
				report(float64(n) / totalFrames)
			}
		}
	}
	if err := cmd.Wait(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		tail := stderr.String()
		if stopped.Load() {
			return &runError{msg: "ffmpeg was stopped early: " + lastLines(tail, 3), tail: lastLines(tail, 12, "\n")}
		}
		msg := ffmpeg.Explain(tail)
		if msg == "" {
			msg = err.Error()
		}
		return &runError{msg: msg, tail: lastLines(tail, 12, "\n")}
	}
	return nil
}

// runCapture runs a program and returns its stderr tail on failure.
func runCapture(ctx context.Context, name string, args ...string) error {
	cmd := exec.CommandContext(ctx, name, args...)
	var errb bytes.Buffer
	cmd.Stderr = &errb
	err := cmd.Run()
	if err != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	m := lastLines(dropMuxerTimestampNoise(errb.String()), 4)
	if m != "" {
		return errors.New(m) // a clean decode prints nothing
	}
	return err
}

// dropMuxerTimestampNoise removes the "non monotonically increasing dts" complaints that the
// throwaway null muxer makes about the container's own timestamps (two frames rounded to the
// same millisecond, typically at the very start). They say nothing about whether the streams
// decode, and a stream copy keeps them exactly as the source had them.
func dropMuxerTimestampNoise(s string) string {
	var keep []string
	for _, l := range strings.Split(strings.ReplaceAll(s, "\r", ""), "\n") {
		if strings.HasPrefix(l, "[null @") && strings.Contains(l, "non monotonically increasing dts") {
			continue
		}
		keep = append(keep, l)
	}
	return strings.Join(keep, "\n")
}
