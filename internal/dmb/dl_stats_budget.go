package dmb

import (
	"math"
	"strconv"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type DlBudget struct {
	Total int64         `json:"total,required"`
	Used  int64         `json:"used,required"`
	Log   []jsonx.Value `json:"log,required"`
}

func dlReadFile(h *Host, path, label string) (string, error) {
	v, err := h.Fs.ReadText(path)
	if err != nil {
		switch failure := err.(type) {
		case rt.Malformed:
			return "", UsageError{Message: "failed reading " + label + ": stream did not contain valid UTF-8"}
		case sys.IoError:
			return "", UsageError{Message: "failed reading " + label + ": " + gateMapError(failure.Kind)}
		default:
			panic("unreachable")
		}
	}
	return v, nil
}

func dlSaveBudget(h *Host, path string, state DlBudget, action string) error {
	if err := h.Fs.WriteAtomic(path, []byte(prettyJSON(jsonx.Encode(state)))); err != nil {
		failure := err.(sys.IoError)
		return UsageError{Message: "failed " + action + " budget: " + gateMapError(failure.Kind)}
	}
	return nil
}

func dlOpenBudget(h *Host, dir, path string, total int64) (DlBudget, error) {
	if err := h.Fs.MakeDirAll(dir); err != nil {
		failure := err.(sys.IoError)
		return DlBudget{}, UsageError{Message: "failed creating " + dir + ": " + gateMapError(failure.Kind)}
	}
	if fileExists(h, path) {
		raw, err := dlReadFile(h, path, "budget")
		if err != nil {
			return DlBudget{}, err
		}
		v, err := jsonx.Decode[DlBudget](raw)
		if err != nil {
			bad := err.(jsonx.Bad)
			return DlBudget{}, UsageError{Message: "invalid budget JSON: " + guardJSONError(raw, bad)}
		}
		return v, nil
	}
	state := DlBudget{Total: total, Used: 0, Log: []jsonx.Value{}}
	if err := dlSaveBudget(h, path, state, "writing"); err != nil {
		return DlBudget{}, err
	}
	return state, nil
}

func dlBudget(h *Host, args []string) (string, error) {
	dir := args[0]
	path := nativeJoin(dir, "budget.json")
	action, ok := rt.At(args, 1)
	if !ok {
		action = "status"
	}
	fields := dlValues(args, []string{"--total", "--kind", "--note"}, 2)
	v, _ := fields.Get("--total")
	total, err := rt.ParseInt(v, int64(math.MaxInt64))
	if err != nil {
		total = 10
	}
	note, _ := fields.Get("--note")
	state, err := dlOpenBudget(h, dir, path, total)
	if err != nil {
		return "", err
	}
	if action == "spend" {
		if state.Used >= state.Total {
			return "", UsageError{Message: "forward-pass budget exhausted: make the final choice"}
		}
		state.Used++
		kind, ok4 := fields.Get("--kind")
		if !ok4 {
			kind = "generate"
		}
		row := "{\"k\":" + strconv.FormatInt(state.Used, 10) + ",\"kind\":" + jsonx.Encode(kind) + ",\"note\":" + jsonx.Encode(note) + `,"t":"` + cqIso(h) + "\"}"
		v2, err := jsonx.Parse(row)
		if err != nil {
			v2 = jsonx.Value{}
		}
		state.Log = append(state.Log, v2)
		if err := dlSaveBudget(h, path, state, "saving"); err != nil {
			return "", err
		}
		return "{\"remaining\":" + strconv.FormatInt(state.Total-state.Used, 10) + ",\"spent\":" + strconv.FormatInt(state.Used, 10) + "}", nil
	}
	if action == "refund" {
		if state.Used <= 0 {
			return "", UsageError{Message: "cannot refund: budget used is already 0"}
		}
		state.Used--
		state.Log = append(state.Log, cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "refund", B: cockpitStr(note)}}))
		if err := dlSaveBudget(h, path, state, "saving"); err != nil {
			return "", err
		}
		return `{"refunded":true,"remaining":` + strconv.FormatInt(state.Total-state.Used, 10) + "}", nil
	}
	return "{\"remaining\":" + strconv.FormatInt(state.Total-state.Used, 10) + ",\"total\":" + strconv.FormatInt(state.Total, 10) + ",\"used\":" + strconv.FormatInt(state.Used, 10) + "}", nil
}

func dlBudgetCLI(h *Host, args []string) (byte, error) {
	if len(args) == 0 {
		h.Stdio.Eprintln("dl wsp budget: missing <workdir>")
		return 2, nil
	}
	result, err := dlBudget(h, args)
	if err != nil {
		failure := err.(UsageError)
		h.Stdio.Eprintln("dl wsp budget: " + failure.Message)
		return 1, nil
	}
	if err := h.Stdio.Write([]byte(prettyJSON(result) + "\n")); err != nil {
		return 0, err
	}
	return 0, nil
}
