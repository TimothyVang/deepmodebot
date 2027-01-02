package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func runPrompt(prompt string, route *RunRoute) string {
	if route != nil {
		prefixValue := rt.Trim(route.PromptPrefix)
		if !(prefixValue == "") {
			return prefixValue + "\n\n" + prompt
		}
	}
	return prompt
}

func rootRecord(h *Host, tValue LiveThread, id, prompt string) LiveRun {
	harness := tValue.Harness
	model := tValue.Model
	inputs := "{\"harness\":" + jsonx.Encode(harness) + ",\"model\":" + jsonx.Encode(model) + ",\"prompt\":" + jsonx.Encode(prompt) + "}"
	tags := []string{"deepmode", harness}
	return LiveRun{
		ID:      id,
		Trace:   id,
		Thread:  tValue.ID,
		Name:    tValue.Assistant + ":" + harness,
		Harness: harness,
		Model:   model,
		Start:   liveStamp(h),
		Inputs:  inputs,
		Tags:    jsonx.Encode(tags),
		Kind:    "chain",
		Status:  "running",
		Outputs: "{}",
	}
}

func saveTurn(h *Host, db int, r LiveRun, child ChildResult, attempt int32, start, errorValue string) error {
	id, err := liveID(db)
	if err != nil {
		return err
	}
	outputs := "{\"attempt\":" + strconv.Itoa(int(attempt)) + ",\"text\":" + jsonx.Encode(child.FinalText) + "}"
	for _, event := range child.Events {
		if event.Kind != "tool_call" {
			continue
		}
		inputs := "{\"command\":" + jsonx.Encode(event.Command) + ",\"file_path\":" + jsonx.Encode(event.FilePath) + ",\"tool\":" + jsonx.Encode(event.ToolName) + "}"
		v, err := liveID(db)
		if err != nil {
			return err
		}
		if err := insertLiveRun(db, LiveRun{
			ID:      v,
			Trace:   r.ID,
			Parent:  id,
			Thread:  r.Thread,
			Name:    "tool:" + event.ToolName,
			Kind:    "tool",
			Status:  "success",
			Harness: child.Harness,
			Start:   event.Timestamp,
			End:     liveStamp(h),
			Inputs:  inputs,
			Outputs: "{}",
			Tags:    "[]",
		}); err != nil {
			return err
		}
	}
	v2 := "turn-" + strconv.Itoa(int(attempt)) + " (" + child.Harness + ")"
	var v string
	if errorValue == "" {
		v = "success"
	} else {
		v = "error"
	}
	if err := insertLiveRun(db, LiveRun{
		ID:           id,
		Trace:        r.ID,
		Parent:       r.ID,
		Thread:       r.Thread,
		Name:         v2,
		Kind:         "llm",
		Status:       v,
		Harness:      child.Harness,
		Provider:     r.Provider,
		Model:        r.Model,
		Start:        start,
		End:          liveStamp(h),
		Latency:      child.DurationMs,
		InputTokens:  child.PromptTokens,
		OutputTokens: child.CompletionTokens,
		Tokens:       child.PromptTokens + child.CompletionTokens,
		Inputs:       r.Inputs,
		Outputs:      outputs,
		Error:        errorValue,
		Tags:         "[]",
	}); err != nil {
		return err
	}
	return nil
}

func handoff(h *Host, db int, cfg StudioConfig, tried []string, child ChildResult) (*string, error) {
	if err := executeBound(db, "INSERT INTO quota_events(harness,provider,model,kind,blocked_until_ms,detail,created_at) VALUES (?1,?2,?3,?4,?5,?6,?7)", []Param{ParamText{child.Harness}, ParamText{child.Provider}, ParamText{child.Model}, ParamText{child.FailureKind}, ParamInteger{h.Clock.Wall().Ns/1000000 + 300000}, ParamText{child.FinalText}, ParamText{liveStamp(h)}}); err != nil {
		return nil, err
	}
	detected := detectHarnesses(h, cfg)
	for _, pref := range cfg.HarnessPriority {
		if slices.Contains(tried, pref) {
			continue
		}
		for _, hValue := range detected {
			if hValue.ID == pref && hValue.Allowed && hValue.Installed {
				return new(pref), nil
			}
		}
	}
	return nil, nil
}

type Outcome struct {
	Answer   string
	Error    string
	Harness  string
	Verified bool
}

func attempts(h *Host, db int, tValue *LiveThread, r *LiveRun, plan DryRun, cfg StudioConfig, task string, opts RunCliOpts, deadline int, sse, foreground bool) (Outcome, error) {
	{
		h := h.Clone()
		h.Signals = sys.LiveSignals()
		var watches []*sys.Watcher
		defer func() {
			rt.Each(watches, func(watch *sys.Watcher) { studioSignalClose(h, watch) })
		}()
		if foreground {
			watch, err := studioSignals(h)
			if err != nil {
				failure := err.(sys.IoError)
				return Outcome{}, DbError{Message: "signal watcher: " + gateMapError(failure.Kind)}
			}
			watches = append(watches, watch)
		}
		v, err := watchedAttempts(h, db, tValue, r, plan, cfg, task, opts, deadline, sse, watches)
		if err != nil {
			return Outcome{}, err
		}
		return v, nil
	}
}

func liveHandoff(h *Host, db int, cfg StudioConfig, tried *[]string, child ChildResult, harness *string, tValue *LiveThread, prompt *string, task string) (bool, error) {
	if child.FailureKind == "quota" || child.FailureKind == "rate_limit" {
		v, err := handoff(h, db, cfg, *tried, child)
		if err != nil {
			return false, err
		}
		if v != nil {
			*tried = append(*tried, *v)
			*harness = *v
			tValue.Session = ""
			*prompt = "[Portable Handoff from previous harness after " + child.FailureKind + "]\nOriginal task: " + task + "\nContinue from the current workspace state."
			return true, nil
		}
	}
	return false, nil
}

func liveChild(h *Host, req ChildRequest, cfg StudioConfig, watches []*sys.Watcher) (ChildResult, string) {
	harness := req.Harness
	errorValue := ""
	child, err := func() (ChildResult, error) {
		if harness == "direct" {
			v, err := directRun(h, req, cfg, watches)
			if err != nil {
				return ChildResult{}, err
			}
			return v, nil
		}
		v, err := runWatchedChild(h, req, watches)
		if err != nil {
			return ChildResult{}, err
		}
		return v, nil
	}()
	if err != nil {
		switch failure := err.(type) {
		case DbError:
			errorValue = failure.Message
			child = ChildResult{Harness: harness, ExitCode: 1}
		}
	}
	if child.ExitCode != 0 && errorValue == "" {
		errorValue = "harness exited " + strconv.Itoa(int(child.ExitCode)) + " (" + child.FailureKind + ")"
	}
	return child, errorValue
}

func liveAccumulate(events *[]StreamEvent, r *LiveRun, tValue *LiveThread, child ChildResult) {
	for _, event := range child.Events {
		*events = append(*events, event)
	}
	r.InputTokens += child.PromptTokens
	r.OutputTokens += child.CompletionTokens
	r.Tokens += child.TotalTokens
	if !(child.Provider == "") {
		r.Provider = child.Provider
	}
	if !(child.Model == "") {
		r.Model = child.Model
	}
	if !(child.NativeSessionID == "") {
		tValue.Session = child.NativeSessionID
	}
}

func watchedAttempts(h *Host, db int, tValue *LiveThread, r *LiveRun, plan DryRun, cfg StudioConfig, task string, opts RunCliOpts, deadline int, sse bool, watches []*sys.Watcher) (Outcome, error) {
	prompt := task
	harness := r.Harness
	model := r.Model
	tried := []string{harness}
	var events []StreamEvent
	var prior []string
	var maxValue int32
	if plan.MaxAttempts > 0 {
		maxValue = plan.MaxAttempts
	} else {
		maxValue = 6
	}
	var attempt int32
	for attempt < maxValue {
		attempt++
		left := leftNs(h, deadline) / 1000000
		if left == 0 {
			return Outcome{}, DbError{Message: "run timed out"}
		}
		if err := runInterrupted(h, watches, r.ID); err != nil {
			return Outcome{}, err
		}
		v, err := activeRuns(db, tValue.ID)
		if err != nil {
			return Outcome{}, err
		}
		if !slices.Contains(v, r.ID) {
			return Outcome{}, DbError{Message: "run cancelled"}
		}
		var effort string
		if plan.Route != nil {
			effort = plan.Route.ReasoningEffort
		} else {
			effort = ""
		}
		req := ChildRequest{
			Harness:         harness,
			Prompt:          prompt,
			WorkDir:         tValue.Dir,
			Model:           model,
			DB:              db,
			Thread:          tValue.ID,
			RunID:           r.ID,
			Stream:          plan.Stream,
			Sse:             sse,
			NativeSessionID: tValue.Session,
			TimeoutMs:       left,
			ExtraArgs:       reasoningArgs(h, harness, opts.ExtraArgs, effort),
		}
		start := liveStamp(h)
		child, errorValue := liveChild(h, req, cfg, watches)
		if err := runInterrupted(h, watches, r.ID); err != nil {
			return Outcome{}, err
		}
		v2, err := activeRuns(db, tValue.ID)
		if err != nil {
			return Outcome{}, err
		}
		if !slices.Contains(v2, r.ID) {
			return Outcome{}, DbError{Message: "run cancelled"}
		}
		liveAccumulate(&events, r, tValue, child)
		if err := saveTurn(h, db, *r, child, attempt, start, errorValue); err != nil {
			return Outcome{}, err
		}
		v3, err := liveHandoff(h, db, cfg, &tried, child, &harness, tValue, &prompt, task)
		if err != nil {
			return Outcome{}, err
		}
		if v3 {
			continue
		}
		if !(errorValue == "") {
			return Outcome{}, DbError{Message: errorValue}
		}
		decision := liveDecision(h, *tValue, child.FinalText, events, opts.ForceGates, prior, cfg, deadline)
		if err := runInterrupted(h, watches, r.ID); err != nil {
			return Outcome{}, err
		}
		if err := saveVerdicts(h, db, *r, attempt, decision); err != nil {
			return Outcome{}, err
		}
		if sse {
			httpEvent(h, "gate", httpGateData(decision))
		} else if plan.Stream {
			showGate(h, attempt, decision)
		}
		if decision.Action == "allow" {
			return Outcome{Harness: harness, Answer: child.FinalText, Verified: true}, nil
		}
		if decision.Action == "stop" {
			return Outcome{Harness: harness, Answer: decision.Message, Error: decision.Message}, nil
		}
		prior = append(prior, decision.Fingerprint)
		prompt = decision.Message
	}
	errorValue := "max_iterations (" + strconv.Itoa(int(maxValue)) + ") exhausted before verification gates passed"
	return Outcome{Harness: harness, Answer: errorValue, Error: errorValue}, nil
}

func liveReady(h *Host, tValue LiveThread, plan DryRun) (string, error) {
	if plan.HarnessError != nil {
		return "", DbError{Message: *plan.HarnessError}
	}
	if plan.SelectedHarness == nil {
		return "", DbError{Message: "no harness selected"}
	}
	harness := *plan.SelectedHarness
	ok := tValue.Dir == ""
	if !ok {
		v, _ := h.Fs.Exists(tValue.Dir)
		ok = !v
	}
	if ok {
		return "", DbError{Message: "thread workspace is unavailable"}
	}
	for _, key := range []string{"GIT_DIR", "GIT_WORK_TREE", "GIT_COMMON_DIR", "GIT_INDEX_FILE"} {
		if h.Env.Var(key) != nil {
			return "", DbError{Message: "cannot checkpoint while " + key + " is set"}
		}
	}
	return harness, nil
}

func liveCheckpoint(h *Host, db int, tValue LiveThread, r *LiveRun, id string, deadline int, harness string, stream bool) (*string, error) {
	v, err := activeRuns(db, tValue.ID)
	if err != nil {
		return nil, err
	}
	if !slices.Contains(v, id) {
		return nil, DbError{Message: "run cancelled"}
	}
	hash, err := checkpointGit(h, tValue.Dir, id, deadline)
	if err != nil {
		failure := err.(DbError)
		r.Error = failure.Message
		r.Status = "error"
		if err := finishLive(db, tValue, *r, "error", nil, harness); err != nil {
			return nil, err
		}
		if stream {
			h.Stdio.Eprintln("[error] " + truncateChars(failure.Message, 220))
		}
		return nil, DbError{Message: failure.Message}
	}
	return new(hash), nil
}

func executeLive(h *Host, db int, t0 LiveThread, id string, opts RunCliOpts, plan DryRun, cfg StudioConfig, sse, foreground bool) (LiveResult, error) {
	tValue := t0
	harness, err := liveReady(h, tValue, plan)
	if err != nil {
		return LiveResult{}, err
	}
	var model string
	if opts.Model == "" {
		model = tValue.Model
	} else {
		model = opts.Model
	}
	task := runPrompt(opts.Prompt, plan.Route)
	tValue.Harness = harness
	tValue.Model = model
	r := rootRecord(h, tValue, id, task)
	start := h.Clock.Now()
	deadline := start + 1200000000000
	if err := claimThread(db, tValue, r); err != nil {
		return LiveResult{}, err
	}
	if sse {
		httpEvent(h, "metadata", "{\"harness\":"+jsonx.Encode(harness)+",\"model\":"+jsonx.Encode(model)+",\"run_id\":"+jsonx.Encode(id)+"}")
	} else if plan.Stream {
		var note string
		if model == "" {
			note = ""
		} else {
			note = " model=" + model
		}
		h.Stdio.Eprintln("[deepmode] run=" + firstChars(id, 8) + " thread=" + firstChars(tValue.ID, 8) + " harness=" + harness + note)
	}
	outcome, err := attempts(h, db, &tValue, &r, plan, cfg, task, opts, deadline, sse, foreground)
	if err != nil {
		failure := err.(DbError)
		r.Error = failure.Message
		r.Status = "error"
		r.End = liveStamp(h)
		r.Latency = int64((h.Clock.Now() - start) / 1000000)
		if err := finishLive(db, tValue, r, "idle", nil, harness); err != nil {
			return LiveResult{}, err
		}
		if plan.Stream && !sse {
			h.Stdio.Eprintln("[error] " + truncateChars(failure.Message, 220))
		}
		return LiveResult{}, DbError{Message: failure.Message}
	}
	tValue.Values = liveValues(tValue.Values, task, outcome.Answer)
	if outcome.Verified {
		r.Status = "success"
	} else {
		r.Status = "error"
	}
	r.Error = outcome.Error
	r.Outputs = "{\"answer\":" + jsonx.Encode(outcome.Answer) + ",\"messages\":" + tValue.Values + "}"
	r.End = liveStamp(h)
	r.Latency = int64((h.Clock.Now() - start) / 1000000)
	var commit *string
	if outcome.Verified {
		v, err := liveCheckpoint(h, db, tValue, &r, id, deadline, harness, plan.Stream && !sse)
		if err != nil {
			return LiveResult{}, err
		}
		commit = v
	}
	var v2 string
	if outcome.Verified {
		v2 = "idle"
	} else {
		v2 = "error"
	}
	if err := finishLive(db, tValue, r, v2, commit, outcome.Harness); err != nil {
		failure := err.(DbError)
		// A failed checkpoint insert rolls back the terminal transition.
		// Record the failure without the checkpoint if we still own the run.
		if outcome.Verified {
			v3, err := activeRuns(db, tValue.ID)
			if err != nil {
				return LiveResult{}, err
			}
			if slices.Contains(v3, id) {
				r.Error = "save checkpoint: " + failure.Message
				r.Status = "error"
				if err := finishLive(db, tValue, r, "error", nil, harness); err != nil {
					return LiveResult{}, err
				}
			}
		}
		return LiveResult{}, DbError{Message: failure.Message}
	}
	if sse {
		httpEvent(h, "values", tValue.Values)
		httpEvent(h, "end", "{\"run_id\":"+jsonx.Encode(id)+",\"status\":"+jsonx.Encode(r.Status)+"}")
	} else if plan.Stream {
		h.Stdio.Eprintln("[done] status=" + r.Status + " run=" + firstChars(id, 8) + " thread=" + firstChars(tValue.ID, 8))
	}
	v3, err := runVerdicts(db, r)
	if err != nil {
		return LiveResult{}, err
	}
	return LiveResult{
		Answer:       outcome.Answer,
		Error:        r.Error,
		GateVerdicts: v3,
		Harness:      harness,
		Model:        r.Model,
		Provider:     r.Provider,
		Route:        rt.Clone(plan.Route),
		RunID:        id,
		Status:       r.Status,
		ThreadID:     tValue.ID,
		TotalTokens:  r.Tokens,
		WorktreePath: tValue.Dir,
	}, nil
}

func liveCLI(h *Host, opts RunCliOpts, plan DryRun, repo string) (byte, error) {
	cfg := studioConfig(h, repo)
	db, err := openStudioDB(h, cfg.DBPath)
	if err != nil {
		return 0, err
	}
	defer func() {
		SqliteClose(db)
	}()
	if plan.Route != nil && plan.Route.WorkspaceIntelligence != nil {
		h.Stdio.Eprintln("Pre-edit predicted risk: " + strconv.Itoa(plan.Route.WorkspaceIntelligence.RiskScore) + "/100; reasoning effort: " + plan.Route.ReasoningEffort)
		if !(plan.Route.WorkspaceIntelligence.Context == "") {
			h.Stdio.Eprintln(plan.Route.WorkspaceIntelligence.Context[:len(plan.Route.WorkspaceIntelligence.Context)-1])
		}
	}
	tValue, err := liveThread(h, db, plan, opts, repo)
	if err != nil {
		return 0, err
	}
	id, err := liveID(db)
	if err != nil {
		return 0, err
	}
	if plan.Stream && plan.Route != nil && (!(len(plan.Route.Skills) == 0) || !(len(plan.Route.Signals) == 0)) {
		h.Stdio.Eprintln("[route] skills=[" + strings.Join(plan.Route.Skills, ", ") + "] signals=[" + strings.Join(plan.Route.Signals, ", ") + "]")
	}
	result, err := executeLive(h, db, tValue, id, opts, plan, cfg, false, true)
	if err != nil {
		failure := err.(DbError)
		v, err := emitError(h, tValue.ID, id, failure.Message, plan.Route, opts.AsJSON)
		if err != nil {
			return 0, err
		}
		return v, nil
	}
	v, err := emitResult(h, result, opts.AsJSON)
	if err != nil {
		return 0, err
	}
	return v, nil
}
