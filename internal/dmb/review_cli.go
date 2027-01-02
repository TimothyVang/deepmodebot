package dmb

import (
	"math"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func rvStdin(h *Host) ([]byte, error) {
	bytesValue, err := h.Stdio.ReadAll(math.MaxInt)
	if err != nil {
		return nil, UsageError{Message: "cannot read stdin"}
	}
	raw, err := rt.Text(bytesValue)
	if err != nil {
		return nil, UsageError{Message: "invalid UTF-8 on stdin"}
	}
	var out []byte
	for _, b := range []byte(raw) {
		out = append(out, b)
	}
	return out, nil
}

func rvArray(value jsonx.Value, name string) ([]jsonx.Value, error) {
	v, err := impactSummaryArray(value, name+" must be an array")
	if err != nil {
		return nil, err
	}
	return v, nil
}

func rvOptional(value jsonx.Value, key string) ([]jsonx.Value, error) {
	v, v2 := value.Get(key)
	if result := rt.TryOK(v, v2, rt.NotFound{}); result.Err == nil {
		v3, err := rvArray(result.Value, key)
		if err != nil {
			return nil, err
		}
		return v3, nil
	}
	return []jsonx.Value{}, nil
}

func rvText(value jsonx.Value, name string) (string, error) {
	s := rt.Or(value.AsString(), "")
	if s == "" {
		return "", UsageError{Message: "missing or invalid " + name}
	}
	return s, nil
}

func rvParse(bytesValue []byte) (jsonx.Value, error) {
	raw, err := rt.Text(bytesValue)
	if err != nil {
		return jsonx.Value{}, UsageError{Message: "invalid UTF-8"}
	}
	v, err := jsonx.Parse(raw)
	if err != nil {
		bad := err.(jsonx.Bad)
		return jsonx.Value{}, UsageError{Message: guardJSONError(raw, bad)}
	}
	return v, nil
}

func rvLoad(h *Host, path string) (jsonx.Value, error) {
	v, err := wfRead(h, path)
	if err != nil {
		return jsonx.Value{}, err
	}
	v2, err := rvParse(v)
	if err != nil {
		return jsonx.Value{}, err
	}
	return v2, nil
}

func rvScoreArgs(h *Host, root string, args []string) (jsonx.Value, error) {
	if len(args) == 1 && args[0] == "--stdin" {
		packet, err := controlPacket(h)
		if err != nil {
			return jsonx.Value{}, err
		}
		v, _ := packet.Get("run")
		v2, _ := packet.Get("adjudication")
		v3, _ := packet.Get("corpus")
		v4, _ := packet.Get("run_digest")
		v5, err := rvText(v4, "run digest")
		if err != nil {
			return jsonx.Value{}, err
		}
		v6, err := rvScore(v, v2, v3, v5)
		if err != nil {
			return jsonx.Value{}, err
		}
		return v6, nil
	}
	if len(args) == 2 {
		v, err := rvFromFiles(h, root, args[0], args[1])
		if err != nil {
			return jsonx.Value{}, err
		}
		return v, nil
	}
	return jsonx.Value{}, UsageError{Message: "expected RUN ADJUDICATION or --stdin"}
}

func rvOutput(h *Host, root, sub string, args []string) (int32, string, error) {
	if sub == "review-prepare" {
		if !(len(args) == 0) && (len(args) != 2 || args[0] != "--corpus") {
			return 0, "", UsageError{Message: "expected [--corpus FILE]"}
		}
		v, ok := rt.At(args, 1)
		if !ok {
			v = "evals/review/cases-v2.json"
		}
		v2, err := rvPrepare(h, root, v)
		if err != nil {
			return 0, "", err
		}
		return 0, v2, nil
	}
	if sub == "review-adjudicate" {
		if len(args) != 3 || args[1] != "--out" {
			return 0, "", UsageError{Message: "expected RUN --out OUTPUT"}
		}
		v, err := rvAdjudicate(h, root, args[0], args[2])
		if err != nil {
			return 0, "", err
		}
		return 0, v + "\n", nil
	}
	var result jsonx.Value
	switch sub {
	case "review-score":
		v2, err := rvScoreArgs(h, root, args)
		if err != nil {
			return 0, "", err
		}
		result = v2
	case "review-incremental":
		v3, err := rvIncremental(h, root, args)
		if err != nil {
			return 0, "", err
		}
		result = v3
	case "review-bind-change":
		v4, err := rvBindChange(h, root, args)
		if err != nil {
			return 0, "", err
		}
		result = v4
	case "review-reliability":
		v5, err := rvReliability(h, root, args)
		if err != nil {
			return 0, "", err
		}
		result = v5
	case "review-rereview":
		v6, err := rvRereview(h, root, args)
		if err != nil {
			return 0, "", err
		}
		result = v6
	default:
		return 0, "", UsageError{Message: "unknown review command " + sub}
	}
	var code int32
	if sub == "review-rereview" && !mcpBool(result, "converged") {
		code = 1
	} else {
		code = 0
	}
	return code, prettyJSON(orderedJSON(result)) + "\n", nil
}

func rvCommand(h *Host, root, sub string, args []string) (int32, string, string) {
	if sub == "review-reproduce" {
		return rvReproduce(h, root, args)
	}
	code, out, err := rvOutput(h, root, sub, args)
	if err != nil {
		failure := err.(UsageError)
		return 2, "", "error: " + failure.Message + "\n"
	}
	return code, out, ""
}
