package dmb

import (
	"math"
	"strconv"
)

type RatchetVerdict struct {
	Passed   bool
	Improved bool
	Summary  string
	Reason   *string
}

func loopMetricDecimal(value float64, signed bool) string {
	var sign string
	if value < 0.0 {
		sign = "-"
	} else if signed {
		sign = "+"
	} else {
		sign = ""
	}
	return sign + coverageDecimal(math.Abs(value), true)
}

func loopMetricDelta(n int64) string {
	if n >= 0 {
		return "+" + strconv.FormatInt(n, 10)
	}
	return strconv.FormatInt(n, 10)
}

func loopFloorBounds(before RatchetMetrics, after, floor RatchetMetrics, strict bool) *string {
	if after.TrivialWrappers > before.TrivialWrappers && after.TrivialWrappers > floor.TrivialWrappers {
		return new("trivial wrappers (" + strconv.Itoa(after.TrivialWrappers) + ") exceed ratchet floor (" + strconv.Itoa(floor.TrivialWrappers) + ")")
	}
	if after.HighCcMassPct > before.HighCcMassPct && after.HighCcMassPct > floor.HighCcMassPct+0.25 {
		return new("high-CC mass share (" + loopMetricDecimal(after.HighCcMassPct, false) + "%) exceeds ratchet floor (" + loopMetricDecimal(floor.HighCcMassPct, false) + "% + 0.25%)")
	}
	var credit int
	if after.TestLines > floor.TestLines {
		credit = after.TestLines - floor.TestLines
	} else {
		credit = 0
	}
	allowance := floor.MassCc + float64(credit)*2.20 + 15.0
	if after.MassCc > before.MassCc && after.MassCc > allowance {
		return new("total cyclomatic mass (" + loopMetricDecimal(after.MassCc, false) + ") exceeds ratchet floor allowance (" + loopMetricDecimal(allowance, false) + ")")
	}
	if strict && after.CodeLines > before.CodeLines && after.TestLines <= before.TestLines && after.CodeLines > floor.CodeLines {
		return new("code lines (" + strconv.Itoa(after.CodeLines) + ") exceed ratchet floor (" + strconv.Itoa(floor.CodeLines) + ")")
	}
	return nil
}

func loopRatchetRejection(before, after RatchetMetrics, floor *RatchetMetrics, strict bool, loc, tests int64, cc float64, mass, capValue float64) *string {
	if after.TrivialWrappers > before.TrivialWrappers {
		return new("trivial wrapper count increased")
	}
	if tests < 0 {
		return new("test lines decreased (" + loopMetricDelta(tests) + ")")
	}
	if cc > 0.25 {
		return new("high-CC mass share regressed by +" + loopMetricDecimal(cc, false) + "% (> 0.25% cap)")
	}
	if mass > capValue {
		return new("cyclomatic mass grew disproportionately (+" + loopMetricDecimal(mass, false) + " CC across " + loopMetricDelta(loc) + " code lines; cap +" + loopMetricDecimal(capValue, false) + ")")
	}
	if floor != nil {
		if found := loopFloorBounds(before, after, *floor, strict); found != nil {
			return new(*found)
		}
	}
	if strict && loc > 0 {
		tested := tests*2 >= loc && mass <= float64(loc)*2.0
		ccWin := loc <= 10 && mass <= -3.0
		if !tested && !ccWin {
			return new("strict net-negative mode rejected +" + strconv.FormatInt(loc, 10) + " code lines (test_delta " + loopMetricDelta(tests) + ", mass_cc " + loopMetricDecimal(mass, true) + ")")
		}
	}
	return nil
}

func loopEvaluateRatchet(before, after RatchetMetrics, floor *RatchetMetrics, strict bool) RatchetVerdict {
	loc := int64(after.CodeLines) - int64(before.CodeLines)
	tests := int64(after.TestLines) - int64(before.TestLines)
	cc := loopRound2(after.HighCcMassPct - before.HighCcMassPct)
	mass := loopRound2(after.MassCc - before.MassCc)
	summary := "code_sloc " + strconv.Itoa(before.CodeLines) + " -> " + strconv.Itoa(after.CodeLines) + " (" + loopMetricDelta(loc) + "), test_sloc " + strconv.Itoa(before.TestLines) + " -> " + strconv.Itoa(after.TestLines) + " (" + loopMetricDelta(tests) + ")"
	summary += (", mass_cc " + loopMetricDecimal(before.MassCc, false) + " -> " + loopMetricDecimal(after.MassCc, false) + " (" + loopMetricDecimal(mass, true) + ")")
	summary += (", high_cc_pct " + loopMetricDecimal(before.HighCcMassPct, false) + " -> " + loopMetricDecimal(after.HighCcMassPct, false) + " (" + loopMetricDecimal(cc, true) + ")")
	summary += (", wrappers " + strconv.Itoa(before.TrivialWrappers) + " -> " + strconv.Itoa(after.TrivialWrappers) + ", skill_bytes " + strconv.Itoa(before.SkillMdBytes) + " -> " + strconv.Itoa(after.SkillMdBytes))
	capValue := float64(max(0, loc))*2.2 + 15.0
	reason := loopRatchetRejection(before, after, floor, strict, loc, tests, cc, mass, capValue)
	improved := loc < 0 && mass <= 15.0 || mass < -0.5 || after.SkillMdBytes < before.SkillMdBytes && mass <= 15.0 || tests > 0 && cc <= 0.05 && mass <= capValue && after.TrivialWrappers <= before.TrivialWrappers
	return RatchetVerdict{Passed: reason == nil, Improved: reason == nil && improved, Summary: summary, Reason: reason}
}
