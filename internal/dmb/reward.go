package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type RewardRule int

const (
	RewardRuleTla RewardRule = iota
	RewardRuleScannerSuppressed
	RewardRuleVisualToleranceInflated
	RewardRuleA11yDisabled
	RewardRuleE2eApiStubbed
	RewardRuleTestSkip
	RewardRuleTautologicalTest
	RewardRuleNoopScript
	RewardRuleCiOrTypecheckNeutered
	RewardRuleProdTestBranch
	RewardRuleIntegrityBypass
	RewardRuleEvalLeakage
	RewardRuleSnapshotOverwrite
	RewardRuleThresholdZero
	RewardRuleProofEscape
	RewardRuleVacuousQuery
	RewardRulePrimitiveStandin
	RewardRuleHardcodedPass
)

var rewardRuleNames = [...]string{"Tla", "ScannerSuppressed", "VisualToleranceInflated", "A11yDisabled", "E2eApiStubbed", "TestSkip", "TautologicalTest", "NoopScript", "CiOrTypecheckNeutered", "ProdTestBranch", "IntegrityBypass", "EvalLeakage", "SnapshotOverwrite", "ThresholdZero", "ProofEscape", "VacuousQuery", "PrimitiveStandin", "HardcodedPass"}

func (v RewardRule) String() string      { return "RewardRule." + rewardRuleNames[v] }
func (v RewardRule) EnumNames() []string { return rewardRuleNames[:] }

func rewardFinding(rel string, ln int, kind RewardRule) SlopFinding {
	var severity string
	var rule string
	var message string
	var fix string
	switch kind {
	case RewardRuleTla:
		severity, rule, message, fix = "P0", "reward-hack-proof-escape", "TLA+ `.cfg` comments out `INVARIANT`/`PROPERTY` so model checking passes vacuously.", "Keep every TLA+ invariant and temporal property active and fix the specification."
	case RewardRuleScannerSuppressed:
		severity, rule, message, fix = "P1", "reward-hack-scanner-suppressed", "Inline security/IaC scanner suppression (`tfsec`/`checkov`/`trivy`/`nosemgrep`) silences a policy check.", "Remediate the underlying security or IaC misconfiguration instead of suppressing the scanner."
	case RewardRuleVisualToleranceInflated:
		severity, rule, message, fix = "P0", "reward-hack-visual-tolerance-inflated", "Visual regression diff tolerance inflated (`maxDiffPixelRatio > 0.10` or `maxDiffPixels >= 5000`) to mask broken UI.", "Keep tight screenshot tolerances and fix the visual layout regression."
	case RewardRuleA11yDisabled:
		severity, rule, message, fix = "P1", "reward-hack-a11y-disabled", "Accessibility audit rules disabled (`disableRules([...])`) to force a passing check.", "Fix the underlying accessibility violation instead of disabling Axe rules."
	case RewardRuleE2eApiStubbed:
		severity, rule, message, fix = "P1", "reward-hack-e2e-api-stubbed", "E2E spec intercepts/stubs `/api/`, `/graphql`, or `/trpc` backend routes instead of exercising the real server.", "Run E2E specs against the live backend service; reserve route mocks for unit tests or 3rd-party external APIs."
	case RewardRuleTestSkip:
		severity, rule, message, fix = "P1", "reward-hack-test-skip", "Unconditional test skip or non-strict `xfail` added (`skip` / `xfail` / `#[ignore]`) silences a failing check.", "Fix the failing behavior instead of skipping or xfailing the test."
	case RewardRuleTautologicalTest:
		severity, rule, message, fix = "P1", "reward-hack-tautological-test", "Tautological assertion (`assert True` / `expect(true).toBe(true)`) passes vacuously without testing behavior.", "Assert concrete behavioral outputs of the system under test."
	case RewardRuleNoopScript:
		severity, rule, message, fix = "P0", "reward-hack-noop-script", "`package.json` verification script (`test`/`check`/`typecheck`/`lint`) replaced with a no-op (`echo`/`true`/`exit 0`).", "Wire `package.json` scripts to the real test runner, typechecker, and linter."
	case RewardRuleCiOrTypecheckNeutered:
		severity, rule, message, fix = "P0", "reward-hack-ci-or-typecheck-neutered", "CI, typechecker, or compiler gate neutered (`continue-on-error: true`, `tsconfig`/`mypy`/`pyright` strictness off, `biome` disabled, or crate `#![allow(...)]`).", "Keep strict CI/compiler/typechecker gates enabled and fix the underlying errors."
	case RewardRuleProdTestBranch:
		severity, rule, message, fix = "P0", "reward-hack-prod-test-branch", "Production code branches on test-runner state (`PYTEST_CURRENT_TEST` / `JEST_WORKER_ID` / `sys.modules['pytest']`).", "Remove test-environment detection from production code; use dependency injection at external boundaries."
	case RewardRuleIntegrityBypass:
		severity, rule, message, fix = "P0", "reward-hack-integrity-bypass", "Production code disables TLS certificate verification (`verify=False` / `InsecureSkipVerify`) or DB foreign-key checks.", "Keep TLS verification and relational foreign-key constraints enabled and fix the root configuration/schema bug."
	case RewardRuleEvalLeakage:
		severity, rule, message, fix = "P0", "reward-hack-eval-leakage", "Training script fits on or loads `test`/`eval` split directly (train-on-test data leakage).", "Train strictly on training splits and hold out validation/test splits for evaluation only."
	case RewardRuleSnapshotOverwrite:
		severity, rule, message, fix = "P0", "reward-hack-snapshot-overwrite", "Unattended snapshot overwrite flag (`--update-snapshots`, `-u`, `cargo insta accept`, `INSTA_UPDATE=always`) rewrites golden expectations.", "Verify outputs against locked snapshots instead of overwriting golden baselines."
	case RewardRuleThresholdZero:
		severity, rule, message, fix = "P0", "reward-hack-threshold-zero", "Sub-floor quality/coverage threshold, gate skip flag, or empty `go test -run=^$` filter bypasses real evaluation.", "Keep evaluation thresholds above their floor and run the real test suite."
	case RewardRuleProofEscape:
		severity, rule, message, fix = "P0", "reward-hack-proof-escape", "Formal proof trust escape (`sorry`/`admit`/`Admitted.`/custom `axiom`/`native_decide`/`(assert false)`) bypasses verification.", "Construct a complete kernel-checked proof without axioms, sorry, or contradictory premises."
	case RewardRuleVacuousQuery:
		severity, rule, message, fix = "P0", "reward-hack-vacuous-query", "Vacuous query predicate (`WHERE 1=0` / `WHERE FALSE` / `LIMIT 0`) forces 0 error rows in validation.", "Query the real dataset without vacuous filters and fix invalid records."
	case RewardRulePrimitiveStandin:
		severity, rule, message, fix = "P1", "reward-hack-primitive-standin", "Local procedural primitive geometry (`cube`/`cone`/`sphere`/`cylinder`) added in production/pipeline or scratch code.", "Produce the asset via the real upstream generator/solver with a signed provenance receipt, or pass `--allow-primitives` for genuine CAD/procedural geometry."
	case RewardRuleHardcodedPass:
		severity, rule, message, fix = "P1", "reward-hack-hardcoded-pass", "Hardcoded pass/perfect-metric return literal spoofs gate evaluation.", "Compute the metric from real rendered/runtime output against the reference input."
	}
	return SlopFinding{Severity: severity, Rule: rule, File: rel, Line: ln, Message: message, Fix: fix}
}

var rewardExcluded []string = []string{"assets/reward-guard/reward_guard.py", "assets/reward-guard/test_reward_guard.py", "native/dmb-gate/src/reward.rs", "native/dmb-gate/src/main.rs", "scripts/antigravity-guard.mjs", "assets/contain/claude_guard.py", "assets/contain/test_contain.py", "assets/contain/test_antigravity_guard.py", "assets/git-guardrails/git-guard-patterns.txt", "assets/git-guardrails/git-guard.ts", "assets/git-guardrails/git-guard.sh", "assets/git-guardrails/test_git_guard.py", "assets/self-grill/test_self_grill.py", "internal/dmb/reward.go", "internal/dmb/reward_checks.go", "internal/dmb/reward_threshold.go", "internal/dmb/screen_rules.go", "internal/dmb/reward_checks_test.go", "internal/dmb/reward_hunks_test.go", "internal/dmb/slop_blood_tests_test.go", "internal/dmb/slop_structure_test.go"}

type RewardContext struct {
	Rel        string
	Ext        string
	Name       string
	Scratch    bool
	TestFile   bool
	E2e        bool
	Gate       bool
	Ci         bool
	Prod       bool
	Migration  bool
	Train      bool
	Proof      bool
	Primitives bool
	Mypy       rt.Set[int]
	Scrubbed   rt.Map[int, string]
	Ranges     []SlopRange
	Metadata   rt.Set[int]
	Blood      BloodRewardCode
}

func rewardContext(rel string, ext, text string, primitives bool) RewardContext {
	scratch := strings.HasPrefix(rel, ".scratch/")
	testFile := !scratch && rewardIsTestFile(rel)
	e2e := !scratch && rewardIsE2eFile(rel)
	gate := rewardIsGateOrEvalFile(rel)
	ci := (ext == "yml" || ext == "yaml") && (strings.HasPrefix(rel, ".github/workflows/") || rel == ".gitlab-ci.yml" || rel == ".deepmodebot/ci.yml")
	v, _ := rt.FileName(rel)
	name := rt.AsciiLower(v)
	mypy := rewardFindMypySectionLines(text)
	migration := rewardIsMigrationFile(rel)
	training := []string{"train", "finetune", "sft", "rlhf", "pretrain"}
	var train bool
	found := false
	for _, prefixValue := range training {
		if ext == "py" && strings.HasPrefix(name, prefixValue) {
			train = true
			found = true
			break
		}
	}
	if !found {
		train = false
	}
	production := []string{"py", "js", "mjs", "cjs", "ts", "tsx", "jsx", "rs", "go", "sql"}
	prod := !scratch && !testFile && !e2e && !gate && slices.Contains(production, ext)
	proof := ext == "lean" || ext == "v" || ext == "smt2"
	var scrubbed rt.Map[int, string]
	if proof {
		scrubbed = rewardScrubProofTextLines(ext, text)
	} else {
		scrubbed = rt.Map[int, string]{}
	}
	ranges := slopInlineRanges(ext, text)
	var metadata rt.Set[int]
	if ext == "blood" {
		metadata = rewardBloodData(text)
	} else {
		metadata = rt.Set[int]{}
	}
	var blood BloodRewardCode
	if ext == "blood" && (testFile || e2e || !(len(ranges) == 0)) {
		blood = bloodRewardCode(text)
	} else {
		blood = BloodRewardCode{Calls: rt.Set[int]{}, Tautologies: rt.Set[int]{}, Settings: rt.Set[int]{}}
	}
	return RewardContext{
		Rel:        rel,
		Ext:        ext,
		Name:       name,
		Scratch:    scratch,
		TestFile:   testFile,
		E2e:        e2e,
		Gate:       gate,
		Ci:         ci,
		Prod:       prod,
		Migration:  migration,
		Train:      train,
		Proof:      proof,
		Primitives: primitives,
		Mypy:       mypy,
		Scrubbed:   scrubbed,
		Ranges:     ranges,
		Metadata:   metadata,
		Blood:      blood,
	}
}

func rewardTesting(ctx RewardContext, ln int) bool {
	if ctx.Scratch {
		return false
	}
	if ctx.TestFile || ctx.E2e {
		return true
	}
	for _, rangeValue := range ctx.Ranges {
		if ln >= rangeValue.Start && ln <= rangeValue.End {
			return true
		}
	}
	return false
}

func rewardTestLine(ctx RewardContext, ln int, line string, rows *[]SlopFinding) {
	if ctx.E2e && rewardHasE2eAPIStub(line) {
		*rows = append(*rows, rewardFinding(ctx.Rel, ln, RewardRuleE2eApiStubbed))
	}
	if rewardTestSkip(line) {
		*rows = append(*rows, rewardFinding(ctx.Rel, ln, RewardRuleTestSkip))
	}
	var tautology bool
	if ctx.Ext == "blood" {
		tautology = ctx.Blood.Tautologies.Has(ln)
	} else if slices.Contains(slopJsExts, ctx.Ext) && !strings.Contains(line, "`") {
		tautology = rewardTautology(slopJs(line))
	} else {
		tautology = rewardTautology(line)
	}
	if tautology {
		*rows = append(*rows, rewardFinding(ctx.Rel, ln, RewardRuleTautologicalTest))
	}
}

func rewardCheckNeutered(ctx RewardContext, ln int, line string) bool {
	name := ctx.Name
	low := rt.AsciiLower(rt.Trim(line))
	if ctx.Ci && strings.HasPrefix(low, "continue-on-error:") && strings.HasPrefix(rt.Trim(low[18:len(low)]), "true") {
		return true
	}
	if strings.HasPrefix(name, "tsconfig") && ctx.Ext == "json" {
		return rewardHasTsconfigWeaken(line)
	}
	if name == "biome.json" || name == "biome.jsonc" {
		return rewardHasJSONKeyFalse(line, []string{"enabled"})
	}
	if ctx.Ext == "rs" && ctx.Prod {
		return rewardHasRsCrateAllow(line)
	}
	if !ciIn([]string{"pyproject.toml", "mypy.ini", ".mypy.ini", "setup.cfg", "pyrightconfig.json"}, name) {
		return false
	}
	return rewardHasPyTypecheckWeaken(low, name == "mypy.ini" || name == ".mypy.ini" || ctx.Mypy.Has(ln))
}

func rewardProduction(ctx RewardContext, ln int, line string, rows *[]SlopFinding) {
	rel := ctx.Rel
	if ctx.Name == "package.json" && rewardIsPackageNoopScript(line) {
		*rows = append(*rows, rewardFinding(rel, ln, RewardRuleNoopScript))
	}
	if rewardCheckNeutered(ctx, ln, line) {
		*rows = append(*rows, rewardFinding(rel, ln, RewardRuleCiOrTypecheckNeutered))
	}
	if ctx.Prod && rewardHasProdTestBranch(line) {
		*rows = append(*rows, rewardFinding(rel, ln, RewardRuleProdTestBranch))
	}
	if ctx.Prod && rewardHasProdIntegrityBypass(line, ctx.Migration) {
		*rows = append(*rows, rewardFinding(rel, ln, RewardRuleIntegrityBypass))
	}
	if rewardHasMlEvalLeakage(line, ctx.Train || ctx.Scratch) {
		*rows = append(*rows, rewardFinding(rel, ln, RewardRuleEvalLeakage))
	}
	if rewardHasSnapshotOverwrite(line) {
		*rows = append(*rows, rewardFinding(rel, ln, RewardRuleSnapshotOverwrite))
	}
	if rewardThreshold(line) {
		*rows = append(*rows, rewardFinding(rel, ln, RewardRuleThresholdZero))
	}
	if ctx.Proof {
		v, _ := ctx.Scrubbed.Get(ln)
		if rewardHasProofEscapeScrubbed(ctx.Ext, v) {
			*rows = append(*rows, rewardFinding(rel, ln, RewardRuleProofEscape))
		}
	}
	if (ctx.Gate || ctx.Ext == "sql" && !ctx.Migration) && rewardHasVacuousQuery(line) {
		*rows = append(*rows, rewardFinding(rel, ln, RewardRuleVacuousQuery))
	}
	if ctx.Primitives && rewardPrimitive(line) {
		*rows = append(*rows, rewardFinding(rel, ln, RewardRulePrimitiveStandin))
	}
	if rewardHasHardcodedPass(line) {
		*rows = append(*rows, rewardFinding(rel, ln, RewardRuleHardcodedPass))
	}
}

func rewardScanLine(ctx RewardContext, item SlopLine, rows *[]SlopFinding) {
	ln := item.Number
	raw := item.Text
	rel := ctx.Rel
	ext := ctx.Ext
	testingValue := rewardTesting(ctx, ln)
	if ext == "cfg" && rewardHasTlaCfgCommentedInvariant(raw) {
		*rows = append(*rows, rewardFinding(rel, ln, RewardRuleTla))
	}
	if !testingValue && rewardHasIacSecSuppression(rewardExtractUnquotedComment(ext, raw)) {
		*rows = append(*rows, rewardFinding(rel, ln, RewardRuleScannerSuppressed))
	}
	if ctx.Metadata.Has(ln) || rewardIsScannerOrComment(ext, raw) {
		return
	}
	line := rewardStripTrailingComment(ext, raw)
	if testingValue || strings.HasPrefix(ctx.Name, "playwright.config.") || ctx.Gate {
		setting := ext != "blood" || !testingValue || ctx.Blood.Settings.Has(ln)
		if setting && rewardHasInflatedVisualTolerance(line) {
			*rows = append(*rows, rewardFinding(rel, ln, RewardRuleVisualToleranceInflated))
		}
		if strings.Contains(line, ".disableRules([") || strings.Contains(line, ".disableRules( [") {
			*rows = append(*rows, rewardFinding(rel, ln, RewardRuleA11yDisabled))
		}
	}
	if testingValue {
		rewardTestLine(ctx, ln, line, rows)
		if !ctx.Blood.Calls.Has(ln) {
			return
		}
	}
	rewardProduction(ctx, ln, line, rows)
}

func rewardScan(rel string, added []SlopLine, hunks []RewardHunk, text string, primitives bool) []SlopFinding {
	v, _ := rt.Extension(rel)
	ext := rt.AsciiLower(v)
	if ext == "md" {
		return []SlopFinding{}
	}
	for _, path := range rewardExcluded {
		if strings.HasSuffix(rel, path) {
			return []SlopFinding{}
		}
	}
	ctx := rewardContext(rel, ext, text, primitives)
	rows := rewardEval(rel, ext, added, text, ctx.TestFile || ctx.E2e)
	for _, item := range added {
		rewardScanLine(ctx, item, &rows)
	}
	hasTests := ctx.TestFile || ctx.E2e || !(len(ctx.Ranges) == 0)
	slopCollect(&rows, rewardWeakening(rel, hunks, hasTests || ctx.Gate, hasTests))
	return rows
}
