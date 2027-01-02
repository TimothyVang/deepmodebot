package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type LoopAuditLayers struct {
	StaticChecks  []string `json:"static_checks"`
	TestChecks    []string `json:"test_checks"`
	CommitHooks   []string `json:"commit_hooks"`
	RuntimeVerify []string `json:"runtime_verify"`
}

type LoopAuditGuardrails struct {
	ProtectConfigs             []string `json:"protect_configs,required"`
	PyprojectGuardrailSections []string `json:"pyproject_guardrail_sections"`
	ProtectCandidates          []string `json:"protect_candidates,required"`
	Manifests                  []string `json:"manifests,required"`
}

func loopDiscoverManifests(h *Host, root string) []string {
	var valid []string
	for _, dir := range []string{"docs/specs", ".scratch/goals"} {
		for _, name := range ompEntries(h, nativeJoin(root, dir)) {
			if !strings.HasSuffix(name, "-manifest.json") {
				continue
			}
			rel := dir + "/" + name
			if !fileExists(h, nativeJoin(root, rel)) {
				continue
			}
			if result := rt.Try2(loopLoadManifest(h, rel, root, "audit")); result.Err == nil {
				valid = append(valid, result.Value.A)
			}
		}
	}
	return valid
}

func loopAuditAny(h *Host, root string, names []string) bool {
	for _, name := range names {
		if fileExists(h, nativeJoin(root, name)) {
			return true
		}
	}
	return false
}

func loopAuditPythonTests(h *Host, root string) bool {
	for _, dir := range []string{"tests", "test", "."} {
		path := nativeJoin(root, dir)
		if !wsIsDir(h, path) {
			continue
		}
		var names []string
		if dir == "." {
			names = ompEntries(h, path)
		} else {
			names = loopWalkFiles(h, path, ".", rt.Set[string]{}, false, rt.Set[string]{})
		}
		for _, rel := range names {
			name, err := rt.FileName(rt.Replace(rel, "\\", "/"))
			if err != nil {
				continue
			}
			if strings.HasSuffix(name, ".py") && (strings.HasPrefix(name, "test_") || strings.HasSuffix(name, "_test.py")) {
				return true
			}
		}
	}
	return false
}

func loopAuditStatic(h *Host, root string, tools rt.Map[string, []string], scripts jsonx.Value) []string {
	var checks []string
	for _, dir := range bloodPackageDirs(h, root) {
		if dir == "" {
			checks = append(checks, "blood check")
			checks = append(checks, "blood lint")
		} else {
			checks = append(checks, "cd "+dir+" && blood check && blood lint && cd ../..")
		}
	}
	if fileExists(h, nativeJoin(root, "scripts/check.py")) {
		checks = append(checks, "python scripts/check.py")
	}
	if tools.Lookup("ruff") != nil || loopAuditAny(h, root, []string{"ruff.toml", ".ruff.toml"}) {
		checks = append(checks, "ruff check .")
	}
	if tools.Lookup("mypy") != nil || loopAuditAny(h, root, []string{"mypy.ini", ".mypy.ini"}) {
		checks = append(checks, "mypy .")
	}
	if tools.Lookup("pyright") != nil || fileExists(h, nativeJoin(root, "pyrightconfig.json")) {
		checks = append(checks, "pyright")
	}
	for _, name := range []string{"typecheck", "lint", "check"} {
		if scripts.Lookup(name) != nil {
			checks = append(checks, "npm run "+name)
		}
	}
	if !slices.Contains(checks, "npm run typecheck") && fileExists(h, nativeJoin(root, "tsconfig.json")) {
		checks = append(checks, "npx tsc --noEmit")
	}
	if !slices.Contains(checks, "npm run lint") {
		if loopAuditAny(h, root, []string{"biome.json", "biome.jsonc"}) {
			checks = append(checks, "npx biome check .")
		}
		if loopAuditAny(h, root, []string{".eslintrc", ".eslintrc.json", ".eslintrc.js", ".eslintrc.cjs", ".eslintrc.yml", ".eslintrc.yaml", "eslint.config.js", "eslint.config.mjs", "eslint.config.cjs", "eslint.config.ts"}) {
			checks = append(checks, "npx eslint .")
		}
	}
	if fileExists(h, nativeJoin(root, "Cargo.toml")) {
		checks = append(checks, "cargo clippy --all-targets -- -D warnings")
	}
	if fileExists(h, nativeJoin(root, "go.mod")) {
		checks = append(checks, "go vet ./...")
	}
	return checks
}

func loopAuditTests(h *Host, root string, tools rt.Map[string, []string], scripts jsonx.Value) []string {
	var tests []string
	for _, dir := range bloodPackageDirs(h, root) {
		var v string
		if dir == "" {
			v = "blood test"
		} else {
			v = "cd " + dir + " && blood test && cd ../.."
		}
		tests = append(tests, v)
	}
	command := rt.Trim(boardDisplay(scripts, "test", ""))
	if !(command == "") && !strings.Contains(rt.AsciiLower(command), "no test specified") {
		tests = append(tests, "npm test")
	}
	if tools.Lookup("pytest") != nil || loopAuditAny(h, root, []string{"pytest.ini", "conftest.py"}) {
		tests = append(tests, "pytest")
	} else if loopAuditPythonTests(h, root) {
		tests = append(tests, "python -m unittest discover")
	}
	if fileExists(h, nativeJoin(root, "Cargo.toml")) {
		tests = append(tests, "cargo test")
	}
	if fileExists(h, nativeJoin(root, "go.mod")) {
		tests = append(tests, "go test ./...")
	}
	return tests
}

func loopAuditLayers(h *Host, root string, tools rt.Map[string, []string], hookPath string) LoopAuditLayers {
	v, _ := h.Fs.ReadText(nativeJoin(root, "package.json"))
	pkg, err := jsonx.Parse(v)
	if err != nil {
		pkg = jsonx.Value{}
	}
	scripts, _ := pkg.Get("scripts")
	layers := LoopAuditLayers{StaticChecks: loopAuditStatic(h, root, tools, scripts), TestChecks: loopAuditTests(h, root, tools, scripts)}
	for _, hook := range []string{".pre-commit-config.yaml", "lefthook.yml", ".husky", ".githooks"} {
		if rt.Try(h.Fs.Lstat(nativeJoin(root, hook))).Err == nil {
			layers.CommitHooks = append(layers.CommitHooks, hook)
		}
	}
	configured := rt.Trim(hookPath)
	if !(configured == "") && !slices.Contains(layers.CommitHooks, configured) {
		layers.CommitHooks = append(layers.CommitHooks, configured)
	}
	for _, base := range []string{".omp/skills", ".claude/skills", ".agents/skills"} {
		full := nativeJoin(root, base)
		for _, name := range ompEntries(h, full) {
			if strings.HasPrefix(name, "verify-") && fileExists(h, nativeJoin(full, name+"/SKILL.md")) {
				layers.RuntimeVerify = append(layers.RuntimeVerify, base+"/"+name)
			}
		}
	}
	return layers
}

func loopAuditGuardrails(h *Host, root string, tools rt.Map[string, []string]) LoopAuditGuardrails {
	configs := loopDiscoverGuardrailConfigs(h, root)
	guards := LoopAuditGuardrails{ProtectConfigs: slices.Clone(configs), ProtectCandidates: configs, Manifests: loopDiscoverManifests(h, root)}
	for _, tool := range loopPyprojectGuardrailTools {
		if tools.Lookup(tool) != nil {
			guards.PyprojectGuardrailSections = append(guards.PyprojectGuardrailSections, tool)
		}
	}
	rt.Sort(guards.PyprojectGuardrailSections)
	for _, path := range []string{"tests", "test", "scripts/check.py"} {
		if !slices.Contains(guards.ProtectCandidates, path) && rt.Try(h.Fs.Lstat(nativeJoin(root, path))).Err == nil {
			guards.ProtectCandidates = append(guards.ProtectCandidates, path)
		}
	}
	if len(guards.Manifests) == 1 && !slices.Contains(guards.ProtectCandidates, guards.Manifests[0]) {
		guards.ProtectCandidates = append(guards.ProtectCandidates, guards.Manifests[0])
	}
	return guards
}

func loopAuditRecommend(layers LoopAuditLayers, guards LoopAuditGuardrails) jsonx.Value {
	fast := strings.Join(layers.StaticChecks, " && ")
	check := strings.Join(layers.TestChecks, " && ")
	if check == "" {
		if fast == "" {
			check = "false"
		} else {
			check = fast
		}
		fast = ""
	}
	var protect string
	if len(guards.ProtectCandidates) == 0 {
		protect = "none"
	} else {
		protect = strings.Join(guards.ProtectCandidates, " ")
	}
	var fields rt.Map[string, jsonx.Value]
	fields.Insert("fast_check", cockpitStr(fast))
	fields.Insert("check", cockpitStr(check))
	fields.Insert("protect", cockpitStr(protect))
	fields.Insert("forbid_slop", jsonx.Bool(true))
	fields.Insert("protect_configs", jsonx.Bool(true))
	if len(guards.Manifests) == 1 {
		fields.Insert("manifest", cockpitStr(guards.Manifests[0]))
	}
	return rulesObj(fields)
}

func loopAuditCollect(h *Host, root, hookPath string) jsonx.Value {
	v, _ := h.Fs.ReadText(nativeJoin(root, "pyproject.toml"))
	tools := loopLoadPyprojectTools(v)
	layers := loopAuditLayers(h, root, tools, hookPath)
	guards := loopAuditGuardrails(h, root, tools)
	var gaps []string
	if len(layers.StaticChecks) == 0 {
		gaps = append(gaps, "missing fast static gate (typechecker, linter, or structural check)")
	}
	if len(layers.TestChecks) == 0 {
		gaps = append(gaps, "missing behavioral test command")
	}
	if len(layers.CommitHooks) == 0 {
		gaps = append(gaps, "missing commit-time hook (.pre-commit-config.yaml, lefthook.yml, or .husky)")
	}
	if len(layers.RuntimeVerify) == 0 {
		gaps = append(gaps, "missing verify-<app> skill for live runtime proof")
	}
	ready := !(len(layers.StaticChecks) == 0) && !(len(layers.TestChecks) == 0)
	v3 := rt.Tuple2[string, jsonx.Value]{A: "root", B: cockpitStr(root)}
	v4 := rt.Tuple2[string, jsonx.Value]{A: "ready", B: jsonx.Bool(ready)}
	v2, err := jsonx.Parse(jsonx.Encode(layers))
	if err != nil {
		v2 = jsonx.Value{}
	}
	v6 := rt.Tuple2[string, jsonx.Value]{A: "layers", B: v2}
	v5, err := jsonx.Parse(jsonx.Encode(guards))
	if err != nil {
		v5 = jsonx.Value{}
	}
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{v3, v4, v6, rt.Tuple2[string, jsonx.Value]{A: "guardrails", B: v5}, rt.Tuple2[string, jsonx.Value]{A: "gaps", B: modelList(gaps)}, rt.Tuple2[string, jsonx.Value]{A: "recommended", B: loopAuditRecommend(layers, guards)}})
}

func loopAuditRepo(h *Host, root string) jsonx.Value {
	hooks := rt.Or(boardGit(h, root, []string{"config", "--local", "--get", "core.hooksPath"}), "")
	return loopAuditCollect(h, root, hooks)
}

func loopScaffoldText(rec jsonx.Value) string {
	lines := []string{"---", "goal: Replace with one-sentence verifiable objective"}
	for _, key := range []string{"manifest", "fast_check"} {
		field := boardDisplay(rec, key, "")
		if !(field == "") {
			lines = append(lines, key+": "+field)
		}
	}
	lines = append(lines, "check: "+boardDisplay(rec, "check", "false"))
	lines = append(lines, "protect: "+boardDisplay(rec, "protect", "none"))
	for _, line := range []string{"protect_configs: true", "forbid_slop: true", "stall_after: 3", "---", "Inspect the failing check output, fix the root cause in small verifiable steps, and prove behavior.", ""} {
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
}

func loopWriteGoalScaffold(h *Host, report jsonx.Value, dest string) (string, error) {
	root := boardDisplay(report, "root", ".")
	var v string
	if rt.IsAbsolute(dest) {
		v = dest
	} else {
		v = nativeJoin(root, dest)
	}
	path := wsAbsolute(h, v)
	outside := "--write-goal path " + dest + " must live inside the project root (" + root + ")"
	found := loopRelInsideRoot(h, path, root)
	if found == nil {
		return "", DbError{Message: outside}
	}
	rel := *found
	existing := "--write-goal refuses to overwrite existing file " + dest
	if rt.Try(h.Fs.Lstat(path)).Err == nil {
		return "", DbError{Message: existing}
	}
	if !loopAtOrInside(h, path, root) {
		return "", DbError{Message: outside}
	}
	if result := rt.Try(rt.ParentPathIn(rt.HostFlavor(), path)); result.Err == nil {
		if err := h.Fs.MakeDirAll(result.Value); err != nil {
			failure := err.(sys.IoError)
			return "", DbError{Message: "create dir failed: " + gateMapError(failure.Kind)}
		}
	}
	fd, err := h.Fs.Open(path, sys.OpenCreateNew)
	if err != nil {
		if failure, ok := err.(sys.IoError); ok && failure.Kind == sys.Exists {
			return "", DbError{Message: existing}
		}
		if failure2, ok2 := err.(sys.IoError); ok2 {
			return "", DbError{Message: "write goal scaffold failed: " + gateMapError(failure2.Kind)}
		}
	}
	defer func() {
		_ = h.Fs.Close(fd)
	}()
	v2, _ := report.Get("recommended")
	if err := h.Fs.WriteAll(fd, []byte(loopScaffoldText(v2))); err != nil {
		failure := err.(sys.IoError)
		return "", DbError{Message: "write goal scaffold failed: " + gateMapError(failure.Kind)}
	}
	return rel, nil
}

func loopAuditOutput(report jsonx.Value, asJSON bool) string {
	if asJSON {
		return prettyJSON(orderedJSON(report))
	}
	lines := []string{"repo audit (" + boardDisplay(report, "root", "") + "): ready=" + strconv.FormatBool(mcpBool(report, "ready"))}
	for _, gap := range cockpitStrings(report, "gaps") {
		lines = append(lines, "  gap: "+gap)
	}
	return strings.Join(lines, "\n")
}

func loopAuditCLI(h *Host, args []string) (byte, error) {
	opts, err := loopParseCLIOpts("audit", args)
	if err != nil {
		failure := err.(DbError)
		h.Stdio.Eprintln(failure.Message)
		return 2, nil
	}
	target := rt.Or(opts.Target, ".")
	root, err := loopProjectRoot(h, target)
	if err != nil {
		root = wsAbsolute(h, target)
	}
	if err := loopApplyAuditRatchetFlags(h, root, opts.InitRatchet, opts.ResetRatchet); err != nil {
		failure := err.(DbError)
		h.Stdio.Eprintln(failure.Message)
		return 1, nil
	}
	report := loopAuditRepo(h, root)
	if opts.WriteGoalOpt != nil {
		if _, err := loopWriteGoalScaffold(h, report, *opts.WriteGoalOpt); err != nil {
			failure := err.(DbError)
			h.Stdio.Eprintln(failure.Message)
			return 1, nil
		}
	}
	if err := h.Stdio.Write([]byte(loopAuditOutput(report, opts.AsJSON) + "\n")); err != nil {
		return 0, err
	}
	if opts.Strict && !mcpBool(report, "ready") {
		return 1, nil
	}
	return 0, nil
}
