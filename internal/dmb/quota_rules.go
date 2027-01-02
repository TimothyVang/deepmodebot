package dmb

import (
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

// Keep tournament and autoroute patterns separate when the two classify
// similar inputs differently (e.g. env anchors and sensitive paths).
func quotaRules() rt.Map[string, Pattern] {
	var rules rt.Map[string, Pattern]
	rules.Insert("factory_queue", compileRule(`\b(?:run|start|work|drive|check|status\s+of)\s+(?:the\s+)?factory\b|\bfactory\s+(?:queue|board|backlog|run|loop|workers?)\b`))
	rules.Insert("concrete_anchor", compileRule("(?i)(?:`[^`]+`|#\\d+\\b|\\bPR\\s*#?\\d+\\b|\\bspec\\s*#?\\d+\\b|[A-Za-z0-9_./\\\\-]+\\.(?:py|ts|tsx|js|jsx|mjs|cjs|rs|go|java|cs|rb|php|md|json|ya?ml|toml|sql|sh|html|css)\\b|\\b(?:src|lib|app|packages|plugins|scripts|docs|tests|evals)/[A-Za-z0-9_./-]+|/[A-Za-z0-9_-]+/[A-Za-z0-9_/-]+|\\bp9[059]\\b|\\b\\d+\\s*(?:ms|s|mb|gb|x)\\b)"))
	rules.Insert("env_anchor", compileRule("\\b[A-Z][A-Z0-9]*_[A-Z0-9_]+\\b"))
	rules.Insert("clause_marker", compileRule(`(?i)(?::\s+\w|,\s+(?:handle|store|show|create|add|mark|and\s+\w+\s+the)\b)`))
	rules.Insert("clause_count", compileRule(`,\s+(?:and\s+)?[a-z]+\b`))
	rules.Insert("tournament_explicit", compileRule(`(?i)(?:^\s*tournament\b|\b(?:run|start|use|hold|do|launch)\s+(?:a\s+|the\s+)?(?:agent\s+|idea\s+|design\s+|architecture\s+|research\s+)?tournament\b|\btournament\s+(?:mode|bracket|debate|of\s+ideas|to\s+decide|on\s+(?:our|this|the)|and\s+(?:build|implement|let|wait|create|deliver|only))\b|\barena\s+debate\b|\bdebate\s+(?:research|architecture|design|system|ideas|the\s+best)\b|\b(?:architecture|architectural|research)\s+(?:gaps?|blind\s*spots?)\b|\bblind\s*spots?\b|\bwhat\s+(?:are\s+we|is\s+this\s+repo)\s+missing\b|\bpropose\s+the\s+best\s+(?:system|architecture|research|design|approach)\b|\bbest\s+(?:sota\s+)?research\s+ideas?\b|\bcompete\b.*\b(?:ideas?|agents?|proposals?|designs?)\b|\bsota\s+(?:approach|architecture|methods?|ideas?|research)\b)`))
	rules.Insert("open_ambition", compileRule(`(?i)(?:\brethink\b|\bre-?architect\b|\bfrom\s+first\s+principles\b|\bnext[- ]gen(?:eration)?\b|\b10x\b|\bmake\s+(?:it|this|our\s+[\w\s-]+?)\s+(?:way\s+|much\s+)?(?:better|smarter|stronger|faster|modern)\b|\bupgrade\s+(?:our|the)\s+(?:architecture|system|agent|ai|stack|pipeline)\b|\bfix\s+(?:our|the)\s+(?:whole\s+)?(?:architecture|system|design)\b|\bhow\s+(?:should|would|could)\s+(?:we|i)\s+(?:build|design|evolve|redesign|rethink|architect)\b|\bfind\s+better\s+(?:examples?|ideas?|ways?|repos?|approaches?)\b|\bwhat\s+should\s+we\s+build\s+next\b|\bfigure\s+out\s+the\s+best\s+(?:way|system|architecture|direction)\b|\bexplore\s+(?:research|architectural|design)\s+(?:directions|ideas|options)\b)`))
	rules.Insert("concrete_action", compileRule(`(?i)\b(?:add|create|implement|wire|store|expose|render|show|support|track|remember|allow|parse|validate|export|send|delete|remove|update|change|sort|filter|replace|move|configure|set\s+up|enable|disable|hide|limit|block|log|notify|sync|import|download|upload|convert|converts|compute|enforce|deploy|provision|migrate|optimize|instrument)\b`))
	rules.Insert("concrete_surface", compileRule("(?i)\\b(?:page|endpoint|button|toggle|table|cli|flag|modal|form|route|webhook|webhooks|test|tests|file|column|header|footer|sidebar|menu|dialog|banner|card|list|row|field|input|dropdown|tab|api|command|hook|job|queue|email|emails|invoice|invoices|order|orders|cart|session|login|checkout|billing|settings|profile|user|users|token|cache|report|reports|rule|rules|siem|subscription|subscriptions|terraform|iam|policy|s3|bucket|docker|kubernetes|k8s|oauth|dashboard|animation|animations|worker|scheduler|serializer|postgres|sqlite|redis|pipeline)\\b"))
	rules.Insert("greenfield_lead", compileRule(`(?i)^\s*(?:please\s+)?(?:start|build|create|make)\s+(?:me\s+)?(?:a|an)\s+(?:[\w-]+\s+){0,3}?(?:app|tool|cli|service|site)\b`))
	rules.Insert("sensitive_prompt", compileRule(`(?i)\b(?:auth|authentication|authori[sz]ation|oauth|jwt|session|token|secret|secrets|password|credential|credentials|rbac|acl|permission|permissions|migration|migrations|stripe|billing|payment|payments|webhook|webhooks|security|encrypt|decrypt|crypto|signature|ci\s+(?:workflow|pipeline|config|yaml|yml)|\.github/workflows|hooks?\.json|mcp_config|agents\.md|claude\.md|env\s+var|\.env|trust\s+boundary|sanitiz|parser)\b`))
	rules.Insert("small_fix", compileRule("(?i)\\b(?:typo|one[- ]line|two[- ]line|single[- ]line|quick\\s+fix|spelling|readme\\.md|says\\s+`[^`]+`\\.\\s*it\\s+should\\s+be)\\b"))
	rules.Insert("cross_cutting", compileRule(`(?i)\b(?:migration|migrations|across\s+the\s+repo|every\s+api|every\s+route|end[- ]to[- ]end|multi[- ]pr|sprint|sprints|new\s+module|whole\s+suite|all\s+the\s+tickets)\b`))
	rules.Insert("self_grill_core", compileRule(`(?i)(?:\bself[- ]grill\b|\bgrill\s+(?:my|our|the|this)\s+(?:checks?|diff|tests?|code|work|evidence|assumptions?|pr|implementation)\b|\b(?:audit|stress[- ]test|challenge)\s+(?:my|our|the|this)\s+(?:checks?|tests?|evidence|assumptions?)\b|\bcheck\s+(?:my|our)\s+(?:assumptions?|blind\s*spots?|checks?)\b|\bcheck\s+if\s+(?:my|our)\s+tests?\s+are\s+actually\b|\bcheck\s+theater\b|\bjust\s+mocking\s+stuff\b|\bsanity[- ]check\s+(?:my|our|this)\s+(?:diff|checks?|work|plan)\b|\badversarial\s+self[- ]check\b|\b(?:are\s+there\s+(?:any\s+)?|find\s+(?:\d+\s+)?|look\s+for\s+(?:\d+\s+)?)overclaims?\b|\bwhat\s+(?:gaps?\s+)?did\s+(?:you|we)\s+miss\b|^\s*are\s+you\s+sure\s*[?!.]*\s*$)`))
	rules.Insert("self_grill_gaps", compileRule(`(?i)\b(?:find|look\s+for|hunt(?:\s+for)?|check\s+for)\s+(?:\d+\s+)?gaps?\b`))
	rules.Insert("arch_research_gaps", compileRule(`(?i)\b(?:architecture|architectural|research)\s+gaps?\b`))
	rules.Insert("tournament_build", compileRule(`(?i)(?:^|[,;.!?]\s*|\b(?:and|then)\s+)(?:(?:please|also)\s+)*(?:(?:i\s+(?:want|need)\s+you\s+to|you\s+should)\s+)?(?:build|implement|code)\b`))
	rules.Insert("grill", compileRule(`(?i)(?:^\s*grill\s*[?!.]*\s*$|\bgrill\s+(?:me|this|it|my|our|with\s+docs)\b|\bare\s+you\s+sure\W+grill\b|\brecord\s+the\s+decisions\b|\bstress[- ]test\s+(?:this|my|our|the)\s+(?:plan|idea|design|spec|approach)\b|\bpoke\s+holes\s+in\b|^\s*(?:here(?:'s|\s+is)\s+(?:my|our|a)\s+)?draft\s+(?:plan|design|spec)\b|\b(?:review|check|critique)\s+(?:my|our|this)\s+draft\s+(?:plan|design|spec)\b)`))
	rules.Insert("prior_art_new", compileRule(`\b(?:new|small|build|start|create)\b.*\b(?:app|tool|cli|service|site)\b`))
	rules.Insert("pr_review", compileRule(`^\s*review\s+(?:pr\s*#?\d+|#\d+|https?://\S+/pull/\d+)\b|^\s*(?:pr\s*#?\d+|https?://\S+/pull/\d+)\s*$|\breview\s+since\s+\S+|\breview\s+my\s+branch\b`))
	rules.Insert("pr_conv", compileRule(`\b(?:land|merge|finish)\b.*\b(?:on\s+your\s+own|no\s+human|bots\s+talk\s+it\s+out)\b|^\s*(?:land|merge|finish)\s+pr\s*#?\d+\b`))
	rules.Insert("pr_num", compileRule(`\bpr\s*#?\d+\b`))
	rules.Insert("land_it", compileRule(`\bland\s+it\b`))
	rules.Insert("babysit", compileRule(`\b(?:babysit|check\s+on)\s+pr\b|\bget\s+pr\s*#?\d+\s+green\b|\bpr\s*#?\d+\b.*\b(?:until\s+it'?s\s+green|when\s+it'?s\s+green)\b`))
	rules.Insert("issue_conv", compileRule(`(?:^|[^\w.~/-])@deepmodebot\s+implement\b|\bbots\s+(?:plan|discuss|implement)\s+this\s+issue\b`))
	rules.Insert("github_app", compileRule(`\binstall\s+deepmodebot\s+on\s+my\s+repos\b|\brun\s+the\s+bots\s+on\s+their\s+own\b|\bauto[- ]update\s+(?:local\s+)?deepmodebot\s+copies\b|\bai\s+review\s+on\s+my\s+own\s+subscription\b|\b(?:start|stop|opt\b.*\bout\s+of)\s+the\s+bots\b`))
	rules.Insert("project_brief", compileRule(`\b(?:set\b.*\bup|publish\b.*)\s+for\s+contributors\b|\bmake\s+(?:some\s+)?issues\s+(?:people|helpers)\s+can\s+pick\s+up\b`))
	rules.Insert("contribute", compileRule(`\bwhat\s+can\s+i\s+work\s+on\b|\b(?:how\s+(?:can|do)\s+i\s+|want\s+to\s+|i'?d\s+like\s+to\s+|looking\s+to\s+)?contribute\s+to\s+(?:this|the)\s+(?:repo|project|codebase|open[- ]source)\b|\bhelp\s+(?:out\s+)?on\s+(?:this|the)\s+(?:repo|project)\b`))
	rules.Insert("work_queue", compileRule(`\brun\s+the\s+factory\b|\bwork\s+the\s+issue\s+queue\b|\bturn\s+issues\s+into\s+prs\b|\bset\s+up\s+a\s+software\s+factory\b|\b(?:drive|work)\s+the\s+(?:board|backlog)\b|\brun\s+this\s+project\s+autonomously\b|\bkeep\s+going\s+on\s+the\s+roadmap\b|\bautopilot\b|\bstack\s+them,\s+don'?t\s+ship\b|\bbuild\s+the\s+stack,\s+i'?ll\s+land\s+it\b`))
	rules.Insert("setup", compileRule(`\bset\s+up\s+deepmodebot\b|\bconfigure\s+the\s+(?:tracker|labels)\b|\badd\s+a\s+glossary\s+and\s+adrs\b`))
	rules.Insert("triage", compileRule(`^\s*triage\b|\btriage\s+(?:the\s+|our\s+|open\s+|new\s+|incoming\s+)?(?:issues?|prs?|pull\s+requests?|bugs?|backlog|queue|inbox|tickets?)\b|\bwhat\s+needs\s+my\s+attention\b|\bis\s+#\d+\s+ready\s+for\s+an\s+agent\b|\bmove\s+#\d+\s+to\s+agent-ready\b`))
	rules.Insert("sme_review", compileRule(`\bsme[- ]review\b|\bsme\s+in\s+the\s+loop\b|\bsubject\s+matter\s+expert\s+review\b|\bsme[-_ ]?gate\b|\bcheck\s+domain\s+invariants\b|\bcomplex[- ]domain\s+(?:customer\s+)?spec\s+(?:sanity\s+check|review)\b`))
	rules.Insert("goal_review", compileRule(`\bgoal[- ]review\b|\breview\s+(?:my|our|this)\s+goal\s+with\s+(?:three|3)\s+(?:agents|reviewers)\b|\bvague\s+goal\s+into\s+measurable\s+milestones\b`))
	rules.Insert("suggest", compileRule(`\b(?:deepmode(?:bot)?\s+suggest)\b|\bsuggest\s+(?:me\s+)?(?:some\s+)?(?:full[- ]scope\s+|next\s+)?prompts?\b|\bwhat\s+prompts?\s+should\s+i\s+run\b|\bwhat\s+should\s+i\s+(?:fix|work\s+on)\s+next\s+in\s+(?:this|the)\s+repo\b|\bdid\s+we\s+overclaim\b|\baudit\s+(?:for\s+)?gaps?\s+and\s+overclaims?\b`))
	rules.Insert("gen_ui", compileRule(`\b(?:a2ui|gen[- ]ui)\b|\b(?:generate|build|render)\b.{0,30}\b(?:interactive\s+cockpit|ui\s+to\s+talk\s+to\s+(?:the\s+)?human)\b`))
	rules.Insert("spec", compileRule(`\b(?:write|draft)\s+(?:the|a)\s+spec\b|\bturn\s+this\s+into\s+a\s+spec\b|\bspec\s+it\s+up\b`))
	rules.Insert("tickets", compileRule(`\bbreak\s+this\s+into\s+tickets\b|\bsplit\s+the\s+spec\s+into\s+issues\b|\bmake\s+tickets\s+for\s+this\b`))
	rules.Insert("phased_build", compileRule(`\b(?:implement|build|ship)\s+(?:the\s+)?spec(?:\s*#?\d+)?(?:\s+in\s+(?:incremental\s+)?sprints)?\b|\bbuild\s+all\s+the\s+tickets\s+on\s+one\s+branch\b|\bship\s+(?:this|it)\s+in\s+(?:incremental\s+)?sprints\b`))
	rules.Insert("author_skill", compileRule(`\b(?:write|author|create|edit)\s+(?:me\s+)?a\s+skill\b|\bedit\s+skill\.md\b`))
	rules.Insert("writing_agents", compileRule(`\b(?:write|edit|update|generate|regenerate|build|create|overwrite|refresh)\s+(?:an?\s+|the\s+|our\s+)?(?:agents\.md|claude\.md|a\s+rule\s+file|a?\s*subagent\s+brief)\b`))
	rules.Insert("self_authoring", compileRule(`\b(?:write|improve)\s+your\s+own\s+(?:prompt|skill|goal|loop)\b|\bmake\s+yourself\s+able\s+to\b`))
	rules.Insert("domain_model", compileRule(`\bwhat\s+do\s+we\s+call\s+this\b|\badd\b.*\bto\s+the\s+glossary\b|\bwrite\s+an\s+adr\b`))
	rules.Insert("research", compileRule(`\bresearch\b.*\bwrite\s+it\s+up\b|\bgather\s+the\s+docs\s+on\b`))
	rules.Insert("flows", compileRule(`\bwhich\s+flow\s+fits\b|\bwhat'?s\s+the\s+process\s+for\b|\bexplain\s+the\s+deepmodebot\s+workflow\b`))
	rules.Insert("tdd", compileRule(`\btdd\b|\btest-first\b|\bred-green-refactor\b|\bwrite\s+integration\s+tests\b`))
	rules.Insert("arch_review", compileRule(`\breview\s+the\s+architecture\b|\bwhere\s+should\s+we\s+refactor\b|\bfind\s+deepening\s+opportunities\b|\bshallow\s+modules?\b|\bmake\s+the\s+codebase\s+easier\s+for\s+agents\b`))
	rules.Insert("retro", compileRule(`^\s*retro(?:spective)?\b|\bretrospective\b|\b(?:run|do|write|hold|start)\s+(?:a\s+|the\s+|our\s+)?retro\b|\b(?:session|sprint|post[- ]merge|project)\s+retro\b|\bwhat\s+should\s+we\s+change\s+after\s+this\s+session\b`))
	rules.Insert("wizard", compileRule(`\bmake\s+me\s+a\s+setup\s+script\b|\bwalk\s+me\s+through\s+setting\s+up\b|\bsteps\s+only\s+a\s+human\s+can\s+do\b`))
	rules.Insert("course", compileRule(`\bteach\s+me\b.*\bover\s+the\s+next\b|\bmake\s+me\s+a\s+course\b|\bcontinue\s+my\s+course\b`))
	rules.Insert("questionnaire", compileRule(`\bwrite\s+questions\s+for\s+the\s+client\b|\bmake\s+a\s+questionnaire\b`))
	rules.Insert("re_explain", compileRule(`\bwait,\s+what\??|\bi'?m\s+lost\b|\bsay\s+that\s+again\s+simply\b|\btoo\s+dense\b`))
	rules.Insert("handoff", compileRule(`\bhand\s+this\s+off\b|\bwrite\s+a\s+handoff\b|\bcontinue\s+in\s+a\s+new\s+session\b|\bstart\s+a\s+background\s+agent\s+on\s+the\s+rest\b`))
	rules.Insert("git_guardrails", compileRule(`\bblock\s+dangerous\s+git\b|\b(?:add|set\s+up)\s+git\s+safety\s+hooks\b|\bstop\s+the\s+agent\s+from\s+force-pushing\b`))
	rules.Insert("pre_commit", compileRule(`\b(?:add|set\s+up)\s+pre-commit\s+hooks\b|\bset\s+up\s+(?:husky|lint-staged|lefthook|pre-commit)\b|\bformat\s+and\s+typecheck\s+on\s+commit\b`))
	rules.Insert("run_goal", compileRule(`\bbe\s+my\s+chief\s+of\s+staff\b|\bgoing\s+to\s+bed\b|\bkeep\s+going\s+until\b|(?:^|[.;,]\s*)loop\s+until\b|\b(?:run|iterate|work|keep\s+running)\s+in\s+a\s+loop\s+until\b|\bloop\s+until\s+(?:it'?s?\s+|all\s+)?(?:green|done|passing|passes|clean|tests?\s+pass)\b|\bkeep\s+pushing\s+(?:it|this\s+goal)\s+forward\s+across\s+sessions\b|\bown\s+this\s+(?:goal|migration)\b|\byou\s+can\s+do\s+more\b[\s.!]*$|\byou\s+g[ai]ve\s+up\s+too\s+(?:soon|early|easily)\b|^\s*(?:(?:ok|yes|please)[\s,]+)*(?:do\s+(?:all|it\s+all|all\s+of\s+(?:it|them))|keep\s+going)[\s.!]*$`))
	rules.Insert("scrape", compileRule(`\b(?:scrape|pull|archive)\b.*\b(?:page|video|channel|playlist)\b|\bget\s+his\s+diagram\b`))
	rules.Insert("collect_all", compileRule(`^(?:https?://\S+\s+|please\s+|go\s+)*scrape\s|\b(?:find|get|collect|gather|clone|download|list|enumerate|catalog|scrape|archive)\s+(?:me\s+)?(?:all|every|each)\s+(?:[\w'-]+\s+){0,8}?(?:winners?|winning|hack\w{0,3}thons?|githubs?|repos?|repositories|listings?|datasets?|papers?|companies|products?)\b|\bcheck\s+(?:all|every|each)\s+(?:[\w'-]+\s+){0,4}?(?:winners?|hack\w{0,3}thons?)\b|\bput\s+(?:all|every|each)\s+(?:of\s+)?(?:(?:their|the|these|those|his|her|your|winning)\s+){0,2}(?:githubs|repos|repositories)\b|\b(?:we|you|still)(?:'re|\s+are)?\s+(?:still\s+)?miss(?:ing|ed)\s+(?:[\w'-]+\s+){0,4}?(?:winners|hack\w{0,3}thons|githubs|repos|repositories|listings|datasets|papers)\b`))
	rules.Insert("collect_all_excluded", compileRule(`\b(?:fix|build|implement|refactor|debug|change|remove|delete|update)\b|\b(?:all|every|each)\s+(?:[\w'-]+\s+){0,8}?(?:bugs?|errors?|failures?|tests?|callers?|usages?|references?|places?|functions?|vulnerabilit\w+|secrets?|leaks?|todos?)\b`))
	rules.Insert("wayfinder", compileRule(`\bwayfinder\b|\bchart\s+the\s+way\b|\bplan\s+this\s+migration\s+before\s+anyone\s+builds\b`))
	rules.Insert("refactoring", compileRule(`\b(?:rename|extract|dedupe)\b|^\s*inline\b|\binline\s+(?:the|this|that|these|those|helper|function|method|variable|const|class|module)\b|\b(?:port|rewrite|migrate)\b.*\bto\s+another\s+language\b|\b(?:port|rewrite)\b.*\bpreserving\s+behavior\b`))
	rules.Insert("security_audit", compileRule(`\bsecurity-audit\b|\baudit\s+every\s+pr\b|\badd\s+a\s+security\s+gate\b|\bsecurity\s+audit\s+of\b`))
	rules.Insert("no_comments", compileRule(`\bno[- ]comments\b|\bcomment[- ]sicko\b|\b(?:remove|strip|delete|clean(?:\s+up)?)\b.{0,30}\bcomments\b`))
	rules.Insert("formal_verif", compileRule(`\bformal\s+verification\b|\bmodel[- ]check(?:ing)?\b|\btla\+(?:$|[^A-Za-z0-9_])|\bstatechart\b|\blean\s*(?:4|proof|theorem|formalization)\b|\bmathlib\b|\bcomparator\b|\bnanoda\b|\b(?:formalize|prove)\s+(?:this|the)\s+(?:theorem|lemma|conjecture|invariant)\b|\bproperty[- ]based\s+ui\b|\bbombadil\b|(?:^|[^A-Za-z0-9_])\.(?:lean|tla|smt2)\b`))
	rules.Insert("correct", compileRule(`\bgarden(?:ing)?\s+(?:the\s+|this\s+)?(?:codebase|repo)\b|\bcodebase\s+gardening\b|\bpattern\s+buffer\b|\bban\s+this\s+anti[- ]pattern\b|\bencode\s+(?:this\s+)?correction\b`))
	rules.Insert("fuzz", compileRule(`\bfuzz\s+(?:the\s+|this\s+)?(?:release|build|app)\b|\brelease\s+fuzz(?:ing)?\b`))
	rules.Insert("prompt_upgrade", compileRule(`\b(?:review|improve|upgrade|rewrite|fix|clean\s+up)\s+(?:my|this|the|a\s+user'?s?)\s+prompt\b|\bmake\s+(?:my|this)\s+prompt\s+better\b|\bconvert\s+(?:this|it|my\s+prompt)\s+to\s+a?\s*deepmode(?:bot)?\s*prompt\b|\bturn\s+this\s+into\s+a\s+(?:full[- ]scope\s+)?deepmode(?:bot)?\s+prompt\b|\bprompt[- ]upgrade\b`))
	rules.Insert("video_forensics", compileRule(`\b(?:rea[- ]video|videomd|video\.md)\b|\b(?:reverse[- ]engineer|break\s+down|remake|deconstruct)\b.{0,35}\bvideo\b|\bis\s+this\s+video\s+ai\b`))
	rules.Insert("pr_agent", compileRule(`\brun\s+pr-agent\b|\bwith\s+pr-agent\b`))
	rules.Insert("prior_art", compileRule(`\bis\s+there\s+a\s+(?:library|project|example)\s+for\b|\bfind\s+something\s+we\s+can\s+(?:fork|copy)\b`))
	rules.Insert("inner_loop", compileRule(`\binner[- ]loop\b|\b(?:ai\s+)?code\s+slop\b|\bblock\s+agent\s+slop\b`))
	rules.Insert("eval_mode", compileRule(`\brun\s+(?:an?\s+|the\s+)?(?:(?:blinded|skill|prompt|workflow|routing)\s+)*eval(?:s|uation)?\b|\bbuild\s+(?:a\s+|an\s+)?(?:blinded\s+)?eval\b|\beval\s+this\s+(?:skill|prompt)\b|\beval\s+(?:playbook|suite)\b|\bcompare\s+(?:this|the)\s+(?:skill|prompt)\s+against\s+(?:baseline|the\s+version\s+without)\b`))
	rules.Insert("hillclimb", compileRule(`\bhillclimb\b|\bautoresearch\b|\bfrom\s+\d+\s*(?:ms|s|%)\s+(?:down\s+(?:to|below|under)|below|under)\s+\d+|\bbelow\s+\d+\s*ms\b|\bunder\s+\d+\s*ms\b|\boptimize\s+(?:this|the)\s+(?:metric|score|pass\s+rate|throughput|latency)\s+(?:in\s+a\s+loop|iteratively|until)\b`))
	rules.Insert("visual_e2e", compileRule(`\bvisual[- ]e2e\b|\be2e\s+video\b|\brecord\s+(?:a\s+|an\s+)?(?:visual\s+)?e2e\s+(?:video|recording|walkthrough)\b|\bvisual\s+e2e\s+(?:recording|review)\b`))
	rules.Insert("open_design", compileRule(`\bopen[- ]design[- ]evidence\b|\bpenpot\b|\beditable\s+design\s+evidence\b`))
	rules.Insert("agent_collab", compileRule(`\bagent[- ]collaboration\b|\bacp\s+session\s+identity\b|\bnative\s+sibling\s+messaging\b|\bmulti[- ]agent\s+handoff\s+mechanics\b`))
	rules.Insert("tool_routing", compileRule(`\btool[- ]routing\b|\btool\s+router\b|\bwhich\s+(?:tool|capability|mcp)\s+should\s+(?:we|i)\s+use\b`))
	rules.Insert("prototype", compileRule(`\bprototype\s+(?:this|it|both|the\s+two|to\s+settle)\b|\b(?:build\s+a\s+|quick\s+|throwaway\s+)(?:quick\s+|throwaway\s+|empirical\s+)?(?:prototype|spike)\b|\bsettle\s+(?:this|the)\s+fork\s+by\s+(?:running|prototyping)\b`))
	rules.Insert("opening_pr", compileRule(`\bopen(?:ing)?\s+(?:a|the)\s+pr\b|\bcut\s+a\s+pr\s+for\s+(?:this|my)\s+branch\b|\bprepare\s+(?:this|my)\s+branch\s+for\s+a\s+pr\b`))
	rules.Insert("shipping", compileRule(`\b(?:ship|land)\s+(?:this|the)\s+(?:pr|branch|change|release|stack)\b|\bshipping\s+playbook\b|\bverify\s+trunk\s+after\s+merge\b`))
	rules.Insert("pause_safely", compileRule(`\bpause[- ]safely\b|\bpause\s+(?:safely|this\s+safely|work\s+safely|for\s+now\s+safely)\b|\bcheckpoint\s+and\s+pause\b|\bresume\s+tomorrow\b|\bstop\s+for\s+now\s+and\s+(?:save|leave)\s+a\s+resume\s+note\b`))
	rules.Insert("session_pickup", compileRule(`\bsession[- ]pickup\b|\bpick\s+up\s+(?:where\s+(?:the\s+)?(?:previous|last)\s+agent|(?:this|the|a)\s+(?:handoff|paused\s+session))\b|\btake\s+over\b.*\bin[- ]flight\b|\bresume\s+from\s+(?:this|the)\s+(?:handoff|resume\s+note)\b`))
	rules.Insert("worktree_cleanup", compileRule(`\bworktree[- ]cleanup\b|\b(?:clean\s*up|prune|delete|remove)\s+(?:(?:old|stale|merged|my|the)\s+)*(?:git\s+)?worktrees?\b`))
	rules.Insert("workspace_map", compileRule(`\bworkspace[- ]map\b|\b(?:index|map|reindex|sync)\s+(?:(?:this|the|my|our)\s+)?(?:workspace|repo\s+symbols?|codebase\s+symbols?)\b|\b(?:list|show|map|inspect)\s+(?:(?:my|our|all|active|open|current)\s+)*(?:(?:orca|git)\s+)?worktrees?\b|\b(?:list|show)\s+(?:(?:my|our|all)\s+)?open\s+prs?\b|\b(?:find|search|locate|query|lookup|look\s+up)\s+(?:a\s+|the\s+|this\s+)?symbols?\b`))
	rules.Insert("visual_parity", compileRule(`\bvisual[- ]parity\b|\bpixel[- ]exact\b|\bpixel\s+diff\b|\bpixel[- ]diff\s+zero\b|\bpixel[- ]for[- ]pixel\b|\bmatch\s+(?:this|the)\s+(?:figma|mockup|screenshot)\s+pixel\b`))
	rules.Insert("ref_rebuild", compileRule(`\breference[- ]rebuild\b|\brebuild\s+(?:this|our|the)\s+[\w\s-]{0,25}ui\s+(?:to\s+match|like)\b|\bto\s+the\s+standard\s+of\b|\bclone\s+the\s+ui\s+of\b`))
	rules.Insert("runtime_forensics", compileRule(`\bruntime[- ]forensics\b|\b(?:memory\s+leak|leaking\s+ram|idle\s+cpu|cpu\s+(?:100%|spike|stuck)|freez(?:e|es|ing))\b|\bdebug\s+(?:a|this)\s+live\s+(?:symptom|process|hanging\s+service)\b|\bdiagnose\s+(?:why|this)\s+live\s+(?:server|process|worker)\b`))
	rules.Insert("trace_forensics", compileRule(`\btrace[- ]forensics\b|(?:^|[^A-Za-z0-9_])\.(?:cpuprofile|heapsnapshot)\b|\b(?:cpuprofile|cpu\s+profile|flame\s*graph|heap\s+dump|heap\s+snapshot|chrome\s+trace|memory\s+leak\s+trace|perf\s+trace)\b`))
	rules.Insert("teach_me", compileRule(`\bteach\s+me\b|\bhelp\s+me\s+really\s+understand\b`))
	rules.Insert("over_the_next", compileRule(`\bover\s+the\s+next\b`))
	rules.Insert("blast_radius", compileRule(`\bblast\s+radius\b|\bwhat\s+could\s+this\s+break\b`))
	rules.Insert("sharpen", compileRule(`\bsharpen\s+(?:this|my|our|the)\s+(?:prompt|task|ask|request)\b|\bmake\s+this\s+(?:prompt|task)\s+deeper\b`))
	rules.Insert("reflect", compileRule(`^\s*reflect\b|\breflect\s+on\s+(?:this|the)\s+(?:session|chat|conversation|run)\b`))
	rules.Insert("recall", compileRule(`\bcatch\s+me\s+up\b|\bwhere\s+did\s+i\s+leave\s+off\b|\brecall\s+my\s+work\b`))
	rules.Insert("arena", compileRule(`\bthrow\s+it\s+in\s+the\s+arena\b|\barena\s+this\b`))
	rules.Insert("interrogate", compileRule(`\badversarial\s+review\b|\binterrogate\s+(?:this|my|our|the)\b`))
	rules.Insert("deep_stack", compileRule(`\bwhat\s+stack\b|\bpick\s+(?:a|the)\s+stack\b`))
	rules.Insert("end_to_end", compileRule(`\bend[- ]to[- ]end\b.*\b(?:product|project|app)\b|\b(?:product|project|app)\b.*\bend[- ]to[- ]end\b|\bdon'?t\s+stop\s+at\s+(?:a|the)\s+(?:first\s+)?(?:slice|mvp)\b|\bidea\s+into\s+a\s+complete\b`))
	rules.Insert("question_lead", compileRule(`^(?:how|where|why|what|are\s+we\s+sure|explain\s+(?:how|why|the))\b`))
	rules.Insert("mutation_verb", compileRule("\\b(?:fix|build|implement|add|change|rethink|propose|make|create|remove|delete|update)\\b"))
	rules.Insert("perf_issue", compileRule(`\b(?:\d+(?:\.\d+)?x\s+slower|got\s+slower|slowness|p9[59]\s+(?:went\s+from|jumped|is\s+\d+|(?:tail\s+)?latency)|tail\s+latency|latency\s+(?:spike|regression)|cache\s+misses|memory\s+layout|hits\s+oom|n\+1\s+quer(?:y|ies)|(?:optimize|speed\s+up)\b.{0,45}\b(?:endpoint|route|query|queries|api|backend|server|db\s+pooling|memory\s+layout|throughput|latency|serialization|pool))\b`))
	rules.Insert("new_app", compileRule(`\bnew\s+(?:app|tool|cli|service|site)\b`))
	rules.Insert("behavior_hint", compileRule(`(?i)\bthat\s+\w+|\bfor\s+\w+ing\b`))
	rules.Insert("repo_link", compileRule("(?i)^(?:https?://)?(?:www\\.)?github\\.com/[^/]+/[^/]+"))
	rules.Insert("connector", compileRule(`(?i)\b(?:like|similar\s+to|inspired\s+by|based\s+on|modell?ed\s+(?:on|after)|such\s+as|e\.g\.|for\s+example,?|along\s+the\s+lines\s+of|(?:clone|copy|version)\s+of)\s+$`))
	rules.Insert("build_request", compileRule("\\b(?:build|create|make|start|implement|port|ship|turn|app|tool|cli|service|agent|system)\\b"))
	rules.Insert("sensitive_path", compileRule(`(?i)(?:^|/)(?:\.github/workflows/|hooks\.json$|mcp_config\.json$|AGENTS\.md$|CLAUDE\.md$|migrations?/|contain/)|(?:^|[/.])\.env(?:\.|$)|(?:^|[/._-])(?:auth|authentication|authori[sz]ation|oauth|jwt|password|passwords|login|sso|mfa|session|token|tokens|secret|secrets|credential|credentials|cred|rbac|acl|permission|permissions|policy|security|guard|sanitize|sanitizer|crypto|signature|billing|stripe|payment|payments)(?:$|[/._-])`))
	rules.Insert("sensitive", compileRule(`(?i)(?:^|[^A-Za-z0-9_])(?:\.env\b|\.github/workflows\b)|\b(?:auth|authentication|authori[sz]ation|oauth|jwt|session|token|tokens|secret|secrets|password|passwords|credential|credentials|rbac|acl|permission|permissions|migration|migrations|stripe|billing|payment|payments|webhook|webhooks|security|encrypt|decrypt|crypto|signature|ci\s+(?:workflow|pipeline|config|yaml|yml)|hooks?\.json|mcp_config|agents\.md|claude\.md|env\s+var|trust\s+boundary|sanitiz\w*|parser)\b`))
	rules.Insert("minimal_opt_out", compileRule(`(?i)\b(?:minimal\s+(?:fix|patch|change|diff|mvp)|quick\s+(?:spike|hack|fix|typo)|throwaway\s+(?:prototype|spike)|just\s+a\s+typo|one[- ]line\s+(?:fix|tweak)|tiny\s+(?:fix|tweak)|no\s+hardcore|skip\s+hardcore)\b`))
	rules.Insert("negation_clause", compileRule(`(?i)\b(?:no|not|never|without|don'?t|do\s+not|avoid|instead\s+of|refuse|forbid)\b`))
	rules.Insert("hardcore_system", compileRule(`(?i)\b(?:hardcore\s+mode|volumetric|density\s+field|domain\s+warp|hydraulic\s+erosion|wave\s+function\s+collapse|wfc|dual\s+contouring|surface\s+nets|editablemesh|voxel\s+mesh|parallel\s+luau|actor\s+pool|custom\s+(?:engine|compiler|solver|renderer|scheduler|allocator|mesher)|distributed\s+consensus|zero[- ]copy|lock[- ]free|full\s+rewrite|from\s+scratch|real[- ]time\s+physics|procedural\s+generation|n\+1|query\s+plan|connection\s+pool|backpressure|transactional\s+outbox|singleflight|cursor\s+pagination|tail\s+latency|simd|arena\s+allocator|ring\s+buffer|flat\s+hash)\b`))
	rules.Insert("fix", compileRule("(?i)\\bfix(?:es|ing)?\\b"))
	rules.Insert("fix_whole_system", compileRule(`(?i)\bfix\s+(?:everything|it\s+all|(?:our|the)\s+(?:whole\s+)?(?:architecture|system|design))\b`))
	rules.Insert("build_lead", compileRule(`(?i)^\s*(?:please\s+)?(?:build|rebuild|create|design|implement)\b`))
	rules.Insert("defect", compileRule(`(?i)\b(?:wrong\s+total|is\s+wrong|typo|bug|crash(?:es|ed|ing)?|fail(?:s|ed|ing)|throws?|broken|regression|error|40[0134]|50[0234]|redirect\s+loop|deadlock|race\s+condition|should\s+be|i'?m\s+(?:struggling|stuck)|struggling\s+with|stuck\s+on|keeps?\s+(?:breaking|failing|crashing)|does(?:n'?t|\s+not)\s+work)\b`))
	rules.Insert("question", compileRule("(?i)^\\s*(?:what|why|where|when|who|how (?:does|do|is|can)|explain|describe|read[- ]only|explore|list|investigate|summarize)\\b"))
	rules.Insert("link", compileRule(`(?i)(?:https?://|(?:www\.)?github\.com/)[^\s<>()\u{22}'\u{60}]+`))
	rules.Insert("github_item", compileRule(`(?i)^(?:https?://)?(?:www\.)?github\.com/[^/]+/[^/]+/(?:pull|issues|discussions|actions/runs)/\d+\b`))
	rules.Insert("whitespace", compileRule("\\s+"))
	rules.Insert("clause", compileRule("[.;!?]"))
	rules.Insert("loopback", compileRule(`(?i)^https?://(?:localhost|127\.0\.0\.1|0\.0\.0\.0|\[::1\])(?::\d+)?(?:[/?#]|$)`))
	rules.Insert("pin", compileRule(`(?i)\b(?:(?:must|have\s+to|has\s+to|required\s+to|only|strictly)\s+use|stick\s+(?:with|to)|keep\s+using|(?:do\s+not|don'?t|don\u{2019}t)\s+(?:replace|switch|swap|deviate)|exact\s+(?:1:1|clone|port|copy))\b`))
	return rules
}

type QuotaRoute struct {
	Mode   string
	Intent string
}

func quotaRoute(mode, intent string) QuotaRoute {
	return QuotaRoute{Mode: mode, Intent: intent}
}

func quotaAnchorCount(rules rt.Map[string, Pattern], text string) int {
	var seen rt.Set[string]
	for _, hit := range captures(rules, "concrete_anchor", text) {
		seen.Insert(rt.AsciiLower(hit.Groups[0]))
	}
	for _, hit2 := range captures(rules, "env_anchor", text) {
		seen.Insert(hit2.Groups[0])
	}
	if len(captures(rules, "clause_marker", text)) >= 2 {
		return seen.Len() + 1
	}
	return seen.Len()
}

func quotaTournament(rules rt.Map[string, Pattern], text string) QuotaRoute {
	build := matches(rules, "greenfield_lead", text) || matches(rules, "tournament_build", text)
	var v string
	if build {
		v = "execute"
	} else {
		v = "discover"
	}
	return quotaRoute("tournament", v)
}

// First match wins. Each entry is a rule key, a workflow mode and its default intent.
var quotaWorkflows []rt.Tuple3[string, string, string] = []rt.Tuple3[string, string, string]{rt.Tuple3[string, string, string]{A: "pr_review", B: "pr-review", C: "audit"}, rt.Tuple3[string, string, string]{A: "pr_conv", B: "pr-conversation", C: "execute"}, rt.Tuple3[string, string, string]{A: "babysit", B: "babysit", C: "execute"}, rt.Tuple3[string, string, string]{A: "issue_conv", B: "issue-conversation", C: "execute"}, rt.Tuple3[string, string, string]{A: "github_app", B: "github-app", C: "execute"}, rt.Tuple3[string, string, string]{A: "project_brief", B: "project-brief", C: "execute"}, rt.Tuple3[string, string, string]{A: "contribute", B: "contribute", C: "execute"}, rt.Tuple3[string, string, string]{A: "work_queue", B: "work-a-queue", C: "execute"}, rt.Tuple3[string, string, string]{A: "setup", B: "setup", C: "execute"}, rt.Tuple3[string, string, string]{A: "triage", B: "triage", C: "execute"}, rt.Tuple3[string, string, string]{A: "sme_review", B: "sme-review", C: "audit"}, rt.Tuple3[string, string, string]{A: "goal_review", B: "goal-review", C: "audit"}, rt.Tuple3[string, string, string]{A: "suggest", B: "suggest", C: "audit"}, rt.Tuple3[string, string, string]{A: "gen_ui", B: "gen-ui", C: "execute"}, rt.Tuple3[string, string, string]{A: "self_grill_core", B: "self-grill", C: "audit"}, rt.Tuple3[string, string, string]{A: "grill", B: "grill", C: "stress-test"}, rt.Tuple3[string, string, string]{A: "spec", B: "spec", C: "execute"}, rt.Tuple3[string, string, string]{A: "tickets", B: "tickets", C: "execute"}, rt.Tuple3[string, string, string]{A: "phased_build", B: "phased-build", C: "execute"}, rt.Tuple3[string, string, string]{A: "author_skill", B: "authoring-a-skill", C: "execute"}, rt.Tuple3[string, string, string]{A: "writing_agents", B: "writing-for-agents", C: "execute"}, rt.Tuple3[string, string, string]{A: "self_authoring", B: "self-authoring", C: "execute"}, rt.Tuple3[string, string, string]{A: "domain_model", B: "domain-model", C: "execute"}, rt.Tuple3[string, string, string]{A: "research", B: "research", C: "question"}, rt.Tuple3[string, string, string]{A: "flows", B: "flows", C: "question"}, rt.Tuple3[string, string, string]{A: "tdd", B: "tdd", C: "execute"}, rt.Tuple3[string, string, string]{A: "arch_review", B: "architecture-review", C: "audit"}, rt.Tuple3[string, string, string]{A: "retro", B: "retro", C: "audit"}, rt.Tuple3[string, string, string]{A: "wizard", B: "wizard", C: "execute"}, rt.Tuple3[string, string, string]{A: "course", B: "course", C: "question"}, rt.Tuple3[string, string, string]{A: "questionnaire", B: "questionnaire", C: "question"}, rt.Tuple3[string, string, string]{A: "re_explain", B: "re-explain", C: "question"}, rt.Tuple3[string, string, string]{A: "handoff", B: "handoff", C: "execute"}, rt.Tuple3[string, string, string]{A: "git_guardrails", B: "git-guardrails", C: "execute"}, rt.Tuple3[string, string, string]{A: "pre_commit", B: "pre-commit", C: "execute"}, rt.Tuple3[string, string, string]{A: "run_goal", B: "run-a-goal", C: "execute"}, rt.Tuple3[string, string, string]{A: "scrape", B: "scrape", C: "execute"}, rt.Tuple3[string, string, string]{A: "collect_all", B: "scrape", C: "execute"}, rt.Tuple3[string, string, string]{A: "wayfinder", B: "wayfinder", C: "chart"}, rt.Tuple3[string, string, string]{A: "refactoring", B: "refactoring", C: "execute"}, rt.Tuple3[string, string, string]{A: "security_audit", B: "security-audit", C: "audit"}, rt.Tuple3[string, string, string]{A: "no_comments", B: "no-comments", C: "execute"}, rt.Tuple3[string, string, string]{A: "formal_verif", B: "formal-verification", C: "audit"}, rt.Tuple3[string, string, string]{A: "correct", B: "correct", C: "execute"}, rt.Tuple3[string, string, string]{A: "fuzz", B: "swarm", C: "audit"}, rt.Tuple3[string, string, string]{A: "prompt_upgrade", B: "prompt-upgrade", C: "stress-test"}, rt.Tuple3[string, string, string]{A: "video_forensics", B: "video-forensics", C: "audit"}, rt.Tuple3[string, string, string]{A: "pr_agent", B: "pr-agent", C: "audit"}, rt.Tuple3[string, string, string]{A: "prior_art", B: "prior-art", C: "question"}, rt.Tuple3[string, string, string]{A: "inner_loop", B: "inner-loop", C: "execute"}, rt.Tuple3[string, string, string]{A: "eval_mode", B: "eval", C: "audit"}, rt.Tuple3[string, string, string]{A: "hillclimb", B: "hillclimb", C: "execute"}, rt.Tuple3[string, string, string]{A: "visual_e2e", B: "visual-e2e", C: "execute"}, rt.Tuple3[string, string, string]{A: "open_design", B: "open-design-evidence", C: "execute"}, rt.Tuple3[string, string, string]{A: "agent_collab", B: "agent-collaboration", C: "question"}, rt.Tuple3[string, string, string]{A: "tool_routing", B: "tool-routing", C: "question"}, rt.Tuple3[string, string, string]{A: "prototype", B: "prototype", C: "execute"}, rt.Tuple3[string, string, string]{A: "opening_pr", B: "opening-a-pr", C: "execute"}, rt.Tuple3[string, string, string]{A: "shipping", B: "shipping", C: "execute"}, rt.Tuple3[string, string, string]{A: "pause_safely", B: "pause-safely", C: "execute"}, rt.Tuple3[string, string, string]{A: "session_pickup", B: "session-pickup", C: "execute"}, rt.Tuple3[string, string, string]{A: "worktree_cleanup", B: "worktree-cleanup", C: "execute"}, rt.Tuple3[string, string, string]{A: "workspace_map", B: "workspace-map", C: "question"}, rt.Tuple3[string, string, string]{A: "visual_parity", B: "visual-parity", C: "execute"}, rt.Tuple3[string, string, string]{A: "ref_rebuild", B: "reference-rebuild", C: "execute"}, rt.Tuple3[string, string, string]{A: "runtime_forensics", B: "runtime-forensics", C: "audit"}, rt.Tuple3[string, string, string]{A: "trace_forensics", B: "trace-forensics", C: "audit"}, rt.Tuple3[string, string, string]{A: "teach_me", B: "teach", C: "question"}, rt.Tuple3[string, string, string]{A: "blast_radius", B: "blast-radius", C: "audit"}, rt.Tuple3[string, string, string]{A: "sharpen", B: "sharpen", C: "stress-test"}, rt.Tuple3[string, string, string]{A: "reflect", B: "reflect", C: "audit"}, rt.Tuple3[string, string, string]{A: "recall", B: "recall", C: "question"}, rt.Tuple3[string, string, string]{A: "arena", B: "arena", C: "discover"}, rt.Tuple3[string, string, string]{A: "interrogate", B: "interrogate", C: "audit"}, rt.Tuple3[string, string, string]{A: "deep_stack", B: "deep-stack", C: "question"}, rt.Tuple3[string, string, string]{A: "end_to_end", B: "end-to-end", C: "execute"}}

func quotaWorkflowMatches(rules rt.Map[string, Pattern], key string, text, lower string, hasFactory bool) bool {
	switch key {
	case "pr_conv":
		return matches(rules, key, lower) || matches(rules, "pr_num", lower) && matches(rules, "land_it", lower)
	case "work_queue":
		return matches(rules, key, lower) || hasFactory && matches(rules, "factory_queue", lower)
	case "self_grill_core":
		return matches(rules, key, text) || matches(rules, "self_grill_gaps", text) && !matches(rules, "arch_research_gaps", text)
	case "grill":
		return matches(rules, key, text)
	case "teach_me":
		return matches(rules, key, lower) && !matches(rules, "over_the_next", lower)
	case "deep_stack":
		return matches(rules, key, lower) && !matches(rules, "greenfield_lead", text)
	case "collect_all":
		return matches(rules, key, lower) && !matches(rules, "collect_all_excluded", lower)
	default:
		return matches(rules, key, lower)
	}
}

// Explicit workflows precede broad questions and repository-dependent fallback routes.
func quotaExplicit(rules rt.Map[string, Pattern], text string, hasFactory bool) QuotaRoute {
	lower := rt.AsciiLower(text)
	for _, workflow := range quotaWorkflows {
		key, mode, intent := workflow.A, workflow.B, workflow.C
		if !quotaWorkflowMatches(rules, key, text, lower, hasFactory) {
			continue
		}
		if key == "inner_loop" && strings.Contains(lower, "audit") {
			return quotaRoute(mode, "audit")
		}
		return quotaRoute(mode, intent)
	}
	return quotaRoute("", "")
}

func quotaLinkContext(rules rt.Map[string, Pattern], text string, defect bool) (string, bool) {
	prose := text
	external := false
	for _, hit := range captures(rules, "link", text) {
		url := hit.Groups[0]
		if matches(rules, "loopback", url) || matches(rules, "github_item", url) {
			continue
		}
		if defect && strings.Contains(url, "/blob/") {
			continue
		}
		external = external || matches(rules, "repo_link", url) || matches(rules, "connector", text[:hit.Start])
		prose = rt.Replace(prose, url, " ")
	}
	return prose, external
}

func quotaNewApp(rules rt.Map[string, Pattern], text, lower string, anchors int) *QuotaRoute {
	if matches(rules, "new_app", lower) {
		leads := captures(rules, "greenfield_lead", text)
		if !(len(leads) == 0) {
			lead := leads[0]
			remainder := rt.Trim(text[lead.End:len(text)])
			if anchors > 0 || matches(rules, "concrete_action", remainder) || matches(rules, "behavior_hint", remainder) {
				return new(quotaRoute("prior-art", "execute"))
			}
			return new(quotaRoute("tournament", "execute"))
		}
	}
	return nil
}

func quotaClassify(rules rt.Map[string, Pattern], text string) QuotaRoute {
	explicit := quotaExplicit(rules, text, false)
	if !(explicit.Mode == "") {
		return explicit
	}
	lower := rt.AsciiLower(text)
	defect := matches(rules, "fix", text) && !matches(rules, "fix_whole_system", text) || !matches(rules, "build_lead", text) && matches(rules, "defect", text)
	prose, external := quotaLinkContext(rules, text, defect)
	anchors := quotaAnchorCount(rules, prose)
	if matches(rules, "tournament_explicit", text) || matches(rules, "open_ambition", text) && anchors <= 1 {
		return quotaTournament(rules, text)
	}
	if matches(rules, "question_lead", lower) && !matches(rules, "mutation_verb", lower) {
		return quotaRoute("investigation", "question")
	}
	if matches(rules, "perf_issue", lower) {
		return quotaRoute("perf-issue", "execute")
	}
	if found := quotaNewApp(rules, text, lower, anchors); found != nil {
		return *found
	}
	if defect {
		return quotaRoute("bug-fix", "execute")
	}
	if anchors == 0 && external && !matches(rules, "pin", text) && !quotaMinimal(rules, text) {
		if matches(rules, "build_request", lower) {
			return quotaRoute("prior-art", "execute")
		}
		return quotaRoute("research", "question")
	}
	action := matches(rules, "concrete_action", text)
	if anchors > 0 || action && matches(rules, "concrete_surface", text) {
		return quotaRoute("feature", "execute")
	}
	if action {
		return quotaRoute("grill", "stress-test")
	}
	return quotaTournament(rules, text)
}

func quotaMinimal(rules rt.Map[string, Pattern], prompt string) bool {
	for _, hit := range captures(rules, "minimal_opt_out", prompt) {
		token := rt.AsciiLower(hit.Groups[0])
		if token == "no hardcore" || token == "skip hardcore" {
			return true
		}
		start := 0
		for _, stop := range captures(rules, "clause", prompt[:hit.Start]) {
			start = stop.End
		}
		if !matches(rules, "negation_clause", prompt[start:hit.Start]) {
			return true
		}
	}
	return false
}

func quotaRequested(rules rt.Map[string, Pattern], prompt, text string, route QuotaRoute) string {
	if prompt == "" {
		return ""
	}
	if route.Intent == "question" || route.Intent == "audit" || route.Intent != "execute" && matches(rules, "question", prompt) {
		return "none"
	}
	lower := rt.AsciiLower(text)
	mode := route.Mode
	sensitive := matches(rules, "sensitive_prompt", text) || matches(rules, "env_anchor", text)
	cross := matches(rules, "cross_cutting", lower)
	var large bool
	switch mode {
	case "work-a-queue", "run-a-goal", "phased-build", "wayfinder", "shipping", "swarm", "end-to-end":
		large = true
	case "prior-art":
		large = matches(rules, "prior_art_new", lower)
	case "inner-loop":
		large = cross
	case "feature", "refactoring", "tdd":
		large = cross || sensitive && len(captures(rules, "clause_count", lower)) >= 2
	default:
		large = false
	}
	if large || matches(rules, "hardcore_system", prompt) {
		return "L"
	}
	fix := mode == "bug-fix" || mode == "pr-conversation" || mode == "refactoring"
	if fix && !sensitive && !cross && matches(rules, "small_fix", text) || quotaMinimal(rules, prompt) {
		return "S"
	}
	return ""
}
