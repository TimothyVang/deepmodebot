package dmb

import (
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func loopLogRules() rt.Map[string, Pattern] {
	var rules rt.Map[string, Pattern]
	rules.Insert("ansi", compileRule("\x1b\\[[0-9;?]*[ -/]*[@-~]"))
	rules.Insert("volatile", compileRule(`(?i)\b\d{4}-\d{2}-\d{2}[T ]\d{2}:\d{2}:\d{2}(?:\.\d+)?(?:Z|[+-]\d{2}:?\d{2})?|\b\d{2}:\d{2}:\d{2}(?:\.\d+)?\b|\b\d+(?:\.\d+)?\s?(?:ns|us|µs|ms|sec|secs|seconds|min|mins|minutes|s)\b|\b0x[0-9a-f]+\b|\b[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\b`))
	rules.Insert("cost_json", compileRule(`"(?:total_cost_usd|cost_usd|spent_usd)"\s*:\s*([0-9]+(?:\.[0-9]+)?)`))
	rules.Insert("cost_text", compileRule(`(?i)(?:total\s+cost|cost_usd|total_cost_usd|spent)\s*[:=]\s*\$?\s*([0-9]+(?:\.[0-9]+)?)`))
	return rules
}

func loopNormalizeStallOutput(text string) string {
	rules := loopLogRules()
	body := replaceMatches(rules, "ansi", text, "")
	return workerNorm(replaceMatches(rules, "volatile", body, "#"))
}

func loopExtractCostUsdFromLog(text string) *float64 {
	rules := loopLogRules()
	for _, key := range []string{"cost_json", "cost_text"} {
		var last *float64
		for _, hit := range captures(rules, key, text) {
			cost, err := rt.ParseFloat(hit.Groups[1])
			if err != nil {
				continue
			}
			if rt.IsFinite(cost) && cost >= 0.0 {
				last = new(cost)
			}
		}
		if last != nil {
			return last
		}
	}
	return nil
}
