use crate::cli::{
    atomic_write_text_contained, ensure_contained, ensure_scratch_gitignore,
    is_symlink_or_junction, is_valid_slug, next_val, read_stdin_to_string, reject_unsafe_root,
};
use crate::seeds::{analyze_seeds, is_defect_fix, strip_reference_links};
use regex::Regex;
use serde::{Deserialize, Serialize};
use serde_json::{json, Value};
use std::collections::{HashMap, HashSet};
use std::fs;
use std::net::IpAddr;
use std::path::{Path, PathBuf};
use std::process::ExitCode;
use std::sync::OnceLock;
use url::Url;

pub const LENSES: &[(&str, &str, &str, &str)] = &[
    (
        "seam-archaeologist",
        "pod-a",
        "architecture",
        "Audit module depth, coupling seams, and git churn hotspots for structural blind spots.",
    ),
    (
        "data-state-architect",
        "pod-a",
        "architecture",
        "Audit domain types, state ownership, invariants, consistency, and schema gaps.",
    ),
    (
        "contract-boundary-auditor",
        "pod-a",
        "architecture",
        "Audit API, CLI, protocol, and trust boundaries, idempotency, and error contracts.",
    ),
    (
        "sota-paper-researcher",
        "pod-b",
        "research",
        "Search primary papers, specs, and algorithmic advances that leapfrog incremental fixes.",
    ),
    (
        "oss-prior-art-hunter",
        "pod-b",
        "research",
        "Search newest open-source repos, libraries, and shipped systems to adopt or adapt.",
    ),
    (
        "eval-oracle-scientist",
        "pod-b",
        "research",
        "Design falsifiable benchmarks, ground-truth oracles, and failure metrics missing today.",
    ),
    (
        "premise-attacker",
        "pod-c",
        "hybrid",
        "Challenge XY framing in the prompt and identify changes that remove the problem class.",
    ),
    (
        "adjacent-capability-scout",
        "pod-c",
        "hybrid",
        "Identify missing capabilities one step upstream or downstream that unlock the real goal.",
    ),
    (
        "workflow-ux-strategist",
        "pod-c",
        "hybrid",
        "Audit end-to-end human and agent workflow friction, feedback latency, and approval gates.",
    ),
    (
        "radical-simplifier",
        "pod-d",
        "architecture",
        "Apply the deletion test to collapse layers, wrappers, and state instead of adding glue.",
    ),
    (
        "scale-cost-analyst",
        "pod-d",
        "hybrid",
        "Stress-test throughput, tail latency, token or compute cost, caching, and IO bottlenecks.",
    ),
    (
        "failure-security-redteam",
        "pod-d",
        "architecture",
        "Probe adversarial inputs, race conditions, partial failures, credentials, and blast radius.",
    ),
];

pub const EIGHT_IDS: &[&str] = &[
    "seam-archaeologist",
    "data-state-architect",
    "sota-paper-researcher",
    "oss-prior-art-hunter",
    "premise-attacker",
    "adjacent-capability-scout",
    "radical-simplifier",
    "failure-security-redteam",
];

pub const FOUR_IDS: &[&str] = &[
    "seam-archaeologist",
    "sota-paper-researcher",
    "premise-attacker",
    "radical-simplifier",
];

pub const DEFAULT_PANEL_SEATS: &[&str] = &[
    "claude-haiku-5-5-high",
    "gpt-6-luna",
    "gemini-4-flash",
];

const READ_ONLY_MODES: &[&str] = &[
    "pr-review", "investigation", "grill", "self-grill", "tournament", "research", "flows",
    "architecture-review", "retro", "course", "questionnaire", "re-explain", "security-audit",
    "pr-agent", "blast-radius", "sharpen", "reflect", "recall", "interrogate", "sme-review",
    "eval", "formal-verification", "prompt-upgrade", "suggest", "runtime-forensics",
    "trace-forensics", "teach", "autoroute", "video-forensics", "gen-ui", "goal-review",
    "workspace-map", "deep-stack", "agent-collaboration", "tool-routing",
];

const LARGE_MODES: &[&str] = &[
    "work-a-queue", "run-a-goal", "phased-build", "wayfinder", "shipping", "swarm", "end-to-end",
];

const PANEL_MODES: &[&str] = &[
    "tournament", "arena", "interrogate", "security-audit", "shipping", "work-a-queue",
    "phased-build",
];

struct TournamentRegexes {
    concrete_anchor: Regex,
    env_anchor: Regex,
    clause_marker: Regex,
    clause_count: Regex,
    tournament_explicit: Regex,
    open_ambition: Regex,
    concrete_action: Regex,
    concrete_surface: Regex,
    greenfield_lead: Regex,
    sensitive_prompt: Regex,
    small_fix: Regex,
    cross_cutting: Regex,
    self_grill_core: Regex,
    self_grill_gaps: Regex,
    arch_research_gaps: Regex,
    tournament_build: Regex,
    tournament_checkpoint: Regex,
    grill: Regex,
    prior_art_new: Regex,
    receipt_file_line: Regex,
    // classify_prompt patterns
    pr_review: Regex,
    pr_conv: Regex,
    pr_num: Regex,
    land_it: Regex,
    babysit: Regex,
    issue_conv: Regex,
    github_app: Regex,
    project_brief: Regex,
    contribute: Regex,
    work_queue: Regex,
    factory_queue: Regex,
    setup: Regex,
    triage: Regex,
    sme_review: Regex,
    goal_review: Regex,
    suggest: Regex,
    gen_ui: Regex,
    spec: Regex,
    tickets: Regex,
    phased_build: Regex,
    author_skill: Regex,
    writing_agents: Regex,
    self_authoring: Regex,
    domain_model: Regex,
    research: Regex,
    flows: Regex,
    tdd: Regex,
    arch_review: Regex,
    retro: Regex,
    wizard: Regex,
    course: Regex,
    questionnaire: Regex,
    re_explain: Regex,
    handoff: Regex,
    git_guardrails: Regex,
    pre_commit: Regex,
    run_goal: Regex,
    scrape: Regex,
    collect_all: Regex,
    collect_all_excluded: Regex,
    wayfinder: Regex,
    refactoring: Regex,
    security_audit: Regex,
    no_comments: Regex,
    formal_verif: Regex,
    correct: Regex,
    fuzz: Regex,
    prompt_upgrade: Regex,
    video_forensics: Regex,
    pr_agent: Regex,
    prior_art: Regex,
    inner_loop: Regex,
    eval_mode: Regex,
    hillclimb: Regex,
    visual_e2e: Regex,
    open_design: Regex,
    agent_collab: Regex,
    tool_routing: Regex,
    prototype: Regex,
    opening_pr: Regex,
    shipping: Regex,
    pause_safely: Regex,
    session_pickup: Regex,
    worktree_cleanup: Regex,
    workspace_map: Regex,
    visual_parity: Regex,
    ref_rebuild: Regex,
    runtime_forensics: Regex,
    trace_forensics: Regex,
    teach_me: Regex,
    over_the_next: Regex,
    blast_radius: Regex,
    sharpen: Regex,
    reflect: Regex,
    recall: Regex,
    arena: Regex,
    interrogate: Regex,
    deep_stack: Regex,
    end_to_end: Regex,
    question_lead: Regex,
    mutation_verb: Regex,
    perf_issue: Regex,
    new_app: Regex,
    behavior_hint: Regex,
    build_request: Regex,
}

fn rx() -> &'static TournamentRegexes {
    static RE: OnceLock<TournamentRegexes> = OnceLock::new();
    RE.get_or_init(|| TournamentRegexes {
        concrete_anchor: Regex::new(
            r"(?i)(?:`[^`]+`|#\d+\b|\bPR\s*#?\d+\b|\bspec\s*#?\d+\b|[A-Za-z0-9_./\\-]+\.(?:py|ts|tsx|js|jsx|mjs|cjs|rs|go|java|cs|rb|php|md|json|ya?ml|toml|sql|sh|html|css)\b|\b(?:src|lib|app|packages|plugins|scripts|docs|tests|evals)/[A-Za-z0-9_./-]+|/[A-Za-z0-9_-]+/[A-Za-z0-9_/-]+|\bp9[059]\b|\b\d+\s*(?:ms|s|mb|gb|x)\b)",
        ).expect("valid regex"),
        env_anchor: Regex::new(r"\b[A-Z][A-Z0-9]*_[A-Z0-9_]+\b").expect("valid regex"),
        clause_marker: Regex::new(r"(?i)(?::\s+\w|,\s+(?:handle|store|show|create|add|mark|and\s+\w+\s+the)\b)").expect("valid regex"),
        clause_count: Regex::new(r",\s+(?:and\s+)?[a-z]+\b").expect("valid regex"),
        tournament_explicit: Regex::new(
            r"(?i)(?:^\s*tournament\b|\b(?:run|start|use|hold|do|launch)\s+(?:a\s+|the\s+)?(?:agent\s+|idea\s+|design\s+|architecture\s+|research\s+)?tournament\b|\btournament\s+(?:mode|bracket|debate|of\s+ideas|to\s+decide|on\s+(?:our|this|the)|and\s+(?:build|implement|let|wait|create|deliver|only))\b|\barena\s+debate\b|\bdebate\s+(?:research|architecture|design|system|ideas|the\s+best)\b|\b(?:architecture|architectural|research)\s+(?:gaps?|blind\s*spots?)\b|\bblind\s*spots?\b|\bwhat\s+(?:are\s+we|is\s+this\s+repo)\s+missing\b|\bpropose\s+the\s+best\s+(?:system|architecture|research|design|approach)\b|\bbest\s+(?:sota\s+)?research\s+ideas?\b|\bcompete\b.*\b(?:ideas?|agents?|proposals?|designs?)\b|\bsota\s+(?:approach|architecture|methods?|ideas?|research)\b)",
        ).expect("valid regex"),
        open_ambition: Regex::new(
            r"(?i)(?:\brethink\b|\bre-?architect\b|\bfrom\s+first\s+principles\b|\bnext[- ]gen(?:eration)?\b|\b10x\b|\bmake\s+(?:it|this|our\s+[\w\s-]+?)\s+(?:way\s+|much\s+)?(?:better|smarter|stronger|faster|modern)\b|\bupgrade\s+(?:our|the)\s+(?:architecture|system|agent|ai|stack|pipeline)\b|\bfix\s+(?:our|the)\s+(?:whole\s+)?(?:architecture|system|design)\b|\bhow\s+(?:should|would|could)\s+(?:we|i)\s+(?:build|design|evolve|redesign|rethink|architect)\b|\bfind\s+better\s+(?:examples?|ideas?|ways?|repos?|approaches?)\b|\bwhat\s+should\s+we\s+build\s+next\b|\bfigure\s+out\s+the\s+best\s+(?:way|system|architecture|direction)\b|\bexplore\s+(?:research|architectural|design)\s+(?:directions|ideas|options)\b)",
        ).expect("valid regex"),
        concrete_action: Regex::new(
            r"(?i)\b(?:add|create|implement|wire|store|expose|render|show|support|track|remember|allow|parse|validate|export|send|delete|remove|update|change|sort|filter|replace|move|configure|set\s+up|enable|disable|hide|limit|block|log|notify|sync|import|download|upload|convert|converts|compute|enforce|deploy|provision|migrate|optimize|instrument)\b",
        ).expect("valid regex"),
        concrete_surface: Regex::new(
            r"(?i)\b(?:page|endpoint|button|toggle|table|cli|flag|modal|form|route|webhook|webhooks|test|tests|file|column|header|footer|sidebar|menu|dialog|banner|card|list|row|field|input|dropdown|tab|api|command|hook|job|queue|email|emails|invoice|invoices|order|orders|cart|session|login|checkout|billing|settings|profile|user|users|token|cache|report|reports|rule|rules|siem|subscription|subscriptions|terraform|iam|policy|s3|bucket|docker|kubernetes|k8s|oauth|dashboard|animation|animations|worker|scheduler|serializer|postgres|sqlite|redis|pipeline)\b",
        ).expect("valid regex"),
        greenfield_lead: Regex::new(
            r"(?i)^\s*(?:please\s+)?(?:start|build|create|make)\s+(?:me\s+)?(?:a|an)\s+(?:[\w-]+\s+){0,3}?(?:app|tool|cli|service|site)\b",
        ).expect("valid regex"),
        sensitive_prompt: Regex::new(
            r"(?i)\b(?:auth|authentication|authori[sz]ation|oauth|jwt|session|token|secret|secrets|password|credential|credentials|rbac|acl|permission|permissions|migration|migrations|stripe|billing|payment|payments|webhook|webhooks|security|encrypt|decrypt|crypto|signature|ci\s+(?:workflow|pipeline|config|yaml|yml)|\.github/workflows|hooks?\.json|mcp_config|agents\.md|claude\.md|env\s+var|\.env|trust\s+boundary|sanitiz|parser)\b",
        ).expect("valid regex"),
        small_fix: Regex::new(
            r"(?i)\b(?:typo|one[- ]line|two[- ]line|single[- ]line|quick\s+fix|spelling|readme\.md|says\s+`[^`]+`\.\s*it\s+should\s+be)\b",
        ).expect("valid regex"),
        cross_cutting: Regex::new(
            r"(?i)\b(?:migration|migrations|across\s+the\s+repo|every\s+api|every\s+route|end[- ]to[- ]end|multi[- ]pr|sprint|sprints|new\s+module|whole\s+suite|all\s+the\s+tickets)\b",
        ).expect("valid regex"),
        self_grill_core: Regex::new(
            r"(?i)(?:\bself[- ]grill\b|\bgrill\s+(?:my|our|the|this)\s+(?:checks?|diff|tests?|code|work|evidence|assumptions?|pr|implementation)\b|\b(?:audit|stress[- ]test|challenge)\s+(?:my|our|the|this)\s+(?:checks?|tests?|evidence|assumptions?)\b|\bcheck\s+(?:my|our)\s+(?:assumptions?|blind\s*spots?|checks?)\b|\bcheck\s+if\s+(?:my|our)\s+tests?\s+are\s+actually\b|\bcheck\s+theater\b|\bjust\s+mocking\s+stuff\b|\bsanity[- ]check\s+(?:my|our|this)\s+(?:diff|checks?|work|plan)\b|\badversarial\s+self[- ]check\b|\b(?:are\s+there\s+(?:any\s+)?|find\s+(?:\d+\s+)?|look\s+for\s+(?:\d+\s+)?)overclaims?\b|\bwhat\s+(?:gaps?\s+)?did\s+(?:you|we)\s+miss\b|^\s*are\s+you\s+sure\s*[?!.]*\s*$)",
        ).expect("valid regex"),
        self_grill_gaps: Regex::new(r"(?i)\b(?:find|look\s+for|hunt(?:\s+for)?|check\s+for)\s+(?:\d+\s+)?gaps?\b").expect("valid regex"),
        arch_research_gaps: Regex::new(r"(?i)\b(?:architecture|architectural|research)\s+gaps?\b").expect("valid regex"),
        tournament_build: Regex::new(
            r"(?i)(?:^|[,;.!?]\s*|\b(?:and|then)\s+)(?:(?:please|also)\s+)*(?:(?:i\s+(?:want|need)\s+you\s+to|you\s+should)\s+)?(?:build|implement|code)\b",
        ).expect("valid regex"),
        tournament_checkpoint: Regex::new(
            "(?i)(?:\\b(?:let|allow)\\s+me\\s+(?:choose|pick|select|approve)\\b|\\b(?:ask|consult)\\s+me\\s+(?:first|before)\\b|\\b(?:wait|pause|stop)\\s+(?:for|until|at|before)\\b|\\b(?:approval|permission|consent|sign[- ]?off)\\s+(?:first|before\\s+(?:you\\s+)?(?:code|coding|implementation|implementing|building|editing))\\b|\\b(?:do\\s+not|don't|don\u{2019}t|never)\\s+(?:\\w+\\s+){0,2}(?:build|code|implement|modify|edit)\\b|\\b(?:no|without)\\s+(?:code|coding|implementation|production\\s+(?:edits|changes))\\b|\\b(?:choose|pick|select|approve)\\s+(?:first|before\\s+(?:coding|implementation|building))\\b|\\bonly\\s+(?:propose|research|plan|discuss)\\b)",
        ).expect("valid regex"),
        grill: Regex::new(
            r"(?i)(?:^\s*grill\s*[?!.]*\s*$|\bgrill\s+(?:me|this|it|my|our|with\s+docs)\b|\bare\s+you\s+sure\W+grill\b|\brecord\s+the\s+decisions\b|\bstress[- ]test\s+(?:this|my|our|the)\s+(?:plan|idea|design|spec|approach)\b|\bpoke\s+holes\s+in\b|^\s*(?:here(?:'s|\s+is)\s+(?:my|our|a)\s+)?draft\s+(?:plan|design|spec)\b|\b(?:review|check|critique)\s+(?:my|our|this)\s+draft\s+(?:plan|design|spec)\b)",
        ).expect("valid regex"),
        prior_art_new: Regex::new(r"\b(?:new|small|build|start|create)\b.*\b(?:app|tool|cli|service|site)\b").expect("valid regex"),
        receipt_file_line: Regex::new(r"^(.+?):(\d+)(?:-(\d+))?$").expect("valid regex"),
        pr_review: Regex::new(r"^\s*review\s+(?:pr\s*#?\d+|#\d+|https?://\S+/pull/\d+)\b|^\s*(?:pr\s*#?\d+|https?://\S+/pull/\d+)\s*$|\breview\s+since\s+\S+|\breview\s+my\s+branch\b").expect("valid regex"),
        pr_conv: Regex::new(r"\b(?:land|merge|finish)\b.*\b(?:on\s+your\s+own|no\s+human|bots\s+talk\s+it\s+out)\b|^\s*(?:land|merge|finish)\s+pr\s*#?\d+\b").expect("valid regex"),
        pr_num: Regex::new(r"\bpr\s*#?\d+\b").expect("valid regex"),
        land_it: Regex::new(r"\bland\s+it\b").expect("valid regex"),
        babysit: Regex::new(r"\b(?:babysit|check\s+on)\s+pr\b|\bget\s+pr\s*#?\d+\s+green\b|\bpr\s*#?\d+\b.*\b(?:until\s+it'?s\s+green|when\s+it'?s\s+green)\b").expect("valid regex"),
        issue_conv: Regex::new(r"(?:^|[^\w.~/-])@deepmodebot\s+implement\b|\bbots\s+(?:plan|discuss|implement)\s+this\s+issue\b").expect("valid regex"),
        github_app: Regex::new(r"\binstall\s+deepmodebot\s+on\s+my\s+repos\b|\brun\s+the\s+bots\s+on\s+their\s+own\b|\bauto[- ]update\s+(?:local\s+)?deepmodebot\s+copies\b|\bai\s+review\s+on\s+my\s+own\s+subscription\b|\b(?:start|stop|opt\b.*\bout\s+of)\s+the\s+bots\b").expect("valid regex"),
        project_brief: Regex::new(r"\b(?:set\b.*\bup|publish\b.*)\s+for\s+contributors\b|\bmake\s+(?:some\s+)?issues\s+(?:people|helpers)\s+can\s+pick\s+up\b").expect("valid regex"),
        contribute: Regex::new(r"\bwhat\s+can\s+i\s+work\s+on\b|\b(?:how\s+(?:can|do)\s+i\s+|want\s+to\s+|i'?d\s+like\s+to\s+|looking\s+to\s+)?contribute\s+to\s+(?:this|the)\s+(?:repo|project|codebase|open[- ]source)\b|\bhelp\s+(?:out\s+)?on\s+(?:this|the)\s+(?:repo|project)\b").expect("valid regex"),
        work_queue: Regex::new(r"\brun\s+the\s+factory\b|\bwork\s+the\s+issue\s+queue\b|\bturn\s+issues\s+into\s+prs\b|\bset\s+up\s+a\s+software\s+factory\b|\b(?:drive|work)\s+the\s+(?:board|backlog)\b|\brun\s+this\s+project\s+autonomously\b|\bkeep\s+going\s+on\s+the\s+roadmap\b|\bautopilot\b|\bstack\s+them,\s+don'?t\s+ship\b|\bbuild\s+the\s+stack,\s+i'?ll\s+land\s+it\b").expect("valid regex"),
        factory_queue: Regex::new(r"\b(?:run|start|work|drive|check|status\s+of)\s+(?:the\s+)?factory\b|\bfactory\s+(?:queue|board|backlog|run|loop|workers?)\b").expect("valid regex"),
        setup: Regex::new(r"\bset\s+up\s+deepmodebot\b|\bconfigure\s+the\s+(?:tracker|labels)\b|\badd\s+a\s+glossary\s+and\s+adrs\b").expect("valid regex"),
        triage: Regex::new(r"^\s*triage\b|\btriage\s+(?:the\s+|our\s+|open\s+|new\s+|incoming\s+)?(?:issues?|prs?|pull\s+requests?|bugs?|backlog|queue|inbox|tickets?)\b|\bwhat\s+needs\s+my\s+attention\b|\bis\s+#\d+\s+ready\s+for\s+an\s+agent\b|\bmove\s+#\d+\s+to\s+agent-ready\b").expect("valid regex"),
        sme_review: Regex::new(r"\bsme[- ]review\b|\bsme\s+in\s+the\s+loop\b|\bsubject\s+matter\s+expert\s+review\b|\bsme[-_ ]?gate\b|\bcheck\s+domain\s+invariants\b|\bcomplex[- ]domain\s+(?:customer\s+)?spec\s+(?:sanity\s+check|review)\b").expect("valid regex"),
        goal_review: Regex::new(r"\bgoal[- ]review\b|\breview\s+(?:my|our|this)\s+goal\s+with\s+(?:three|3)\s+(?:agents|reviewers)\b|\bvague\s+goal\s+into\s+measurable\s+milestones\b").expect("valid regex"),
        suggest: Regex::new(r"\b(?:deepmode(?:bot)?\s+suggest)\b|\bsuggest\s+(?:me\s+)?(?:some\s+)?(?:full[- ]scope\s+|next\s+)?prompts?\b|\bwhat\s+prompts?\s+should\s+i\s+run\b|\bwhat\s+should\s+i\s+(?:fix|work\s+on)\s+next\s+in\s+(?:this|the)\s+repo\b|\bdid\s+we\s+overclaim\b|\baudit\s+(?:for\s+)?gaps?\s+and\s+overclaims?\b").expect("valid regex"),
        gen_ui: Regex::new(r"\b(?:a2ui|gen[- ]ui)\b|\b(?:generate|build|render)\b.{0,30}\b(?:interactive\s+cockpit|ui\s+to\s+talk\s+to\s+(?:the\s+)?human)\b").expect("valid regex"),
        spec: Regex::new(r"\b(?:write|draft)\s+(?:the|a)\s+spec\b|\bturn\s+this\s+into\s+a\s+spec\b|\bspec\s+it\s+up\b").expect("valid regex"),
        tickets: Regex::new(r"\bbreak\s+this\s+into\s+tickets\b|\bsplit\s+the\s+spec\s+into\s+issues\b|\bmake\s+tickets\s+for\s+this\b").expect("valid regex"),
        phased_build: Regex::new(r"\b(?:implement|build|ship)\s+(?:the\s+)?spec(?:\s*#?\d+)?(?:\s+in\s+(?:incremental\s+)?sprints)?\b|\bbuild\s+all\s+the\s+tickets\s+on\s+one\s+branch\b|\bship\s+(?:this|it)\s+in\s+(?:incremental\s+)?sprints\b").expect("valid regex"),
        author_skill: Regex::new(r"\b(?:write|author|create|edit)\s+(?:me\s+)?a\s+skill\b|\bedit\s+skill\.md\b").expect("valid regex"),
        writing_agents: Regex::new(r"\b(?:write|edit|update|generate|regenerate|build|create|overwrite|refresh)\s+(?:an?\s+|the\s+|our\s+)?(?:agents\.md|claude\.md|a\s+rule\s+file|a?\s*subagent\s+brief)\b").expect("valid regex"),
        self_authoring: Regex::new(r"\b(?:write|improve)\s+your\s+own\s+(?:prompt|skill|goal|loop)\b|\bmake\s+yourself\s+able\s+to\b").expect("valid regex"),
        domain_model: Regex::new(r"\bwhat\s+do\s+we\s+call\s+this\b|\badd\b.*\bto\s+the\s+glossary\b|\bwrite\s+an\s+adr\b").expect("valid regex"),
        research: Regex::new(r"\bresearch\b.*\bwrite\s+it\s+up\b|\bgather\s+the\s+docs\s+on\b").expect("valid regex"),
        flows: Regex::new(r"\bwhich\s+flow\s+fits\b|\bwhat'?s\s+the\s+process\s+for\b|\bexplain\s+the\s+deepmodebot\s+workflow\b").expect("valid regex"),
        tdd: Regex::new(r"\btdd\b|\btest-first\b|\bred-green-refactor\b|\bwrite\s+integration\s+tests\b").expect("valid regex"),
        arch_review: Regex::new(r"\breview\s+the\s+architecture\b|\bwhere\s+should\s+we\s+refactor\b|\bfind\s+deepening\s+opportunities\b|\bshallow\s+modules?\b|\bmake\s+the\s+codebase\s+easier\s+for\s+agents\b").expect("valid regex"),
        retro: Regex::new(r"^\s*retro(?:spective)?\b|\bretrospective\b|\b(?:run|do|write|hold|start)\s+(?:a\s+|the\s+|our\s+)?retro\b|\b(?:session|sprint|post[- ]merge|project)\s+retro\b|\bwhat\s+should\s+we\s+change\s+after\s+this\s+session\b").expect("valid regex"),
        wizard: Regex::new(r"\bmake\s+me\s+a\s+setup\s+script\b|\bwalk\s+me\s+through\s+setting\s+up\b|\bsteps\s+only\s+a\s+human\s+can\s+do\b").expect("valid regex"),
        course: Regex::new(r"\bteach\s+me\b.*\bover\s+the\s+next\b|\bmake\s+me\s+a\s+course\b|\bcontinue\s+my\s+course\b").expect("valid regex"),
        questionnaire: Regex::new(r"\bwrite\s+questions\s+for\s+the\s+client\b|\bmake\s+a\s+questionnaire\b").expect("valid regex"),
        re_explain: Regex::new(r"\bwait,\s+what\??|\bi'?m\s+lost\b|\bsay\s+that\s+again\s+simply\b|\btoo\s+dense\b").expect("valid regex"),
        handoff: Regex::new(r"\bhand\s+this\s+off\b|\bwrite\s+a\s+handoff\b|\bcontinue\s+in\s+a\s+new\s+session\b|\bstart\s+a\s+background\s+agent\s+on\s+the\s+rest\b").expect("valid regex"),
        git_guardrails: Regex::new(r"\bblock\s+dangerous\s+git\b|\b(?:add|set\s+up)\s+git\s+safety\s+hooks\b|\bstop\s+the\s+agent\s+from\s+force-pushing\b").expect("valid regex"),
        pre_commit: Regex::new(r"\b(?:add|set\s+up)\s+pre-commit\s+hooks\b|\bset\s+up\s+(?:husky|lint-staged|lefthook|pre-commit)\b|\bformat\s+and\s+typecheck\s+on\s+commit\b").expect("valid regex"),
        run_goal: Regex::new(r"\bbe\s+my\s+chief\s+of\s+staff\b|\bgoing\s+to\s+bed\b|\bkeep\s+going\s+until\b|(?:^|[.;,]\s*)loop\s+until\b|\b(?:run|iterate|work|keep\s+running)\s+in\s+a\s+loop\s+until\b|\bloop\s+until\s+(?:it'?s?\s+|all\s+)?(?:green|done|passing|passes|clean|tests?\s+pass)\b|\bkeep\s+pushing\s+(?:it|this\s+goal)\s+forward\s+across\s+sessions\b|\bown\s+this\s+(?:goal|migration)\b|\byou\s+can\s+do\s+more\b[\s.!]*$|\byou\s+g[ai]ve\s+up\s+too\s+(?:soon|early|easily)\b|^\s*(?:(?:ok|yes|please)[\s,]+)*(?:do\s+(?:all|it\s+all|all\s+of\s+(?:it|them))|keep\s+going)[\s.!]*$").expect("valid regex"),
        scrape: Regex::new(r"\b(?:scrape|pull|archive)\b.*\b(?:page|video|channel|playlist)\b|\bget\s+his\s+diagram\b").expect("valid regex"),
        collect_all: Regex::new(r"^(?:https?://\S+\s+|please\s+|go\s+)*scrape\s|\b(?:find|get|collect|gather|clone|download|list|enumerate|catalog|scrape|archive)\s+(?:me\s+)?(?:all|every|each)\s+(?:[\w'-]+\s+){0,8}?(?:winners?|winning|hack\w{0,3}thons?|githubs?|repos?|repositories|listings?|datasets?|papers?|companies|products?)\b|\bcheck\s+(?:all|every|each)\s+(?:[\w'-]+\s+){0,4}?(?:winners?|hack\w{0,3}thons?)\b|\bput\s+(?:all|every|each)\s+(?:of\s+)?(?:(?:their|the|these|those|his|her|your|winning)\s+){0,2}(?:githubs|repos|repositories)\b|\b(?:we|you|still)(?:'re|\s+are)?\s+(?:still\s+)?miss(?:ing|ed)\s+(?:[\w'-]+\s+){0,4}?(?:winners|hack\w{0,3}thons|githubs|repos|repositories|listings|datasets|papers)\b").expect("valid regex"),
        collect_all_excluded: Regex::new(r"\b(?:fix|build|implement|refactor|debug|change|remove|delete|update)\b|\b(?:all|every|each)\s+(?:[\w'-]+\s+){0,8}?(?:bugs?|errors?|failures?|tests?|callers?|usages?|references?|places?|functions?|vulnerabilit\w+|secrets?|leaks?|todos?)\b").expect("valid regex"),
        wayfinder: Regex::new(r"\bwayfinder\b|\bchart\s+the\s+way\b|\bplan\s+this\s+migration\s+before\s+anyone\s+builds\b").expect("valid regex"),
        refactoring: Regex::new(r"\b(?:rename|extract|dedupe)\b|^\s*inline\b|\binline\s+(?:the|this|that|these|those|helper|function|method|variable|const|class|module)\b|\b(?:port|rewrite|migrate)\b.*\bto\s+another\s+language\b|\b(?:port|rewrite)\b.*\bpreserving\s+behavior\b").expect("valid regex"),
        security_audit: Regex::new(r"\bsecurity-audit\b|\baudit\s+every\s+pr\b|\badd\s+a\s+security\s+gate\b|\bsecurity\s+audit\s+of\b").expect("valid regex"),
        no_comments: Regex::new(r"\bno[- ]comments\b|\bcomment[- ]sicko\b|\b(?:remove|strip|delete|clean(?:\s+up)?)\b.{0,30}\bcomments\b").expect("valid regex"),
        formal_verif: Regex::new(r"\bformal\s+verification\b|\bmodel[- ]check(?:ing)?\b|\btla\+(?:$|[^A-Za-z0-9_])|\bstatechart\b|\blean\s*(?:4|proof|theorem|formalization)\b|\bmathlib\b|\bcomparator\b|\bnanoda\b|\b(?:formalize|prove)\s+(?:this|the)\s+(?:theorem|lemma|conjecture|invariant)\b|\bproperty[- ]based\s+ui\b|\bbombadil\b|(?:^|[^A-Za-z0-9_])\.(?:lean|tla|smt2)\b").expect("valid regex"),
        correct: Regex::new(r"\bgarden(?:ing)?\s+(?:the\s+|this\s+)?(?:codebase|repo)\b|\bcodebase\s+gardening\b|\bpattern\s+buffer\b|\bban\s+this\s+anti[- ]pattern\b|\bencode\s+(?:this\s+)?correction\b").expect("valid regex"),
        fuzz: Regex::new(r"\bfuzz\s+(?:the\s+|this\s+)?(?:release|build|app)\b|\brelease\s+fuzz(?:ing)?\b").expect("valid regex"),
        prompt_upgrade: Regex::new(r"\b(?:review|improve|upgrade|rewrite|fix|clean\s+up)\s+(?:my|this|the|a\s+user'?s?)\s+prompt\b|\bmake\s+(?:my|this)\s+prompt\s+better\b|\bconvert\s+(?:this|it|my\s+prompt)\s+to\s+a?\s*deepmode(?:bot)?\s*prompt\b|\bturn\s+this\s+into\s+a\s+(?:full[- ]scope\s+)?deepmode(?:bot)?\s+prompt\b|\bprompt[- ]upgrade\b").expect("valid regex"),
        video_forensics: Regex::new(r"\b(?:rea[- ]video|videomd|video\.md)\b|\b(?:reverse[- ]engineer|break\s+down|remake|deconstruct)\b.{0,35}\bvideo\b|\bis\s+this\s+video\s+ai\b").expect("valid regex"),
        pr_agent: Regex::new(r"\brun\s+pr-agent\b|\bwith\s+pr-agent\b").expect("valid regex"),
        prior_art: Regex::new(r"\bis\s+there\s+a\s+(?:library|project|example)\s+for\b|\bfind\s+something\s+we\s+can\s+(?:fork|copy)\b").expect("valid regex"),
        inner_loop: Regex::new(r"\binner[- ]loop\b|\b(?:ai\s+)?code\s+slop\b|\bblock\s+agent\s+slop\b").expect("valid regex"),
        eval_mode: Regex::new(r"\brun\s+(?:an?\s+|the\s+)?(?:(?:blinded|skill|prompt|workflow|routing)\s+)*eval(?:s|uation)?\b|\bbuild\s+(?:a\s+|an\s+)?(?:blinded\s+)?eval\b|\beval\s+this\s+(?:skill|prompt)\b|\beval\s+(?:playbook|suite)\b|\bcompare\s+(?:this|the)\s+(?:skill|prompt)\s+against\s+(?:baseline|the\s+version\s+without)\b").expect("valid regex"),
        hillclimb: Regex::new(r"\bhillclimb\b|\bautoresearch\b|\bfrom\s+\d+\s*(?:ms|s|%)\s+(?:down\s+(?:to|below|under)|below|under)\s+\d+|\bbelow\s+\d+\s*ms\b|\bunder\s+\d+\s*ms\b|\boptimize\s+(?:this|the)\s+(?:metric|score|pass\s+rate|throughput|latency)\s+(?:in\s+a\s+loop|iteratively|until)\b").expect("valid regex"),
        visual_e2e: Regex::new(r"\bvisual[- ]e2e\b|\be2e\s+video\b|\brecord\s+(?:a\s+|an\s+)?(?:visual\s+)?e2e\s+(?:video|recording|walkthrough)\b|\bvisual\s+e2e\s+(?:recording|review)\b").expect("valid regex"),
        open_design: Regex::new(r"\bopen[- ]design[- ]evidence\b|\bpenpot\b|\beditable\s+design\s+evidence\b").expect("valid regex"),
        agent_collab: Regex::new(r"\bagent[- ]collaboration\b|\bacp\s+session\s+identity\b|\bnative\s+sibling\s+messaging\b|\bmulti[- ]agent\s+handoff\s+mechanics\b").expect("valid regex"),
        tool_routing: Regex::new(r"\btool[- ]routing\b|\btool\s+router\b|\bwhich\s+(?:tool|capability|mcp)\s+should\s+(?:we|i)\s+use\b").expect("valid regex"),
        prototype: Regex::new(r"\bprototype\s+(?:this|it|both|the\s+two|to\s+settle)\b|\b(?:build\s+a\s+|quick\s+|throwaway\s+)(?:quick\s+|throwaway\s+|empirical\s+)?(?:prototype|spike)\b|\bsettle\s+(?:this|the)\s+fork\s+by\s+(?:running|prototyping)\b").expect("valid regex"),
        opening_pr: Regex::new(r"\bopen(?:ing)?\s+(?:a|the)\s+pr\b|\bcut\s+a\s+pr\s+for\s+(?:this|my)\s+branch\b|\bprepare\s+(?:this|my)\s+branch\s+for\s+a\s+pr\b").expect("valid regex"),
        shipping: Regex::new(r"\b(?:ship|land)\s+(?:this|the)\s+(?:pr|branch|change|release|stack)\b|\bshipping\s+playbook\b|\bverify\s+trunk\s+after\s+merge\b").expect("valid regex"),
        pause_safely: Regex::new(r"\bpause[- ]safely\b|\bpause\s+(?:safely|this\s+safely|work\s+safely|for\s+now\s+safely)\b|\bcheckpoint\s+and\s+pause\b|\bresume\s+tomorrow\b|\bstop\s+for\s+now\s+and\s+(?:save|leave)\s+a\s+resume\s+note\b").expect("valid regex"),
        session_pickup: Regex::new(r"\bsession[- ]pickup\b|\bpick\s+up\s+(?:where\s+(?:the\s+)?(?:previous|last)\s+agent|(?:this|the|a)\s+(?:handoff|paused\s+session))\b|\btake\s+over\b.*\bin[- ]flight\b|\bresume\s+from\s+(?:this|the)\s+(?:handoff|resume\s+note)\b").expect("valid regex"),
        worktree_cleanup: Regex::new(r"\bworktree[- ]cleanup\b|\b(?:clean\s*up|prune|delete|remove)\s+(?:(?:old|stale|merged|my|the)\s+)*(?:git\s+)?worktrees?\b").expect("valid regex"),
        workspace_map: Regex::new(r"\bworkspace[- ]map\b|\b(?:index|map|reindex|sync)\s+(?:(?:this|the|my|our)\s+)?(?:workspace|repo\s+symbols?|codebase\s+symbols?)\b|\b(?:list|show|map|inspect)\s+(?:(?:my|our|all|active|open|current)\s+)*(?:(?:orca|git)\s+)?worktrees?\b|\b(?:list|show)\s+(?:(?:my|our|all)\s+)?open\s+prs?\b|\b(?:find|search|locate|query|lookup|look\s+up)\s+(?:a\s+|the\s+|this\s+)?symbols?\b").expect("valid regex"),
        visual_parity: Regex::new(r"\bvisual[- ]parity\b|\bpixel[- ]exact\b|\bpixel\s+diff\b|\bpixel[- ]diff\s+zero\b|\bpixel[- ]for[- ]pixel\b|\bmatch\s+(?:this|the)\s+(?:figma|mockup|screenshot)\s+pixel\b").expect("valid regex"),
        ref_rebuild: Regex::new(r"\breference[- ]rebuild\b|\brebuild\s+(?:this|our|the)\s+[\w\s-]{0,25}ui\s+(?:to\s+match|like)\b|\bto\s+the\s+standard\s+of\b|\bclone\s+the\s+ui\s+of\b").expect("valid regex"),
        runtime_forensics: Regex::new(r"\bruntime[- ]forensics\b|\b(?:memory\s+leak|leaking\s+ram|idle\s+cpu|cpu\s+(?:100%|spike|stuck)|freez(?:e|es|ing))\b|\bdebug\s+(?:a|this)\s+live\s+(?:symptom|process|hanging\s+service)\b|\bdiagnose\s+(?:why|this)\s+live\s+(?:server|process|worker)\b").expect("valid regex"),
        trace_forensics: Regex::new(r"\btrace[- ]forensics\b|(?:^|[^A-Za-z0-9_])\.(?:cpuprofile|heapsnapshot)\b|\b(?:cpuprofile|cpu\s+profile|flame\s*graph|heap\s+dump|heap\s+snapshot|chrome\s+trace|memory\s+leak\s+trace|perf\s+trace)\b").expect("valid regex"),
        teach_me: Regex::new(r"\bteach\s+me\b|\bhelp\s+me\s+really\s+understand\b").expect("valid regex"),
        over_the_next: Regex::new(r"\bover\s+the\s+next\b").expect("valid regex"),
        blast_radius: Regex::new(r"\bblast\s+radius\b|\bwhat\s+could\s+this\s+break\b").expect("valid regex"),
        sharpen: Regex::new(r"\bsharpen\s+(?:this|my|our|the)\s+(?:prompt|task|ask|request)\b|\bmake\s+this\s+(?:prompt|task)\s+deeper\b").expect("valid regex"),
        reflect: Regex::new(r"^\s*reflect\b|\breflect\s+on\s+(?:this|the)\s+(?:session|chat|conversation|run)\b").expect("valid regex"),
        recall: Regex::new(r"\bcatch\s+me\s+up\b|\bwhere\s+did\s+i\s+leave\s+off\b|\brecall\s+my\s+work\b").expect("valid regex"),
        arena: Regex::new(r"\bthrow\s+it\s+in\s+the\s+arena\b|\barena\s+this\b").expect("valid regex"),
        interrogate: Regex::new(r"\badversarial\s+review\b|\binterrogate\s+(?:this|my|our|the)\b").expect("valid regex"),
        deep_stack: Regex::new(r"\bwhat\s+stack\b|\bpick\s+(?:a|the)\s+stack\b").expect("valid regex"),
        end_to_end: Regex::new(r"\bend[- ]to[- ]end\b.*\b(?:product|project|app)\b|\b(?:product|project|app)\b.*\bend[- ]to[- ]end\b|\bdon'?t\s+stop\s+at\s+(?:a|the)\s+(?:first\s+)?(?:slice|mvp)\b|\bidea\s+into\s+a\s+complete\b").expect("valid regex"),
        question_lead: Regex::new(r"^(?:how|where|why|what|are\s+we\s+sure|explain\s+(?:how|why|the))\b").expect("valid regex"),
        mutation_verb: Regex::new(r"\b(?:fix|build|implement|add|change|rethink|propose|make|create|remove|delete|update)\b").expect("valid regex"),
        perf_issue: Regex::new(r"\b(?:\d+(?:\.\d+)?x\s+slower|got\s+slower|slowness|p9[59]\s+(?:went\s+from|jumped|is\s+\d+|(?:tail\s+)?latency)|tail\s+latency|latency\s+(?:spike|regression)|cache\s+misses|memory\s+layout|hits\s+oom|n\+1\s+quer(?:y|ies)|(?:optimize|speed\s+up)\b.{0,45}\b(?:endpoint|route|query|queries|api|backend|server|db\s+pooling|memory\s+layout|throughput|latency|serialization|pool))\b").expect("valid regex"),
        new_app: Regex::new(r"\bnew\s+(?:app|tool|cli|service|site)\b").expect("valid regex"),
        behavior_hint: Regex::new(r"(?i)\bthat\s+\w+|\bfor\s+\w+ing\b").expect("valid regex"),
        build_request: Regex::new(r"\b(?:build|create|make|start|implement|port|ship|turn|app|tool|cli|service|agent|system)\b").expect("valid regex"),
    })
}

fn matches_self_grill(text: &str) -> bool {
    let r = rx();
    if r.self_grill_core.is_match(text) {
        return true;
    }
    r.self_grill_gaps.is_match(text) && !r.arch_research_gaps.is_match(text)
}

pub fn count_concrete_anchors(prompt: &str) -> usize {
    let r = rx();
    let prompt = &strip_reference_links(prompt);
    let mut hits: HashSet<String> = r
        .concrete_anchor
        .find_iter(prompt)
        .map(|m| m.as_str().to_ascii_lowercase())
        .collect();
    for m in r.env_anchor.find_iter(prompt) {
        hits.insert(m.as_str().to_string());
    }
    let clause_markers = r.clause_marker.find_iter(prompt).count();
    hits.len() + usize::from(clause_markers >= 2)
}

pub fn estimate_route_profile(
    mode: &str,
    intent: &str,
    text: &str,
    lower: &str,
    _anchors: usize,
    empty_dir: bool,
) -> (String, String, String, String, Vec<String>) {
    let r = rx();
    let sensitive = r.sensitive_prompt.is_match(text) || r.env_anchor.is_match(text);
    let cross_cutting = r.cross_cutting.is_match(lower);
    let clause_count = r.clause_count.find_iter(lower).count();

    let size = if mode == "prior-art" {
        if empty_dir || r.prior_art_new.is_match(lower) {
            "L"
        } else {
            "none"
        }
    } else if mode == "inner-loop" {
        if intent == "audit" {
            "none"
        } else if cross_cutting {
            "L"
        } else {
            "M"
        }
    } else if READ_ONLY_MODES.contains(&mode) {
        "none"
    } else if LARGE_MODES.contains(&mode) {
        "L"
    } else if matches!(mode, "bug-fix" | "pr-conversation" | "refactoring")
        && r.small_fix.is_match(text)
        && !sensitive
        && !cross_cutting
    {
        "S"
    } else if matches!(mode, "feature" | "refactoring" | "tdd")
        && (cross_cutting || (sensitive && clause_count >= 2))
    {
        "L"
    } else {
        "M"
    };

    let self_grill = if mode == "self-grill" {
        "checks"
    } else if matches!(
        mode,
        "grill" | "wayfinder" | "spec" | "architect" | "sme-review" | "goal-review"
    ) {
        "plan"
    } else if size == "L" || (size == "M" && sensitive) {
        "both"
    } else if size == "M" {
        "checks"
    } else {
        "none"
    };

    let (model_tier, effort) = if size == "S" {
        ("S", "low")
    } else if matches!(
        mode,
        "investigation" | "recall" | "flows" | "worktree-cleanup" | "workspace-map"
    ) {
        ("S", "medium")
    } else if size == "L"
        || matches!(
            mode,
            "tournament"
                | "architecture-review"
                | "security-audit"
                | "interrogate"
                | "arena"
                | "formal-verification"
        )
    {
        ("L", "xhigh")
    } else if sensitive
        || matches!(
            mode,
            "grill"
                | "self-grill"
                | "sharpen"
                | "reflect"
                | "sme-review"
                | "goal-review"
                | "pr-review"
                | "blast-radius"
                | "eval"
                | "prompt-upgrade"
                | "suggest"
        )
    {
        ("L", "high")
    } else {
        ("M", "medium")
    };

    let panel_seats = if size == "L" || PANEL_MODES.contains(&mode) {
        DEFAULT_PANEL_SEATS.iter().map(|s| s.to_string()).collect()
    } else {
        Vec::new()
    };

    (
        size.to_string(),
        self_grill.to_string(),
        model_tier.to_string(),
        effort.to_string(),
        panel_seats,
    )
}

pub fn classify_prompt(prompt: &str, has_factory: bool, empty_dir: bool) -> Value {
    let text = prompt.split_whitespace().collect::<Vec<_>>().join(" ");
    let lower = text.to_ascii_lowercase();
    let anchors = count_concrete_anchors(&text);
    let seeds = analyze_seeds(&text);
    let r = rx();

    let out = |mode: &str, intent: &str, vagueness: &str, reason: &str, checkpoint: bool| -> Value {
        let (final_intent, final_cp) = if mode == "tournament" {
            let build_requested =
                r.greenfield_lead.is_match(&text) || r.tournament_build.is_match(&text);
            let i = if build_requested { "execute" } else { "discover" };
            let cp = !build_requested || r.tournament_checkpoint.is_match(&text);
            (i, cp)
        } else {
            (intent, checkpoint)
        };
        let (size, self_grill, model_tier, effort, panel_seats) =
            estimate_route_profile(mode, final_intent, &text, &lower, anchors, empty_dir);
        json!({
            "mode": mode,
            "size": size,
            "intent": final_intent,
            "vagueness": vagueness,
            "self_grill": self_grill,
            "model_tier": model_tier,
            "effort": effort,
            "panel_seats": panel_seats,
            "checkpoint_before_code": final_cp,
            "anchors": anchors,
            "reference_seeds": seeds.seeds,
            "de_anchor_required": seeds.de_anchor_required,
            "reason": reason,
        })
    };

    if r.pr_review.is_match(&lower) {
        return out("pr-review", "audit", "low", "Explicit PR or branch review request.", false);
    }
    if r.pr_conv.is_match(&lower) || (r.pr_num.is_match(&lower) && r.land_it.is_match(&lower)) {
        return out("pr-conversation", "execute", "low", "Autonomous PR landing request.", false);
    }
    if r.babysit.is_match(&lower) {
        return out("babysit", "execute", "low", "PR babysitting and check resolution request.", false);
    }
    if r.issue_conv.is_match(&lower) {
        return out("issue-conversation", "execute", "low", "Bot issue conversation request.", false);
    }
    if r.github_app.is_match(&lower) {
        return out("github-app", "execute", "low", "GitHub App bot setup or control request.", false);
    }
    if r.project_brief.is_match(&lower) {
        return out("project-brief", "execute", "low", "Maintainer contributor-onboarding request.", false);
    }
    if r.contribute.is_match(&lower) {
        return out("contribute", "execute", "low", "Contributor task-picking request.", false);
    }
    if r.work_queue.is_match(&lower) || (has_factory && r.factory_queue.is_match(&lower)) {
        return out("work-a-queue", "execute", "low", "Queue, factory, or backlog execution request.", false);
    }
    if r.setup.is_match(&lower) {
        return out("setup", "execute", "low", "Repository tracker and conventions setup request.", false);
    }
    if r.triage.is_match(&lower) {
        return out("triage", "execute", "low", "Issue or PR triage request.", false);
    }
    if r.sme_review.is_match(&lower) {
        return out("sme-review", "audit", "low", "Complex-domain SME review or gate check.", false);
    }
    if r.goal_review.is_match(&lower) {
        return out("goal-review", "audit", "medium", "Goal milestone drafting and three-reviewer goal review.", false);
    }
    if r.suggest.is_match(&lower) {
        return out("suggest", "audit", "low", "Repository gap/overclaim scan and full-scope prompt suggestion request.", false);
    }
    if r.gen_ui.is_match(&lower) {
        return out("gen-ui", "execute", "low", "Declarative A2UI v1.0 surface or interactive human cockpit request.", false);
    }
    if matches_self_grill(&text) {
        return out("self-grill", "audit", "low", "Adversarial Prosecutor self-grill audit of gaps, overclaims, checks, or diff.", false);
    }
    if r.grill.is_match(&text) {
        return out("grill", "stress-test", "medium", "Plan or design stress-test request.", false);
    }
    if r.spec.is_match(&lower) {
        return out("spec", "execute", "low", "Specification authoring request.", false);
    }
    if r.tickets.is_match(&lower) {
        return out("tickets", "execute", "low", "Ticket breakdown request.", false);
    }
    if r.phased_build.is_match(&lower) {
        return out("phased-build", "execute", "low", "Spec implementation across tickets or incremental sprints.", false);
    }
    if r.author_skill.is_match(&lower) {
        return out("authoring-a-skill", "execute", "low", "Skill authoring request.", false);
    }
    if r.writing_agents.is_match(&lower) {
        return out("writing-for-agents", "execute", "low", "Agent instruction or brief authoring request.", false);
    }
    if r.self_authoring.is_match(&lower) {
        return out("self-authoring", "execute", "low", "Self-authoring workflow request.", false);
    }
    if r.domain_model.is_match(&lower) {
        return out("domain-model", "execute", "low", "Glossary or ADR domain-modeling request.", false);
    }
    if r.research.is_match(&lower) {
        return out("research", "question", "low", "Cited repository research note request.", false);
    }
    if r.flows.is_match(&lower) {
        return out("flows", "question", "low", "Workflow explanation request.", false);
    }
    if r.tdd.is_match(&lower) {
        return out("tdd", "execute", "low", "Test-first build or integration test request.", false);
    }
    if r.arch_review.is_match(&lower) {
        return out("architecture-review", "audit", "low", "Codebase structural refactoring scan.", false);
    }
    if r.retro.is_match(&lower) {
        return out("retro", "audit", "low", "Session retrospective request.", false);
    }
    if r.wizard.is_match(&lower) {
        return out("wizard", "execute", "low", "Guided human-step wizard request.", false);
    }
    if r.course.is_match(&lower) {
        return out("course", "question", "low", "Multi-session learning course request.", false);
    }
    if r.questionnaire.is_match(&lower) {
        return out("questionnaire", "question", "low", "Stakeholder questionnaire request.", false);
    }
    if r.re_explain.is_match(&lower) {
        return out("re-explain", "question", "low", "Plain-language re-explanation request.", false);
    }
    if r.handoff.is_match(&lower) {
        return out("handoff", "execute", "low", "Session handoff document request.", false);
    }
    if r.git_guardrails.is_match(&lower) {
        return out("git-guardrails", "execute", "low", "Git safety hook setup request.", false);
    }
    if r.pre_commit.is_match(&lower) {
        return out("pre-commit", "execute", "low", "Pre-commit hook setup request.", false);
    }
    if r.run_goal.is_match(&lower) {
        return out("run-a-goal", "execute", "low", "Sustained autonomous goal execution request.", false);
    }
    if r.scrape.is_match(&lower) {
        return out("scrape", "execute", "low", "Media or page archive request.", false);
    }
    if r.collect_all.is_match(&lower) && !r.collect_all_excluded.is_match(&lower) {
        return out("scrape", "execute", "low", "Collect-everything request across every source.", false);
    }
    if r.wayfinder.is_match(&lower) {
        return out("wayfinder", "chart", "high", "Multi-session foggy route mapping request.", false);
    }
    if r.refactoring.is_match(&lower) {
        return out("refactoring", "execute", "low", "Behavior-preserving structural change.", false);
    }
    if r.security_audit.is_match(&lower) {
        return out("security-audit", "audit", "low", "Security audit request.", false);
    }
    if r.no_comments.is_match(&lower) {
        return out("no-comments", "execute", "low", "Code comment removal and workaround cleanup request.", false);
    }
    if r.formal_verif.is_match(&lower) {
        return out("formal-verification", "audit", "low", "Formal verification, theorem proving, model checking, or invariant check.", false);
    }
    if r.correct.is_match(&lower) {
        return out("correct", "execute", "low", "Codebase gardening and structural anti-pattern elimination request.", false);
    }
    if r.fuzz.is_match(&lower) {
        return out("swarm", "audit", "low", "Release fuzzing swarm over the real build.", false);
    }
    if r.prompt_upgrade.is_match(&lower) {
        return out("prompt-upgrade", "stress-test", "low", "Prompt review and full-scope Deepmode prompt compilation request.", false);
    }
    if r.video_forensics.is_match(&lower) {
        return out("video-forensics", "audit", "low", "Shot-by-shot video forensics, VIDEO.md breakdown, or remake plan.", false);
    }
    if r.pr_agent.is_match(&lower) {
        return out("pr-agent", "audit", "low", "PR-Agent review pass request.", false);
    }
    if r.prior_art.is_match(&lower) {
        return out("prior-art", "question", "low", "Prior-art search request.", false);
    }
    if r.inner_loop.is_match(&lower) {
        let intent = if lower.contains("audit") { "audit" } else { "execute" };
        return out("inner-loop", intent, "low", "Inner-loop gate hardening or audit request.", false);
    }
    if r.eval_mode.is_match(&lower) {
        return out("eval", "audit", "low", "Skill or workflow evaluation request.", false);
    }
    if r.hillclimb.is_match(&lower) {
        return out("hillclimb", "execute", "low", "Iterative metric-improvement loop request.", false);
    }
    if r.visual_e2e.is_match(&lower) {
        return out("visual-e2e", "execute", "low", "Visual E2E recording and image-review request.", false);
    }
    if r.open_design.is_match(&lower) {
        return out("open-design-evidence", "execute", "low", "Editable design evidence or Penpot workflow request.", false);
    }
    if r.agent_collab.is_match(&lower) {
        return out("agent-collaboration", "question", "low", "Native agent collaboration and ACP handoff mechanics.", false);
    }
    if r.tool_routing.is_match(&lower) {
        return out("tool-routing", "question", "low", "Tool and capability routing request.", false);
    }
    if r.prototype.is_match(&lower) {
        return out("prototype", "execute", "low", "Empirical prototype to settle a technical fork.", false);
    }
    if r.opening_pr.is_match(&lower) {
        return out("opening-a-pr", "execute", "low", "PR preparation and opening workflow.", false);
    }
    if r.shipping.is_match(&lower) {
        return out("shipping", "execute", "low", "PR shipping and post-merge verification workflow.", false);
    }
    if r.pause_safely.is_match(&lower) {
        return out("pause-safely", "execute", "low", "Safe pause and resume-note capture.", false);
    }
    if r.session_pickup.is_match(&lower) {
        return out("session-pickup", "execute", "low", "Resuming work from a handoff or paused session.", false);
    }
    if r.worktree_cleanup.is_match(&lower) {
        return out("worktree-cleanup", "execute", "low", "Git worktree and branch cleanup.", false);
    }
    if r.workspace_map.is_match(&lower) {
        return out("workspace-map", "question", "low", "Workspace, worktree, PR, or FTS5 symbol index lookup.", false);
    }
    if r.visual_parity.is_match(&lower) {
        return out("visual-parity", "execute", "low", "Pixel-exact UI visual parity work.", false);
    }
    if r.ref_rebuild.is_match(&lower) {
        return out("reference-rebuild", "execute", "low", "UI rebuild against a named reference app.", false);
    }
    if r.runtime_forensics.is_match(&lower) {
        return out("runtime-forensics", "audit", "low", "Live runtime symptom forensics.", false);
    }
    if r.trace_forensics.is_match(&lower) {
        return out("trace-forensics", "audit", "low", "Profile, trace, or heap-dump forensics.", false);
    }
    if r.teach_me.is_match(&lower) && !r.over_the_next.is_match(&lower) {
        return out("teach", "question", "low", "Guided conceptual explanation request.", false);
    }
    if r.blast_radius.is_match(&lower) {
        return out("blast-radius", "audit", "low", "Diff blast-radius and hidden breakage analysis.", false);
    }
    if r.sharpen.is_match(&lower) {
        return out("sharpen", "stress-test", "medium", "Prompt deepening and external-oracle sharpening request.", false);
    }
    if r.reflect.is_match(&lower) {
        return out("reflect", "audit", "low", "Session transcript reflection and skill improvement request.", false);
    }
    if r.recall.is_match(&lower) {
        return out("recall", "question", "low", "Recent work and thread recall request.", false);
    }
    if r.arena.is_match(&lower) {
        return out("arena", "discover", "medium", "Parallel candidate bakeoff with cross-judge and grafting.", false);
    }
    if r.interrogate.is_match(&lower) {
        return out("interrogate", "audit", "low", "Run-proved adversarial interrogation request.", false);
    }
    if r.deep_stack.is_match(&lower) && !r.greenfield_lead.is_match(&text) {
        return out("deep-stack", "question", "low", "Stack choice only, no build requested.", false);
    }
    if r.end_to_end.is_match(&lower) {
        return out("end-to-end", "execute", "low", "Full-scope product delivery across every slice.", false);
    }
    if r.tournament_explicit.is_match(&text) {
        let vag = if anchors == 0 { "high" } else { "medium" };
        return out(
            "tournament",
            "discover",
            vag,
            "Prompt asks for tournament competition or architecture and research gap discovery.",
            true,
        );
    }
    if r.open_ambition.is_match(&text) && anchors <= 1 {
        return out(
            "tournament",
            "discover",
            "high",
            "High-level open architectural or research ambition without concrete implementation anchors.",
            true,
        );
    }
    if r.question_lead.is_match(&lower) && !r.mutation_verb.is_match(&lower) {
        return out("investigation", "question", "low", "Read-only codebase question.", false);
    }
    if r.perf_issue.is_match(&lower) {
        return out("perf-issue", "execute", "low", "Measured performance regression or backend hot-path optimization.", false);
    }
    if let Some(m) = r.greenfield_lead.find(&text) {
        if empty_dir || r.new_app.is_match(&lower) {
            let rem = text[m.end()..].trim_matches(|c: char| c.is_whitespace() || matches!(c, '.' | ',' | ':' | ';' | '-'));
            let has_behavior = !rem.is_empty()
                && (count_concrete_anchors(rem) >= 1
                    || r.concrete_action.is_match(rem)
                    || r.behavior_hint.is_match(rem));
            if has_behavior {
                return out("prior-art", "execute", "low", "Greenfield app with concrete behaviors starts at prior-art.", false);
            }
            return out(
                "tournament",
                "execute",
                "high",
                "Greenfield request has no concrete behaviors yet, so explore competing system shapes first.",
                false,
            );
        }
    }
    if is_defect_fix(&text) {
        return out("bug-fix", "execute", "low", "Concrete defect reproduction and fix.", false);
    }
    if anchors == 0 && seeds.has_unpinned_link() {
        if r.build_request.is_match(&lower) {
            return out(
                "prior-art",
                "execute",
                "medium",
                "Build request seeded by an outside link starts at prior-art to compare it with alternatives.",
                false,
            );
        }
        return out(
            "research",
            "question",
            "medium",
            "An outside link without a build request needs a multi-source comparison.",
            false,
        );
    }
    if anchors >= 1 || (r.concrete_action.is_match(&text) && r.concrete_surface.is_match(&text)) {
        return out("feature", "execute", "low", "Concrete feature request with identifiable target behavior.", false);
    }
    if r.concrete_action.is_match(&text) {
        return out(
            "grill",
            "stress-test",
            "medium",
            "Goal names an action without concrete UI or API details, so resolve decisions before coding.",
            false,
        );
    }
    out(
        "tournament",
        "discover",
        "high",
        "Underspecified goal with no concrete file, symbol, or behavioral anchor.",
        true,
    )
}

// ============================================================================
// Bracket State Machine
// ============================================================================

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct Receipt {
    pub kind: String,
    pub raw: String,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct Pitch {
    pub title: String,
    pub thesis: String,
    pub gap_kind: String,
    pub receipts: Vec<Receipt>,
    #[serde(default)]
    pub counter_risk: String,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct Graft {
    pub from: String,
    #[serde(rename = "match")]
    pub match_id: String,
    pub insight: String,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct Entrant {
    pub id: String,
    pub pod: String,
    pub default_gap_kind: String,
    pub mandate: String,
    pub status: String,
    pub pitch: Option<Pitch>,
    #[serde(default)]
    pub grafts: Vec<Graft>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub dropout_reason: Option<String>,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct Rebuttal {
    pub entrant: String,
    pub target: String,
    pub attack: String,
    pub receipt: Receipt,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct MatchResult {
    pub winner: Option<String>,
    pub losers: Vec<String>,
    #[serde(default, skip_serializing_if = "std::ops::Not::not")]
    pub forfeit: bool,
    pub judge_model: String,
    pub verified_receipt: Option<Receipt>,
    pub rationale: String,
    pub graft: Option<Graft>,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct BracketMatch {
    pub id: String,
    pub round: u32,
    pub label: String,
    pub entrants: Vec<String>,
    pub next_match: Option<String>,
    #[serde(default)]
    pub rebuttals: Vec<Rebuttal>,
    pub result: Option<MatchResult>,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct TournamentState {
    pub slug: String,
    pub root: String,
    pub prompt: String,
    #[serde(default)]
    pub seed_blind_prompt: String,
    pub entrant_count: usize,
    pub entrants: Vec<Entrant>,
    pub matches: Vec<BracketMatch>,
    pub champion: Option<String>,
    pub runner_up: Option<String>,
}

pub fn select_lenses(count: usize) -> Result<Vec<Entrant>, String> {
    let chosen: Vec<(&str, &str, &str, &str)> = match count {
        12 => LENSES.to_vec(),
        8 => LENSES
            .iter()
            .copied()
            .filter(|(id, _, _, _)| EIGHT_IDS.contains(id))
            .collect(),
        4 => LENSES
            .iter()
            .copied()
            .filter(|(id, _, _, _)| FOUR_IDS.contains(id))
            .collect(),
        _ => return Err("--entrants must be 12, 8, or 4".to_string()),
    };
    Ok(chosen
        .into_iter()
        .map(|(eid, pod, kind, mandate)| Entrant {
            id: eid.to_string(),
            pod: pod.to_string(),
            default_gap_kind: kind.to_string(),
            mandate: mandate.to_string(),
            status: "active".to_string(),
            pitch: None,
            grafts: Vec::new(),
            dropout_reason: None,
        })
        .collect())
}

pub fn build_matches(entrants: &[Entrant]) -> Vec<BracketMatch> {
    let ids: Vec<String> = entrants.iter().map(|e| e.id.clone()).collect();
    let mk = |id: &str, round: u32, label: &str, ents: Vec<String>, next: Option<&str>| BracketMatch {
        id: id.to_string(),
        round,
        label: label.to_string(),
        entrants: ents,
        next_match: next.map(String::from),
        rebuttals: Vec::new(),
        result: None,
    };
    match ids.len() {
        12 => vec![
            mk("pod-a", 1, "Pod A (Architecture and boundaries)", ids[0..3].to_vec(), Some("sf-1")),
            mk("pod-b", 1, "Pod B (SOTA research and prior art)", ids[3..6].to_vec(), Some("sf-1")),
            mk("pod-c", 1, "Pod C (Premise and product strategy)", ids[6..9].to_vec(), Some("sf-2")),
            mk("pod-d", 1, "Pod D (Subtraction, scale, and red-team)", ids[9..12].to_vec(), Some("sf-2")),
            mk("sf-1", 2, "Semifinal 1 (Architecture vs research)", Vec::new(), Some("final")),
            mk("sf-2", 2, "Semifinal 2 (Premise vs resilience)", Vec::new(), Some("final")),
            mk("final", 3, "Championship final", Vec::new(), None),
        ],
        8 => vec![
            mk("qf-1", 1, "Quarterfinal 1", ids[0..2].to_vec(), Some("sf-1")),
            mk("qf-2", 1, "Quarterfinal 2", ids[2..4].to_vec(), Some("sf-1")),
            mk("qf-3", 1, "Quarterfinal 3", ids[4..6].to_vec(), Some("sf-2")),
            mk("qf-4", 1, "Quarterfinal 4", ids[6..8].to_vec(), Some("sf-2")),
            mk("sf-1", 2, "Semifinal 1", Vec::new(), Some("final")),
            mk("sf-2", 2, "Semifinal 2", Vec::new(), Some("final")),
            mk("final", 3, "Championship final", Vec::new(), None),
        ],
        _ => vec![
            mk("sf-1", 1, "Semifinal 1", ids[0..2.min(ids.len())].to_vec(), Some("final")),
            mk("sf-2", 1, "Semifinal 2", ids[2.min(ids.len())..ids.len()].to_vec(), Some("final")),
            mk("final", 2, "Championship final", Vec::new(), None),
        ],
    }
}

fn is_global_ip(ip: IpAddr) -> bool {
    match ip {
        IpAddr::V4(v4) => {
            !v4.is_private()
                && !v4.is_loopback()
                && !v4.is_link_local()
                && !v4.is_broadcast()
                && !v4.is_documentation()
                && !v4.is_unspecified()
                && !v4.is_multicast()
                && v4.octets()[0] != 0
                && !(v4.octets()[0] == 100 && (v4.octets()[1] & 0xc0) == 64)
        }
        IpAddr::V6(v6) => {
            if v6.is_loopback() || v6.is_unspecified() || v6.is_multicast() {
                return false;
            }
            if let Some(v4) = v6.to_ipv4_mapped().or_else(|| v6.to_ipv4()) {
                return is_global_ip(IpAddr::V4(v4));
            }
            let segs = v6.segments();
            let is_doc = segs[0] == 0x2001 && segs[1] == 0x0db8;
            let is_nat64 = segs[0] == 0x0064
                && segs[1] == 0xff9b
                && ((segs[2] == 0 && segs[3] == 0 && segs[4] == 0 && segs[5] == 0)
                    || segs[2] == 1);
            (segs[0] & 0xfe00) != 0xfc00
                && (segs[0] & 0xffc0) != 0xfe80
                && !is_doc
                && !is_nat64
        }
    }
}

pub fn validate_https_url(text: &str) -> Result<Receipt, String> {
    if text.chars().any(char::is_whitespace) {
        return Err(format!("URL receipt must be an https:// URL with a public host: {text:?}"));
    }
    let parsed = Url::parse(text)
        .map_err(|_| format!("URL receipt must be an https:// URL with a public host: {text:?}"))?;
    if parsed.scheme() != "https" {
        return Err(format!("URL receipt must be an https:// URL with a public host: {text:?}"));
    }
    let Some(host_raw) = parsed.host_str() else {
        return Err(format!("URL receipt must be an https:// URL with a public host: {text:?}"));
    };
    let host = host_raw.trim_matches(|c| c == '[' || c == ']').trim_end_matches('.').to_ascii_lowercase();
    if host == "localhost"
        || host.ends_with(".localhost")
        || host.ends_with(".local")
        || host.ends_with(".internal")
    {
        return Err(format!("URL receipt cannot target local or internal host: {host}"));
    }
    if let Ok(ip) = host.parse::<IpAddr>() {
        if !is_global_ip(ip) {
            return Err(format!("URL receipt cannot target non-public IP address: {host}"));
        }
    }
    Ok(Receipt {
        kind: "url".to_string(),
        raw: text.to_string(),
    })
}

pub fn validate_receipt(raw: &str, root: &Path) -> Result<Receipt, String> {
    let text = raw.trim();
    if text.is_empty() {
        return Err("receipt cannot be empty".to_string());
    }
    if text.starts_with("http://") {
        return Err("URL receipt must use https://, not http://".to_string());
    }
    if text.starts_with("https://") {
        return validate_https_url(text);
    }
    if let Some(body) = text.strip_prefix("cmd:") {
        let b = body.trim();
        let Some((cmd_part, out_part)) = b.split_once("->") else {
            return Err("probe receipt must use 'cmd:<command> -> <observed output>'".to_string());
        };
        if cmd_part.trim().is_empty() || out_part.trim().is_empty() {
            return Err("probe receipt needs both command and observed output".to_string());
        }
        return Ok(Receipt {
            kind: "probe".to_string(),
            raw: text.to_string(),
        });
    }
    let Some(caps) = rx().receipt_file_line.captures(text) else {
        return Err(format!(
            "invalid receipt {text:?}: expected '<repo-rel-path>:<line>', 'https://...', or 'cmd:<cmd> -> <out>'"
        ));
    };
    let rel_path = &caps[1];
    let start: usize = caps[2].parse().map_err(|_| "invalid start line".to_string())?;
    let end: usize = caps
        .get(3)
        .map(|m| m.as_str().parse().unwrap_or(start))
        .unwrap_or(start);
    let rel_obj = Path::new(rel_path);
    if rel_path.starts_with('/')
        || rel_path.starts_with('\\')
        || rel_obj.is_absolute()
        || (rel_path.len() >= 2 && rel_path.as_bytes()[1] == b':')
        || rel_obj.components().any(|c| matches!(c, std::path::Component::ParentDir))
    {
        return Err(format!(
            "repo receipt must be a relative path inside root without '..': {rel_path}"
        ));
    }
    let candidate = ensure_contained(&root.join(rel_obj), root)?;
    if !candidate.is_file() {
        return Err(format!("receipt file does not exist inside root: {rel_path}"));
    }
    let bytes = fs::read(&candidate).map_err(|e| e.to_string())?;
    let line_count = bytes.split(|&b| b == b'\n').count().max(1);
    let adjusted_lines = if bytes.ends_with(b"\n") && line_count > 1 {
        line_count - 1
    } else {
        line_count
    }
    .max(1);
    if start < 1 || end < start || end > adjusted_lines {
        return Err(format!(
            "receipt line {start}-{end} out of range for {rel_path} ({adjusted_lines} lines)"
        ));
    }
    Ok(Receipt {
        kind: "repo".to_string(),
        raw: text.to_string(),
    })
}

pub fn load_state(tdir: &Path) -> Result<(PathBuf, PathBuf, TournamentState), String> {
    if is_symlink_or_junction(tdir) {
        return Err(format!("refusing symlink tournament directory: {}", tdir.display()));
    }
    let resolved_dir = dmb_core::paths::real_path(tdir);
    let raw_state_path = resolved_dir.join("bracket.json");
    if is_symlink_or_junction(&raw_state_path) || !raw_state_path.is_file() {
        return Err(format!(
            "missing or unsafe tournament state: {}",
            raw_state_path.display()
        ));
    }
    let raw = fs::read_to_string(&raw_state_path).map_err(|e| e.to_string())?;
    let state: TournamentState = serde_json::from_str(&raw).map_err(|e| e.to_string())?;
    if !is_valid_slug(&state.slug) {
        return Err(format!("invalid slug in tournament state: {:?}", state.slug));
    }
    let root = reject_unsafe_root(Path::new(&state.root))?;
    let expected = ensure_contained(
        &root
            .join(".scratch")
            .join("tournaments")
            .join(&state.slug)
            .join("bracket.json"),
        &root,
    )?;
    if dmb_core::paths::norm_compare_key(&raw_state_path)
        != dmb_core::paths::norm_compare_key(&expected)
    {
        return Err(format!(
            "tournament state {} does not match contained path {}",
            raw_state_path.display(),
            expected.display()
        ));
    }
    Ok((expected, root, state))
}

fn save_state(state_path: &Path, root: &Path, state: &TournamentState) -> Result<(), String> {
    let text = format!(
        "{}\n",
        serde_json::to_string_pretty(state).map_err(|e| e.to_string())?
    );
    atomic_write_text_contained(state_path, &text, root)
}

fn unfinished_feeders(state: &TournamentState, match_id: &str) -> Vec<String> {
    state
        .matches
        .iter()
        .filter(|m| m.next_match.as_deref() == Some(match_id) && m.result.is_none())
        .map(|m| m.id.clone())
        .collect()
}

fn entrant_status<'a>(state: &'a TournamentState, eid: &str) -> Option<&'a str> {
    state
        .entrants
        .iter()
        .find(|e| e.id == eid)
        .map(|e| e.status.as_str())
}

fn entrant_has_pitch(state: &TournamentState, eid: &str) -> bool {
    state
        .entrants
        .iter()
        .find(|e| e.id == eid)
        .map(|e| e.pitch.is_some())
        .unwrap_or(false)
}

fn propagate_forfeits(state: &mut TournamentState) {
    loop {
        let mut changed = false;
        let match_ids: Vec<String> = state.matches.iter().map(|m| m.id.clone()).collect();
        for mid in match_ids {
            let unfinished = unfinished_feeders(state, &mid);
            if !unfinished.is_empty() {
                continue;
            }
            let has_feeders = state
                .matches
                .iter()
                .any(|m| m.next_match.as_deref() == Some(mid.as_str()));
            let Some(m_idx) = state.matches.iter().position(|m| m.id == mid) else {
                continue;
            };
            if state.matches[m_idx].result.is_some() {
                continue;
            }
            let ents = state.matches[m_idx].entrants.clone();
            let active = ents
                .iter()
                .any(|eid| entrant_status(state, eid) == Some("active"));
            if active {
                continue;
            }
            if (!ents.is_empty() || has_feeders)
                && ents
                    .iter()
                    .all(|eid| entrant_status(state, eid) == Some("dropout"))
            {
                state.matches[m_idx].result = Some(MatchResult {
                    winner: None,
                    losers: Vec::new(),
                    forfeit: true,
                    judge_model: "forfeit".to_string(),
                    verified_receipt: None,
                    rationale: "All entrants in match dropped out.".to_string(),
                    graft: None,
                });
                changed = true;
            }
        }
        if !changed {
            break;
        }
    }
}

fn match_is_ready(state: &TournamentState, m: &BracketMatch) -> bool {
    if m.result.is_some() || !unfinished_feeders(state, &m.id).is_empty() {
        return false;
    }
    let active: Vec<&String> = m
        .entrants
        .iter()
        .filter(|eid| entrant_status(state, eid) == Some("active"))
        .collect();
    !active.is_empty() && active.iter().all(|eid| entrant_has_pitch(state, eid))
}

fn fallback_runner_up(state: &TournamentState, champion_id: &str) -> Option<String> {
    for m in state.matches.iter().rev() {
        if let Some(ref res) = m.result {
            if res.forfeit {
                continue;
            }
            for lid in &res.losers {
                if lid != champion_id && entrant_has_pitch(state, lid) {
                    return Some(lid.clone());
                }
            }
        }
    }
    None
}

pub fn init_tournament(
    root: &Path,
    slug: &str,
    prompt: &str,
    entrants_count: usize,
    force: bool,
) -> Result<Value, String> {
    let safe_root = reject_unsafe_root(root)?;
    if !is_valid_slug(slug) {
        return Err("--slug must be kebab-case (a-z0-9 and '-')".to_string());
    }
    let cleaned_prompt = prompt.trim_start_matches('\u{feff}').trim();
    if cleaned_prompt.is_empty() {
        return Err("--prompt must be non-empty".to_string());
    }
    let scratch = ensure_scratch_gitignore(&safe_root)?;
    let tdir = ensure_contained(&scratch.join("tournaments").join(slug), &safe_root)?;
    let state_path = ensure_contained(&tdir.join("bracket.json"), &safe_root)?;
    fs::create_dir_all(&tdir).map_err(|e| e.to_string())?;
    if state_path.exists() && !force {
        return Err(format!(
            "tournament already exists at {} (pass --force to overwrite)",
            state_path.display()
        ));
    }
    let entrants = select_lenses(entrants_count)?;
    let matches = build_matches(&entrants);
    let state = TournamentState {
        slug: slug.to_string(),
        root: safe_root.to_string_lossy().to_string(),
        prompt: cleaned_prompt.to_string(),
        seed_blind_prompt: analyze_seeds(cleaned_prompt).seed_blind_prompt,
        entrant_count: entrants.len(),
        entrants,
        matches,
        champion: None,
        runner_up: None,
    };
    save_state(&state_path, &safe_root, &state)?;
    Ok(json!({
        "dir": tdir.to_string_lossy().to_string(),
        "seed_blind_prompt": state.seed_blind_prompt,
        "entrant_count": state.entrant_count,
        "entrants": state.entrants,
        "matches": state.matches,
    }))
}

pub fn record_pitch(
    tdir: &Path,
    entrant_id: &str,
    title: &str,
    thesis: &str,
    gap_kind: &str,
    raw_receipts: &[String],
    counter_risk: &str,
) -> Result<usize, String> {
    let title = title.trim();
    let thesis = thesis.trim();
    if title.is_empty() {
        return Err("--title must be non-empty".to_string());
    }
    if thesis.is_empty() {
        return Err("--thesis must be non-empty".to_string());
    }
    if !matches!(gap_kind, "architecture" | "research" | "hybrid") {
        return Err(format!(
            "invalid --gap-kind {gap_kind:?}; expected architecture, research, or hybrid"
        ));
    }
    if raw_receipts.is_empty() {
        return Err("at least one --receipt is required".to_string());
    }
    let (state_path, root, mut state) = load_state(tdir)?;
    let already_judged = state
        .matches
        .iter()
        .any(|m| m.result.is_some() && m.entrants.iter().any(|e| e == entrant_id));
    if already_judged {
        return Err(format!(
            "entrant {entrant_id} has an already judged match; its pitch is frozen"
        ));
    }
    let receipts: Vec<Receipt> = raw_receipts
        .iter()
        .map(|r| validate_receipt(r, &root))
        .collect::<Result<Vec<_>, _>>()?;
    let Some(entrant) = state.entrants.iter_mut().find(|e| e.id == entrant_id) else {
        return Err(format!("unknown entrant: {entrant_id}"));
    };
    if entrant.status != "active" {
        return Err(format!("entrant {entrant_id} is {}", entrant.status));
    }
    let count = receipts.len();
    entrant.pitch = Some(Pitch {
        title: title.to_string(),
        thesis: thesis.to_string(),
        gap_kind: gap_kind.to_string(),
        receipts,
        counter_risk: counter_risk.trim().to_string(),
    });
    save_state(&state_path, &root, &state)?;
    Ok(count)
}

pub fn record_rebut(
    tdir: &Path,
    match_id: &str,
    entrant_id: &str,
    target_id: &str,
    attack: &str,
    raw_receipt: &str,
) -> Result<(), String> {
    let attack = attack.trim();
    if attack.is_empty() {
        return Err("--attack must be non-empty".to_string());
    }
    if entrant_id == target_id {
        return Err("--entrant and --target must differ".to_string());
    }
    let (state_path, root, mut state) = load_state(tdir)?;
    let pending = unfinished_feeders(&state, match_id);
    if !pending.is_empty() {
        return Err(format!(
            "match {match_id} waits on feeder matches: {}",
            pending.join(", ")
        ));
    }
    let Some(m_idx) = state.matches.iter().position(|m| m.id == match_id) else {
        return Err(format!("unknown match: {match_id}"));
    };
    if state.matches[m_idx].result.is_some() {
        return Err(format!("match {match_id} is already judged"));
    }
    for eid in [entrant_id, target_id] {
        if !state.matches[m_idx].entrants.iter().any(|e| e == eid) {
            return Err(format!("{eid} is not in match {match_id}"));
        }
        let Some(ent) = state.entrants.iter().find(|e| e.id == eid) else {
            return Err(format!("unknown entrant: {eid}"));
        };
        if ent.status != "active" {
            return Err(format!(
                "entrant {eid} is {} and cannot participate in rebuttals",
                ent.status
            ));
        }
        if ent.pitch.is_none() {
            return Err(format!("entrant {eid} has not submitted a pitch yet"));
        }
    }
    let receipt = validate_receipt(raw_receipt, &root)?;
    state.matches[m_idx].rebuttals.push(Rebuttal {
        entrant: entrant_id.to_string(),
        target: target_id.to_string(),
        attack: attack.to_string(),
        receipt,
    });
    save_state(&state_path, &root, &state)
}

pub fn record_dropout(tdir: &Path, entrant_id: &str, reason: &str) -> Result<(), String> {
    let reason = reason.trim();
    if reason.is_empty() {
        return Err("--reason must be non-empty".to_string());
    }
    let (state_path, root, mut state) = load_state(tdir)?;
    if state.champion.as_deref() == Some(entrant_id) {
        return Err(format!(
            "cannot mark crowned champion {entrant_id} as dropout"
        ));
    }
    let Some(ent) = state.entrants.iter_mut().find(|e| e.id == entrant_id) else {
        return Err(format!("unknown entrant: {entrant_id}"));
    };
    if ent.status != "active" {
        return Err(format!("entrant {entrant_id} is already {}", ent.status));
    }
    ent.status = "dropout".to_string();
    ent.dropout_reason = Some(reason.to_string());
    propagate_forfeits(&mut state);
    save_state(&state_path, &root, &state)
}

#[allow(clippy::too_many_arguments)]
pub fn record_judge(
    tdir: &Path,
    match_id: &str,
    winner_id: &str,
    judge_model: &str,
    verified_receipt: &str,
    rationale: &str,
    graft_from: &str,
    graft_insight: &str,
) -> Result<Option<String>, String> {
    let judge_model = judge_model.trim();
    let rationale = rationale.trim();
    if judge_model.is_empty() {
        return Err("--judge-model must be non-empty".to_string());
    }
    if rationale.is_empty() {
        return Err("--rationale must be non-empty".to_string());
    }
    let (state_path, root, mut state) = load_state(tdir)?;
    let pending = unfinished_feeders(&state, match_id);
    if !pending.is_empty() {
        return Err(format!(
            "match {match_id} waits on feeder matches: {}",
            pending.join(", ")
        ));
    }
    let Some(m_idx) = state.matches.iter().position(|m| m.id == match_id) else {
        return Err(format!("unknown match: {match_id}"));
    };
    if state.matches[m_idx].result.is_some() {
        return Err(format!("match {match_id} is already judged"));
    }
    let active: Vec<String> = state.matches[m_idx]
        .entrants
        .iter()
        .filter(|eid| entrant_status(&state, eid) == Some("active"))
        .cloned()
        .collect();
    if active.is_empty() {
        return Err(format!("match {match_id} has no active entrants"));
    }
    let unpitched: Vec<String> = active
        .iter()
        .filter(|eid| !entrant_has_pitch(&state, eid))
        .cloned()
        .collect();
    if !unpitched.is_empty() {
        return Err(format!(
            "match {match_id} has entrants without pitches: {}",
            unpitched.join(", ")
        ));
    }
    if !active.iter().any(|e| e == winner_id) {
        return Err(format!(
            "winner {winner_id} is not an active entrant in {match_id}"
        ));
    }
    let verified = validate_receipt(verified_receipt, &root)?;
    let losers: Vec<String> = active
        .iter()
        .filter(|e| e.as_str() != winner_id)
        .cloned()
        .collect();
    let mut graft_record = None;
    if !graft_insight.is_empty() || !graft_from.is_empty() {
        if graft_insight.trim().is_empty() || graft_from.trim().is_empty() {
            return Err("--graft and --graft-from must be provided together".to_string());
        }
        if !losers.iter().any(|l| l == graft_from) {
            return Err(format!(
                "--graft-from {graft_from} is not an eliminated opponent in {match_id}"
            ));
        }
        let gr = Graft {
            from: graft_from.to_string(),
            match_id: match_id.to_string(),
            insight: graft_insight.trim().to_string(),
        };
        if let Some(winner) = state.entrants.iter_mut().find(|e| e.id == winner_id) {
            winner.grafts.push(gr.clone());
        }
        graft_record = Some(gr);
    }

    for lid in &losers {
        if let Some(ent) = state.entrants.iter_mut().find(|e| e.id == *lid) {
            ent.status = "eliminated".to_string();
        }
    }

    let next_match = state.matches[m_idx].next_match.clone();
    state.matches[m_idx].result = Some(MatchResult {
        winner: Some(winner_id.to_string()),
        losers: losers.clone(),
        forfeit: false,
        judge_model: judge_model.to_string(),
        verified_receipt: Some(verified),
        rationale: rationale.to_string(),
        graft: graft_record,
    });

    if let Some(ref nxt_id) = next_match {
        if let Some(nxt) = state.matches.iter_mut().find(|m| m.id == *nxt_id) {
            if !nxt.entrants.iter().any(|e| e == winner_id) {
                nxt.entrants.push(winner_id.to_string());
            }
        }
    } else {
        state.champion = Some(winner_id.to_string());
        state.runner_up = losers
            .first()
            .cloned()
            .or_else(|| fallback_runner_up(&state, winner_id));
    }

    save_state(&state_path, &root, &state)?;
    Ok(next_match)
}

pub fn build_ranked_portfolio(state: &TournamentState) -> Vec<Value> {
    let mut round_elim_tier: HashMap<String, usize> = HashMap::new();
    let mut judge_verified_by_ent: HashMap<String, Vec<String>> = HashMap::new();
    for m in &state.matches {
        let Some(ref res) = m.result else {
            continue;
        };
        if res.forfeit {
            continue;
        }
        let tier = if m.id == "final" {
            1
        } else if m.id.starts_with("sf-") {
            2
        } else {
            3
        };
        if let (Some(ref w), Some(ref vr)) = (&res.winner, &res.verified_receipt) {
            let list = judge_verified_by_ent.entry(w.clone()).or_default();
            if !list.contains(&vr.raw) {
                list.push(vr.raw.clone());
            }
        }
        for lid in &res.losers {
            let entry = round_elim_tier.entry(lid.clone()).or_insert(9);
            if tier < *entry {
                *entry = tier;
            }
        }
    }
    let mut grafted_from: HashMap<String, Vec<String>> = HashMap::new();
    for ent in &state.entrants {
        for g in &ent.grafts {
            grafted_from
                .entry(g.from.clone())
                .or_default()
                .push(g.insight.clone());
        }
    }

    let mut rows: Vec<((usize, std::cmp::Reverse<usize>, usize), Value)> = Vec::new();
    for (idx, ent) in state.entrants.iter().enumerate() {
        let Some(ref pitch) = ent.pitch else {
            continue;
        };
        let (tier, stage_label) = if state.champion.as_deref() == Some(ent.id.as_str()) {
            (0, "Champion".to_string())
        } else if state.runner_up.as_deref() == Some(ent.id.as_str()) {
            (1, "Runner-Up".to_string())
        } else if round_elim_tier.get(&ent.id) == Some(&2) {
            (2, "Semifinalist".to_string())
        } else if round_elim_tier.get(&ent.id) == Some(&3) {
            (3, "Round 1 Contender".to_string())
        } else {
            let mut c = ent.status.chars();
            let cap = match c.next() {
                None => "Active".to_string(),
                Some(f) => f.to_uppercase().collect::<String>() + c.as_str(),
            };
            (4, cap)
        };
        let mut trusted = judge_verified_by_ent
            .get(&ent.id)
            .cloned()
            .unwrap_or_default();
        for r in &pitch.receipts {
            if r.kind == "file" && !trusted.contains(&r.raw) {
                trusted.push(r.raw.clone());
            }
        }
        let g_ins = grafted_from.get(&ent.id).cloned().unwrap_or_default();
        let g_len = g_ins.len();
        rows.push((
            (tier, std::cmp::Reverse(g_len), idx),
            json!({
                "entrant": ent.id,
                "stage": stage_label,
                "gap_kind": pitch.gap_kind,
                "title": pitch.title,
                "thesis": pitch.thesis,
                "verified_receipts": trusted,
                "submitted_receipt_count": pitch.receipts.len(),
                "counter_risk": pitch.counter_risk,
                "grafted_insights": g_ins,
            }),
        ));
    }
    rows.sort_by(|a, b| a.0.cmp(&b.0));
    rows.into_iter()
        .enumerate()
        .map(|(i, (_, mut v))| {
            v["rank"] = json!(i + 1);
            v
        })
        .collect()
}

pub fn status_summary(tdir: &Path) -> Result<Value, String> {
    let (_, _, state) = load_state(tdir)?;
    let pending_pitches: Vec<String> = state
        .entrants
        .iter()
        .filter(|e| e.status == "active" && e.pitch.is_none())
        .map(|e| e.id.clone())
        .collect();
    let ready_matches: Vec<String> = state
        .matches
        .iter()
        .filter(|m| match_is_ready(&state, m))
        .map(|m| m.id.clone())
        .collect();
    let ranked_portfolio = build_ranked_portfolio(&state);
    Ok(json!({
        "slug": state.slug,
        "entrant_count": state.entrant_count,
        "pending_pitches": pending_pitches,
        "ready_matches": ready_matches,
        "champion": state.champion,
        "runner_up": state.runner_up,
        "ranked_portfolio_count": ranked_portfolio.len(),
        "ranked_portfolio": ranked_portfolio,
    }))
}

pub fn render_markdown(state: &TournamentState) -> Result<String, String> {
    let Some(ref champ_id) = state.champion else {
        return Err("cannot render proposal before Championship final is judged".to_string());
    };
    let champ = state
        .entrants
        .iter()
        .find(|e| e.id == *champ_id)
        .ok_or_else(|| format!("unknown champion: {champ_id}"))?;
    let cp = champ
        .pitch
        .as_ref()
        .ok_or_else(|| "champion missing pitch".to_string())?;

    let mut lines = vec![
        format!("# Tournament proposal: {}", cp.title),
        String::new(),
        format!("**Prompt:** {}", state.prompt),
        format!("**Champion lens:** `{}` ({} gap)", champ.id, cp.gap_kind),
        String::new(),
        "## Champion thesis".to_string(),
        String::new(),
        cp.thesis.clone(),
        String::new(),
        "### Submitted receipts (not independently verified)".to_string(),
    ];
    for r in &cp.receipts {
        lines.push(format!("- [{}] `{}`", r.kind, r.raw));
    }
    lines.push(String::new());
    lines.push("### Judge-verified receipts".to_string());
    for m in &state.matches {
        if let Some(ref res) = m.result {
            if res.winner.as_deref() == Some(champ.id.as_str()) {
                if let Some(ref vr) = res.verified_receipt {
                    lines.push(format!(
                        "- `{}` (judge `{}`): `{}`",
                        m.id, res.judge_model, vr.raw
                    ));
                }
            }
        }
    }
    if !champ.grafts.is_empty() {
        lines.push(String::new());
        lines.push("### Grafted insights from eliminated contenders".to_string());
        for g in &champ.grafts {
            lines.push(format!("- From `{}` ({}): {}", g.from, g.match_id, g.insight));
        }
    }
    if !cp.counter_risk.is_empty() {
        lines.push(String::new());
        lines.push(format!("**Primary risk to watch:** {}", cp.counter_risk));
    }

    let final_res = state
        .matches
        .iter()
        .find(|m| m.id == "final")
        .and_then(|m| m.result.as_ref());
    if let Some(ref ru_id) = state.runner_up {
        if let Some(ru) = state.entrants.iter().find(|e| e.id == *ru_id) {
            if let Some(ref rp) = ru.pitch {
                lines.push(String::new());
                lines.push(format!(
                    "## Runner-up counter-thesis: {} (`{}`)",
                    rp.title, ru.id
                ));
                lines.push(String::new());
                lines.push(rp.thesis.clone());
                if let Some(fr) = final_res {
                    let vr = fr
                        .verified_receipt
                        .as_ref()
                        .map(|r| r.raw.as_str())
                        .unwrap_or("");
                    lines.push(String::new());
                    lines.push(format!(
                        "**Why Champion won the final:** {} (judge `{}`, checked `{}`).",
                        fr.rationale, fr.judge_model, vr
                    ));
                }
            }
        }
    } else {
        lines.push(String::new());
        lines.push("## Runner-up counter-thesis".to_string());
        lines.push(String::new());
        lines.push("No opposing finalist survived upstream dropouts.".to_string());
    }

    let portfolio = build_ranked_portfolio(state);
    if !portfolio.is_empty() {
        lines.push(String::new());
        lines.push(format!(
            "## Full Ranked High-Leverage Portfolio ({} pitched lenses)",
            portfolio.len()
        ));
        lines.push(String::new());
        for item in &portfolio {
            let v_rcpts: Vec<&str> = item["verified_receipts"]
                .as_array()
                .map(|a| a.iter().filter_map(Value::as_str).collect())
                .unwrap_or_default();
            let rcpt_str = if !v_rcpts.is_empty() {
                format!(
                    "Verified/disk receipts: {}",
                    v_rcpts
                        .iter()
                        .map(|r| format!("`{r}`"))
                        .collect::<Vec<_>>()
                        .join(", ")
                )
            } else {
                format!(
                    "Submitted receipts: {} (unjudged)",
                    item["submitted_receipt_count"]
                )
            };
            let g_list: Vec<&str> = item["grafted_insights"]
                .as_array()
                .map(|a| a.iter().filter_map(Value::as_str).collect())
                .unwrap_or_default();
            let graft_tag = if !g_list.is_empty() {
                format!(" | Grafted insight: {}", g_list.join("; "))
            } else {
                String::new()
            };
            let risk = item["counter_risk"].as_str().unwrap_or("");
            let risk_tag = if !risk.is_empty() {
                format!(" | Risk: {risk}")
            } else {
                String::new()
            };
            lines.push(format!(
                "{}. **[{} · `{}` · {}] {}** — {} ({}{}{})",
                item["rank"],
                item["stage"].as_str().unwrap_or(""),
                item["entrant"].as_str().unwrap_or(""),
                item["gap_kind"].as_str().unwrap_or(""),
                item["title"].as_str().unwrap_or(""),
                item["thesis"].as_str().unwrap_or(""),
                rcpt_str,
                graft_tag,
                risk_tag
            ));
        }
    }

    lines.push(String::new());
    lines.push("## Bracket ledger".to_string());
    lines.push(String::new());
    for m in &state.matches {
        let Some(ref res) = m.result else {
            continue;
        };
        if res.forfeit || res.winner.is_none() {
            lines.push(format!(
                "- **{} (`{}`)**: forfeited (all entrants dropped out).",
                m.label, m.id
            ));
            continue;
        }
        let graft_note = res
            .graft
            .as_ref()
            .map(|g| format!(", grafted from `{}`", g.from))
            .unwrap_or_default();
        let outcome = if !res.losers.is_empty() {
            format!(
                "beat {}",
                res.losers
                    .iter()
                    .map(|l| format!("`{l}`"))
                    .collect::<Vec<_>>()
                    .join(", ")
            )
        } else {
            "advanced unopposed".to_string()
        };
        let vr = res
            .verified_receipt
            .as_ref()
            .map(|r| r.raw.as_str())
            .unwrap_or("");
        lines.push(format!(
            "- **{} (`{}`)**: `{}` {} (judge `{}`, verified `{}`{}). {}",
            m.label,
            m.id,
            res.winner.as_deref().unwrap_or(""),
            outcome,
            res.judge_model,
            vr,
            graft_note,
            res.rationale
        ));
    }

    let mut gate_prompt = if state.runner_up.is_some() {
        "Discovery-only requests: reply with **Champion**, **Runner-Up**, or a constraint adjustment before implementation.".to_string()
    } else {
        "Discovery-only requests: reply with **Champion** or a constraint adjustment before implementation.".to_string()
    };
    gate_prompt.push_str(" For an original build request, continue with Champion within the existing delivery scope unless the user asked to choose first.");
    lines.push(String::new());
    lines.push("## Decision gate".to_string());
    lines.push(String::new());
    lines.push(gate_prompt);
    Ok(lines.join("\n") + "\n")
}

pub fn render_report(tdir: &Path, out_arg: Option<&str>) -> Result<(PathBuf, String), String> {
    let (state_path, root, state) = load_state(tdir)?;
    let md = render_markdown(&state)?;
    let candidate = match out_arg {
        Some(o) if !o.is_empty() => {
            let p = Path::new(o);
            if p.is_absolute() {
                p.to_path_buf()
            } else {
                root.join(p)
            }
        }
        _ => state_path
            .parent()
            .unwrap_or(&root)
            .join("proposal.md"),
    };
    let out_path = ensure_contained(&candidate, &root)?;
    atomic_write_text_contained(&out_path, &md, &root)?;
    Ok((out_path, md))
}

fn detect_repo_signals(root_arg: Option<&Path>) -> (bool, bool) {
    let Some(r) = root_arg else {
        return (false, false);
    };
    let resolved = dmb_core::paths::real_path(r);
    if !resolved.is_dir() {
        return (false, false);
    }
    let has_factory = resolved.join("factory.json").is_file();
    let empty_dir = fs::read_dir(&resolved)
        .map(|rd| {
            rd.flatten()
                .filter(|e| {
                    let n = e.file_name();
                    let s = n.to_string_lossy();
                    s != ".scratch" && s != ".DS_Store"
                })
                .count()
                == 0
        })
        .unwrap_or(false);
    (has_factory, empty_dir)
}

pub fn run_cli(args: &[String]) -> ExitCode {
    let Some(cmd) = args.first().map(String::as_str) else {
        eprintln!("usage: tournament <route|init|pitch|submit|rebut|dropout|judge|advance|status|rank|render|report> ...");
        return ExitCode::from(2);
    };
    let rest = &args[1..];
    match cmd {
        "-h" | "--help" | "help" => {
            println!("tournament <route|init|pitch|submit|rebut|dropout|judge|advance|status|rank|render|report>");
            ExitCode::SUCCESS
        }
        "route" => cli_route(rest),
        "init" => cli_init(rest),
        "pitch" | "submit" => cli_pitch(rest),
        "rebut" => cli_rebut(rest),
        "dropout" => cli_dropout(rest),
        "judge" | "advance" => cli_judge(rest),
        "status" | "rank" => cli_status(rest),
        "render" | "report" => cli_render(rest),
        other => {
            eprintln!("tournament: unknown subcommand {other:?}");
            ExitCode::from(2)
        }
    }
}

fn cli_route(args: &[String]) -> ExitCode {
    let mut prompt = String::new();
    let mut use_stdin = false;
    let mut root: Option<PathBuf> = None;
    let mut has_factory = false;
    let mut empty_dir = false;
    let mut as_json = false;
    let mut i = 0;
    while i < args.len() {
        match args[i].as_str() {
            "--stdin" => use_stdin = true,
            "--root" => match next_val(args, &mut i, "--root") {
                Ok(v) => root = Some(PathBuf::from(v)),
                Err(e) => {
                    eprintln!("{e}");
                    return ExitCode::from(2);
                }
            },
            "--has-factory" => has_factory = true,
            "--empty-dir" => empty_dir = true,
            "--json" => as_json = true,
            "--prompt" => match next_val(args, &mut i, "--prompt") {
                Ok(v) => prompt = v.to_string(),
                Err(e) => {
                    eprintln!("{e}");
                    return ExitCode::from(2);
                }
            },
            other if !other.starts_with("--") && prompt.is_empty() => prompt = other.to_string(),
            other => {
                eprintln!("tournament route: unknown arg {other:?}");
                return ExitCode::from(2);
            }
        }
        i += 1;
    }
    let raw = if use_stdin || prompt == "-" {
        match read_stdin_to_string() {
            Ok(s) => s,
            Err(e) => {
                eprintln!("{e}");
                return ExitCode::from(2);
            }
        }
    } else {
        prompt
    };
    let cleaned = raw.trim_start_matches('\u{feff}').trim();
    if cleaned.is_empty() {
        eprintln!("prompt must be non-empty");
        return ExitCode::from(2);
    }
    let (af, ae) = detect_repo_signals(root.as_deref());
    let verdict = classify_prompt(cleaned, has_factory || af, empty_dir || ae);
    if as_json {
        println!("{}", serde_json::to_string_pretty(&verdict).unwrap_or_default());
    } else {
        let gate = if verdict["checkpoint_before_code"].as_bool().unwrap_or(false) {
            "checkpoint"
        } else {
            "direct"
        };
        println!(
            "mode={} intent={} vagueness={} gate={gate}",
            verdict["mode"].as_str().unwrap_or(""),
            verdict["intent"].as_str().unwrap_or(""),
            verdict["vagueness"].as_str().unwrap_or("")
        );
        println!("reason: {}", verdict["reason"].as_str().unwrap_or(""));
    }
    ExitCode::SUCCESS
}

fn cli_init(args: &[String]) -> ExitCode {
    let mut root: Option<PathBuf> = None;
    let mut slug: Option<String> = None;
    let mut prompt = String::new();
    let mut prompt_stdin = false;
    let mut entrants = 12usize;
    let mut force = false;
    let mut as_json = false;
    let mut i = 0;
    while i < args.len() {
        match args[i].as_str() {
            "--root" => match next_val(args, &mut i, "--root") {
                Ok(v) => root = Some(PathBuf::from(v)),
                Err(e) => {
                    eprintln!("{e}");
                    return ExitCode::from(2);
                }
            },
            "--slug" => match next_val(args, &mut i, "--slug") {
                Ok(v) => slug = Some(v.to_string()),
                Err(e) => {
                    eprintln!("{e}");
                    return ExitCode::from(2);
                }
            },
            "--prompt" => match next_val(args, &mut i, "--prompt") {
                Ok(v) => prompt = v.to_string(),
                Err(e) => {
                    eprintln!("{e}");
                    return ExitCode::from(2);
                }
            },
            "--prompt-stdin" => prompt_stdin = true,
            "--entrants" => match next_val(args, &mut i, "--entrants").and_then(|v| v.parse().map_err(|_| "invalid --entrants".to_string())) {
                Ok(v) => entrants = v,
                Err(e) => {
                    eprintln!("{e}");
                    return ExitCode::from(2);
                }
            },
            "--force" => force = true,
            "--json" => as_json = true,
            other => {
                eprintln!("tournament init: unknown arg {other:?}");
                return ExitCode::from(2);
            }
        }
        i += 1;
    }
    let (Some(root), Some(slug)) = (root, slug) else {
        eprintln!("tournament init requires --root and --slug");
        return ExitCode::from(2);
    };
    let raw_prompt = if prompt_stdin || prompt == "-" {
        match read_stdin_to_string() {
            Ok(s) => s,
            Err(e) => {
                eprintln!("{e}");
                return ExitCode::from(2);
            }
        }
    } else {
        prompt
    };
    match init_tournament(&root, &slug, &raw_prompt, entrants, force) {
        Ok(payload) => {
            if as_json {
                println!("{}", serde_json::to_string_pretty(&payload).unwrap_or_default());
            } else {
                println!(
                    "initialized {}-entrant tournament at {}",
                    payload["entrant_count"],
                    payload["dir"].as_str().unwrap_or("")
                );
            }
            ExitCode::SUCCESS
        }
        Err(e) => {
            eprintln!("tournament init: {e}");
            ExitCode::from(2)
        }
    }
}

fn cli_pitch(args: &[String]) -> ExitCode {
    let mut dir: Option<PathBuf> = None;
    let mut entrant: Option<String> = None;
    let mut title: Option<String> = None;
    let mut thesis: Option<String> = None;
    let mut gap_kind: Option<String> = None;
    let mut receipts: Vec<String> = Vec::new();
    let mut counter_risk = String::new();
    let mut i = 0;
    while i < args.len() {
        match args[i].as_str() {
            "--dir" => match next_val(args, &mut i, "--dir") {
                Ok(v) => dir = Some(PathBuf::from(v)),
                Err(e) => {
                    eprintln!("{e}");
                    return ExitCode::from(2);
                }
            },
            "--entrant" => match next_val(args, &mut i, "--entrant") {
                Ok(v) => entrant = Some(v.to_string()),
                Err(e) => {
                    eprintln!("{e}");
                    return ExitCode::from(2);
                }
            },
            "--title" => match next_val(args, &mut i, "--title") {
                Ok(v) => title = Some(v.to_string()),
                Err(e) => {
                    eprintln!("{e}");
                    return ExitCode::from(2);
                }
            },
            "--thesis" => match next_val(args, &mut i, "--thesis") {
                Ok(v) => thesis = Some(v.to_string()),
                Err(e) => {
                    eprintln!("{e}");
                    return ExitCode::from(2);
                }
            },
            "--gap-kind" => match next_val(args, &mut i, "--gap-kind") {
                Ok(v) => gap_kind = Some(v.to_string()),
                Err(e) => {
                    eprintln!("{e}");
                    return ExitCode::from(2);
                }
            },
            "--receipt" => match next_val(args, &mut i, "--receipt") {
                Ok(v) => receipts.push(v.to_string()),
                Err(e) => {
                    eprintln!("{e}");
                    return ExitCode::from(2);
                }
            },
            "--counter-risk" => match next_val(args, &mut i, "--counter-risk") {
                Ok(v) => counter_risk = v.to_string(),
                Err(e) => {
                    eprintln!("{e}");
                    return ExitCode::from(2);
                }
            },
            other => {
                eprintln!("tournament pitch: unknown arg {other:?}");
                return ExitCode::from(2);
            }
        }
        i += 1;
    }
    let (Some(dir), Some(entrant), Some(title), Some(thesis), Some(gap_kind)) =
        (dir, entrant, title, thesis, gap_kind)
    else {
        eprintln!("tournament pitch requires --dir, --entrant, --title, --thesis, --gap-kind, --receipt");
        return ExitCode::from(2);
    };
    match record_pitch(&dir, &entrant, &title, &thesis, &gap_kind, &receipts, &counter_risk) {
        Ok(n) => {
            let noun = if n == 1 { "receipt" } else { "receipts" };
            println!("recorded pitch for {entrant} ({n} submitted {noun})");
            ExitCode::SUCCESS
        }
        Err(e) => {
            eprintln!("tournament pitch: {e}");
            ExitCode::from(2)
        }
    }
}

fn cli_rebut(args: &[String]) -> ExitCode {
    let mut dir: Option<PathBuf> = None;
    let mut match_id: Option<String> = None;
    let mut entrant: Option<String> = None;
    let mut target: Option<String> = None;
    let mut attack: Option<String> = None;
    let mut receipt: Option<String> = None;
    let mut i = 0;
    while i < args.len() {
        match args[i].as_str() {
            "--dir" => match next_val(args, &mut i, "--dir") {
                Ok(v) => dir = Some(PathBuf::from(v)),
                Err(e) => {
                    eprintln!("{e}");
                    return ExitCode::from(2);
                }
            },
            "--match" => match next_val(args, &mut i, "--match") {
                Ok(v) => match_id = Some(v.to_string()),
                Err(e) => {
                    eprintln!("{e}");
                    return ExitCode::from(2);
                }
            },
            "--entrant" => match next_val(args, &mut i, "--entrant") {
                Ok(v) => entrant = Some(v.to_string()),
                Err(e) => {
                    eprintln!("{e}");
                    return ExitCode::from(2);
                }
            },
            "--target" => match next_val(args, &mut i, "--target") {
                Ok(v) => target = Some(v.to_string()),
                Err(e) => {
                    eprintln!("{e}");
                    return ExitCode::from(2);
                }
            },
            "--attack" => match next_val(args, &mut i, "--attack") {
                Ok(v) => attack = Some(v.to_string()),
                Err(e) => {
                    eprintln!("{e}");
                    return ExitCode::from(2);
                }
            },
            "--receipt" => match next_val(args, &mut i, "--receipt") {
                Ok(v) => receipt = Some(v.to_string()),
                Err(e) => {
                    eprintln!("{e}");
                    return ExitCode::from(2);
                }
            },
            other => {
                eprintln!("tournament rebut: unknown arg {other:?}");
                return ExitCode::from(2);
            }
        }
        i += 1;
    }
    let (Some(dir), Some(match_id), Some(entrant), Some(target), Some(attack), Some(receipt)) =
        (dir, match_id, entrant, target, attack, receipt)
    else {
        eprintln!("tournament rebut requires --dir, --match, --entrant, --target, --attack, --receipt");
        return ExitCode::from(2);
    };
    match record_rebut(&dir, &match_id, &entrant, &target, &attack, &receipt) {
        Ok(()) => {
            println!("recorded rebuttal in {match_id}: {entrant} against {target}");
            ExitCode::SUCCESS
        }
        Err(e) => {
            eprintln!("tournament rebut: {e}");
            ExitCode::from(2)
        }
    }
}

fn cli_dropout(args: &[String]) -> ExitCode {
    let mut dir: Option<PathBuf> = None;
    let mut entrant: Option<String> = None;
    let mut reason: Option<String> = None;
    let mut i = 0;
    while i < args.len() {
        match args[i].as_str() {
            "--dir" => match next_val(args, &mut i, "--dir") {
                Ok(v) => dir = Some(PathBuf::from(v)),
                Err(e) => {
                    eprintln!("{e}");
                    return ExitCode::from(2);
                }
            },
            "--entrant" => match next_val(args, &mut i, "--entrant") {
                Ok(v) => entrant = Some(v.to_string()),
                Err(e) => {
                    eprintln!("{e}");
                    return ExitCode::from(2);
                }
            },
            "--reason" => match next_val(args, &mut i, "--reason") {
                Ok(v) => reason = Some(v.to_string()),
                Err(e) => {
                    eprintln!("{e}");
                    return ExitCode::from(2);
                }
            },
            other => {
                eprintln!("tournament dropout: unknown arg {other:?}");
                return ExitCode::from(2);
            }
        }
        i += 1;
    }
    let (Some(dir), Some(entrant), Some(reason)) = (dir, entrant, reason) else {
        eprintln!("tournament dropout requires --dir, --entrant, --reason");
        return ExitCode::from(2);
    };
    match record_dropout(&dir, &entrant, &reason) {
        Ok(()) => {
            println!("marked {entrant} as dropout");
            ExitCode::SUCCESS
        }
        Err(e) => {
            eprintln!("tournament dropout: {e}");
            ExitCode::from(2)
        }
    }
}

fn cli_judge(args: &[String]) -> ExitCode {
    let mut dir: Option<PathBuf> = None;
    let mut match_id: Option<String> = None;
    let mut winner: Option<String> = None;
    let mut judge_model: Option<String> = None;
    let mut verified_receipt: Option<String> = None;
    let mut rationale: Option<String> = None;
    let mut graft_from = String::new();
    let mut graft = String::new();
    let mut i = 0;
    while i < args.len() {
        match args[i].as_str() {
            "--dir" => match next_val(args, &mut i, "--dir") {
                Ok(v) => dir = Some(PathBuf::from(v)),
                Err(e) => {
                    eprintln!("{e}");
                    return ExitCode::from(2);
                }
            },
            "--match" => match next_val(args, &mut i, "--match") {
                Ok(v) => match_id = Some(v.to_string()),
                Err(e) => {
                    eprintln!("{e}");
                    return ExitCode::from(2);
                }
            },
            "--winner" => match next_val(args, &mut i, "--winner") {
                Ok(v) => winner = Some(v.to_string()),
                Err(e) => {
                    eprintln!("{e}");
                    return ExitCode::from(2);
                }
            },
            "--judge-model" => match next_val(args, &mut i, "--judge-model") {
                Ok(v) => judge_model = Some(v.to_string()),
                Err(e) => {
                    eprintln!("{e}");
                    return ExitCode::from(2);
                }
            },
            "--verified-receipt" => match next_val(args, &mut i, "--verified-receipt") {
                Ok(v) => verified_receipt = Some(v.to_string()),
                Err(e) => {
                    eprintln!("{e}");
                    return ExitCode::from(2);
                }
            },
            "--rationale" => match next_val(args, &mut i, "--rationale") {
                Ok(v) => rationale = Some(v.to_string()),
                Err(e) => {
                    eprintln!("{e}");
                    return ExitCode::from(2);
                }
            },
            "--graft-from" => match next_val(args, &mut i, "--graft-from") {
                Ok(v) => graft_from = v.to_string(),
                Err(e) => {
                    eprintln!("{e}");
                    return ExitCode::from(2);
                }
            },
            "--graft" => match next_val(args, &mut i, "--graft") {
                Ok(v) => graft = v.to_string(),
                Err(e) => {
                    eprintln!("{e}");
                    return ExitCode::from(2);
                }
            },
            other => {
                eprintln!("tournament judge: unknown arg {other:?}");
                return ExitCode::from(2);
            }
        }
        i += 1;
    }
    let (
        Some(dir),
        Some(match_id),
        Some(winner),
        Some(judge_model),
        Some(verified_receipt),
        Some(rationale),
    ) = (
        dir,
        match_id,
        winner,
        judge_model,
        verified_receipt,
        rationale,
    )
    else {
        eprintln!("tournament judge requires --dir, --match, --winner, --judge-model, --verified-receipt, --rationale");
        return ExitCode::from(2);
    };
    match record_judge(
        &dir,
        &match_id,
        &winner,
        &judge_model,
        &verified_receipt,
        &rationale,
        &graft_from,
        &graft,
    ) {
        Ok(nxt) => {
            println!(
                "match {match_id}: winner={winner} (advanced to {})",
                nxt.as_deref().unwrap_or("champion")
            );
            ExitCode::SUCCESS
        }
        Err(e) => {
            eprintln!("tournament judge: {e}");
            ExitCode::from(2)
        }
    }
}

fn cli_status(args: &[String]) -> ExitCode {
    let mut dir: Option<PathBuf> = None;
    let mut as_json = false;
    let mut i = 0;
    while i < args.len() {
        match args[i].as_str() {
            "--dir" => match next_val(args, &mut i, "--dir") {
                Ok(v) => dir = Some(PathBuf::from(v)),
                Err(e) => {
                    eprintln!("{e}");
                    return ExitCode::from(2);
                }
            },
            "--json" => as_json = true,
            other => {
                eprintln!("tournament status: unknown arg {other:?}");
                return ExitCode::from(2);
            }
        }
        i += 1;
    }
    let Some(dir) = dir else {
        eprintln!("tournament status requires --dir");
        return ExitCode::from(2);
    };
    match status_summary(&dir) {
        Ok(summary) => {
            if as_json {
                println!("{}", serde_json::to_string_pretty(&summary).unwrap_or_default());
            } else {
                println!(
                    "slug={} champion={} pending_pitches={} ready_matches={}",
                    summary["slug"].as_str().unwrap_or(""),
                    summary["champion"],
                    summary["pending_pitches"].as_array().map(|a| a.len()).unwrap_or(0),
                    summary["ready_matches"]
                );
            }
            ExitCode::SUCCESS
        }
        Err(e) => {
            eprintln!("tournament status: {e}");
            ExitCode::from(2)
        }
    }
}

fn cli_render(args: &[String]) -> ExitCode {
    let mut dir: Option<PathBuf> = None;
    let mut out: Option<String> = None;
    let mut as_json = false;
    let mut i = 0;
    while i < args.len() {
        match args[i].as_str() {
            "--dir" => match next_val(args, &mut i, "--dir") {
                Ok(v) => dir = Some(PathBuf::from(v)),
                Err(e) => {
                    eprintln!("{e}");
                    return ExitCode::from(2);
                }
            },
            "--out" => match next_val(args, &mut i, "--out") {
                Ok(v) => out = Some(v.to_string()),
                Err(e) => {
                    eprintln!("{e}");
                    return ExitCode::from(2);
                }
            },
            "--json" => as_json = true,
            other => {
                eprintln!("tournament render: unknown arg {other:?}");
                return ExitCode::from(2);
            }
        }
        i += 1;
    }
    let Some(dir) = dir else {
        eprintln!("tournament render requires --dir");
        return ExitCode::from(2);
    };
    match render_report(&dir, out.as_deref()) {
        Ok((path, md)) => {
            if as_json {
                println!(
                    "{}",
                    serde_json::to_string_pretty(&json!({
                        "out": path.to_string_lossy().to_string(),
                        "markdown": md,
                    }))
                    .unwrap_or_default()
                );
            } else {
                print!("{md}");
            }
            ExitCode::SUCCESS
        }
        Err(e) => {
            eprintln!("tournament render: {e}");
            ExitCode::from(2)
        }
    }
}
