package dmb

import (
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

// Plan generation and replay validation only need the task count at each
// undo boundary. Keep a stack of counts instead of copying the visible rows.
type AppCounts struct {
	Count int
	Undo  []int
}

func appApply(state *AppCounts, row jsonx.Value) error {
	op := rt.Or(hookString(row, "op"), "")
	var fields int
	if op == "clear" || op == "undo" {
		fields = 1
	} else {
		fields = 2
	}
	if len(ompKeys(row)) != fields {
		return UsageError{Message: "unexpected action fields"}
	}
	if op == "undo" {
		v, ok := rt.Pop(&state.Undo)
		if !ok {
			v = state.Count
		}
		state.Count = v
		return nil
	}
	if op == "add" {
		found := hookString(row, "text")
		if found == nil {
			return UsageError{Message: "missing task text"}
		}
		text := *found
		if gapChars(text) > 256 || strings.Contains(text, "\x00") || strings.Contains(text, "\n") || strings.Contains(text, "\r") {
			return UsageError{Message: "task text must be single-line, at most 256 characters"}
		}
		if outcomeTrim(text) == "" {
			return nil
		}
	} else if op == "delete" || op == "toggle" {
		index, _ := row.Get("index")
		if !evalInteger(index) || rt.Or(index.AsInt(), state.Count) >= state.Count {
			return UsageError{Message: "action index is outside the current task list"}
		}
	} else if op != "clear" {
		return UsageError{Message: "unknown action"}
	}
	state.Undo = append(state.Undo, state.Count)
	if op == "add" {
		state.Count++
	}
	if op == "delete" {
		state.Count--
	}
	if op == "clear" {
		state.Count = 0
	}
	return nil
}

func appBuiltin(rng *ImpactRandom, state *AppCounts) (jsonx.Value, error) {
	choices := []string{"add", "add", "undo", "clear", "toggle", "delete", "toggle"}
	var v int
	if state.Count == 0 {
		v = 4
	} else {
		v = 7
	}
	op := choices[impactBelow(rng, v)]
	row := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "op", B: cockpitStr(op)}})
	if op == "add" {
		texts := []string{"", "   ", " duplicate ", "duplicate", "<img src=x onerror=alert(1)>", "日本語 café", "🧪 task", strings.Repeat("x", 256), "quote \" & < >", "\ttrim\t"}
		row = tourPut(row, "text", cockpitStr(texts[impactBelow(rng, len(texts))]))
	} else if op == "delete" || op == "toggle" {
		row = tourPut(row, "index", cockpitNum(impactBelow(rng, state.Count)))
	}
	if err := appApply(state, row); err != nil {
		return jsonx.Value{}, err
	}
	return row, nil
}

func appGenerate(seed jsonx.Value, steps int, subject *jsonx.Value) (jsonx.Value, error) {
	if steps > 10000 || !evalInteger(seed) {
		return jsonx.Value{}, UsageError{Message: "seed must be integer and steps must be 0..10000"}
	}
	rng, err := impactRandom(seed)
	if err != nil {
		return jsonx.Value{}, err
	}
	var actions []jsonx.Value
	v2 := rt.Tuple2[string, jsonx.Value]{A: "seed", B: seed}
	var v int
	if subject != nil {
		v = 2
	} else {
		v = 1
	}
	plan := cockpitObject([]rt.Tuple2[string, jsonx.Value]{v2, rt.Tuple2[string, jsonx.Value]{A: "schema", B: cockpitNum(v)}})
	if subject != nil {
		ops := rulesRows(*subject, "operations")
		if len(ops) == 0 {
			return jsonx.Value{}, UsageError{Message: "subject requires named operations"}
		}
		for range steps {
			var op jsonx.Value = ops[impactBelow(&rng, len(ops))]
			v3, _ := op.Get("name")
			row := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "op", B: v3}})
			values := rulesRows(op, "values")
			if !(len(values) == 0) {
				row = tourPut(row, "value", values[impactBelow(&rng, len(values))])
			}
			actions = append(actions, row)
		}
		plan = tourPut(plan, "subject", *subject)
	} else {
		state := AppCounts{Undo: []int{}}
		for range steps {
			v3, err := appBuiltin(&rng, &state)
			if err != nil {
				return jsonx.Value{}, err
			}
			actions = append(actions, v3)
		}
	}
	return tourPut(plan, "actions", tourRows(actions)), nil
}

func appValidate(h *Host, root, target string, plan jsonx.Value, trust bool) error {
	version, _ := plan.Get("schema")
	n := rt.Or(version.AsInt(), 0)
	if !evalInteger(version) || n != 1 && n != 2 || len(ompKeys(plan)) != n+2 {
		return UsageError{Message: "expected schema 1 or 2 replay"}
	}
	v, _ := plan.Get("actions")
	actions, err := impactSummaryArray(v, "expected actions")
	if err != nil {
		return err
	}
	ok4 := len(actions) > 10000
	if !ok4 {
		v2, _ := plan.Get("seed")
		ok4 = !evalInteger(v2)
	}
	if ok4 {
		return UsageError{Message: "invalid seed or action count"}
	}
	if n == 2 {
		subject, _ := plan.Get("subject")
		if err := appSubject(h, root, target, subject, trust); err != nil {
			return err
		}
		if err := appSubjectActions(subject, actions); err != nil {
			return err
		}
		return nil
	}
	state := AppCounts{Undo: []int{}}
	for _, row := range actions {
		if err := appApply(&state, row); err != nil {
			return err
		}
	}
	return nil
}
