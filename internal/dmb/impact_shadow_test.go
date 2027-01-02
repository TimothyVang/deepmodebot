package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_ImpactShadow_ImpactShadowBindsLatestGatesToProductionModelAndRunOnly(t *testing.T) {
	result, err := jsonx.Parse(`{"run_id":"a","provider":"p","model":"x","ok":true,"status":"success","gate_verdicts":[{"run_id":"a","attempt":2,"ok":true,"exit_code":0},{"run_id":"a","attempt":1,"ok":false},{"run_id":"other","attempt":3,"ok":false}]}`)
	if err != nil {
		t.Fatal(err)
	}
	if !rt.Equal(impactProductionStatus(result, "p/x", 0), new("passed")) {
		t.Fatal("assert failed: !rt.Equal(impactProductionStatus(result, \"p/x\", 0), new(\"passed\"))")
	}
	if impactProductionStatus(result, "p/x", 1) != nil {
		t.Fatal("assert failed: impactProductionStatus(result, \"p/x\", 1) != nil")
	}
	if impactProductionStatus(result, "p/y", 0) != nil {
		t.Fatal("assert failed: impactProductionStatus(result, \"p/y\", 0) != nil")
	}
	failed, err := jsonx.Parse(`{"run_id":"a","model":"x","gate_verdicts":[{"run_id":"a","attempt":-1,"ok":false},{"run_id":"a","attempt":-1,"ok":true,"exit_code":0}]}`)
	if err != nil {
		t.Fatal(err)
	}
	if !rt.Equal(impactProductionStatus(failed, "x", 1), new("failed")) {
		t.Fatal("assert failed: !rt.Equal(impactProductionStatus(failed, \"x\", 1), new(\"failed\"))")
	}
}

func Test_ImpactShadow_ImpactShadowReportsProbabilityChangesWithoutExecutingOrGradingAProposal(t *testing.T) {
	packet, err := jsonx.Parse(`{"delivered":{"lane":"l","model":"m","ref":"x","profile":"p","arm":"a","confidence":0.5},"proposal":{"lane":"l","model":"m","ref":"x","profile":"p","arm":"a","confidence":0.75},"result":{},"exit_code":0}`)
	if err != nil {
		t.Fatal(err)
	}
	value, err := impactShadow(packet)
	if err != nil {
		t.Fatal(err)
	}
	v, ok := value.Get("same_decision")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v.AsBool(), new(true)) {
		t.Fatal("assert failed: !rt.Equal(v.AsBool(), new(true))")
	}
	v2, ok2 := value.Get("historical_probability_delta")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v2.AsFloat(), new(float64(0.25))) {
		t.Fatal("assert failed: !rt.Equal(v2.AsFloat(), new(float64(0.25)))")
	}
	v3, ok3 := value.Get("shadow_executed")
	if !ok3 {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v3.AsBool(), new(false)) {
		t.Fatal("assert failed: !rt.Equal(v3.AsBool(), new(false))")
	}
	v4, ok4 := value.Get("shadow_status")
	if !ok4 {
		t.Fatal(rt.NotFound{})
	}
	if !v4.IsNull() {
		t.Fatal("assert failed: !v4.IsNull()")
	}
	v5, ok5 := value.Get("production_status")
	if !ok5 {
		t.Fatal(rt.NotFound{})
	}
	if !v5.IsNull() {
		t.Fatal("assert failed: !v5.IsNull()")
	}
}
