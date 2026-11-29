package pipeline

import (
	"context"
	"fmt"
	"math"
	"os"
	"strconv"

	"balun/internal/config"
	"balun/internal/ffmpeg"
)

// verify checks a finished output file before it is published (SPEC section 10).
// Any problem is returned as an error written for the user.
func verify(ctx context.Context, tools *ffmpeg.Tools, src *ffmpeg.Info, srcSize int64, out string, plan Plan, p config.Profile, opt Options, progress func(float64)) error {
	oi, err := tools.Probe(ctx, out)
	if err != nil {
		return fmt.Errorf("the result cannot be read back: %w", err)
	}
	outSize := int64(0)
	if st, err := os.Stat(out); err == nil {
		outSize = st.Size()
	}

	// Duration.
	tol := math.Max(2, src.Duration*0.005)
	if math.Abs(oi.Duration-src.Duration) > tol {
		return fmt.Errorf("the result is %.0f s long but the source is %.0f s", oi.Duration, src.Duration)
	}

	// Streams.
	nv := 0
	for _, s := range oi.Streams {
		if s.Type == "video" && !s.CoverArt {
			nv++
		}
	}
	oa, os_ := oi.Audio(), oi.Subtitles()
	switch {
	case nv != 1:
		return fmt.Errorf("the result has %d video streams instead of 1", nv)
	case len(oa) != len(plan.Audio):
		return fmt.Errorf("the result has %d audio tracks instead of %d", len(oa), len(plan.Audio))
	case len(os_) != len(plan.Subs)+len(plan.ExtSubs):
		return fmt.Errorf("the result has %d subtitle tracks instead of %d", len(os_), len(plan.Subs)+len(plan.ExtSubs))
	}

	// Video.
	ov := oi.MainVideo()
	if ov.Codec != plan.Video.Codec {
		return fmt.Errorf("the result's video is %s, not %s", ov.Codec, codecLabel(plan.Video.Codec))
	}
	if plan.Video.Encode {
		want := "yuv420p"
		if plan.Video.PixFmt == "p010le" {
			want = "yuv420p10le"
		}
		if ov.PixFmt != want {
			return fmt.Errorf("the result's pixel format is %s, expected %s", ov.PixFmt, want)
		}
		if plan.Video.HDR && ov.ColorTransfer != plan.Video.ColorTransfer {
			return fmt.Errorf("the HDR colour data was lost (transfer %q, expected %q)", ov.ColorTransfer, plan.Video.ColorTransfer)
		}
	}

	// Audio: every encoded track must be what we asked for.
	for i, a := range plan.Audio {
		if a.Mode != AudioEncode {
			continue
		}
		if oa[i].Channels != a.OutChannels || oa[i].Codec != a.OutCodec {
			return fmt.Errorf("audio track %d should be %s %s but is %d-channel %s", i+1, a.OutLayout, outCodecLabel(a.OutCodec), oa[i].Channels, oa[i].Codec)
		}
	}
	for i, a := range plan.Audio {
		if a.Default && !oa[i].Default {
			return fmt.Errorf("audio track %d should be the default track but is not", i+1)
		}
	}

	// Size.
	if err := sizeCheck(outSize, srcSize, plan, p.Verify); err != nil {
		return err
	}

	// Decode.
	return decodeCheck(ctx, tools, out, oi.Duration, p.Verify.FullDecode, useCUDA(p, opt), progress)
}

func decodeCheck(ctx context.Context, tools *ffmpeg.Tools, out string, dur float64, mode string, cuda bool, progress func(float64)) error {
	if mode == "off" {
		return nil
	}
	base := []string{"-hide_banner", "-nostdin", "-v", "error"}
	if cuda {
		base = append(base, "-hwaccel", "cuda")
	}
	tail := []string{"-i", out, "-map", "0:v:0", "-map", "0:a?", "-f", "null", "-"}
	run := func(extra ...string) error {
		args := append(append(append([]string{}, base...), extra...), tail...)
		if err := runCapture(ctx, tools.FFmpeg, args...); err != nil {
			return fmt.Errorf("the result does not decode cleanly: %w", err)
		}
		return nil
	}
	if mode == "sample" && dur > 240 {
		for i, at := range []float64{0.1, 0.5, 0.9} {
			if err := run("-ss", strconv.FormatFloat(dur*at, 'f', 0, 64), "-t", "60"); err != nil {
				return err
			}
			progress(float64(i+1) / 3)
		}
		return nil
	}
	if err := run(); err != nil {
		return err
	}
	progress(1)
	return nil
}

func humanBytes(n int64) string {
	units := []string{"B", "KiB", "MiB", "GiB", "TiB"}
	v := float64(n)
	i := 0
	for v >= 1024 && i < len(units)-1 {
		v /= 1024
		i++
	}
	if i == 0 {
		return fmt.Sprintf("%d B", n)
	}
	return fmt.Sprintf("%.1f %s", v, units[i])
}

// SizeError is a result that is not smaller than its source (or, for a copy, much larger).
type SizeError struct {
	Out, Src int64
	msg      string
}

func (e *SizeError) Error() string { return e.msg }

// Larger is how much bigger the result is than the source, in percent (negative when smaller).
func (e *SizeError) Larger() float64 {
	if e.Src <= 0 {
		return 0
	}
	return (float64(e.Out)/float64(e.Src) - 1) * 100
}

// sizeCheck looks at the size of a result. A result that is not worth having is a SizeError,
// unless the profile keeps larger results and this one is within its limit.
func sizeCheck(out, src int64, plan Plan, v config.Verify) error {
	var msg string
	if plan.Video.Encode {
		if float64(out) >= float64(src)*0.98 {
			msg = fmt.Sprintf("the result (%s) is not smaller than the source (%s)", humanBytes(out), humanBytes(src))
		}
	} else if float64(out) > float64(src)*1.05 {
		msg = fmt.Sprintf("the result (%s) is much larger than the source (%s)", humanBytes(out), humanBytes(src))
	}
	if msg == "" {
		return nil
	}
	e := &SizeError{Out: out, Src: src, msg: msg}
	if v.IfLarger == "keep" && (v.LargerLimit <= 0 || e.Larger() <= float64(v.LargerLimit)+1e-6) {
		return nil
	}
	return e
}
