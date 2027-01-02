package dmb

import (
	"math"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type QuotaPlan struct {
	BudgetMode           string                 `json:"budget_mode,required"`
	DiffFiles            int                    `json:"diff_files"`
	DiffLines            int                    `json:"diff_lines"`
	MaxParallelWorktrees int                    `json:"max_parallel_worktrees"`
	MaxReviewRounds      int                    `json:"max_review_rounds"`
	MaxReviewSubagents   int                    `json:"max_review_subagents"`
	MaxSubagentsPerTask  int                    `json:"max_subagents_per_task"`
	MeasuredSize         string                 `json:"measured_size"`
	NestedAntiStacking   bool                   `json:"nested_anti_stacking"`
	OuterHarness         string                 `json:"outer_harness"`
	PanelSeats           int                    `json:"panel_seats"`
	Rationale            string                 `json:"rationale,required"`
	RereviewStrategy     string                 `json:"rereview_strategy"`
	ReviewStrategy       string                 `json:"review_strategy,required"`
	Sensitive            bool                   `json:"sensitive"`
	SubagentModels       rt.Map[string, string] `json:"subagent_models,required"`
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *QuotaPlan) SetDefaults() {
	v.MaxParallelWorktrees = 1
	v.MaxReviewRounds = 1
	v.OuterHarness = "none"
	v.RereviewStrategy = "delta-only-inline"
}

func quotaDiscovery(mode string) bool {
	switch mode {
	case "question", "read-only", "exploration", "discovery", "investigation", "runtime-forensics", "trace-forensics", "pr-review", "grill", "product-lens", "devex-review", "self-grill", "tournament", "research", "flows", "architecture-review", "retro", "course", "questionnaire", "re-explain", "security-audit", "variant-analysis", "pr-agent", "blast-radius", "sharpen", "reframe", "reflect", "recall", "catchup-video", "interrogate", "sme-review", "formal-verification", "statechart", "prior-art", "wizard", "scrape", "suggest", "teach", "why", "how", "autoroute", "goal-review", "workspace-map", "open-design-evidence", "deep-stack", "seo-and-geo", "multi-phase-plan":
		return true
	default:
		return false
	}
}

func quotaModels(large bool) rt.Map[string, string] {
	var models rt.Map[string, string]
	for _, role := range []string{"comment-sicko", "mechanical", "panel_verifier", "researcher", "reviewer"} {
		models.Insert(role, "flash")
	}
	models.Insert("scout", "flash_lite")
	models.Insert("security-reviewer", "flash")
	var v string
	if large {
		v = "inherit"
	} else {
		v = "flash"
	}
	models.Insert("slice_worker", v)
	return models
}

func computeQuotaPlan(size, mode string, diffLines int, isSensitive bool, outerHarness string, leanMode, isMergeGate bool) QuotaPlan {
	discovery := !isMergeGate && (size == "none" || quotaDiscovery(mode))
	large := !discovery && (isSensitive || diffLines > 250 || size == "L")
	var seats int
	if isMergeGate {
		seats = 3
	} else {
		seats = 0
	}
	models := quotaModels(large)
	if ciIn([]string{"teamwork", "swarm", "subagent"}, outerHarness) {
		return QuotaPlan{
			BudgetMode:           "nested-single-pass",
			OuterHarness:         outerHarness,
			NestedAntiStacking:   true,
			PanelSeats:           seats,
			ReviewStrategy:       "inline-4-lens-plus-deterministic-scripts",
			SubagentModels:       models,
			Rationale:            "Outer orchestrator '" + outerHarness + "' owns multi-agent verification waves; child keeps max_subagents=0 and reuses the outer wave for merge only when it supplies 3 independent evidence-backed votes at the exact head.",
			MaxParallelWorktrees: 1,
			MaxReviewRounds:      1,
			RereviewStrategy:     "delta-only-inline",
		}
	}
	if discovery || !large && size == "S" && diffLines <= 30 && !isMergeGate {
		return QuotaPlan{
			BudgetMode:           "inline-zero-spawn",
			ReviewStrategy:       "author-inline-checklist",
			SubagentModels:       models,
			Rationale:            "Size S / discovery tasks run inline with deterministic scripts and zero cold-cache subagent overhead.",
			MaxParallelWorktrees: 1,
			MaxReviewRounds:      1,
			OuterHarness:         "none",
			RereviewStrategy:     "delta-only-inline",
		}
	}
	if !large {
		var v int
		if isMergeGate {
			v = 3
		} else {
			v = 1
		}
		var v2 int
		if leanMode {
			v2 = 1
		} else {
			v2 = 2
		}
		return QuotaPlan{
			BudgetMode:           "lean-single-bundle",
			MaxSubagentsPerTask:  v,
			MaxReviewSubagents:   1,
			PanelSeats:           seats,
			MaxReviewRounds:      2,
			MaxParallelWorktrees: v2,
			ReviewStrategy:       "single-prosecutor-bundle-all-4-lenses",
			RereviewStrategy:     "delta-only-reuse-warm-reviewer",
			SubagentModels:       models,
			Rationale:            "Use one reviewer for all lenses, reserve 3 panel seats at the merge gate, and send only changed hunks for follow-up review.",
			OuterHarness:         "none",
		}
	}
	split := isSensitive || diffLines > 800
	var v3 int
	if isMergeGate {
		v3 = 5
	} else {
		v3 = 3
	}
	var v4 int
	if split {
		v4 = 2
	} else {
		v4 = 1
	}
	var v5 string
	if split {
		v5 = "bundle-prosecutor-plus-security-split"
	} else {
		v5 = "single-prosecutor-bundle-all-4-lenses"
	}
	return QuotaPlan{
		BudgetMode:           "capped-hardcore-l",
		MaxSubagentsPerTask:  v3,
		MaxReviewSubagents:   v4,
		PanelSeats:           seats,
		MaxReviewRounds:      2,
		MaxParallelWorktrees: 2,
		ReviewStrategy:       v5,
		RereviewStrategy:     "delta-only-1-verifier-on-new-hunks",
		SubagentModels:       models,
		Rationale:            "Hardcore L cap: scouts pinned to flash_lite, review consolidated into 1-2 bundle passes (never 4 cold diff reads), 3-seat panel reserved strictly for final green merge SHA, Round 2+ restricted to git diff <last_sha>..HEAD, and parallel worktrees capped at 2 to prevent 429 respawn storms.",
		OuterHarness:         "none",
	}
}

func quotaEnv(h *Host, keys []string) bool {
	for _, key := range keys {
		value := rt.Trim(rt.Or(h.Env.Var(key), ""))
		if !(value == "") && value != "0" {
			return true
		}
	}
	return false
}

func detectOuterHarness(h *Host, repo, explicit string) string {
	choice := rt.AsciiLower(rt.Trim(explicit))
	if choice == "teamwork" || choice == "swarm" || choice == "subagent" {
		return choice
	}
	if quotaEnv(h, []string{"TEAMWORK_RUN_ID", "TEAMWORK_ROLE", "TEAMWORK_ORCHESTRATOR"}) {
		return "teamwork"
	}
	if quotaEnv(h, []string{"SWARM_ID", "AGY_SWARM_MEMBER", "SWARM_WORKER"}) {
		return "swarm"
	}
	if quotaEnv(h, []string{"DEEPMODEBOT_SUBAGENT_DEPTH", "DEEPMODEBOT_WORKER_ID", "AGY_PARENT_CONVERSATION_ID"}) {
		return "subagent"
	}
	v, _ := h.Fs.Resolve(".")
	cwd := rt.AsciiLower(rt.Replace(v, "\\", "/"))
	root := rt.AsciiLower(rt.Replace(repo, "\\", "/"))
	if strings.Contains(cwd, "/.agents/teamwork/") || strings.Contains(cwd, "/teamwork_worker") || strings.Contains(root, "/.agents/teamwork/") {
		return "teamwork"
	}
	return "none"
}

type ChangeSummary struct {
	Lines       int
	Files       int
	Sensitive   bool
	UnknownSize bool
}

func quotaSize(diff ChangeSummary, requested string) string {
	if diff.Sensitive || diff.Lines > 250 || diff.Files > 8 || requested == "L" {
		return "L"
	}
	if requested == "M" || diff.UnknownSize || diff.Lines > 30 || diff.Files > 2 {
		return "M"
	}
	if requested == "S" || diff.Lines > 0 || diff.Files > 0 {
		return "S"
	}
	return "M"
}

func quotaObserve(diff *ChangeSummary, rules rt.Map[string, Pattern], name string) {
	diff.Files++
	if !diff.Sensitive {
		diff.Sensitive = strings.HasPrefix(name, ".deepmodebot/") || strings.HasSuffix(name, "SKILL.md") || matches(rules, "sensitive_path", name)
	}
}

func quotaAdd(a, b int) int {
	limit := math.MaxInt
	if b > limit-a {
		return limit
	}
	return a + b
}

func quotaCount(value string) *int {
	n, err := rt.ParseCount(value)
	if err != nil {
		return nil
	}
	return new(n)
}

// Git -z leaves tabs and newlines in filenames. Only the first two tabs
// delimit fields. Binary and untracked paths count as changes of unknown size.
func quotaNumstat(rules rt.Map[string, Pattern], tracked, untracked string, unborn bool) *ChangeSummary {
	diff := ChangeSummary{UnknownSize: unborn}
	for _, row := range rt.Split(tracked, "\x00") {
		if row == "" {
			continue
		}
		parts := rt.Split(row, "\t")
		if len(parts) < 3 {
			return nil
		}
		start := len(parts[0]) + len(parts[1]) + 2
		quotaObserve(&diff, rules, row[start:len(row)])
		if found := quotaCount(parts[0]); found != nil {
			if found2 := quotaCount(parts[1]); found2 != nil {
				diff.Lines = quotaAdd(diff.Lines, quotaAdd(*found, *found2))
				continue
			}
		}
		diff.UnknownSize = true
	}
	for _, name := range rt.Split(untracked, "\x00") {
		if name == "" {
			continue
		}
		quotaObserve(&diff, rules, name)
		diff.UnknownSize = true
	}
	return new(diff)
}

func quotaGit(h *Host, repo string, args []string) *string {
	cmd := sys.NewCommand("git")
	cmd.Cwd = repo
	cmd.Args = []string{"--no-optional-locks", "-c", "core.quotePath=false"}
	for _, arg := range args {
		cmd.Args = append(cmd.Args, arg)
	}
	out, err := h.Process.Run(cmd)
	if err != nil {
		return nil
	}
	return new(out.Stdout)
}

func quotaMergeBase(h *Host, repo string) string {
	branch := rt.Trim(rt.Or(quotaGit(h, repo, []string{"rev-parse", "--abbrev-ref", "HEAD"}), ""))
	if branch == "" || branch == "main" || branch == "master" || branch == "HEAD" {
		return ""
	}
	head := rt.Trim(rt.Or(quotaGit(h, repo, []string{"rev-parse", "HEAD"}), ""))
	for _, reference := range []string{"origin/main", "origin/master", "main", "master"} {
		base := rt.Trim(rt.Or(quotaGit(h, repo, []string{"merge-base", "HEAD", reference}), ""))
		if !(base == "") && base != head {
			return base
		}
	}
	return ""
}

func quotaMeasure(h *Host, rules rt.Map[string, Pattern], repo, base string) *ChangeSummary {
	if base == "" {
		v, _ := h.Fs.Exists(rt.JoinPath(repo, ".git"))
		if !v {
			top := rt.Trim(rt.Or(quotaGit(h, repo, []string{"rev-parse", "--show-toplevel"}), ""))
			ok := top == ""
			if !ok {
				v2, err := normCompareKey(h, top)
				if err != nil {
					v2 = top
				}
				v3, err := normCompareKey(h, repo)
				if err != nil {
					v3 = repo
				}
				ok = v2 != v3
			}
			if ok {
				return new(ChangeSummary{})
			}
		}
	}
	reference := base
	if reference == "" {
		if quotaGit(h, repo, []string{"rev-parse", "--verify", "HEAD"}) != nil {
			reference = "HEAD"
		} else {
			reference = "--cached"
		}
	} else if strings.HasPrefix(reference, "-") {
		return nil
	}
	found := quotaGit(h, repo, []string{"diff", "--no-ext-diff", "--no-textconv", "--no-renames", "--numstat", "-z", reference, "--"})
	if found == nil {
		return nil
	}
	found2 := quotaGit(h, repo, []string{"ls-files", "--others", "--exclude-standard", "-z"})
	if found2 == nil {
		return nil
	}
	return quotaNumstat(rules, *found, *found2, reference == "--cached")
}

type QuotaOptions struct {
	Root      string
	Task      string
	Mode      string
	Size      string
	Base      *string
	Lines     int
	Sensitive bool
	Outer     string
	Lean      bool
	Merge     bool
	AsJSON    bool
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *QuotaOptions) SetDefaults() {
	v.Root = "."
}

func quotaMerge(mode string) bool {
	return mode == "shipping" || mode == "opening-a-pr" || mode == "pr-conversation" || mode == "work-a-queue"
}

func quotaPlan(h *Host, opts QuotaOptions) (QuotaPlan, error) {
	rules := quotaRules()
	prompt := opts.Task
	repo := opts.Root
	text := rt.Trim(replaceMatches(rules, "whitespace", prompt, " "))
	route := quotaClassify(rules, text)
	var requested string
	if opts.Size == "" {
		requested = quotaRequested(rules, prompt, text, route)
	} else {
		requested = opts.Size
	}
	merge := opts.Merge || quotaMerge(opts.Mode) || quotaMerge(route.Mode)
	readOnly := !merge && (requested == "none" || quotaDiscovery(opts.Mode))
	outer := detectOuterHarness(h, repo, opts.Outer)
	diff := ChangeSummary{}
	if !readOnly || opts.Base != nil {
		var base string
		if opts.Base != nil {
			if *opts.Base == "" || strings.HasPrefix(*opts.Base, "-") {
				return QuotaPlan{}, UsageError{Message: "invalid --base"}
			}
			base = *opts.Base
		} else if merge {
			base = quotaMergeBase(h, repo)
		} else {
			base = ""
		}
		found := quotaMeasure(h, rules, repo, base)
		if found == nil {
			return QuotaPlan{}, UsageError{Message: "could not measure Git changes, check repository and --base"}
		}
		diff = *found
	}
	if diff.Lines < opts.Lines {
		diff.Lines = opts.Lines
	}
	diff.Sensitive = diff.Sensitive || opts.Sensitive || matches(rules, "sensitive", prompt)
	var size string
	if readOnly {
		size = "none"
	} else {
		size = quotaSize(diff, requested)
	}
	plan := computeQuotaPlan(size, opts.Mode, diff.Lines, diff.Sensitive, outer, opts.Lean, merge)
	plan.MeasuredSize = size
	plan.Sensitive = diff.Sensitive
	plan.DiffLines = diff.Lines
	plan.DiffFiles = diff.Files
	return plan, nil
}

func autoPlan(h *Host, repo, prompt string) QuotaPlan {
	v, err := quotaPlan(h, QuotaOptions{Root: repo, Task: prompt})
	if err != nil {
		fallback := computeQuotaPlan("L", "feature", 0, true, detectOuterHarness(h, repo, "auto"), false, false)
		fallback.MeasuredSize = "L"
		fallback.Sensitive = true
		v = fallback
	}
	return v
}

func quotaHint(plan QuotaPlan) string {
	return "Task budget " + plan.BudgetMode + ": at most " + strconv.Itoa(plan.MaxSubagentsPerTask) + " subagents, " + strconv.Itoa(plan.MaxReviewSubagents) + " reviewers, " + strconv.Itoa(plan.MaxReviewRounds) + " review rounds. " + plan.RereviewStrategy + "."
}

func budgetHint(h *Host, prompt, repo string) string {
	return quotaHint(autoPlan(h, repo, prompt))
}
