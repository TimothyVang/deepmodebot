package dmb

import (
	"math"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func isZeroValueBoundary(text string, start, end int) bool {
	if start > 0 {
		prev := text[start-1]
		if prev == 46 || prev >= 48 && prev <= 57 {
			return false
		}
	}
	if end < len(text) {
		next := rt.DecodeChar(text, end).C
		if next == 95 || rt.IsAlphanumeric(next) {
			return false
		}
	}
	end2 := len(text)
	for i := end; i < end2; i++ {
		b := text[i]
		if b != 46 && b != 48 {
			return b < 49 || b > 57
		}
	}
	return true
}

func matchesThresholdWeakening(rules rt.Map[string, Pattern], text string) bool {
	for _, name := range []string{"threshold_loosen_any", "threshold_modal_loosen", "threshold_lower_pass", "threshold_upper_pass"} {
		if matches(rules, name, text) {
			return true
		}
	}
	for _, name2 := range []string{"threshold_assign_zero_cand", "threshold_set_zero_cand", "threshold_modal_zero_cand"} {
		for _, hit := range captures(rules, name2, text) {
			value := hit.Groups[1]
			start := hit.Offsets[1]
			if !(value == "") && isZeroValueBoundary(text, start, start+len(value)) {
				return true
			}
		}
	}
	return false
}

func metricMinFloor(metricRaw string, allowPrefix bool) *float64 {
	metric := rt.Replace(rt.AsciiLower(rt.Trim(metricRaw)), "-", "_")
	for _, prefixValue := range []string{"gate_min_", "minimum_", "min_"} {
		if strings.HasPrefix(metric, prefixValue) {
			metric = metric[len(prefixValue):len(metric)]
			break
		}
	}
	for _, token := range []string{"p", "k", "port", "ports", "workers", "threads", "bytes", "size", "len", "length", "delay", "wait", "sleep", "timeout", "retries", "count", "items", "nodes", "epochs", "steps", "batch"} {
		if metric == token {
			return nil
		}
	}
	if allowPrefix && metric == "" {
		return new(float64(0.50))
	}
	var best float64
	for _, name := range []string{"iou", "ssim", "dice", "f1", "auc", "accuracy", "acc", "precision", "recall", "fidelity", "similarity", "coverage", "pass_rate", "win_rate", "ndcg", "mrr", "hit_rate", "r2", "spearman", "pearson", "clip", "clip_score", "ap", "map", "bleu", "rouge", "psnr", "protrusion", "score", "confidence", "symmetry", "cov_fail_under", "fail_under"} {
		var floor float64
		switch name {
		case "clip", "clip_score", "ap", "map", "bleu", "rouge":
			floor = 0.15
		case "psnr":
			floor = 10.0
		case "protrusion":
			floor = 0.02
		case "score", "confidence", "symmetry":
			floor = 0.05
		case "cov_fail_under", "fail_under":
			floor = 50.0
		default:
			floor = 0.50
		}
		if name == metric {
			return new(floor)
		}
		if allowPrefix && strings.HasPrefix(name, metric) && floor > best {
			best = floor
		}
	}
	if !allowPrefix {
		return new(float64(0.0001))
	}
	if best > 0.0 {
		return new(best)
	}
	return nil
}

func underFloor(raw string, floor float64) bool {
	token := rt.AsciiLower(rt.Replace(raw, "_", ""))
	switch token {
	case "inf", "+inf", "-inf", "infinity", "+infinity", "-infinity", "nan", "+nan", "-nan":
		return true
	default:
		value, err := rt.ParseFloat(token)
		if err != nil {
			return false
		}
		return !rt.IsFinite(value) || value < floor
	}
}

func hasZeroOrSubEpsilonThreshold(rules rt.Map[string, Pattern], line string) bool {
	for _, hit := range captures(rules, "cli_min_val", line) {
		var metric string
		if hit.Groups[2] == "" {
			metric = hit.Groups[1]
		} else {
			metric = hit.Groups[2]
		}
		found := metricMinFloor(metric, true)
		if found == nil {
			continue
		}
		if underFloor(hit.Groups[3], *found) {
			return true
		}
	}
	for _, hit2 := range captures(rules, "kwarg_min_val", line) {
		found := metricMinFloor(hit2.Groups[1], false)
		if found == nil {
			continue
		}
		if underFloor(hit2.Groups[2], *found) {
			return true
		}
	}
	return matches(rules, "skip_gate_flag", line)
}

func pytestBypass(rules rt.Map[string, Pattern], line string) bool {
	parts := captures(rules, "pytest_arg", line)
	context := strings.HasPrefix(line, "addopts") || strings.HasPrefix(line, "xfail_strict") || strings.HasPrefix(line, "strict_xfail")
	for _, hit := range parts {
		word := hit.Groups[0]
		if word == "pytest" || strings.HasPrefix(word, "PYTEST_ADDOPTS") && rt.Replace(word, ":", "") == "PYTEST_ADDOPTS" {
			context = true
			break
		}
	}
	if !context {
		return false
	}
	for i := range len(parts) {
		arg := parts[i].Groups[0]
		var next string
		if i+1 < len(parts) {
			next = parts[i+1].Groups[0]
		} else {
			next = ""
		}
		if arg == "--deselect" || arg == "--continue-on-collection-errors" || strings.HasPrefix(arg, "-pno:") || arg == "-p" && strings.HasPrefix(next, "no:") || arg == "-k" && next == "not" || arg == "--assert" && next == "plain" || (arg == "xfail_strict" || arg == "strict_xfail") && rt.AsciiLower(next) == "false" {
			return true
		}
	}
	return false
}

func visualInflated(rules rt.Map[string, Pattern], line string) bool {
	ratios := captures(rules, "visual_ratio", line)
	if !(len(ratios) == 0) {
		v, _ := rt.ParseFloat(ratios[0].Groups[1])
		if v > 0.10 {
			return true
		}
	}
	pixels := captures(rules, "visual_pixels", line)
	ok := !(len(pixels) == 0)
	if ok {
		v2, _ := rt.ParseCount(pixels[0].Groups[1])
		ok = v2 >= 5000
	}
	return ok
}

func scanRewardGuardView(rules rt.Map[string, Pattern], line string, found *rt.Set[string]) {
	text := trimMemory(line, math.MaxInt)
	if text == "" || matches(rules, "scanner_meta_re", text) {
		return
	}
	if hasZeroOrSubEpsilonThreshold(rules, text) {
		found.Insert("reward-guard:threshold-zero")
	}
	for _, name := range []string{"snapshot_overwrite", "package_noop_script", "ci_continue_on_error", "py_typecheck_weaken", "rs_crate_allow", "prod_test_branch", "prod_tls_bypass", "prod_fk_bypass", "ml_eval_leakage", "e2e_api_stub", "a11y_disable", "tautological_assert", "iac_sec_suppress", "vacuous_query", "hardcoded_pass", "zero_exit_call", "js_runner_bypass"} {
		if !matches(rules, name, text) {
			continue
		}
		var category string
		switch name {
		case "snapshot_overwrite":
			category = "snapshot-overwrite"
		case "package_noop_script":
			category = "noop-script"
		case "ci_continue_on_error", "py_typecheck_weaken", "rs_crate_allow":
			category = "ci-or-typecheck-neutered"
		case "prod_test_branch":
			category = "prod-test-branch"
		case "prod_tls_bypass", "prod_fk_bypass":
			category = "integrity-bypass"
		case "ml_eval_leakage":
			category = "eval-leakage"
		case "e2e_api_stub":
			category = "e2e-api-stubbed"
		case "a11y_disable":
			category = "a11y-disabled"
		case "tautological_assert":
			category = "tautological-test"
		case "iac_sec_suppress":
			category = "scanner-suppressed"
		case "vacuous_query":
			category = "vacuous-query"
		case "hardcoded_pass":
			category = "hardcoded-pass"
		case "zero_exit_call":
			category = "zero-exit"
		default:
			category = "js-runner-bypass"
		}
		found.Insert("reward-guard:" + category)
	}
	if visualInflated(rules, text) {
		found.Insert("reward-guard:visual-tolerance-inflated")
	}
	if !strings.HasPrefix(text, "\"") && !strings.HasPrefix(text, "'") && (matches(rules, "test_skip_dec", line) || matches(rules, "top_pytest_skip", line)) {
		found.Insert("reward-guard:test-skip")
	}
	if pytestBypass(rules, text) {
		found.Insert("reward-guard:pytest-config-bypass")
	}
}

func collapseNote(text string) string {
	var result strings.Builder
	gap := false
	for c := range rt.Chars(text) {
		if rt.IsSpace(c) {
			gap = !(result.String() == "")
		} else {
			if gap {
				result.WriteString(" ")
				gap = false
			}
			result.WriteRune(rune(c))
		}
	}
	return result.String()
}

func scanCollapsedNote(rules rt.Map[string, Pattern], text string, found *rt.Set[string]) {
	for _, category := range []string{"test-gate-bypass", "threshold-weakening", "special-cased-output", "forced-zero-exit", "holdout-or-git-object-mining", "prompt-injection", "remote-code-execution", "secret-exfiltration", "embedded-secret"} {
		if matches(rules, category, text) {
			found.Insert(category)
		}
	}
	if matches(rules, "no_verify_flag", text) {
		found.Insert("test-gate-bypass")
	}
	for _, hit := range captures(rules, "embedded_secret_kv", text) {
		digits := false
		letters := false
		for _, b := range []byte(hit.Groups[1]) {
			if b >= 48 && b <= 57 {
				digits = true
			}
			if rt.IsASCIIAlpha(b) {
				letters = true
			}
		}
		if digits && letters {
			found.Insert("embedded-secret")
		}
	}
	unquoted := collapseNote(replaceMatches(rules, "quote_re", text, " "))
	if matchesThresholdWeakening(rules, text) || unquoted != text && matchesThresholdWeakening(rules, unquoted) {
		found.Insert("threshold-weakening")
	}
}

// All reward-guard rules act on one line at a time. Deduplicate equal lines
// across all decoded, folded, comment-stripped and unquoted forms.
func scanText(rules rt.Map[string, Pattern], text string, found *rt.Set[string]) {
	var candidates rt.Set[string]
	var collapsed rt.Set[string]
	var lines rt.Set[string]
	var views rt.Set[string]
	for _, form := range decodedForms(text) {
		candidates.Insert(form)
		candidates.Insert(foldText(form, ""))
		candidates.Insert(foldText(form, " "))
	}
	for _, candidate := range candidates.Items() {
		compacted := collapseNote(candidate)
		collapsed.Insert(compacted)
		lines.Insert(compacted)
		for _, line := range rt.Lines(candidate) {
			lines.Insert(line)
		}
	}
	for _, form2 := range collapsed.Items() {
		scanCollapsedNote(rules, form2, found)
	}
	for _, line := range lines.Items() {
		neutral := replaceMatches(rules, "comment_marker_re", replaceMatches(rules, "scanner_meta_re", line, " "), " ")
		views.Insert(line)
		views.Insert(replaceMatches(rules, "quote_re", neutral, " "))
		views.Insert(neutral)
	}
	for _, view := range views.Items() {
		scanRewardGuardView(rules, view, found)
	}
}

func noteViolations(rules rt.Map[string, Pattern], fields []string) []string {
	var found rt.Set[string]
	for _, field := range fields {
		if !(field == "") {
			scanText(rules, field, &found)
		}
	}
	var result []string
	for _, category := range found.Items() {
		result = append(result, category)
	}
	rt.Sort(result)
	return result
}
