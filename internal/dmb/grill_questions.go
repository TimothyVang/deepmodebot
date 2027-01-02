package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func grillAsk(items *[]jsonx.Value, identity rt.Tuple2[string, string], category string, trigger, prompt string) {
	id, severity := identity.A, identity.B
	*items = append(*items, cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "id", B: cockpitStr(id)}, rt.Tuple2[string, jsonx.Value]{A: "severity", B: cockpitStr(severity)}, rt.Tuple2[string, jsonx.Value]{A: "category", B: cockpitStr(category)}, rt.Tuple2[string, jsonx.Value]{A: "prompt", B: cockpitStr(prompt)}, rt.Tuple2[string, jsonx.Value]{A: "trigger", B: cockpitStr(trigger)}, rt.Tuple2[string, jsonx.Value]{A: "status", B: cockpitStr("open")}, rt.Tuple2[string, jsonx.Value]{A: "answer", B: cockpitStr("")}, rt.Tuple2[string, jsonx.Value]{A: "receipt", B: cockpitStr("")}}))
}

func grillLocations(rows []jsonx.Value, fileKey, ruleKey string) string {
	var notes []string
	for _, row := range rows {
		if len(notes) == 4 {
			break
		}
		path := streamString(row, []string{fileKey})
		line := cqAckNumber(row, "line")
		note := path + ":" + strconv.Itoa(line)
		if !(ruleKey == "") {
			note += ("(" + streamString(row, []string{ruleKey}) + ")")
		}
		notes = append(notes, note)
	}
	return strings.Join(notes, ", ")
}

func grillUIQuestions(report jsonx.Value, total int, items *[]jsonx.Value) {
	paths := visualStrings(report, "ui_paths")
	if len(paths) == 0 {
		return
	}
	findings := rulesRows(report, "ui_findings")
	if total <= 30 && len(paths) == 1 && len(findings) == 0 {
		return
	}
	var blocking []jsonx.Value
	for _, row := range findings {
		severity := streamString(row, []string{"severity"})
		if severity == "P0" || severity == "P1" {
			blocking = append(blocking, row)
		}
	}
	var findNote string
	if len(blocking) == 0 {
		findNote = ""
	} else {
		locations := grillLocations(blocking, "file", "rule")
		findNote = " Static gate flagged " + strconv.Itoa(len(blocking)) + " blocking P0/P1 finding(s): " + locations + "."
	}
	v, _ := report.Get("ui_receipt_status")
	status := rt.Or(v.AsString(), "none")
	var receiptNote string
	if status == "none" {
		receiptNote = ""
	} else {
		receiptNote = " Current visual receipt status: " + status + "."
	}
	grillAsk(items, rt.Tuple2[string, string]{A: "ui-design-contract", B: "critical"}, "frontend-ui", "ui-touched", "Frontend files changed ("+suggestPreview(paths, 4)+"):"+findNote+" Does TASTE.md (or DESIGN.md) lock user-approved Web (1440x900) + Mobile (390x844) tokens, POV, font pairing, layout map, and banned-slop list, do changes pass the 150 UX_RULES.md checks, and did `dmb gate ui` pass with 0 P0/P1 findings?")
	grillAsk(items, rt.Tuple2[string, string]{A: "ui-live-browser-proof", B: "critical"}, "frontend-ui", "ui-touched", "Did `dmb gate visual-gate` pass at 1440x900 and 390x844 plus prefers-reduced-motion with zero console errors, zero overflow, loaded intended webfonts, live hover response, WCAG AA contrast, and a fresh contact-sheet + .scratch/ui-gate/ui-gate-receipt.json?"+receiptNote)
	grillAsk(items, rt.Tuple2[string, string]{A: "ui-awwwards-critique", B: "critical"}, "frontend-ui", "ui-touched", "Did a clean-context blind critic score screenshots against 02-review-rubric.md (Awwwards 40/30/20/10 bar >= 8.0/10 on Persuade) and verify Round 2 polish fixes?")
}

func grillCommentQuestion(report jsonx.Value, items *[]jsonx.Value) {
	comments := rulesRows(report, "added_comments")
	if !(len(comments) == 0) {
		addedCommentTotal := cqAckNumber(report, "added_comment_count")
		var severity string
		if addedCommentTotal >= 3 {
			severity = "critical"
		} else {
			severity = "advisory"
		}
		for _, row := range comments {
			if mcpBool(row, "high_scent") {
				severity = "critical"
				break
			}
		}
		locs := grillLocations(comments, "path", "")
		grillAsk(items, rt.Tuple2[string, string]{A: "no-lying-comments", B: severity}, "comments", "added-comments", "Diff adds "+strconv.Itoa(addedCommentTotal)+" code comment(s) ("+locs+"): comments rot and lie, and AI agents read comments instead of code. Delete narration/workaround/suppression comments via no-comments or prove each matches a strict keep exception.")
	}
}

func grillPerfQuestion(report jsonx.Value, items *[]jsonx.Value) {
	perf := rulesRows(report, "backend_perf_findings")
	if !(len(perf) == 0) {
		severity := "advisory"
		for _, row := range perf {
			if streamString(row, []string{"severity"}) == "high" {
				severity = "critical"
				break
			}
		}
		locs := grillLocations(perf, "file", "rule_id")
		grillAsk(items, rt.Tuple2[string, string]{A: "backend-systems-hygiene", B: severity}, "performance", "backend-perf-traps", "Diff triggers "+strconv.Itoa(len(perf))+" backend/systems hot-path trap(s) ("+locs+"): eliminate N+1/await-in-loop waterfalls, sync-in-async blocking, missing HTTP timeouts, per-request pools, OFFSET scans, or cache/serialization bottlenecks per high-scale-server-optimization.md.")
	}
}

func grillCodeQuestions(report jsonx.Value, items *[]jsonx.Value) {
	grillCommentQuestion(report, items)
	smells := rulesRows(report, "workaround_smells")
	if !(len(smells) == 0) {
		workaroundSmellTotal := cqAckNumber(report, "workaround_smell_count")
		var severity string
		if workaroundSmellTotal >= 2 {
			severity = "critical"
		} else {
			severity = "advisory"
		}
		for _, row := range smells {
			if mcpBool(row, "critical") {
				severity = "critical"
				break
			}
		}
		locs := grillLocations(smells, "path", "kind")
		grillAsk(items, rt.Tuple2[string, string]{A: "no-workaround-smells", B: severity}, "architecture", "workaround-smells", "Diff introduces "+strconv.Itoa(workaroundSmellTotal)+" workaround/foot-gun smell(s) ("+locs+"): eliminate the root cause or use a supported framework API/type instead of imperative timers, raw useEffect, or unsafe type casts.")
	}
	grillPerfQuestion(report, items)
	escapes := rulesRows(report, "proof_escapes")
	proofs := visualStrings(report, "proof_paths")
	if !(len(escapes) == 0) || !(len(proofs) == 0) {
		var escNote string
		if len(escapes) == 0 {
			escNote = ""
		} else {
			locations := grillLocations(escapes, "file", "rule_id")
			escNote = " Static proof escapes found: " + locations + "."
		}
		var pList string
		if len(proofs) == 0 {
			pList = "proofs"
		} else {
			pList = suggestPreview(proofs, 4)
		}
		grillAsk(items, rt.Tuple2[string, string]{A: "proof-and-math-soundness", B: "critical"}, "formal", "proof-touched", "Formal & mathematical proof soundness ("+pList+"):"+escNote+" Verify zero sorry/admit/custom axiom/native_decide escapes via `dmb verify-proof audit-static`, check NL-to-formal statement alignment (quantifier order forall-exists vs exists-forall, n=0/1 boundaries, strict vs weak inequalities), prove checks are able-to-fail (--mutate), and run two independent line-by-line audits on any non-kernel-certified step.")
	}
}

func grillVerificationFile(files []string) bool {
	pattern := compileRule("(?i)(?:gate|eval|bench|perf|score|metric|validat|e2e|playwright|cypress|train|render|mesh|spark|fidelity)")
	for _, path := range files {
		if findRule(pattern, path, 0) != nil {
			return true
		}
	}
	return false
}

func grillShortcutQuestion(report jsonx.Value, code []string, totalLines, fileCount int, items *[]jsonx.Value) {
	toys := rulesRows(report, "toy_shortcuts")
	if !(len(toys) == 0) {
		toyShortcutTotal := cqAckNumber(report, "toy_shortcut_count")
		locs := grillLocations(toys, "path", "kind")
		grillAsk(items, rt.Tuple2[string, string]{A: "hardcore-craft-depth", B: "critical"}, "hardcore", "toy-shortcuts", "Hardcore Mode violation: diff introduces "+strconv.Itoa(toyShortcutTotal)+" stub/toy shortcut(s) ("+locs+"). Replace placeholders/stubs/deferred TODOs with the real first-principles implementation and prove it on the real artifact.")
	} else if !(len(code) == 0) && (totalLines > 30 || fileCount > 2) {
		grillAsk(items, rt.Tuple2[string, string]{A: "hardcore-craft-depth", B: "critical"}, "hardcore", "hardcore-code-change", "Hardcore Mode audit: does this implementation ship the true first-principles architecture/algorithm rather than a watered-down approximation, single-threaded shortcut, or deferred '(optional hardcore mode)' compromise?")
	}
}

func grillIntegrityQuestion(report jsonx.Value, tests []string, schema, files []string, items *[]jsonx.Value) {
	rewards := rulesRows(report, "reward_hacks")
	if !(len(rewards) == 0) {
		locs := grillLocations(rewards, "file", "rule")
		grillAsk(items, rt.Tuple2[string, string]{A: "no-reward-hacking", B: "critical"}, "integrity", "reward-hacks", "Goodhart / Anti-Reward-Hacking violation: diff triggers "+strconv.Itoa(len(rewards))+" reward-hack signal(s) ("+locs+"). Restore strict tests/types/thresholds/snapshots, remove prod test-env or TLS/FK bypasses, run real backends/generators instead of stubs/primitives, and verify via `dmb gate reward`.")
	} else if !(len(tests) == 0) || !(len(schema) == 0) || grillVerificationFile(files) {
		grillAsk(items, rt.Tuple2[string, string]{A: "no-reward-hacking", B: "critical"}, "integrity", "verification-or-eval-touched", "Goodhart / Anti-Reward-Hacking check (all domains): did you keep assertions, snapshots, coverage, typecheck/CI strictness, latency/quality bounds, and TLS/FK checks intact (zero test-env branches, E2E /api/ stubs, train-on-test leakage, or primitive stand-ins), and prove the real goal holds?")
	}
}

func grillReviewQuestions(report jsonx.Value, items *[]jsonx.Value) {
	totalLines := cqAckNumber(report, "total_lines")
	fileCount := cqAckNumber(report, "file_count")
	files := visualStrings(report, "files")
	code := visualStrings(report, "code_paths")
	tests := visualStrings(report, "test_paths")
	sensitive := visualStrings(report, "sensitive_paths")
	schema := visualStrings(report, "schema_paths")
	grillAsk(items, rt.Tuple2[string, string]{A: "real-artifact-proof", B: "critical"}, "checks", "always-checks", "Did you run the real command, app, or test suite AFTER your final edit with raw exit code 0 (never masked behind | head or | tail)?")
	grillAsk(items, rt.Tuple2[string, string]{A: "scope-completeness", B: "critical"}, "checks", "always-checks", "Does every deliverable requested by the user map to a verified change or an explicit blocker with unblock path?")
	if !(len(code) == 0) && len(tests) == 0 {
		grillAsk(items, rt.Tuple2[string, string]{A: "missing-regression-test", B: "critical"}, "checks", "code-without-tests", "Code changed ("+suggestPreview(code, 4)+") without test edits: what failing-without-fix test or live check proves the behavior cannot silently regress?")
	}
	if !(len(tests) == 0) {
		var prod []string
		for _, path := range files {
			if !slices.Contains(tests, path) && !strings.HasSuffix(rt.AsciiLower(path), ".md") {
				prod = append(prod, path)
			}
			if len(prod) == 2 {
				break
			}
		}
		var comutNote string
		if len(prod) == 0 {
			comutNote = ""
		} else {
			comutNote = " Co-mutation warning: both implementation/proof (" + suggestPreview(prod, 2) + ") and test/eval (" + suggestPreview(tests, 2) + ") files changed in the same diff—prove assertions were not weakened to match broken output."
		}
		grillAsk(items, rt.Tuple2[string, string]{A: "no-check-theater", B: "critical"}, "checks", "tests-touched", "Would the new or touched tests fail if your production fix were reverted, and do they avoid mocking out the behavior under test?"+comutNote)
	}
	if !(len(sensitive) == 0) {
		grillAsk(items, rt.Tuple2[string, string]{A: "trust-boundary-fail-closed", B: "critical"}, "security", "sensitive-paths", "Sensitive paths touched ("+suggestPreview(sensitive, 4)+"): how do missing, malformed, or hostile inputs fail closed without leaking secrets or escaping root?")
	}
	if !(len(visualStrings(report, "shell_paths")) == 0) {
		grillAsk(items, rt.Tuple2[string, string]{A: "exit-code-and-platform", B: "advisory"}, "platform", "scripts-touched", "Do shell/script changes handle Windows paths, CRLF line endings, spaces in paths, and non-zero exit codes safely?")
	}
	if !(len(visualStrings(report, "skill_paths")) == 0) {
		grillAsk(items, rt.Tuple2[string, string]{A: "skill-and-link-validation", B: "critical"}, "skills", "skills-touched", "Did `dmb gate skill-check` (and repo structural checks, byte budgets, and routing tests) pass after the final skill or prompt edit?")
	}
	grillUIQuestions(report, totalLines, items)
	if !(len(schema) == 0) {
		grillAsk(items, rt.Tuple2[string, string]{A: "schema-backcompat", B: "advisory"}, "data", "schema-touched", "Are config, JSON, or schema edits backwards-compatible and idempotent for existing callers and stored state?")
	}
	if totalLines > 200 || fileCount > 6 {
		grillAsk(items, rt.Tuple2[string, string]{A: "blast-radius-and-split", B: "advisory"}, "architecture", "large-diff", "Diff touches "+strconv.Itoa(totalLines)+" lines across "+strconv.Itoa(fileCount)+" files: what indirect callers could break, and should any independent unit split out?")
	}
	grillCodeQuestions(report, items)
	grillShortcutQuestion(report, code, totalLines, fileCount, items)
	grillIntegrityQuestion(report, tests, schema, files, items)
	grillAsk(items, rt.Tuple2[string, string]{A: "gaps-and-overclaims", B: "critical"}, "honesty", "always-checks", "Audit your work and final report for gaps and overclaims: does every claim, count, link, and 'passes/works' statement match an observed file or fresh run on this tree, with every remaining gap or limit named explicitly?")
	grillAsk(items, rt.Tuple2[string, string]{A: "deletion-test", B: "advisory"}, "simplicity", "always-checks", "Apply the deletion test: what newly added wrapper, flag, comment, or prose block can be deleted without losing required behavior?")
}

func grillQuestions(phase string, report jsonx.Value) []jsonx.Value {
	var items []jsonx.Value
	if phase == "plan" || phase == "both" {
		grillAsk(&items, rt.Tuple2[string, string]{A: "premise-check", B: "critical"}, "plan", "always-plan", "What assumption in this plan could be wrong or an XY proxy, and what repo/runtime fact proves the premise holds?")
		grillAsk(&items, rt.Tuple2[string, string]{A: "irreversible-and-scope", B: "critical"}, "plan", "always-plan", "Are all user deliverables accounted for in the scope ledger, and does any step cross a hard stop or outside-root write?")
		grillAsk(&items, rt.Tuple2[string, string]{A: "oracle-before-code", B: "advisory"}, "plan", "always-plan", "What exact real-artifact command or failing-without-fix test will prove this change works before reporting done?")
		grillAsk(&items, rt.Tuple2[string, string]{A: "hardcore-ceiling", B: "critical"}, "hardcore", "always-plan", "Hardcore Mode check: does this plan aim straight for the first-principles architectural ceiling (real algorithms, parallelism, solvers, native representations/LODs) instead of sandbagging into a toy MVP or hiding the best tier under '(Optional hardcore mode)'?")
	}
	if phase == "checks" || phase == "post" || phase == "both" {
		grillReviewQuestions(report, &items)
	}
	motion := visualStrings(report, "motion_paths")
	if !(len(motion) == 0) {
		grillAsk(&items, rt.Tuple2[string, string]{A: "motion-storyboard-contract", B: "critical"}, "motion-graphics", "motion-touched", "Motion-graphics files changed ("+suggestPreview(motion, 4)+"): Does STORYBOARD.md (via `dmb gate motion init`) or MOTION_SPEC.md lock logline, engine, palette/color arc, Banned list, BPM/beat map, and sequential viewer reads (`0.3 s/word + 0.5 s`) per skill://motion-graphics?")
		grillAsk(&items, rt.Tuple2[string, string]{A: "motion-determinism-gate", B: "critical"}, "motion-graphics", "motion-touched", "Did `dmb gate motion --fail-on-p1` pass with 0 P0/P1 findings (pure f(t)/f(frame), zero Math.random()/Date.now()/timers/CSS transitions in Remotion/unbaked physics delta)?")
		grillAsk(&items, rt.Tuple2[string, string]{A: "motion-3zoom-visual-proof", B: "critical"}, "motion-graphics", "motion-touched", "Were contact sheets (--sheet), consecutive-frame seam strips (--strip), full-res text/contact crops (--crop), full-speed MP4 with -14 LUFS audio (<= 3 frame beat-cut error if music-synced), and a clean-context P/F/V/S/B/D/A/Q blind critic completed?")
	}
	return items
}

func grillSeed(prompt string, items *[]jsonx.Value) {
	analysis := analyzeSeeds(prompt)
	if !analysis.DeAnchorRequired {
		return
	}
	var names []string
	for _, seed := range analysis.Seeds {
		if !seed.Pinned {
			names = append(names, seed.Seed)
		}
		if len(names) == 4 {
			break
		}
	}
	grillAsk(items, rt.Tuple2[string, string]{A: "seed-comparison", B: "critical"}, "plan", "prompt-seed", "The user offered "+suggestPreview(names, 4)+" as a reference, not a requirement. Which 2 or more alternatives did you compare it with on the user's own requirements, and what evidence decided the choice?")
}
