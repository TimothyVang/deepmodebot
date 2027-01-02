package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type SlopLinters struct {
	Names    []string
	Findings []SlopFinding
}

type LintJob struct {
	Name      string
	Rule      string
	Files     []string
	Tool      string
	Args      []string
	WithFiles bool
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *LintJob) SetDefaults() {
	v.WithFiles = true
}

type LintPlan struct {
	Root     string
	Trusted  bool
	Dirs     []string
	Jobs     []LintJob
	Missing  []SlopFinding
	Blocking []SlopFinding
}

func lintCanon(h *Host, path string) *string {
	v, err := h.Fs.Resolve(path)
	if err != nil {
		return nil
	}
	resolved := stripWinNamespace(v)
	if !rt.IsAbsolute(resolved) {
		return nil
	}
	if _, err := h.Fs.Lstat(resolved); err != nil {
		return nil
	}
	return new(resolved)
}

func lintTrustFile(h *Host, path, root string) bool {
	found := lintCanon(h, path)
	if found == nil {
		return false
	}
	file := *found
	v, err := inside(h, file, root)
	if err != nil {
		v = true
	}
	if v {
		return false
	}
	raw, err := h.Fs.ReadText(file)
	if err != nil {
		return false
	}
	data, err := jsonx.Parse(raw)
	if err != nil {
		return false
	}
	var list jsonx.Value
	if data.IsObject() {
		v2, _ := data.Get("trustedRepos")
		list = v2
	} else {
		list = data
	}
	if !list.IsList() {
		return false
	}
	items := list.Items()
	for i := range len(items) {
		found2 := items[i].AsString()
		if found2 == nil {
			continue
		}
		entry := *found2
		if entry == "" {
			continue
		}
		found3 := lintCanon(h, entry)
		if found3 == nil {
			continue
		}
		dir := *found3
		if sameWorkspace(root, dir) {
			return true
		}
	}
	return false
}

func lintTrusted(h *Host, root string) bool {
	flag := rt.Or(h.Env.Var("DMB_TRUST_REPO_LINTERS"), "")
	if flag == "1" {
		return true
	}
	if flag == "0" {
		return false
	}
	found := h.Env.Var("HOME")
	if found == nil {
		found = new(rt.Or(h.Env.Var("USERPROFILE"), ""))
	}
	home := *found
	ok := home == ""
	if !ok {
		v, err := inside(h, home, root)
		if err != nil {
			v = true
		}
		ok = v
	}
	if ok {
		return false
	}
	return lintTrustFile(h, nativeJoin(home, ".deepmodebot/trusted-repos.json"), root) || lintTrustFile(h, nativeJoin(home, ".config/deepmodebot/trusted-repos.json"), root)
}

func lintSeparator() string {
	if sys.Target() == sys.Windows {
		return ";"
	}
	return ":"
}

func lintPlan(h *Host, root string) LintPlan {
	trusted := lintTrusted(h, root)
	var dirs []string
	path := rt.Or(h.Env.Var("PATH"), "")
	for _, part := range rt.Split(path, lintSeparator()) {
		var input string
		if sys.Target() == sys.Windows {
			input = rt.Replace(part, "\"", "")
		} else {
			input = part
		}
		if input == "" || !trusted && !rt.IsAbsolute(input) {
			continue
		}
		found := lintCanon(h, input)
		if found == nil {
			continue
		}
		dir := *found
		if !trusted {
			v, err := inside(h, dir, root)
			if err != nil {
				v = true
			}
			if v || strings.Contains(dir, lintSeparator()) {
				continue
			}
		}
		dirs = append(dirs, dir)
	}
	return LintPlan{Root: root, Trusted: trusted, Dirs: dirs}
}

func lintBinary(h *Host, dir string, name, forbidden string) *string {
	found := lintCanon(h, dir)
	if found == nil {
		return nil
	}
	base := *found
	if !lintBinaryForbidden(h, forbidden, base) {
		return nil
	}
	windows := sys.Target() == sys.Windows
	var exts []string
	if windows {
		exts = rt.Split(rt.Or(h.Env.Var("PATHEXT"), ".COM;.EXE;.BAT;.CMD"), ";")
	} else {
		exts = []string{""}
	}
	for _, ext := range exts {
		if windows && (!strings.HasPrefix(ext, ".") || strings.Contains(ext, "/") || strings.Contains(ext, "\\")) {
			continue
		}
		path := nativeJoin(base, name+ext)
		found2 := lintCanon(h, path)
		if found2 == nil {
			continue
		}
		target := *found2
		if !(forbidden == "") {
			v2, err := inside(h, target, forbidden)
			if err != nil {
				v2 = true
			}
			if v2 {
				continue
			}
		}
		info, err := h.Fs.Lstat(target)
		if err != nil {
			continue
		}
		if info.Kind == sys.KindFile && (windows || info.Mode&73 != 0) {
			return new(path)
		}
	}
	return nil
}

func lintBinaryForbidden(h *Host, forbidden, base string) bool {
	if !(forbidden == "") {
		v, err := inside(h, base, forbidden)
		if err != nil {
			v = true
		}
		if v {
			return false
		}
	}
	return true
}

func lintTool(h *Host, plan LintPlan, name string, nodeBin bool) *string {
	if nodeBin && plan.Trusted {
		if found := lintBinary(h, nativeJoin(plan.Root, "node_modules/.bin"), name, ""); found != nil {
			return new(*found)
		}
	}
	var forbidden string
	if plan.Trusted {
		forbidden = ""
	} else {
		forbidden = plan.Root
	}
	for _, dir := range plan.Dirs {
		if found := lintBinary(h, dir, name, forbidden); found != nil {
			return new(*found)
		}
	}
	return nil
}

func lintMissing(plan *LintPlan, name string, file, fix string) {
	plan.Missing = append(plan.Missing, SlopFinding{
		Severity: "P2",
		Rule:     "linter-unavailable",
		File:     file,
		Line:     1,
		Message:  "Linter `" + name + "` unavailable or untrusted; skipped.",
		Fix:      fix,
	})
}

func lintHas(h *Host, root string, names []string) bool {
	for _, name := range names {
		found := lintCanon(h, nativeJoin(root, name))
		if found == nil {
			continue
		}
		path := *found
		info, err := h.Fs.Lstat(path)
		if err != nil {
			continue
		}
		if info.Kind == sys.KindFile {
			return true
		}
	}
	return false
}

func lintFiles(files, extensions []string) []string {
	var result []string
	for _, file := range files {
		v, _ := rt.Extension(file)
		if slices.Contains(extensions, rt.AsciiLower(v)) {
			result = append(result, file)
		}
	}
	return result
}

func lintRuffConfig(h *Host, root string) bool {
	if lintHas(h, root, []string{"ruff.toml", ".ruff.toml"}) {
		return true
	}
	toml, _ := h.Fs.ReadText(nativeJoin(root, "pyproject.toml"))
	return lintRuffHeader(toml)
}

// Read only TOML table headers and assignments outside strings and comments.
func lintHeaderQuote(line string, c byte, i *int, triple, quote *byte) {
	if *i+1 < len(line) && line[*i] == c && line[*i+1] == c {
		if *triple == 0 {
			*triple = c
		} else {
			*triple = 0
		}
		*i += 2
	} else if *triple == 0 {
		*quote = c
	}
}

func lintHeaderQuoted(c byte, quote *byte, code *string) {
	if c == *quote {
		*quote = 0
	} else if c < 128 {
		*code += string(rune(uint32(uint32(c))))
	}
}

func lintHeaderCode(line string, triple *byte) string {
	code := ""
	var quote byte
	i := 0
	for i < len(line) {
		c := line[i]
		i++
		if c == 92 && (quote == 34 || *triple == 34) {
			i++
			continue
		}
		if quote != 0 {
			lintHeaderQuoted(c, &quote, &code)
			continue
		}
		if *triple == 0 && c == 35 {
			break
		}
		if (c == 34 || c == 39) && (*triple == 0 || *triple == c) {
			lintHeaderQuote(line, c, &i, triple, &quote)
			continue
		}
		if *triple == 0 && c < 128 && c != 32 && c != 9 {
			code += string(rune(uint32(uint32(c))))
		}
	}
	return code
}

func lintRuffHeader(toml string) bool {
	var triple byte
	tool := false
	top := true
	for _, line := range rt.Lines(toml) {
		code := lintHeaderCode(line, &triple)
		if strings.HasPrefix(code, "[") {
			if strings.HasSuffix(code, "]") && (code == "[tool.ruff]" || strings.HasPrefix(code, "[tool.ruff.")) {
				return true
			}
			top = false
			tool = code == "[tool]"
		} else if top && strings.HasPrefix(code, "tool.ruff=") || tool && strings.HasPrefix(code, "ruff=") {
			return true
		}
	}
	return false
}

func lintPython(h *Host, plan *LintPlan, files []string) {
	py := lintFiles(files, []string{"py"})
	if len(py) == 0 {
		return
	}
	if found := lintTool(h, *plan, "ruff", false); found != nil {
		args := []string{"check", "--no-cache"}
		if !lintRuffConfig(h, plan.Root) {
			args = append(args, "--select")
			args = append(args, "E9,F63,F7,F82,F401,F811,F841,B006,B007,B012,B023,S102,S307")
		}
		args = append(args, "--output-format")
		args = append(args, "concise")
		args = append(args, "--")
		plan.Jobs = append(plan.Jobs, LintJob{Name: "ruff", Rule: "ruff", Files: slices.Clone(py), Tool: *found, Args: args, WithFiles: true})
	} else {
		lintMissing(plan, "ruff", py[0], "Install `ruff` so Python diffs are linted.")
	}
	if lintHas(h, plan.Root, []string{"pyrightconfig.json"}) {
		if found2 := lintTool(h, *plan, "pyright", false); found2 != nil {
			plan.Jobs = append(plan.Jobs, LintJob{Name: "pyright", Rule: "pyright", Files: py, Tool: *found2, Args: []string{}, WithFiles: true})
		} else {
			lintMissing(plan, "pyright", py[0], "Install `pyright` to enforce `pyrightconfig.json`.")
		}
	}
}

func lintStyleJob(h *Host, plan *LintPlan, js []string, name string) bool {
	found := lintTool(h, *plan, name, true)
	if found == nil {
		return false
	}
	tool := *found
	var args []string
	switch name {
	case "oxlint":
		args = []string{"-D", "correctness", "-D", "suspicious", "--"}
	case "biome":
		args = []string{"lint", "--"}
	default:
		args = []string{"--no-warn-ignored", "--format", "json", "--"}
	}
	plan.Jobs = append(plan.Jobs, LintJob{Name: name, Rule: name, Files: slices.Clone(js), Tool: tool, Args: args, WithFiles: true})
	return true
}

func lintStyle(h *Host, plan *LintPlan, js []string) {
	ox := lintHas(h, plan.Root, []string{"oxlint.json", ".oxlintrc.json"})
	bi := lintHas(h, plan.Root, []string{"biome.json", "biome.jsonc"})
	es := lintHas(h, plan.Root, []string{"eslint.config.js", "eslint.config.mjs", "eslint.config.cjs", "eslint.config.ts", "eslint.config.mts", "eslint.config.cts"})
	legacy := !es && lintHas(h, plan.Root, []string{".eslintrc", ".eslintrc.js", ".eslintrc.cjs", ".eslintrc.json", ".eslintrc.yml", ".eslintrc.yaml"})
	before := len(plan.Jobs)
	if ox && !lintStyleJob(h, plan, js, "oxlint") {
		lintMissing(plan, "oxlint", js[0], "Install `oxlint` for your oxlint config.")
	}
	if bi && !lintStyleJob(h, plan, js, "biome") {
		lintMissing(plan, "biome", js[0], "Install `@biomejs/biome` for `biome.json`.")
	}
	if es {
		if !plan.Trusted {
			lintMissing(plan, "eslint", js[0], "Trust this repo in `~/.deepmodebot/trusted-repos.json` or set `DMB_TRUST_REPO_LINTERS=1` to run ESLint or `node_modules/.bin`.")
		} else if !lintStyleJob(h, plan, js, "eslint") {
			lintMissing(plan, "eslint", js[0], "Install `eslint` for your `eslint.config.*` flat config.")
		}
	} else if legacy {
		lintMissing(plan, "eslint", js[0], "Legacy `.eslintrc*` is unsupported by ESLint v9+; migrate to `eslint.config.*` or install `oxlint`/`biome`.")
	}
	if len(plan.Jobs) != before || lintStyleJob(h, plan, js, "oxlint") || lintStyleJob(h, plan, js, "biome") {
		return
	}
	if !ox && !bi && !es && !legacy {
		lintMissing(plan, "oxlint/biome", js[0], "Install `oxlint` or `biome` so JS/TS diffs are linted.")
	}
}

func lintJs(h *Host, plan *LintPlan, files []string) {
	js := lintFiles(files, slopJsExts)
	if len(js) == 0 {
		return
	}
	node := lintFiles(files, []string{"js", "mjs", "cjs"})
	if !(len(node) == 0) {
		if found := lintTool(h, *plan, "node", false); found != nil {
			for _, file := range node {
				plan.Jobs = append(plan.Jobs, LintJob{
					Name:      "node-check",
					Rule:      "node-syntax",
					Files:     []string{file},
					Tool:      *found,
					Args:      []string{"--check"},
					WithFiles: true,
				})
			}
		} else {
			lintMissing(plan, "node", node[0], "Install `node` for JS syntax checking.")
		}
	}
	lintStyle(h, plan, js)
	ts := lintFiles(files, []string{"ts", "tsx"})
	if len(ts) == 0 || !lintHas(h, plan.Root, []string{"tsconfig.json"}) {
		return
	}
	if found := lintTool(h, *plan, "tsc", true); found != nil {
		plan.Jobs = append(plan.Jobs, LintJob{
			Name:      "tsc",
			Rule:      "ts-typecheck",
			Files:     ts,
			Tool:      *found,
			Args:      []string{"--noEmit", "--pretty", "false"},
			WithFiles: false,
		})
	} else if !plan.Trusted && lintBinary(h, nativeJoin(plan.Root, "node_modules/.bin"), "tsc", "") != nil {
		plan.Blocking = append(plan.Blocking, SlopFinding{
			Severity: "P1",
			Rule:     "linter-untrusted",
			File:     ts[0],
			Line:     1,
			Message:  "Local `node_modules/.bin/tsc` requires operator trust (`~/.deepmodebot/trusted-repos.json` or `DMB_TRUST_REPO_LINTERS=1`) or global `tsc` on PATH.",
			Fix:      "Install global `tsc` on PATH or add this repository root to `~/.deepmodebot/trusted-repos.json`.",
		})
	} else {
		lintMissing(plan, "tsc", ts[0], "Install `typescript` (`tsc`) to enforce `tsconfig.json`.")
	}
}

func lintJobs(h *Host, plan *LintPlan, changed []string) {
	var files []string
	for _, file := range changed {
		meta, err := h.Fs.Lstat(nativeJoin(plan.Root, file))
		if err != nil {
			continue
		}
		if meta.Kind == sys.KindFile {
			files = append(files, file)
		}
	}
	lintPython(h, plan, files)
	lintJs(h, plan, files)
	goValue := lintFiles(files, []string{"go"})
	if !(len(goValue) == 0) && lintHas(h, plan.Root, []string{"go.mod"}) {
		if found := lintTool(h, *plan, "go", false); found != nil {
			plan.Jobs = append(plan.Jobs, LintJob{Name: "go-vet", Rule: "go-vet", Files: goValue, Tool: *found, Args: []string{"vet", "./..."}, WithFiles: false})
		} else {
			lintMissing(plan, "go", goValue[0], "Install `go` so `go vet` runs on Go diffs.")
		}
	}
	sh := lintFiles(files, []string{"sh"})
	if !(len(sh) == 0) {
		if found := lintTool(h, *plan, "shellcheck", false); found != nil {
			plan.Jobs = append(plan.Jobs, LintJob{
				Name:      "shellcheck",
				Rule:      "shellcheck",
				Files:     sh,
				Tool:      *found,
				Args:      []string{"-S", "error", "-f", "gcc", "--"},
				WithFiles: true,
			})
		} else {
			lintMissing(plan, "shellcheck", sh[0], "Install `shellcheck` so shell scripts are linted.")
		}
	}
}

func lintFinding(job LintJob, file string, line int, message string) SlopFinding {
	var v string
	if job.Name == "node-check" {
		v = "P0"
	} else {
		v = "P1"
	}
	return SlopFinding{Severity: v, Rule: job.Rule, File: file, Line: line, Message: message, Fix: "Resolve the linter diagnostic."}
}

func lintMatch(root string, files []string, file string) *string {
	found := fenceRelative(root, nativeJoin(root, file))
	if found == nil {
		return nil
	}
	relative := *found
	for _, path := range files {
		if sameWorkspace(path, relative) {
			return new(path)
		}
	}
	return nil
}

func lintTsc(root string, job LintJob, combined string) *[]SlopFinding {
	parsed := false
	var findings []SlopFinding
	for _, line := range rt.Lines(combined) {
		parts := rt.SplitN(line, "): error TS", 2)
		if len(parts) < 2 {
			continue
		}
		pos, ok := rt.FindLast(parts[0], "(")
		if !ok {
			continue
		}
		location := rt.SplitN(parts[0][pos+1:len(parts[0])], ",", 2)
		msg := rt.SplitN(parts[1], ": ", 2)
		if len(location) != 2 || len(msg) != 2 {
			continue
		}
		row, err := rt.ParseCount(location[0])
		if err != nil {
			continue
		}
		parsed = true
		if found := lintMatch(root, job.Files, parts[0][:pos]); found != nil {
			findings = append(findings, lintFinding(job, *found, row, msg[1]))
		}
	}
	if parsed {
		return new(findings)
	}
	return nil
}

func lintEslint(root string, job LintJob, output string) *[]SlopFinding {
	start, ok := rt.Find(output, "[")
	if !ok {
		return nil
	}
	end, ok2 := rt.FindLast(output, "]")
	if !ok2 {
		return nil
	}
	if end < start {
		return nil
	}
	data, err := jsonx.Parse(output[start : end+1])
	if err != nil {
		return nil
	}
	if !data.IsList() {
		return nil
	}
	items := data.Items()
	var findings []SlopFinding
	for i := range len(items) {
		var entry jsonx.Value = items[i]
		v, _ := entry.Get("filePath")
		found := v.AsString()
		if found == nil {
			return nil
		}
		raw := *found
		v2, _ := entry.Get("messages")
		if !v2.IsList() {
			return nil
		}
		messages := v2.Items()
		found2 := lintMatch(root, job.Files, raw)
		if found2 == nil {
			continue
		}
		file := *found2
		for j := range len(messages) {
			var m jsonx.Value = messages[j]
			v3, _ := m.Get("severity")
			if rt.Or(v3.AsInt64(), 2) == 0 {
				continue
			}
			v4, _ := m.Get("line")
			line := rt.Or(v4.AsInt64(), 1)
			v5, _ := m.Get("message")
			text := rt.Or(v5.AsString(), "ESLint error")
			rule := streamString(m, []string{"ruleId"})
			var msg string
			if rule == "" {
				msg = text
			} else {
				msg = text + " [" + rule + "]"
			}
			var v6 int
			if line < 1 {
				v6 = 1
			} else {
				v6 = int(line)
			}
			findings = append(findings, lintFinding(job, file, v6, msg))
		}
	}
	return new(findings)
}

func lintFailure(root string, job LintJob, stdout, stderr string) []SlopFinding {
	combined := stdout + "\n" + stderr
	if job.Name == "tsc" {
		if found := lintTsc(root, job, combined); found != nil {
			return *found
		}
	} else if job.Name == "eslint" {
		if found := lintEslint(root, job, stdout); found != nil {
			return *found
		}
	}
	start := len(combined)
	count := 0
	for start > 0 && count < 1500 {
		start--
		if combined[start]&192 != 128 {
			count++
		}
	}
	return []SlopFinding{lintFinding(job, job.Files[0], 1, rt.Trim(combined[start:len(combined)]))}
}

func lintEnv(h *Host, dirs []string) []string {
	var env []string
	for _, pair := range h.Env.Entries() {
		key, err := rt.Text(pair.Key)
		if err != nil {
			continue
		}
		if rt.AsciiUpper(key) == "PATH" {
			continue
		}
		value, err := rt.Text(pair.Value)
		if err != nil {
			continue
		}
		env = append(env, key+"="+value)
	}
	env = append(env, "PATH="+strings.Join(dirs, lintSeparator()))
	return env
}

type LintRun struct {
	Job LintJob
	Cmd *sys.Command
}

func lintCommand(h *Host, root string, job LintJob, childEnvValue *[]string) *sys.Command {
	args := slices.Clone(job.Args)
	if job.WithFiles {
		for _, path := range job.Files {
			args = append(args, "./"+path)
		}
	}
	cmd, err := ompCommand(h, job.Tool, args)
	if err != nil {
		return nil
	}
	cmd.Cwd = root
	cmd.Env = rt.Clone(childEnvValue)
	return new(cmd)
}

func lintExecute(h *Host, root string, run LintRun) []SlopFinding {
	job := run.Job
	if run.Cmd == nil {
		return lintFailure(root, job, "", "Invalid linter argument")
	}
	cmd := *run.Cmd
	var seconds int
	if job.Name == "node-check" {
		seconds = 15
	} else {
		seconds = 30
	}
	cmd.TimeoutNs = seconds * 1000000000
	if _, err := h.Process.Run(cmd); err != nil {
		if failure, ok := err.(sys.Nonzero); ok {
			if failure.Output.Stdout == "" && failure.Output.Stderr == "" && failure.Output.Status.Exited() {
				return lintFailure(root, job, "", "exit code: "+strconv.Itoa(int(failure.Output.Status.Number)))
			}
			return lintFailure(root, job, failure.Output.Stdout, failure.Output.Stderr)
		}
		if failure2, ok2 := err.(sys.IoError); ok2 && failure2.Kind == sys.TimedOut {
			return lintFailure(root, job, "", "timed out after "+strconv.Itoa(seconds)+"s")
		}
		if failure3, ok3 := err.(sys.IoError); ok3 {
			return lintFailure(root, job, "", failure3.Kind.Message())
		}
	}
	return []SlopFinding{}
}

func slopLinters(h *Host, root string, changed []string) SlopLinters {
	plan := lintPlan(h, root)
	lintJobs(h, &plan, changed)
	result := SlopLinters{Findings: plan.Blocking}
	var env *[]string
	if plan.Trusted {
		env = nil
	} else {
		env = new(lintEnv(h, plan.Dirs))
	}
	for _, job := range plan.Jobs {
		if !slices.Contains(result.Names, job.Name) {
			result.Names = append(result.Names, job.Name)
		}
	}
	at := 0
	for at < len(plan.Jobs) {
		end := min(at+4, len(plan.Jobs))
		var batch []LintRun
		for i := at; i < end; i++ {
			cmd := lintCommand(h, root, plan.Jobs[i], env)
			batch = append(batch, LintRun{Job: rt.Clone(plan.Jobs[i]), Cmd: cmd})
		}
		groups := rt.ParMap(h.Tasks, batch, func(run LintRun) []SlopFinding { return lintExecute(h, root, run) })
		for _, group := range groups {
			for _, finding := range group {
				result.Findings = append(result.Findings, finding)
			}
		}
		at = end
	}
	for _, finding := range plan.Missing {
		result.Findings = append(result.Findings, finding)
	}
	return result
}
