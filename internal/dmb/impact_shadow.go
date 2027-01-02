package dmb

import (
	"math"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func impactDecisionField(decision jsonx.Value, key string) (string, error) {
	found := hookString(decision, key)
	if found == nil {
		return "", UsageError{Message: "missing or invalid decision field: " + key}
	}
	return *found, nil
}

// Keep the complete signed/unsigned JSON integer range ordered without
// converting attempts to floating point.
func impactAttempt(number jsonx.Value) *rt.Tuple2[bool, int] {
	if found := number.AsInt(); found != nil {
		return new(rt.Tuple2[bool, int]{A: true, B: *found})
	}
	found2 := number.AsInt64()
	if found2 == nil {
		return nil
	}
	n := *found2
	if n >= 0 {
		return new(rt.Tuple2[bool, int]{A: true, B: int(n)})
	}
	return new(rt.Tuple2[bool, int]{A: false, B: math.MaxInt - int(-(n + 1))})
}

func impactProductionStatus(result jsonx.Value, model string, exitCode int64) *string {
	found := hookString(result, "run_id")
	if found == nil {
		return nil
	}
	run := *found
	if run == "" {
		return nil
	}
	found2 := hookString(result, "model")
	if found2 == nil {
		return nil
	}
	reported := *found2
	if model != reported {
		found3 := hookString(result, "provider")
		if found3 == nil {
			return nil
		}
		provider := *found3
		if model != provider+"/"+reported {
			return nil
		}
	}
	failed, passed := impactLatestProductionGate(result, run)
	if failed {
		return new("failed")
	}
	if passed && exitCode == 0 {
		v, _ := result.Get("ok")
		if rt.Equal(v.AsBool(), new(true)) && rt.Equal(hookString(result, "status"), new("success")) {
			return new("passed")
		}
	}
	return nil
}

func impactLatestProductionGate(result jsonx.Value, run string) (bool, bool) {
	var latest *rt.Tuple2[bool, int]
	failed := false
	passed := false
	for _, gate := range rulesRows(result, "gate_verdicts") {
		if !rt.Equal(hookString(gate, "run_id"), new(run)) {
			continue
		}
		v, _ := gate.Get("attempt")
		found4 := impactAttempt(v)
		if found4 == nil {
			continue
		}
		attempt := *found4
		if latest != nil {
			previous := *latest
			if !attempt.A && previous.A || attempt.A == previous.A && attempt.B < previous.B {
				continue
			}
		}
		if !rt.Equal(latest, new(attempt)) {
			latest = new(attempt)
			failed = false
			passed = true
		}
		v2, _ := gate.Get("ok")
		ok3 := v2.AsBool()
		if rt.Equal(ok3, new(false)) {
			failed = true
		}
		ok5 := passed && rt.Equal(ok3, new(true))
		if ok5 {
			v3, _ := gate.Get("exit_code")
			ok5 = rt.Equal(v3.AsInt64(), new(int64(0)))
		}
		passed = ok5
	}
	return failed, passed
}

type ImpactShadowReport struct {
	HistoricalProbabilityDelta float64     `json:"historical_probability_delta,required"`
	Production                 jsonx.Value `json:"production,required"`
	ProductionStatus           *string     `json:"production_status"`
	SameDecision               bool        `json:"same_decision,required"`
	Shadow                     jsonx.Value `json:"shadow,required"`
	ShadowExecuted             bool        `json:"shadow_executed"`
	ShadowStatus               jsonx.Value `json:"shadow_status"`
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *ImpactShadowReport) SetDefaults() {
	v.ShadowStatus = jsonx.Value{}
}

func impactShadow(packet jsonx.Value) (jsonx.Value, error) {
	delivered, ok := packet.Get("delivered")
	if !ok {
		return jsonx.Value{}, UsageError{Message: "missing field `delivered`"}
	}
	proposal, ok2 := packet.Get("proposal")
	if !ok2 {
		return jsonx.Value{}, UsageError{Message: "missing field `proposal`"}
	}
	result, ok3 := packet.Get("result")
	if !ok3 {
		return jsonx.Value{}, UsageError{Message: "missing field `result`"}
	}
	v, _ := packet.Get("exit_code")
	found := v.AsInt64()
	if found == nil {
		return jsonx.Value{}, UsageError{Message: "expected integer exit_code"}
	}
	code := *found
	if code < -2147483648 || code > 2147483647 {
		return jsonx.Value{}, UsageError{Message: "exit_code is out of range"}
	}
	v2, err := impactDecisionField(delivered, "lane")
	if err != nil {
		return jsonx.Value{}, err
	}
	v3, err := impactDecisionField(proposal, "lane")
	if err != nil {
		return jsonx.Value{}, err
	}
	if v2 != v3 {
		return jsonx.Value{}, UsageError{Message: "shadow must cover the same lane"}
	}
	same := true
	for _, key := range []string{"model", "ref", "profile", "arm"} {
		v4, err := impactDecisionField(delivered, key)
		if err != nil {
			return jsonx.Value{}, err
		}
		v5, err := impactDecisionField(proposal, key)
		if err != nil {
			return jsonx.Value{}, err
		}
		if v4 != v5 {
			same = false
		}
	}
	v4, err := impactProbability(proposal)
	if err != nil {
		return jsonx.Value{}, err
	}
	v5, err := impactProbability(delivered)
	if err != nil {
		return jsonx.Value{}, err
	}
	delta := v4 - v5
	v6, err := impactDecisionField(delivered, "model")
	if err != nil {
		return jsonx.Value{}, err
	}
	status := impactProductionStatus(result, v6, code)
	report := ImpactShadowReport{
		Production:                 delivered,
		Shadow:                     proposal,
		SameDecision:               same,
		HistoricalProbabilityDelta: delta,
		ProductionStatus:           status,
		ShadowStatus:               jsonx.Value{},
	}
	v7, err := jsonx.Parse(jsonx.Encode(report))
	if err != nil {
		return jsonx.Value{}, UsageError{Message: "cannot encode shadow comparison"}
	}
	return v7, nil
}
