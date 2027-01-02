package dmb

import (
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func fileExists(h *Host, path string) bool {
	info, err := h.Fs.StatFollow(path)
	if err != nil {
		return false
	}
	return info.Kind == sys.KindFile
}

func skillsParent(h *Host, repo string) *string {
	if found := h.Env.Var("DEEPMODEBOT_SKILL_DIR"); found != nil && fileExists(h, nativeJoin(*found, "SKILL.md")) {
		v, err := rt.ParentPathIn(rt.HostFlavor(), *found)
		if err != nil {
			return nil
		}
		return new(v)
	}
	v, err := h.Fs.Resolve(".")
	if err != nil {
		v = "."
	}
	roots := []string{repo, v}
	if found2 := h.Env.Program(); found2 != nil {
		file := rt.Lossy(*found2)
		if result := rt.Try(rt.ParentPathIn(rt.HostFlavor(), file)); result.Err == nil {
			roots = append(roots, result.Value)
		}
	}
	if found3 := assetsRoot(h); found3 != nil {
		roots = append(roots, *found3)
	}
	for _, start := range roots {
		dir, err := realPath(h, start)
		if err != nil {
			dir = start
		}
		for range 8 {
			for _, rel := range []string{"plugins/deepmodebot/skills", "skills"} {
				base := nativeJoin(dir, rel)
				if fileExists(h, nativeJoin(base, "deepmodebot/SKILL.md")) {
					return new(base)
				}
			}
			next, err := rt.ParentPathIn(rt.HostFlavor(), dir)
			if err != nil {
				break
			}
			if next == dir {
				break
			}
			dir = next
		}
	}
	home := nativeJoin(homeDir(h), ".gemini/config/plugins/deepmodebot/skills")
	if fileExists(h, nativeJoin(home, "deepmodebot/SKILL.md")) {
		return new(home)
	}
	return nil
}

func skillAvailable(h *Host, repo string, base *string, skill string) bool {
	if base != nil && fileExists(h, nativeJoin(*base, skill+"/SKILL.md")) {
		return true
	}
	if repo == "" {
		return false
	}
	for _, local := range []string{".omp/skills", ".claude/skills", ".agents/skills"} {
		if fileExists(h, nativeJoin(repo, local+"/"+skill+"/SKILL.md")) {
			return true
		}
	}
	return false
}

// The order of reference skills and specialized signals is part of the CLI.
func referenceSkills(h *Host, prompt, repo string) []string {
	base := skillsParent(h, repo)
	var hits []string
	if skillAvailable(h, repo, base, "frontend-ui") && findRule(compileRule(`(?i)\b(?:react|next\.?js|astro|vite|svelte|vue|css|scss|tailwind|shadcn|ui|ux|a2ui|vibe[- ]coded|ai\s+studio|sidebar|modal|animation|animations|gsap|lenis|webgl|three\.?js|remotion|hyperframes|figma|pixel|a11y|accessibility|dashboard|layout|chat\s+ui|website|web\s+site|web\s+app|landing\s+page|homepage|home\s+page|portfolio|hero\s+section|marketing\s+site|brand\s+site|frontend|front[- ]end|awwwards|redesign|typography)\b`), prompt, 0) != nil {
		hits = append(hits, "skill://frontend-ui")
	}
	if skillAvailable(h, repo, base, "motion-graphics") && findRule(compileRule(`(?i)\b(?:motion\s+graphics?|motion\s+design|promo\s+video|launch\s+video|product\s+video|explainer\s+video|animated\s+short|title\s+sequence|kinetic\s+typography\s+video|remotion|hyperframes|video[- ]shotcraft|shotcraft|lemo[- ]opuscar|pixelfx|pixel\s+art\s+vfx|sprite\s+sheet\s+animation|claudeanimationbase|p5\.brush|hand[- ]painted\s+cartoon|react[- ]three[- ]rapier|react[- ]postprocessing|librosa|beat[- ]sync(?:ed|ing)?|cut\s+on\s+the\s+beat|blender\s+mcp|3d\s+animation|render\s+mp4)\b`), prompt, 0) != nil {
		hits = append(hits, "skill://motion-graphics")
	}
	if skillAvailable(h, repo, base, "secrets-and-auth") && findRule(compileRule(`(?i)(?:^|[^A-Za-z0-9_])\.env\b|\b(?:auth|authentication|authori[sz]ation|oauth|jwt|login|password|secret|secrets|credential|credentials|mfa|sso|api\s+key|rbac|session\s+token)\b`), prompt, 0) != nil {
		hits = append(hits, "skill://secrets-and-auth")
	}
	if skillAvailable(h, repo, base, "software-architecture") && findRule(compileRule(`(?i)\b(?:postgres|sqlite|mysql|database|schema|migration|monorepo|queue|redis|kafka|microservice|api\s+design|data\s+model|domain\s+model|orm|prisma|drizzle|sqlalchemy|pgx|asyncpg|npgsql|foreign\s+key|n\+1|pagination|cursor|connection\s+pool|outbox|timeout|backpressure|ontolog(?:y|ies|ical)|shacl|pyshacl|rdf|owl\s*2?|linkml|knowledge\s+graph|semantic\s+layer|object\s+types?|link\s+types?|action\s+types?|action\s+gate|graphrag|palantir[- ]style|fabric\s+iq)\b`), prompt, 0) != nil {
		hits = append(hits, "skill://software-architecture")
	}
	if skillAvailable(h, repo, base, "cloud-devsecops") && findRule(compileRule(`(?i)\b(?:docker|kubernetes|k8s|terraform|iac|aws|gcp|azure|iam|s3|bucket|ci/cd|github\s+actions|container|helm)\b`), prompt, 0) != nil {
		hits = append(hits, "skill://cloud-devsecops")
	}
	if skillAvailable(h, repo, base, "agent-harnesses") && findRule(compileRule(`(?i)\b(?:omp|claude\s+code|codex|antigravity|mcp|acp|a2a|ag[- ]ui|a2ui|webmcp|subagent|subagents|teamwork|weekly\s+usage|quota|hooks\.json|skill\.md)\b`), prompt, 0) != nil {
		hits = append(hits, "skill://agent-harnesses")
	}
	if skillAvailable(h, repo, base, "domain-rules") && findRule(compileRule(`(?i)\b(?:llm|rag|evals?|rate\s+limit|distributed|concurrency|race\s+condition|deadlock|caching|idempoten\w*|incident|legacy\s+code|backend|server|endpoint|fastapi|starlette|express|axum|tokio|goroutine|event\s+loop|n\+1|tail\s+latency|p9[59]|throughput|rps|serialization|orjson|gzip|cache\s+stampede|singleflight|simd|cache\s+line|arena|unordered_map)\b`), prompt, 0) != nil {
		hits = append(hits, "skill://domain-rules")
	}
	if skillAvailable(h, repo, base, "deep-stack") && findRule(compileRule(`(?i)\b(?:what\s+stack|tech\s+stack|pick\s+a\s+stack|choose\s+a\s+stack|greenfield\s+stack)\b`), prompt, 0) != nil {
		hits = append(hits, "skill://deep-stack")
	}
	if skillAvailable(h, repo, base, "seo-and-geo") && findRule(compileRule(`(?i)\b(?:seo|geo/aeo|json[- ]ld|schema\.org|sitemap\.xml|robots\.txt|llms\.txt|core\s+web\s+vitals|agentic\s+browsing|hreflang|opengraph)\b`), prompt, 0) != nil {
		hits = append(hits, "skill://seo-and-geo")
	}
	if skillAvailable(h, repo, base, "office-documents") && findRule(compileRule(`(?i)(?:^|[^A-Za-z0-9_])\.(?:xlsx|pptx|docx|pdf)\b|\b(?:spreadsheet|excel\s+workbook|powerpoint|slide\s+deck|word\s+document|openpyxl|python[- ]pptx|python[- ]docx|fillable\s+pdf)\b`), prompt, 0) != nil {
		hits = append(hits, "skill://office-documents")
	}
	if skillAvailable(h, repo, base, "deep-learning") && findRule(compileRule(`(?i)\b(?:reinforcement\s+learning|ppo|grpo|sac|world\s+model|gnn|equivariant|pinns?|neural\s+operator|weight[- ]space\s+programming|muon\s+optimizer)\b`), prompt, 0) != nil {
		hits = append(hits, "skill://deep-learning")
	}
	if skillAvailable(h, repo, base, "app-automation-relay") && findRule(compileRule(`(?i)\b(?:automation\s+relay|control\s+adapter\b.*\b(?:desktop|mobile|terminal|app)|observe\s*->\s*act\s*->\s*wait)\b`), prompt, 0) != nil {
		hits = append(hits, "skill://app-automation-relay")
	}
	return hits
}

func routeMediaAndRuntimeSignals(prompt string, hits *[]string) {
	if findRule(compileRule(`(?i)\b(?:a2ui|gen[- ]ui|generative\s+ui)\b|\b(?:interactive|visual)\s+(?:cockpit|surface|ui)\b.{0,35}\b(?:human|talk|visualize|decisions?|prompts?)\b`), prompt, 0) != nil {
		*hits = append(*hits, "gen-ui")
	}
	if findRule(compileRule(`(?i)\b(?:rea[- ]video|videomd|video\.md)\b|\b(?:reverse[- ]engineer|break\s+down|remake|deconstruct)\b.{0,35}\bvideo\b|\bis\s+this\s+video\s+ai\b`), prompt, 0) != nil {
		*hits = append(*hits, "video-forensics")
	}
	if findRule(compileRule(`(?i)\b(?:memory\s+leak|leaking\s+ram|idle\s+cpu|cpu\s+(?:spike|stuck)\b|freez(?:e|es|ing)\b|hangs?\b|oom\b)|\bcpu\s+100%(?:$|[^A-Za-z0-9_])`), prompt, 0) != nil {
		*hits = append(*hits, "runtime-forensics")
	}
	if findRule(compileRule(`(?i)(?:^|[^A-Za-z0-9_])\.(?:cpuprofile|heapsnapshot)\b|\b(?:cpuprofile|heap\s+snapshot|chrome\s+trace|flamegraph)\b`), prompt, 0) != nil {
		*hits = append(*hits, "trace-forensics")
	}
	if findRule(compileRule(`(?i)\b(?:\d+(?:\.\d+)?x\s+slower|got\s+slower|slowness|latency\s+(?:spike|regression)|p9[59]\b.{0,30}\b(?:ms|s|slow|high|jumped)|n\+1\b|(?:optimize|speed\s+up)\b.{0,45}\b(?:endpoint|route|query|queries|api|backend|server|throughput|latency|serialization|pool))\b`), prompt, 0) != nil {
		*hits = append(*hits, "perf-issue")
	}
	if findRule(compileRule(`(?i)\b(?:hillclimb|from\s+\d+\s*(?:ms|s|%)\s+(?:down\s+)?(?:to|below|under)\s+\d+|below\s+\d+\s*ms|step\s+by\s+step.*(?:latency|accuracy|throughput))`), prompt, 0) != nil {
		*hits = append(*hits, "hillclimb")
	}
	if findRule(compileRule(`(?i)\b(?:pixel[- ]exact|pixel\s+diff|visual\s+parity|pixel[- ]for[- ]pixel)\b`), prompt, 0) != nil {
		*hits = append(*hits, "visual-parity")
	}
	if findRule(compileRule(`\b(?:rebuild\b.*\b(?:match|like)\s+[A-Z][a-z]+|to\s+the\s+standard\s+of)\b`), prompt, 0) != nil {
		*hits = append(*hits, "reference-rebuild")
	}
	if findRule(compileRule(`(?i)\b(?:throwaway\s+(?:prototype|spike)|quick\s+spike|prototype\b.*\b(?:test\s+whether|beats?|compare))\b`), prompt, 0) != nil {
		*hits = append(*hits, "prototype")
	}
	if findRule(compileRule(`(?i)\b(?:pick\s+up\s+where\s+(?:the\s+)?(?:previous|last)\s+agent|take\s+over\b.*\bin[- ]flight)\b`), prompt, 0) != nil {
		*hits = append(*hits, "session-pickup")
	}
	if findRule(compileRule(`(?i)\b(?:pause\s+safely|checkpoint\s+and\s+pause|resume\s+tomorrow)\b`), prompt, 0) != nil {
		*hits = append(*hits, "pause-safely")
	}
	if findRule(compileRule(`(?i)(?:^\s*/?reframe\b|\b(?:expert\s+words\s+for\s+what\s+(?:i'?m|we'?re)\s+building|what\s+is\s+this\s+problem\s+called|teach\s+(?:me\s+)?the\s+expert\s+(?:words|terms|vocabulary))\b)`), prompt, 0) != nil {
		*hits = append(*hits, "reframe")
	}
	if findRule(compileRule(`(?i)\b(?:catchup[- ]video|catch[- ]up\s+video|subtitled\s+(?:catch[- ]?up\s+|recap\s+)?video|video\s+recap\s+of\s+what\s+happened)\b`), prompt, 0) != nil {
		*hits = append(*hits, "catchup-video")
	}
	if findRule(compileRule(`(?i)\b(?:webhook[- ]ui|make[- ]bot[- ]ui)\b|\b(?:custom|tailscale|local)\s+(?:ui|page|dashboard|buttons?)\b.{0,45}\b(?:wake|trigger|post\s+to)\b.{0,30}\bwebhook\b`), prompt, 0) != nil {
		*hits = append(*hits, "webhook-ui")
	}
	if findRule(compileRule(`(?i)\b(?:model[- ]setup|per[- ]role\s+models?|configure\s+(?:my\s+|role\s+)?models?\s+(?:and\s+)?(?:reasoning\s+)?budget)\b`), prompt, 0) != nil {
		*hits = append(*hits, "model-setup")
	}
}

func routeMaintenanceSignals(prompt string, hits *[]string) {
	if findRule(compileRule(`(?i)\b(?:no[- ]comments|comment[- ]sicko|(?:strip|remove|delete|clean)\b.{0,30}\bcomments)\b`), prompt, 0) != nil {
		*hits = append(*hits, "no-comments")
	}
	if findRule(compileRule(`(?i)\b(?:no[- ]prose|unsolicited\s+markdown|prune\s+(?:agent[- ]facing\s+)?(?:markdown|prose|rules)|blinded\s+ablation\s+on\s+(?:rules|markdown|prose)|stop\s+writing\s+markdown\s+for\s+(?:your\s+)?ai)\b`), prompt, 0) != nil {
		*hits = append(*hits, "no-prose")
	}
	if findRule(compileRule("(?i)\\b(?:typescript[- ]best[- ]practices|branded\\s+(?:ts|typescript)\\s+types?|discriminated\\s+unions?\\b.{0,30}\\b(?:ts|typescript)|remove\\s+`?as`\\s+casts?\\b.{0,25}\\b(?:ts|typescript)|(?:ts|typescript)\\s+(?:type\\s+guards?|exhaustiveness|\\.hot\\.ts))\\b"), prompt, 0) != nil {
		*hits = append(*hits, "typescript-best-practices")
	}
	if findRule(compileRule(`(?i)\b(?:multi[- ]phase[- ]plan|multi[- ]pr\s+plan\s+checklist)\b`), prompt, 0) != nil {
		*hits = append(*hits, "multi-phase-plan")
	}
	if findRule(compileRule(`(?i)\b(?:clean\s+up|prune|delete|remove)\b.{0,25}\bworktrees?\b`), prompt, 0) != nil {
		*hits = append(*hits, "worktree-cleanup")
	}
	if findRule(compileRule(`(?i)\b(?:code[- ]quality\s+(?:metrics?|check|audit|diff|report)|cognitive\s+complexity|cyclomatic\s+complexity|npath(?:\s+complexity)?|structural\s+erosion|slop\s*code\s*bench)\b`), prompt, 0) != nil {
		*hits = append(*hits, "code-quality")
	}
	if findRule(compileRule(`(?i)\b(?:ontolog(?:y|ies|ical)|shacl|pyshacl|linkml|object\s+types?\b.*\baction\s+types?|action\s+gate|knowledge\s+graph|semantic\s+layer|palantir[- ]style|fabric\s+iq)\b`), prompt, 0) != nil {
		*hits = append(*hits, "ontology-systems")
	}
	if findRule(compileRule(`(?i)\b(?:outer[- ]loop\s+intake|benny\s+automation|chief\s+of\s+staff\s+agent|slack\s+(?:bug|issue)\s+(?:triage|repro|intake)|reproduce[- ]and[- ]fix[- ]issues|credential[- ]isolated\s+fix\s+worker)\b`), prompt, 0) != nil {
		*hits = append(*hits, "outer-loop-intake")
	}
	if findRule(compileRule(`(?i)\b(?:automate[- ]me|automate\s+me|personal\s+-?mode\s+skill|mine\s+(?:my|recent)\s+(?:chats?|transcripts?)\b.*\b(?:skill|rules?|conventions?)|turn\s+my\s+(?:working\s+style|workflow|conventions?)\s+into\s+a\s+skill)\b`), prompt, 0) != nil {
		*hits = append(*hits, "automate-me")
	}
}

func specializedSignals(prompt string) []string {
	var hits []string
	routeMediaAndRuntimeSignals(prompt, &hits)
	if findRule(compileRule(`(?i)\b(?:modernize[- ]pr|modernize\s+this\s+pr|rebase\s+this\s+old\s+pr|revive\s+this\s+(?:old\s+)?(?:pr|branch)|is\s+this\s+pr\s+still\s+worth\s+landing)\b`), prompt, 0) != nil {
		hits = append(hits, "modernize-pr")
	}
	if findRule(compileRule(`(?i)\b(?:expand[- /]contract|zero[- ]downtime\s+(?:migration|column|schema|rename|drop|cutover)|dual[- ]write.*backfill)\b`), prompt, 0) != nil {
		hits = append(hits, "expand-contract")
	}
	if findRule(compileRule(`(?i)\b(?:canary\s+(?:check|monitor\w*|rollout)|monitor\s+after\s+deploy|post[- ]deploy\s+canary|document[- ]release|update\s+docs\s+after\s+ship)\b`), prompt, 0) != nil {
		hits = append(hits, "release-and-canary")
	}
	if findRule(compileRule(`(?i)\b(?:devex[- ]review|dx\s+(?:plan\s+)?review|developer\s+experience\s+review|check\s+developer\s+onboarding|cli\s+ergonomics\s+review)\b`), prompt, 0) != nil {
		hits = append(hits, "devex-review")
	}
	if findRule(compileRule(`(?i)\b(?:product[- ]lens|ceo\s+review|founder[- ]mode\s+review|10[- ]star\s+(?:product|experience)|painkiller\s+(?:vs|or)\s+vitamin)\b`), prompt, 0) != nil {
		hits = append(hits, "product-lens")
	}
	if findRule(compileRule(`(?i)\b(?:variant[- ]analysis|hunt\s+(?:for\s+)?(?:all\s+)?sibling\s+(?:bugs|vulnerabilities)|find\s+every\s+variant\s+of\s+this\s+(?:bug|vuln))\b`), prompt, 0) != nil {
		hits = append(hits, "variant-analysis")
	}
	if findRule(compileRule(`(?i)\b(?:mutation[- ]test(?:ing|s)?|kill\s+surviving\s+mutants|cargo[- ]mutants|mutmut|stryker)\b`), prompt, 0) != nil {
		hits = append(hits, "mutation-testing")
	}
	if findRule(compileRule(`(?i)(?:^\s*/?statechart\b|\b(?:tla\+?\s+statechart|mermaid\s+statechart\b.*\bcounterexample|draw\b.*\btla\+?\s+model\s+as\s+a?\s*statechart)\b)`), prompt, 0) != nil {
		hits = append(hits, "statechart")
	}
	if findRule(compileRule(`(?i)\btla\+(?:$|[^A-Za-z0-9_])|\b(?:tlc|statechart|lean\s*4?|lean\s+proof|mathlib|coq|rocq|isabelle|smt2|z3|comparator|nanoda|bombadil|bend\s*2|bendlang|proof[- ]carrying|model[- ]check|property[- ]based\s+ui|(?:formalize|prove)\s+(?:this|the)\s+(?:theorem|lemma|conjecture|invariant))\b|(?:^|[^A-Za-z0-9_])\.(?:lean|tla|smt2)\b`), prompt, 0) != nil {
		hits = append(hits, "formal-verification")
	}
	if findRule(compileRule(`(?i)\b(?:deepmode\s+suggest|suggest\s+(?:me\s+)?(?:some\s+)?(?:full[- ]scope\s+)?prompts?|what\s+prompts?\s+should\s+i\s+run|what\s+should\s+i\s+(?:fix|work\s+on)\s+next)\b`), prompt, 0) != nil {
		hits = append(hits, "suggest")
	}
	if findRule(compileRule(`(?i)(?:^\s*/?(?:deepmodebot:)?research\b|\b(?:adversarial\s+research|sota\s+(?:research|gap\s+matrix|gaps?)|research\b.{0,45}\b(?:gaps?\s+in|vs\s+our\s+repo|differential\s+gap)|sweep\s+(?:github\s+)?orgs?\b|university\s+(?:research|stud(?:y|ies)|papers?)|peer[- ]reviewed\s+(?:stud(?:y|ies)|papers?|research)|literature\s+review|clinical\s+trials?\s+(?:study|studies|search|data)|(?:search|query|look\s+up)\b.{0,35}\b(?:openalex|pubmed|europe\s*pmc|crossref|semantic\s+scholar|openreview|clinicaltrials|arxiv\s+and\s+pubmed|university\s+studies))\b)`), prompt, 0) != nil {
		hits = append(hits, "research")
	}
	if findRule(compileRule(`(?i)\b(?:make\s+my\s+prompt\s+better|(?:review|improve|upgrade|rewrite|fix)\s+(?:my|this)\s+prompt|convert\b.*\bdeepmode\s*prompt)\b`), prompt, 0) != nil {
		hits = append(hits, "prompt-upgrade")
	}
	if findRule(compileRule(`(?i)(?:^\s*grill(?:\s+(?:it|this|me))?\s*[?!.]*$|(?:\bare\s+you\s+sure\W+grill\b)|\bgrill\s+(?:me|this\s+plan|my\s+plan|our\s+plan|it)\b|\bpoke\s+holes\s+in\b)`), prompt, 0) != nil {
		hits = append(hits, "grill")
	}
	routeMaintenanceSignals(prompt, &hits)
	selfGrillGap := findRule(compileRule(`(?i)\b(?:find|look\s+for|hunt(?:\s+for)?|check\s+for)\s+(?:\d+\s+)?gaps?\b`), prompt, 0) != nil
	archResearchGap := findRule(compileRule(`(?i)\b(?:architecture|architectural|research)\s+gaps?\b`), prompt, 0) != nil
	overclaimWord := findRule(compileRule("(?i)\\boverclaims?\\b"), prompt, 0) != nil
	suggestOverclaim := findRule(compileRule(`(?i)\bsuggest\s+overclaims?\b`), prompt, 0) != nil
	selfGrillBase := findRule(compileRule(`(?i)\b(?:self[- ]grill|check\s+theater|mocking\s+stuff|tests\s+are\s+actually\s+catching|grill\s+(?:my|our|the|this)\s+(?:checks?|diff|tests?|code|work|implementation)|what\s+(?:gaps?\s+)?did\s+(?:you|we)\s+miss)\b|^\s*are\s+you\s+sure\s*[?!.]*$`), prompt, 0) != nil
	if selfGrillBase || selfGrillGap && !archResearchGap || overclaimWord && !suggestOverclaim {
		hits = append(hits, "self-grill")
	}
	return hits
}

func discoveryRoute(h *Host, repo, prompt string, plan QuotaPlan) RunRoute {
	skills := referenceSkills(h, prompt, repo)
	signals := specializedSignals(prompt)
	lines := []string{"[Deepmode Route Context]", quotaHint(plan)}
	if !(len(skills) == 0) {
		lines = append(lines, "Matched reference skills: "+strings.Join(skills, ", "))
	}
	if !(len(signals) == 0) {
		lines = append(lines, "Detected task signals: "+strings.Join(signals, ", "))
	}
	route := RunRoute{PromptPrefix: "", ReasoningEffort: "medium", Skills: skills, Signals: signals}
	if plan.MeasuredSize != "none" {
		route.CompactMenu = compactMenu(h, prompt, repo)
		if route.CompactMenu != nil {
			for _, line := range menuLines(*route.CompactMenu) {
				lines = append(lines, line)
			}
		}
		var limit int
		if plan.MeasuredSize == "L" {
			limit = 6000
		} else {
			limit = 1400
		}
		v2, err := func() (*TaskIntel, error) {
			v, err := buildIntel(h, repo, prompt, limit, 2)
			if err != nil {
				return nil, err
			}
			return new(v), nil
		}()
		if err != nil {
			switch err.(type) {
			case sys.IoError:
				v2 = nil
			}
		}
		route.WorkspaceIntelligence = v2
		if route.WorkspaceIntelligence != nil {
			route.ReasoningEffort = route.WorkspaceIntelligence.ReasoningEffort
			lines = append(lines, "Pre-edit predicted risk: "+strconv.Itoa(route.WorkspaceIntelligence.RiskScore)+"/100 (static estimate).")
			lines = append(lines, route.WorkspaceIntelligence.Context)
			lines = append(lines, "Intelligence coverage: "+jsonx.Encode(route.WorkspaceIntelligence.Coverage))
		}
		lines = append(lines, "Reuse fresh proofs. Verify changed work before concluding.")
	}
	route.PromptPrefix = strings.Join(lines, "\n")
	return route
}

func reasoningArgs(h *Host, harness string, extra []string, effort string) []string {
	var args []string
	explicit := false
	for _, arg := range extra {
		if strings.HasPrefix(arg, "--dmb-routed-effort=") {
			continue
		}
		args = append(args, arg)
		key := rt.Split(arg, "=")[0]
		switch key {
		case "--effort", "--thinking", "--reasoning-effort", "--preset", "--config", "--settings", "--profile":
			explicit = true
		default:
		}
		if arg == "--external-thinking" || strings.Contains(arg, "model_reasoning_effort") {
			explicit = true
		}
	}
	if explicit || effort != "medium" && effort != "high" && effort != "low" {
		return args
	}
	if harness == "claude" && h.Env.Var("CLAUDE_CODE_EFFORT_LEVEL") == nil {
		args = append(args, "--effort")
		args = append(args, effort)
	} else if harness == "codex" {
		args = append(args, "-c")
		args = append(args, "model_reasoning_effort=\""+effort+"\"")
	} else if harness == "omp" {
		args = append(args, "--thinking")
		args = append(args, effort)
	}
	return args
}
