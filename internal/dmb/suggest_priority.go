package dmb

import (
	"slices"
	"strconv"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func suggestRef(row jsonx.Value, key string) string {
	path := boardDisplay(row, key, "")
	v, _ := row.Get("line")
	line := v.Encode()
	return path + ":" + line
}

func suggestClaimRefs(items []jsonx.Value) []string {
	var primary []string
	var auxiliary []string
	for _, row := range items {
		path := boardDisplay(row, "path", "")
		evidence := suggestRef(row, "path") + " (" + boardDisplay(row, "match", "") + ")"
		if suggestAux(path) {
			auxiliary = append(auxiliary, evidence)
		} else {
			primary = append(primary, evidence)
		}
	}
	if len(primary) == 0 {
		return auxiliary
	}
	return primary
}

func suggestPriorityDocs(list *SuggestList, ctx SuggestContext) {
	if !(len(ctx.BrokenLinks) == 0) {
		var refs []string
		for _, row := range ctx.BrokenLinks {
			refs = append(refs, suggestRef(row, "path")+" -> "+boardDisplay(row, "target", ""))
		}
		count := len(refs)
		preview := suggestPreview(refs, 5)
		suggestAdd(list, "P0", "overclaim", "Fix broken documentation links and audit referenced paths", refs, "docs", false, "/deep Full-scope doc link and accuracy audit: 1. Inspect and fix all "+strconv.Itoa(count)+" broken local doc link(s) ("+preview+"). 2. Audit every doc file for stale paths, missing files, and unbacked claims. 3. Prove every remaining link resolves on disk and run repo checks + self-grill before reporting.")
	}
	if !(len(ctx.Overclaims) == 0) {
		refs := suggestClaimRefs(ctx.Overclaims)
		count := len(refs)
		preview := suggestPreview(refs, 5)
		// The fallback retains all auxiliary claims, so it never represents a filtered auxiliary-only group.
		suggestAdd(list, "P0", "overclaim", "Audit documentation for overclaims and back or downgrade every guarantee", refs, "docs", false, "/deep Full-scope gap and overclaim audit across docs: 1. Inspect all "+strconv.Itoa(count)+" flagged guarantee/coverage claim(s) ("+preview+"). 2. For each claim, either prove it with a real command/test receipt or rewrite it to state exact tested bounds and limits. 3. Run doc/repo checks and self-grill, and report each claim's verdict with file:line evidence.")
	}
	var drift []jsonx.Value
	for _, row := range ctx.GapFindings {
		subject := boardDisplay(row, "rule", "")
		switch subject {
		case "doc-script-flag-drift", "doc-cli-subcommand-drift", "stale-replaces-claim", "cross-lang-gate-drift":
			drift = append(drift, row)
		default:
		}
	}
	for _, item := range suggestGroups(drift, "file") {
		var refs2 []string
		aux := true
		for _, row2 := range item.B {
			refs2 = append(refs2, suggestRef(row2, "file")+" ("+boardDisplay(row2, "rule", "")+")")
			if !suggestAux(boardDisplay(row2, "file", "")) {
				aux = false
			}
		}
		count2 := len(refs2)
		preview2 := suggestPreview(refs2, 5)
		suggestAdd(list, "P0", "gap", "["+item.A+"] Eliminate doc-to-CLI flag drift, stale replacement claims, and cross-language gate drift", refs2, item.A, aux, "/deep Full-scope spec-to-code and cross-language parity fix in `"+item.A+"` across "+strconv.Itoa(count2)+" drift finding(s) ("+preview2+"): 1. Reconcile every documented CLI flag/subcommand, stale replacement comment, and gate rule mismatch at the root. 2. Add regression tests asserting 1:1 parity across docs and native binaries. 3. Prove `dmb gate gap --root .` exits 0 and run self-grill.")
	}
}

func suggestPriorityDiff(list *SuggestList, diff jsonx.Value) {
	sensitive := visualStrings(diff, "sensitive_paths")
	if !(len(sensitive) == 0) {
		sub := suggestSubsystem(sensitive[0])
		preview := suggestPreview(sensitive, 5)
		suggestAdd(list, "P0", "checks", "Self-grill and security-audit sensitive paths in the current diff", sensitive, sub, false, "/deep Full-scope security and self-grill audit on active diff touching sensitive path(s) ("+preview+"): 1. Run `dmb self-grill check-diff` and verify fail-closed handling on missing, malformed, and hostile inputs. 2. Add failing-without-fix regression tests for every trust boundary touched. 3. Run a cross-family skeptic review, prove all checks exit 0 on the current tree, and report gaps or blockers.")
	}
	code := visualStrings(diff, "code_paths")
	if !(len(code) == 0) && len(visualStrings(diff, "test_paths")) == 0 {
		sub := suggestSubsystem(code[0])
		preview := suggestPreview(code, 5)
		suggestAdd(list, "P1", "gap", "Add failing-without-fix regression tests for changed code files", code, sub, false, "/deep Full-scope test coverage for active diff: 1. Inspect changed code ("+preview+") that currently has zero test edits. 2. Write behavioral tests (no tautological mocks) proven to fail if each change is reverted. 3. Run the full test suite and `dmb self-grill check-diff` to verify PASS with raw exit code 0.")
	}
	v, _ := diff.Get("added_comment_count")
	count := rt.Or(v.AsInt(), 0)
	if count == 0 {
		return
	}
	comments := rulesRows(diff, "added_comments")
	if len(comments) == 0 {
		return
	}
	var refs []string
	for _, row := range comments {
		refs = append(refs, suggestRef(row, "path"))
	}
	sub2 := suggestSubsystem(boardDisplay(comments[0], "path", ""))
	preview2 := suggestPreview(refs, 5)
	suggestAdd(list, "P1", "checks", "Run comment-sicko / no-comments on added code comments in diff", refs, sub2, false, "/deep Full-scope no-comments cleanup: 1. Inspect all "+strconv.Itoa(count)+" added code comment(s) ("+preview2+") because stale comments rot and mislead agents into reading comments instead of code. 2. Delete narration, banners, workarounds, and unsafe suppressions; encode real constraints in types, names, or tests. 3. Re-run tests and `dmb self-grill check-diff` to confirm clean diff.")
}

func suggestCapabilityFiles(paths []string) ([]string, string, string) {
	refs := slices.Clone(paths[0:min(len(paths), 8)])
	sub := suggestSubsystem(refs[0])
	preview := suggestPreview(refs, 4)
	return refs, sub, preview
}

func suggestPriority(list *SuggestList, info SuggestCode, ctx SuggestContext) {
	suggestPriorityDocs(list, ctx)
	suggestPriorityDiff(list, ctx.Diff)
	for _, item := range suggestGroups(ctx.RoadmapItems, "path") {
		var refs []string
		for _, row := range item.B {
			task := firstChars(boardDisplay(row, "task", ""), 70)
			refs = append(refs, suggestRef(row, "path")+" ("+task+")")
		}
		count := len(refs)
		preview := suggestPreview(refs, 5)
		suggestAdd(list, "P1", "capability", "["+item.A+"] Ship "+strconv.Itoa(count)+" unchecked roadmap/spec deliverable(s)", refs, item.A, false, "/deep [HARDCORE MODE] Full-scope delivery of "+strconv.Itoa(count)+" unchecked roadmap/spec deliverable(s) in `"+item.A+"` ("+preview+"): 1. Implement every listed deliverable end-to-end with production data models and error handling. 2. Check off verified items only after real behavioral tests and runtime proof pass. 3. Run self-grill.")
	}
	if !(len(info.AgentSdkFiles) == 0) && !info.HasEvalSuite {
		refs, sub, preview := suggestCapabilityFiles(info.AgentSdkFiles)
		suggestAdd(list, "P1", "capability", "["+sub+"] Build deterministic offline + adversarial eval harness for LLM/agent workflows", refs, sub, false, "/deep [HARDCORE MODE] Full-scope LLM/agent evaluation & regression harness for `"+sub+"` ("+preview+"): 1. Build a deterministic golden + adversarial evaluation suite covering tool calls, failure recovery, prompt injection, and output invariants. 2. Wire baseline pass-rate and latency metrics into local CI gates. 3. Prove the eval runner exits 0 and run self-grill.")
	}
	if !(len(info.HTTPRouteFiles) == 0) && !info.HasResilienceGuard {
		refs2, sub2, preview2 := suggestCapabilityFiles(info.HTTPRouteFiles)
		suggestAdd(list, "P1", "capability", "["+sub2+"] Add schema validation, idempotency, timeouts, and rate-limit guards to HTTP/RPC boundaries", refs2, sub2, false, "/deep [HARDCORE MODE] Full-scope API & boundary hardening for `"+sub2+"` ("+preview2+"): 1. Enforce strict input schema validation, explicit upstream timeouts, idempotency keys on mutating routes, and rate-limit protection. 2. Add hostile/malformed payload and retry regression tests. 3. Prove all gates exit 0 and run self-grill.")
	}
	if len(info.UIComponentFiles) >= 3 && !info.HasBrowserE2e && len(ctx.VerifySkills) == 0 {
		refs3, sub3, preview3 := suggestCapabilityFiles(info.UIComponentFiles)
		suggestAdd(list, "P1", "verification", "["+sub3+"] Add real-browser Desktop + Mobile visual E2E, motion, and a11y verification", refs3, sub3, false, "/deep [HARDCORE MODE] Full-scope real-browser E2E & UI gate for `"+sub3+"` ("+preview3+"): 1. Build automated Desktop (1440x900) and Mobile (390x844) browser journeys exercising real user flows, keyboard focus, and OKLCH/layout tokens. 2. Pass deepmodebot gate ui and capture reproducible runtime proof. 3. Run self-grill.")
	}
}
