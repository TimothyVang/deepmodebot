package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func firstChars(text string, limit int) string {
	var value strings.Builder
	count := 0
	for c := range rt.Chars(text) {
		if count >= limit {
			break
		}
		value.WriteRune(rune(c))
		count++
	}
	return value.String()
}

func threadCandidates(h *Host, db int, query, repo string) ([]string, error) {
	if !(query == "") {
		var out []string
		leave, err := func() (leave bool, err error) {
			exact, err := prepareBound(db, "SELECT thread_id FROM threads WHERE thread_id=?1", []Param{ParamText{query}})
			if err != nil {
				return false, err
			}
			defer func() {
				SqliteFinalize(exact)
			}()
			v, err := nextRow(db, exact)
			if err != nil {
				return false, err
			}
			if v {
				out = []string{query}
				return true, nil
			}
			return false, nil
		}()
		if err != nil {
			return nil, err
		}
		if leave {
			return out, nil
		}
	}
	stmt, err := prepare(db, "SELECT thread_id, repo_root FROM threads ORDER BY updated_at DESC LIMIT 200")
	if err != nil {
		return nil, err
	}
	defer func() {
		SqliteFinalize(stmt)
	}()
	var ids []string
	var target string
	if query == "" {
		v, err := normCompareKey(h, repo)
		if err != nil {
			return nil, err
		}
		target = v
	} else {
		target = ""
	}
	for {
		v, err := nextRow(db, stmt)
		if err != nil {
			return nil, err
		}
		if !v {
			break
		}
		id := columnText(stmt, 0)
		if query == "" {
			root := columnText(stmt, 1)
			if !(rt.Trim(root) == "") {
				v2, err := normCompareKey(h, root)
				if err != nil {
					return nil, err
				}
				if v2 == target {
					return []string{id}, nil
				}
			}
		} else if strings.HasPrefix(id, query) {
			ids = append(ids, id)
		}
	}
	return ids, nil
}

func lookupThread(h *Host, path string, input, repo string) (*string, error) {
	query := rt.Trim(input)
	var ids []string
	v, err := h.Fs.Exists(path)
	if err != nil {
		return nil, err
	}
	if v {
		err := func() (err error) {
			db, err := openDB(path, true)
			if err != nil {
				return err
			}
			defer func() {
				SqliteClose(db)
			}()
			v2, err := threadCandidates(h, db, query, repo)
			if err != nil {
				return err
			}
			ids = v2
			return nil
		}()
		if err != nil {
			return nil, err
		}
	}
	if len(ids) == 1 {
		return new(ids[0]), nil
	}
	if query == "" {
		return nil, nil
	}
	if len(ids) == 0 {
		return nil, DbError{Message: "thread \"" + query + "\" not found"}
	}
	var n int
	if len(ids) > 5 {
		n = 5
	} else {
		n = len(ids)
	}
	preview := strings.Join(slices.Clone(ids[0:n]), ", ")
	return nil, DbError{Message: "thread prefix \"" + query + "\" is ambiguous (" + strconv.Itoa(len(ids)) + " matches: " + preview + ")"}
}

func worktreeFallback(h *Host, repo string) (bool, error) {
	v, err := gitProjectRoots(h, repo)
	if err != nil {
		return false, err
	}
	if v == nil {
		return true, nil
	}
	ceilings := rt.Or(h.Env.Var("GIT_CEILING_DIRECTORIES"), "")
	var v2 string
	if sys.Target() == sys.Windows {
		v2 = ";"
	} else {
		v2 = ":"
	}
	for _, path := range rt.Split(ceilings, v2) {
		if !rt.IsAbsolute(path) {
			continue
		}
		ceiling, err := realPath(h, path)
		if err != nil {
			return false, err
		}
		if repo != ceiling {
			v3, err := inside(h, repo, ceiling)
			if err != nil {
				return false, err
			}
			if v3 {
				v4, err := inside(h, ceiling, (*v)[0])
				if err != nil {
					return false, err
				}
				if v4 {
					return true, nil
				}
			}
		}
	}
	return false, nil
}

type RunRoute struct {
	CompactMenu           *MenuPacket `json:"compact_menu,omitempty"`
	PromptPrefix          string      `json:"prompt_prefix,required"`
	ReasoningEffort       string      `json:"reasoning_effort"`
	Signals               []string    `json:"signals"`
	Skills                []string    `json:"skills"`
	WorkspaceIntelligence *TaskIntel  `json:"workspace_intelligence,omitempty"`
}

type DryRun struct {
	DryRun                bool      `json:"dry_run"`
	EffectiveExtraArgs    []string  `json:"effective_extra_args,required"`
	ForceGates            bool      `json:"force_gates,required"`
	HarnessError          *string   `json:"harness_error"`
	InstalledHarnesses    []string  `json:"installed_harnesses"`
	MaxAttempts           int32     `json:"max_attempts,required"`
	Model                 string    `json:"model,required"`
	PromptChars           int       `json:"prompt_chars"`
	Repo                  string    `json:"repo,required"`
	RequestedHarness      string    `json:"requested_harness,required"`
	Route                 *RunRoute `json:"route"`
	SandboxFallbackNonGit bool      `json:"sandbox_fallback_non_git"`
	SandboxTier           string    `json:"sandbox_tier,required"`
	SelectedHarness       *string   `json:"selected_harness"`
	Stream                bool      `json:"stream,required"`
	ThreadID              *string   `json:"thread_id"`
	ThreadMode            string    `json:"thread_mode"`
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *DryRun) SetDefaults() {
	v.DryRun = true
	v.ThreadMode = "create"
}

func chooseHarness(plan *DryRun, cfg StudioConfig, list []Harness) {
	for _, hValue := range list {
		if hValue.Installed && hValue.Allowed {
			plan.InstalledHarnesses = append(plan.InstalledHarnesses, hValue.ID)
		}
	}
	req := rt.AsciiLower(rt.Trim(plan.RequestedHarness))
	var names []string
	for _, name := range cfg.AllowedHarnesses {
		names = append(names, jsonx.Encode(name))
	}
	allowed := "[" + strings.Join(names, ", ") + "]"
	if req == "" || req == "auto" {
		for _, pref := range cfg.HarnessPriority {
			if slices.Contains(plan.InstalledHarnesses, pref) {
				plan.SelectedHarness = new(pref)
				return
			}
		}
		if !(len(plan.InstalledHarnesses) == 0) {
			plan.SelectedHarness = new(plan.InstalledHarnesses[0])
		} else {
			plan.HarnessError = new("no installed and allowed harness found (allowed=" + allowed + ")")
		}
	} else if !allowedHarness(cfg, req) {
		plan.HarnessError = new("harness \"" + req + "\" is not in allowed_harnesses (" + allowed + ")")
	} else {
		plan.SelectedHarness = new(req)
	}
}

func dryRun(h *Host, opts RunCliOpts, repo string, route *RunRoute) (DryRun, error) {
	cfg := studioConfig(h, repo)
	var v string
	if opts.SandboxTier == "" {
		v = rt.Trim(cfg.DefaultSandbox)
	} else {
		v = rt.Trim(opts.SandboxTier)
	}
	tier := rt.AsciiLower(v)
	if tier == "" {
		tier = "worktree"
	}
	ok := opts.SandboxTier == "" && tier == "worktree"
	if ok {
		v2, err := worktreeFallback(h, repo)
		if err != nil {
			return DryRun{}, err
		}
		ok = v2
	}
	fallback := ok
	v3, err := realPath(h, repo)
	if err != nil {
		return DryRun{}, err
	}
	v5 := slices.Clone(opts.ExtraArgs)
	var v4 int32
	if opts.MaxAttempts > 0 {
		v4 = opts.MaxAttempts
	} else {
		v4 = cfg.MaxIterations
	}
	var v6 string
	if fallback {
		v6 = "none"
	} else {
		v6 = tier
	}
	plan := DryRun{
		Repo:                  v3,
		EffectiveExtraArgs:    v5,
		ForceGates:            opts.ForceGates,
		RequestedHarness:      opts.Harness,
		Model:                 opts.Model,
		Stream:                opts.Stream && !opts.AsJSON,
		MaxAttempts:           v4,
		SandboxFallbackNonGit: fallback,
		SandboxTier:           v6,
		Route:                 rt.Clone(route),
		DryRun:                true,
		ThreadMode:            "create",
	}
	for range rt.Chars(opts.Prompt) {
		plan.PromptChars++
	}
	if !(opts.Thread == "") || opts.ContinueLatest {
		v7, err := lookupThread(h, cfg.DBPath, opts.Thread, repo)
		if err != nil {
			return DryRun{}, err
		}
		plan.ThreadID = v7
		if plan.ThreadID != nil {
			plan.ThreadMode = "resume"
		}
	}
	chooseHarness(&plan, cfg, detectHarnesses(h, cfg))
	var effort string
	if route != nil {
		effort = route.ReasoningEffort
	} else {
		effort = ""
	}
	plan.EffectiveExtraArgs = reasoningArgs(h, rt.Or(plan.SelectedHarness, ""), opts.ExtraArgs, effort)
	return plan, nil
}

func dryText(plan DryRun) string {
	errorValue := rt.Or(plan.HarnessError, "unavailable")
	found := plan.SelectedHarness
	if found == nil {
		found = new("none (" + errorValue + ")")
	}
	selected := *found
	var fallback string
	if plan.SandboxFallbackNonGit {
		fallback = " (non-git fallback)"
	} else {
		fallback = ""
	}
	var suffix string
	if plan.ThreadID != nil {
		suffix = " (" + firstChars(*plan.ThreadID, 8) + ")"
	} else {
		suffix = ""
	}
	lines := []string{"deepmode dry-run plan:", "  repo:         " + plan.Repo, "  harness:      " + selected + " (requested: " + plan.RequestedHarness + ")", "  sandbox:      " + plan.SandboxTier + fallback, "  thread:       " + plan.ThreadMode + suffix, "  max_attempts: " + strconv.Itoa(int(plan.MaxAttempts)) + "  force_gates: " + strconv.FormatBool(plan.ForceGates)}
	if plan.Route != nil {
		lines = append(lines, "  route:        skills=["+strings.Join(plan.Route.Skills, ", ")+"] signals=["+strings.Join(plan.Route.Signals, ", ")+"]")
		if plan.Route.WorkspaceIntelligence != nil {
			lines = append(lines, "  pre-edit risk: "+strconv.Itoa(plan.Route.WorkspaceIntelligence.RiskScore)+"/100; effort: "+plan.Route.ReasoningEffort)
			if !(plan.Route.WorkspaceIntelligence.Context == "") {
				lines = append(lines, plan.Route.WorkspaceIntelligence.Context[:len(plan.Route.WorkspaceIntelligence.Context)-1])
			}
		}
		lines = append(lines, "  harness args: "+jsonx.Encode(plan.EffectiveExtraArgs))
	}
	return strings.Join(lines, "\n")
}

func runCLI(h *Host, args []string, studio bool) (byte, error) {
	opts, err := parseRunArgs(h, args)
	if err != nil {
		failure := err.(UsageError)
		h.Stdio.Eprintln("deepmode run: " + failure.Message)
		return 2, nil
	}
	if opts.Help {
		if err := h.Stdio.Write([]byte(runHelp())); err != nil {
			return 0, err
		}
		return 0, nil
	}
	var repo string
	if rt.Trim(opts.Repo) == "" {
		v, err := realPath(h, ".")
		if err != nil {
			return 0, err
		}
		repo = v
	} else {
		repo = rt.Trim(opts.Repo)
	}
	var route *RunRoute
	if !studio {
		explicit := dryExplicitRoute(args)
		if explicit && opts.Route {
			budget := autoPlan(h, repo, opts.Prompt)
			route = new(discoveryRoute(h, repo, opts.Prompt, budget))
		}
		if !explicit {
			route = new(RunRoute{PromptPrefix: budgetHint(h, opts.Prompt, repo)})
		}
	}
	plan, err := dryRun(h, opts, repo, route)
	if err != nil {
		switch failure := err.(type) {
		case DbError:
			h.Stdio.Eprintln("deepmode run: " + failure.Message)
			return 1, nil
		case sys.IoError:
			return 0, sys.IoError{Kind: failure.Kind, Path: failure.Path}
		default:
			panic("unreachable")
		}
	}
	if !opts.DryRun {
		v, err := liveCLI(h, opts, plan, repo)
		if err != nil {
			switch failure := err.(type) {
			case DbError:
				h.Stdio.Eprintln("deepmode run: " + failure.Message)
				return 1, nil
			case sys.IoError:
				return 0, sys.IoError{Kind: failure.Kind, Path: failure.Path}
			default:
				panic("unreachable")
			}
		}
		return v, nil
	}
	var text string
	if opts.AsJSON {
		raw := jsonx.Encode(plan)
		v2, err := jsonx.Pretty(raw)
		if err != nil {
			v2 = raw
		}
		text = v2
	} else {
		text = dryText(plan)
	}
	if err := h.Stdio.Write([]byte(text + "\n")); err != nil {
		return 0, err
	}
	return 0, nil
}

func dryExplicitRoute(args []string) bool {
	explicit := false
	for _, arg := range args {
		if arg == "--" {
			break
		}
		if arg == "--route" || arg == "--no-route" {
			explicit = true
		}
	}
	return explicit
}
