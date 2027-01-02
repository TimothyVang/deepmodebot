package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

var readOnlyModes []string = []string{"investigation", "runtime-forensics", "trace-forensics", "triage", "pr-review", "grill", "product-lens", "devex-review", "self-grill", "tournament", "research", "flows", "architecture-review", "retro", "course", "questionnaire", "re-explain", "security-audit", "variant-analysis", "pr-agent", "blast-radius", "sharpen", "reframe", "reflect", "recall", "catchup-video", "interrogate", "sme-review", "formal-verification", "statechart", "prior-art", "wizard", "scrape", "suggest", "teach", "why", "how", "autoroute", "goal-review", "workspace-map", "open-design-evidence", "deep-stack", "seo-and-geo", "multi-phase-plan"}

var flexibleSizeModes []string = []string{"eval", "arena", "prompt-upgrade", "self-authoring", "video-forensics", "gen-ui", "webhook-ui", "model-setup", "modernize-pr", "expand-contract", "release-and-canary", "mutation-testing", "office-documents", "pause-safely", "triage", "inner-loop", "code-quality", "tool-routing", "agent-collaboration", "visual-e2e", "create-verification-skill", "maintain-verification-skill", "create-formal-verification-skill", "maintain-formal-verification-skill", "outer-loop-intake", "automate-me", "motion-graphics", "no-prose", "typescript-best-practices", "scrape"}

type UpgradeContext struct {
	Factory bool
	Empty   bool
	Skills  []string
	Diff    jsonx.Value
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *UpgradeContext) SetDefaults() {
	v.Diff = jsonx.Value{}
}

func upgradeContext(h *Host, dir *string) (UpgradeContext, error) {
	ctx := UpgradeContext{Diff: jsonx.Value{}}
	if dir == nil {
		return ctx, nil
	}
	root, err := quotaRoot(h, *dir)
	if err != nil {
		failure := err.(UsageError)
		return UpgradeContext{}, DbError{Message: failure.Message}
	}
	ctx.Factory = fileExists(h, nativeJoin(root, "factory.json"))
	if result := rt.Try(h.Fs.List(root)); result.Err == nil {
		ctx.Empty = true
		for _, file := range result.Value {
			if !ciIn([]string{".git", ".scratch", ".worktrees", ".DS_Store"}, file.Name) {
				ctx.Empty = false
				break
			}
		}
	}
	ctx.Skills = upgradeSkills(h, root)
	v, err := promptDiff(h, root)
	if err != nil {
		return UpgradeContext{}, err
	}
	ctx.Diff = v
	return ctx, nil
}

func upgradeSkills(h *Host, root string) []string {
	var skills []string
	for _, base := range []string{".omp/skills", ".claude/skills", ".agents/skills"} {
		var list []string
		v, _ := h.Fs.List(nativeJoin(root, base))
		for _, file := range v {
			rel := base + "/" + file.Name + "/SKILL.md"
			if strings.HasPrefix(file.Name, "verify-") && fileExists(h, nativeJoin(root, rel)) {
				list = append(list, rel)
			}
		}
		slices.SortStableFunc(list, gatePathOrder)
		for _, name := range list {
			skills = append(skills, name)
		}
	}
	return skills
}

func upgradeRank(size string) int {
	switch size {
	case "L":
		return 3
	case "M":
		return 2
	case "S":
		return 1
	default:
		return 0
	}
}

func upgradeFloor(route *PromptRoute, parts int, hard bool, system, sensitive bool, measured string) {
	if slices.Contains(readOnlyModes, route.Mode) || slices.Contains(flexibleSizeModes, route.Mode) {
		return
	}
	if hard && (system || parts >= 3) {
		route.Size = "L"
	} else if (parts >= 2 || sensitive) && upgradeRank(route.Size) < 2 {
		route.Size = "M"
	}
	if upgradeRank(measured) > upgradeRank(route.Size) {
		route.Size = measured
	}
	if route.Size == "L" || sensitive {
		route.SelfGrill = "both"
		route.ModelTier = "L"
		if route.Size == "L" {
			route.Effort = "xhigh"
		} else {
			route.Effort = "high"
		}
	} else if route.Size == "M" && route.SelfGrill == "none" {
		route.SelfGrill = "checks"
	}
}

func upgradeSeeds(lines *[]string, analysis SeedAnalysis) {
	var pinned []string
	var examples []string
	for _, item := range analysis.Seeds {
		if item.Pinned {
			if len(pinned) < 4 {
				pinned = append(pinned, item.Seed)
			}
		} else if len(examples) < 4 {
			examples = append(examples, item.Seed)
		}
	}
	if !(len(pinned) == 0) {
		names := strings.Join(pinned, ", ")
		*lines = append(*lines, "- Pinned by the user ("+names+"): use it as given and do not propose a replacement.")
	}
	if analysis.DeAnchorRequired {
		names2 := strings.Join(examples, ", ")
		*lines = append(*lines, "- Reference check ("+names2+"): the user offered this as an example, not a requirement. State the job without naming it, compare it with at least 2 alternatives on the user's own requirements (`dmb trending expand \"<repo or terms>\" --prompt \"<ask>\" --json` finds peer repos), and report which one you chose and why. Do not add scope the user did not ask for.")
	}
}

func upgradeRender(text string, result PromptUpgrade, diff jsonx.Value) string {
	r := result.Route
	var label string
	if result.HardcoreMode {
		label = "HARDCORE MODE ON"
	} else {
		label = "minimal-scope opt-out"
	}
	lines := []string{"/deep Execute the following full-scope request [" + label + "] (advisory prior: " + r.Mode + ", size: " + r.Size + ", self_grill: " + r.SelfGrill + ", tier: " + r.ModelTier + "/" + r.Effort + "; confirm via `dmb autoroute`):", "", "Deliverables (keep 100% of scope; do not drop or demote any item):"}
	for i := range len(result.DecodedDeliverables) {
		lines = append(lines, strconv.Itoa(i+1)+". "+result.DecodedDeliverables[i])
	}
	lines = append(lines, "")
	lines = append(lines, "Required execution & quality gates:")
	v, _ := diff.Get("file_count")
	if rt.Or(v.AsInt(), 0) > 0 {
		fc := boardRenderScore(diff, "file_count")
		added := boardRenderScore(diff, "lines_added")
		deleted := boardRenderScore(diff, "lines_deleted")
		size := boardDisplay(diff, "measured_size", "")
		comments := boardRenderScore(diff, "added_comment_count")
		smells := boardRenderScore(diff, "workaround_smell_count")
		lines = append(lines, "- Active repo diff: "+strconv.FormatInt(fc, 10)+" file(s), +"+strconv.FormatInt(added, 10)+"/-"+strconv.FormatInt(deleted, 10)+" lines (size="+size+", comments_added="+strconv.FormatInt(comments, 10)+", workaround_smells="+strconv.FormatInt(smells, 10)+").")
	}
	if result.HardcoreMode {
		lines = append(lines, "- Hardcore Mode by default (references/principles/hardcore-mode.md): aim straight for the first-principles architectural ceiling (batch query plans, bounded async concurrency, cache-friendly flat data structures, real solvers/algorithms, crisp native representations, full integration); never ship toy MVPs, stubs, or defer real craft to '(optional hardcore mode)'.")
	} else {
		lines = append(lines, "- Respect explicit minimal-scope opt-out while preserving correctness and real-artifact proof.")
	}
	lines = append(lines, "- Ground in real repo files and git state first; resolve reversible ambiguity from evidence and state assumptions.")
	upgradeSeeds(&lines, result.SeedAnalysis)
	if findRule(compileRule(`(?i)\b(?:backend|server|endpoint|route|api|fastapi|starlette|express|axum|tokio|go|postgres|sqlite|mysql|database|sql|query|queries|orm|prisma|drizzle|sqlalchemy|pgx|asyncpg|npgsql|n\+1|pagination|cursor|pool|latency|p9[59]|throughput|rps|cache|redis|serialization|orjson|gzip|simd|memory\s+layout)\b`), text, 0) != nil || ciIn([]string{"perf-issue", "hillclimb"}, r.Mode) {
		lines = append(lines, "- Backend & systems hot-path optimization: load skill://domain-rules/references/high-scale-server-optimization.md + data-structures-and-cache-optimization.md, run `dmb gate perf --fail-on-high`, and eliminate N+1/await-in-loop waterfalls, sync-in-async blocking, missing timeouts, per-request pools, OFFSET scans, and cache stampedes.")
	}
	lines = append(lines, "- Audit for gaps and overclaims: verify every claim, count, link, and 'passes/works' statement against current files or fresh runs; fix or downgrade any unbacked claim.")
	if len(result.VerifySkills) == 0 {
		lines = append(lines, "- Verification: Prove every behavior change on the real CLI/app/test path after the final edit with raw exit code 0.")
	} else {
		names := strings.Join(result.VerifySkills, ", ")
		lines = append(lines, "- Verification: Reuse existing verify skill ("+names+") plus real tests/commands.")
	}
	lines = append(lines, "- Self-grill & hygiene: run `dmb self-grill check-diff` (including hardcore-craft-depth), eliminate lying/narration comments (no-comments) and workaround smells, and keep all writes inside the project root.")
	lines = append(lines, "- Report concise observed results, exact receipts, remaining risks, and any real blockers.")
	return strings.Join(lines, "\n")
}

type PromptUpgrade struct {
	OriginalPrompt           string       `json:"original_prompt,required"`
	HardcoreMode             bool         `json:"hardcore_mode,required"`
	PromotedOptionalHardcore bool         `json:"promoted_optional_hardcore,required"`
	DecodedDeliverables      []string     `json:"decoded_deliverables,required"`
	SeedAnalysis             SeedAnalysis `json:"seed_analysis,required"`
	Weaknesses               []string     `json:"weaknesses,required"`
	NeedsUpgrade             bool         `json:"needs_upgrade,required"`
	Clarification            jsonx.Value  `json:"clarification,required"`
	Route                    PromptRoute  `json:"route,required"`
	VerifySkills             []string     `json:"verify_skills,required"`
	UpgradedPrompt           string       `json:"upgraded_prompt"`
}

func promptWeaknesses(raw, text string, route PromptRoute, items []string, hard, promoted bool) []string {
	var weak []string
	if len(rt.Fields(text)) < 8 || route.Anchors == 0 {
		weak = append(weak, "shorthand_or_vague")
	}
	if len(items) > 1 && findRule(compileRule("(?:^|\\s)1[.)]\\s"), raw, 0) == nil {
		weak = append(weak, "multi_part_unnumbered")
	}
	if findRule(compileRule(`(?i)\b(?:unittest|pytest|vitest|jest|playwright|cypress|npm\s+test|cargo\s+test|go\s+test|failing\s+test|regression\s+test|verify\s+on|prove\s+(?:it|on)|benchmark|eval|exit\s+0|screenshot|repro|assert)\b`), text, 0) == nil {
		weak = append(weak, "missing_acceptance_oracle")
	}
	if findRule(compileRule(`(?i)\b(?:overclaim|overclaims|gaps?|blind\s*spots?|unverified|false\s+positive|audit\s+claims)\b`), text, 0) == nil {
		weak = append(weak, "missing_gap_overclaim_check")
	}
	if findRule(compileRule("(?i)\\b(?:naetc|als[oy]|wehres|revuew|optimzie|misintepet|plz|pls|idk|w/e|etc|stuff|things)\\b"), text, 0) != nil {
		weak = append(weak, "contains_typos_or_fragments")
	}
	if hard && (promoted || findRule(compileRule(`(?i)(?:\(\s*optional\s+hardcore(?:\s+mode)?[^)]*\)|\boptional\s+hardcore(?:\s+mode)?\b|\bbonus\s+(?:hardcore|tier|goal)\b|\bbasic\s+mvp\b|\bsimple\s+placeholder\b|\bquick\s+hack\b|\bstub\s+for\s+now\b|\bminimal\s+toy\b)`), text, 0) != nil) {
		weak = append(weak, "watered_down_or_optional_hardcore")
	}
	return weak
}

func upgradePrompt(h *Host, raw string, dir *string) (PromptUpgrade, error) {
	text := strings.Join(rt.Fields(raw), " ")
	if text == "" {
		return PromptUpgrade{}, DbError{Message: "prompt cannot be empty"}
	}
	ctx, err := upgradeContext(h, dir)
	if err != nil {
		return PromptUpgrade{}, err
	}
	route := classifyPrompt(text, ctx.Factory, ctx.Empty)
	parts := len(extractDeliverables(raw, false))
	seeds := analyzeSeeds(raw)
	rules := quotaRules()
	hard := !quotaMinimal(rules, text)
	system := matches(rules, "hardcore_system", text)
	sensitive := matches(rules, "sensitive", text) || !(len(visualStrings(ctx.Diff, "sensitive_paths")) == 0)
	promoted := false
	var items []string
	for _, item := range extractDeliverables(raw, true) {
		if hard {
			value, changed := promoteOptionalHardcoreItem(item)
			if changed {
				promoted = true
			}
			items = append(items, value)
		} else {
			items = append(items, item)
		}
	}
	if hard && system && route.Mode == "bug-fix" && findRule(compileRule("(?i)\\b(?:bug|broken|crash|error|fail|failing|fix|regression|leak|hang)\\b"), text, 0) == nil {
		if parts >= 2 {
			route.Mode = "phased-build"
		} else {
			route.Mode = "feature"
		}
	}
	upgradeFloor(&route, parts, hard, system, sensitive, boardDisplay(ctx.Diff, "measured_size", ""))
	weak := promptWeaknesses(raw, text, route, items, hard, promoted)
	if seeds.DeAnchorRequired {
		weak = append(weak, "seed_or_example_tunnel_risk")
		if route.Size == "S" {
			route.Size = "M"
		}
		if route.Size == "none" && route.SelfGrill == "none" {
			route.SelfGrill = "plan"
		} else if ciIn([]string{"M", "L"}, route.Size) && ciIn([]string{"none", "checks", "plan"}, route.SelfGrill) {
			route.SelfGrill = "both"
		}
	}
	needed := !(len(weak) == 0)
	result := PromptUpgrade{
		OriginalPrompt:           rt.Trim(raw),
		HardcoreMode:             hard,
		PromotedOptionalHardcore: promoted,
		DecodedDeliverables:      items,
		SeedAnalysis:             seeds,
		Weaknesses:               weak,
		NeedsUpgrade:             needed,
		Clarification:            analyzeAmbiguity(raw),
		Route:                    route,
		VerifySkills:             ctx.Skills,
	}
	result.UpgradedPrompt = upgradeRender(text, result, ctx.Diff)
	return result, nil
}
