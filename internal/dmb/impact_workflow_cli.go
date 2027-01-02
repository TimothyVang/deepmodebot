package dmb

import (
	"slices"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func appFlags(args []string) (rt.Map[string, string], error) {
	keys := []string{"target", "seed", "steps", "timeout", "action-timeout", "subject", "replay", "output"}
	var tokens []string
	end := len(args)
	for i := 1; i < end; i++ {
		if !ciIn([]string{"--allow-disposable-targets", "--trust-desktop-entrypoint"}, args[i]) {
			tokens = append(tokens, args[i])
		}
	}
	if slices.Contains(tokens, "--authorize") {
		return rt.Map[string, string]{}, UsageError{Message: "unexpected option"}
	}
	flags, err := impactStoreFlags("fuzz", tokens, keys, keys)
	if err != nil {
		return rt.Map[string, string]{}, err
	}
	v2 := []string{"desktop", "browser"}
	v, _ := flags.Get("target")
	if !ciIn(v2, v) {
		return rt.Map[string, string]{}, UsageError{Message: "--target browser or desktop required"}
	}
	if flags.Has("replay") && flags.Has("subject") {
		return rt.Map[string, string]{}, UsageError{Message: "--subject and --replay are mutually exclusive"}
	}
	if !slices.Contains(args, "--allow-disposable-targets") {
		return rt.Map[string, string]{}, UsageError{Message: "explicit --allow-disposable-targets opt-in is required"}
	}
	return flags, nil
}

func appDuration(value string, scale float64) (int, error) {
	n, _ := rt.ParseFloat(value)
	if !rt.IsFinite(n) || n <= 0.0 || n*scale >= 9.0e18 {
		return 0, UsageError{Message: "timeouts must be positive finite seconds"}
	}
	return max(1, int(n*scale)), nil
}

func appPlan(h *Host, root string, flags rt.Map[string, string], trust bool) (jsonx.Value, error) {
	v, ok := flags.Get("seed")
	if !ok {
		v = "17"
	}
	seed, err := jsonx.Parse(v)
	if err != nil {
		seed = jsonx.Value{}
	}
	v2, ok2 := flags.Get("steps")
	if !ok2 {
		v2 = "100"
	}
	steps, err := rt.ParseCount(v2)
	if err != nil {
		steps = 10001
	}
	if !evalInteger(seed) || steps > 10000 {
		return jsonx.Value{}, UsageError{Message: "seed must be integer and steps must be 0..10000"}
	}
	v3, v4 := flags.Get("replay")
	if result := rt.TryOK(v3, v4, rt.NotFound{}); result.Err == nil {
		value, err := evalReadJSON(h, nativeJoin(root, result.Value))
		if err != nil {
			return jsonx.Value{}, err
		}
		v5, ok3 := value.Get("replay")
		if !ok3 {
			v5 = value
		}
		return v5, nil
	}
	var subject *jsonx.Value
	v6, v7 := flags.Get("subject")
	if result2 := rt.TryOK(v6, v7, rt.NotFound{}); result2.Err == nil {
		spec, err := evalReadJSON(h, nativeJoin(root, result2.Value))
		if err != nil {
			return jsonx.Value{}, err
		}
		v8, _ := flags.Get("target")
		if err := appSubject(h, root, v8, spec, trust); err != nil {
			return jsonx.Value{}, err
		}
		subject = new(spec)
	}
	v9, err := appGenerate(seed, steps, subject)
	if err != nil {
		return jsonx.Value{}, err
	}
	return v9, nil
}

func appRun(h *Host, root string, args []string) (int32, string, error) {
	flags, err := appFlags(args)
	if err != nil {
		return 0, "", err
	}
	target, _ := flags.Get("target")
	trust := slices.Contains(args, "--trust-desktop-entrypoint")
	v, ok2 := flags.Get("timeout")
	if !ok2 {
		v = "30"
	}
	timeout, err := appDuration(v, 1000000000.0)
	if err != nil {
		return 0, "", err
	}
	v2, ok3 := flags.Get("action-timeout")
	if !ok3 {
		v2 = "2"
	}
	actionMs, err := appDuration(v2, 1000.0)
	if err != nil {
		return 0, "", err
	}
	plan, err := appPlan(h, root, flags, trust)
	if err != nil {
		return 0, "", err
	}
	if err := appValidate(h, root, target, plan, trust); err != nil {
		return 0, "", err
	}
	report, err := appExecute(h, AppRun{Root: root, Target: target, Plan: plan, Timeout: timeout, ActionMs: actionMs})
	if err != nil {
		return 0, "", err
	}
	text := prettyJSON(report.Encode()) + "\n"
	v3, v4 := flags.Get("output")
	if result := rt.TryOK(v3, v4, rt.NotFound{}); result.Err == nil {
		if err := gapWrite(h, nativeJoin(root, result.Value), text); err != nil {
			return 0, "", err
		}
	}
	var code int32
	if boardDisplay(report, "status", "") == "passed" {
		code = 0
	} else {
		code = 1
	}
	return code, text, nil
}

func appCLI(h *Host, root string, args, cmd []string) (int32, string, string, []string) {
	if slices.Contains(args, "--subject-format") {
		format := `Operator subject contract (schema 1)
Supply id, target, absolute entry under .scratch, sha256, operations and invariants.
Each named operation requires name, action and locator. Browser supports click, fill, check, uncheck and select. Desktop supports invoke, fill and select. Supply values for fill/select. Desktop select uses decimal indices.
Invariants and optional after assertions require locator, property (text, value, checked, enabled or count) and a predicate (equals, one_of, min or max).
Use --trust-desktop-entrypoint only for trusted Tk code. Replay checks the entry digest.
`
		return 0, format, "", slices.Clone(cmd)
	}
	if slices.Contains(args, "--help") || slices.Contains(args, "-h") {
		help := "impact fuzz --target browser|desktop --allow-disposable-targets [--seed 17] [--steps 100] [--timeout 30] [--action-timeout 2] [--subject FILE | --replay FILE] [--output FILE]\nUse --subject-format for contracts. Desktop uses tclsh with Tk 8.6. Browser uses DMB_PLAYWRIGHT_DRIVER and a local Chromium browser. Desktop entries define a Tcl/Tk create_app procedure returning the root widget (.). Operator Tk code runs with your privileges and requires --trust-desktop-entrypoint.\n"
		return 0, help, "", slices.Clone(cmd)
	}
	code, out, err := appRun(h, root, args)
	if err != nil {
		failure := err.(UsageError)
		return 2, "", "impact fuzz: " + failure.Message + "\n", slices.Clone(cmd)
	}
	return code, out, "", slices.Clone(cmd)
}
