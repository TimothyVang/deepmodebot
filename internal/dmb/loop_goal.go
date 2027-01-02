package dmb

import (
	"encoding/hex"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type LoopGoal struct {
	Fields            rt.Map[string, string]
	FrontmatterSha256 string
	Body              string
}

func loopNormcaseKey(raw string) string {
	path := rt.Replace(raw, "\\", "/")
	if sys.Target() == sys.Windows {
		return rt.AsciiLower(path)
	}
	return path
}

func loopRelative(candidate, root string) *string {
	parent := wsDisplay(root)
	var prefixValue string
	if strings.HasSuffix(parent, "/") {
		prefixValue = parent
	} else {
		prefixValue = parent + "/"
	}
	raw := wsDisplay(candidate)
	if !strings.HasPrefix(loopNormcaseKey(raw), loopNormcaseKey(prefixValue)) {
		return nil
	}
	rel := raw[len(prefixValue):len(raw)]
	if rel == "" || rel == "." || strings.HasPrefix(rel, "..") {
		return nil
	}
	return new(rel)
}

func loopRelInsideRoot(h *Host, candidate, root string) *string {
	path := wsAbsolute(h, candidate)
	dir := wsAbsolute(h, root)
	rel := loopRelative(path, dir)
	if rel != nil {
		return rel
	}
	return loopRelative(wsReal(h, path), wsReal(h, dir))
}

func loopAtOrInside(h *Host, path, root string) bool {
	v, err := realPath(h, path)
	if err != nil {
		return false
	}
	p := loopNormcaseKey(v)
	v2, err := realPath(h, root)
	if err != nil {
		return false
	}
	r := loopNormcaseKey(v2)
	ok := p == r
	if !ok {
		var v3 string
		if strings.HasSuffix(r, "/") {
			v3 = r
		} else {
			v3 = r + "/"
		}
		ok = strings.HasPrefix(p, v3)
	}
	return ok
}

func loopProjectRoot(h *Host, path string) (string, error) {
	probe := wsAbsolute(h, path)
	for !wsIsDir(h, probe) {
		parent, err := rt.ParentPathIn(rt.HostFlavor(), probe)
		if err != nil {
			break
		}
		if parent == probe {
			break
		}
		probe = parent
	}
	v, err := coverageGitRoot(h, probe)
	if err != nil {
		return "", DbError{Message: "the goal file must live inside a git repo (deepmodebot: Contain the work)"}
	}
	return v, nil
}

func loopReadText(h *Host, path, context string) (string, error) {
	v, err := h.Fs.ReadText(path)
	if err != nil {
		switch failure := err.(type) {
		case rt.Malformed:
			return "", DbError{Message: context + ": stream did not contain valid UTF-8"}
		case sys.IoError:
			return "", DbError{Message: context + ": " + gateMapError(failure.Kind)}
		default:
			panic("unreachable")
		}
	}
	return v, nil
}

func loopParseBoolField(fields rt.Map[string, string], key string, defaultValue bool, label string) (bool, error) {
	raw, _ := fields.Get(key)
	if raw == "" {
		return defaultValue, nil
	}
	subject := rt.AsciiLower(rt.Trim(raw))
	switch subject {
	case "true", "yes", "1":
		return true, nil
	case "false", "no", "0":
		return false, nil
	default:
		return false, DbError{Message: label + ": " + key + " must be true or false"}
	}
}

// Unlike command validation, goal arguments retain an unquoted trailing backslash.
func loopEscape(raw string, quote uint32, i *int, token *string) (bool, error) {
	if *i == len(raw) {
		if quote == 34 {
			return false, DbError{Message: "unterminated escape in double-quoted string"}
		}
	} else {
		next := rt.DecodeChar(raw, *i)
		n := next.C
		if quote == 0 || n == 34 || n == 92 || n == 36 || n == 96 || n == 10 {
			if quote != 0 || n != 10 {
				*token += string(rune(n))
			}
			*i += next.Len
			return true, nil
		}
	}
	return false, nil
}

func loopShlexSplit(raw string) ([]string, error) {
	var words []string
	token := ""
	active := false
	var quote uint32
	i := 0
	for i < len(raw) {
		ch := rt.DecodeChar(raw, i)
		i += ch.Len
		c := ch.C
		if quote == 0 && rt.IsSpace(c) {
			if active {
				words = append(words, token)
				token = ""
				active = false
			}
			continue
		}
		active = true
		if shellQuote(c, &quote) {
			continue
		}
		if c == 92 && quote != 39 {
			v, err := loopEscape(raw, quote, &i, &token)
			if err != nil {
				return nil, err
			}
			if v {
				continue
			}
		}
		token += string(rune(c))
	}
	if quote != 0 {
		return nil, DbError{Message: "unclosed quote in command string"}
	}
	if active {
		words = append(words, token)
	}
	return words, nil
}

func loopComponent(value string) bool {
	return value != "." && value != ".." && findRule(compileRule("^[a-zA-Z0-9_.-]+$"), value, 0) != nil
}

func loopBranch(value string) bool {
	if value == "" || strings.HasPrefix(value, "refs/") || strings.HasPrefix(value, "-") || strings.HasPrefix(value, "/") || strings.HasSuffix(value, "/") || strings.HasSuffix(value, ".") || strings.Contains(value, "..") {
		return false
	}
	for _, part := range rt.Split(value, "/") {
		if !loopComponent(part) || strings.HasPrefix(part, ".") || strings.HasSuffix(part, ".lock") {
			return false
		}
	}
	return true
}

func loopDeliveryFields(fields rt.Map[string, string], label string) error {
	keys := []string{"delivery_repo", "delivery_head", "delivery_base", "delivery_workflow"}
	var anyValue bool
	found := false
	for _, key := range keys {
		if fields.Lookup(key) != nil {
			anyValue = true
			found = true
			break
		}
	}
	if !found {
		anyValue = false
	}
	if !anyValue {
		return nil
	}
	for _, key2 := range keys {
		s, _ := fields.Get(key2)
		if s == "" || rt.Trim(s) != s {
			return DbError{Message: label + ": delivery: all four delivery fields are required"}
		}
	}
	v, _ := fields.Get("delivery_repo")
	pair := rt.Split(v, "/")
	if len(pair) != 2 || !loopComponent(pair[0]) || !loopComponent(pair[1]) {
		return DbError{Message: label + ": delivery: repository must be owner/repo"}
	}
	head, _ := fields.Get("delivery_head")
	base, _ := fields.Get("delivery_base")
	if head == base || !loopBranch(head) || !loopBranch(base) {
		return DbError{Message: label + ": delivery: head and base must be distinct branch names"}
	}
	workflow, _ := fields.Get("delivery_workflow")
	if !loopComponent(workflow) || strings.HasPrefix(workflow, ".") || !(strings.HasSuffix(workflow, ".yml") || strings.HasSuffix(workflow, ".yaml")) {
		return DbError{Message: label + ": delivery: workflow must be a .yml or .yaml basename"}
	}
	return nil
}

func loopPositive(fields rt.Map[string, string], key, label string) error {
	raw, ok := fields.Get(key)
	if !ok {
		return nil
	}
	ok2 := !gapDigits(raw)
	if !ok2 {
		v, _ := rt.ParseCount(raw)
		ok2 = v == 0
	}
	if ok2 {
		return DbError{Message: label + ": " + key + " must be a positive integer"}
	}
	return nil
}

func loopNumber(fields rt.Map[string, string], key string) float64 {
	raw, ok := fields.Get(key)
	if !ok {
		raw = "1"
	}
	if rt.Trim(raw) != raw {
		return -1.0
	}
	n, err := rt.ParseFloat(raw)
	if err != nil {
		n = -1.0
	}
	if rt.IsFinite(n) {
		return n
	}
	return -1.0
}

func loopGoalLimits(fields rt.Map[string, string], label string) error {
	for _, key := range []string{"max_iterations", "stall_after"} {
		if err := loopPositive(fields, key, label); err != nil {
			return err
		}
	}
	for _, key2 := range []string{"iteration_minutes", "check_minutes", "fast_check_minutes"} {
		if loopNumber(fields, key2) <= 0.0 {
			return DbError{Message: label + ": " + key2 + " must be a positive finite number"}
		}
	}
	cost, _ := fields.Get("max_cost_usd")
	if !(rt.Trim(cost) == "") {
		if _, err := loopParsePositiveCostUsd(cost, label+": max_cost_usd"); err != nil {
			return err
		}
	}
	for _, key3 := range []string{"forbid_slop", "forbid_reward_hacks", "protect_configs", "revert_on_fail"} {
		if _, err := loopParseBoolField(fields, key3, key3 != "revert_on_fail", label); err != nil {
			return err
		}
	}
	v, ok2 := fields.Get("rate_limit_retries")
	if !ok2 {
		v = "2"
	}
	if !gapDigits(v) {
		return DbError{Message: label + ": rate_limit_retries must be a non-negative integer"}
	}
	if loopNumber(fields, "cooldown_seconds") < 0.0 {
		return DbError{Message: label + ": cooldown_seconds must be a non-negative finite number"}
	}
	if loopNumber(fields, "rate_limit_backoff_seconds") <= 0.0 {
		return DbError{Message: label + ": rate_limit_backoff_seconds must be a positive finite number"}
	}
	retries, ok3 := fields.Get("harness_retries")
	if !ok3 {
		retries = "0"
	}
	digits, ok4 := strings.CutPrefix(retries, "+")
	if !ok4 {
		digits = retries
	}
	ok5 := !gapDigits(digits)
	if !ok5 {
		v2, err := rt.ParseCount(digits)
		if err != nil {
			v2 = 4294967296
		}
		ok5 = v2 > 4294967295
	}
	if ok5 {
		return DbError{Message: label + ": harness_retries must be a non-negative integer"}
	}
	for _, key4 := range []string{"harness_retry_backoff_seconds", "quota_wait_minutes"} {
		n := loopNumber(fields, key4)
		if n < 0.0 || n > 10080.0 {
			return DbError{Message: label + ": " + key4 + " must be a number from 0 to 10080"}
		}
	}
	return nil
}

func loopGoalOptions(fields rt.Map[string, string], label string) error {
	for _, key := range []string{"harness_args", "escalate_harness_args", "fallback_harness_args", "reward_artifacts", "reward_references", "reward_producers"} {
		raw, ok := fields.Get(key)
		if !ok {
			continue
		}
		if _, err := loopShlexSplit(raw); err != nil {
			failure := err.(DbError)
			return DbError{Message: label + ": " + key + " has invalid shell quoting: " + failure.Message}
		}
	}
	if fields.Lookup("escalate_after") != nil {
		if err := loopPositive(fields, "escalate_after", label); err != nil {
			return err
		}
		v, _ := fields.Get("escalate_harness_args")
		if rt.Trim(v) == "" {
			return DbError{Message: label + ": escalate_after requires escalate_harness_args"}
		}
	} else if fields.Lookup("escalate_harness_args") != nil {
		return DbError{Message: label + ": escalate_harness_args requires escalate_after"}
	}
	v, ok := fields.Get("fallback_harness_args")
	if !ok {
		v = "ok"
	}
	if rt.Trim(v) == "" {
		return DbError{Message: label + ": fallback_harness_args must not be empty"}
	}
	for _, key2 := range []string{"checkpoint_every", "active_sprint"} {
		if err := loopPositive(fields, key2, label); err != nil {
			return err
		}
	}
	v2, ok2 := fields.Get("mode")
	if !ok2 {
		v2 = "repair"
	}
	mode := rt.AsciiLower(rt.Trim(v2))
	if mode != "repair" && mode != "improve" {
		return DbError{Message: label + ": mode must be repair or improve"}
	}
	if err := loopPositive(fields, "cycles", label); err != nil {
		return err
	}
	v3, _ := fields.Get("reward_artifacts")
	if rt.Trim(v3) == "" {
		for _, key3 := range []string{"reward_references", "reward_producers"} {
			v4, _ := fields.Get(key3)
			if !(rt.Trim(v4) == "") {
				return DbError{Message: label + ": reward_references and reward_producers require reward_artifacts"}
			}
		}
	}
	return nil
}

func loopGoalFields(raw, label string) (rt.Map[string, string], error) {
	var fields rt.Map[string, string]
	for _, line := range rt.Lines(raw) {
		if strings.HasPrefix(rt.Trim(line), "#") {
			continue
		}
		colon, ok := rt.Find(line, ":")
		if !ok {
			continue
		}
		key := rt.Trim(line[:colon])
		if fields.Lookup(key) != nil {
			return rt.Map[string, string]{}, DbError{Message: label + ": duplicate frontmatter key '" + key + "'"}
		}
		value := rt.Trim(line[colon+1 : len(line)])
		if len(value) >= 2 && (value[0] == 34 || value[0] == 39) && value[len(value)-1] == value[0] {
			value = value[1 : len(value)-1]
		}
		fields.Insert(key, value)
	}
	if err := loopDeliveryFields(fields, label); err != nil {
		return rt.Map[string, string]{}, err
	}
	var missing []string
	for _, key := range []string{"goal", "check", "protect"} {
		v, _ := fields.Get(key)
		if v == "" {
			missing = append(missing, key)
		}
	}
	if !(len(missing) == 0) {
		return rt.Map[string, string]{}, DbError{Message: label + ": frontmatter needs " + strings.Join(missing, ", ")}
	}
	if err := loopGoalLimits(fields, label); err != nil {
		return rt.Map[string, string]{}, err
	}
	if err := loopGoalOptions(fields, label); err != nil {
		return rt.Map[string, string]{}, err
	}
	return fields, nil
}

func loopParseGoalText(text, label string) (LoopGoal, error) {
	var start int
	if strings.HasPrefix(text, "---\r\n") {
		start = 5
	} else if strings.HasPrefix(text, "---\n") {
		start = 4
	} else {
		start = 0
	}
	if start == 0 {
		return LoopGoal{}, DbError{Message: label + ": missing frontmatter"}
	}
	i := start
	for i+5 <= len(text) {
		if text[i] == 10 && text[i+1] == 45 && text[i+2] == 45 && text[i+3] == 45 {
			end := i + 4
			if text[end] == 13 {
				end++
			}
			if end < len(text) && text[end] == 10 {
				var last int
				if i > start && text[i-1] == 13 {
					last = i - 1
				} else {
					last = i
				}
				raw := text[start:last]
				fields, err := loopGoalFields(raw, label)
				if err != nil {
					return LoopGoal{}, err
				}
				return LoopGoal{Fields: fields, FrontmatterSha256: hex.EncodeToString(rt.SHA256([]byte(raw))), Body: text[end+1 : len(text)]}, nil
			}
		}
		i++
	}
	return LoopGoal{}, DbError{Message: label + ": missing frontmatter"}
}

func loopParseGoal(h *Host, path string) (LoopGoal, error) {
	v, err := loopReadText(h, path, path+": failed to read goal file")
	if err != nil {
		return LoopGoal{}, err
	}
	v2, err := loopParseGoalText(v, path)
	if err != nil {
		return LoopGoal{}, err
	}
	return v2, nil
}
