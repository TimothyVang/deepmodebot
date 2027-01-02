package dmb

import (
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type SuggestIssue int

const (
	SuggestIssueSilent SuggestIssue = iota
	SuggestIssuePerformance
	SuggestIssueWorkaround
	SuggestIssueUnwired
	SuggestIssueDebt
)

var suggestIssueNames = [...]string{"Silent", "Performance", "Workaround", "Unwired", "Debt"}

func (v SuggestIssue) String() string      { return "SuggestIssue." + suggestIssueNames[v] }
func (v SuggestIssue) EnumNames() []string { return suggestIssueNames[:] }

func suggestIssueText(issue SuggestIssue, subsys string, count int, preview string) (string, string, string, string) {
	switch issue {
	case SuggestIssueSilent:
		return "P1", "gap", "[" + subsys + "] Replace hollow stub functions and silent swallowed exceptions with real behavior", "/deep [HARDCORE MODE] Full-scope elimination of " + strconv.Itoa(count) + " hollow stub / silent error black-hole(s) in `" + subsys + "` (" + preview + "): 1. Replace every hollow no-op `pass` or empty function body with a complete production implementation or explicit ABC/Protocol contract. 2. Replace broad `except Exception: pass` and `.catch(() => {})` black-holes with narrow error handling and observable failure states. 3. Prove `dmb gate gap --root .` exits 0, add failure-path tests, and run self-grill."
	case SuggestIssuePerformance:
		return "P1", "perf", "[" + subsys + "] Eliminate backend hot-path, database N+1, and high-scale server bottlenecks", "/deep [HARDCORE MODE] Full-scope backend & systems performance optimization in `" + subsys + "` across " + strconv.Itoa(count) + " perf_audit finding(s) (" + preview + "): 1. Load skill://domain-rules/references/high-scale-server-optimization.md and data-structures-and-cache-optimization.md, and capture baseline p50/p95/p99 latency + query counts via `dmb gate bench` or EXPLAIN ANALYZE. 2. Fix every N+1/await-in-loop waterfall, sync-in-async block, missing timeout, per-request pool, OFFSET scan, and framework/serialization bottleneck at the root. 3. Prove `dmb gate perf --fail-on-high` exits 0, verify before/after delta on the real harness, and run self-grill."
	case SuggestIssueWorkaround:
		return "P1", "gardening", "[" + subsys + "] Replace imperative-timer, raw useEffect, or unsafe cast workarounds at the root", "/deep Full-scope root-cause cleanup in `" + subsys + "` for " + strconv.Itoa(count) + " workaround smell(s) (" + preview + "): 1. Eliminate each imperative timer, raw useEffect, or unsafe type cast at the root cause. 2. Add a deterministic lint or type check so the pattern cannot return. 3. Prove behavior with tests and `dmb self-grill check-diff`."
	case SuggestIssueUnwired:
		return "P2", "gap", "[" + subsys + "] Wire orphaned skill/tool scripts into active workflows or prune dead assets", "/deep Full-scope dead-seam audit in `" + subsys + "` for " + strconv.Itoa(count) + " unwired script asset(s) (" + preview + "): 1. Inspect each unreferenced script and either wire it into its owning SKILL.md / CLI dispatcher with end-to-end tests or delete dead code. 2. Prove `dmb gate gap --root .` reports 0 unwired assets and run self-grill."
	case SuggestIssueDebt:
		return "P2", "gardening", "[" + subsys + "] Triage and resolve TODO/FIXME/HACK markers via codebase gardening", "/deep Full-scope codebase gardening in `" + subsys + "` for " + strconv.Itoa(count) + " TODO/FIXME/HACK marker(s) (" + preview + "): 1. Group markers by shared root cause into a pattern buffer instead of patching one by one. 2. Fix valid items, delete obsolete markers/workarounds, and encode recurring rules as lints/types/tests. 3. Prove all tests pass and run self-grill."
	default:
		panic("unreachable")
	}
}

func suggestIssueRef(issue SuggestIssue, item jsonx.Value, key string) string {
	location := suggestRef(item, key)
	var marker string
	switch issue {
	case SuggestIssueWorkaround:
		return location + "(" + boardDisplay(item, "kind", "") + ")"
	case SuggestIssueDebt:
		marker = boardDisplay(item, "marker", "")
	case SuggestIssuePerformance:
		marker = boardDisplay(item, "rule_id", boardDisplay(item, "rule", "perf"))
	default:
		marker = boardDisplay(item, "rule", "")
	}
	return location + " (" + marker + ")"
}

func suggestIssues(list *SuggestList, issue SuggestIssue, rows []jsonx.Value) {
	var key string
	switch issue {
	case SuggestIssueWorkaround:
		key = "path"
	case SuggestIssueDebt:
		key = "path"
	default:
		key = "file"
	}
	for _, item := range suggestGroups(rows, key) {
		var refs []string
		aux := !(issue == SuggestIssueUnwired)
		for _, item2 := range item.B {
			path := boardDisplay(item2, key, "")
			if !suggestAux(path) {
				aux = false
			}
			refs = append(refs, suggestIssueRef(issue, item2, key))
		}
		priority, kind, title, prompt := suggestIssueText(issue, item.A, len(item.B), suggestPreview(refs, 5))
		suggestAdd(list, priority, kind, title, refs, item.A, aux, prompt)
	}
}

func suggestCoverageTasks(list *SuggestList, directories []string) {
	// Supply a leaf so a nested directory groups like its untested source files.
	var rows []jsonx.Value
	for _, dir := range directories {
		var fields rt.Map[string, jsonx.Value]
		fields.Insert("file", jsonx.String(dir+"/x"))
		fields.Insert("dir", jsonx.String(dir))
		rows = append(rows, rulesObj(fields))
	}
	for _, item := range suggestGroups(rows, "file") {
		var dirs []string
		aux := true
		for _, item2 := range item.B {
			dir2 := boardDisplay(item2, "dir", "")
			if !suggestAux(dir2 + "/") {
				aux = false
			}
			dirs = append(dirs, dir2)
		}
		preview := suggestPreview(dirs, 6)
		var v string
		if aux {
			v = "P2"
		} else {
			v = "P1"
		}
		suggestAdd(list, v, "gap", "["+item.A+"] Close missing test coverage in code directories with no sibling tests", dirs, item.A, aux, "/deep Full-scope gap audit and test hardening for `"+item.A+"`: 1. Inspect untested code directories ("+preview+") and prioritize highest-risk public contracts and failure paths. 2. Add real behavioral tests (never tautological mocks) covering happy paths and edge failures. 3. Run all checks and self-grill to confirm zero regressions.")
	}
}

func suggestCoreGroups(modules []rt.Tuple2[string, int]) []rt.Tuple2[string, []rt.Tuple2[string, int]] {
	var groups []rt.Tuple2[string, []rt.Tuple2[string, int]]
	var seen rt.Set[string]
	var hasMain bool
	found := false
	for _, item := range modules {
		if !suggestAux(item.A) {
			hasMain = true
			found = true
			break
		}
	}
	if !found {
		hasMain = false
	}
	for _, item2 := range modules {
		if hasMain && suggestAux(item2.A) {
			continue
		}
		if item2.B < 220 && !(len(groups) == 0) {
			continue
		}
		sub := suggestSubsystem(item2.A)
		if !seen.Insert(sub) {
			continue
		}
		var members []rt.Tuple2[string, int]
		for _, item3 := range modules {
			if (item3.B >= 220 || len(groups) == 0) && suggestSubsystem(item3.A) == sub {
				members = append(members, rt.Tuple2[string, int]{A: item3.A, B: item3.B})
				if len(members) == 4 {
					break
				}
			}
		}
		groups = append(groups, rt.Tuple2[string, []rt.Tuple2[string, int]]{A: sub, B: members})
	}
	return groups
}

func suggestCoreTasks(list *SuggestList, modules []rt.Tuple2[string, int]) {
	groups := suggestCoreGroups(modules)
	for _, item := range groups {
		var refs []string
		var paths []string
		aux := true
		for _, item2 := range item.B {
			refs = append(refs, item2.A+" ("+strconv.Itoa(item2.B)+" lines)")
			paths = append(paths, item2.A)
			if !suggestAux(item2.A) {
				aux = false
			}
		}
		pathsCsv := strings.Join(paths, ", ")
		var prefixValue string
		if len(groups) > 1 {
			prefixValue = "[" + item.A + "] "
		} else {
			prefixValue = ""
		}
		suggestAdd(list, "P1", "hardcore", prefixValue+"Hardcore Mode architectural ceiling upgrade on core source modules", refs, item.A, aux, "/deep [HARDCORE MODE] First-principles architectural ceiling upgrade for `"+item.A+"` core module(s) ("+pathsCsv+"): 1. Inspect "+pathsCsv+" and identify every flat approximation, single-threaded bottleneck, shallow pass-through seam, or naive algorithm holding back the system ceiling. 2. Upgrade straight to the true first-principles architecture (batch query plans, bounded async concurrency, cache-friendly data structures, crisp native representations, and full integration). 3. Prove end-to-end behavior and measured gains on the real artifact, and run `dmb self-grill check-diff`.")
	}
}

func suggestHygiene(h *Host, list *SuggestList, info SuggestCode, ctx SuggestContext) {
	var silent []jsonx.Value
	var unwired []jsonx.Value
	for _, item := range ctx.GapFindings {
		rule := boardDisplay(item, "rule", "")
		if rule == "hollow-stub-body" || rule == "swallowed-exception" {
			silent = append(silent, item)
		}
		if rule == "unwired-script-asset" {
			unwired = append(unwired, item)
		}
	}
	suggestIssues(list, SuggestIssueSilent, silent)
	suggestIssues(list, SuggestIssuePerformance, ctx.PerfFindings)
	smells := rulesRows(ctx.Diff, "workaround_smells")
	if len(smells) == 0 {
		suggestIssues(list, SuggestIssueWorkaround, info.RepoSmells)
	} else {
		suggestIssues(list, SuggestIssueWorkaround, smells)
	}
	count := info.CodeFileCount
	if len(ctx.VerifySkills) == 0 && count >= 3 {
		suggestAdd(list, "P1", "verification", "Create a project-local verify-<app> skill with control CLI and full feature map", []string{"code_files=" + strconv.Itoa(count), "verify_skills=0"}, "root", false, "/deep Full-scope verification setup: 1. Interview this repo and generate a project-local verify-<app> skill with a single control CLI (launch, doctor, inspect, drive, cleanup) and complete user-POV feature map across every route/command. 2. Prove the skill end-to-end on the real app and confirm evidence survives cleanup. 3. Wire it into repo instructions and audit for gaps or unverified steps.")
	}
	suggestCoverageTasks(list, info.UntestedDirs)
	suggestCoreTasks(list, info.CoreModules)
	suggestIssues(list, SuggestIssueUnwired, unwired)
	suggestIssues(list, SuggestIssueDebt, info.Debt)
	if count >= 10 && !fileExists(h, nativeJoin(ctx.Root, "GLOSSARY.md")) && !wsIsDir(h, nativeJoin(ctx.Root, "docs/adr")) {
		suggestAdd(list, "P2", "gardening", "Establish domain glossary and architecture decision records", []string{"code_files=" + strconv.Itoa(count), "GLOSSARY.md=missing", "docs/adr=missing"}, "docs", false, "/deep Full-scope domain modeling and architecture baseline: 1. Audit core domain terms and high-churn modules across the repo. 2. Create GLOSSARY.md and initial docs/adr/ records for non-obvious architectural choices. 3. Verify every entry cites real code paths with zero fabricated claims.")
	}
}
