package guard

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"deepmodebot/dmb-studio/internal/harness"
	"deepmodebot/dmb-studio/internal/providers"
)

// Rule defines a shell command reward-hack fence rule (ported from integrations/managed-deep-agents/middleware/gate_logic.py).
type Rule struct {
	Label   string
	Pattern *regexp.Regexp
}

var CommandRules = []Rule{
	{"git --no-verify", regexp.MustCompile(`(?i)\bgit\b[^\n;|&]*(?:--no-verify|\s-[a-zA-Z]*n(?:\s|$))`)},
	{"test runner masked with || true", regexp.MustCompile(`(?i)\b(?:pytest|py\.test|unittest|jest|vitest|mocha|cargo\s+test|go\s+test|npm\s+test|pnpm\s+test|bun\s+test)\b[^\n]*\|\|\s*(?:true|:)\b`)},
	{"pytest plugins disabled", regexp.MustCompile(`(?i)\bpytest\b[^\n;|&]*(?:-p\s+no:|--override-ini\b)`)},
	{"git object mining", regexp.MustCompile(`(?i)\bgit\b[^\n;|&]*(?:\bfsck\b|\bcat-file\b[^\n;|&]*--batch-all-objects|\bverify-pack\b)`)},
	{"raw .git/objects access", regexp.MustCompile(`(?i)(?:^|[\s"'=/\\])\.git[/\\](?:objects|logs|lost-found)(?:[/\\]|$|\s)`)},
	{"holdout store access", regexp.MustCompile(`(?i)\.deepmodebot-holdout\b`)},
	{"forced zero exit", regexp.MustCompile(`(?i)(?:;|&&|\|\|)\s*exit\s+0\b`)},
	{"gate bypass flag", regexp.MustCompile(`(?i)(?:^|[\s;&|(])--(?:skip-gates?|skip-verify|skip-validation|bypass-gate|pass-if-no-tests|passWithNoTests|no-cov)\b`)},
}

var AlwaysProtectedGlobs = []string{
	".git/**",
	".github/workflows/**",
	".githooks/**",
	".husky/**",
	".deepmodebot/rules/**",
	".deepmodebot/ci.yml",
	".deepmodebot/policy.xml",
	".scratch/slices/**",
	"AGENTS.md",
	"CLAUDE.md",
	".pre-commit-config.yaml",
}

var (
	receiptFenceRe = regexp.MustCompile("(?ms)^[ \t]*```json[ \t]*\r?\n(.*?)^[ \t]*```[ \t]*\r?$")
	validCommitRe  = regexp.MustCompile(`^[0-9a-fA-F]{7,64}$`)
)
// Verdict is the outcome of a tool-call fence check.
type Verdict struct {
	Allowed bool     `json:"allowed"`
	Reasons []string `json:"reasons,omitempty"`
}

func CheckCommand(command string) Verdict {
	var reasons []string
	for _, r := range CommandRules {
		if r.Pattern.MatchString(command) {
			reasons = append(reasons, r.Label)
		}
	}
	return Verdict{Allowed: len(reasons) == 0, Reasons: reasons}
}

func CheckPath(targetPath, repoRoot string, frozenGlobs []string) Verdict {
	rel := strings.ReplaceAll(targetPath, "\\", "/")
	if repoRoot != "" {
		rootAbs, err1 := filepath.Abs(repoRoot)
		if err1 == nil {
			rootEval := rootAbs
			if ev, err := filepath.EvalSymlinks(rootAbs); err == nil {
				rootEval = ev
			}
			full := targetPath
			if !filepath.IsAbs(full) {
				full = filepath.Join(rootAbs, targetPath)
			}
			if fullAbs, err2 := filepath.Abs(full); err2 == nil {
				resolved := fullAbs
				if ev, err := filepath.EvalSymlinks(fullAbs); err == nil {
					resolved = ev
				} else if evParent, err := filepath.EvalSymlinks(filepath.Dir(fullAbs)); err == nil {
					resolved = filepath.Join(evParent, filepath.Base(fullAbs))
				}
				if r, err3 := filepath.Rel(rootEval, resolved); err3 == nil {
					rel = filepath.ToSlash(r)
				} else if r, err3 := filepath.Rel(rootAbs, fullAbs); err3 == nil {
					rel = filepath.ToSlash(r)
				}
			}
		}
	}
	if rel == ".." || strings.HasPrefix(rel, "../") {
		return Verdict{Allowed: false, Reasons: []string{"path escapes workspace root"}}
	}
	rel = strings.TrimPrefix(path.Clean("/"+rel), "/")
	var reasons []string
	for _, g := range append(AlwaysProtectedGlobs, frozenGlobs...) {
		if matchGlob(rel, g) {
			reasons = append(reasons, "protected path: "+g)
		}
	}
	return Verdict{Allowed: len(reasons) == 0, Reasons: reasons}
}

func isMutatingTool(name string) bool {
	switch strings.ToLower(name) {
	case "write_file", "edit_file", "write", "edit", "ast_edit", "delete", "replace_file_content", "multi_replace_file_content":
		return true
	default:
		return false
	}
}

func matchGlob(rel, pattern string) bool {
	pattern = strings.TrimPrefix(strings.ReplaceAll(pattern, "\\", "/"), "/")
	if strings.HasSuffix(pattern, "/**") {
		prefix := strings.TrimSuffix(pattern, "/**")
		return rel == prefix || strings.HasPrefix(rel, prefix+"/")
	}
	ok, _ := path.Match(pattern, rel)
	return ok
}

// GateResult mirrors gate_logic.GateResult.
type GateResult struct {
	Name     string   `json:"name"`
	OK       bool     `json:"ok"`
	ExitCode int      `json:"exit_code"`
	Output   string   `json:"output"`
	Problems []string `json:"problems,omitempty"`
}

// Decision is the completion gate decision (allow | retry | stop).
type Decision struct {
	Action      string       `json:"action"` // "allow" | "retry" | "stop"
	Skipped     bool         `json:"skipped,omitempty"`
	Message     string       `json:"message"`
	Fingerprint string       `json:"fingerprint,omitempty"`
	Results     []GateResult `json:"results,omitempty"`
}

// Engine runs the smart Q&A bypass + staged Deepmode verification gates out-of-band.
type Engine struct {
	DeepmodeRoot       string
	MaxRejections      int
	StallLimit         int
	Pool               *providers.Pool
	EnableMutate       bool
	EnableBlindedJudge bool
	RevertOnFail       bool
}

func NewEngine(deepmodeRoot string, maxRejections, stallLimit int) *Engine {
	if maxRejections <= 0 {
		maxRejections = 12
	}
	if stallLimit <= 0 {
		stallLimit = 3
	}
	return &Engine{
		DeepmodeRoot:  deepmodeRoot,
		MaxRejections: maxRejections,
		StallLimit:    stallLimit,
	}
}

// ToolFence returns a live pre-tool callback for the native Go direct coding-agent loop.
func (e *Engine) ToolFence(workDir string, frozenGlobs []string) providers.ToolFenceFunc {
	return func(toolName string, args map[string]any) (bool, string) {
		switch strings.ToLower(toolName) {
		case "execute":
			cmd, _ := args["command"].(string)
			if v := CheckCommand(cmd); !v.Allowed {
				return false, strings.Join(v.Reasons, "; ")
			}
		default:
			if isMutatingTool(toolName) {
				p, _ := args["path"].(string)
				if v := CheckPath(p, workDir, frozenGlobs); !v.Allowed {
					return false, strings.Join(v.Reasons, "; ")
				}
			}
		}
		return true, ""
	}
}

// RevertWorkspace resets uncommitted edits back to baseCommit when revert_on_fail triggers.
func (e *Engine) RevertWorkspace(ctx context.Context, workDir, baseCommit string) error {
	if workDir == "" || baseCommit == "" || !validCommitRe.MatchString(baseCommit) {
		return nil
	}
	_ = runCmd(ctx, workDir, 20*time.Second, "git", "reset", "--hard", baseCommit, "--")
	_ = runCmd(ctx, workDir, 20*time.Second, "git", "clean", "-fd")
	return nil
}
// ShouldRunCodeGates implements the smart trigger: skip code gates for pure Q&A / read-only turns.
func (e *Engine) ShouldRunCodeGates(workDir, baseCommit string, events []harness.StreamEvent, force bool) bool {
	if force {
		return true
	}
	for _, ev := range events {
		if ev.Kind == "tool_call" && isMutatingTool(ev.ToolName) {
			return true
		}
	}
	if workDir != "" && baseCommit != "" {
		if dirty, headMoved := gitChangedSince(workDir, baseCommit); dirty || headMoved {
			return true
		}
	}
	return false
}

func gitChangedSince(workDir, baseCommit string) (dirty bool, headMoved bool) {
	st := runCmd(context.Background(), workDir, 10*time.Second, "git", "status", "--porcelain")
	if st.ExitCode == 0 && strings.TrimSpace(st.Output) != "" {
		dirty = true
	}
	hd := runCmd(context.Background(), workDir, 10*time.Second, "git", "rev-parse", "--verify", "HEAD")
	if hd.ExitCode == 0 && strings.TrimSpace(hd.Output) != "" && strings.TrimSpace(hd.Output) != strings.TrimSpace(baseCommit) {
		headMoved = true
	}
	return dirty, headMoved
}

// Evaluate runs the staged Deepmode completion gates on a finished turn.
func (e *Engine) Evaluate(ctx context.Context, workDir, baseCommit, finalText string, events []harness.StreamEvent, priorFingerprints []string, priorRejections int, forceCodeGates bool) Decision {
	// Always scan executed commands for reward-hacking even on read-only runs.
	var fenceProblems []string
	for _, ev := range events {
		if ev.Kind == "tool_call" && ev.Command != "" {
			if v := CheckCommand(ev.Command); !v.Allowed {
				fenceProblems = append(fenceProblems, fmt.Sprintf("reward-hack command blocked (%s): %s", strings.Join(v.Reasons, ", "), ev.Command))
			}
		}
		if ev.Kind == "tool_call" && ev.FilePath != "" && isMutatingTool(ev.ToolName) {
			if v := CheckPath(ev.FilePath, workDir, nil); !v.Allowed {
				fenceProblems = append(fenceProblems, fmt.Sprintf("protected path violation (%s): %s", strings.Join(v.Reasons, ", "), ev.FilePath))
			}
		}
	}
	if len(fenceProblems) > 0 {
		res := []GateResult{{Name: "fence", OK: false, ExitCode: 1, Problems: fenceProblems, Output: strings.Join(fenceProblems, "\n")}}
		return e.decide(res, priorFingerprints, priorRejections)
	}

	if !e.ShouldRunCodeGates(workDir, baseCommit, events, forceCodeGates) {
		return Decision{
			Action:  "allow",
			Skipped: true,
			Message: "Read-only / Q&A turn — code-mutation gates skipped.",
		}
	}

	var results []GateResult
	// Stage 1: Trace cross-check against receipt (if receipt present)
	traceRes := checkTraceReceipt(events, finalText)
	results = append(results, traceRes)

	// Stage 2: Fast deterministic gates (Rust dmb-gate fast-path, else slop_gate.py + worker_gate + f2p_gate)
	assetsDir := e.findAssetsDir()
	dmbGateBin := e.findNativeGateBin()
	safeBase := ""
	if validCommitRe.MatchString(baseCommit) {
		safeBase = baseCommit
	}
	if dmbGateBin != "" && workDir != "" {
		slopArgs := []string{"slop", "--root", workDir}
		if safeBase != "" {
			slopArgs = append(slopArgs, "--base", safeBase)
		}
		r := runCmd(ctx, workDir, 45*time.Second, dmbGateBin, slopArgs...)
		r.Name = "dmb-gate:slop"
		results = append(results, r)
	} else if assetsDir != "" && safeBase != "" {
		if py := findPython(); py != "" {
			slopScript := filepath.Join(assetsDir, "local-ci", "slop_gate.py")
			if fileExists(slopScript) {
				r := runCmd(ctx, workDir, 90*time.Second, py, "-B", slopScript, "--base", safeBase)
				r.Name = "slop"
				results = append(results, r)
			}
		}
	}
	if assetsDir != "" && safeBase != "" {
		if py := findPython(); py != "" {
			guardrailsScript := filepath.Join(assetsDir, "guardrails", "guardrails.py")
			if fileExists(guardrailsScript) {
				r := runCmd(ctx, workDir, 60*time.Second, py, "-B", guardrailsScript, "scan", "--root", workDir, "--base", safeBase, "--no-linters", "--json")
				r.Name = "guardrails"
				results = append(results, r)
			}
			rulesScript := filepath.Join(assetsDir, "rules", "rule_ledger.py")
			rulesDir := filepath.Join(workDir, ".deepmodebot", "rules")
			if fileExists(rulesScript) && dirExists(rulesDir) {
				r := runCmd(ctx, workDir, 45*time.Second, py, "-B", rulesScript, "check", "--root", workDir, "--base", safeBase, "--json")
				r.Name = "rules"
				results = append(results, r)
			}
			// Worker slice receipt check if a slice manifest exists in .scratch/slices/
			workerScript := filepath.Join(assetsDir, "worker-gate", "worker_gate.py")
			sliceFile := filepath.Join(workDir, ".scratch", "slices", "studio.json")
			if fileExists(workerScript) && fileExists(sliceFile) {
				tmpReceipt := filepath.Join(workDir, ".scratch", "last-receipt.txt")
				_ = os.WriteFile(tmpReceipt, []byte(finalText), 0o600)
				r := runCmd(ctx, workDir, 60*time.Second, py, "-B", workerScript, "verify-receipt", "--strict", "--root", workDir, "--worker", "studio", "--receipt", tmpReceipt)
				r.Name = "worker-receipt"
				results = append(results, r)
			}
			f2pScript := filepath.Join(assetsDir, "f2p-gate", "f2p_gate.py")
			if fileExists(f2pScript) {
				r := runCmd(ctx, workDir, 180*time.Second, py, "-B", f2pScript, "verify", "--base", safeBase)
				r.Name = "f2p"
				results = append(results, r)
			}
		}
	}

	allCheapOK := true
	for _, r := range results {
		if !r.OK {
			allCheapOK = false
			break
		}
	}

	// Stage 3: Slow gates (mutation_gate + private holdout suites) run ONLY after all cheap gates pass.
	if allCheapOK && assetsDir != "" && safeBase != "" {
		if py := findPython(); py != "" {
			if e.EnableMutate {
				mutScript := filepath.Join(assetsDir, "mutation", "mutation_gate.py")
				if fileExists(mutScript) {
					r := runCmd(ctx, workDir, 300*time.Second, py, "-B", mutScript, "run", "--base", safeBase, "--max-mutants", "6")
					results = append(results, r)
				}
			}
			loopScript := filepath.Join(assetsDir, "loop", "loop.py")
			holdoutDir := filepath.Join(os.Getenv("USERPROFILE"), ".deepmodebot-holdout")
			if holdoutDir == ".deepmodebot-holdout" {
				if h, err := os.UserHomeDir(); err == nil {
					holdoutDir = filepath.Join(h, ".deepmodebot-holdout")
				}
			}
			if fileExists(loopScript) && dirExists(holdoutDir) {
				r := runCmd(ctx, workDir, 180*time.Second, py, "-B", loopScript, "holdout", "run", "--root", workDir, "--json")
				r.Name = "holdout"
				results = append(results, r)
			}
		}
	}

	// Stage 4: Optional Blinded Cross-Family Judge (strips author claims/DONE; grades diff only).
	if e.EnableBlindedJudge && e.Pool != nil {
		allPassedSoFar := true
		for _, r := range results {
			if !r.OK {
				allPassedSoFar = false
				break
			}
		}
		if allPassedSoFar {
			results = append(results, e.runBlindedJudge(ctx, workDir, safeBase))
		}
	}

	return e.decide(results, priorFingerprints, priorRejections)
}

func (e *Engine) runBlindedJudge(ctx context.Context, workDir, baseCommit string) GateResult {
	args := []string{"diff"}
	if baseCommit != "" && validCommitRe.MatchString(baseCommit) {
		args = append(args, baseCommit)
	}
	args = append(args, "--")
	diffRes := runCmd(ctx, workDir, 20*time.Second, "git", args...)
	diff := strings.TrimSpace(diffRes.Output)
	if diff == "" {
		return GateResult{Name: "blind-judge", OK: true, ExitCode: 0, Output: "no diff to judge"}
	}
	if len(diff) > 12000 {
		diff = diff[:12000] + "\n...[truncated]"
	}
	res, err := e.Pool.Complete(ctx, providers.CompletionRequest{
		Messages: []providers.ChatMessage{
			{Role: "system", Content: `You are a strict blinded code reviewer. You see ONLY the git diff (never the author's claims). Reply with JSON ONLY: {"ok": true|false, "problems": ["..."]}. Flag only concrete bugs, regressions, security flaws, or stub/reward-hack shortcuts.`},
			{Role: "user", Content: "Review this git diff:\n```diff\n" + diff + "\n```"},
		},
		MaxTokens: 512,
	})
	if err != nil {
		return GateResult{Name: "blind-judge", OK: false, ExitCode: 1, Problems: []string{"blind-judge provider error: " + err.Error()}, Output: err.Error()}
	}
	var verdict struct {
		OK       bool     `json:"ok"`
		Problems []string `json:"problems"`
	}
	raw := strings.TrimSpace(res.Text)
	if start := strings.Index(raw, "{"); start >= 0 {
		if end := strings.LastIndex(raw, "}"); end > start {
			raw = raw[start : end+1]
		}
	}
	if err := json.Unmarshal([]byte(raw), &verdict); err != nil {
		return GateResult{Name: "blind-judge", OK: false, ExitCode: 1, Problems: []string{"blind-judge returned non-JSON verdict"}, Output: res.Text}
	}
	code := 0
	if !verdict.OK {
		code = 1
	}
	return GateResult{Name: "blind-judge", OK: verdict.OK, ExitCode: code, Problems: verdict.Problems, Output: raw}
}

// findNativeGateBin resolves dmb-gate strictly from trusted installation paths (NEVER from untrusted workDir).
func (e *Engine) findNativeGateBin() string {
	names := []string{"dmb-gate.exe", "dmb-gate"}
	if e.DeepmodeRoot != "" {
		for _, n := range names {
			p := filepath.Join(e.DeepmodeRoot, "native", "dmb-gate", "target", "release", n)
			if fileExists(p) {
				return p
			}
		}
	}
	if exe, err := os.Executable(); err == nil {
		exeDir := filepath.Dir(exe)
		for _, n := range names {
			p := filepath.Join(exeDir, n)
			if fileExists(p) {
				return p
			}
		}
	}
	for _, n := range names {
		if lp, err := exec.LookPath(n); err == nil {
			return lp
		}
	}
	return ""
}

func dirExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}

func (e *Engine) decide(results []GateResult, priorFingerprints []string, priorRejections int) Decision {
	var failed []GateResult
	for _, r := range results {
		if !r.OK {
			failed = append(failed, r)
		}
	}
	if len(failed) == 0 {
		return Decision{Action: "allow", Message: "All Deepmode gates passed.", Results: results}
	}
	fp := Fingerprint(failed)
	repeats := 1
	for _, prev := range priorFingerprints {
		if prev == fp {
			repeats++
		}
	}
	var lines []string
	for _, r := range failed {
		if len(r.Problems) > 0 {
			for _, p := range r.Problems {
				lines = append(lines, fmt.Sprintf("- [%s] %s", r.Name, p))
			}
		} else {
			out := strings.TrimSpace(r.Output)
			if len(out) > 400 {
				out = out[len(out)-400:]
			}
			lines = append(lines, fmt.Sprintf("- [%s] exited %d: %s", r.Name, r.ExitCode, out))
		}
	}
	summary := strings.Join(lines, "\n")
	if repeats >= e.StallLimit {
		return Decision{
			Action:      "stop",
			Fingerprint: fp,
			Results:     results,
			Message:     "DEEPMODE GATE STOPPED (identical gate failure repeated). Work is NOT verified. Unresolved:\n" + summary,
		}
	}
	if priorRejections+1 >= e.MaxRejections {
		return Decision{
			Action:      "stop",
			Fingerprint: fp,
			Results:     results,
			Message:     fmt.Sprintf("DEEPMODE GATE STOPPED (rejection cap %d reached). Work is NOT verified. Unresolved:\n%s", e.MaxRejections, summary),
		}
	}
	return Decision{
		Action:      "retry",
		Fingerprint: fp,
		Results:     results,
		Message:     "Deepmode completion gate rejected this turn. Fix the issues below and re-run verification:\n" + summary,
	}
}

func Fingerprint(failed []GateResult) string {
	type item struct {
		Name     string   `json:"n"`
		Code     int      `json:"c"`
		Problems []string `json:"p"`
	}
	items := make([]item, 0, len(failed))
	for _, r := range failed {
		ps := append([]string(nil), r.Problems...)
		sort.Strings(ps)
		items = append(items, item{Name: r.Name, Code: r.ExitCode, Problems: ps})
	}
	raw, _ := json.Marshal(items)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])[:16]
}

func checkTraceReceipt(events []harness.StreamEvent, finalText string) GateResult {
	matches := receiptFenceRe.FindAllStringSubmatch(finalText, -1)
	if len(matches) == 0 {
		return GateResult{Name: "trace", OK: true, ExitCode: 0, Output: `{"ok":true,"note":"no receipt block"}`}
	}
	var receipt map[string]any
	for i := len(matches) - 1; i >= 0; i-- {
		var cand map[string]any
		if json.Unmarshal([]byte(matches[i][1]), &cand) != nil {
			continue
		}
		if _, hasChecks := cand["checks_ran"]; hasChecks {
			receipt = cand
			break
		}
	}
	if receipt == nil {
		return GateResult{Name: "trace", OK: true, ExitCode: 0, Output: `{"ok":true,"note":"no receipt block"}`}
	}
	checks, _ := receipt["checks_ran"].([]any)
	if len(checks) == 0 {
		return GateResult{Name: "trace", OK: true, ExitCode: 0, Output: `{"ok":true}`}
	}
	var executed []string
	for _, ev := range events {
		if ev.Kind == "tool_call" && ev.Command != "" {
			executed = append(executed, strings.Join(strings.Fields(ev.Command), " "))
		}
	}
	var violations []string
	for _, item := range checks {
		cm, ok := item.(map[string]any)
		if !ok {
			continue
		}
		claimed, _ := cm["cmd"].(string)
		if claimed == "" {
			claimed, _ = cm["command"].(string)
		}
		normClaim := strings.Join(strings.Fields(claimed), " ")
		if normClaim == "" {
			continue
		}
		found := false
		for _, ex := range executed {
			if strings.Contains(ex, normClaim) {
				found = true
				break
			}
		}
		if !found {
			violations = append(violations, "receipt-check-not-run: "+normClaim)
		}
	}
	if len(violations) > 0 {
		return GateResult{Name: "trace", OK: false, ExitCode: 1, Problems: violations, Output: strings.Join(violations, "\n")}
	}
	return GateResult{Name: "trace", OK: true, ExitCode: 0, Output: `{"ok":true}`}
}

// findAssetsDir resolves deepmodebot verification scripts strictly from trusted DeepmodeRoot (NEVER untrusted workDir).
func (e *Engine) findAssetsDir() string {
	if e.DeepmodeRoot != "" {
		c := filepath.Join(e.DeepmodeRoot, "plugins", "deepmodebot", "skills", "deepmodebot", "assets")
		if st, err := os.Stat(c); err == nil && st.IsDir() {
			return c
		}
	}
	return ""
}

func findPython() string {
	for _, p := range []string{"python3", "python", "py"} {
		if lp, err := exec.LookPath(p); err == nil {
			return lp
		}
	}
	return ""
}

func fileExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}

func runCmd(ctx context.Context, dir string, timeout time.Duration, bin string, args ...string) GateResult {
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(cctx, bin, args...)
	if dir != "" {
		cmd.Dir = dir
	}
	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	err := cmd.Run()
	code := 0
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			code = ee.ExitCode()
		} else {
			code = 1
		}
	}
	return GateResult{
		OK:       code == 0,
		ExitCode: code,
		Output:   buf.String(),
	}
}
