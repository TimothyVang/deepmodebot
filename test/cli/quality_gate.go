package main

import (
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

const handlerPath string = "src/app.py"

const handlerKey string = "src/app.py::handle"

const handlerReason string = "Keep protocol frame transitions inline to preserve parser allocation limits"

const handlerBase string = `X = 1

def handle(x):
    if x > 0:
        return x
    return 0
`

const handlerClean string = `X = 1

def handle(x):
    if x > 0:
        return x
    return 0

def fmt(x):
    return str(x)
`

const handlerNested string = `X = 1

def handle(x, a, b, c):
    if x > 0:
        if a:
            if b:
                if c:
                    return 1
                else:
                    return 2
    return 0
`

func gateCommand(h *Host, c *Quality, cmd string, args []string, status byte, cross, text bool) (jsonx.Value, error) {
	var exe string
	if cross {
		exe = c.Reader
	} else {
		exe = c.Writer
	}
	argv := extended([]string{"gate", "quality", cmd, "--root", c.Local.Repo}, args)
	json := !text && status != 2
	if json && cmd != "hook-check" {
		argv = append(argv, "--json")
	}
	v, err := qualityInvoke(h, c, exe, argv, status, json, false)
	if err != nil {
		return jsonx.Value{}, err
	}
	return v, nil
}

func gateVerdict(h *Host, c *Quality, want string, args []string, cross bool) (jsonx.Value, error) {
	pass := want == "CODE_QUALITY_PASSED" || want == "NO_CODE_CHANGES" || want == "NO_FUNCTION_CHANGES"
	var v byte
	if pass {
		v = 0
	} else {
		v = 1
	}
	doc, err := gateCommand(h, c, "verdict", args, v, cross, false)
	if err != nil {
		return jsonx.Value{}, err
	}
	v2, err := field(doc, "verdict")
	if err != nil {
		return jsonx.Value{}, err
	}
	if err := require(rt.Equal(v2.AsString(), new(want)), "expected "+want+" in "+doc.Encode()); err != nil {
		return jsonx.Value{}, err
	}
	if err := qualityBool(doc, "passed", pass); err != nil {
		return jsonx.Value{}, err
	}
	if err := qualityBool(doc, "block", !pass); err != nil {
		return jsonx.Value{}, err
	}
	return doc, nil
}

func gateHook(h *Host, c *Quality, event string, block bool, args []string) (jsonx.Value, error) {
	doc, err := gateCommand(h, c, "hook-check", extended([]string{"--event", event}, args), 0, true, false)
	if err != nil {
		return jsonx.Value{}, err
	}
	if err := qualityBool(doc, "block", block); err != nil {
		return jsonx.Value{}, err
	}
	return doc, nil
}

func gateReceipt(h *Host, c *Quality, mode string) (jsonx.Value, error) {
	doc, err := readSnapshot(h, qualityPath(*c, "receipt"))
	if err != nil {
		return jsonx.Value{}, err
	}
	v, err := field(doc, "mode")
	if err != nil {
		return jsonx.Value{}, err
	}
	if err := require(rt.Equal(v.AsString(), new(mode)), "wrong quality mode"); err != nil {
		return jsonx.Value{}, err
	}
	v2, err := field(doc, "receipt_sha256")
	if err != nil {
		return jsonx.Value{}, err
	}
	if err := require(digestText(rt.Or(v2.AsString(), "")), "invalid receipt digest"); err != nil {
		return jsonx.Value{}, err
	}
	v3, err := field(doc, "files_compared")
	if err != nil {
		return jsonx.Value{}, err
	}
	v4, err := parse("[\"src/app.py\"]")
	if err != nil {
		return jsonx.Value{}, err
	}
	if err := require(rt.Equal(v3, v4), "wrong handler files"); err != nil {
		return jsonx.Value{}, err
	}
	c.Records = append(c.Records, doc)
	return doc, nil
}

func gateEdit(doc jsonx.Value, key string, value jsonx.Value) (jsonx.Value, error) {
	if _, err := field(doc, key); err != nil {
		return jsonx.Value{}, err
	}
	v, err := jsonWithout(doc, []string{key}, []string{jsonx.Encode(key) + ":" + value.Encode()})
	if err != nil {
		return jsonx.Value{}, err
	}
	return v, nil
}

func gateFreshness(h *Host, c *Quality) error {
	path := join(c.Local.Repo, handlerPath)
	if _, err := gateVerdict(h, c, "NO_CODE_CHANGES", []string{}, false); err != nil {
		return err
	}
	if err := h.Fs.WriteText(path, rt.Replace(handlerBase, "X = 1", "X = 2")); err != nil {
		return err
	}
	v, err := gateHook(h, c, "stop", false, []string{})
	if err != nil {
		return err
	}
	v2, err := field(v, "verdict")
	if err != nil {
		return err
	}
	if err := require(rt.Equal(v2.AsString(), new("NO_FUNCTION_CHANGES")), "non-function edit blocked"); err != nil {
		return err
	}
	if err := h.Fs.WriteText(path, handlerClean); err != nil {
		return err
	}
	if _, err := gateVerdict(h, c, "CODE_QUALITY_PASSED", []string{}, false); err != nil {
		return err
	}
	v3, err := gateVerdict(h, c, "RECEIPT_REQUIRED", []string{"--require-receipt"}, false)
	if err != nil {
		return err
	}
	if err := qualityBool(v3, "receipt_fresh", false); err != nil {
		return err
	}
	v4, err := gateHook(h, c, "stop", true, []string{})
	if err != nil {
		return err
	}
	v5, err := field(v4, "verdict")
	if err != nil {
		return err
	}
	if err := require(rt.Equal(v5.AsString(), new("RECEIPT_REQUIRED")), "missing receipt allowed"); err != nil {
		return err
	}
	if _, err := gateHook(h, c, "stop", false, []string{"--dirty", "--no-require-receipt"}); err != nil {
		return err
	}
	if _, err := gateCommand(h, c, "diff", []string{}, 0, false, false); err != nil {
		return err
	}
	fresh, err := gateReceipt(h, c, "diff")
	if err != nil {
		return err
	}
	passed, err := gateVerdict(h, c, "CODE_QUALITY_PASSED", []string{"--require-receipt"}, true)
	if err != nil {
		return err
	}
	v6, err := field(passed, "code_tree_sha")
	if err != nil {
		return err
	}
	v7, err := field(fresh, "code_tree_sha")
	if err != nil {
		return err
	}
	if err := require(rt.Equal(v6, v7), "quality tree differs"); err != nil {
		return err
	}
	if _, err := gitOutput(h, c.Local, []string{"add", handlerPath}); err != nil {
		return err
	}
	if _, err := gateHook(h, c, "pre-ship", false, []string{}); err != nil {
		return err
	}
	if err := h.Fs.WriteText(path, handlerClean+"\ndef next_value(x):\n    return x + 1\n"); err != nil {
		return err
	}
	if _, err := gateHook(h, c, "stop", true, []string{}); err != nil {
		return err
	}
	if _, err := gitOutput(h, c.Local, []string{"add", handlerPath}); err != nil {
		return err
	}
	if err := h.Fs.WriteText(path, handlerClean); err != nil {
		return err
	}
	if _, err := gateHook(h, c, "stop", false, []string{}); err != nil {
		return err
	}
	if _, err := gateHook(h, c, "pre-ship", true, []string{}); err != nil {
		return err
	}
	v8, err := gateVerdict(h, c, "RECEIPT_REQUIRED", []string{"--staged", "--require-receipt"}, true)
	if err != nil {
		return err
	}
	if err := qualityBool(v8, "staged_checked", true); err != nil {
		return err
	}
	if _, err := gateCommand(h, c, "diff", []string{"--staged"}, 0, false, false); err != nil {
		return err
	}
	staged, err := gateReceipt(h, c, "diff")
	if err != nil {
		return err
	}
	if err := qualityBool(staged, "staged", true); err != nil {
		return err
	}
	if _, err := gateHook(h, c, "pre-ship", false, []string{}); err != nil {
		return err
	}
	v11 := qualityPath(*c, "receipt")
	v9, err := parse("\"changed\"")
	if err != nil {
		return err
	}
	v10, err := gateEdit(staged, "mode", v9)
	if err != nil {
		return err
	}
	if err := h.Fs.WriteText(v11, v10.Encode()); err != nil {
		return err
	}
	denied, err := gateHook(h, c, "pre-ship", true, []string{"--staged"})
	if err != nil {
		return err
	}
	v12, err := field(denied, "reason")
	if err != nil {
		return err
	}
	if err := require(strings.Contains(rt.Or(v12.AsString(), ""), "Anti-tamper"), "edited receipt accepted"); err != nil {
		return err
	}
	return nil
}

func gateError(h *Host, c *Quality, cmd string, args []string, reason string) error {
	errorValue, err := gateCommand(h, c, cmd, args, 2, false, false)
	if err != nil {
		return err
	}
	if err := require(strings.Contains(rt.Or(errorValue.AsString(), ""), reason), "expected "+reason+" in "+errorValue.Encode()); err != nil {
		return err
	}
	return nil
}

func gateAcks(h *Host, c *Quality) (jsonx.Value, error) {
	doc, err := readSnapshot(h, qualityPath(*c, "acks"))
	if err != nil {
		return jsonx.Value{}, err
	}
	c.Records = append(c.Records, doc)
	v, err := field(doc, "acks")
	if err != nil {
		return jsonx.Value{}, err
	}
	v2, err := field(v, handlerKey)
	if err != nil {
		return jsonx.Value{}, err
	}
	return v2, nil
}

func gateAcknowledgements(h *Host, c *Quality) error {
	path := join(c.Local.Repo, handlerPath)
	acks := qualityPath(*c, "acks")
	if err := h.Fs.WriteText(path, handlerNested); err != nil {
		return err
	}
	blocked, err := gateVerdict(h, c, "UNACKED_COMPLEXITY", []string{}, false)
	if err != nil {
		return err
	}
	v, err := firstOf(blocked, "unacked_regressions")
	if err != nil {
		return err
	}
	v2, err := field(v, "key")
	if err != nil {
		return err
	}
	if err := require(rt.Equal(v2.AsString(), new(handlerKey)), "wrong regression key"); err != nil {
		return err
	}
	summary, err := gateCommand(h, c, "verdict", []string{}, 1, false, true)
	if err != nil {
		return err
	}
	if err := require(strings.Contains(rt.Or(summary.AsString(), ""), "handle"), "missing handler summary"); err != nil {
		return err
	}
	for _, reason := range []string{"ok", "parser parser parser parser parser parser"} {
		if err := gateError(h, c, "ack", []string{"--fn", handlerKey, "--reason", reason}, "tradeoff"); err != nil {
			return err
		}
	}
	if err := gateError(h, c, "ack", []string{"--fn", "missing", "--reason", handlerReason}, "current candidates"); err != nil {
		return err
	}
	v3, err := h.Fs.Exists(acks)
	if err != nil {
		return err
	}
	if err := require(!v3, "invalid ack saved"); err != nil {
		return err
	}
	padded := "  " + rt.Replace(handlerReason, "frame", "frame   ") + "  "
	accepted, err := gateCommand(h, c, "ack", []string{"--fn", handlerKey, "--files", handlerPath, "--reason", padded}, 0, false, false)
	if err != nil {
		return err
	}
	if err := qualityBool(accepted, "ok", true); err != nil {
		return err
	}
	ack, err := field(accepted, "ack")
	if err != nil {
		return err
	}
	v4, err := field(ack, "reason")
	if err != nil {
		return err
	}
	if err := require(rt.Equal(v4.AsString(), new(handlerReason)), "wrong normalized reason"); err != nil {
		return err
	}
	v5, err := gateAcks(h, c)
	if err != nil {
		return err
	}
	if err := require(equivalent(v5, ack), "saved acknowledgment differs"); err != nil {
		return err
	}
	v6, err := gateReceipt(h, c, "ack")
	if err != nil {
		return err
	}
	if err := count(v6, "blocking_worse_count", 1); err != nil {
		return err
	}
	passed, err := gateVerdict(h, c, "CODE_QUALITY_PASSED", []string{"--require-receipt"}, true)
	if err != nil {
		return err
	}
	v7, err := field(passed, "acked")
	if err != nil {
		return err
	}
	list, err := arrayOf(v7)
	if err != nil {
		return err
	}
	if err := require(len(list) == 1 && equivalent(list[0], ack), "acknowledgment ignored"); err != nil {
		return err
	}
	if _, err := gateHook(h, c, "stop", false, []string{}); err != nil {
		return err
	}
	if err := h.Fs.WriteText(path, rt.Replace(rt.Replace(handlerNested, "b, c", "b, c, d"), "return 1", "if d:\n                        return 3\n                    return 1")); err != nil {
		return err
	}
	stale, err := gateVerdict(h, c, "UNACKED_COMPLEXITY", []string{"--require-receipt"}, true)
	if err != nil {
		return err
	}
	v8, err := field(stale, "stale_acks")
	if err != nil {
		return err
	}
	v9, err := arrayOf(v8)
	if err != nil {
		return err
	}
	if err := require(len(v9) == 1, "stale acknowledgment not reported"); err != nil {
		return err
	}
	if err := qualityBool(stale, "receipt_fresh", false); err != nil {
		return err
	}
	if _, err := gateHook(h, c, "stop", true, []string{}); err != nil {
		return err
	}
	renewed, err := gateCommand(h, c, "ack", []string{"--fn=handle", "--reason=" + handlerReason}, 0, false, true)
	if err != nil {
		return err
	}
	if err := require(strings.Contains(rt.Or(renewed.AsString(), ""), "Acknowledged src/app.py::handle"), "missing acknowledgment"); err != nil {
		return err
	}
	current, err := gateAcks(h, c)
	if err != nil {
		return err
	}
	v10, err := field(ack, "metrics")
	if err != nil {
		return err
	}
	v11, err := field(v10, "nesting")
	if err != nil {
		return err
	}
	found := v11.AsInt64()
	if found == nil {
		return Failure{Message: "bad initial nesting"}
	}
	before := *found
	v12, err := field(current, "metrics")
	if err != nil {
		return err
	}
	v13, err := field(v12, "nesting")
	if err != nil {
		return err
	}
	found2 := v13.AsInt64()
	if found2 == nil {
		return Failure{Message: "bad updated nesting"}
	}
	after := *found2
	if err := require(after > before, "acknowledgment did not update nesting"); err != nil {
		return err
	}
	if _, err := gateHook(h, c, "pre-ship", false, []string{}); err != nil {
		return err
	}
	doc, err := readSnapshot(h, acks)
	if err != nil {
		return err
	}
	v14, err := field(doc, "acks")
	if err != nil {
		return err
	}
	original, err := field(v14, handlerKey)
	if err != nil {
		return err
	}
	v15, err := field(original, "reason")
	if err != nil {
		return err
	}
	reason2 := rt.Or(v15.AsString(), "")
	v16, err := parse(jsonx.Encode(reason2 + " edited"))
	if err != nil {
		return err
	}
	changed, err := gateEdit(original, "reason", v16)
	if err != nil {
		return err
	}
	v17, err := field(doc, "acks")
	if err != nil {
		return err
	}
	entries, err := gateEdit(v17, handlerKey, changed)
	if err != nil {
		return err
	}
	v18, err := gateEdit(doc, "acks", entries)
	if err != nil {
		return err
	}
	if err := h.Fs.WriteText(acks, v18.Encode()); err != nil {
		return err
	}
	v19, err := gateVerdict(h, c, "UNACKED_COMPLEXITY", []string{}, true)
	if err != nil {
		return err
	}
	if err := qualityBool(v19, "acks_tampered", true); err != nil {
		return err
	}
	v20, err := gateHook(h, c, "stop", true, []string{})
	if err != nil {
		return err
	}
	v21, err := field(v20, "reason")
	if err != nil {
		return err
	}
	if err := require(strings.Contains(rt.Or(v21.AsString(), ""), "Anti-tamper"), "edited acknowledgment accepted"); err != nil {
		return err
	}
	return nil
}

func qualityGateCases(h *Host, c *Quality, label string) error {
	if label == "freshness" {
		if err := gateFreshness(h, c); err != nil {
			return err
		}
	} else if label == "acks" {
		if err := gateAcknowledgements(h, c); err != nil {
			return err
		}
	} else {
		if err := writeJSON(h, c.Local.Repo, handlerPath, handlerBase+"\ndef forward(value):\n    return handle(value)\n"); err != nil {
			return err
		}
		blocked, err := gateVerdict(h, c, "TRIVIAL_WRAPPER_BLOCKED", []string{}, false)
		if err != nil {
			return err
		}
		v, err := firstOf(blocked, "new_trivial_wrappers")
		if err != nil {
			return err
		}
		v2, err := field(v, "name")
		if err != nil {
			return err
		}
		if err := require(rt.Equal(v2.AsString(), new("forward")), "missing wrapper"); err != nil {
			return err
		}
		if err := gateError(h, c, "ack", []string{"--fn", "src/app.py::forward", "--reason", handlerReason}, "cannot be acknowledged"); err != nil {
			return err
		}
		if _, err := gateHook(h, c, "pre-ship", true, []string{"--no-require-receipt"}); err != nil {
			return err
		}
		if err := gateError(h, c, "ack", []string{}, "--fn is required"); err != nil {
			return err
		}
		if err := gateError(h, c, "ack", []string{"--fn", handlerKey}, "--reason is required"); err != nil {
			return err
		}
		if err := gateError(h, c, "verdict", []string{"--unknown"}, "unknown argument"); err != nil {
			return err
		}
		if err := gateError(h, c, "hook-check", []string{}, "--event is required"); err != nil {
			return err
		}
		if err := gateError(h, c, "hook-check", []string{"--event=commit"}, "invalid --event"); err != nil {
			return err
		}
	}
	var records []jsonx.Value
	for _, doc := range c.Records {
		v3, err := qualityRecord(doc, "")
		if err != nil {
			return err
		}
		records = append(records, v3)
	}
	c.Records = records
	return nil
}
