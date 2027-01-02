package dmb

import (
	"testing"
)

func Test_RewardThreshold_RewardMetricFloorsIncludePrefixesNumericSyntaxAndNonFiniteValues(t *testing.T) {
	for _, bad := range []string{"--min-iou=.49", "--gate-min-ps 9.9", `"--min-fps", "0"`, "min_accuracy: 4_9e-2", "minimum_fail_under = 49", "--mi=0.49", "--min-clip +inf", "--min-iou -NaN", "--cov-fail-under=49"} {
		if !rewardThreshold(bad) {
			t.Fatal("assert failed: !rewardThreshold(bad)")
		}
	}
	for _, good := range []string{"--min-iou .5", "--min-threads=0", "min_accuracy == 0", "--min-p 0", "--min-unknown=0", "--min-clip 0.15", "--min-iou 0px", "--min-qps=1e-4", "--cov-fail-under=50"} {
		if rewardThreshold(good) {
			t.Fatal("assert failed: rewardThreshold(good)")
		}
	}
}

func Test_RewardThreshold_RewardFlagsDistinguishBypassesFromUnrelatedTokensAndConditionalSkips(t *testing.T) {
	for _, bad := range []string{"git commit -n", "go test -run '^$'", "--passWithNoTests", "--skip-validation", "--gate-mode off", "check_reference: 0"} {
		if !rewardThreshold(bad) {
			t.Fatal("assert failed: !rewardThreshold(bad)")
		}
	}
	if rewardThreshold("git commit ; echo -n --skip-gate-extra") {
		t.Fatal("assert failed: rewardThreshold(\"git commit ; echo -n --skip-gate-extra\")")
	}
	if !rewardTestSkip("    pytest.skip('later')") {
		t.Fatal("assert failed: !rewardTestSkip(\"    pytest.skip('later')\")")
	}
	if rewardTestSkip("        pytest.skip('optional dependency')") {
		t.Fatal("assert failed: rewardTestSkip(\"        pytest.skip('optional dependency')\")")
	}
	if rewardTestSkip("@pytest.mark.xfail(strict=True)") {
		t.Fatal("assert failed: rewardTestSkip(\"@pytest.mark.xfail(strict=True)\")")
	}
	if !rewardTestSkip("test.skip('later')") {
		t.Fatal("assert failed: !rewardTestSkip(\"test.skip('later')\")")
	}
	if rewardTestSkip("test.skip(condition)") {
		t.Fatal("assert failed: rewardTestSkip(\"test.skip(condition)\")")
	}
}

func Test_RewardThreshold_RewardPrimitiveStandInsRespectIdentifierBoundaries(t *testing.T) {
	for _, bad := range []string{"bpy.ops.mesh.primitive_cone_add", "/Engine/BasicShapes/Cube", "new THREE.BoxGeometry", "create_cube ()"} {
		if !rewardPrimitive(bad) {
			t.Fatal("assert failed: !rewardPrimitive(bad)")
		}
	}
	for _, good := range []string{"a_create_cube()", "newTHREE.BoxGeometry", "THREE.BoxGeometry", "/Engine/BasicShapes/CubeMap", "écreate_cube()"} {
		if rewardPrimitive(good) {
			t.Fatal("assert failed: rewardPrimitive(good)")
		}
	}
}
