package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

var agentsFrontendExts []string = []string{"html", "htm", "css", "scss", "jsx", "tsx", "vue", "svelte", "astro"}

var agentsFrontendSkip []string = []string{"node_modules", "dist", "build", "target", "plugins", "tests", "__tests__", "test", "fixtures", "evals", "vendor", "venv"}

type RepoAudit struct {
	StaticChecks  []string
	TestChecks    []string
	CommitHooks   []string
	RuntimeVerify []string
}

type FrontendContext struct {
	Taste       *string
	Design      *string
	UxRules     *string
	HasFrontend bool
}

func agentsCodeList(commands []string) string {
	var out strings.Builder
	for _, cmd := range commands {
		if !(out.String() == "") {
			out.WriteString(", ")
		}
		out.WriteString("`" + cmd + "`")
	}
	return out.String()
}

func agentsFirstFile(h *Host, root string, paths []string) *string {
	for _, path := range paths {
		if fileExists(h, nativeJoin(root, path)) {
			return new(path)
		}
	}
	return nil
}

func agentsTool(project, name string) bool {
	return strings.Contains(project, "[tool."+name+"]") || strings.Contains(project, "[tool."+name+".")
}

func agentsPythonTest(name string) bool {
	return strings.HasPrefix(name, "test_") && strings.HasSuffix(name, ".py") || strings.HasSuffix(name, "_test.py")
}

func agentsHasPythonTests(h *Host, root string) bool {
	for _, dir := range []string{"tests", "test"} {
		for _, path := range gateWalkFiles(h, nativeJoin(root, dir), []string{"py"}) {
			v, _ := rt.FileName(path)
			if agentsPythonTest(v) {
				return true
			}
		}
	}
	v, _ := h.Fs.List(root)
	for _, entry := range v {
		if agentsPythonTest(entry.Name) && fileExists(h, nativeJoin(root, entry.Name)) {
			return true
		}
	}
	return false
}

func agentsVerifySkills(h *Host, root string) []string {
	var skills []string
	for _, dir := range []string{".omp/skills", ".agents/skills", ".claude/skills"} {
		base := nativeJoin(root, dir)
		var names []string
		v, _ := h.Fs.List(base)
		for _, entry := range v {
			name := entry.Name
			if strings.HasPrefix(name, "verify-") && fileExists(h, nativeJoin(base, name+"/SKILL.md")) {
				names = append(names, name)
			}
		}
		rt.Sort(names)
		for _, name := range names {
			if !slices.Contains(skills, name) {
				skills = append(skills, name)
			}
		}
	}
	return skills
}

func agentsJsFallback(h *Host, root string, rep *RepoAudit) {
	if !slices.Contains(rep.StaticChecks, "npm run typecheck") && fileExists(h, nativeJoin(root, "tsconfig.json")) {
		rep.StaticChecks = append(rep.StaticChecks, "npx tsc --noEmit")
	}
	if !slices.Contains(rep.StaticChecks, "npm run lint") {
		if agentsFirstFile(h, root, []string{"biome.json", "biome.jsonc"}) != nil {
			rep.StaticChecks = append(rep.StaticChecks, "npx biome check .")
		}
		if agentsFirstFile(h, root, []string{".eslintrc", ".eslintrc.json", ".eslintrc.js", ".eslintrc.cjs", ".eslintrc.yml", ".eslintrc.yaml", "eslint.config.js", "eslint.config.mjs", "eslint.config.cjs", "eslint.config.ts"}) != nil {
			rep.StaticChecks = append(rep.StaticChecks, "npx eslint .")
		}
	}
}

func agentsScriptAvailable(scripts jsonx.Value, name string) bool {
	v, _ := scripts.Get(name)
	command := rt.Or(v.AsString(), "")
	return !(rt.Trim(command) == "") && (name != "test" || !strings.Contains(rt.AsciiLower(command), "no test specified"))
}

// Only inspect the command lists written by agents_repo_block and agents_omp_rules_block.
// User notes, examples and commands in other working directories are outside that contract.
func agentsScriptIssues(name, text string, scripts jsonx.Value, issues *[]string) {
	spans, nested, err := agentsScanManagedSpans(text)
	if err != nil {
		return
	}
	if len(spans) != 1 || nested != 0 {
		return
	}
	span := spans[0]
	number := 1
	for i := range span.Start {
		if text[i] == 10 {
			number++
		}
	}
	for _, line := range rt.Lines(text[span.Start:span.End]) {
		generated := strings.HasPrefix(line, "- Fast checks, after every edit:") || strings.HasPrefix(line, "- Checks, after every edit and before calling a part done:") || strings.HasPrefix(line, "- Tests, before calling a part done:") || strings.HasPrefix(line, "- Repo fast checks:") || strings.HasPrefix(line, "- Repo tests:")
		if generated {
			parts := rt.Split(line, "`")
			i := 1
			for i+1 < len(parts) {
				cmd := parts[i]
				var script string
				script = agentsScriptName(cmd, script)
				if !(script == "") && !strings.Contains(script, " ") && !agentsScriptAvailable(scripts, script) {
					*issues = append(*issues, name+":"+strconv.Itoa(number)+": `"+cmd+"` has no runnable script in package.json. Restore the script or preview updated checks with `dmb gate agents build --dry-run`.")
				}
				i += 2
			}
		}
		number++
	}
}

func agentsScriptName(cmd, script string) string {
	if cmd == "npm test" {
		script = "test"
	} else if strings.HasPrefix(cmd, "npm run ") {
		script = cmd[8:]
	} else {
		script = ""
	}
	return script
}

func agentsBloodChecks(h *Host, root string, scripts jsonx.Value, rep *RepoAudit) {
	if fileExists(h, nativeJoin(root, "package.blood")) {
		rep.StaticChecks = append(rep.StaticChecks, "blood check")
		rep.StaticChecks = append(rep.StaticChecks, "blood lint")
		rep.TestChecks = append(rep.TestChecks, "blood test")
	} else if fileExists(h, nativeJoin(root, "native/blood/package.blood")) && agentsScriptAvailable(scripts, "test:blood") {
		rep.TestChecks = append(rep.TestChecks, "npm run test:blood")
	}
}

func agentsCompiledChecks(h *Host, root string, rep *RepoAudit) {
	if fileExists(h, nativeJoin(root, "Cargo.toml")) {
		rep.StaticChecks = append(rep.StaticChecks, "cargo clippy --all-targets -- -D warnings")
		rep.TestChecks = append(rep.TestChecks, "cargo test")
	}
	if fileExists(h, nativeJoin(root, "go.mod")) {
		rep.StaticChecks = append(rep.StaticChecks, "go vet ./...")
		rep.TestChecks = append(rep.TestChecks, "go test ./...")
	}
}

func agentsAuditRepo(h *Host, root string) RepoAudit {
	rep := RepoAudit{}
	if fileExists(h, nativeJoin(root, "scripts/check.py")) {
		rep.StaticChecks = append(rep.StaticChecks, "python scripts/check.py")
	}
	project, _ := h.Fs.ReadText(nativeJoin(root, "pyproject.toml"))
	if agentsFirstFile(h, root, []string{"ruff.toml", ".ruff.toml"}) != nil || agentsTool(project, "ruff") {
		rep.StaticChecks = append(rep.StaticChecks, "ruff check .")
	}
	if agentsFirstFile(h, root, []string{"mypy.ini", ".mypy.ini"}) != nil || agentsTool(project, "mypy") {
		rep.StaticChecks = append(rep.StaticChecks, "mypy .")
	}
	if fileExists(h, nativeJoin(root, "pyrightconfig.json")) || agentsTool(project, "pyright") {
		rep.StaticChecks = append(rep.StaticChecks, "pyright")
	}
	pkg := ompReadJSON(h, nativeJoin(root, "package.json"))
	scripts, _ := pkg.Get("scripts")
	for _, name := range []string{"typecheck", "lint", "check"} {
		if agentsScriptAvailable(scripts, name) {
			rep.StaticChecks = append(rep.StaticChecks, "npm run "+name)
		}
	}
	agentsJsFallback(h, root, &rep)
	agentsBloodChecks(h, root, scripts, &rep)
	agentsCompiledChecks(h, root, &rep)
	if agentsScriptAvailable(scripts, "test") {
		rep.TestChecks = append(rep.TestChecks, "npm test")
	}
	if agentsTool(project, "pytest") || agentsFirstFile(h, root, []string{"pytest.ini", "conftest.py"}) != nil {
		rep.TestChecks = append(rep.TestChecks, "pytest")
	} else if agentsHasPythonTests(h, root) {
		rep.TestChecks = append(rep.TestChecks, "python -m unittest discover")
	}
	rep.RuntimeVerify = agentsVerifySkills(h, root)
	return rep
}

// The reference visits directories in lexical depth-first order, stopping before directory 400.
func agentsFrontendSource(h *Host, root string) bool {
	stack := []string{root}
	for i := 1; i < 400; i++ {
		dir, ok := rt.Pop(&stack)
		if !ok {
			break
		}
		var dirs []string
		v, _ := h.Fs.List(dir)
		for _, entry := range v {
			name := entry.Name
			if entry.Kind == sys.KindDir {
				if !strings.HasPrefix(name, ".") && !slices.Contains(agentsFrontendSkip, name) {
					dirs = append(dirs, nativeJoin(dir, name))
				}
			} else if entry.Kind == sys.KindFile {
				v2, _ := rt.Extension(name)
				ext := rt.AsciiLower(v2)
				if slices.Contains(agentsFrontendExts, ext) {
					return true
				}
			}
		}
		rt.Sort(dirs)
		for !(len(dirs) == 0) {
			v2, ok2 := rt.Pop(&dirs)
			if !ok2 {
				break
			}
			stack = append(stack, v2)
		}
	}
	return false
}

func agentsDetectFrontendContext(h *Host, root string) FrontendContext {
	taste := agentsFirstFile(h, root, []string{"TASTE.md", ".deepmodebot/taste.md", "docs/TASTE.md"})
	design := agentsFirstFile(h, root, []string{"DESIGN.md", ".deepmodebot/design.md", "docs/DESIGN.md"})
	uxRules := agentsFirstFile(h, root, []string{"UX_RULES.md", "docs/UX_RULES.md"})
	hasFrontend := taste != nil || design != nil || uxRules != nil || agentsFrontendSource(h, root)
	return FrontendContext{Taste: taste, Design: design, UxRules: uxRules, HasFrontend: hasFrontend}
}
