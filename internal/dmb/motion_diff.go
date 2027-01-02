package dmb

import (
	"math"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type MotionWindow struct {
	StartFrame   int     `json:"start_frame"`
	EndFrame     int     `json:"end_frame"`
	StartS       float64 `json:"start_s"`
	EndS         float64 `json:"end_s"`
	DurationS    float64 `json:"duration_s"`
	PeakS        float64 `json:"peak_s"`
	EasingFamily string  `json:"easing_family"`
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *MotionWindow) SetDefaults() {
	v.EasingFamily = "static"
}

type MotionTiming struct {
	Duration float64 `json:"duration,required"`
	End      float64 `json:"end,required"`
	Peak     float64 `json:"peak,required"`
	Start    float64 `json:"start,required"`
}

type MotionMismatch struct {
	Max  float64 `json:"max,required"`
	Mean float64 `json:"mean,required"`
	Rest float64 `json:"rest,required"`
}

type MotionDiffReport struct {
	OK                bool           `json:"ok"`
	Mode              string         `json:"mode,required"`
	Fps               float64        `json:"fps,required"`
	OffsetS           float64        `json:"offset_s,required"`
	TimingErrorsS     MotionTiming   `json:"timing_errors_s,required"`
	Reference         MotionWindow   `json:"reference,required"`
	Candidate         MotionWindow   `json:"candidate,required"`
	ActivityCurveRmse float64        `json:"activity_curve_rmse,required"`
	RestJitter        float64        `json:"rest_jitter,required"`
	PixelMismatch     MotionMismatch `json:"pixel_mismatch,required"`
	Failures          []string       `json:"failures"`
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *MotionDiffReport) SetDefaults() {
	v.OK = true
}

// Frame slices borrow the decoder's contiguous grayscale output throughout.
func motionFraction(a, b []byte) float64 {
	if len(a) == 0 || len(a) != len(b) {
		return 1.0
	}
	changed := 0
	for i := range len(a) {
		x := a[i]
		y := b[i]
		var delta byte
		if x > y {
			delta = x - y
		} else {
			delta = y - x
		}
		if delta > 6 {
			changed++
		}
	}
	return float64(changed) / float64(len(a))
}

func motionActivity(frames []byte, size int) []float64 {
	var activity []float64
	end := len(frames) / size
	for i := 1; i < end; i++ {
		at := i * size
		activity = append(activity, motionFraction(frames[at-size:at], frames[at:at+size]))
	}
	return activity
}

func motionEasing(values []float64, total float64, peak int) string {
	if len(values) == 0 || total <= 1e-9 {
		return "static"
	}
	n := float64(len(values))
	mean := total / n
	var variance float64
	var weighted float64
	for i := range len(values) {
		weighted += (float64(i) + 0.5) / n * values[i]
		delta := values[i] - mean
		variance += delta * delta
	}
	v2 := math.Sqrt(variance / n)
	var v float64
	if mean > 1e-9 {
		v = mean
	} else {
		v = 1e-9
	}
	cv := v2 / v
	if cv < 0.22 {
		return "linear"
	}
	centroid := weighted / total
	position := (float64(peak) + 0.5) / n
	if centroid < 0.43 || position <= 0.30 {
		return "ease-out"
	}
	if centroid > 0.57 || position >= 0.70 {
		return "ease-in"
	}
	return "ease-in-out"
}

func motionCurve(values []float64, total float64) []float64 {
	curve := rt.Filled[float64](20, 0.0)
	if total <= 1e-9 {
		return curve
	}
	for bin := range len(curve) {
		lo := float64(bin) / 20.0 * float64(len(values))
		hi := float64(bin+1) / 20.0 * float64(len(values))
		i := int(lo)
		for i < len(values) && float64(i) < hi {
			x := float64(i)
			var start float64
			if x > lo {
				start = x
			} else {
				start = lo
			}
			var end float64
			if x+1.0 < hi {
				end = x + 1.0
			} else {
				end = hi
			}
			if end > start {
				curve[bin] += values[i] / total * (end - start)
			}
			i++
		}
	}
	return curve
}

func motionWindow(activity []float64, fps float64) (MotionWindow, []float64) {
	start := len(activity)
	end := 0
	peak := 0
	for i := range len(activity) {
		if activity[i] <= 0.002 {
			continue
		}
		if start == len(activity) {
			start = i
			peak = i
		}
		end = i + 1
		if activity[i] >= activity[peak] {
			peak = i
		}
	}
	if end == 0 {
		return MotionWindow{EasingFamily: "static"}, rt.Filled[float64](20, 0.0)
	}
	var total float64
	end2 := end
	for i := start; i < end2; i++ {
		total += activity[i]
	}
	window := MotionWindow{
		StartFrame:   start + 1,
		EndFrame:     end,
		StartS:       gapRound4(float64(start) / fps),
		EndS:         gapRound4(float64(end) / fps),
		DurationS:    gapRound4(float64(end-start) / fps),
		PeakS:        gapRound4((float64(peak) + 0.5) / fps),
		EasingFamily: motionEasing(activity[start:end], total, peak-start),
	}
	return window, motionCurve(activity[start:end], total)
}

func motionPixels(reference, candidate []byte, size int, a, b []float64, refStart, candStart int) (MotionMismatch, float64) {
	i := 0
	j := 0
	if refStart > 0 && candStart > 0 {
		if refStart > candStart {
			i = refStart - candStart
		} else {
			j = candStart - refStart
		}
	}
	var peak float64
	var total float64
	var rest float64
	var jitter float64
	count := 0
	still := 0
	for i <= len(a) && j <= len(b) {
		x := i * size
		y := j * size
		fraction := motionFraction(reference[x:x+size], candidate[y:y+size])
		if fraction > peak {
			peak = fraction
		}
		total += fraction
		count++
		if i == 0 && j == 0 || i > 0 && j > 0 && a[i-1] <= 0.002 && b[j-1] <= 0.002 {
			rest += fraction
			still++
		}
		if i < len(a) && j < len(b) && a[i] <= 0.002 && b[j] > jitter {
			jitter = b[j]
		}
		i++
		j++
	}
	return MotionMismatch{Max: gapRound4(peak), Mean: gapRound4(total / float64(max(1, count))), Rest: gapRound4(rest / float64(max(1, still)))}, gapRound4(jitter)
}

// Recover the rounding residual on half steps to match fixed-format decimals.
func motionSeconds(seconds float64, signed bool) string {
	n := math.Abs(seconds)
	var sign string
	if seconds < 0.0 {
		sign = "-"
	} else if signed {
		sign = "+"
	} else {
		sign = ""
	}
	if !rt.IsFinite(n) {
		return sign + "inf"
	}
	if n >= 1e16 {
		return sign + rewardMetricText(n) + ".000"
	}
	scaled := n * 1000.0
	rounded := math.RoundToEven(scaled)
	if math.Abs(rounded-scaled) == 0.5 {
		errorValue := n*512.0 - scaled + n*256.0 + n*128.0 + n*64.0 + n*32.0 + n*8.0
		if errorValue < 0.0 {
			rounded = scaled - 0.5
		}
		if errorValue > 0.0 {
			rounded = scaled + 0.5
		}
	}
	value := int(rounded)
	tail := strconv.Itoa(1000 + value%1000)
	return sign + strconv.Itoa(value/1000) + "." + tail[1:len(tail)]
}

func motionMismatches(report *MotionDiffReport) {
	if report.TimingErrorsS.Start > 0.08 {
		report.Failures = append(report.Failures, "start timing offset "+motionSeconds(report.OffsetS, true)+"s exceeds ±0.08s")
	}
	if report.TimingErrorsS.Duration > 0.08 {
		report.Failures = append(report.Failures, "duration error "+motionSeconds(report.TimingErrorsS.Duration, false)+"s exceeds 0.08s")
	}
	if report.Reference.EasingFamily != report.Candidate.EasingFamily {
		report.Failures = append(report.Failures, "easing family mismatch: ref="+report.Reference.EasingFamily+" vs cand="+report.Candidate.EasingFamily)
	}
	if report.ActivityCurveRmse > 0.08 {
		report.Failures = append(report.Failures, "activity curve RMSE "+gapSupportFixed(report.ActivityCurveRmse)+" exceeds 0.0800")
	}
	if report.RestJitter > 0.005 {
		report.Failures = append(report.Failures, "candidate moves while reference is at rest (jitter="+gapSupportFixed(report.RestJitter)+" > 0.0050)")
	}
	if report.Mode == "pixel" {
		if report.PixelMismatch.Rest > 0.005 {
			report.Failures = append(report.Failures, "at-rest pixel mismatch "+gapSupportFixed(report.PixelMismatch.Rest)+" exceeds 0.0050")
		}
		if report.PixelMismatch.Mean > 0.02 {
			report.Failures = append(report.Failures, "mean pixel mismatch "+gapSupportFixed(report.PixelMismatch.Mean)+" exceeds 0.0200")
		}
		if report.PixelMismatch.Max > 0.05 {
			report.Failures = append(report.Failures, "worst-frame pixel mismatch "+gapSupportFixed(report.PixelMismatch.Max)+" exceeds 0.0500")
		}
	}
	report.OK = len(report.Failures) == 0
}

func motionAnalyze(reference, candidate []byte, size int, fps float64, mode string) (MotionDiffReport, error) {
	if !rt.IsFinite(fps) || fps <= 0.0 {
		return MotionDiffReport{}, UsageError{Message: "fps must be finite and > 0 (got " + rewardMetricText(fps) + ")"}
	}
	if mode != "motion" && mode != "pixel" {
		return MotionDiffReport{}, UsageError{Message: "invalid mode " + simDebug(mode) + ` (expected "motion" or "pixel")`}
	}
	if size == 0 || len(reference)/size < 2 || len(candidate)/size < 2 {
		return MotionDiffReport{}, UsageError{Message: "both clips must contain at least 2 decoded frames"}
	}
	a := motionActivity(reference, size)
	b := motionActivity(candidate, size)
	refWin, refCurve := motionWindow(a, fps)
	candWin, candCurve := motionWindow(b, fps)
	offset := gapRound4(candWin.StartS - refWin.StartS)
	timing := MotionTiming{
		Start:    math.Abs(offset),
		End:      gapRound4(math.Abs(candWin.EndS - refWin.EndS)),
		Duration: gapRound4(math.Abs(candWin.DurationS - refWin.DurationS)),
		Peak:     gapRound4(math.Abs(candWin.PeakS - refWin.PeakS)),
	}
	var errorValue float64
	for i := range len(refCurve) {
		delta := refCurve[i] - candCurve[i]
		errorValue += delta * delta
	}
	pixelMismatch, restJitter := motionPixels(reference, candidate, size, a, b, refWin.StartFrame, candWin.StartFrame)
	report := MotionDiffReport{
		Mode:              mode,
		Fps:               fps,
		OffsetS:           offset,
		TimingErrorsS:     timing,
		Reference:         refWin,
		Candidate:         candWin,
		ActivityCurveRmse: gapRound4(math.Sqrt(errorValue / 20.0)),
		RestJitter:        restJitter,
		PixelMismatch:     pixelMismatch,
		OK:                true,
	}
	motionMismatches(&report)
	return report, nil
}

func motionDecode(h *Host, path string, fps float64) ([]byte, error) {
	found := doctorTool(h, "ffmpeg")
	if found == nil {
		return nil, UsageError{Message: "ffmpeg is required on PATH to decode video files"}
	}
	exe := *found
	cmd := sys.NewCommand(exe)
	filter := "fps=" + rewardMetricText(fps) + ",scale=320:180:flags=bilinear,format=gray"
	cmd.Args = []string{"-v", "error", "-i", path, "-vf", filter, "-f", "rawvideo", "-pix_fmt", "gray", "pipe:1"}
	out, err := f2pCapture(h, cmd)
	if err != nil {
		failure := err.(sys.IoError)
		return nil, UsageError{Message: "failed to run ffmpeg: " + gateMapError(failure.Kind)}
	}
	if out.Status != sys.ExitCode(0) {
		detail := rt.Trim(rt.Lossy(out.Stderr))
		return nil, UsageError{Message: "ffmpeg failed on " + path + ": " + detail}
	}
	return out.Stdout, nil
}

type MotionDiffOptions struct {
	Fps   float64
	Mode  string
	JSON  bool
	Paths []string
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *MotionDiffOptions) SetDefaults() {
	v.Fps = 25.0
	v.Mode = "motion"
}

func motionDiffOptions(args []string) (MotionDiffOptions, error) {
	opts := MotionDiffOptions{Fps: 25.0, Mode: "motion"}
	i := 0
	for i < len(args) {
		key := args[i]
		i++
		switch key {
		case "--fps":
			raw, ok := rt.At(args, i)
			if !ok {
				return MotionDiffOptions{}, UsageError{Message: "--fps requires a finite number > 0"}
			}
			i++
			v, _ := rt.ParseFloat(raw)
			opts.Fps = v
			if !rt.IsFinite(opts.Fps) || opts.Fps <= 0.0 {
				return MotionDiffOptions{}, UsageError{Message: "--fps must be finite and > 0 (got " + simDebug(raw) + ")"}
			}
		case "--mode":
			v, ok := rt.At(args, i)
			if !ok {
				return MotionDiffOptions{}, UsageError{Message: `--mode requires "motion" or "pixel"`}
			}
			opts.Mode = v
			i++
		case "--json":
			opts.JSON = true
		default:
			if !strings.HasPrefix(key, "-") {
				opts.Paths = append(opts.Paths, key)
			}
		}
	}
	if opts.Mode != "motion" && opts.Mode != "pixel" {
		return MotionDiffOptions{}, UsageError{Message: "invalid --mode " + simDebug(opts.Mode) + ` (expected "motion" or "pixel")`}
	}
	if len(opts.Paths) < 2 {
		return MotionDiffOptions{}, UsageError{Message: "requires <reference> <candidate> video paths"}
	}
	return opts, nil
}

func motionDiffRun(h *Host, args []string) (MotionDiffReport, bool, error) {
	opts, err := motionDiffOptions(args)
	if err != nil {
		return MotionDiffReport{}, false, err
	}
	a, err := motionDecode(h, opts.Paths[0], opts.Fps)
	if err != nil {
		return MotionDiffReport{}, false, err
	}
	b, err := motionDecode(h, opts.Paths[1], opts.Fps)
	if err != nil {
		return MotionDiffReport{}, false, err
	}
	report, err := motionAnalyze(a, b, 320*180, opts.Fps, opts.Mode)
	if err != nil {
		return MotionDiffReport{}, false, err
	}
	return report, opts.JSON, nil
}

func motionDiffText(report MotionDiffReport) string {
	var verdict string
	if report.OK {
		verdict = "PASS"
	} else {
		verdict = "FAIL"
	}
	a := rewardMetricText(report.Reference.DurationS)
	b := rewardMetricText(report.Candidate.DurationS)
	var text strings.Builder
	text.WriteString("motion_diff [" + verdict + "]: ref=" + report.Reference.EasingFamily + " (" + a + "s) vs cand=" + report.Candidate.EasingFamily + " (" + b + "s) · offset=" + motionSeconds(report.OffsetS, true) + "s · curve_rmse=" + gapSupportFixed(report.ActivityCurveRmse) + "\n")
	for _, problem := range report.Failures {
		text.WriteString("  - " + problem + "\n")
	}
	return text.String()
}

func motionDiffCLI(h *Host, args []string) (byte, error) {
	v, err := gateUsage(h, "motion-diff", args, "<REF> <CAND> [--fps FPS] [--mode motion|pixel] [--json]", []string{"--json"}, []string{"--fps", "--mode"})
	if err != nil {
		return 0, err
	}
	if v != nil {
		return *v, nil
	}
	report, json, err := motionDiffRun(h, args)
	if err != nil {
		failure := err.(UsageError)
		h.Stdio.Eprintln("motion-diff error: " + failure.Message)
		return 2, nil
	}
	var v2 []byte
	if json {
		v2 = []byte(prettyJSON(jsonx.Encode(report)) + "\n")
	} else {
		v2 = []byte(motionDiffText(report))
	}
	if err := h.Stdio.Write(v2); err != nil {
		return 0, err
	}
	if report.OK {
		return 0, nil
	}
	return 1, nil
}
