package dmb

import (
	"math"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

// Hooks permit only these metrics and require unambiguous abbreviated floors.
func hookMinFlagFloor(tok string) *float64 {
	name := rt.Replace(rt.AsciiLower(tok), "_", "-")
	if name == "" {
		return new(float64(0.50))
	}
	if name == "cov-fail-under" {
		return new(float64(50.0))
	}
	if name == "p" || name == "k" || name == "port" || name == "ports" {
		return nil
	}
	var floor *float64
	for _, key := range []string{"iou", "ssim", "dice", "f1", "auc", "accuracy", "acc", "precision", "recall", "fidelity", "similarity", "coverage", "pass-rate", "win-rate", "clip", "clip-score", "ap", "map", "bleu", "rouge", "psnr", "protrusion", "score", "confidence", "symmetry"} {
		if !strings.HasPrefix(key, name) {
			continue
		}
		candidate := metricMinFloor(key, false)
		if key == name {
			return candidate
		}
		if floor != nil && !rt.Equal(candidate, floor) {
			return nil
		}
		floor = candidate
	}
	return floor
}

func hookParseGuardFloat(raw string) float64 {
	token := rt.AsciiLower(rt.Replace(rt.Trim(raw), "_", ""))
	switch token {
	case "inf", "+inf", "infinity", "+infinity":
		return math.Inf(1)
	case "-inf", "-infinity":
		return math.Inf(-1)
	case "nan", "-nan", "+nan":
		return math.NaN()
	default:
		v, err := rt.ParseFloat(token)
		if err != nil {
			v = math.NaN()
		}
		return v
	}
}

func hookCmdDelimAfter(line string, end int) bool {
	if end >= len(line) {
		return true
	}
	ch := rt.DecodeChar(line, end).C
	return rt.IsSpace(ch) || ch == 59 || ch == 38 || ch == 124 || ch == 41
}

func hookBoundedFlag(re Pattern, line string, checkFloor bool) *string {
	offset := 0
	for offset < len(line) {
		found := findRule(re, line, offset)
		if found == nil {
			break
		}
		var index int
		if len(found.Groups) > 1 && !(found.Groups[1] == "") {
			index = 1
		} else {
			index = 0
		}
		flag := found.Groups[index]
		end := found.Offsets[index] + len(flag)
		if !hookCmdDelimAfter(line, end) {
			offset = found.Start + rt.DecodeChar(line, found.Start).Len
			continue
		}
		if !checkFloor {
			return new(rt.Trim(flag))
		}
		offset = end
		var metric string
		if found.Groups[3] == "" {
			metric = found.Groups[2]
		} else {
			metric = found.Groups[3]
		}
		found2 := hookMinFlagFloor(metric)
		if found2 == nil {
			continue
		}
		value := hookParseGuardFloat(found.Groups[4])
		if !rt.IsFinite(value) || value < *found2 {
			return new(rt.Trim(flag))
		}
	}
	return nil
}

func hookFindBoundedMatch(re Pattern, line string) *string {
	return hookBoundedFlag(re, line, false)
}

func hookFindSubFloorMinFlag(line string) *string {
	if !strings.Contains(line, "--") {
		return nil
	}
	re := compileRule(`(?i)(?:^|[\s;&|(])(['"]?--(?:(?:gate-)?mi(?:n(?:-([a-z0-9_-]*))?)?|(cov-fail-under))['"]?(?:\s+|=)['"]?\s*([-+]?(?:inf(?:inity)?|nan|(?:\d[\d_]*\.?[\d_]*|\.[\d_]+)(?:e[-+]?[\d_]+)?))\s*['"]?)`)
	return hookBoundedFlag(re, line, true)
}
