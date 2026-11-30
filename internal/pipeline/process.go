package pipeline

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"balun/internal/config"
	"balun/internal/ffmpeg"
	"balun/internal/fsutil"
	"balun/internal/store"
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
	// OnHeadline is called once the plan is made, with one line saying what the encode does.
	OnHeadline func(headline string)
	// Log receives the processing flow, one line at a time (optional). Levels are the
	// store.Level* constants.
	Log func(level, stage, msg string)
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
	// SkipNote, when set, says why a skip happened in more words than SkipText.
	SkipNote string
	// The tracks of the source that the result does not have.
	AudioRemoved, SubsRemoved int
	// ExternalKeep are the external subtitle files to copy beside the published result.
	ExternalKeep []ExternalSub
	// SrcInfo and OutInfo are what ffprobe found in the source and in the verified result.
	SrcInfo, OutInfo *ffmpeg.Info
}

func (r Request) progress(f float64, stage string) {
	if r.OnProgress != nil {
		r.OnProgress(f, stage)
	}
}

func (r Request) log(level, stage, format string, args ...any) {
	if r.Log != nil {
		r.Log(level, stage, fmt.Sprintf(format, args...))
	}
}

// describeSource is a one-line summary of what ffprobe found.
func describeSource(info *ffmpeg.Info) string {
	parts := []string{info.Container, formatDuration(info.Duration)}
	if v := info.MainVideo(); v != nil {
		d := fmt.Sprintf("video %s %dx%d %d-bit", v.Codec, v.Width, v.Height, v.BitDepth)
		switch {
		case v.DolbyVision:
			d += " Dolby Vision"
		case v.HDR10():
			d += " HDR10"
		}
		parts = append(parts, d)
	}
	var au []string
	for _, a := range info.Audio() {
		au = append(au, fmt.Sprintf("%s %dch %s", a.Lang, a.Channels, a.Codec))
	}
	if len(au) > 0 {
		parts = append(parts, "audio: "+strings.Join(au, ", "))
	}
	if n := len(info.Subtitles()); n > 0 {
		parts = append(parts, fmt.Sprintf("%d subtitle track%s", n, map[bool]string{true: "", false: "s"}[n == 1]))
	}
	return strings.Join(parts, " · ")
}

func formatDuration(sec float64) string {
	d := time.Duration(sec * float64(time.Second)).Round(time.Second)
	h, m, s := int(d.Hours()), int(d.Minutes())%60, int(d.Seconds())%60
	switch {
	case h > 0:
		return fmt.Sprintf("%dh%02dm%02ds", h, m, s)
	case m > 0:
		return fmt.Sprintf("%dm%02ds", m, s)
	}
	return fmt.Sprintf("%ds", s)
}

// quoteArgs renders a command line for the log, quoting what needs it.
func quoteArgs(name string, args []string) string {
	parts := []string{name}
	for _, a := range args {
		if a == "" || strings.ContainsAny(a, " \t\"'|()&;*") {
			a = strconv.Quote(a)
		}
		parts = append(parts, a)
	}
	return strings.Join(parts, " ")
}

// Process probes, plans, encodes and verifies one file. It writes only inside JobDir.
// A skipped file (Dolby Vision, nothing to change, ...) returns Skipped with no output.
func Process(ctx context.Context, tools *ffmpeg.Tools, req Request) (Result, error) {
	var res Result
	st, err := os.Stat(req.Src)
	if err != nil {
		req.log(store.LevelError, "probe", "cannot read the source file: %v", err)
		return res, fmt.Errorf("cannot read the source file: %w", err)
	}
	res.SrcSize = st.Size()

	req.progress(0, "probing")
	req.log(store.LevelInfo, "probe", "reading %s (%s)", filepath.Base(req.Src), humanBytes(res.SrcSize))
	info, err := tools.Probe(ctx, req.Src)
	if err != nil {
		req.log(store.LevelError, "probe", "%v", err)
		return res, err
	}
	req.log(store.LevelInfo, "probe", "%s", describeSource(info))

	var ext []ExternalSub
	if req.Profile.Subtitles.External != "ignore" {
		ext = FindExternalSubs(req.Src)
		if len(ext) > 0 {
			req.log(store.LevelInfo, "probe", "%d external subtitle file(s) found next to it", len(ext))
		}
	}
	plan := MakePlanWith(info, req.Profile, ext)
	if v := info.MainVideo(); v != nil && !plan.Skip && plan.Video.Encode && req.Profile.Video.CropBars && info.Duration > 0 {
		req.progress(0, "detecting black bars")
		if c, ok := tools.DetectCrop(ctx, req.Src, info.Duration, v.Width, v.Height); ok {
			plan.Video.Crop = c.Filter()
			req.log(store.LevelInfo, "plan", "black bars found: %dx%d becomes %dx%d", v.Width, v.Height, c.W, c.H)
		} else if ctx.Err() == nil {
			req.log(store.LevelInfo, "plan", "no black bars worth cropping")
		}
	}
	if plan.Video.ToneMap && !tools.Capabilities().ToneMap {
		err := errors.New("this ffmpeg build has no zscale/tonemap filters, so HDR cannot be tone-mapped (turn that option off or use a full ffmpeg build)")
		req.log(store.LevelError, "plan", "%v", err)
		return res, err
	}
	res.Plan = plan
	res.AudioRemoved, res.SubsRemoved = plan.Removed(info)
	if req.OnHeadline != nil && !plan.Skip {
		req.OnHeadline(plan.Headline())
	}
	for _, l := range plan.Describe() {
		req.log(store.LevelInfo, "plan", "%s", l)
	}
	if plan.Skip {
		res.Skipped, res.SkipReason = true, plan.SkipReason
		return res, nil
	}
	if plan.Video.Encode {
		id, _ := effectiveEncoder(req.Profile, req.Opt)
		if c := tools.Capabilities(); !c.HasEncoder(id) {
			err := fmt.Errorf("this ffmpeg build has no %s encoder, so the profile's video encoder cannot be used", id)
			req.log(store.LevelError, "plan", "%v", err)
			return res, err
		}
	}
	res.OutName = OutputName(req.Src, req.Profile.Video)
	req.log(store.LevelInfo, "plan", "output file name: %s", res.OutName)

	if err := os.MkdirAll(req.JobDir, 0o755); err != nil {
		req.log(store.LevelError, "encode", "cannot create the working folder %s: %v", req.JobDir, err)
		return res, fmt.Errorf("cannot create the working folder: %w", err)
	}
	fail := func(err error) (Result, error) {
		_ = os.RemoveAll(req.JobDir)
		return res, err
	}
	if free := fsutil.Stat(req.JobDir).FreeBytes; free >= 0 && free < res.SrcSize {
		err := fmt.Errorf("not enough free space in the working folder (needs about %s, has %s)", humanBytes(res.SrcSize), humanBytes(free))
		req.log(store.LevelError, "encode", "%v", err)
		return fail(err)
	}

	dst := filepath.Join(req.JobDir, res.OutName)
	totalFrames := 0.0
	if v := info.MainVideo(); v != nil && v.FPS > 0 {
		totalFrames = v.FPS * info.Duration
	}
	for _, l := range plan.Steps(info) {
		req.log(store.LevelInfo, "encode", "%s", l)
	}
	encodeFrac := 0.92 // the encode fills this much of the bar, verification the rest
	run := func(hw bool) error {
		opt := req.Opt
		opt.HWDecode = hw
		args := BuildArgs(req.Src, dst, plan, req.Profile, opt)
		req.log(store.LevelInfo, "encode", "%s", quoteArgs("ffmpeg", args))
		began := time.Now()
		mark := 0.25
		var stop func(string) bool
		if hw {
			stop = hwDecodeBroken // the GPU cannot decode this video: do not wait for the whole file to fail
		}
		err := runFFmpegWatch(ctx, tools.FFmpeg, args, info.Duration, totalFrames, func(f float64) {
			req.progress(f*encodeFrac, "encoding")
			if f >= mark && mark < 1 {
				el := time.Since(began)
				speed := ""
				if el > 0 {
					speed = fmt.Sprintf(", %.1f× real time", f*info.Duration/el.Seconds())
				}
				req.log(store.LevelInfo, "encode", "%.0f%% done after %s%s", mark*100, el.Round(time.Second), speed)
				mark += 0.25
			}
		}, stop)
		if err == nil {
			el := time.Since(began).Round(time.Second)
			req.log(store.LevelInfo, "encode", "ffmpeg finished in %s", el)
		}
		return err
	}
	started := time.Now()
	srcCodec := ""
	if v := info.MainVideo(); v != nil {
		srcCodec = v.Codec
	}
	res.UsedHWDecode = plan.Video.Encode && useCUDA(req.Profile, req.Opt) && !cudaFailed(srcCodec)
	encID, standIn := effectiveEncoder(req.Profile, req.Opt)
	switch {
	case !plan.Video.Encode:
		req.log(store.LevelInfo, "encode", "the video is copied, not re-encoded")
	case standIn:
		req.log(store.LevelWarn, "encode", "using the software encoder (%s) instead of the GPU: for development only", encID)
	case res.UsedHWDecode:
		req.log(store.LevelInfo, "encode", "decoding with CUDA, encoding with %s", encID)
	default:
		req.log(store.LevelInfo, "encode", "decoding in software, encoding with %s", encID)
	}
	req.progress(0, "encoding")
	err = run(res.UsedHWDecode)
	if err != nil && res.UsedHWDecode && ctx.Err() == nil {
		// CUDA decoding fails on some sources (a codec the card cannot decode, odd 10-bit), and
		// sometimes only after ffmpeg has gone through the whole file: try software decoding once,
		// and do not try CUDA again for this codec.
		noteCUDAFailed(srcCodec)
		req.log(store.LevelWarn, "encode", "CUDA decoding failed after %s: %v", time.Since(started).Round(time.Second), err)
		req.log(store.LevelWarn, "encode", "trying again with software decoding")
		_ = os.Remove(dst)
		res.UsedHWDecode = false
		err = run(false)
	}
	if err != nil {
		if ctx.Err() != nil {
			req.log(store.LevelWarn, "encode", "stopped")
			_ = os.RemoveAll(req.JobDir)
			return res, ctx.Err()
		}
		var re *runError
		if errors.As(err, &re) {
			for _, l := range strings.Split(re.tail, "\n") {
				if l = strings.TrimSpace(l); l != "" {
					req.log(store.LevelError, "encode", "ffmpeg: %s", l)
				}
			}
		}
		req.log(store.LevelError, "encode", "ffmpeg failed: %v", err)
		return fail(fmt.Errorf("ffmpeg failed: %w", err))
	}

	req.progress(encodeFrac, "verifying")
	req.log(store.LevelInfo, "verify", "checking the result (decode mode: %s)", req.Profile.Verify.FullDecode)
	if err := verify(ctx, tools, info, res.SrcSize, dst, plan, req.Profile, req.Opt, func(f float64) {
		req.progress(encodeFrac+(1-encodeFrac)*f, "verifying")
	}); err != nil {
		if ctx.Err() != nil {
			req.log(store.LevelWarn, "verify", "stopped")
			_ = os.RemoveAll(req.JobDir)
			return res, ctx.Err()
		}
		var se *SizeError
		if errors.As(err, &se) && req.Profile.Verify.IfLarger != "fail" {
			// The profile says to use the original instead of a result that is not smaller.
			res.Skipped, res.SkipReason = true, SkipLarger
			res.SkipNote = fmt.Sprintf("the result was %s, so the original is kept", sizeWords(se))
			req.log(store.LevelInfo, "verify", "%s (%s against %s)", res.SkipNote, humanBytes(se.Out), humanBytes(se.Src))
			_ = os.RemoveAll(req.JobDir)
			return res, nil
		}
		req.log(store.LevelError, "verify", "the result failed its checks: %v", err)
		return fail(err)
	}
	if res.SrcSize > 0 {
		if st, err := os.Stat(dst); err == nil && float64(st.Size()) >= float64(res.SrcSize)*0.98 {
			req.log(store.LevelWarn, "verify", "the result is not smaller than the source (%s against %s); the profile keeps it", humanBytes(st.Size()), humanBytes(res.SrcSize))
		}
	}
	out, err := os.Stat(dst)
	if err != nil {
		req.log(store.LevelError, "verify", "the result file is missing")
		return fail(errors.New("the result file is missing"))
	}
	res.OutSize = out.Size()
	res.SrcInfo = info
	if oi, err := tools.Probe(ctx, dst); err == nil {
		res.OutInfo = oi
	}
	req.log(store.LevelInfo, "verify", "passed: duration, tracks, codec, size (%s, %s) and decode all check out",
		humanBytes(res.OutSize), savedText(res.SrcSize, res.OutSize))
	res.TempPath = dst
	res.ExternalKeep = plan.ExtKeep
	req.progress(1, "done")
	return res, nil
}

// sizeWords says how a result compares with its source: "5% larger" or "1% smaller".
func sizeWords(e *SizeError) string {
	l := e.Larger()
	if l >= 0 {
		return fmt.Sprintf("%.0f%% larger than the source", l)
	}
	return fmt.Sprintf("only %.0f%% smaller than the source", -l)
}

func savedText(src, out int64) string {
	if src <= 0 {
		return "size unknown"
	}
	pct := int((1 - float64(out)/float64(src)) * 100)
	if pct >= 0 {
		return fmt.Sprintf("%d%% smaller", pct)
	}
	return fmt.Sprintf("%d%% larger", -pct)
}

// codecs the GPU failed to decode in this run; CUDA is not tried for them again.
var (
	cudaMu  sync.Mutex
	cudaBad = map[string]bool{}
)

func cudaFailed(codec string) bool {
	cudaMu.Lock()
	defer cudaMu.Unlock()
	return codec != "" && cudaBad[codec]
}

func noteCUDAFailed(codec string) {
	if codec == "" {
		return
	}
	cudaMu.Lock()
	cudaBad[codec] = true
	cudaMu.Unlock()
}
