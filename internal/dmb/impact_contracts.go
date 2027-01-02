package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type ContractRun struct {
	Root    string
	Base    string
	Spec    jsonx.Value
	Gate    string
	Limit   int
	Timeout int
}

func contractConfig(h *Host, root string, args []string) (ContractRun, error) {
	var rest []string
	for _, arg := range args {
		if arg == "--authorize" {
			return ContractRun{}, UsageError{Message: "unexpected argument " + arg}
		}
		if arg != "--trust-programs" {
			rest = append(rest, arg)
		}
	}
	flags, err := impactStoreFlags("contracts", rest, []string{"root", "base", "spec", "dmb", "max-mutants", "timeout"}, []string{"dmb", "max-mutants", "timeout"})
	if err != nil {
		return ContractRun{}, err
	}
	v, _ := flags.Get("spec")
	spec, err := impactReadCorpus(h, nativeJoin(root, v))
	if err != nil {
		return ContractRun{}, err
	}
	if _, _, err := contractCases(spec); err != nil {
		return ContractRun{}, err
	}
	if !slices.Contains(args, "--trust-programs") {
		return ContractRun{}, UsageError{Message: "executing trusted programs requires --trust-programs"}
	}
	base, _ := flags.Get("base")
	if base == "" || strings.HasPrefix(base, "-") {
		return ContractRun{}, UsageError{Message: "base must be a git revision"}
	}
	v2, ok3 := flags.Get("max-mutants")
	if !ok3 {
		v2 = "8"
	}
	limit, _ := rt.ParseCount(v2)
	v3, ok4 := flags.Get("timeout")
	if !ok4 {
		v3 = "30"
	}
	timeout, _ := rt.ParseCount(v3)
	if limit < 1 || limit > 100 || timeout < 1 || timeout > 300 {
		return ContractRun{}, UsageError{Message: "invalid mutation limits"}
	}
	v4, _ := flags.Get("root")
	target := wsReal(h, nativeJoin(root, v4))
	if !wsIsDir(h, target) {
		return ContractRun{}, UsageError{Message: "invalid repository"}
	}
	gate, ok6 := flags.Get("dmb")
	if !ok6 {
		v5, err := h.Process.SelfPath()
		if err != nil {
			return ContractRun{}, UsageError{Message: "cannot locate mutation gate"}
		}
		gate = v5
	}
	return ContractRun{Root: target, Base: base, Spec: spec, Gate: gate, Limit: limit, Timeout: timeout}, nil
}

func contractRun(h *Host, root string, cfg ContractRun) (bool, jsonx.Value, error) {
	v, err := f2pPathAt(h, root, ".scratch/tmp")
	if err != nil {
		return false, jsonx.Value{}, err
	}
	temp, err := f2pTemp(h, v, "contracts-")
	if err != nil {
		return false, jsonx.Value{}, err
	}
	defer func() {
		f2pCleanup(h, temp)
	}()
	clone, err := contractSnapshot(h, cfg.Root, temp, cfg.Timeout)
	if err != nil {
		return false, jsonx.Value{}, err
	}
	spec := nativeJoin(temp, "spec.json")
	marker := nativeJoin(temp, "invalid-observation")
	if err := workflowWriteNew(h, spec, []byte(impactCanonical(cfg.Spec, false, true))); err != nil {
		return false, jsonx.Value{}, err
	}
	command, err := contractTestCmd(h, spec, marker)
	if err != nil {
		return false, jsonx.Value{}, err
	}
	args := []string{"gate", "mutate", "run", "--root", clone, "--base", cfg.Base, "--test-cmd", command, "--max-mutants", strconv.Itoa(cfg.Limit), "--timeout", strconv.Itoa(cfg.Timeout), "--min-score", "1", "--json"}
	status, bytesValue, err := contractProcess(h, root, cfg.Gate, args, cfg.Timeout*(cfg.Limit*4+2)+30, temp)
	if err != nil {
		return false, jsonx.Value{}, err
	}
	gate, err := impactScheduleJSON(bytesValue)
	if err != nil {
		return false, jsonx.Value{}, err
	}
	passed, err := contractCheckResult(gate, status)
	if err != nil {
		return false, jsonx.Value{}, err
	}
	var invalid jsonx.Value = jsonx.Value{}
	v2, err := impactReadArtifact(h, temp, "invalid-observation")
	if err != nil {
		return false, jsonx.Value{}, err
	}
	if v2 != nil {
		invalid = cockpitStr(rt.Lossy(*v2))
		passed = false
	}
	return passed, cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "ok", B: jsonx.Bool(passed)}, rt.Tuple2[string, jsonx.Value]{A: "gate", B: gate}, rt.Tuple2[string, jsonx.Value]{A: "invalid_observation", B: invalid}}), nil
}

func contractCLI(h *Host, root string, args, cmd []string) (int32, string, string, []string) {
	if slices.Contains(args, "--help") || slices.Contains(args, "-h") {
		return 0, "impact contracts --root DIR --base REV --spec FILE --trust-programs [--dmb PATH] [--max-mutants N] [--timeout SEC]\n", "", slices.Clone(cmd)
	}
	passed, result, err := func() (bool, jsonx.Value, error) {
		cfg, err := contractConfig(h, root, slices.Clone(args[1:len(args)]))
		if err != nil {
			return false, jsonx.Value{}, err
		}
		v, v2, err := contractRun(h, root, cfg)
		if err != nil {
			return false, jsonx.Value{}, err
		}
		return v, v2, nil
	}()
	if err != nil {
		failure := err.(UsageError)
		return 2, "", "impact contracts: " + failure.Message + "\n", slices.Clone(cmd)
	}
	var v3 int32
	if passed {
		v3 = 0
	} else {
		v3 = 1
	}
	return v3, orderedJSON(result) + "\n", "", slices.Clone(cmd)
}
