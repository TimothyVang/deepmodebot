package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_HookFloors_HookMetricAbbreviationsRequireAgreementAndKeepCoverageScalesSeparate(t *testing.T) {
	if !rt.Equal(hookMinFlagFloor("cov"), new(float64(0.5))) {
		t.Fatal("assert failed: !rt.Equal(hookMinFlagFloor(\"cov\"), new(float64(0.5)))")
	}
	if !rt.Equal(hookMinFlagFloor("COV_FAIL_UNDER"), new(float64(50.0))) {
		t.Fatal("assert failed: !rt.Equal(hookMinFlagFloor(\"COV_FAIL_UNDER\"), new(float64(50.0)))")
	}
	if !rt.Equal(hookMinFlagFloor("i"), new(float64(0.5))) {
		t.Fatal("assert failed: !rt.Equal(hookMinFlagFloor(\"i\"), new(float64(0.5)))")
	}
	if !rt.Equal(hookMinFlagFloor("cli"), new(float64(0.15))) {
		t.Fatal("assert failed: !rt.Equal(hookMinFlagFloor(\"cli\"), new(float64(0.15)))")
	}
	for _, invalid := range []string{"c", "p", "port", "cov-fail", "ndcg", "s"} {
		if hookMinFlagFloor(invalid) != nil {
			t.Fatal("assert failed: hookMinFlagFloor(invalid) != nil")
		}
	}
}

func Test_HookFloors_HookMinimumFlagsRejectNonfiniteValuesAndHonorShellBoundaries(t *testing.T) {
	for _, line := range []string{"--min-iou=-inf", "--mi +infinity", "--min-acc NaN", "--min 0.0_1", "--gate-min-psnr 9", "--min-cov 0.10", "--cov-fail-under 20", "--min-clip=.14", "--min-iou=-1e999"} {
		if !rt.Equal(hookFindSubFloorMinFlag(line), new(line)) {
			t.Fatal("assert failed: !rt.Equal(hookFindSubFloorMinFlag(line), new(line))")
		}
	}
	for _, line2 := range []string{"--min-cov 0.90", "--min-iou 50e-2", "--min-c=0", "--min 0.1suffix", "--cov-fail-under 50"} {
		if hookFindSubFloorMinFlag(line2) != nil {
			t.Fatal("assert failed: hookFindSubFloorMinFlag(line2) != nil")
		}
	}
	if !rt.Equal(hookFindSubFloorMinFlag("α --min-iou=0.1β; --min-score=0.01)"), new("--min-score=0.01")) {
		t.Fatal("assert failed: !rt.Equal(hookFindSubFloorMinFlag(\"α --min-iou=0.1β; --min-score=0.01)\"), new(\"--min-score=0.01\"))")
	}
	re := compileRule("(?:^|\\s)(--skip)")
	if !rt.Equal(hookFindBoundedMatch(re, "α --skipped --skip|next"), new("--skip")) {
		t.Fatal("assert failed: !rt.Equal(hookFindBoundedMatch(re, \"α --skipped --skip|next\"), new(\"--skip\"))")
	}
	if hookFindBoundedMatch(re, "--skip-me") != nil {
		t.Fatal("assert failed: hookFindBoundedMatch(re, \"--skip-me\") != nil")
	}
}
