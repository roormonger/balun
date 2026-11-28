package pipeline

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"holytranscode/internal/config"
	"holytranscode/internal/ffmpeg"
	"holytranscode/internal/fsutil"
)

// Request is one file to process.
type Request struct {
	Src string
	// JobDir is a folder for this job's temporary files (created here, removed on failure).
	JobDir  string
	Profile config.Profile
	Opt     Options
	// OnProgress reports the overall fraction done (0..1) and the current stage.
	OnProgress func(frac float64, stage string)
}

// Result is what Process produced.
type Result struct {
	Skipped    bool
	SkipReason string
	TempPath   string // the verified output, inside JobDir; the caller publishes it
	OutName    string // the final file name
	SrcSize    int64
	OutSize    int64
	Plan       Plan
	// UsedHWDecode says whether the CUDA decoder was used (false after a fallback).
	UsedHWDecode bool
}

func (r Request) progress(f float64, stage string) {
	if r.OnProgress != nil {
		r.OnProgress(f, stage)
	}
}

// Process probes, plans, encodes and verifies one file. It writes only inside JobDir.
// A skipped file (Dolby Vision, nothing to change, ...) returns Skipped with no output.
func Process(ctx context.Context, tools *ffmpeg.Tools, req Request) (Result, error) {
	var res Result
	st, err := os.Stat(req.Src)
	if err != nil {
		return res, fmt.Errorf("cannot read the source file: %w", err)
	}
	res.SrcSize = st.Size()

	req.progress(0, "probing")
	info, err := tools.Probe(ctx, req.Src)
	if err != nil {
		return res, err
	}
	plan := MakePlan(info, req.Profile)
	res.Plan = plan
	if plan.Skip {
		res.Skipped, res.SkipReason = true, plan.SkipReason
		return res, nil
	}
	res.OutName = OutputName(req.Src)

	if err := os.MkdirAll(req.JobDir, 0o755); err != nil {
		return res, fmt.Errorf("cannot create the working folder: %w", err)
	}
	fail := func(err error) (Result, error) {
		_ = os.RemoveAll(req.JobDir)
		return res, err
	}
	if free := fsutil.Stat(req.JobDir).FreeBytes; free >= 0 && free < res.SrcSize {
		return fail(fmt.Errorf("not enough free space in the working folder (needs about %s, has %s)", humanBytes(res.SrcSize), humanBytes(free)))
	}

	dst := filepath.Join(req.JobDir, res.OutName)
	encodeFrac := 0.92 // the encode fills this much of the bar, verification the rest
	run := func(hw bool) error {
		opt := req.Opt
		opt.HWDecode = hw
		return runFFmpeg(ctx, tools.FFmpeg, BuildArgs(req.Src, dst, plan, req.Profile, opt), info.Duration, func(f float64) {
			req.progress(f*encodeFrac, "encoding")
		})
	}
	started := time.Now()
	res.UsedHWDecode = req.Opt.HWDecode && req.Opt.Encoder != EncoderSoftware && plan.Video.Encode
	req.progress(0, "encoding")
	err = run(res.UsedHWDecode)
	if err != nil && res.UsedHWDecode && ctx.Err() == nil && time.Since(started) < 90*time.Second {
		// CUDA decoding fails on some sources (old codecs, odd 10-bit): try software decoding once.
		_ = os.Remove(dst)
		res.UsedHWDecode = false
		err = run(false)
	}
	if err != nil {
		if ctx.Err() != nil {
			_ = os.RemoveAll(req.JobDir)
			return res, ctx.Err()
		}
		return fail(fmt.Errorf("ffmpeg failed: %w", err))
	}

	req.progress(encodeFrac, "verifying")
	if err := verify(ctx, tools, info, res.SrcSize, dst, plan, req.Profile, req.Opt, func(f float64) {
		req.progress(encodeFrac+(1-encodeFrac)*f, "verifying")
	}); err != nil {
		if ctx.Err() != nil {
			_ = os.RemoveAll(req.JobDir)
			return res, ctx.Err()
		}
		return fail(err)
	}
	if out, err := os.Stat(dst); err == nil {
		res.OutSize = out.Size()
	} else {
		return fail(errors.New("the result file is missing"))
	}
	res.TempPath = dst
	req.progress(1, "done")
	return res, nil
}
