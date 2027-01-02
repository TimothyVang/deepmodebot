package dmb

import (
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type PromptRoute struct {
	Anchors              int      `json:"anchors,required"`
	CheckpointBeforeCode bool     `json:"checkpoint_before_code,required"`
	DeAnchorRequired     bool     `json:"de_anchor_required,required"`
	Effort               string   `json:"effort,required"`
	Intent               string   `json:"intent,required"`
	Mode                 string   `json:"mode,required"`
	ModelTier            string   `json:"model_tier,required"`
	PanelSeats           []string `json:"panel_seats,required"`
	Reason               string   `json:"reason,required"`
	ReferenceSeeds       []Seed   `json:"reference_seeds,required"`
	SelfGrill            string   `json:"self_grill,required"`
	Size                 string   `json:"size,required"`
	Vagueness            string   `json:"vagueness,required"`
}

func promptExplicitReason(mode string) (string, string) {
	switch mode {
	case "pr-review":
		return "low", "Explicit PR or branch review request."
	case "pr-conversation":
		return "low", "Autonomous PR landing request."
	case "babysit":
		return "low", "PR babysitting and check resolution request."
	case "issue-conversation":
		return "low", "Bot issue conversation request."
	case "github-app":
		return "low", "GitHub App bot setup or control request."
	case "project-brief":
		return "low", "Maintainer contributor-onboarding request."
	case "contribute":
		return "low", "Contributor task-picking request."
	case "work-a-queue":
		return "low", "Queue, factory, or backlog execution request."
	case "setup":
		return "low", "Repository tracker and conventions setup request."
	case "triage":
		return "low", "Issue or PR triage request."
	case "sme-review":
		return "low", "Complex-domain SME review or gate check."
	case "goal-review":
		return "medium", "Goal milestone drafting and three-reviewer goal review."
	case "suggest":
		return "low", "Repository gap/overclaim scan and full-scope prompt suggestion request."
	case "gen-ui":
		return "low", "Declarative A2UI v1.0 surface or interactive human cockpit request."
	case "self-grill":
		return "low", "Adversarial Prosecutor self-grill audit of gaps, overclaims, checks, or diff."
	case "grill":
		return "medium", "Plan or design stress-test request."
	case "spec":
		return "low", "Specification authoring request."
	case "tickets":
		return "low", "Ticket breakdown request."
	case "phased-build":
		return "low", "Spec implementation across tickets or incremental sprints."
	case "authoring-a-skill":
		return "low", "Skill authoring request."
	case "writing-for-agents":
		return "low", "Agent instruction or brief authoring request."
	case "self-authoring":
		return "low", "Self-authoring workflow request."
	case "domain-model":
		return "low", "Glossary or ADR domain-modeling request."
	case "research":
		return "low", "Cited repository research note request."
	case "flows":
		return "low", "Workflow explanation request."
	case "tdd":
		return "low", "Test-first build or integration test request."
	case "architecture-review":
		return "low", "Codebase structural refactoring scan."
	case "retro":
		return "low", "Session retrospective request."
	case "wizard":
		return "low", "Guided human-step wizard request."
	case "course":
		return "low", "Multi-session learning course request."
	case "questionnaire":
		return "low", "Stakeholder questionnaire request."
	case "re-explain":
		return "low", "Plain-language re-explanation request."
	case "handoff":
		return "low", "Session handoff document request."
	case "git-guardrails":
		return "low", "Git safety hook setup request."
	case "pre-commit":
		return "low", "Pre-commit hook setup request."
	case "run-a-goal":
		return "low", "Sustained autonomous goal execution request."
	case "scrape":
		return "low", "Media, page archive, or collect-everything request."
	case "wayfinder":
		return "high", "Multi-session foggy route mapping request."
	case "refactoring":
		return "low", "Behavior-preserving structural change."
	case "security-audit":
		return "low", "Security audit request."
	case "no-comments":
		return "low", "Code comment removal and workaround cleanup request."
	case "formal-verification":
		return "low", "Formal verification, theorem proving, model checking, or invariant check."
	case "correct":
		return "low", "Codebase gardening and structural anti-pattern elimination request."
	case "swarm":
		return "low", "Release fuzzing swarm over the real build."
	case "prompt-upgrade":
		return "low", "Prompt review and full-scope Deepmode prompt compilation request."
	case "video-forensics":
		return "low", "Shot-by-shot video forensics, VIDEO.md breakdown, or remake plan."
	case "pr-agent":
		return "low", "PR-Agent review pass request."
	case "prior-art":
		return "low", "Prior-art search request."
	case "inner-loop":
		return "low", "Inner-loop gate hardening or audit request."
	case "eval":
		return "low", "Skill or workflow evaluation request."
	case "hillclimb":
		return "low", "Iterative metric-improvement loop request."
	case "visual-e2e":
		return "low", "Visual E2E recording and image-review request."
	case "open-design-evidence":
		return "low", "Editable design evidence or Penpot workflow request."
	case "agent-collaboration":
		return "low", "Native agent collaboration and ACP handoff mechanics."
	case "tool-routing":
		return "low", "Tool and capability routing request."
	case "prototype":
		return "low", "Empirical prototype to settle a technical fork."
	case "opening-a-pr":
		return "low", "PR preparation and opening workflow."
	case "shipping":
		return "low", "PR shipping and post-merge verification workflow."
	case "pause-safely":
		return "low", "Safe pause and resume-note capture."
	case "session-pickup":
		return "low", "Resuming work from a handoff or paused session."
	case "worktree-cleanup":
		return "low", "Git worktree and branch cleanup."
	case "workspace-map":
		return "low", "Workspace, worktree, PR, or FTS5 symbol index lookup."
	case "visual-parity":
		return "low", "Pixel-exact UI visual parity work."
	case "reference-rebuild":
		return "low", "UI rebuild against a named reference app."
	case "runtime-forensics":
		return "low", "Live runtime symptom forensics."
	case "trace-forensics":
		return "low", "Profile, trace, or heap-dump forensics."
	case "teach":
		return "low", "Guided conceptual explanation request."
	case "blast-radius":
		return "low", "Diff blast-radius and hidden breakage analysis."
	case "sharpen":
		return "medium", "Prompt deepening and external-oracle sharpening request."
	case "reflect":
		return "low", "Session transcript reflection and skill improvement request."
	case "recall":
		return "low", "Recent work and thread recall request."
	case "arena":
		return "medium", "Parallel candidate bakeoff with cross-judge and grafting."
	case "interrogate":
		return "low", "Run-proved adversarial interrogation request."
	case "deep-stack":
		return "low", "Stack choice only, no build requested."
	case "end-to-end":
		return "low", "Full-scope product delivery across every slice."
	default:
		return "low", ""
	}
}

func promptCheckpoint(text string) bool {
	pattern := compileRule(`(?i)(?:\b(?:let|allow)\s+me\s+(?:choose|pick|select|approve)\b|\b(?:ask|consult)\s+me\s+(?:first|before)\b|\b(?:wait|pause|stop)\s+(?:for|until|at|before)\b|\b(?:approval|permission|consent|sign[- ]?off)\s+(?:first|before\s+(?:you\s+)?(?:code|coding|implementation|implementing|building|editing))\b|\b(?:do\s+not|don't|don\u{2019}t|never)\s+(?:\w+\s+){0,2}(?:build|code|implement|modify|edit)\b|\b(?:no|without)\s+(?:code|coding|implementation|production\s+(?:edits|changes))\b|\b(?:choose|pick|select|approve)\s+(?:first|before\s+(?:coding|implementation|building))\b|\bonly\s+(?:propose|research|plan|discuss)\b)`)
	return findRule(pattern, text, 0) != nil
}

func promptGreenfield(rules rt.Map[string, Pattern], text string) *rt.Tuple3[QuotaRoute, string, string] {
	leads := captures(rules, "greenfield_lead", text)
	if !(len(leads) == 0) {
		rest := mdTrim(text[leads[0].End:], " .,:;-")
		if !(rest == "") && (quotaAnchorCount(rules, stripReferenceLinksWithRules(rules, rest)) > 0 || matches(rules, "concrete_action", rest) || matches(rules, "behavior_hint", rest)) {
			return new(rt.Tuple3[QuotaRoute, string, string]{A: quotaRoute("prior-art", "execute"), B: "low", C: "Greenfield app with concrete behaviors starts at prior-art."})
		}
		return new(rt.Tuple3[QuotaRoute, string, string]{A: quotaTournament(rules, text), B: "high", C: "Greenfield request has no concrete behaviors yet, so explore competing system shapes first."})
	}
	return nil
}

func promptSelect(rules rt.Map[string, Pattern], text string, anchors int, external bool, hasFactory, emptyDir bool) (QuotaRoute, string, string) {
	explicit := quotaExplicit(rules, text, hasFactory)
	if !(explicit.Mode == "") {
		vagueness, reason := promptExplicitReason(explicit.Mode)
		return explicit, vagueness, reason
	}
	lower := rt.AsciiLower(text)
	if matches(rules, "tournament_explicit", text) {
		var vag string
		if anchors == 0 {
			vag = "high"
		} else {
			vag = "medium"
		}
		return quotaTournament(rules, text), vag, "Prompt asks for tournament competition or architecture and research gap discovery."
	}
	if matches(rules, "open_ambition", text) && anchors <= 1 {
		return quotaTournament(rules, text), "high", "High-level open architectural or research ambition without concrete implementation anchors."
	}
	if matches(rules, "question_lead", lower) && !matches(rules, "mutation_verb", lower) {
		return quotaRoute("investigation", "question"), "low", "Read-only codebase question."
	}
	if matches(rules, "perf_issue", lower) {
		return quotaRoute("perf-issue", "execute"), "low", "Measured performance regression or backend hot-path optimization."
	}
	if emptyDir || matches(rules, "new_app", lower) {
		if found := promptGreenfield(rules, text); found != nil {
			return (*found).A, (*found).B, (*found).C
		}
	}
	if seedDefect(rules, text) {
		return quotaRoute("bug-fix", "execute"), "low", "Concrete defect reproduction and fix."
	}
	if anchors == 0 && external {
		if matches(rules, "build_request", lower) {
			return quotaRoute("prior-art", "execute"), "medium", "Build request seeded by an outside link starts at prior-art to compare it with alternatives."
		}
		return quotaRoute("research", "question"), "medium", "An outside link without a build request needs a multi-source comparison."
	}
	action := matches(rules, "concrete_action", text)
	if anchors >= 1 || action && matches(rules, "concrete_surface", text) {
		return quotaRoute("feature", "execute"), "low", "Concrete feature request with identifiable target behavior."
	}
	if action {
		return quotaRoute("grill", "stress-test"), "medium", "Goal names an action without concrete UI or API details, so resolve decisions before coding."
	}
	return quotaTournament(rules, text), "high", "Underspecified goal with no concrete file, symbol, or behavioral anchor."
}

func promptTier(mode, size string, sensitive bool) (string, string) {
	if size == "S" {
		return "S", "low"
	}
	switch mode {
	case "investigation", "recall", "flows", "worktree-cleanup", "workspace-map":
		return "S", "medium"
	case "tournament", "architecture-review", "security-audit", "interrogate", "arena", "formal-verification":
		return "L", "xhigh"
	default:
	}
	if size == "L" {
		return "L", "xhigh"
	}
	switch mode {
	case "grill", "self-grill", "sharpen", "reflect", "sme-review", "goal-review", "pr-review", "blast-radius", "eval", "prompt-upgrade", "suggest":
		return "L", "high"
	default:
		if sensitive {
			return "L", "high"
		}
		return "M", "medium"
	}
}

func promptPanel(mode, size string) []string {
	var panel bool
	switch mode {
	case "tournament", "arena", "interrogate", "security-audit", "shipping", "work-a-queue", "phased-build":
		panel = true
	default:
		panel = size == "L"
	}
	if panel {
		return []string{"claude-haiku-5-5-high", "gpt-6-luna", "gemini-4-flash"}
	}
	return []string{}
}

func classifyPrompt(prompt string, hasFactory, emptyDir bool) PromptRoute {
	rules := quotaRules()
	text := strings.Join(rt.Fields(prompt), " ")
	anchors := quotaAnchorCount(rules, stripReferenceLinksWithRules(rules, text))
	seeds := analyzeSeedsWithRules(rules, text)
	route, vagueness, reason := promptSelect(rules, text, anchors, hasUnpinnedLink(seeds), hasFactory, emptyDir)
	checkpoint := route.Mode == "tournament" && (route.Intent == "discover" || promptCheckpoint(text))
	sensitive := matches(rules, "sensitive_prompt", text) || matches(rules, "env_anchor", text)
	size := menuRouteSize(rules, text, route, emptyDir, sensitive)
	var grill string
	switch route.Mode {
	case "self-grill":
		grill = "checks"
	case "grill", "wayfinder", "spec", "architect", "sme-review", "goal-review":
		grill = "plan"
	default:
		if size == "L" || size == "M" && sensitive {
			grill = "both"
		} else if size == "M" {
			grill = "checks"
		} else {
			grill = "none"
		}
	}
	tier, effort := promptTier(route.Mode, size, sensitive)
	panelSeats := promptPanel(route.Mode, size)
	return PromptRoute{
		Anchors:              anchors,
		CheckpointBeforeCode: checkpoint,
		DeAnchorRequired:     seeds.DeAnchorRequired,
		Effort:               effort,
		Intent:               route.Intent,
		Mode:                 route.Mode,
		ModelTier:            tier,
		PanelSeats:           panelSeats,
		Reason:               reason,
		ReferenceSeeds:       seeds.Seeds,
		SelfGrill:            grill,
		Size:                 size,
		Vagueness:            vagueness,
	}
}
