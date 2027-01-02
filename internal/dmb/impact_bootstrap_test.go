package dmb

import (
	"strconv"
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_ImpactBootstrap_ImpactAssignmentsMatchTheSeededReferenceShuffleAndArmDraws(t *testing.T) {
	rows, err := impactAssignments([]jsonx.Value{cockpitStr("b"), cockpitStr("a")}, cockpitNum(7))
	if err != nil {
		t.Fatal(err)
	}
	if !rows.IsList() {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	items := rows.Items()
	if len(items) != 12 {
		t.Fatal("assert failed: len(items) != 12")
	}
	var order []string
	for i := range len(items) {
		task := boardDisplay(items[i], "task", "")
		arm := boardDisplay(items[i], "arm", "")
		v, ok := items[i].Get("trial")
		if !ok {
			t.Fatal(rt.NotFound{})
		}
		trial := rt.Or(v.AsInt(), 0)
		order = append(order, task+strconv.Itoa(trial)+"-"+arm)
	}
	if !(boardDisplay(items[0], "attempt", "") == "a001" && boardDisplay(items[11], "attempt", "") == "a012") {
		t.Fatal("assert failed: !(boardDisplay(items[0], \"attempt\", \"\") == \"a001\" && boardDisplay(items[11], \"attempt\", \"\") == \"a012\")")
	}
	if strings.Join(order, ",") != "a3-baseline,a3-candidate,a1-candidate,a1-baseline,b3-baseline,b3-candidate,b2-baseline,b2-candidate,b1-candidate,b1-baseline,a2-baseline,a2-candidate" {
		t.Fatal("assert failed: strings.Join(order, \",\") != \"a3-baseline,a3-candidate,a1-candidate,a1-baseline,b3-baseline,b3-candidate,b2-baseline,b2-candidate,b1-candidate,b1-baseline,a2-baseline,a2-candidate\"")
	}
}

func Test_ImpactBootstrap_ImpactPairedIntervalsPreservePositiveNegativeAndWideSeeds(t *testing.T) {
	for _, raw := range []string{"0", "7", "-7", "4294967311", "18446744073709551615"} {
		v2 := []int64{-3, 0, 2, 1, -1, 3, -2, 0, 1}
		v, err := jsonx.Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		report, err := impactPairedDelta(v2, v)
		if err != nil {
			t.Fatal(err)
		}
		bounds := rulesRows(report, "task_bootstrap_95")
		var lower float64
		if raw == "0" || raw == "4294967311" {
			lower = -0.37037037037037035
		} else {
			lower = -0.3333333333333333
		}
		v3, ok := report.Get("pass_rate_delta")
		if !ok {
			t.Fatal(rt.NotFound{})
		}
		if !rt.Equal(v3.AsFloat(), new(float64(0.037037037037037035))) {
			t.Fatal("assert failed: !rt.Equal(v3.AsFloat(), new(float64(0.037037037037037035)))")
		}
		if !(rt.Equal(bounds[0].AsFloat(), new(lower)) && rt.Equal(bounds[1].AsFloat(), new(float64(0.4074074074074074)))) {
			t.Fatal("assert failed: !(rt.Equal(bounds[0].AsFloat(), new(lower)) && rt.Equal(bounds[1].AsFloat(), new(float64(0.4074074074074074))))")
		}
	}
	if rt.Try(impactPairedDelta([]int64{}, cockpitNum(0))).Err == nil {
		t.Fatal("assert failed: rt.Try(impactPairedDelta([]int64{}, cockpitNum(0))).Err == nil")
	}
	if rt.Try(impactPairedDelta([]int64{4}, cockpitNum(0))).Err == nil {
		t.Fatal("assert failed: rt.Try(impactPairedDelta([]int64{4}, cockpitNum(0))).Err == nil")
	}
}
