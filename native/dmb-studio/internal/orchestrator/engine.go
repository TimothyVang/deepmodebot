package orchestrator

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"deepmodebot/dmb-studio/internal/config"
	"deepmodebot/dmb-studio/internal/guard"
	"deepmodebot/dmb-studio/internal/harness"
	"deepmodebot/dmb-studio/internal/sandbox"
	"deepmodebot/dmb-studio/internal/store"
	"github.com/google/uuid"
)

// ThreadEvent is broadcast over SSE to Studio UI and LangGraph SDK stream clients.
type ThreadEvent struct {
	Event     string `json:"event"` // "metadata" | "values" | "updates" | "tool" | "gate" | "end" | "error"
	ThreadID  string `json:"thread_id"`
	RunID     string `json:"run_id"`
	Data      any    `json:"data"`
	Timestamp string `json:"timestamp"`
}

// RunInput configures a new run on a thread.
type RunInput struct {
	Prompt         string   `json:"prompt"`
	Harness        string   `json:"harness,omitempty"`
	Model          string   `json:"model,omitempty"`
	SandboxTier    string   `json:"sandbox_tier,omitempty"`
	ForceCodeGates bool     `json:"force_code_gates,omitempty"`
	ExtraArgs      []string `json:"extra_args,omitempty"`
}

// Engine coordinates durable threads, streaming runs, DeepmodeGuard retries, failover, and time-travel forks.
type Engine struct {
	Cfg      *config.RuntimeConfig
	Store    *store.Store
	Harness  *harness.Manager
	Guard    *guard.Engine
	Sandbox  *sandbox.Manager

	mu      sync.Mutex
	cancels map[string]context.CancelFunc
	subs    map[string]map[chan ThreadEvent]struct{}
}

func NewEngine(cfg *config.RuntimeConfig, st *store.Store, hm *harness.Manager, ge *guard.Engine, sm *sandbox.Manager) *Engine {
	return &Engine{
		Cfg:     cfg,
		Store:   st,
		Harness: hm,
		Guard:   ge,
		Sandbox: sm,
		cancels: make(map[string]context.CancelFunc),
		subs:    make(map[string]map[chan ThreadEvent]struct{}),
	}
}

func (e *Engine) Subscribe(threadID string) (chan ThreadEvent, func()) {
	ch := make(chan ThreadEvent, 64)
	e.mu.Lock()
	if e.subs[threadID] == nil {
		e.subs[threadID] = make(map[chan ThreadEvent]struct{})
	}
	e.subs[threadID][ch] = struct{}{}
	e.mu.Unlock()
	return ch, func() {
		e.mu.Lock()
		if set := e.subs[threadID]; set != nil {
			delete(set, ch)
			if len(set) == 0 {
				delete(e.subs, threadID)
			}
		}
		e.mu.Unlock()
	}
}

func (e *Engine) emit(ev ThreadEvent) {
	ev.Timestamp = store.NowISO()
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, key := range []string{ev.ThreadID, "*"} {
		for ch := range e.subs[key] {
			select {
			case ch <- ev:
			default:
			}
		}
	}
}

func (e *Engine) CancelRun(runID string) bool {
	e.mu.Lock()
	cancel, ok := e.cancels[runID]
	e.mu.Unlock()
	if ok && cancel != nil {
		cancel()
	}
	return ok
}

// CreateThread provisions a durable thread (and optional worktree sandbox).
func (e *Engine) CreateThread(ctx context.Context, assistantID, harnessID, model, repoRoot, sandboxTier string, metadata json.RawMessage) (*store.ThreadRecord, error) {
	if assistantID == "" {
		assistantID = "deepmode-worker"
	}
	if harnessID == "" {
		harnessID = e.Cfg.DefaultHarness
	}
	if repoRoot == "" {
		repoRoot = e.Cfg.RepoRoot
	}
	if sandboxTier == "" {
		sandboxTier = e.Cfg.DefaultSandbox
	}
	tid := uuid.NewString()
	wtPath := repoRoot
	baseCommit := ""
	if sandboxTier != "none" && repoRoot != "" {
		if sb, err := e.Sandbox.Create(ctx, "th-"+tid[:8], sandboxTier, repoRoot, tid, nil); err == nil {
			wtPath = sb.RootPath
			baseCommit = sb.BaseCommit
		}
	}
	t := &store.ThreadRecord{
		ThreadID:     tid,
		AssistantID:  assistantID,
		Status:       "idle",
		Harness:      harnessID,
		Model:        model,
		RepoRoot:     repoRoot,
		WorktreePath: wtPath,
		BaseCommit:   baseCommit,
		Metadata:     metadata,
		Values:       json.RawMessage(`{"messages":[]}`),
	}
	if err := e.Store.CreateThread(ctx, t); err != nil {
		return nil, err
	}
	return t, nil
}

// ForkThread creates a new durable thread branched from an existing thread (or a specific checkpoint).
func (e *Engine) ForkThread(ctx context.Context, sourceThreadID, checkpointID, newHarness, newModel string) (*store.ThreadRecord, error) {
	src, err := e.Store.GetThread(ctx, sourceThreadID)
	if err != nil || src == nil {
		return nil, fmt.Errorf("source thread %q not found", sourceThreadID)
	}
	values := src.Values
	if checkpointID != "" {
		cps, _ := e.Store.ListCheckpoints(ctx, sourceThreadID)
		for _, cp := range cps {
			if cp.CheckpointID == checkpointID {
				values = cp.Values
				break
			}
		}
	}
	h := newHarness
	if h == "" {
		h = src.Harness
	}
	m := newModel
	if m == "" {
		m = src.Model
	}
	metaBytes, _ := json.Marshal(map[string]any{
		"forked_from_thread":     sourceThreadID,
		"forked_from_checkpoint": checkpointID,
	})
	child, err := e.CreateThread(ctx, src.AssistantID, h, m, src.RepoRoot, e.Cfg.DefaultSandbox, metaBytes)
	if err != nil {
		return nil, err
	}
	child.Values = values
	_ = e.Store.UpdateThread(ctx, child)
	return child, nil
}

// ExecuteRun runs a durable guarded turn synchronously (call in a goroutine for async/SSE streaming).
func (e *Engine) ExecuteRun(ctx context.Context, threadID string, input RunInput) (*store.RunRecord, error) {
	t, err := e.Store.GetThread(ctx, threadID)
	if err != nil || t == nil {
		return nil, fmt.Errorf("thread %q not found", threadID)
	}
	runID := uuid.NewString()
	runCtx, cancel := context.WithCancel(ctx)
	e.mu.Lock()
	e.cancels[runID] = cancel
	e.mu.Unlock()
	defer func() {
		cancel()
		e.mu.Lock()
		delete(e.cancels, runID)
		e.mu.Unlock()
	}()

	harnessID := input.Harness
	if harnessID == "" {
		harnessID = t.Harness
	}
	resolvedHarness, err := e.Harness.SelectHarness(runCtx, harnessID)
	if err != nil {
		return nil, err
	}
	model := input.Model
	if model == "" {
		model = t.Model
	}

	t.Status = "busy"
	t.Harness = resolvedHarness
	if model != "" {
		t.Model = model
	}
	_ = e.Store.UpdateThread(runCtx, t)

	inJSON, _ := json.Marshal(map[string]any{"prompt": input.Prompt, "harness": resolvedHarness, "model": model})
	rootRun := &store.RunRecord{
		ID:          runID,
		TraceID:     runID,
		ThreadID:    threadID,
		SessionName: "deepmode-studio",
		Name:        fmt.Sprintf("%s:%s", t.AssistantID, resolvedHarness),
		RunType:     "chain",
		Status:      "running",
		Harness:     resolvedHarness,
		Model:       model,
		StartTime:   store.NowISO(),
		Inputs:      inJSON,
		Tags:        []string{"deepmode", resolvedHarness},
	}
	_ = e.Store.UpsertRun(runCtx, rootRun)
	e.emit(ThreadEvent{Event: "metadata", ThreadID: threadID, RunID: runID, Data: map[string]any{"run_id": runID, "harness": resolvedHarness, "model": model}})

	var (
		prompt            = input.Prompt
		priorFingerprints []string
		priorRejections   int
		finalAnswer       string
		allEvents         []harness.StreamEvent
		maxAttempts       = e.Cfg.MaxIterations
	)
	if maxAttempts <= 0 {
		maxAttempts = 6
	}

	for attempt := 1; attempt <= maxAttempts; attempt++ {
		turnID := uuid.NewString()
		turnStart := store.NowISO()
		res, runErr := e.Harness.Run(runCtx, harness.RunRequest{
			Harness:         resolvedHarness,
			Model:           model,
			Prompt:          prompt,
			WorkDir:         t.WorktreePath,
			NativeSessionID: t.NativeSessionID,
			ExtraArgs:       input.ExtraArgs,
			ToolFence:       e.Guard.ToolFence(t.WorktreePath, nil),
			OnEvent: func(ev harness.StreamEvent) {
				e.emit(ThreadEvent{Event: "updates", ThreadID: threadID, RunID: runID, Data: ev})
				if ev.Kind == "tool_call" {
					tIn, _ := json.Marshal(map[string]any{"tool": ev.ToolName, "command": ev.Command, "file_path": ev.FilePath})
					_ = e.Store.UpsertRun(runCtx, &store.RunRecord{
						ID:          uuid.NewString(),
						TraceID:     runID,
						ParentRunID: turnID,
						ThreadID:    threadID,
						SessionName: "deepmode-studio",
						Name:        "tool:" + ev.ToolName,
						RunType:     "tool",
						Status:      "success",
						Harness:     resolvedHarness,
						StartTime:   ev.Timestamp.Format(time.RFC3339Nano),
						EndTime:     store.NowISO(),
						Inputs:      tIn,
					})
				}
			},
		})
		if res != nil {
			allEvents = append(allEvents, res.Events...)
			rootRun.PromptTokens += res.PromptTokens
			rootRun.CompletionTokens += res.CompletionTokens
			rootRun.TotalTokens += res.TotalTokens
			if res.Provider != "" {
				rootRun.Provider = res.Provider
			}
			if res.Model != "" {
				rootRun.Model = res.Model
			}
			if res.NativeSessionID != "" {
				t.NativeSessionID = res.NativeSessionID
			}
		}

		// Record child LLM/turn span
		turnOut, _ := json.Marshal(map[string]any{"attempt": attempt, "text": safeText(res)})
		turnStatus := "success"
		turnErrStr := ""
		if runErr != nil || (res != nil && res.ExitCode != 0) {
			turnStatus = "error"
			if runErr != nil {
				turnErrStr = runErr.Error()
			} else {
				turnErrStr = fmt.Sprintf("harness exited %d (%s)", res.ExitCode, res.FailureKind)
			}
		}
		_ = e.Store.UpsertRun(runCtx, &store.RunRecord{
			ID:               turnID,
			TraceID:          runID,
			ParentRunID:      runID,
			ThreadID:         threadID,
			SessionName:      "deepmode-studio",
			Name:             fmt.Sprintf("turn-%d (%s)", attempt, resolvedHarness),
			RunType:          "llm",
			Status:           turnStatus,
			Harness:          resolvedHarness,
			Provider:         rootRun.Provider,
			Model:            rootRun.Model,
			StartTime:        turnStart,
			EndTime:          store.NowISO(),
			PromptTokens:     safeTokens(res, true),
			CompletionTokens: safeTokens(res, false),
			TotalTokens:      safeTokens(res, true) + safeTokens(res, false),
			Inputs:           inJSON,
			Outputs:          turnOut,
			Error:            turnErrStr,
		})

		// Quota failover across allowed harnesses
		if res != nil && (res.FailureKind == "quota" || res.FailureKind == "rate_limit") {
			_ = e.Store.RecordQuotaEvent(runCtx, store.QuotaEvent{
				Harness:        resolvedHarness,
				Provider:       res.Provider,
				Model:          res.Model,
				Kind:           res.FailureKind,
				BlockedUntilMs: time.Now().Add(5 * time.Minute).UnixMilli(),
				Detail:         safeText(res),
			})
			if next := e.nextAllowedHarness(runCtx, resolvedHarness); next != "" {
				resolvedHarness = next
				t.NativeSessionID = "" // portable handoff to new harness
				prompt = fmt.Sprintf("[Portable Handoff from previous harness after %s]\nOriginal task: %s\nContinue from the current workspace state.", res.FailureKind, input.Prompt)
				continue
			}
		}
		if runErr != nil {
			rootRun.Status = "error"
			rootRun.Error = runErr.Error()
			rootRun.EndTime = store.NowISO()
			_ = e.Store.UpsertRun(runCtx, rootRun)
			t.Status = "error"
			_ = e.Store.UpdateThread(runCtx, t)
			e.emit(ThreadEvent{Event: "error", ThreadID: threadID, RunID: runID, Data: map[string]any{"error": runErr.Error()}})
			return rootRun, runErr
		}

		finalAnswer = safeText(res)
		decision := e.Guard.Evaluate(runCtx, t.WorktreePath, t.BaseCommit, finalAnswer, allEvents, priorFingerprints, priorRejections, input.ForceCodeGates)
		for _, gr := range decision.Results {
			_ = e.Store.RecordGateVerdict(runCtx, &store.GateVerdictRecord{
				RunID:       runID,
				ThreadID:    threadID,
				Attempt:     attempt,
				GateName:    gr.Name,
				OK:          gr.OK,
				ExitCode:    gr.ExitCode,
				Fingerprint: decision.Fingerprint,
				Problems:    gr.Problems,
				Output:      gr.Output,
			})
		}
		e.emit(ThreadEvent{Event: "gate", ThreadID: threadID, RunID: runID, Data: decision})

		if decision.Action == "allow" {
			break
		}
		if decision.Action == "stop" {
			if e.Guard.RevertOnFail {
				_ = e.Guard.RevertWorkspace(runCtx, t.WorktreePath, t.BaseCommit)
			}
			finalAnswer = decision.Message
			rootRun.Error = decision.Message
			rootRun.Status = "error"
			break
		}
		// Retry loop: inject gate violations back into the harness
		priorRejections++
		priorFingerprints = append(priorFingerprints, decision.Fingerprint)
		prompt = decision.Message
	}

	// Update thread messages + save git checkpoint for time-travel forking
	newValues := appendThreadMessages(t.Values, input.Prompt, finalAnswer)
	t.Values = newValues
	if rootRun.Status != "error" {
		rootRun.Status = "success"
		t.Status = "idle"
	} else {
		t.Status = "error"
	}
	rootRun.EndTime = store.NowISO()
	outJSON, _ := json.Marshal(map[string]any{"answer": finalAnswer, "messages": json.RawMessage(newValues)})
	rootRun.Outputs = outJSON
	_ = e.Store.UpsertRun(runCtx, rootRun)
	_ = e.Store.UpdateThread(runCtx, t)

	gitCommit := e.Sandbox.CheckpointCommit(runCtx, t.WorktreePath, fmt.Sprintf("deepmode-studio checkpoint %s", runID[:8]))
	cps, _ := e.Store.ListCheckpoints(runCtx, threadID)
	parentCP := ""
	if len(cps) > 0 {
		parentCP = cps[0].CheckpointID
	}
	_ = e.Store.SaveCheckpoint(runCtx, &store.CheckpointRecord{
		ThreadID:           threadID,
		ParentCheckpointID: parentCP,
		TurnIndex:          len(cps) + 1,
		GitCommit:          gitCommit,
		Harness:            resolvedHarness,
		Model:              rootRun.Model,
		Values:             newValues,
		Metadata:           json.RawMessage(fmt.Sprintf(`{"run_id":%q}`, runID)),
	})

	e.emit(ThreadEvent{Event: "values", ThreadID: threadID, RunID: runID, Data: json.RawMessage(newValues)})
	e.emit(ThreadEvent{Event: "end", ThreadID: threadID, RunID: runID, Data: map[string]any{"status": rootRun.Status, "run_id": runID}})
	return rootRun, nil
}

func (e *Engine) nextAllowedHarness(ctx context.Context, current string) string {
	detected := e.Harness.DetectAll(ctx)
	avail := map[string]bool{}
	for _, d := range detected {
		if d.Installed && d.Allowed && d.ID != current {
			avail[d.ID] = true
		}
	}
	for _, pref := range e.Cfg.HarnessPriority {
		if avail[pref] {
			return pref
		}
	}
	return ""
}

func appendThreadMessages(raw json.RawMessage, userPrompt, assistantText string) json.RawMessage {
	var state struct {
		Messages []map[string]any `json:"messages"`
	}
	_ = json.Unmarshal(raw, &state)
	state.Messages = append(state.Messages,
		map[string]any{"type": "human", "role": "user", "content": userPrompt},
		map[string]any{"type": "ai", "role": "assistant", "content": assistantText},
	)
	b, _ := json.Marshal(state)
	return b
}

func safeText(r *harness.RunResult) string {
	if r == nil {
		return ""
	}
	return r.FinalText
}

func safeTokens(r *harness.RunResult, in bool) int64 {
	if r == nil {
		return 0
	}
	if in {
		return r.PromptTokens
	}
	return r.CompletionTokens
}
