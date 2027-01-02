package dmb

import (
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type ImpactLaunch struct {
	Model           string   `json:"model,required"`
	MaxCost         float64  `json:"max_cost,required"`
	MaxTime         string   `json:"max_time,required"`
	Skills          []string `json:"skills,required"`
	Prompt          string   `json:"prompt,required"`
	Repo            string   `json:"repo"`
	SelectionDigest string   `json:"selection_digest"`
	DryRun          bool     `json:"dry_run"`
}

func impactLaunchPacket(packet jsonx.Value, delivery bool) (ImpactLaunch, error) {
	expected := []string{"model", "max_cost", "max_time", "skills", "prompt"}
	if delivery {
		expected = append(expected, "repo")
		expected = append(expected, "selection_digest")
		expected = append(expected, "dry_run")
	}
	if !packet.IsObject() {
		return ImpactLaunch{}, UsageError{Message: "expected a JSON object"}
	}
	keys := packet.Keys()
	var seen rt.Set[string]
	for i := range len(keys) {
		key := keys[i]
		if !slices.Contains(expected, key) {
			return ImpactLaunch{}, UsageError{Message: "unknown field `" + key + "`"}
		}
		if seen.Has(key) {
			return ImpactLaunch{}, UsageError{Message: "duplicate field `" + key + "`"}
		}
		seen.Insert(key)
	}
	for _, name := range expected {
		if !seen.Has(name) {
			return ImpactLaunch{}, UsageError{Message: "missing field `" + name + "`"}
		}
	}
	v, err := jsonx.Decode[ImpactLaunch](packet.Encode())
	if err != nil {
		return ImpactLaunch{}, UsageError{Message: "invalid impact packet field type"}
	}
	return v, nil
}

func impactLaunchInput(h *Host, delivery bool) (ImpactLaunch, error) {
	var kind string
	if delivery {
		kind = "delivery"
	} else {
		kind = "launch"
	}
	v3, err := func() (ImpactLaunch, error) {
		v, err := controlPacket(h)
		if err != nil {
			return ImpactLaunch{}, err
		}
		v2, err := impactLaunchPacket(v, delivery)
		if err != nil {
			return ImpactLaunch{}, err
		}
		return v2, nil
	}()
	if err != nil {
		failure := err.(UsageError)
		return ImpactLaunch{}, UsageError{Message: "invalid impact " + kind + " packet: " + failure.Message}
	}
	return v3, nil
}

func impactTimeout(capValue string) (int, error) {
	var factor int
	if strings.HasSuffix(capValue, "s") {
		factor = 1
	} else if strings.HasSuffix(capValue, "m") {
		factor = 60
	} else if strings.HasSuffix(capValue, "h") {
		factor = 3600
	} else {
		return 0, UsageError{Message: "require a positive time cap with s, m, or h units"}
	}
	digits := capValue[:len(capValue)-1]
	invalid := UsageError{Message: "invalid impact time cap"}
	if digits == "" || strings.HasPrefix(digits, "0") {
		return 0, invalid
	}
	for _, b := range []byte(digits) {
		if b < 48 || b > 57 {
			return 0, invalid
		}
	}
	value, err := rt.ParseCount(digits)
	if err != nil {
		return 0, invalid
	}
	if value > (math.MaxInt-15)/factor {
		return 0, invalid
	}
	return value*factor + 15, nil
}

func impactLaunchLimits(input ImpactLaunch) (int, error) {
	timeout, err := impactTimeout(input.MaxTime)
	if err != nil {
		return 0, err
	}
	if !rt.IsFinite(input.MaxCost) || input.MaxCost <= 0.0 {
		return 0, UsageError{Message: "--max-cost must be a positive finite number"}
	}
	return timeout, nil
}

func impactSkills(h *Host, skills string, names []string) ([]string, error) {
	if len(names) == 0 {
		return nil, UsageError{Message: "incomplete skill snapshot"}
	}
	var seen rt.Set[string]
	var out []string
	for _, name := range names {
		if !outcomeSlug(name) || seen.Has(name) {
			return nil, UsageError{Message: "invalid impact skill: " + name}
		}
		seen.Insert(name)
		path, err := workflowInside(h, skills, name)
		if err != nil {
			return nil, err
		}
		v, err := workflowInside(h, path, "SKILL.md")
		if err != nil {
			return nil, err
		}
		if !fileExists(h, v) {
			return nil, UsageError{Message: "missing impact skill: " + name}
		}
		out = append(out, path)
	}
	return out, nil
}

func impactNewEvidence(h *Host, directory string, artifacts []string, kind string) error {
	for _, name := range artifacts {
		path, err := workflowInside(h, directory, name)
		if err != nil {
			return err
		}
		v, err := h.Fs.Exists(path)
		if err != nil {
			v = true
		}
		if v {
			return UsageError{Message: "impact " + kind + " evidence already exists"}
		}
	}
	return nil
}

func impactAttemptCLI(h *Host, root string, args []string) (jsonx.Value, error) {
	if len(args) != 2 {
		return jsonx.Value{}, UsageError{Message: "expected RUN_DIRECTORY --allow-model-runs and a launch packet on stdin"}
	}
	if args[1] != "--allow-model-runs" {
		return jsonx.Value{}, UsageError{Message: "live impact attempts require --allow-model-runs"}
	}
	v2 := args[0]
	v, err := impactLaunchInput(h, false)
	if err != nil {
		return jsonx.Value{}, err
	}
	v3, err := impactLaunchAttempt(h, root, v2, v)
	if err != nil {
		return jsonx.Value{}, err
	}
	return v3, nil
}

func impactLaunchAttempt(h *Host, root, relative string, input ImpactLaunch) (jsonx.Value, error) {
	timeout, err := impactLaunchLimits(input)
	if err != nil {
		return jsonx.Value{}, err
	}
	directory, err := workflowInside(h, root, relative)
	if err != nil {
		return jsonx.Value{}, err
	}
	lock, err := evalRunLock(h, directory, "live-run.lock")
	if err != nil {
		return jsonx.Value{}, err
	}
	defer func() {
		_ = h.Fs.Close(lock)
	}()
	if err := impactNewEvidence(h, directory, []string{"command.json", "events.jsonl", "stderr.txt", "sessions"}, "attempt"); err != nil {
		return jsonx.Value{}, err
	}
	project, err := workflowInside(h, directory, "project")
	if err != nil {
		return jsonx.Value{}, err
	}
	v, err := workflowInside(h, project, ".omp/skills")
	if err != nil {
		return jsonx.Value{}, err
	}
	skills, err := impactSkills(h, v, input.Skills)
	if err != nil {
		return jsonx.Value{}, err
	}
	runtimeValue, err := evalRuntime(h, []string{input.Model}, []string{project})
	if err != nil {
		return jsonx.Value{}, err
	}
	paths := EvalPaths{Name: "impact attempt", Directory: directory, Workspace: project}
	opts := EvalOptions{MaxCost: input.MaxCost, MaxTime: input.MaxTime, Task: "billsplit"}
	attempt, err := evalAttempt(h, runtimeValue, opts, paths, input.Model, skills, input.Prompt, true)
	if err != nil {
		return jsonx.Value{}, err
	}
	if err := outcomeWriteRuntimeConfig(h, directory, input.Model); err != nil {
		return jsonx.Value{}, err
	}
	command := workflowLocalText(prettyJSON(jsonx.Encode(attempt.Argv)) + "\n")
	v2, err := workflowInside(h, directory, "command.json")
	if err != nil {
		return jsonx.Value{}, err
	}
	if err := workflowWriteNew(h, v2, []byte(command)); err != nil {
		return jsonx.Value{}, err
	}
	var results rt.Map[string, EvalExit]
	output := ""
	if err := outcomeBatch(h, runtimeValue, []EvalAttempt{attempt}, new(timeout), &output, &results, false); err != nil {
		return jsonx.Value{}, err
	}
	exit, ok := results.Get("impact attempt")
	if !ok {
		return jsonx.Value{}, UsageError{Message: "missing impact process exit"}
	}
	v3, err := impactResult(h, directory, project, input.Model, exit.Code)
	if err != nil {
		return jsonx.Value{}, err
	}
	return v3, nil
}

func impactCheckSelection(selection jsonx.Value, input ImpactLaunch) error {
	ok2 := !rt.Equal(hookString(selection, "model"), new(input.Model))
	if !ok2 {
		v, _ := selection.Get("dry_run")
		ok2 = !rt.Equal(v.AsBool(), new(input.DryRun))
	}
	ok4 := ok2
	if !ok4 {
		v2, _ := selection.Get("accounting_cap")
		ok4 = !rt.Equal(v2.AsFloat(), new(input.MaxCost))
	}
	if ok4 || reviewScoreDigest(selection) != input.SelectionDigest {
		return UsageError{Message: "delivery selection changed before dispatch"}
	}
	return nil
}

func impactDeliveryArgs(h *Host, directory, repo string, input ImpactLaunch) ([]string, error) {
	if _, err := impactLaunchLimits(input); err != nil {
		return nil, err
	}
	v, err := workflowInside(h, directory, "skills")
	if err != nil {
		return nil, err
	}
	skills, err := impactSkills(h, v, input.Skills)
	if err != nil {
		return nil, err
	}
	config, err := workflowInside(h, directory, "runtime.yml")
	if err != nil {
		return nil, err
	}
	argv := []string{"run", "--sandbox", "worktree", "--repo", repo, "--harness", "omp", "--model", input.Model, "--force-gates", "--max-attempts", "1", "--json", "--extra-arg=--no-skills"}
	for _, path := range skills {
		argv = append(argv, "--extra-arg=--skill="+path)
	}
	argv = append(argv, "--extra-arg=--config="+config)
	argv = append(argv, "--extra-arg=--max-time="+input.MaxTime)
	argv = append(argv, "--extra-arg=--max-cost="+pythonJSONFloat(input.MaxCost))
	if input.DryRun {
		argv = append(argv, "--dry-run")
	}
	argv = append(argv, "--")
	argv = append(argv, input.Prompt)
	return argv, nil
}

func impactDelivery(h *Host, root string, args []string) (jsonx.Value, error) {
	live := len(args) == 2 && args[1] == "--allow-model-runs"
	if len(args) != 1 && !live {
		return jsonx.Value{}, UsageError{Message: "expected DISPATCH_ID [--allow-model-runs] and a delivery packet on stdin"}
	}
	if !outcomeSlug(args[0]) {
		return jsonx.Value{}, UsageError{Message: "invalid impact dispatch ID"}
	}
	v2 := args[0]
	v, err := impactLaunchInput(h, true)
	if err != nil {
		return jsonx.Value{}, err
	}
	v3, err := impactDeliver(h, root, v2, v, live)
	if err != nil {
		return jsonx.Value{}, err
	}
	return v3, nil
}

func impactDeliver(h *Host, root, id string, input ImpactLaunch, live bool) (jsonx.Value, error) {
	if !outcomeSlug(id) {
		return jsonx.Value{}, UsageError{Message: "invalid impact dispatch ID"}
	}
	if input.DryRun == live {
		return jsonx.Value{}, UsageError{Message: "delivery mode does not match explicit model-run permission"}
	}
	directory, err := workflowInside(h, root, ".scratch/impact/dispatch/"+id)
	if err != nil {
		return jsonx.Value{}, err
	}
	lock, err := evalRunLock(h, directory, "live-run.lock")
	if err != nil {
		return jsonx.Value{}, err
	}
	defer func() {
		_ = h.Fs.Close(lock)
	}()
	if err := impactNewEvidence(h, directory, []string{"outcome.json", "delivery.json"}, "delivery"); err != nil {
		return jsonx.Value{}, err
	}
	v, err := workflowInside(h, directory, "selection.json")
	if err != nil {
		return jsonx.Value{}, err
	}
	selection, err := evalReadJSON(h, v)
	if err != nil {
		return jsonx.Value{}, err
	}
	if err := impactCheckSelection(selection, input); err != nil {
		return jsonx.Value{}, err
	}
	resolved, err := h.Fs.Resolve(input.Repo)
	if err != nil {
		failure := err.(sys.IoError)
		return jsonx.Value{}, UsageError{Message: "delivery repository: " + gateMapError(failure.Kind)}
	}
	repo := stripWinNamespace(resolved)
	exe, err := h.Process.SelfPath()
	if err != nil {
		failure := err.(sys.IoError)
		return jsonx.Value{}, UsageError{Message: gateMapError(failure.Kind)}
	}
	argv, err := impactDeliveryArgs(h, directory, repo, input)
	if err != nil {
		return jsonx.Value{}, err
	}
	var env rt.Map[string, string]
	if input.DryRun {
		env = prScrubbedEnv(h, false)
	} else {
		v2, err := evalRuntime(h, []string{input.Model}, []string{repo})
		if err != nil {
			return jsonx.Value{}, err
		}
		env = v2.Env
	}
	if err := outcomeWriteRuntimeConfig(h, directory, input.Model); err != nil {
		return jsonx.Value{}, err
	}
	code, err := evalDeliveryProcess(h, root, directory, exe, argv, env)
	if err != nil {
		return jsonx.Value{}, err
	}
	v3, err := workflowInside(h, directory, "delivery.json")
	if err != nil {
		return jsonx.Value{}, err
	}
	digest, err := installExecutableFingerprint(h, v3)
	if err != nil {
		failure := err.(UsageError)
		return jsonx.Value{}, UsageError{Message: "hashing delivery evidence: " + failure.Message}
	}
	exit, err := jsonx.Parse(strconv.FormatInt(code, 10))
	if err != nil {
		exit = jsonx.Value{}
	}
	outcome := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "exit", B: exit}, rt.Tuple2[string, jsonx.Value]{A: "output", B: cockpitStr(digest)}, rt.Tuple2[string, jsonx.Value]{A: "selection", B: cockpitStr(input.SelectionDigest)}})
	text := workflowLocalText(prettyJSON(orderedJSON(outcome)) + "\n")
	v4, err := workflowInside(h, directory, "outcome.json")
	if err != nil {
		return jsonx.Value{}, err
	}
	if err := workflowWriteNew(h, v4, []byte(text)); err != nil {
		return jsonx.Value{}, err
	}
	return exit, nil
}
