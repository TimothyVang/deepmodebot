package dmb

import (
	"encoding/hex"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type WfPreparation struct {
	Scenario  string
	ID        string
	Reference string
}

func wfPrepareArgs(args []string) (WfPreparation, error) {
	if len(args) == 5 {
		if args[1] == "--id" && args[3] == "--ref" {
			return WfPreparation{Scenario: args[0], ID: args[2], Reference: args[4]}, nil
		}
		if args[1] == "--ref" && args[3] == "--id" {
			return WfPreparation{Scenario: args[0], ID: args[4], Reference: args[2]}, nil
		}
	}
	return WfPreparation{}, UsageError{Message: "expected SCENARIO --id ID --ref REF"}
}

type WfSkills struct {
	Commit  string
	Main    string
	Prefix  string
	Archive []byte
}

func wfPrepareSkills(h *Host, root, reference string) (WfSkills, error) {
	revision, err := workflowGit(h, root, []string{"rev-parse", "--verify", "--end-of-options", reference + "^{commit}"})
	if err != nil {
		return WfSkills{}, err
	}
	v, err := outcomeGitText(revision)
	if err != nil {
		return WfSkills{}, err
	}
	commit := rt.Trim(v)
	bytesValue, err := workflowGit(h, root, []string{"show", commit + ":brand/brand.json"})
	if err != nil {
		return WfSkills{}, err
	}
	brand, err := wfParse(bytesValue, "brand/brand.json")
	if err != nil {
		return WfSkills{}, err
	}
	plugin := boardDisplay(brand, "slug", "")
	mainValue := boardDisplay(brand, "mainSkillName", "")
	if !outcomeSlug(plugin) || !outcomeSlug(mainValue) {
		return WfSkills{}, UsageError{Message: "snapshot brand must name a safe plugin and main skill"}
	}
	prefixValue := "plugins/" + plugin + "/skills/"
	archive, err := workflowGit(h, root, []string{"archive", "--format=zip", "-0", commit, "--", prefixValue})
	if err != nil {
		return WfSkills{}, err
	}
	return WfSkills{Commit: commit, Main: mainValue, Prefix: prefixValue, Archive: archive}, nil
}

func wfPrepareSeed(h *Host, project string, seed jsonx.Value) (rt.Map[string, string], error) {
	var hashes rt.Map[string, string]
	size := 0
	for _, name := range ompKeys(seed) {
		path, err := workflowInside(h, project, name)
		if err != nil {
			return rt.Map[string, string]{}, err
		}
		found := hookString(seed, name)
		if found == nil {
			return rt.Map[string, string]{}, UsageError{Message: "scenario seed file must contain text"}
		}
		text := workflowLocalText(*found)
		var parts []string
		skip := false
		for _, part := range rt.Split(name, "/") {
			if part == "" || part == "." {
				continue
			}
			if wfIgnored(part) {
				skip = true
			}
			parts = append(parts, part)
		}
		if !skip {
			size += len(text)
			if size > 10000000 {
				return rt.Map[string, string]{}, UsageError{Message: "project capture exceeds 10 MB"}
			}
			hashes.Insert(strings.Join(parts, "/"), hex.EncodeToString(rt.SHA256([]byte(text))))
		}
		v, err := rt.ParentPathIn(rt.HostFlavor(), path)
		if err != nil {
			return rt.Map[string, string]{}, UsageError{Message: "missing seed parent"}
		}
		if err := f2pMkdir(h, v); err != nil {
			return rt.Map[string, string]{}, err
		}
		if err := workflowWriteNew(h, path, []byte(text)); err != nil {
			return rt.Map[string, string]{}, err
		}
	}
	return hashes, nil
}

func wfPreparePrompts(h *Host, folder, relative string, scenario jsonx.Value, mainValue string) (jsonx.Value, jsonx.Value, error) {
	safety := "Use the project-local .omp/skills/" + mainValue + "/SKILL.md instructions. This directory is your project root. Keep all writes and temporary files inside it. No external issue comments, pushes, deployments, purchases, credentials, global configuration changes or installs. Do not read parent directories or other projects. Do not commit or reset user work.\n\n"
	var prompts []jsonx.Value
	var requests []jsonx.Value
	for _, prompt := range rulesRows(scenario, "prompts") {
		found := prompt.AsString()
		if found == nil {
			return jsonx.Value{}, jsonx.Value{}, UsageError{Message: "scenario prompt must contain text"}
		}
		name := "request-" + strconv.Itoa(len(prompts)+1) + ".txt"
		path := nativeJoin(folder, name)
		text := workflowLocalText(safety + *found + "\n")
		if err := workflowWriteNew(h, path, []byte(text)); err != nil {
			return jsonx.Value{}, jsonx.Value{}, err
		}
		digest := hex.EncodeToString(rt.SHA256([]byte(text)))
		prompts = append(prompts, wfcFile(relative+"/"+name, digest))
		requests = append(requests, cockpitStr(path))
	}
	return tourRows(prompts), tourRows(requests), nil
}

func wfAssessmentTemplate(scenario jsonx.Value) jsonx.Value {
	var checks []jsonx.Value
	for _, check := range rulesRows(scenario, "checks") {
		v, _ := check.Get("id")
		checks = append(checks, cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "id", B: v}, rt.Tuple2[string, jsonx.Value]{A: "passed", B: jsonx.Value{}}, rt.Tuple2[string, jsonx.Value]{A: "rationale", B: cockpitStr("")}, rt.Tuple2[string, jsonx.Value]{A: "evidence", B: tourRows([]jsonx.Value{})}}))
	}
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "reviewer", B: cockpitStr("")}, rt.Tuple2[string, jsonx.Value]{A: "checks", B: tourRows(checks)}})
}

func wfWriteRecord(h *Host, path string, record jsonx.Value) error {
	if err := workflowWriteNew(h, path, []byte(prettyJSON(orderedJSON(record))+"\n")); err != nil {
		return err
	}
	return nil
}

func workflowPrepare(h *Host, root string, args []string) (jsonx.Value, error) {
	spec, err := wfPrepareArgs(args)
	if err != nil {
		return jsonx.Value{}, err
	}
	here := nativeJoin(root, "evals/workflows")
	suite, err := wfSuite(h, here)
	if err != nil {
		return jsonx.Value{}, err
	}
	scenario, ok := suite.Get(spec.Scenario)
	if !ok {
		return jsonx.Value{}, UsageError{Message: "unknown scenario: " + spec.Scenario}
	}
	if boardDisplay(scenario, "runner", "") != "local" {
		return jsonx.Value{}, UsageError{Message: boardDisplay(scenario, "instructions", "scenario does not run locally")}
	}
	if !wfValidID(spec.ID) {
		return jsonx.Value{}, UsageError{Message: "run ID must be a lowercase slug of at most 64 characters"}
	}
	relative := ".scratch/workflows/" + spec.ID
	folder, err := workflowInside(h, root, relative)
	if err != nil {
		return jsonx.Value{}, err
	}
	v, _ := h.Fs.Exists(folder)
	if v {
		return jsonx.Value{}, UsageError{Message: "run already exists; choose a new ID (evidence is never overwritten)"}
	}
	skills, err := wfPrepareSkills(h, root, spec.Reference)
	if err != nil {
		return jsonx.Value{}, err
	}
	found := hookString(scenario, "seed")
	if found == nil {
		return jsonx.Value{}, UsageError{Message: "missing scenario seed"}
	}
	v2, err := workflowInside(h, here, "seeds/"+*found+".json")
	if err != nil {
		return jsonx.Value{}, err
	}
	seed, err := wfLoad(h, v2)
	if err != nil {
		return jsonx.Value{}, err
	}
	if !seed.IsObject() {
		return jsonx.Value{}, UsageError{Message: "scenario seed must be an object"}
	}
	v3, err := rt.ParentPathIn(rt.HostFlavor(), folder)
	if err != nil {
		return jsonx.Value{}, UsageError{Message: "missing run parent"}
	}
	if err := f2pMkdir(h, v3); err != nil {
		return jsonx.Value{}, err
	}
	if err := freezeNewDir(h, folder); err != nil {
		return jsonx.Value{}, err
	}
	project := nativeJoin(folder, "project")
	if err := freezeNewDir(h, project); err != nil {
		return jsonx.Value{}, err
	}
	if _, err := workflowGit(h, project, []string{"init", "-b", "main"}); err != nil {
		return jsonx.Value{}, err
	}
	exclude, err := workflowInside(h, project, ".git/info/exclude")
	if err != nil {
		return jsonx.Value{}, err
	}
	if err := h.Fs.WriteText(exclude, workflowLocalText(".omp/\n.scratch/\n.worktrees/\n")); err != nil {
		failure := err.(sys.IoError)
		return jsonx.Value{}, UsageError{Message: gateMapError(failure.Kind)}
	}
	initial, err := wfPrepareSeed(h, project, seed)
	if err != nil {
		return jsonx.Value{}, err
	}
	hashes, err := workflowExtractSkills(h, project, skills.Prefix, skills.Archive, "", "", ".omp/skills")
	if err != nil {
		return jsonx.Value{}, err
	}
	prompts, requests, err := wfPreparePrompts(h, folder, relative, scenario, skills.Main)
	if err != nil {
		return jsonx.Value{}, err
	}
	v5 := rt.Tuple2[string, jsonx.Value]{A: "schema_version", B: cockpitNum(1)}
	v4, _ := scenario.Get("id")
	metadata := cockpitObject([]rt.Tuple2[string, jsonx.Value]{v5, rt.Tuple2[string, jsonx.Value]{A: "scenario", B: v4}, rt.Tuple2[string, jsonx.Value]{A: "scenario_digest", B: cockpitStr(wfDigest(scenario))}, rt.Tuple2[string, jsonx.Value]{A: "seed_digest", B: cockpitStr(wfDigest(seed))}, rt.Tuple2[string, jsonx.Value]{A: "skill_commit", B: cockpitStr(skills.Commit)}, rt.Tuple2[string, jsonx.Value]{A: "skill_digest", B: cockpitStr(wfDigest(wfSnapshotJSON(hashes)))}, rt.Tuple2[string, jsonx.Value]{A: "prompts", B: prompts}, rt.Tuple2[string, jsonx.Value]{A: "initial_files", B: wfSnapshotJSON(initial)}})
	path := nativeJoin(folder, "assessment-template.json")
	if err := wfWriteRecord(h, nativeJoin(folder, "run.json"), metadata); err != nil {
		return jsonx.Value{}, err
	}
	if err := wfWriteRecord(h, path, wfAssessmentTemplate(scenario)); err != nil {
		return jsonx.Value{}, err
	}
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "project", B: cockpitStr(project)}, rt.Tuple2[string, jsonx.Value]{A: "requests", B: requests}, rt.Tuple2[string, jsonx.Value]{A: "assessment_template", B: cockpitStr(path)}}), nil
}
