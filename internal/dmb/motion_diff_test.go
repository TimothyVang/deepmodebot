package dmb

import (
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_MotionDiff_MotionDiffIdentifiesMatchingEaseOutAndADelayedLinearClip(t *testing.T) {
	refClip := []byte(nil)
	pixels := rt.Filled[byte](100, 0)
	refClip = append(refClip, pixels...)
	steps := []int{50, 30, 15, 5, 0, 0}
	for _, step := range steps {
		for i := range step {
			pixels[i] += 30
		}
		refClip = append(refClip, pixels...)
	}
	pass, err := motionAnalyze(refClip, refClip, 100, 25.0, "pixel")
	if err != nil {
		t.Fatal(err)
	}
	if !(pass.OK && pass.Reference.EasingFamily == "ease-out") {
		t.Fatal("assert failed: !(pass.OK && pass.Reference.EasingFamily == \"ease-out\")")
	}
	if !(pass.Reference.StartFrame == 1 && pass.Reference.EndFrame == 4) {
		t.Fatal("assert failed: !(pass.Reference.StartFrame == 1 && pass.Reference.EndFrame == 4)")
	}
	if !(pass.Reference.DurationS == 0.16 && pass.Reference.PeakS == 0.02) {
		t.Fatal("assert failed: !(pass.Reference.DurationS == 0.16 && pass.Reference.PeakS == 0.02)")
	}
	if motionDiffText(pass) != "motion_diff [PASS]: ref=ease-out (0.16s) vs cand=ease-out (0.16s) · offset=+0.000s · curve_rmse=0.0000\n" {
		t.Fatal("assert failed: motionDiffText(pass) != \"motion_diff [PASS]: ref=ease-out (0.16s) vs cand=ease-out (0.16s) · offset=+0.000s · curve_rmse=0.0000\\n\"")
	}
	slow := []byte(nil)
	next := rt.Filled[byte](100, 0)
	for range 5 {
		slow = append(slow, next...)
	}
	for range 8 {
		for i := range 20 {
			next[i] += 30
		}
		slow = append(slow, next...)
	}
	diff, err := motionAnalyze(refClip, slow, 100, 25.0, "motion")
	if err != nil {
		t.Fatal(err)
	}
	if !(!diff.OK && diff.Candidate.EasingFamily == "linear" && diff.OffsetS == 0.16) {
		t.Fatal("assert failed: !(!diff.OK && diff.Candidate.EasingFamily == \"linear\" && diff.OffsetS == 0.16)")
	}
	if !slices.Contains(diff.Failures, "easing family mismatch: ref=ease-out vs cand=linear") {
		t.Fatal("assert failed: !slices.Contains(diff.Failures, \"easing family mismatch: ref=ease-out vs cand=linear\")")
	}
	if !slices.Contains(diff.Failures, "start timing offset +0.160s exceeds ±0.08s") {
		t.Fatal("assert failed: !slices.Contains(diff.Failures, \"start timing offset +0.160s exceeds ±0.08s\")")
	}
	if !slices.Contains(diff.Failures, "duration error 0.160s exceeds 0.08s") {
		t.Fatal("assert failed: !slices.Contains(diff.Failures, \"duration error 0.160s exceeds 0.08s\")")
	}
	if strings.Contains(jsonx.Encode(diff), "curve_20") {
		t.Fatal("assert failed: strings.Contains(jsonx.Encode(diff), \"curve_20\")")
	}
}

func Test_MotionDiff_MotionDiffComparesAlignedPixelsSeparatelyFromTimingAndRestJitter(t *testing.T) {
	early := []byte{0, 255, 255}
	late := []byte{0, 0, 0, 255, 255}
	forward, err := motionAnalyze(early, late, 1, 25.0, "pixel")
	if err != nil {
		t.Fatal(err)
	}
	reverse, err := motionAnalyze(late, early, 1, 25.0, "pixel")
	if err != nil {
		t.Fatal(err)
	}
	if !(forward.OK && reverse.OK && forward.OffsetS == 0.08 && reverse.OffsetS == -0.08) {
		t.Fatal("assert failed: !(forward.OK && reverse.OK && forward.OffsetS == 0.08 && reverse.OffsetS == -0.08)")
	}
	if !(forward.PixelMismatch.Max == 0.0 && reverse.RestJitter == 0.0) {
		t.Fatal("assert failed: !(forward.PixelMismatch.Max == 0.0 && reverse.RestJitter == 0.0)")
	}
	dark := []byte{0, 0, 0}
	light := []byte{250, 255, 249}
	motion, err := motionAnalyze(dark, light, 1, 25.0, "motion")
	if err != nil {
		t.Fatal(err)
	}
	pixel, err := motionAnalyze(dark, light, 1, 25.0, "pixel")
	if err != nil {
		t.Fatal(err)
	}
	if !(motion.OK && motion.Reference.EasingFamily == "static") {
		t.Fatal("assert failed: !(motion.OK && motion.Reference.EasingFamily == \"static\")")
	}
	if !(!pixel.OK && len(pixel.Failures) == 3 && pixel.PixelMismatch.Rest == 1.0) {
		t.Fatal("assert failed: !(!pixel.OK && len(pixel.Failures) == 3 && pixel.PixelMismatch.Rest == 1.0)")
	}
	moving, err := motionAnalyze(dark, early, 1, 25.0, "motion")
	if err != nil {
		t.Fatal(err)
	}
	if !(!moving.OK && moving.RestJitter == 1.0) {
		t.Fatal("assert failed: !(!moving.OK && moving.RestJitter == 1.0)")
	}
}

func Test_MotionDiff_MotionDiffValidatesArgumentsAndRejectsIncompleteClips(t *testing.T) {
	for _, bad := range []string{"0", "-1", "NaN", "inf", "abc"} {
		if rt.Try(motionDiffOptions([]string{"a.mp4", "b.mp4", "--fps", bad})).Err == nil {
			t.Fatal("assert failed: rt.Try(motionDiffOptions([]string{\"a.mp4\", \"b.mp4\", \"--fps\", bad})).Err == nil")
		}
	}
	if rt.Try(motionDiffOptions([]string{"a.mp4", "b.mp4", "--mode", "invalid"})).Err == nil {
		t.Fatal("assert failed: rt.Try(motionDiffOptions([]string{\"a.mp4\", \"b.mp4\", \"--mode\", \"invalid\"})).Err == nil")
	}
	valid, err := motionDiffOptions([]string{"--fps", "29.97", "a.mp4", "--json", "b.mp4", "--mode", "pixel"})
	if err != nil {
		t.Fatal(err)
	}
	if !(valid.Fps == 29.97 && valid.Mode == "pixel" && valid.JSON) {
		t.Fatal("assert failed: !(valid.Fps == 29.97 && valid.Mode == \"pixel\" && valid.JSON)")
	}
	frames := []byte{0, 255}
	if rt.Try(motionAnalyze(frames, frames, 1, 0.0, "motion")).Err == nil {
		t.Fatal("assert failed: rt.Try(motionAnalyze(frames, frames, 1, 0.0, \"motion\")).Err == nil")
	}
	if rt.Try(motionAnalyze(frames, frames, 1, 25.0, "bogus")).Err == nil {
		t.Fatal("assert failed: rt.Try(motionAnalyze(frames, frames, 1, 25.0, \"bogus\")).Err == nil")
	}
	if rt.Try(motionAnalyze(frames, frames, 2, 25.0, "motion")).Err == nil {
		t.Fatal("assert failed: rt.Try(motionAnalyze(frames, frames, 2, 25.0, \"motion\")).Err == nil")
	}
}

func Test_MotionDiff_MotionDiffResamplesActivityWithUnitMassAndSelectsTheLastTiedPeak(t *testing.T) {
	linear, curve := motionWindow([]float64{0.002, 0.9, 0.9, 0.9, 0.002}, 25.0)
	if !(linear.EasingFamily == "linear" && linear.StartFrame == 2 && linear.EndFrame == 4) {
		t.Fatal("assert failed: !(linear.EasingFamily == \"linear\" && linear.StartFrame == 2 && linear.EndFrame == 4)")
	}
	if linear.PeakS != 0.14 {
		t.Fatal("assert failed: linear.PeakS != 0.14")
	}
	var total float64
	for _, bin := range curve {
		if !(math.Abs(bin-0.05) < 1e-9) {
			t.Fatal("assert failed: !(math.Abs(bin - 0.05) < 1e-9)")
		}
		total += bin
	}
	if !(math.Abs(total-1.0) < 1e-9) {
		t.Fatal("assert failed: !(math.Abs(total - 1.0) < 1e-9)")
	}
	accelerating, _ := motionWindow([]float64{0.05, 0.1, 0.2, 0.65}, 25.0)
	centered, _ := motionWindow([]float64{0.05, 0.2, 0.5, 0.2, 0.05}, 25.0)
	if !(accelerating.EasingFamily == "ease-in" && centered.EasingFamily == "ease-in-out") {
		t.Fatal("assert failed: !(accelerating.EasingFamily == \"ease-in\" && centered.EasingFamily == \"ease-in-out\")")
	}
	frames := []byte{0, 0, 6, 7, 255}
	activity := motionActivity(frames, 2)
	if !(len(activity) == 1 && activity[0] == 0.5) {
		t.Fatal("assert failed: !(len(activity) == 1 && activity[0] == 0.5)")
	}
}
