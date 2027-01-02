package dmb

import (
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func prValidateValue(oauth bool, flag, value string, missing bool) error {
	if oauth {
		if flag != "--model" && flag != "--agent-dir" || missing {
			return UsageError{Message: "unknown argument or missing value in check-oauth"}
		}
	} else {
		if !ciIn([]string{"--model", "--agent-dir", "--executable", "--expected-sha256", "--diff", "--timeout", "--max-cost"}, flag) {
			return UsageError{Message: "unknown sealed-review argument"}
		}
		if value == "" || strings.HasPrefix(value, "-") {
			return UsageError{Message: flag + " requires a value"}
		}
	}
	return nil
}

func prValidateReview(args []string, flags rt.Map[string, string]) error {
	if !flags.Has("--model") {
		return UsageError{Message: "--model PROVIDER/MODEL is required"}
	}
	v, ok := flags.Get("--timeout")
	if !ok {
		v = "180"
	}
	timeout, _ := rt.ParseCount(v)
	if timeout == 0 || timeout > 3600 {
		return UsageError{Message: "--timeout must be 1..=3600 seconds"}
	}
	v2, ok2 := flags.Get("--max-cost")
	if !ok2 {
		v2 = "0.25"
	}
	cost, _ := rt.ParseFloat(v2)
	if !rt.IsFinite(cost) || !(cost > 0.0) {
		return UsageError{Message: "--max-cost must be finite and positive"}
	}
	if args[0] == "preflight" && (flags.Has("--diff") || flags.Has("--timeout") || flags.Has("--max-cost")) {
		return UsageError{Message: "dispatch options require review-sealed"}
	}
	v3, v4 := flags.Get("--expected-sha256")
	if result := rt.TryOK(v3, v4, rt.NotFound{}); result.Err == nil && !rvHexID(cockpitStr(result.Value), []int32{64}) {
		return UsageError{Message: "--expected-sha256 must be 64 lowercase hexadecimal digits"}
	}
	if args[0] == "review-sealed" && !flags.Has("--diff") {
		return UsageError{Message: "--diff FILE is required"}
	}
	return nil
}

func prAgentOptions(args []string) (rt.Map[string, string], error) {
	oauth := args[0] == "check-oauth"
	var flags rt.Map[string, string]
	i := 1
	for i < len(args) {
		flag := args[i]
		if flags.Has(flag) {
			var v string
			if oauth {
				v = "duplicate check-oauth flag"
			} else {
				v = "duplicate " + flag
			}
			return rt.Map[string, string]{}, UsageError{Message: v}
		}
		i++
		if flag == "--json" {
			flags.Insert("--json", "true")
			continue
		}
		value, _ := rt.At(args, i)
		if err := prValidateValue(oauth, flag, value, i >= len(args)); err != nil {
			return rt.Map[string, string]{}, err
		}
		flags.Insert(flag, value)
		i++
	}
	if oauth {
		for _, name := range []string{"--agent-dir", "--model"} {
			value := optionValue(flags, name)
			if value == "" || strings.HasPrefix(value, "-") {
				return rt.Map[string, string]{}, UsageError{Message: "check-oauth requires --agent-dir DIR and --model PROVIDER/MODEL"}
			}
		}
		return flags, nil
	}
	if err := prValidateReview(args, flags); err != nil {
		return rt.Map[string, string]{}, err
	}
	return flags, nil
}

func prAgentError(h *Host, stage, message string, status byte) (byte, error) {
	data := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "ok", B: jsonx.Bool(false)}, rt.Tuple2[string, jsonx.Value]{A: "error", B: cockpitStr(message)}})
	if stage != "check-oauth" {
		data = tourPut(data, "stage", cockpitStr(stage))
	}
	if err := h.Stdio.Write([]byte(orderedJSON(data) + "\n")); err != nil {
		return 0, err
	}
	return status, nil
}

func prAgentCLI(h *Host, args []string) (byte, error) {
	stage, ok := rt.At(args, 0)
	if !ok {
		stage = "help"
	}
	if ciIn([]string{"help", "-h", "--help"}, stage) {
		if err := h.Stdio.Write([]byte(`dmb pr-agent — local PR review, describe, improve, and ask workflow orchestrator
Usage:
dmb pr-agent <pr-url> [review|describe|improve|ask <question>] [--diff FILE] [--model M] [--dry-run] [--json]
dmb pr-agent check-oauth --agent-dir DIR --model PROVIDER/MODEL
dmb pr-agent preflight --model PROVIDER/MODEL [--agent-dir DIR] [--executable PATH] [--expected-sha256 HASH] [--json]
dmb pr-agent review-sealed --model PROVIDER/MODEL --diff FILE [--agent-dir DIR] [--executable PATH] [--expected-sha256 HASH] [--timeout 180] [--max-cost 0.25] [--json]
Sealed review prints verified JSON only and never posts to GitHub. Preflight never dispatches a model.
`)); err != nil {
			return 0, err
		}
		return 0, nil
	}
	if !ciIn([]string{"check-oauth", "preflight", "review-sealed"}, stage) {
		v, err := prWorkflow(h, args)
		if err != nil {
			return 0, err
		}
		return v, nil
	}
	flags, err := prAgentOptions(args)
	if err != nil {
		failure := err.(UsageError)
		v2, err := prAgentError(h, stage, failure.Message, 2)
		if err != nil {
			return 0, err
		}
		return v2, nil
	}
	var diff *string
	v2, v3 := flags.Get("--diff")
	if result := rt.TryOK(v2, v3, rt.NotFound{}); result.Err == nil {
		invalid := "--diff must contain 1 byte through 8 MiB of UTF-8 text"
		info, err := h.Fs.Lstat(result.Value)
		if err != nil {
			v4, err := prAgentError(h, stage, "cannot read --diff FILE", 1)
			if err != nil {
				return 0, err
			}
			return v4, nil
		}
		if info.Len == 0 || info.Len > 8388608 {
			v5, err := prAgentError(h, stage, invalid, 2)
			if err != nil {
				return 0, err
			}
			return v5, nil
		}
		raw, err := h.Fs.ReadRegularBounded(result.Value, 8388608)
		if err != nil {
			v6, err := prAgentError(h, stage, "cannot read --diff FILE", 1)
			if err != nil {
				return 0, err
			}
			return v6, nil
		}
		text, err := rt.Text(raw)
		if err != nil {
			v7, err := prAgentError(h, stage, "cannot read UTF-8 diff", 1)
			if err != nil {
				return 0, err
			}
			return v7, nil
		}
		if text == "" {
			v8, err := prAgentError(h, stage, invalid, 2)
			if err != nil {
				return 0, err
			}
			return v8, nil
		}
		diff = new(text)
	}
	result2, err := func() (jsonx.Value, error) {
		if stage == "check-oauth" {
			model := optionValue(flags, "--model")
			ids, err := prVerifyOauthStore(h, optionValue(flags, "--agent-dir"), model, []string{})
			if err != nil {
				return jsonx.Value{}, err
			}
			return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "ok", B: jsonx.Bool(true)}, rt.Tuple2[string, jsonx.Value]{A: "model", B: cockpitStr(model)}, rt.Tuple2[string, jsonx.Value]{A: "credentials", B: modelList(ids)}}), nil
		}
		v4, err := prReviewRun(h, flags, diff)
		if err != nil {
			return jsonx.Value{}, err
		}
		return v4, nil
	}()
	if err != nil {
		failure := err.(UsageError)
		v5, err := prAgentError(h, stage, failure.Message, 1)
		if err != nil {
			return 0, err
		}
		return v5, nil
	}
	if err := h.Stdio.Write([]byte(prettyJSON(orderedJSON(result2)) + "\n")); err != nil {
		return 0, err
	}
	return 0, nil
}
