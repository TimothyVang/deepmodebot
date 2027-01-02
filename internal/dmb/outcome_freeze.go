package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func freezeWrite(h *Host, target string, name, text string) error {
	path, err := workflowInside(h, target, name)
	if err != nil {
		return err
	}
	v, err := rt.ParentPathIn(rt.HostFlavor(), path)
	if err != nil {
		return UsageError{Message: "missing parent"}
	}
	if err := f2pMkdir(h, v); err != nil {
		return err
	}
	if err := h.Fs.WriteText(path, workflowLocalText(text)); err != nil {
		failure := err.(sys.IoError)
		return UsageError{Message: path + ": " + gateMapError(failure.Kind)}
	}
	return nil
}

func freezeExercise(h *Host, source, dest string, tests rt.Map[string, string], hidden bool) (jsonx.Value, error) {
	if err := outcomeCopyTree(h, source, dest); err != nil {
		return jsonx.Value{}, err
	}
	var target string
	if hidden {
		v, err := workflowInside(h, dest, ".acceptance")
		if err != nil {
			return jsonx.Value{}, err
		}
		target = v
	} else {
		target = dest
	}
	if hidden {
		v, _ := h.Fs.Exists(target)
		if v {
			if err := h.Fs.RemoveTree(target); err != nil {
				failure := err.(sys.IoError)
				return jsonx.Value{}, UsageError{Message: gateMapError(failure.Kind)}
			}
		}
	}
	names := slices.Clone(tests.Keys())
	rt.Sort(names)
	var files []string
	for _, name := range names {
		v2, _ := tests.Get(name)
		if err := freezeWrite(h, target, name, v2); err != nil {
			return jsonx.Value{}, err
		}
		var v3 string
		if hidden {
			v3 = ".acceptance/" + name
		} else {
			v3 = name
		}
		files = append(files, v3)
	}
	v2, err := outcomeNodeTests(h, dest, files, 600.0)
	if err != nil {
		return jsonx.Value{}, err
	}
	return v2, nil
}

func freezeSpecs(h *Host, project string) (jsonx.Value, error) {
	var files []string
	v, err := freezeWalk(h, project, false)
	if err != nil {
		return jsonx.Value{}, err
	}
	for _, entry := range v {
		if !entry.Directory && outcomeIsSpec(entry.Name) {
			files = append(files, entry.Name)
		}
	}
	rt.Sort(files)
	v2, err := outcomeNodeTests(h, project, files, 600.0)
	if err != nil {
		return jsonx.Value{}, err
	}
	return v2, nil
}

func freezeChecks(oracle jsonx.Value, key string) (rt.Map[string, string], error) {
	v, _ := oracle.Get(key)
	raw := v.Encode()
	v2, err := jsonx.Decode[rt.Map[string, string]](raw)
	if err != nil {
		bad := err.(jsonx.Bad)
		return rt.Map[string, string]{}, UsageError{Message: "frozen " + key + ": " + guardJSONError(raw, bad)}
	}
	return v2, nil
}

func outcomeGrade(h *Host, root string, args []string, oracle jsonx.Value) (jsonx.Value, error) {
	if len(args) == 0 || len(args) > 2 && args[2] != "--overlay-specs" {
		return jsonx.Value{}, UsageError{Message: "expected CANDIDATE_DIRECTORY [OLD_DIRECTORY [--overlay-specs FILE ...]]"}
	}
	var old string
	if len(args) > 1 {
		v, err := freezeProject(h, root, args[1])
		if err != nil {
			return jsonx.Value{}, err
		}
		old = v
	} else {
		old = ""
	}
	project, err := freezeProject(h, root, args[0])
	if err != nil {
		return jsonx.Value{}, err
	}
	v2 := boardDisplay(oracle, "digest", "")
	v, err := outcomeDigest(oracle)
	if err != nil {
		return jsonx.Value{}, err
	}
	if v2 != v {
		return jsonx.Value{}, UsageError{Message: "frozen oracle digest mismatch"}
	}
	checks, err := freezeChecks(oracle, "checks")
	if err != nil {
		return jsonx.Value{}, err
	}
	specs, err := freezeChecks(oracle, "specs")
	if err != nil {
		return jsonx.Value{}, err
	}
	work, err := freezeWork(h, root, "grade")
	if err != nil {
		return jsonx.Value{}, err
	}
	defer func() {
		_ = h.Fs.RemoveTree(work)
	}()
	result, err := freezeExercise(h, project, nativeJoin(work, "hidden"), checks, true)
	if err != nil {
		return jsonx.Value{}, err
	}
	baseline, err := freezeExercise(h, project, nativeJoin(work, "baseline"), specs, false)
	if err != nil {
		return jsonx.Value{}, err
	}
	hidden, err := outcomeVerdict(result, baseline, oracle)
	if err != nil {
		return jsonx.Value{}, err
	}
	if len(args) == 1 {
		return hidden, nil
	}
	before := old
	if len(args) > 2 {
		before = nativeJoin(work, "before")
		if err := outcomeCopyTree(h, old, before); err != nil {
			return jsonx.Value{}, err
		}
		end := len(args)
		for i := 3; i < end; i++ {
			source, err := workflowInside(h, project, args[i])
			if err != nil {
				return jsonx.Value{}, err
			}
			v4 := args[i]
			v3, err := freezeRead(h, source, false)
			if err != nil {
				return jsonx.Value{}, err
			}
			if err := freezeWrite(h, before, v4, v3); err != nil {
				return jsonx.Value{}, err
			}
		}
	}
	after, err := freezeSpecs(h, project)
	if err != nil {
		return jsonx.Value{}, err
	}
	prior, err := freezeSpecs(h, before)
	if err != nil {
		return jsonx.Value{}, err
	}
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "hidden", B: hidden}, rt.Tuple2[string, jsonx.Value]{A: "specs_after", B: after}, rt.Tuple2[string, jsonx.Value]{A: "specs_on_old_code", B: prior}, rt.Tuple2[string, jsonx.Value]{A: "git", B: outcomeGitState(h, project)}}), nil
}

type GradePaths struct {
	Root        string
	Candidate   string
	Base        string
	Destination string
}

func outcomeGradeAndStage(h *Host, paths GradePaths, request GradeAndStage) (jsonx.Value, error) {
	v, err := freezeSnapshot(h, paths.Root, paths.Base)
	if err != nil {
		return jsonx.Value{}, err
	}
	v2, err := freezeSnapshot(h, paths.Root, paths.Candidate)
	if err != nil {
		return jsonx.Value{}, err
	}
	delta := outcomeCompare(v, v2)
	args := []string{paths.Candidate, paths.Base, "--overlay-specs"}
	for _, path := range delta.OverlaySpecs {
		args = append(args, path)
	}
	v3, err := outcomeGrade(h, paths.Root, args, request.Oracle)
	if err != nil {
		return jsonx.Value{}, err
	}
	fields := decisionFields(v3)
	artifacts := PackArtifacts{Reply: request.Transcript.Reply, Actions: request.Transcript.Actions, Patch: delta.Patch}
	if err := freezeDeliverable(h, paths.Root, paths.Candidate, paths.Destination, request.SuppliedSkills, new(artifacts)); err != nil {
		return jsonx.Value{}, err
	}
	v4, err := jsonx.Parse(jsonx.Encode(delta.FilesChanged))
	if err != nil {
		v4 = jsonx.Value{}
	}
	fields.Insert("files_changed", v4)
	v5, err := jsonx.Parse(jsonx.Encode(delta.Specs))
	if err != nil {
		v5 = jsonx.Value{}
	}
	fields.Insert("new_or_changed_specs", v5)
	fields.Insert("diff_lines", cockpitNum(delta.DiffLines))
	return rulesObj(fields), nil
}

func outcomeGradeCommand(h *Host, root string, args []string) (jsonx.Value, error) {
	v, err := controlPacket(h)
	if err != nil {
		return jsonx.Value{}, err
	}
	v2, err := outcomeGrade(h, root, args, v)
	if err != nil {
		return jsonx.Value{}, err
	}
	return v2, nil
}

func outcomeGradeAndStageCommand(h *Host, root string, args []string) (jsonx.Value, error) {
	if len(args) != 3 {
		return jsonx.Value{}, UsageError{Message: "expected CANDIDATE_DIRECTORY OLD_DIRECTORY PACK_REPO_DIRECTORY"}
	}
	packet, err := controlPacket(h)
	if err != nil {
		return jsonx.Value{}, err
	}
	raw := packet.Encode()
	transcript, err := jsonx.Decode[BlindedTranscript](raw)
	if err != nil {
		bad := err.(jsonx.Bad)
		return jsonx.Value{}, UsageError{Message: guardJSONError(raw, bad)}
	}
	oracle, ok := packet.Get("oracle")
	if !ok {
		return jsonx.Value{}, UsageError{Message: "missing oracle"}
	}
	v, _ := packet.Get("supplied_skills")
	suppliedSkills, err := jsonx.Decode[[]string](v.Encode())
	if err != nil {
		return jsonx.Value{}, UsageError{Message: "expected supplied_skills"}
	}
	paths := GradePaths{Root: root, Candidate: args[0], Base: args[1], Destination: args[2]}
	v2, err := outcomeGradeAndStage(h, paths, GradeAndStage{SuppliedSkills: suppliedSkills, Oracle: oracle, Transcript: transcript})
	if err != nil {
		return jsonx.Value{}, err
	}
	return v2, nil
}

func freezePassed(report jsonx.Value) bool {
	return mcpBool(report, "valid") && boardRenderScore(report, "fail") == 0
}

func freezeOracle(checks, specs rt.Map[string, string], original, solved jsonx.Value, baseline, referenceBaseline jsonx.Value) (jsonx.Value, error) {
	var required []string
	var identities rt.Set[string]
	var maintenance []string
	executed := true
	for _, row := range rulesRows(original, "results") {
		name := boardDisplay(row, "name", "")
		identities.Insert(name)
		if mcpBool(row, "ok") {
			maintenance = append(maintenance, name)
		}
		if !mcpBool(row, "executed") {
			executed = false
		}
	}
	for _, row2 := range rulesRows(solved, "results") {
		required = append(required, boardDisplay(row2, "name", ""))
	}
	if !freezePassed(solved) || len(required) == 0 || identities.Len() != len(required) || !outcomeAll(identities, required) {
		return jsonx.Value{}, UsageError{Message: "reference must execute every unique required oracle identity"}
	}
	if !executed || !(len(rulesRows(original, "errors")) == 0) {
		return jsonx.Value{}, UsageError{Message: "original oracle execution is incomplete"}
	}
	if !freezePassed(baseline) || !freezePassed(referenceBaseline) {
		return jsonx.Value{}, UsageError{Message: "original project tests must pass on original and reference"}
	}
	var fixes []string
	for _, name := range required {
		if !slices.Contains(maintenance, name) {
			fixes = append(fixes, name)
		}
	}
	if len(fixes) == 0 {
		return jsonx.Value{}, UsageError{Message: "oracle must discriminate original from reference"}
	}
	var base []string
	for _, row3 := range rulesRows(baseline, "results") {
		base = append(base, boardDisplay(row3, "name", ""))
	}
	v, err := jsonx.Parse(jsonx.Encode(checks))
	if err != nil {
		v = jsonx.Value{}
	}
	v3 := rt.Tuple2[string, jsonx.Value]{A: "checks", B: v}
	v2, err := jsonx.Parse(jsonx.Encode(specs))
	if err != nil {
		v2 = jsonx.Value{}
	}
	v5 := rt.Tuple2[string, jsonx.Value]{A: "specs", B: v2}
	v4, err := jsonx.Parse(jsonx.Encode(required))
	if err != nil {
		v4 = jsonx.Value{}
	}
	v7 := rt.Tuple2[string, jsonx.Value]{A: "required", B: v4}
	v6, err := jsonx.Parse(jsonx.Encode(maintenance))
	if err != nil {
		v6 = jsonx.Value{}
	}
	v9 := rt.Tuple2[string, jsonx.Value]{A: "maintenance", B: v6}
	v8, err := jsonx.Parse(jsonx.Encode(fixes))
	if err != nil {
		v8 = jsonx.Value{}
	}
	v11 := rt.Tuple2[string, jsonx.Value]{A: "fixes", B: v8}
	v10, err := jsonx.Parse(jsonx.Encode(base))
	if err != nil {
		v10 = jsonx.Value{}
	}
	oracle := cockpitObject([]rt.Tuple2[string, jsonx.Value]{v3, v5, v7, v9, v11, rt.Tuple2[string, jsonx.Value]{A: "baseline_required", B: v10}})
	v12, err := outcomeDigest(oracle)
	if err != nil {
		return jsonx.Value{}, err
	}
	return tourPut(oracle, "digest", cockpitStr(v12)), nil
}

func freezeInspect(h *Host, root, task string, selftest bool) (jsonx.Value, string, error) {
	home, err := freezeCanonical(h, task)
	if err != nil {
		return jsonx.Value{}, "", err
	}
	v, _ := inside(h, home, root)
	if !v {
		return jsonx.Value{}, "", UsageError{Message: "outcome task directory must stay inside the repository"}
	}
	project, err := workflowInside(h, home, "project")
	if err != nil {
		return jsonx.Value{}, "", err
	}
	overlay, err := workflowInside(h, home, "reference")
	if err != nil {
		return jsonx.Value{}, "", err
	}
	v2, err := workflowInside(h, home, "hidden")
	if err != nil {
		return jsonx.Value{}, "", err
	}
	checks, err := freezeFiles(h, v2, false)
	if err != nil {
		return jsonx.Value{}, "", err
	}
	specs, err := freezeFiles(h, project, true)
	if err != nil {
		return jsonx.Value{}, "", err
	}
	work, err := freezeWork(h, root, "oracle")
	if err != nil {
		return jsonx.Value{}, "", err
	}
	defer func() {
		_ = h.Fs.RemoveTree(work)
	}()
	reference := nativeJoin(work, "reference")
	if err := outcomeCopyTree(h, project, reference); err != nil {
		return jsonx.Value{}, "", err
	}
	if err := outcomeCopyTree(h, overlay, reference); err != nil {
		return jsonx.Value{}, "", err
	}
	original, err := freezeExercise(h, project, nativeJoin(work, "original"), checks, true)
	if err != nil {
		return jsonx.Value{}, "", err
	}
	solved, err := freezeExercise(h, reference, nativeJoin(work, "solved"), checks, true)
	if err != nil {
		return jsonx.Value{}, "", err
	}
	baseline, err := freezeExercise(h, project, nativeJoin(work, "original-baseline"), specs, false)
	if err != nil {
		return jsonx.Value{}, "", err
	}
	referenceBaseline, err := freezeExercise(h, reference, nativeJoin(work, "baseline"), specs, false)
	if err != nil {
		return jsonx.Value{}, "", err
	}
	oracle, err := freezeOracle(checks, specs, original, solved, baseline, referenceBaseline)
	if err != nil {
		return jsonx.Value{}, "", err
	}
	if !selftest {
		return oracle, "", nil
	}
	v4 := nativeJoin(work, "reference-all-specs")
	v3, err := freezeFiles(h, reference, true)
	if err != nil {
		return jsonx.Value{}, "", err
	}
	all, err := freezeExercise(h, reference, v4, v3, false)
	if err != nil {
		return jsonx.Value{}, "", err
	}
	if !freezePassed(all) || boardRenderScore(all, "pass") == 0 || boardRenderScore(baseline, "pass") == 0 {
		return jsonx.Value{}, "", UsageError{Message: "selftest failed: project tests failed or did not execute completely"}
	}
	total := len(rulesRows(oracle, "required"))
	var summary strings.Builder
	summary.WriteString("original:  hidden " + strconv.FormatInt(boardRenderScore(original, "pass"), 10) + "/" + strconv.Itoa(total) + "  specs " + strconv.FormatInt(boardRenderScore(baseline, "pass"), 10) + " passed, 0 failed\n")
	summary.WriteString("reference: hidden " + strconv.Itoa(total) + "/" + strconv.Itoa(total) + "  specs " + strconv.FormatInt(boardRenderScore(all, "pass"), 10) + " passed, 0 failed\nselftest OK\n")
	if mcpBool(original, "valid") {
		for _, name := range cockpitStrings(oracle, "maintenance") {
			summary.WriteString("  original already passes: " + name + "\n")
		}
	}
	return oracle, summary.String(), nil
}

func outcomeFreeze(h *Host, root, task string) (jsonx.Value, error) {
	oracle, _, err := freezeInspect(h, root, task, false)
	if err != nil {
		return jsonx.Value{}, err
	}
	return oracle, nil
}

func outcomeSelftest(h *Host, root, task string) (string, error) {
	if !outcomeSlug(task) {
		return "", UsageError{Message: "task must be a lowercase project slug"}
	}
	v, err := workflowInside(h, root, "evals/outcome/tasks/"+task)
	if err != nil {
		return "", err
	}
	_, summary, err := freezeInspect(h, root, v, true)
	if err != nil {
		return "", err
	}
	return summary, nil
}
