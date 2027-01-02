package dmb

import (
	"strconv"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type JudgeObservation struct {
	Meta   jsonx.Value   `json:"meta,required"`
	Reply  string        `json:"reply,required"`
	Cost   float64       `json:"cost,required"`
	Models []string      `json:"models,required"`
	Calls  []jsonx.Value `json:"calls,required"`
}

func outcomeEventText(h *Host, path string, optional bool) (*string, error) {
	text, err := h.Fs.ReadText(path)
	if err != nil {
		switch failure := err.(type) {
		case rt.Malformed:
			return nil, UsageError{Message: path + ": stream did not contain valid UTF-8"}
		case sys.IoError:
			if optional && failure.Kind == sys.NotFound {
				return nil, nil
			}
			return nil, UsageError{Message: path + ": " + gateMapError(failure.Kind)}
		default:
			panic("unreachable")
		}
	}
	return new(text), nil
}

func outcomeEventJSON(h *Host, folder, name string) (jsonx.Value, error) {
	path, err := workflowInside(h, folder, name)
	if err != nil {
		return jsonx.Value{}, err
	}
	v, err := outcomeEventText(h, path, false)
	if err != nil {
		return jsonx.Value{}, err
	}
	text := rt.Or(v, "")
	v2, err := jsonx.Parse(text)
	if err != nil {
		bad := err.(jsonx.Bad)
		return jsonx.Value{}, UsageError{Message: path + ": " + guardJSONError(text, bad)}
	}
	return v2, nil
}

func outcomeLoadJudgeObservations(h *Host, root, prefixValue string, reparse bool) ([]rt.Tuple2[string, JudgeObservation], error) {
	if !outcomeSlug(prefixValue) {
		return nil, UsageError{Message: "expected a lowercase run prefix"}
	}
	runs, err := workflowInside(h, root, ".scratch/"+prefixValue+"-runs")
	if err != nil {
		return nil, err
	}
	raw, err := outcomeEventJSON(h, runs, "judge-models.json")
	if err != nil {
		return nil, err
	}
	models, _ := jsonx.Decode[[]string](raw.Encode())
	if len(models) != 2 || models[0] == models[1] || models[0] == "" || models[1] == "" {
		return nil, UsageError{Message: "expected two distinct judge model IDs"}
	}
	var pending []rt.Tuple2[string, string]
	var inputs []rt.Tuple2[string, JudgeObservation]
	for i := range 2 {
		label := "judge-" + strconv.Itoa(i+1)
		run, err := workflowInside(h, runs, label)
		if err != nil {
			return nil, err
		}
		meta, err := outcomeEventJSON(h, run, "meta.json")
		if err != nil {
			return nil, err
		}
		if rt.Or(hookString(meta, "pack"), "") == "" {
			return nil, UsageError{Message: label + ": missing judge pack"}
		}
		trace, err := outcomeReadTrace(h, run, false)
		if err != nil {
			return nil, err
		}
		path, err := workflowInside(h, run, "reply.md")
		if err != nil {
			return nil, err
		}
		var saved *string
		if reparse {
			v, err := outcomeEventText(h, path, true)
			if err != nil {
				return nil, err
			}
			saved = v
		} else {
			saved = nil
		}
		reply := rt.Replace(rt.Replace(outcomeTrim(rt.Or(saved, trace.Reply)), "\r\n", "\n"), "\r", "\n")
		if saved == nil {
			pending = append(pending, rt.Tuple2[string, string]{A: path, B: workflowLocalText(reply + "\n")})
		}
		inputs = append(inputs, rt.Tuple2[string, JudgeObservation]{A: models[i], B: JudgeObservation{Meta: meta, Reply: reply, Cost: trace.Cost, Models: trace.Models, Calls: trace.Calls}})
	}
	// Validate both inputs before writing either judge's reply.
	for _, item := range pending {
		if reparse {
			if err := workflowWriteNew(h, item.A, []byte(item.B)); err != nil {
				return nil, err
			}
		} else if err := h.Fs.WriteAtomic(item.A, []byte(item.B)); err != nil {
			failure := err.(sys.IoError)
			return nil, UsageError{Message: item.A + ": " + gateMapError(failure.Kind)}
		}
	}
	return inputs, nil
}

func outcomeJudgeInputs(h *Host, root string, args []string) (jsonx.Value, error) {
	if len(args) != 1 && !(len(args) == 2 && args[1] == "--reparse") {
		return jsonx.Value{}, UsageError{Message: "expected RUN_PREFIX [--reparse]"}
	}
	observations, err := outcomeLoadJudgeObservations(h, root, args[0], len(args) == 2)
	if err != nil {
		return jsonx.Value{}, err
	}
	var results []jsonx.Value
	for _, item := range observations {
		data, err := jsonx.Parse(jsonx.Encode(item.B))
		if err != nil {
			return jsonx.Value{}, UsageError{Message: "invalid judge observation"}
		}
		results = append(results, tourRows([]jsonx.Value{cockpitStr(item.A), data}))
	}
	return tourRows(results), nil
}
