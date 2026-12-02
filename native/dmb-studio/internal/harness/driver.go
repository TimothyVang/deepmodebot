package harness

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"

	"deepmodebot/dmb-studio/internal/config"
	"deepmodebot/dmb-studio/internal/mcpclient"
	"deepmodebot/dmb-studio/internal/providers"
)

// BillingAPIKeyVars are stripped when running subscription CLIs so OAuth tokens are used instead of metered API keys.
var BillingAPIKeyVars = map[string]bool{
	"ANTHROPIC_API_KEY":       true,
	"ANTHROPIC_AUTH_TOKEN":    true,
	"OPENAI_API_KEY":          true,
	"CODEX_API_KEY":           true,
	"GEMINI_API_KEY":          true,
	"GOOGLE_API_KEY":          true,
	"CLAUDE_CODE_USE_BEDROCK": true,
	"CLAUDE_CODE_USE_VERTEX":  true,
	"CLAUDE_CODE_USE_FOUNDRY": true,
}

var (
	quotaRe = regexp.MustCompile(`(?i)usage limit|weekly limit|five[- ]hour limit|5[- ]hour limit|session limit|insufficient_quota|quota exceeded|credit balance`)
	rateRe  = regexp.MustCompile(`(?i)\b429\b|rate[- ]limit|too many requests|overloaded_error|retry[- ]after`)
)

// HarnessInfo describes an installed / configured CLI or direct harness.
type HarnessInfo struct {
	ID         string `json:"id"`
	Label      string `json:"label"`
	Binary     string `json:"binary,omitempty"`
	Installed  bool   `json:"installed"`
	Allowed    bool   `json:"allowed"`
	Mode       string `json:"mode"` // "subscription-cli" | "provider-gateway"
	SupportsFS bool   `json:"supports_fs"`
}

// StreamEvent is a normalized event emitted during a harness turn.
type StreamEvent struct {
	Kind      string          `json:"kind"` // "text" | "tool_call" | "tool_result" | "thinking" | "session" | "usage" | "error"
	Text      string          `json:"text,omitempty"`
	ToolName  string          `json:"tool_name,omitempty"`
	ToolInput json.RawMessage `json:"tool_input,omitempty"`
	Command   string          `json:"command,omitempty"`
	FilePath  string          `json:"file_path,omitempty"`
	ExitCode  *int            `json:"exit_code,omitempty"`
	SessionID string          `json:"session_id,omitempty"`
	TokensIn  int64           `json:"tokens_in,omitempty"`
	TokensOut int64           `json:"tokens_out,omitempty"`
	Raw       string          `json:"raw,omitempty"`
	Timestamp time.Time       `json:"timestamp"`
}

// RunRequest specifies one turn executed on a harness.
type RunRequest struct {
	Harness         string
	Model           string
	Prompt          string
	SystemPrompt    string
	WorkDir         string
	NativeSessionID string
	ExtraArgs       []string
	Timeout         time.Duration
	MaxAgentSteps   int
	ToolFence       providers.ToolFenceFunc
	OnEvent         func(StreamEvent)
}

// RunResult is the aggregated outcome of one harness turn.
type RunResult struct {
	Harness          string        `json:"harness"`
	Provider         string        `json:"provider,omitempty"`
	Model            string        `json:"model,omitempty"`
	FinalText        string        `json:"final_text"`
	NativeSessionID  string        `json:"native_session_id,omitempty"`
	ExitCode         int           `json:"exit_code"`
	FailureKind      string        `json:"failure_kind,omitempty"` // "" | "quota" | "rate_limit" | "error" | "timeout"
	Events           []StreamEvent `json:"events"`
	PromptTokens     int64         `json:"prompt_tokens"`
	CompletionTokens int64         `json:"completion_tokens"`
	TotalTokens      int64         `json:"total_tokens"`
	DurationMs       int64         `json:"duration_ms"`
}

// Manager discovers installed harnesses and executes turns respecting user allowlist & subscription rules.
type Manager struct {
	Cfg       *config.RuntimeConfig
	Pool      *providers.Pool
	MCPBridge *mcpclient.Bridge
}

func NewManager(cfg *config.RuntimeConfig, pool *providers.Pool) *Manager {
	return &Manager{Cfg: cfg, Pool: pool, MCPBridge: mcpclient.NewBridge()}
}

// DetectAll probes PATH for agy, claude, codex, omp and reports provider-gateway availability.
func (m *Manager) DetectAll(ctx context.Context) []HarnessInfo {
	specs := []struct {
		id, label, bin, mode string
		fs                   bool
	}{
		{"agy", "Google Antigravity CLI", "agy", "subscription-cli", true},
		{"claude", "Claude Code CLI", "claude", "subscription-cli", true},
		{"codex", "OpenAI Codex CLI", "codex", "subscription-cli", true},
		{"omp", "oh-my-pi (omp) CLI", "omp", "subscription-cli", true},
		{"direct", "Direct Provider Agent (Go Tool Loop over 109 omp OAuth/Maven/Spark providers)", "", "provider-gateway", true},
	}
	out := make([]HarnessInfo, 0, len(specs))
	for _, sp := range specs {
		installed := false
		binPath := ""
		if sp.bin != "" {
			if p, err := exec.LookPath(sp.bin); err == nil {
				installed = true
				binPath = p
			}
		} else if m.Pool != nil {
			installed = len(m.Pool.ListSummaries(ctx, true)) > 0
		}
		out = append(out, HarnessInfo{
			ID:         sp.id,
			Label:      sp.label,
			Binary:     binPath,
			Installed:  installed,
			Allowed:    m.Cfg.IsHarnessAllowed(sp.id),
			Mode:       sp.mode,
			SupportsFS: sp.fs,
		})
	}
	return out
}

// SelectHarness resolves "auto" or validates an explicitly requested harness against the user's allowlist.
func (m *Manager) SelectHarness(ctx context.Context, requested string) (string, error) {
	req := strings.TrimSpace(strings.ToLower(requested))
	if req == "" || req == "auto" {
		detected := m.DetectAll(ctx)
		installedMap := map[string]bool{}
		for _, d := range detected {
			if d.Installed && d.Allowed {
				installedMap[d.ID] = true
			}
		}
		for _, pref := range m.Cfg.HarnessPriority {
			if installedMap[pref] {
				return pref, nil
			}
		}
		for _, d := range detected {
			if d.Installed && d.Allowed {
				return d.ID, nil
			}
		}
		return "", fmt.Errorf("no installed and allowed harness found (allowed=%v)", m.Cfg.AllowedHarnesses)
	}
	if !m.Cfg.IsHarnessAllowed(req) {
		return "", fmt.Errorf("harness %q is not in allowed_harnesses (%v)", req, m.Cfg.AllowedHarnesses)
	}
	return req, nil
}

// BuildChildEnv prepares child env: strips billing API keys when UseSubscription is true and propagates CA bundle.
func (m *Manager) BuildChildEnv() []string {
	var env []string
	for _, kv := range os.Environ() {
		eq := strings.IndexByte(kv, '=')
		if eq <= 0 {
			continue
		}
		k := kv[:eq]
		if m.Cfg.UseSubscription && BillingAPIKeyVars[strings.ToUpper(k)] {
			continue
		}
		env = append(env, kv)
	}
	if m.Cfg.CABundle != "" {
		env = append(env, "SSL_CERT_FILE="+m.Cfg.CABundle, "NODE_EXTRA_CA_CERTS="+m.Cfg.CABundle)
	}
	for k, v := range m.Cfg.ExtraEnv {
		env = append(env, k+"="+v)
	}
	return env
}

// Run executes a single turn on the chosen harness and streams normalized events.
func (m *Manager) Run(ctx context.Context, req RunRequest) (*RunResult, error) {
	chosen, err := m.SelectHarness(ctx, req.Harness)
	if err != nil {
		return nil, err
	}
	req.Harness = chosen
	if chosen == "direct" {
		return m.runDirect(ctx, req)
	}
	return m.runCLI(ctx, req)
}

func (m *Manager) runDirect(ctx context.Context, req RunRequest) (*RunResult, error) {
	start := time.Now()
	// When a WorkDir is attached, run the full Go multi-step coding-agent tool loop with DeepmodeGuard pre-tool fencing!
	if req.WorkDir != "" {
		var events []StreamEvent
		var extTools []map[string]any
		var extCall func(context.Context, string, map[string]any) (string, error)
		if m.MCPBridge != nil {
			if envServers := strings.TrimSpace(os.Getenv("DMB_DIRECT_MCP_SERVERS")); envServers != "" {
				for _, srvName := range strings.Split(envServers, ",") {
					srvName = strings.TrimSpace(srvName)
					if srvName == "" {
						continue
					}
					if rtools, err := m.MCPBridge.ListServerTools(ctx, srvName); err == nil {
						for _, rt := range rtools {
							extTools = append(extTools, map[string]any{
								"name":        rt.FullName,
								"description": rt.Description,
								"parameters":  rt.InputSchema,
							})
						}
					}
				}
				extCall = func(cctx context.Context, fullName string, args map[string]any) (string, error) {
					parts := strings.SplitN(strings.TrimPrefix(fullName, "mcp__"), "__", 2)
					if len(parts) != 2 {
						return "", fmt.Errorf("invalid mcp tool name %q", fullName)
					}
					return m.MCPBridge.CallTool(cctx, parts[0], parts[1], args)
				}
			}
		}
		loopRes, err := m.Pool.RunAgentLoop(ctx, providers.AgentLoopRequest{
			Model:            req.Model,
			SystemPrompt:     req.SystemPrompt,
			Prompt:           req.Prompt,
			WorkDir:          req.WorkDir,
			MaxSteps:         req.MaxAgentSteps,
			Fence:            req.ToolFence,
			ExternalTools:    extTools,
			ExternalToolCall: extCall,
			OnEvent: func(aev providers.AgentEvent) {
				ev := StreamEvent{
					Kind:      aev.Kind,
					Text:      aev.Text,
					ToolName:  aev.ToolName,
					ToolInput: aev.ToolInput,
					Command:   aev.Command,
					FilePath:  aev.FilePath,
					ExitCode:  aev.ExitCode,
					TokensIn:  aev.TokensIn,
					TokensOut: aev.TokensOut,
					Timestamp: time.Now().UTC(),
				}
				events = append(events, ev)
				if req.OnEvent != nil {
					req.OnEvent(ev)
				}
			},
		})
		dur := time.Since(start).Milliseconds()
		if err != nil {
			prov, mdl := "", req.Model
			if loopRes != nil {
				prov, mdl = loopRes.Provider, loopRes.Model
			}
			return &RunResult{
				Harness:     "direct",
				Provider:    prov,
				Model:       mdl,
				ExitCode:    1,
				FailureKind: classifyFailure(err.Error()),
				Events:      events,
				DurationMs:  dur,
			}, err
		}
		return &RunResult{
			Harness:          "direct",
			Provider:         loopRes.Provider,
			Model:            loopRes.Model,
			FinalText:        loopRes.FinalText,
			ExitCode:         0,
			Events:           events,
			PromptTokens:     loopRes.PromptTokens,
			CompletionTokens: loopRes.CompletionTokens,
			TotalTokens:      loopRes.TotalTokens,
			DurationMs:       dur,
		}, nil
	}

	msgs := make([]providers.ChatMessage, 0, 2)
	if req.SystemPrompt != "" {
		msgs = append(msgs, providers.ChatMessage{Role: "system", Content: req.SystemPrompt})
	}
	msgs = append(msgs, providers.ChatMessage{Role: "user", Content: req.Prompt})
	res, err := m.Pool.Complete(ctx, providers.CompletionRequest{
		Model:    req.Model,
		Messages: msgs,
	})
	dur := time.Since(start).Milliseconds()
	if err != nil {
		return &RunResult{
			Harness:     "direct",
			Model:       req.Model,
			ExitCode:    1,
			FailureKind: classifyFailure(err.Error()),
			DurationMs:  dur,
		}, err
	}
	ev := StreamEvent{Kind: "text", Text: res.Text, TokensIn: res.PromptTokens, TokensOut: res.CompletionTokens, Timestamp: time.Now().UTC()}
	if req.OnEvent != nil {
		req.OnEvent(ev)
	}
	return &RunResult{
		Harness:          "direct",
		Provider:         res.Provider,
		Model:            res.Model,
		FinalText:        res.Text,
		ExitCode:         0,
		Events:           []StreamEvent{ev},
		PromptTokens:     res.PromptTokens,
		CompletionTokens: res.CompletionTokens,
		TotalTokens:      res.TotalTokens,
		DurationMs:       dur,
	}, nil
}

func (m *Manager) buildCLIArgs(req RunRequest) (bin string, args []string, useStdin bool, err error) {
	switch req.Harness {
	case "agy":
		args = []string{"-p", "--output-format", "stream-json", "--dangerously-skip-permissions"}
		if req.NativeSessionID != "" {
			args = append(args, "--conversation", req.NativeSessionID)
		}
		if req.Model != "" {
			args = append(args, "--model", req.Model)
		}
		args = append(args, req.ExtraArgs...)
		return "agy", args, true, nil
	case "claude":
		args = []string{"-p", "--output-format", "stream-json", "--verbose", "--permission-mode", "acceptEdits"}
		if req.NativeSessionID != "" {
			args = append(args, "--resume", req.NativeSessionID)
		}
		if req.Model != "" {
			args = append(args, "--model", req.Model)
		}
		args = append(args, req.ExtraArgs...)
		return "claude", args, true, nil
	case "codex":
		args = []string{"exec", "--json", "--sandbox", "workspace-write"}
		if req.Model != "" {
			args = append(args, "--model", req.Model)
		}
		args = append(args, req.ExtraArgs...)
		args = append(args, "-")
		return "codex", args, true, nil
	case "omp":
		args = []string{"-p", "--mode", "json", "--no-title"}
		if req.Model != "" {
			args = append(args, "--model", req.Model)
		}
		args = append(args, req.ExtraArgs...)
		return "omp", args, true, nil
	default:
		return "", nil, false, fmt.Errorf("unsupported CLI harness %q", req.Harness)
	}
}

func (m *Manager) runCLI(ctx context.Context, req RunRequest) (*RunResult, error) {
	bin, args, useStdin, err := m.buildCLIArgs(req)
	if err != nil {
		return nil, err
	}
	timeout := req.Timeout
	if timeout <= 0 {
		timeout = 20 * time.Minute
	}
	rctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cmd := exec.CommandContext(rctx, bin, args...)
	if req.WorkDir != "" {
		cmd.Dir = req.WorkDir
	}
	cmd.Env = m.BuildChildEnv()

	fullPrompt := req.Prompt
	if req.SystemPrompt != "" {
		fullPrompt = req.SystemPrompt + "\n\n" + req.Prompt
	}
	if useStdin {
		cmd.Stdin = strings.NewReader(fullPrompt)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return nil, err
	}

	start := time.Now()
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start %s: %w", bin, err)
	}

	var stderrBuf strings.Builder
	errDone := make(chan struct{})
	go func() {
		defer close(errDone)
		b, _ := io.ReadAll(io.LimitReader(stderr, 1<<20))
		stderrBuf.Write(b)
	}()

	res := &RunResult{
		Harness: req.Harness,
		Model:   req.Model,
	}
	var textParts []string
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		evs := parseStreamLine(req.Harness, line)
		for _, ev := range evs {
			res.Events = append(res.Events, ev)
			if ev.SessionID != "" {
				res.NativeSessionID = ev.SessionID
			}
			if ev.Kind == "text" && ev.Text != "" {
				textParts = append(textParts, ev.Text)
			}
			if ev.TokensIn > 0 {
				res.PromptTokens += ev.TokensIn
			}
			if ev.TokensOut > 0 {
				res.CompletionTokens += ev.TokensOut
			}
			if req.OnEvent != nil {
				req.OnEvent(ev)
			}
		}
	}
	<-errDone
	waitErr := cmd.Wait()
	res.DurationMs = time.Since(start).Milliseconds()
	res.TotalTokens = res.PromptTokens + res.CompletionTokens
	res.FinalText = strings.TrimSpace(strings.Join(textParts, "\n"))
	if res.FinalText == "" && stderrBuf.Len() > 0 {
		res.FinalText = strings.TrimSpace(stderrBuf.String())
	}

	if waitErr != nil {
		if rctx.Err() == context.DeadlineExceeded {
			res.ExitCode = 124
			res.FailureKind = "timeout"
		} else if ee, ok := waitErr.(*exec.ExitError); ok {
			res.ExitCode = ee.ExitCode()
			res.FailureKind = classifyFailure(stderrBuf.String() + "\n" + res.FinalText)
		} else {
			res.ExitCode = 1
			res.FailureKind = "error"
		}
	}
	return res, nil
}

func classifyFailure(text string) string {
	if quotaRe.MatchString(text) {
		return "quota"
	}
	if rateRe.MatchString(text) {
		return "rate_limit"
	}
	return "error"
}

// parseStreamLine normalizes NDJSON output from agy, claude, codex, and omp into StreamEvents.
func parseStreamLine(harnessID, line string) []StreamEvent {
	now := time.Now().UTC()
	var obj map[string]any
	if err := json.Unmarshal([]byte(line), &obj); err != nil {
		return []StreamEvent{{Kind: "text", Text: line, Raw: line, Timestamp: now}}
	}
	var out []StreamEvent
	if sid := firstString(obj, "session_id", "conversation_id", "thread_id"); sid != "" {
		out = append(out, StreamEvent{Kind: "session", SessionID: sid, Timestamp: now})
	}
	typ := strings.ToLower(firstString(obj, "type", "event"))

	// Handle assistant / result text
	if txt := firstString(obj, "result", "text", "delta", "content"); txt != "" && typ != "tool_result" {
		out = append(out, StreamEvent{Kind: "text", Text: txt, Raw: line, Timestamp: now})
	}
	// Handle nested message.content[] blocks (Claude / agy / omp JSON stream)
	if msg, ok := obj["message"].(map[string]any); ok {
		if content, ok := msg["content"].([]any); ok {
			for _, item := range content {
				blk, ok := item.(map[string]any)
				if !ok {
					continue
				}
				btype := strings.ToLower(firstString(blk, "type"))
				switch btype {
				case "text":
					if t := firstString(blk, "text"); t != "" {
						out = append(out, StreamEvent{Kind: "text", Text: t, Timestamp: now})
					}
				case "thinking":
					if t := firstString(blk, "thinking", "text"); t != "" {
						out = append(out, StreamEvent{Kind: "thinking", Text: t, Timestamp: now})
					}
				case "tool_use", "tool_call":
					name := firstString(blk, "name")
					inRaw, _ := json.Marshal(blk["input"])
					ev := StreamEvent{Kind: "tool_call", ToolName: name, ToolInput: inRaw, Timestamp: now}
					if inMap, ok := blk["input"].(map[string]any); ok {
						ev.Command = firstString(inMap, "command", "CommandLine", "cmd")
						ev.FilePath = firstString(inMap, "file_path", "path", "Path", "TargetFile")
					}
					out = append(out, ev)
				}
			}
		}
		if usage, ok := msg["usage"].(map[string]any); ok {
			inTok := int64(floatVal(usage["input_tokens"]))
			outTok := int64(floatVal(usage["output_tokens"]))
			if inTok > 0 || outTok > 0 {
				out = append(out, StreamEvent{Kind: "usage", TokensIn: inTok, TokensOut: outTok, Timestamp: now})
			}
		}
	}
	// Handle Codex / generic item.completed tool calls
	if item, ok := obj["item"].(map[string]any); ok {
		itType := strings.ToLower(firstString(item, "type"))
		switch itType {
		case "agent_message", "message":
			if t := firstString(item, "text"); t != "" {
				out = append(out, StreamEvent{Kind: "text", Text: t, Timestamp: now})
			}
		case "command_execution":
			ev := StreamEvent{
				Kind:     "tool_call",
				ToolName: "execute",
				Command:  firstString(item, "command"),
				Text:     firstString(item, "aggregated_output"),
				Timestamp: now,
			}
			if ec, ok := item["exit_code"].(float64); ok {
				code := int(ec)
				ev.ExitCode = &code
			}
			out = append(out, ev)
		}
	}
	// Top-level tool_use / tool_result
	if typ == "tool_use" || typ == "tool_call" {
		name := firstString(obj, "name", "tool")
		inRaw, _ := json.Marshal(obj["input"])
		ev := StreamEvent{Kind: "tool_call", ToolName: name, ToolInput: inRaw, Timestamp: now}
		if inMap, ok := obj["input"].(map[string]any); ok {
			ev.Command = firstString(inMap, "command", "CommandLine", "cmd")
			ev.FilePath = firstString(inMap, "file_path", "path", "Path")
		}
		out = append(out, ev)
	}
	if typ == "tool_result" {
		ev := StreamEvent{Kind: "tool_result", ToolName: firstString(obj, "name", "tool"), Text: firstString(obj, "content", "output"), Timestamp: now}
		if ec, ok := obj["exit_code"].(float64); ok {
			code := int(ec)
			ev.ExitCode = &code
		}
		out = append(out, ev)
	}
	if len(out) == 0 {
		out = append(out, StreamEvent{Kind: "raw", Raw: line, Timestamp: now})
	}
	return out
}

func firstString(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, ok := m[k].(string); ok && v != "" {
			return v
		}
	}
	return ""
}

func floatVal(v any) float64 {
	if f, ok := v.(float64); ok {
		return f
	}
	return 0
}
