package dmb

import (
	"math"
	"slices"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

// Exact two-sided binomial tail over discordant pairs. Keep the combination
// in log space so a long sample does not overflow intermediate factorials.
func dlMcnemar(rescues, losses int) float64 {
	n := rescues + losses
	if n == 0 {
		return 1.0
	}
	k := min(rescues, losses)
	denom := float64(n) * math.Log(2.0)
	var logComb float64
	tail := math.Exp(-denom)
	end := k + 1
	for i := 1; i < end; i++ {
		logComb += math.Log(float64(n-i+1)) - math.Log(float64(i))
		tail += math.Exp(logComb - denom)
	}
	return min(1.0, 2.0*tail)
}

func dlReal(value float64) jsonx.Value {
	if !rt.IsFinite(value) {
		return jsonx.Value{}
	}
	v, err := jsonx.Parse(rt.ShowFloat(value))
	if err != nil {
		v = jsonx.Value{}
	}
	return v
}

func dlPairedStats(original, edited []float64) (jsonx.Value, error) {
	n := len(original)
	if n != len(edited) {
		return jsonx.Value{}, UsageError{Message: "pair the items: same problems, same order"}
	}
	if n == 0 {
		return jsonx.Value{}, UsageError{Message: "empty sample list"}
	}
	var orig float64
	var edit float64
	var gain float64
	rescues := 0
	losses := 0
	for i := range n {
		a := original[i]
		b := edited[i]
		if !rt.IsFinite(a) || !rt.IsFinite(b) {
			return jsonx.Value{}, UsageError{Message: "sample values must be finite numbers"}
		}
		orig += a
		edit += b
		gain += b - a
		if a < 0.5 && b >= 0.5 {
			rescues++
		}
		if a >= 0.5 && b < 0.5 {
			losses++
		}
	}
	gain /= float64(n)
	var se float64
	if n > 1 {
		var sum float64
		for i := range n {
			delta := edited[i] - original[i] - gain
			sum += delta * delta
		}
		se = math.Sqrt(sum / float64(n-1) / float64(n))
	}
	var z jsonx.Value
	if se > 0.0 {
		z = dlReal(gain / se)
	} else {
		z = jsonx.Value{}
	}
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "edited", B: dlReal(edit / float64(n))}, rt.Tuple2[string, jsonx.Value]{A: "gain", B: dlReal(gain)}, rt.Tuple2[string, jsonx.Value]{A: "losses", B: cockpitNum(losses)}, rt.Tuple2[string, jsonx.Value]{A: "mcnemar_p", B: dlReal(dlMcnemar(rescues, losses))}, rt.Tuple2[string, jsonx.Value]{A: "n", B: cockpitNum(n)}, rt.Tuple2[string, jsonx.Value]{A: "original", B: dlReal(orig / float64(n))}, rt.Tuple2[string, jsonx.Value]{A: "rescues", B: cockpitNum(rescues)}, rt.Tuple2[string, jsonx.Value]{A: "se", B: dlReal(se)}, rt.Tuple2[string, jsonx.Value]{A: "z", B: z}}), nil
}

func dlSamples(raw, flag string) ([]float64, error) {
	var numbers []float64
	for _, field := range rt.Split(raw, ",") {
		tValue := rt.Trim(field)
		if tValue == "" {
			continue
		}
		special := ciIn([]string{"inf", "+inf", "-inf", "infinity", "+infinity", "-infinity", "nan", "+nan", "-nan"}, rt.AsciiLower(tValue))
		var v float64
		if special {
			v = math.NaN()
		} else {
			v2, err := rt.ParseFloat(tValue)
			if err != nil {
				return nil, UsageError{Message: "invalid float " + simDebug(tValue) + " in " + flag}
			}
			v = v2
		}
		if !rt.IsFinite(v) {
			return nil, UsageError{Message: "non-finite float " + simDebug(tValue) + " in " + flag}
		}
		numbers = append(numbers, v)
	}
	return numbers, nil
}

func dlValues(args, keys []string, start int) rt.Map[string, string] {
	var out rt.Map[string, string]
	i := start
	for i+1 < len(args) {
		if slices.Contains(keys, args[i]) {
			out.Insert(args[i], args[i+1])
			i += 2
		} else {
			i++
		}
	}
	return out
}

func dlStatsCLI(h *Host, args []string) (byte, error) {
	fields := dlValues(args, []string{"--orig", "--edited"}, 0)
	v, _ := fields.Get("--orig")
	original, err := dlSamples(v, "--orig")
	if err != nil {
		failure := err.(UsageError)
		h.Stdio.Eprintln("dl wsp stats: " + failure.Message)
		return 2, nil
	}
	v2, _ := fields.Get("--edited")
	edited, err := dlSamples(v2, "--edited")
	if err != nil {
		failure := err.(UsageError)
		h.Stdio.Eprintln("dl wsp stats: " + failure.Message)
		return 2, nil
	}
	report, err := dlPairedStats(original, edited)
	if err != nil {
		failure := err.(UsageError)
		h.Stdio.Eprintln("dl wsp stats: " + failure.Message)
		return 1, nil
	}
	if err := h.Stdio.Write([]byte(prettyJSON(orderedJSON(report)) + "\n")); err != nil {
		return 0, err
	}
	return 0, nil
}
