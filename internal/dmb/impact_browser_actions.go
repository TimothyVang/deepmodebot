package dmb

import (
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func browserFrameCall(h *Host, pw *AppBrowser, method string, params jsonx.Value) (jsonx.Value, error) {
	frame := pw.Frame
	response, err := browserCall(h, pw, frame, method, params)
	if err != nil {
		return jsonx.Value{}, err
	}
	v, _ := response.Get("value")
	return v, nil
}

func browserLocator(selector string) jsonx.Value {
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "selector", B: cockpitStr(selector)}, rt.Tuple2[string, jsonx.Value]{A: "strict", B: jsonx.Bool(true)}})
}

func browserAct(h *Host, pw *AppBrowser, action jsonx.Value, selector, method string) error {
	params := browserLocator(selector)
	if method == "fill" {
		v, _ := action.Get("value")
		params = tourPut(params, "value", v)
	}
	if method == "select" {
		v, _ := action.Get("value")
		option := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "valueOrLabel", B: v}})
		params = tourPut(params, "options", tourRows([]jsonx.Value{option}))
	}
	var api string
	if method == "select" {
		api = "selectOption"
	} else {
		api = method
	}
	if _, err := browserFrameCall(h, pw, api, params); err != nil {
		return err
	}
	return nil
}

func browserBuiltin(h *Host, pw *AppBrowser, action jsonx.Value) error {
	op := boardDisplay(action, "op", "")
	selector := "#" + op
	if op == "add" {
		v2 := browserLocator("#text")
		v, _ := action.Get("text")
		params := tourPut(v2, "value", v)
		if _, err := browserFrameCall(h, pw, "fill", params); err != nil {
			return err
		}
	} else if op == "toggle" || op == "delete" {
		v, _ := action.Get("index")
		i := rt.Or(v.AsInt(), 0)
		selector = "#tasks > li >> nth=" + strconv.Itoa(i) + " >> button[data-action='" + op + "']"
	} else if op == "undo" {
		enabled, err := browserFrameCall(h, pw, "isEnabled", browserLocator("#undo"))
		if err != nil {
			return err
		}
		if rt.Equal(enabled.AsBool(), new(false)) {
			return nil
		}
	}
	if err := browserAct(h, pw, action, selector, "click"); err != nil {
		return err
	}
	return nil
}

func browserState(h *Host, pw *AppBrowser) (jsonx.Value, error) {
	// Fixed DOM read for the bundled application. User content is never code here.
	expr := strings.Join([]string{"JSON.stringify({tasks:Array.from(document.querySelectorAll('#tasks > li'),", "r=>[r.querySelector('span').textContent,r.querySelector('button').getAttribute('aria-pressed')==='true']),", "count:Number(document.querySelector('#count').textContent),undo:!document.querySelector('#undo').disabled,", "input:document.querySelector('#text').value})"}, "")
	arg := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "value", B: cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "v", B: cockpitStr("undefined")}})}, rt.Tuple2[string, jsonx.Value]{A: "handles", B: tourRows([]jsonx.Value{})}})
	params := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "expression", B: cockpitStr(expr)}, rt.Tuple2[string, jsonx.Value]{A: "arg", B: arg}})
	value, err := browserFrameCall(h, pw, "evaluateExpression", params)
	if err != nil {
		return jsonx.Value{}, err
	}
	v, err := jsonx.Parse(rt.Or(hookString(value, "s"), ""))
	if err != nil {
		return jsonx.Value{}, UsageError{Message: "missing browser observation"}
	}
	return v, nil
}

func browserEventOut(h *Host, row jsonx.Value) error {
	if err := h.Stdio.Write([]byte(row.Encode() + "\n")); err != nil {
		switch err.(type) {
		default:
			return UsageError{Message: "cannot record browser event"}
		}
	}
	return nil
}

func browserSubjectState(h *Host, pw *AppBrowser, spec, operation jsonx.Value) (jsonx.Value, error) {
	checks := rulesRows(spec, "invariants")
	for _, item := range rulesRows(operation, "after") {
		checks = append(checks, item)
	}
	var observed []jsonx.Value
	valid := true
	for _, check := range checks {
		var method string
		subject := boardDisplay(check, "property", "")
		switch subject {
		case "count":
			method = "queryCount"
		case "checked":
			method = "isChecked"
		case "enabled":
			method = "isEnabled"
		case "value":
			method = "inputValue"
		default:
			method = "innerText"
		}
		selector := boardDisplay(check, "locator", "")
		var params jsonx.Value
		if method == "queryCount" {
			params = cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "selector", B: cockpitStr(selector)}})
		} else {
			params = browserLocator(selector)
		}
		result, err := browserFrameCall(h, pw, method, params)
		if err != nil {
			return jsonx.Value{}, err
		}
		if !appPredicate(check, result) {
			valid = false
		}
		observed = append(observed, result)
	}
	values := tourRows(observed)
	if err := browserEventOut(h, cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "event", B: cockpitStr("subject-observed")}, rt.Tuple2[string, jsonx.Value]{A: "assertions", B: tourRows(checks)}, rt.Tuple2[string, jsonx.Value]{A: "observed", B: values}})); err != nil {
		return jsonx.Value{}, err
	}
	if !valid {
		return jsonx.Value{}, UsageError{Message: "subject invariant violated"}
	}
	return values, nil
}

func browserSteps(h *Host, pw *AppBrowser, plan jsonx.Value) error {
	spec, _ := plan.Get("subject")
	custom := spec.IsObject()
	model := AppModel{Tasks: []rt.Tuple2[string, bool]{}, History: [][]rt.Tuple2[string, bool]{}}
	var initial jsonx.Value
	if custom {
		v, err := browserSubjectState(h, pw, spec, jsonx.Value{})
		if err != nil {
			return err
		}
		initial = v
	} else {
		v, err := browserState(h, pw)
		if err != nil {
			return err
		}
		initial = v
	}
	if !custom && !evalJSONEqual(appVisible(model), initial) {
		return UsageError{Message: "unexpected initial application state"}
	}
	if err := browserEventOut(h, cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "event", B: cockpitStr("initial")}, rt.Tuple2[string, jsonx.Value]{A: "observed", B: initial}})); err != nil {
		return err
	}
	actions := rulesRows(plan, "actions")
	for i := range len(actions) {
		var action jsonx.Value = actions[i]
		if err := browserEventOut(h, cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "event", B: cockpitStr("dispatch")}, rt.Tuple2[string, jsonx.Value]{A: "index", B: cockpitNum(i)}, rt.Tuple2[string, jsonx.Value]{A: "action", B: action}})); err != nil {
			return err
		}
		var state jsonx.Value
		if custom {
			var op jsonx.Value
			found := false
			for _, item := range rulesRows(spec, "operations") {
				if boardDisplay(item, "name", "") == boardDisplay(action, "op", "") {
					op = item
					found = true
					break
				}
			}
			if !found {
				return UsageError{Message: "unknown application operation"}
			}
			if err := browserAct(h, pw, action, boardDisplay(op, "locator", ""), boardDisplay(op, "action", "")); err != nil {
				return err
			}
			v2, err := browserSubjectState(h, pw, spec, op)
			if err != nil {
				return err
			}
			state = v2
		} else {
			if err := browserBuiltin(h, pw, action); err != nil {
				return err
			}
			value, err := browserState(h, pw)
			if err != nil {
				return err
			}
			if !appModelApply(&model, action) || !evalJSONEqual(appVisible(model), value) {
				return UsageError{Message: "visible workflow invariant violated"}
			}
			state = value
		}
		if err := browserEventOut(h, cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "event", B: cockpitStr("observed")}, rt.Tuple2[string, jsonx.Value]{A: "index", B: cockpitNum(i)}, rt.Tuple2[string, jsonx.Value]{A: "observed", B: state}})); err != nil {
			return err
		}
	}
	return nil
}
