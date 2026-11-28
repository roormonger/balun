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

	"holytranscode/internal/ffmpeg"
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
func lastLines(s string, n int) string {
	var lines []string
	for _, l := range strings.Split(strings.ReplaceAll(s, "\r", ""), "\n") {
		if l = strings.TrimSpace(l); l != "" {
			lines = append(lines, l)
		}
	}
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, " | ")
}

// runFFmpeg runs ffmpeg with the given arguments (which must include "-progress pipe:1")
// and reports the fraction done (0..1) while it runs, judged by the output timestamp
// against durationSec. It stops when ctx is cancelled.
func runFFmpeg(ctx context.Context, ffmpegPath string, args []string, durationSec float64, onProgress func(float64)) error {
	name, full := lowPriority(ffmpegPath, args)
	cmd := exec.CommandContext(ctx, name, full...)
	stderr := &tailBuffer{}
	cmd.Stderr = stderr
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
	for sc.Scan() {
		line := sc.Text()
		if v, ok := strings.CutPrefix(line, "out_time_us="); ok && durationSec > 0 && onProgress != nil {
			if us, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64); err == nil && us >= 0 {
				f := float64(us) / 1e6 / durationSec
				if f > 1 {
					f = 1
				}
				onProgress(f)
			}
		}
	}
	if err := cmd.Wait(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		msg := ffmpeg.Explain(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return errors.New(msg)
	}
	return nil
}

// runCapture runs a program and returns its stderr tail on failure.
func runCapture(ctx context.Context, name string, args ...string) error {
	cmd := exec.CommandContext(ctx, name, args...)
	var errb bytes.Buffer
	cmd.Stderr = &errb
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if m := lastLines(errb.String(), 4); m != "" {
			return errors.New(m)
		}
		return err
	}
	if m := lastLines(errb.String(), 4); m != "" {
		return errors.New(m) // a clean decode prints nothing
	}
	return nil
}
