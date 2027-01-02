package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

var setupSkip []string = []string{".git", ".scratch", ".worktrees", "node_modules", "vendor", "dist", "build", "target", ".venv", "venv", ".next"}

func setupTools(project string) rt.Set[string] {
	var tools rt.Set[string]
	for _, line := range rt.Split(project, "\n") {
		header := rt.Trim(line)
		if !strings.HasPrefix(header, "[tool.") {
			continue
		}
		end := 6
		for end < len(header) {
			c := header[end]
			if !rt.IsASCIIAlnum(c) && c != 95 && c != 45 {
				break
			}
			end++
		}
		if end > 6 {
			tools.Insert(rt.AsciiLower(header[6:end]))
		}
	}
	return tools
}

func setupPythonTests(h *Host, root string) bool {
	stack := []string{nativeJoin(root, "test"), nativeJoin(root, "tests")}
	for !(len(stack) == 0) {
		dir, ok := rt.Pop(&stack)
		if !ok {
			break
		}
		v, _ := h.Fs.List(dir)
		for _, entry := range v {
			if entry.Kind == sys.KindDir && !slices.Contains(setupSkip, entry.Name) {
				stack = append(stack, nativeJoin(dir, entry.Name))
			} else if entry.Kind == sys.KindFile && agentsPythonTest(entry.Name) {
				return true
			}
		}
	}
	v, _ := h.Fs.List(root)
	for _, entry := range v {
		if agentsPythonTest(entry.Name) {
			return true
		}
	}
	return false
}

func setupVerifySkills(h *Host, root string) []string {
	var skills []string
	for _, dir := range []string{".omp/skills", ".claude/skills", ".agents/skills"} {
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
			skills = append(skills, dir+"/"+name)
		}
	}
	return skills
}

func setupChecks(h *Host, root, hooksPath string) RepoAudit {
	rep := RepoAudit{}
	if fileExists(h, nativeJoin(root, "scripts/check.py")) {
		rep.StaticChecks = append(rep.StaticChecks, "python scripts/check.py")
	}
	v, _ := h.Fs.ReadText(nativeJoin(root, "pyproject.toml"))
	tools := setupTools(v)
	if agentsFirstFile(h, root, []string{"ruff.toml", ".ruff.toml"}) != nil || tools.Has("ruff") {
		rep.StaticChecks = append(rep.StaticChecks, "ruff check .")
	}
	if agentsFirstFile(h, root, []string{"mypy.ini", ".mypy.ini"}) != nil || tools.Has("mypy") {
		rep.StaticChecks = append(rep.StaticChecks, "mypy .")
	}
	if fileExists(h, nativeJoin(root, "pyrightconfig.json")) || tools.Has("pyright") {
		rep.StaticChecks = append(rep.StaticChecks, "pyright")
	}
	pkg := ompReadJSON(h, nativeJoin(root, "package.json"))
	scripts, _ := pkg.Get("scripts")
	for _, name := range []string{"typecheck", "lint", "check"} {
		v2, _ := scripts.Get(name)
		if v2.IsString() {
			rep.StaticChecks = append(rep.StaticChecks, "npm run "+name)
		}
	}
	agentsJsFallback(h, root, &rep)
	agentsBloodChecks(h, root, scripts, &rep)
	v2, _ := scripts.Get("test")
	testCmd := rt.Or(v2.AsString(), "")
	if !(rt.Trim(testCmd) == "") && !strings.Contains(rt.AsciiLower(testCmd), "no test specified") {
		rep.TestChecks = append(rep.TestChecks, "npm test")
	}
	if tools.Has("pytest") || agentsFirstFile(h, root, []string{"pytest.ini", "conftest.py"}) != nil {
		rep.TestChecks = append(rep.TestChecks, "pytest")
	} else if setupPythonTests(h, root) {
		rep.TestChecks = append(rep.TestChecks, "python -m unittest discover")
	}
	agentsCompiledChecks(h, root, &rep)
	for _, path := range []string{".pre-commit-config.yaml", "lefthook.yml", ".husky", ".githooks"} {
		if rt.Try(h.Fs.Lstat(nativeJoin(root, path))).Err == nil {
			rep.CommitHooks = append(rep.CommitHooks, path)
		}
	}
	if !(hooksPath == "") && !slices.Contains(rep.CommitHooks, hooksPath) {
		rep.CommitHooks = append(rep.CommitHooks, hooksPath)
	}
	rep.RuntimeVerify = setupVerifySkills(h, root)
	return rep
}

func setupAudit(h *Host, root string) RepoAudit {
	return setupChecks(h, root, rt.Or(gitText(h, root, []string{"config", "--local", "--get", "core.hooksPath"}), ""))
}

// CI includes examples and tests. Instructions skip fixtures, plugins and
// hidden directories and inspect the first 400 folders in lexical DFS order.
func setupFrontend(h *Host, root string) bool {
	return setupFrontendFiles(h, root, false)
}

func setupIgnoreDirectory(name string, instructions bool) bool {
	if instructions {
		if strings.HasPrefix(name, ".") || slices.Contains(agentsFrontendSkip, name) {
			return true
		}
	} else if slices.Contains(setupSkip, name) {
		return true
	}
	return false
}

func setupFrontendFiles(h *Host, root string, instructions bool) bool {
	stack := []string{root}
	visited := 0
	for !(len(stack) == 0) && (!instructions || visited < 400) {
		visited++
		dir, ok := rt.Pop(&stack)
		if !ok {
			break
		}
		var dirs []string
		v, _ := h.Fs.List(dir)
		for _, entry := range v {
			name := entry.Name
			if entry.Kind == sys.KindDir {
				if setupIgnoreDirectory(name, instructions) {
					continue
				}
				dirs = append(dirs, nativeJoin(dir, name))
			} else if entry.Kind == sys.KindFile {
				v2, _ := rt.Extension(name)
				ext := rt.AsciiLower(v2)
				if slices.Contains(agentsFrontendExts, ext) {
					return true
				}
			}
		}
		if instructions {
			rt.Sort(dirs)
		}
		setupPushDirs(&stack, dirs)
	}
	return false
}

func setupPushDirs(stack *[]string, dirs []string) {
	for !(len(dirs) == 0) {
		v2, ok2 := rt.Pop(&dirs)
		if !ok2 {
			break
		}
		*stack = append(*stack, v2)
	}
}

func setupFrontendContext(h *Host, root string) FrontendContext {
	if !wsIsDir(h, root) {
		return FrontendContext{}
	}
	taste := agentsFirstFile(h, root, []string{"TASTE.md", ".deepmodebot/taste.md", "docs/TASTE.md"})
	design := agentsFirstFile(h, root, []string{"DESIGN.md", ".deepmodebot/design.md", "docs/DESIGN.md"})
	uxRules := agentsFirstFile(h, root, []string{"UX_RULES.md", "docs/UX_RULES.md"})
	hasFrontend := taste != nil || design != nil || uxRules != nil || setupFrontendFiles(h, root, true)
	return FrontendContext{Taste: taste, Design: design, UxRules: uxRules, HasFrontend: hasFrontend}
}

func setupCi(repoName string, report RepoAudit, frontend bool) string {
	lines := []string{"name: " + repoName + "-local-ci", "on: [local-edit, pre-pr, pre-merge]", "", "env:", "  PYTHONDONTWRITEBYTECODE: \"1\"", "", "jobs:"}
	var jobs []string
	for _, item := range []rt.Tuple4[string, string, string, []string]{rt.Tuple4[string, string, string, []string]{A: "checks", B: "3", C: "static-check", D: slices.Clone(report.StaticChecks)}, rt.Tuple4[string, string, string, []string]{A: "tests", B: "5", C: "test-suite", D: slices.Clone(report.TestChecks)}} {
		if len(item.D) == 0 {
			continue
		}
		jobs = append(jobs, item.A)
		lines = append(lines, "  "+item.A+":")
		lines = append(lines, "    timeout-minutes: "+item.B)
		lines = append(lines, "    steps:")
		i := 0
		for _, cmd := range item.D {
			i++
			lines = append(lines, "      - name: "+item.C+"-"+strconv.Itoa(i))
			lines = append(lines, "        run: "+jsonx.Encode(cmd))
		}
	}
	if len(jobs) == 0 {
		jobs = append(jobs, "verify-tests")
		lines = append(lines, `  verify-tests:
    timeout-minutes: 2
    steps:
      - name: require-behavioral-tests
        run: "dmb project-setup --verify-bootstrap-tests"`)
	}
	jobs = append(jobs, "anti-slop")
	lines = append(lines, `  anti-slop:
    timeout-minutes: 2
    steps:
      - name: zero-token-slop-gate
        run: "dmb gate slop --root ."`)
	if frontend {
		jobs = append(jobs, "ui-gate")
		lines = append(lines, `  ui-gate:
    timeout-minutes: 2
    steps:
      - name: mechanical-ui-and-slop-gate
        run: "dmb gate ui --root . --fail-on-p1"`)
	}
	lines = append(lines, "  gate:")
	needsList := strings.Join(jobs, ", ")
	lines = append(lines, "    needs: ["+needsList+"]")
	lines = append(lines, `    timeout-minutes: 1
    steps:
      - name: local-ci-complete
        run: "dmb init --check --root ."
`)
	return strings.Join(lines, "\n")
}

func setupPolicy(repoName string) string {
	safeName := xmlEscape(repoName)
	lines := []string{`<deepmode-policy version="1.0" repo="` + safeName + "\">", "  <enforcement>", `    <ci file=".deepmodebot/ci.yml" mode="local-only" required="true">`, "      Run local CI (`dmb ci run --cached`) before reporting done or opening a PR.", "    </ci>", `    <instructions source="AGENTS.md" claude="CLAUDE.md"/>`, `    <sim required="true" file=".deepmodebot/sim.json" paper="` + simPaper + "\"/>", `    <ui-gate viewports="1440x900,390x844" rounds="2"/>`, `    <structure required="true" entry="AGENTS.md" glossary="GLOSSARY.md"/>`, "  </enforcement>", `  <containment scratch=".scratch" temp=".scratch/tmp" worktrees=".worktrees" bytecode="off"/>`, `  <memory engine="sqlite-wal-fts5" db=".scratch/deepmode-memory.db" max-records="500" recall-budget-tokens="800" format="xml"/>`, "  <hard-stops>", "    <stop>force-push or history rewrite on shared/default branch</stop>", "    <stop>writes outside project root</stop>", "    <stop>billing API keys (use subscriptions only)</stop>", "  </hard-stops>", "</deepmode-policy>", ""}
	return strings.Join(lines, "\n")
}

func setupDependabot(h *Host, root string) string {
	var ecosystems []string
	if fileExists(h, nativeJoin(root, "package.json")) {
		ecosystems = append(ecosystems, "npm")
	}
	if agentsFirstFile(h, root, []string{"pyproject.toml", "requirements.txt"}) != nil {
		ecosystems = append(ecosystems, "pip")
	}
	if fileExists(h, nativeJoin(root, "Cargo.toml")) {
		ecosystems = append(ecosystems, "cargo")
	}
	if fileExists(h, nativeJoin(root, "go.mod")) {
		ecosystems = append(ecosystems, "gomod")
	}
	if len(ecosystems) == 0 || wsIsDir(h, nativeJoin(root, ".github/workflows")) {
		ecosystems = append(ecosystems, "github-actions")
	}
	lines := []string{"version: 2", "updates:"}
	for _, eco := range ecosystems {
		lines = append(lines, "  - package-ecosystem: \""+eco+"\"")
		lines = append(lines, "    directory: \"/\"")
		lines = append(lines, "    schedule:")
		lines = append(lines, "      interval: \"weekly\"")
		lines = append(lines, "      day: \"monday\"")
		lines = append(lines, "    open-pull-requests-limit: 5")
		lines = append(lines, "    cooldown:")
		lines = append(lines, "      default-days: 7")
		lines = append(lines, "    groups:")
		lines = append(lines, "      "+eco+"-minor-and-patch:")
		lines = append(lines, "        update-types:")
		lines = append(lines, "          - \"minor\"")
		lines = append(lines, "          - \"patch\"")
		lines = append(lines, "    labels: [\"dependencies\"]")
		lines = append(lines, "")
	}
	return strings.Join(lines, "\n")
}
