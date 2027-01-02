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

type OutcomeSetup struct {
	Task       string
	RunID      *string
	Reference  string
	CompareRef *string
	PerVariant int
	Seed       int64
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *OutcomeSetup) SetDefaults() {
	v.Task = "billsplit"
	v.Reference = "HEAD"
	v.PerVariant = 2
	v.Seed = 7
}

type OutcomeSetupPaths struct {
	Home    string
	Project string
	Scratch string
	Prefix  string
	Runs    string
}

func outcomeSetupOptions(args []string) (OutcomeSetup, error) {
	var fields rt.Map[string, string]
	i := 0
	for i < len(args) {
		flag := args[i]
		if i+1 == len(args) {
			return OutcomeSetup{}, UsageError{Message: "missing value for " + flag}
		}
		if !ciIn([]string{"--task", "--run-id", "--ref", "--compare-ref", "--per-variant", "--seed"}, flag) || fields.Lookup(flag) != nil {
			return OutcomeSetup{}, UsageError{Message: "unexpected or repeated setup option: " + flag}
		}
		fields.Insert(flag, args[i+1])
		i += 2
	}
	per, ok := fields.Get("--per-variant")
	if !ok {
		per = "2"
	}
	var v string
	if strings.HasPrefix(per, "+") {
		v = per[1:]
	} else {
		v = per
	}
	perVariant, err := rt.ParseCount(v)
	if err != nil {
		return OutcomeSetup{}, UsageError{Message: "per-variant must be positive"}
	}
	raw, ok2 := fields.Get("--seed")
	if !ok2 {
		raw = "7"
	}
	var signed string
	if strings.HasPrefix(raw, "+") && !strings.HasPrefix(raw, "+-") {
		signed = raw[1:]
	} else {
		signed = raw
	}
	seed, err := rt.ParseInt(signed, int64(math.MaxInt64))
	if err != nil {
		return OutcomeSetup{}, UsageError{Message: "seed must be a signed 64-bit integer"}
	}
	v2, ok3 := fields.Get("--task")
	if !ok3 {
		v2 = "billsplit"
	}
	v3, ok4 := fields.Get("--ref")
	if !ok4 {
		v3 = "HEAD"
	}
	opts := OutcomeSetup{Task: v2, Reference: v3, PerVariant: perVariant, Seed: seed}
	v4, v5 := fields.Get("--run-id")
	if result := rt.TryOK(v4, v5, rt.NotFound{}); result.Err == nil {
		opts.RunID = new(result.Value)
	}
	v6, v7 := fields.Get("--compare-ref")
	if result2 := rt.TryOK(v6, v7, rt.NotFound{}); result2.Err == nil {
		opts.CompareRef = new(result2.Value)
	}
	return opts, nil
}

func outcomeSetupPaths(h *Host, root string, opts OutcomeSetup, compare bool) (OutcomeSetupPaths, error) {
	task, prefixValue, err := outcomeJudgeTask(opts.Task, opts.RunID)
	if err != nil {
		return OutcomeSetupPaths{}, err
	}
	if opts.PerVariant == 0 {
		return OutcomeSetupPaths{}, UsageError{Message: "per-variant must be positive"}
	}
	home, err := workflowInside(h, root, "evals/outcome/tasks/"+task)
	if err != nil {
		return OutcomeSetupPaths{}, err
	}
	project, err := workflowInside(h, home, "project")
	if err != nil {
		return OutcomeSetupPaths{}, err
	}
	if !wsIsDir(h, project) {
		return OutcomeSetupPaths{}, UsageError{Message: "no task " + jsonx.Encode(task) + ": project is missing"}
	}
	scratch, err := workflowInside(h, root, ".scratch")
	if err != nil {
		return OutcomeSetupPaths{}, err
	}
	runs, err := workflowInside(h, scratch, prefixValue+"-runs")
	if err != nil {
		return OutcomeSetupPaths{}, err
	}
	var variants int
	if compare {
		variants = 3
	} else {
		variants = 2
	}
	if opts.PerVariant > 4294967295/variants {
		return OutcomeSetupPaths{}, UsageError{Message: "too many candidates"}
	}
	v, _ := h.Fs.Exists(runs)
	if v {
		return OutcomeSetupPaths{}, UsageError{Message: runs + " exists; choose a new --run-id to preserve its evidence"}
	}
	// Check every destination before fetching snapshots or creating the first run.
	for i := range opts.PerVariant * variants {
		folder, err := workflowInside(h, scratch, prefixValue+"-"+strconv.Itoa(i+1))
		if err != nil {
			return OutcomeSetupPaths{}, err
		}
		v2, _ := h.Fs.Exists(folder)
		if v2 {
			return OutcomeSetupPaths{}, UsageError{Message: folder + " exists"}
		}
	}
	return OutcomeSetupPaths{Home: home, Project: project, Scratch: scratch, Prefix: prefixValue, Runs: runs}, nil
}

func outcomeSetupShuffle(variants *[]string, seed int64) error {
	value, err := jsonx.Parse(strconv.FormatInt(seed, 10))
	if err != nil {
		return UsageError{Message: "seed must be a signed 64-bit integer"}
	}
	rng, err := impactRandom(value)
	if err != nil {
		return err
	}
	n := len(*variants)
	for n > 1 {
		j := impactBelow(&rng, n)
		n--
		(*variants)[n], (*variants)[j] = (*variants)[j], (*variants)[n]
	}
	return nil
}

func outcomeSetupDir(h *Host, path string) error {
	if err := h.Fs.CreateDir(path); err != nil {
		failure := err.(sys.IoError)
		return UsageError{Message: gateMapError(failure.Kind)}
	}
	return nil
}

func outcomeSetupRead(h *Host, root, name string) (string, error) {
	path, err := workflowInside(h, root, name)
	if err != nil {
		return "", err
	}
	bytesValue, err := h.Fs.Read(path)
	if err != nil {
		failure := err.(sys.IoError)
		return "", UsageError{Message: gateMapError(failure.Kind)}
	}
	v, err := outcomeGitText(bytesValue)
	if err != nil {
		return "", err
	}
	return v, nil
}

func outcomeSetupMessage(h *Host, project string) (string, error) {
	raw, err := outcomeSetupRead(h, project, "package.json")
	if err != nil {
		return "", err
	}
	packageValue, err := jsonx.Parse(raw)
	if err != nil {
		bad := err.(jsonx.Bad)
		return "", UsageError{Message: guardJSONError(raw, bad)}
	}
	v, _ := packageValue.Get("name")
	found := v.AsString()
	if found == nil {
		return "", UsageError{Message: "missing package name"}
	}
	name := *found
	v2, _ := packageValue.Get("version")
	found2 := v2.AsString()
	if found2 == nil {
		return "", UsageError{Message: "missing package version"}
	}
	version := *found2
	return name + " " + version, nil
}

func outcomeSetupBase(h *Host, project string, folder, message string) (string, error) {
	if err := outcomeSetupDir(h, folder); err != nil {
		return "", err
	}
	if err := outcomeCopyTree(h, project, folder); err != nil {
		return "", err
	}
	if _, err := workflowGit(h, folder, []string{"init", "-q", "-b", "main"}); err != nil {
		return "", err
	}
	if _, err := workflowGit(h, folder, []string{"add", "-A"}); err != nil {
		return "", err
	}
	if _, err := workflowGit(h, folder, []string{"-c", "user.name=Sam Rivera", "-c", "user.email=sam@example.com", "commit", "-q", "-m", message}); err != nil {
		return "", err
	}
	path, err := workflowInside(h, folder, ".git/info/exclude")
	if err != nil {
		return "", err
	}
	if err := h.Fs.WriteText(path, workflowLocalText(".omp/\n")); err != nil {
		failure := err.(sys.IoError)
		return "", UsageError{Message: gateMapError(failure.Kind)}
	}
	v, err := workflowGit(h, folder, []string{"rev-parse", "HEAD"})
	if err != nil {
		return "", err
	}
	base, err := outcomeGitText(v)
	if err != nil {
		return "", err
	}
	return rt.Trim(base), nil
}

func outcomeSetupNames(hashes rt.Map[string, string]) []string {
	var names []string
	suffix := "/SKILL.md"
	for _, file := range slices.Clone(hashes.Keys()) {
		if !strings.HasSuffix(file, suffix) {
			continue
		}
		name := file[:len(file)-len(suffix)]
		if !strings.Contains(name, "/") {
			names = append(names, name)
		}
	}
	rt.Sort(names)
	return names
}

type OutcomeSetupCandidate struct {
	Folder  string
	Run     string
	Variant string
	Base    string
}

func outcomeSetupCandidate(h *Host, candidate OutcomeSetupCandidate, snapshots rt.Map[string, OutcomeSkills], request string) (jsonx.Value, error) {
	var names []string
	prompt := request
	var reference jsonx.Value = jsonx.Value{}
	if found := snapshots.Lookup(candidate.Variant); found != nil {
		hashes, err := workflowExtractSkills(h, candidate.Folder, found.Prefix, found.Archive, "", "", ".omp/skills")
		if err != nil {
			return jsonx.Value{}, err
		}
		names = outcomeSetupNames(hashes)
		prompt = rt.Replace(found.Command, "$ARGUMENTS", request)
		reference = cockpitStr(found.Commit)
	}
	if err := outcomeSetupDir(h, candidate.Run); err != nil {
		return jsonx.Value{}, err
	}
	v, err := workflowInside(h, candidate.Run, "prompt.txt")
	if err != nil {
		return jsonx.Value{}, err
	}
	if err := workflowWriteNew(h, v, []byte(workflowLocalText(prompt+"\n"))); err != nil {
		return jsonx.Value{}, err
	}
	v3 := rt.Tuple2[string, jsonx.Value]{A: "variant", B: cockpitStr(candidate.Variant)}
	v4 := rt.Tuple2[string, jsonx.Value]{A: "folder", B: cockpitStr(candidate.Folder)}
	v5 := rt.Tuple2[string, jsonx.Value]{A: "ref", B: reference}
	v2, err := jsonx.Parse(jsonx.Encode(names))
	if err != nil {
		v2 = jsonx.Value{}
	}
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{v3, v4, v5, rt.Tuple2[string, jsonx.Value]{A: "skills", B: v2}, rt.Tuple2[string, jsonx.Value]{A: "base", B: cockpitStr(candidate.Base)}}), nil
}

func outcomeSetupRun(h *Host, root string, opts OutcomeSetup) (string, error) {
	compare := rt.Or(opts.CompareRef, "")
	paths, err := outcomeSetupPaths(h, root, opts, !(compare == ""))
	if err != nil {
		return "", err
	}
	var snapshots rt.Map[string, OutcomeSkills]
	v, err := outcomeSnapshot(h, root, opts.Reference, false)
	if err != nil {
		return "", err
	}
	snapshots.Insert("deepmodebot", v)
	if !(compare == "") {
		v2, err := outcomeSnapshot(h, root, compare, false)
		if err != nil {
			return "", err
		}
		snapshots.Insert("previous", v2)
	}
	v3, err := outcomeSetupRead(h, paths.Home, "prompt.txt")
	if err != nil {
		return "", err
	}
	request := outcomeTrim(v3)
	message, err := outcomeSetupMessage(h, paths.Project)
	if err != nil {
		return "", err
	}
	var variants []string
	var refs rt.Map[string, jsonx.Value]
	for _, variant := range []string{"deepmodebot", "previous", "plain"} {
		if variant == "previous" && compare == "" {
			continue
		}
		if found := snapshots.Lookup(variant); found != nil {
			refs.Insert(variant, cockpitStr(found.Commit))
		}
		for range opts.PerVariant {
			variants = append(variants, variant)
		}
	}
	if err := outcomeSetupShuffle(&variants, opts.Seed); err != nil {
		return "", err
	}
	oracle, err := outcomeFreeze(h, root, paths.Home)
	if err != nil {
		return "", err
	}
	if err := outcomeSetupDir(h, paths.Runs); err != nil {
		return "", err
	}
	var out strings.Builder
	var candidates rt.Map[string, jsonx.Value]
	for i := range len(variants) {
		number := strconv.Itoa(i + 1)
		leaf := paths.Prefix + "-" + number
		folder, err := workflowInside(h, paths.Scratch, leaf)
		if err != nil {
			return "", err
		}
		base, err := outcomeSetupBase(h, paths.Project, folder, message)
		if err != nil {
			return "", err
		}
		run, err := workflowInside(h, paths.Runs, number)
		if err != nil {
			return "", err
		}
		candidate := OutcomeSetupCandidate{Folder: folder, Run: run, Variant: variants[i], Base: base}
		row, err := outcomeSetupCandidate(h, candidate, snapshots, request)
		if err != nil {
			return "", err
		}
		candidates.Insert(number, row)
		out.WriteString(nativeJoin(".scratch", leaf) + "  " + candidate.Variant + "\n")
	}
	var runID jsonx.Value
	if opts.RunID != nil {
		runID = cockpitStr(*opts.RunID)
	} else {
		runID = jsonx.Value{}
	}
	seed, err := jsonx.Parse(strconv.FormatInt(opts.Seed, 10))
	if err != nil {
		seed = jsonx.Value{}
	}
	key := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "task", B: cockpitStr(opts.Task)}, rt.Tuple2[string, jsonx.Value]{A: "run_id", B: runID}, rt.Tuple2[string, jsonx.Value]{A: "seed", B: seed}, rt.Tuple2[string, jsonx.Value]{A: "refs", B: rulesObj(refs)}, rt.Tuple2[string, jsonx.Value]{A: "candidates", B: rulesObj(candidates)}, rt.Tuple2[string, jsonx.Value]{A: "oracle", B: oracle}})
	v4, err := workflowInside(h, paths.Runs, "key.json")
	if err != nil {
		return "", err
	}
	if err := workflowWriteNew(h, v4, []byte(prettyJSON(orderedJSON(key))+"\n")); err != nil {
		return "", err
	}
	return out.String(), nil
}

func outcomeSetup(h *Host, root string, args []string) (string, error) {
	if len(args) == 1 && ciIn([]string{"--help", "-h"}, args[0]) {
		return "Usage: dmb verify-control outcome-setup [--task TASK] [--run-id ID] [--ref REF] [--compare-ref REF] [--per-variant N] [--seed N]\n", nil
	}
	v, err := outcomeSetupOptions(args)
	if err != nil {
		return "", err
	}
	v2, err := outcomeSetupRun(h, root, v)
	if err != nil {
		return "", err
	}
	return v2, nil
}
