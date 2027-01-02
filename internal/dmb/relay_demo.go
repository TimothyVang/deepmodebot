package dmb

import (
	"strconv"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func relayTargetRows(filter string) jsonx.Value {
	var rows []jsonx.Value
	for _, target := range relayDemoTargets(filter) {
		rows = append(rows, cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "targetId", B: cockpitStr(target.ID)}, rt.Tuple2[string, jsonx.Value]{A: "title", B: cockpitStr(target.Title)}, rt.Tuple2[string, jsonx.Value]{A: "location", B: cockpitStr(target.Location)}, rt.Tuple2[string, jsonx.Value]{A: "owned", B: jsonx.Bool(target.Owned)}}))
	}
	return tourRows(rows)
}

func relayControl(item RelayControl) jsonx.Value {
	fields := []rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "id", B: cockpitNum(item.ID)}, rt.Tuple2[string, jsonx.Value]{A: "role", B: cockpitStr(item.Role)}, rt.Tuple2[string, jsonx.Value]{A: "states", B: modelList(item.States)}}
	if !(item.Name == "") {
		fields = append(fields, rt.Tuple2[string, jsonx.Value]{A: "name", B: cockpitStr(item.Name)})
	}
	if item.Value != nil {
		var json jsonx.Value
		switch kind := item.Value.(type) {
		case RelayValueText:
			json = cockpitStr(kind.Value)
		case RelayValueNumber:
			v, err := jsonx.Parse(rt.ShowFloat(kind.Value))
			if err != nil {
				v = jsonx.Value{}
			}
			json = v
		}
		fields = append(fields, rt.Tuple2[string, jsonx.Value]{A: "value", B: json})
	}
	if item.Description != nil {
		fields = append(fields, rt.Tuple2[string, jsonx.Value]{A: "description", B: cockpitStr(*item.Description)})
	}
	if item.Keyshortcuts != nil {
		fields = append(fields, rt.Tuple2[string, jsonx.Value]{A: "keyshortcuts", B: cockpitStr(*item.Keyshortcuts)})
	}
	if item.Bounds != nil {
		v, err := jsonx.Parse("[" + strconv.FormatInt((*item.Bounds)[0], 10) + "," + strconv.FormatInt((*item.Bounds)[1], 10) + "," + strconv.FormatInt((*item.Bounds)[2], 10) + "," + strconv.FormatInt((*item.Bounds)[3], 10) + "]")
		if err != nil {
			v = jsonx.Value{}
		}
		fields = append(fields, rt.Tuple2[string, jsonx.Value]{A: "bounds", B: v})
	}
	return cockpitObject(fields)
}

func relayObservation(view RelayObservation) jsonx.Value {
	var elements []jsonx.Value
	for _, item := range view.Elements {
		elements = append(elements, relayControl(item))
	}
	viewport := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "width", B: cockpitNum(view.Width)}, rt.Tuple2[string, jsonx.Value]{A: "height", B: cockpitNum(view.Height)}, rt.Tuple2[string, jsonx.Value]{A: "scale", B: cockpitNum(view.Scale)}})
	fields := []rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "targetId", B: cockpitStr(view.Target.ID)}, rt.Tuple2[string, jsonx.Value]{A: "location", B: cockpitStr(view.Target.Location)}, rt.Tuple2[string, jsonx.Value]{A: "title", B: cockpitStr(view.Target.Title)}, rt.Tuple2[string, jsonx.Value]{A: "revision", B: cockpitNum(view.Revision)}, rt.Tuple2[string, jsonx.Value]{A: "viewport", B: viewport}, rt.Tuple2[string, jsonx.Value]{A: "elements", B: tourRows(elements)}}
	if view.Text != nil {
		fields = append(fields, rt.Tuple2[string, jsonx.Value]{A: "text", B: cockpitStr(*view.Text)})
	}
	return cockpitObject(fields)
}

func relayDemoInvalid(op string) UsageError {
	return UsageError{Message: "Invalid relay operation or arguments: " + op}
}

func relayDemoInteger(value jsonx.Value) *int {
	found := value.AsFloat()
	if found == nil {
		return nil
	}
	n := *found
	if n < 0.0 || n > 9007199254740991.0 {
		return nil
	}
	if float64(int(n)) != n {
		return nil
	}
	return new(int(n))
}

func relayDemoAct(app *RelayDemo, target string, args jsonx.Value) (jsonx.Value, error) {
	invalid := relayDemoInvalid("act")
	v, _ := args.Get("op")
	found := v.AsString()
	if found == nil {
		return jsonx.Value{}, invalid
	}
	action := *found
	if !ciIn([]string{"click", "fill", "press", "select", "check", "uncheck", "scroll", "invoke"}, action) {
		return jsonx.Value{}, invalid
	}
	v2, _ := args.Get("id")
	found2 := relayDemoInteger(v2)
	if found2 == nil {
		return jsonx.Value{}, invalid
	}
	id := *found2
	v3, _ := args.Get("revision")
	found3 := relayDemoInteger(v3)
	if found3 == nil {
		return jsonx.Value{}, invalid
	}
	revision := *found3
	v4, ok4 := args.Get("value")
	if !ok4 {
		v4 = cockpitStr("")
	}
	found4 := v4.AsString()
	if found4 == nil {
		return jsonx.Value{}, invalid
	}
	value := *found4
	v5, ok5 := args.Get("key")
	if !ok5 {
		v5 = cockpitStr("")
	}
	found5 := v5.AsString()
	if found5 == nil {
		return jsonx.Value{}, invalid
	}
	key := *found5
	if id == 0 {
		return jsonx.Value{}, invalid
	}
	request := RelayAction{Target: target, ID: id, Revision: revision, Op: action, Value: value, Key: key}
	next, err := relayDemoApply(app, request)
	if err != nil {
		failure := err.(RelayAdapterError)
		return jsonx.Value{}, UsageError{Message: failure.Message}
	}
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "ok", B: jsonx.Bool(true)}, rt.Tuple2[string, jsonx.Value]{A: "revision", B: cockpitNum(next)}}), nil
}

func relayDemoWait(app RelayDemo, target string, args jsonx.Value) (jsonx.Value, error) {
	v, _ := args.Get("textContains")
	text := rt.Or(v.AsString(), "")
	v2, ok2 := args.Get("timeoutMs")
	if !ok2 {
		v2 = cockpitNum(5000)
	}
	timeout := rt.Or(relayDemoInteger(v2), 60001)
	if text == "" || timeout > 60000 {
		return jsonx.Value{}, relayDemoInvalid("waitFor")
	}
	matched, revision, err := relayDemoSample(app, target, text)
	if err != nil {
		failure := err.(RelayAdapterError)
		return jsonx.Value{}, UsageError{Message: failure.Message}
	}
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "matched", B: jsonx.Bool(matched)}, rt.Tuple2[string, jsonx.Value]{A: "revision", B: cockpitNum(revision)}}), nil
}

func relayDispatch(app *RelayDemo, op string, args jsonx.Value) (jsonx.Value, error) {
	if op == "targets" {
		v, ok := args.Get("filter")
		if !ok {
			v = cockpitStr("")
		}
		if found := v.AsString(); found != nil {
			return relayTargetRows(*found), nil
		}
	}
	v, _ := args.Get("targetId")
	target := rt.Or(v.AsString(), "")
	if target == "" {
		return jsonx.Value{}, UsageError{Message: "targetId is required"}
	}
	switch op {
	case "observe":
		v2, ok2 := args.Get("includeText")
		if !ok2 {
			v2 = jsonx.Bool(true)
		}
		found := v2.AsBool()
		if found == nil {
			return jsonx.Value{}, relayDemoInvalid(op)
		}
		includeText := *found
		view, err := relayDemoObserve(*app, target, includeText)
		if err != nil {
			failure := err.(RelayAdapterError)
			return jsonx.Value{}, UsageError{Message: failure.Message}
		}
		return relayObservation(view), nil
	case "act":
		v3, err := relayDemoAct(app, target, args)
		if err != nil {
			return jsonx.Value{}, err
		}
		return v3, nil
	case "waitFor":
		v4, err := relayDemoWait(*app, target, args)
		if err != nil {
			return jsonx.Value{}, err
		}
		return v4, nil
	default:
		return jsonx.Value{}, relayDemoInvalid(op)
	}
}
