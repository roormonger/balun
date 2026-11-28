package testutil

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// RequireEncoders skips the test unless this ffmpeg can make and encode the sample videos
// (libx264 and libx265 are in most full builds, so no GPU is needed).
func RequireEncoders(t *testing.T, ffmpegPath string) {
	t.Helper()
	out, err := exec.Command(ffmpegPath, "-hide_banner", "-encoders").Output()
	if err != nil || !strings.Contains(string(out), "libx265") || !strings.Contains(string(out), "libx264") {
		t.Skip("this ffmpeg has no libx264/libx265")
	}
}

// MakeSampleVideo writes a short H.264 mkv to dir/name: 4 seconds, an English 5.1 AC-3
// track, a French stereo track and an English subtitle track. It returns the file's path.
func MakeSampleVideo(t *testing.T, ffmpegPath, dir, name string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	srt := filepath.Join(t.TempDir(), "s.srt")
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
	if out, err := exec.Command(ffmpegPath, args...).CombinedOutput(); err != nil {
		t.Fatalf("could not make a sample video: %v\n%s", err, out)
	}
	return src
}
