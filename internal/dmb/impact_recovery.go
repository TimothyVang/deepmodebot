package dmb

import (
	"encoding/hex"
	"slices"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

var recoverFiles []string = []string{"target", "deploy", "rollback", "probe"}

var recoverParams []string = []string{"expires", "duration", "interval", "threshold", "baseline_max"}

func recoverDigest(value jsonx.Value) string {
	return hex.EncodeToString(rt.SHA256([]byte(impactCanonical(value, false, true))))
}

func recoverNumber(value jsonx.Value) (float64, error) {
	found := value.AsFloat()
	if found == nil {
		return 0, UsageError{Message: "expected a finite number"}
	}
	n := *found
	if !rt.IsFinite(n) {
		return 0, UsageError{Message: "expected a finite number"}
	}
	return n, nil
}

func recoverParam(plan jsonx.Value, key string) (float64, error) {
	v, _ := plan.Get(key)
	v2, err := recoverNumber(v)
	if err != nil {
		return 0, err
	}
	return v2, nil
}

func recoverValidate(h *Host, root string, plan jsonx.Value) error {
	paths, _ := plan.Get("paths")
	hashes, _ := plan.Get("sha256")
	v, _ := plan.Get("schema")
	if !rt.Equal(v.AsInt(), new(1)) || len(ompKeys(paths)) != 4 || len(ompKeys(hashes)) != 4 {
		return UsageError{Message: "invalid approval"}
	}
	var seen rt.Set[string]
	for _, name := range recoverFiles {
		path := rt.Or(hookString(paths, name), "")
		v2, err := recoverPath(h, root, path)
		if err != nil {
			return err
		}
		if v2 != path || len(rt.Or(hookString(hashes, name), "")) != 64 {
			return UsageError{Message: "invalid approval for " + name}
		}
		key, err := normCompareKey(h, path)
		if err != nil {
			return UsageError{Message: "invalid path for " + name}
		}
		if !seen.Insert(key) {
			return UsageError{Message: "target, deploy, rollback and probe must be distinct"}
		}
	}
	if boardDisplay(hashes, "target", "") != boardDisplay(hashes, "rollback", "") {
		return UsageError{Message: "rollback artifact must match the current target"}
	}
	if boardDisplay(hashes, "deploy", "") == boardDisplay(hashes, "rollback", "") {
		return UsageError{Message: "deployment must change the target"}
	}
	for _, key := range recoverParams {
		n, err := recoverParam(plan, key)
		if err != nil {
			return err
		}
		if key != "baseline_max" && n <= 0.0 {
			return UsageError{Message: "invalid approval parameters"}
		}
	}
	return nil
}

func recoverApprove(h *Host, root string, flags rt.Map[string, string]) (string, error) {
	v, _ := flags.Get("output")
	output, err := recoverPath(h, root, v)
	if err != nil {
		return "", err
	}
	var paths rt.Map[string, jsonx.Value]
	var hashes rt.Map[string, jsonx.Value]
	for _, name := range recoverFiles {
		v2, _ := flags.Get(name)
		path, err := recoverPath(h, root, v2)
		if err != nil {
			return "", err
		}
		if output == path {
			return "", UsageError{Message: "approval must be separate from approved files"}
		}
		paths.Insert(name, cockpitStr(path))
		v3, err := recoverHash(h, path)
		if err != nil {
			return "", err
		}
		hashes.Insert(name, cockpitStr(v3))
	}
	v3 := rt.Tuple2[string, jsonx.Value]{A: "schema", B: cockpitNum(1)}
	v2, err := leaseToken(h)
	if err != nil {
		return "", err
	}
	plan := cockpitObject([]rt.Tuple2[string, jsonx.Value]{v3, rt.Tuple2[string, jsonx.Value]{A: "nonce", B: cockpitStr(v2)}, rt.Tuple2[string, jsonx.Value]{A: "paths", B: rulesObj(paths)}, rt.Tuple2[string, jsonx.Value]{A: "sha256", B: rulesObj(hashes)}})
	for _, key := range recoverParams {
		v4, _ := flags.Get(rt.Replace(key, "_", "-"))
		number, err := rt.ParseFloat(v4)
		if err != nil {
			return "", UsageError{Message: "invalid " + key}
		}
		if !rt.IsFinite(number) {
			return "", UsageError{Message: "invalid " + key}
		}
		plan = tourPut(plan, key, outcomeJudgeReal(number))
	}
	if err := recoverValidate(h, root, plan); err != nil {
		return "", err
	}
	v4, err := recoverParam(plan, "expires")
	if err != nil {
		return "", err
	}
	if v4 <= boardNow(h) {
		return "", UsageError{Message: "expiry must be future"}
	}
	if err := recoverCreate(h, output, plan); err != nil {
		return "", err
	}
	return recoverDigest(plan), nil
}

func recoverAction(h *Host, root string, args []string) (string, error) {
	if len(args) < 2 || !ciIn([]string{"approve", "run"}, args[1]) || slices.Contains(args, "--authorize") {
		return "", UsageError{Message: "expected recovery approve or run"}
	}
	var keys []string
	if args[1] == "approve" {
		keys = []string{"target", "deploy", "rollback", "probe", "output", "expires", "duration", "interval", "threshold", "baseline-max"}
	} else {
		keys = []string{"approval", "digest"}
	}
	flags, err := impactStoreFlags(args[1], slices.Clone(args[2:len(args)]), keys, []string{})
	if err != nil {
		return "", err
	}
	if args[1] == "approve" {
		v, err := recoverApprove(h, root, flags)
		if err != nil {
			return "", err
		}
		return v, nil
	}
	v2, _ := flags.Get("approval")
	v3, err := recoverPath(h, root, v2)
	if err != nil {
		return "", err
	}
	data, err := recoverBytes(h, v3)
	if err != nil {
		return "", err
	}
	plan, err := impactScheduleJSON(data)
	if err != nil {
		return "", err
	}
	digest, _ := flags.Get("digest")
	if recoverDigest(plan) != digest {
		return "", UsageError{Message: "approval digest mismatch"}
	}
	if err := recoverValidate(h, root, plan); err != nil {
		return "", err
	}
	v4, err := recoverRun(h, root, plan, digest)
	if err != nil {
		return "", err
	}
	return impactCanonical(v4, false, true), nil
}

func impactRecoverCLI(h *Host, root string, args, cmd []string) (int32, string, string, []string) {
	if slices.Contains(args, "--help") || slices.Contains(args, "-h") {
		help := "impact recovery approve --target FILE --deploy FILE --rollback FILE --probe FILE --output FILE --expires UNIX --duration SEC --interval SEC --threshold N --baseline-max N\nimpact recovery run --approval FILE --digest SHA256\n"
		return 0, help, "", slices.Clone(cmd)
	}
	result, err := recoverAction(h, root, args)
	if err != nil {
		failure := err.(UsageError)
		return 2, "", "impact recovery: " + failure.Message + "\n", slices.Clone(cmd)
	}
	return 0, result + "\n", "", slices.Clone(cmd)
}
