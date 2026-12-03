package providers

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// ToolCall represents a normalized model tool invocation across OpenAI/Anthropic/Gemini.
type ToolCall struct {
	ID        string         `json:"id"`
	Name      string         `json:"name"`
	Arguments map[string]any `json:"arguments"`
}

// ToolFenceFunc validates a tool call BEFORE execution; returns (allowed, reason).
type ToolFenceFunc func(toolName string, args map[string]any) (bool, string)

// AgentEvent reports live progress from the native Go coding-agent tool loop.
type AgentEvent struct {
	Kind      string          `json:"kind"` // "text" | "tool_call" | "tool_result" | "usage"
	Text      string          `json:"text,omitempty"`
	ToolName  string          `json:"tool_name,omitempty"`
	ToolInput json.RawMessage `json:"tool_input,omitempty"`
	Command   string          `json:"command,omitempty"`
	FilePath  string          `json:"file_path,omitempty"`
	ExitCode  *int            `json:"exit_code,omitempty"`
	TokensIn  int64           `json:"tokens_in,omitempty"`
	TokensOut int64           `json:"tokens_out,omitempty"`
}

// AgentLoopRequest configures a multi-turn tool-using coding run on ANY connected provider.
type AgentLoopRequest struct {
	Model            string
	SystemPrompt     string
	Prompt           string
	WorkDir          string
	MaxSteps         int
	Fence            ToolFenceFunc
	ExternalTools    []map[string]any
	ExternalToolCall func(ctx context.Context, name string, args map[string]any) (string, error)
	OnEvent          func(AgentEvent)
}

// AgentLoopResult captures the full output, events, and usage of a direct agentic run.
type AgentLoopResult struct {
	Provider         string
	Model            string
	FinalText        string
	Events           []AgentEvent
	PromptTokens     int64
	CompletionTokens int64
	TotalTokens      int64
	Steps            int
}

func builtInToolSpecs() []map[string]any {
	return []map[string]any{
		{
			"name":        "read_file",
			"description": "Read a text file inside the workspace.",
			"parameters": map[string]any{
				"type": "object", "required": []string{"path"},
				"properties": map[string]any{
					"path":       map[string]any{"type": "string", "description": "Workspace-relative or absolute path"},
					"start_line": map[string]any{"type": "integer"},
					"end_line":   map[string]any{"type": "integer"},
				},
			},
		},
		{
			"name":        "write_file",
			"description": "Create or overwrite a file inside the workspace.",
			"parameters": map[string]any{
				"type": "object", "required": []string{"path", "content"},
				"properties": map[string]any{
					"path":    map[string]any{"type": "string"},
					"content": map[string]any{"type": "string"},
				},
			},
		},
		{
			"name":        "edit_file",
			"description": "Replace an exact target string in an existing workspace file.",
			"parameters": map[string]any{
				"type": "object", "required": []string{"path", "target", "replacement"},
				"properties": map[string]any{
					"path":        map[string]any{"type": "string"},
					"target":      map[string]any{"type": "string"},
					"replacement": map[string]any{"type": "string"},
				},
			},
		},
		{
			"name":        "glob",
			"description": "List files in the workspace matching a substring or extension pattern.",
			"parameters": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"pattern": map[string]any{"type": "string"},
				},
			},
		},
		{
			"name":        "grep",
			"description": "Search text files in the workspace for a literal substring.",
			"parameters": map[string]any{
				"type": "object", "required": []string{"query"},
				"properties": map[string]any{
					"query": map[string]any{"type": "string"},
				},
			},
		},
		{
			"name":        "execute",
			"description": "Run a shell command inside the workspace and return exit code and output.",
			"parameters": map[string]any{
				"type": "object", "required": []string{"command"},
				"properties": map[string]any{
					"command": map[string]any{"type": "string"},
				},
			},
		},
	}
}

// RunAgentLoop executes a multi-step tool-calling coding loop directly against ANY omp/local provider
// (Anthropic OAuth, Maven GPT/Gemini, Spark Local, Qwen, OpenRouter, etc.) with pre-tool fencing.
func (p *Pool) RunAgentLoop(ctx context.Context, req AgentLoopRequest) (*AgentLoopResult, error) {
	providerID, modelID := p.ParseModelSpec(ctx, req.Model)
	baseURL, dialect, defModel := p.Registry.DefaultBaseURLAndAPI(providerID)
	if modelID == "" {
		modelID = defModel
	}
	cred, err := p.Acquire(ctx, providerID)
	if err != nil {
		return nil, err
	}
	if baseURL == "" {
		return nil, fmt.Errorf("provider %q has no base URL configured", providerID)
	}
	maxSteps := req.MaxSteps
	if maxSteps <= 0 {
		maxSteps = 12
	}
	sys := req.SystemPrompt
	if sys == "" {
		sys = "You are a Deepmode coding agent running inside an isolated workspace. Use tools when inspecting or editing files or running tests; answer directly for pure questions."
	}

	// Conversation history in neutral OpenAI-style turns
	type msgTurn struct {
		Role       string     `json:"role"`
		Content    string     `json:"content,omitempty"`
		ToolCalls  []ToolCall `json:"tool_calls,omitempty"`
		ToolCallID string     `json:"tool_call_id,omitempty"`
		ToolName   string     `json:"name,omitempty"`
	}
	history := []msgTurn{
		{Role: "system", Content: sys},
		{Role: "user", Content: req.Prompt},
	}

	out := &AgentLoopResult{Provider: providerID, Model: modelID}
	emit := func(ev AgentEvent) {
		out.Events = append(out.Events, ev)
		if req.OnEvent != nil {
			req.OnEvent(ev)
		}
	}

	tools := append(builtInToolSpecs(), req.ExternalTools...)
	useAnthropic := dialect == "anthropic-messages" || providerID == "anthropic"
	useGemini := dialect == "google-generative-ai" || providerID == "google" || strings.Contains(providerID, "gemini")
	useResponses := dialect == "openai-responses" || dialect == "openai-codex-responses"

	for step := 1; step <= maxSteps; step++ {
		out.Steps = step
		var text string
		var calls []ToolCall
		var inTok, outTok int64

		// Build serialized turns for the selected provider dialect
		rawTurns := make([]map[string]any, 0, len(history))
		for _, h := range history {
			m := map[string]any{"role": h.Role, "content": h.Content}
			if len(h.ToolCalls) > 0 {
				var oaiCalls []map[string]any
				for _, tc := range h.ToolCalls {
					ab, _ := json.Marshal(tc.Arguments)
					oaiCalls = append(oaiCalls, map[string]any{
						"id": tc.ID, "type": "function",
						"function": map[string]any{"name": tc.Name, "arguments": string(ab)},
					})
				}
				m["tool_calls"] = oaiCalls
			}
			if h.ToolCallID != "" {
				m["tool_call_id"] = h.ToolCallID
				m["name"] = h.ToolName
			}
			rawTurns = append(rawTurns, m)
		}

		switch {
		case useAnthropic:
			text, calls, inTok, outTok, err = p.stepAnthropicTools(ctx, baseURL, modelID, cred, sys, rawTurns, tools)
		case useGemini:
			text, calls, inTok, outTok, err = p.stepGeminiTools(ctx, providerID, baseURL, modelID, cred, cred.BearerToken(), sys, rawTurns, tools)
		case useResponses:
			text, calls, inTok, outTok, err = p.stepOpenAIResponsesTools(ctx, providerID, baseURL, modelID, cred, cred.BearerToken(), rawTurns, tools)
		default:
			text, calls, inTok, outTok, err = p.stepOpenAIChatTools(ctx, providerID, baseURL, modelID, cred, cred.BearerToken(), rawTurns, tools)
		}
		if err != nil {
			return out, err
		}
		out.PromptTokens += inTok
		out.CompletionTokens += outTok
		out.TotalTokens += inTok + outTok
		if inTok > 0 || outTok > 0 {
			emit(AgentEvent{Kind: "usage", TokensIn: inTok, TokensOut: outTok})
		}
		if text != "" {
			emit(AgentEvent{Kind: "text", Text: text})
		}

		history = append(history, msgTurn{Role: "assistant", Content: text, ToolCalls: calls})
		if len(calls) == 0 {
			out.FinalText = text
			return out, nil
		}

		for _, tc := range calls {
			inRaw, _ := json.Marshal(tc.Arguments)
			cmdStr, _ := tc.Arguments["command"].(string)
			fpStr, _ := tc.Arguments["path"].(string)
			emit(AgentEvent{
				Kind:      "tool_call",
				ToolName:  tc.Name,
				ToolInput: inRaw,
				Command:   cmdStr,
				FilePath:  fpStr,
			})

			// Enforce DeepmodeGuard Pre-Tool Fence BEFORE executing!
			var resultText string
			var exitCode *int
			if req.Fence != nil {
				if allowed, reason := req.Fence(tc.Name, tc.Arguments); !allowed {
					resultText = "BLOCKED by Deepmode guard: " + reason
				}
			}
			if resultText == "" {
				if strings.HasPrefix(tc.Name, "mcp__") && req.ExternalToolCall != nil {
					if outStr, err := req.ExternalToolCall(ctx, tc.Name, tc.Arguments); err != nil {
						resultText = "ERROR: " + err.Error()
					} else {
						resultText = outStr
					}
				} else {
					resultText, exitCode = execWorkspaceTool(ctx, req.WorkDir, tc.Name, tc.Arguments)
				}
			}
			emit(AgentEvent{
				Kind:     "tool_result",
				ToolName: tc.Name,
				Text:     resultText,
				ExitCode: exitCode,
			})
			history = append(history, msgTurn{
				Role:       "tool",
				Content:    resultText,
				ToolCallID: tc.ID,
				ToolName:   tc.Name,
			})
		}
	}
	out.FinalText = fmt.Sprintf("Agent loop reached max_steps (%d).", maxSteps)
	return out, nil
}

func (p *Pool) stepOpenAIChatTools(ctx context.Context, providerID, baseURL, modelID string, cred *ResolvedCredential, token string, turns []map[string]any, tools []map[string]any) (string, []ToolCall, int64, int64, error) {
	oaiTools := make([]map[string]any, 0, len(tools))
	for _, t := range tools {
		oaiTools = append(oaiTools, map[string]any{"type": "function", "function": t})
	}
	payload := map[string]any{"model": modelID, "messages": turns, "tools": oaiTools}
	b, _ := json.Marshal(payload)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(baseURL, "/")+"/chat/completions", bytes.NewReader(b))
	if err != nil {
		return "", nil, 0, 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if custom, ok := p.Registry.Custom[providerID]; ok {
		for k, v := range custom.Headers {
			req.Header.Set(k, v)
		}
	}
	resp, err := p.HTTPClient.Do(req)
	if err != nil {
		return "", nil, 0, 0, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if resp.StatusCode == http.StatusTooManyRequests {
		p.MarkBlocked(cred, 60*time.Second)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", nil, 0, 0, fmt.Errorf("%s chat tools %d: %s", providerID, resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var parsed struct {
		Choices []struct {
			Message struct {
				Content   string `json:"content"`
				ToolCalls []struct {
					ID       string `json:"id"`
					Function struct {
						Name      string `json:"name"`
						Arguments string `json:"arguments"`
					} `json:"function"`
				} `json:"tool_calls"`
			} `json:"message"`
		} `json:"choices"`
		Usage struct {
			PromptTokens     int64 `json:"prompt_tokens"`
			CompletionTokens int64 `json:"completion_tokens"`
		} `json:"usage"`
	}
	_ = json.Unmarshal(raw, &parsed)
	if len(parsed.Choices) == 0 {
		return "", nil, parsed.Usage.PromptTokens, parsed.Usage.CompletionTokens, nil
	}
	msg := parsed.Choices[0].Message
	var calls []ToolCall
	for _, tc := range msg.ToolCalls {
		var args map[string]any
		_ = json.Unmarshal([]byte(tc.Function.Arguments), &args)
		calls = append(calls, ToolCall{ID: tc.ID, Name: tc.Function.Name, Arguments: args})
	}
	return msg.Content, calls, parsed.Usage.PromptTokens, parsed.Usage.CompletionTokens, nil
}

func (p *Pool) stepOpenAIResponsesTools(ctx context.Context, providerID, baseURL, modelID string, cred *ResolvedCredential, token string, turns []map[string]any, tools []map[string]any) (string, []ToolCall, int64, int64, error) {
	respTools := make([]map[string]any, 0, len(tools))
	for _, t := range tools {
		respTools = append(respTools, map[string]any{
			"type":        "function",
			"name":        t["name"],
			"description": t["description"],
			"parameters":  t["parameters"],
		})
	}
	var inputItems []map[string]any
	for _, turn := range turns {
		role, _ := turn["role"].(string)
		if role == "tool" {
			inputItems = append(inputItems, map[string]any{
				"type":    "function_call_output",
				"call_id": turn["tool_call_id"],
				"output":  turn["content"],
			})
			continue
		}
		if tcs, ok := turn["tool_calls"].([]map[string]any); ok && len(tcs) > 0 {
			if c, _ := turn["content"].(string); c != "" {
				inputItems = append(inputItems, map[string]any{"role": "assistant", "content": c})
			}
			for _, tc := range tcs {
				fn := tc["function"].(map[string]any)
				inputItems = append(inputItems, map[string]any{
					"type":      "function_call",
					"call_id":   tc["id"],
					"name":      fn["name"],
					"arguments": fn["arguments"],
				})
			}
			continue
		}
		inputItems = append(inputItems, map[string]any{"role": role, "content": turn["content"]})
	}
	payload := map[string]any{"model": modelID, "input": inputItems, "tools": respTools}
	b, _ := json.Marshal(payload)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(baseURL, "/")+"/responses", bytes.NewReader(b))
	if err != nil {
		return "", nil, 0, 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if custom, ok := p.Registry.Custom[providerID]; ok {
		for k, v := range custom.Headers {
			req.Header.Set(k, v)
		}
	}
	resp, err := p.HTTPClient.Do(req)
	if err != nil {
		return "", nil, 0, 0, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if resp.StatusCode == http.StatusTooManyRequests {
		p.MarkBlocked(cred, 60*time.Second)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", nil, 0, 0, fmt.Errorf("%s responses tools %d: %s", providerID, resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var parsed struct {
		OutputText string `json:"output_text"`
		Output     []struct {
			Type      string `json:"type"`
			CallID    string `json:"call_id"`
			ID        string `json:"id"`
			Name      string `json:"name"`
			Arguments string `json:"arguments"`
			Content   []struct {
				Text string `json:"text"`
			} `json:"content"`
		} `json:"output"`
		Usage struct {
			InputTokens  int64 `json:"input_tokens"`
			OutputTokens int64 `json:"output_tokens"`
		} `json:"usage"`
	}
	_ = json.Unmarshal(raw, &parsed)
	var text strings.Builder
	var calls []ToolCall
	for _, o := range parsed.Output {
		if o.Type == "function_call" {
			var args map[string]any
			_ = json.Unmarshal([]byte(o.Arguments), &args)
			cid := o.CallID
			if cid == "" {
				cid = o.ID
			}
			calls = append(calls, ToolCall{ID: cid, Name: o.Name, Arguments: args})
		} else {
			for _, c := range o.Content {
				text.WriteString(c.Text)
			}
		}
	}
	outText := text.String()
	if outText == "" {
		outText = parsed.OutputText
	}
	return outText, calls, parsed.Usage.InputTokens, parsed.Usage.OutputTokens, nil
}

func (p *Pool) stepAnthropicTools(ctx context.Context, baseURL, modelID string, cred *ResolvedCredential, sys string, turns []map[string]any, tools []map[string]any) (string, []ToolCall, int64, int64, error) {
	antTools := make([]map[string]any, 0, len(tools))
	for _, t := range tools {
		antTools = append(antTools, map[string]any{
			"name":         t["name"],
			"description":  t["description"],
			"input_schema": t["parameters"],
		})
	}
	var msgs []map[string]any
	for _, turn := range turns {
		role, _ := turn["role"].(string)
		if role == "system" {
			continue
		}
		if role == "tool" {
			block := map[string]any{
				"type":        "tool_result",
				"tool_use_id": turn["tool_call_id"],
				"content":     turn["content"],
			}
			if len(msgs) > 0 && msgs[len(msgs)-1]["role"] == "user" {
				if prevBlocks, ok := msgs[len(msgs)-1]["content"].([]map[string]any); ok {
					msgs[len(msgs)-1]["content"] = append(prevBlocks, block)
					continue
				}
			}
			msgs = append(msgs, map[string]any{
				"role":    "user",
				"content": []map[string]any{block},
			})
			continue
		}
		if tcs, ok := turn["tool_calls"].([]map[string]any); ok && len(tcs) > 0 {
			var blocks []map[string]any
			if c, _ := turn["content"].(string); c != "" {
				blocks = append(blocks, map[string]any{"type": "text", "text": c})
			}
			for _, tc := range tcs {
				fn := tc["function"].(map[string]any)
				var input map[string]any
				_ = json.Unmarshal([]byte(fn["arguments"].(string)), &input)
				blocks = append(blocks, map[string]any{"type": "tool_use", "id": tc["id"], "name": fn["name"], "input": input})
			}
			msgs = append(msgs, map[string]any{"role": "assistant", "content": blocks})
			continue
		}
		msgs = append(msgs, map[string]any{"role": role, "content": turn["content"]})
	}
	payload := map[string]any{"model": modelID, "max_tokens": 4096, "system": sys, "messages": msgs, "tools": antTools}
	b, _ := json.Marshal(payload)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(baseURL, "/")+"/v1/messages", bytes.NewReader(b))
	if err != nil {
		return "", nil, 0, 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("anthropic-version", "2023-06-01")
	if cred.CredentialType == "oauth" {
		req.Header.Set("Authorization", "Bearer "+cred.BearerToken())
		req.Header.Set("anthropic-beta", "oauth-2025-04-20")
	} else {
		req.Header.Set("x-api-key", cred.BearerToken())
	}
	resp, err := p.HTTPClient.Do(req)
	if err != nil {
		return "", nil, 0, 0, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if resp.StatusCode == http.StatusTooManyRequests {
		p.MarkBlocked(cred, 60*time.Second)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", nil, 0, 0, fmt.Errorf("anthropic tools %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var parsed struct {
		Content []struct {
			Type  string         `json:"type"`
			ID    string         `json:"id"`
			Name  string         `json:"name"`
			Text  string         `json:"text"`
			Input map[string]any `json:"input"`
		} `json:"content"`
		Usage struct {
			InputTokens  int64 `json:"input_tokens"`
			OutputTokens int64 `json:"output_tokens"`
		} `json:"usage"`
	}
	_ = json.Unmarshal(raw, &parsed)
	var text strings.Builder
	var calls []ToolCall
	for _, blk := range parsed.Content {
		if blk.Type == "text" {
			text.WriteString(blk.Text)
		} else if blk.Type == "tool_use" {
			calls = append(calls, ToolCall{ID: blk.ID, Name: blk.Name, Arguments: blk.Input})
		}
	}
	return text.String(), calls, parsed.Usage.InputTokens, parsed.Usage.OutputTokens, nil
}

func (p *Pool) stepGeminiTools(ctx context.Context, providerID, baseURL, modelID string, cred *ResolvedCredential, token, sys string, turns []map[string]any, tools []map[string]any) (string, []ToolCall, int64, int64, error) {
	var contents []map[string]any
	for _, turn := range turns {
		role, _ := turn["role"].(string)
		if role == "system" {
			continue
		}
		if role == "tool" {
			part := map[string]any{
				"functionResponse": map[string]any{
					"name":     turn["name"],
					"response": map[string]any{"result": turn["content"]},
				},
			}
			if len(contents) > 0 && contents[len(contents)-1]["role"] == "user" {
				if prevParts, ok := contents[len(contents)-1]["parts"].([]map[string]any); ok {
					if len(prevParts) > 0 && prevParts[0]["functionResponse"] != nil {
						contents[len(contents)-1]["parts"] = append(prevParts, part)
						continue
					}
				}
			}
			contents = append(contents, map[string]any{
				"role":  "user",
				"parts": []map[string]any{part},
			})
			continue
		}
		gRole := "user"
		if role == "assistant" {
			gRole = "model"
		}
		var parts []map[string]any
		if c, _ := turn["content"].(string); c != "" {
			parts = append(parts, map[string]any{"text": c})
		}
		if tcs, ok := turn["tool_calls"].([]map[string]any); ok {
			for _, tc := range tcs {
				fn := tc["function"].(map[string]any)
				var args map[string]any
				_ = json.Unmarshal([]byte(fn["arguments"].(string)), &args)
				parts = append(parts, map[string]any{"functionCall": map[string]any{"name": fn["name"], "args": args}})
			}
		}
		contents = append(contents, map[string]any{"role": gRole, "parts": parts})
	}
	payload := map[string]any{
		"contents":          contents,
		"systemInstruction": map[string]any{"parts": []map[string]string{{"text": sys}}},
		"tools":             []map[string]any{{"functionDeclarations": tools}},
	}
	b, _ := json.Marshal(payload)
	endpoint := fmt.Sprintf("%s/models/%s:generateContent", strings.TrimRight(baseURL, "/"), modelID)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(b))
	if err != nil {
		return "", nil, 0, 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		if custom, ok := p.Registry.Custom[providerID]; ok && custom.AuthHeader {
			req.Header.Set("Authorization", "Bearer "+token)
		} else {
			req.Header.Set("x-goog-api-key", token)
		}
	}
	if custom, ok := p.Registry.Custom[providerID]; ok {
		for k, v := range custom.Headers {
			req.Header.Set(k, v)
		}
	}
	resp, err := p.HTTPClient.Do(req)
	if err != nil {
		return "", nil, 0, 0, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if resp.StatusCode == http.StatusTooManyRequests {
		p.MarkBlocked(cred, 60*time.Second)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", nil, 0, 0, fmt.Errorf("%s gemini tools %d: %s", providerID, resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var parsed struct {
		Candidates []struct {
			Content struct {
				Parts []struct {
					Text         string `json:"text"`
					FunctionCall *struct {
						Name string         `json:"name"`
						Args map[string]any `json:"args"`
					} `json:"functionCall"`
				} `json:"parts"`
			} `json:"content"`
		} `json:"candidates"`
		UsageMetadata struct {
			PromptTokenCount     int64 `json:"promptTokenCount"`
			CandidatesTokenCount int64 `json:"candidatesTokenCount"`
		} `json:"usageMetadata"`
	}
	_ = json.Unmarshal(raw, &parsed)
	var text strings.Builder
	var calls []ToolCall
	if len(parsed.Candidates) > 0 {
		for idx, pt := range parsed.Candidates[0].Content.Parts {
			if pt.Text != "" {
				text.WriteString(pt.Text)
			}
			if pt.FunctionCall != nil {
				calls = append(calls, ToolCall{
					ID:        fmt.Sprintf("gem-%d", idx),
					Name:      pt.FunctionCall.Name,
					Arguments: pt.FunctionCall.Args,
				})
			}
		}
	}
	return text.String(), calls, parsed.UsageMetadata.PromptTokenCount, parsed.UsageMetadata.CandidatesTokenCount, nil
}

// resolveSafePath keeps all file tools strictly inside workDir.
func resolveSafePath(workDir, target string) (string, error) {
	if workDir == "" {
		return "", fmt.Errorf("no workspace directory attached")
	}
	rootAbs, err := filepath.Abs(workDir)
	if err != nil {
		return "", err
	}
	rootEval := rootAbs
	if ev, err := filepath.EvalSymlinks(rootAbs); err == nil {
		rootEval = ev
	}
	full := target
	if !filepath.IsAbs(full) {
		full = filepath.Join(rootAbs, target)
	}
	fullAbs, err := filepath.Abs(full)
	if err != nil {
		return "", err
	}
	// Check lexical containment first
	if rel, err := filepath.Rel(rootAbs, fullAbs); err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("path %q escapes workspace %q", target, rootAbs)
	}
	// Resolve symlinks on the target or its deepest existing ancestor to prevent symlink escape.
	checkPath := fullAbs
	var tail []string
	for {
		if ev, err := filepath.EvalSymlinks(checkPath); err == nil {
			resolved := ev
			for i := len(tail) - 1; i >= 0; i-- {
				resolved = filepath.Join(resolved, tail[i])
			}
			if rel, err := filepath.Rel(rootEval, resolved); err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
				return "", fmt.Errorf("path %q escapes workspace via symlink", target)
			}
			return resolved, nil
		}
		parent := filepath.Dir(checkPath)
		if parent == checkPath {
			break
		}
		tail = append(tail, filepath.Base(checkPath))
		checkPath = parent
	}
	return fullAbs, nil
}

func execWorkspaceTool(ctx context.Context, workDir, name string, args map[string]any) (string, *int) {
	str := func(k string) string { v, _ := args[k].(string); return v }
	switch name {
	case "read_file":
		p, err := resolveSafePath(workDir, str("path"))
		if err != nil {
			return "ERROR: " + err.Error(), nil
		}
		raw, err := os.ReadFile(p)
		if err != nil {
			return "ERROR: " + err.Error(), nil
		}
		lines := strings.Split(string(raw), "\n")
		start := 1
		end := len(lines)
		if v, ok := args["start_line"].(float64); ok && int(v) >= 1 {
			start = int(v)
		}
		if v, ok := args["end_line"].(float64); ok && int(v) >= start && int(v) <= len(lines) {
			end = int(v)
		}
		if start > len(lines) {
			return "", nil
		}
		out := strings.Join(lines[start-1:end], "\n")
		if len(out) > 32768 {
			out = out[:32768] + "\n...[truncated]"
		}
		return out, nil

	case "write_file":
		p, err := resolveSafePath(workDir, str("path"))
		if err != nil {
			return "ERROR: " + err.Error(), nil
		}
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(str("content")), 0o644); err != nil {
			return "ERROR: " + err.Error(), nil
		}
		return "OK: wrote " + str("path"), nil

	case "edit_file":
		p, err := resolveSafePath(workDir, str("path"))
		if err != nil {
			return "ERROR: " + err.Error(), nil
		}
		raw, err := os.ReadFile(p)
		if err != nil {
			return "ERROR: " + err.Error(), nil
		}
		target := str("target")
		if !strings.Contains(string(raw), target) {
			return "ERROR: target text not found in " + str("path"), nil
		}
		updated := strings.Replace(string(raw), target, str("replacement"), 1)
		if err := os.WriteFile(p, []byte(updated), 0o644); err != nil {
			return "ERROR: " + err.Error(), nil
		}
		return "OK: edited " + str("path"), nil

	case "glob":
		if workDir == "" {
			return "ERROR: no workspace attached", nil
		}
		pat := strings.ToLower(str("pattern"))
		var matches []string
		_ = filepath.WalkDir(workDir, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if d.IsDir() && (d.Name() == ".git" || d.Name() == "node_modules" || d.Name() == ".venv") {
				return filepath.SkipDir
			}
			if !d.IsDir() {
				rel, _ := filepath.Rel(workDir, p)
				rel = filepath.ToSlash(rel)
				if pat == "" || strings.Contains(strings.ToLower(rel), strings.Trim(pat, "*")) {
					matches = append(matches, rel)
					if len(matches) >= 200 {
						return fs.SkipAll
					}
				}
			}
			return nil
		})
		return strings.Join(matches, "\n"), nil

	case "grep":
		if workDir == "" {
			return "ERROR: no workspace attached", nil
		}
		q := str("query")
		var hits []string
		_ = filepath.WalkDir(workDir, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if d.IsDir() && (d.Name() == ".git" || d.Name() == "node_modules" || d.Name() == ".venv") {
				return filepath.SkipDir
			}
			if d.IsDir() {
				return nil
			}
			info, _ := d.Info()
			if info != nil && info.Size() > 512*1024 {
				return nil
			}
			b, err := os.ReadFile(p)
			if err != nil {
				return nil
			}
			rel, _ := filepath.Rel(workDir, p)
			for i, ln := range strings.Split(string(b), "\n") {
				if strings.Contains(ln, q) {
					hits = append(hits, fmt.Sprintf("%s:%d:%s", filepath.ToSlash(rel), i+1, strings.TrimSpace(ln)))
					if len(hits) >= 100 {
						return fs.SkipAll
					}
				}
			}
			return nil
		})
		return strings.Join(hits, "\n"), nil

	case "execute":
		cmdline := str("command")
		cctx, cancel := context.WithTimeout(ctx, 90*time.Second)
		defer cancel()
		var cmd *exec.Cmd
		if runtime.GOOS == "windows" {
			cmd = exec.CommandContext(cctx, "cmd", "/C", cmdline)
		} else {
			cmd = exec.CommandContext(cctx, "sh", "-c", cmdline)
		}
		if workDir != "" {
			cmd.Dir = workDir
		}
		var buf bytes.Buffer
		cmd.Stdout = &buf
		cmd.Stderr = &buf
		err := cmd.Run()
		code := 0
		if err != nil {
			if ee, ok := err.(*exec.ExitError); ok {
				code = ee.ExitCode()
			} else {
				code = 1
			}
		}
		out := buf.String()
		if len(out) > 16384 {
			out = out[len(out)-16384:]
		}
		return fmt.Sprintf("%s\n[Command finished with exit code %d]", strings.TrimSpace(out), code), &code

	default:
		return "ERROR: unknown tool " + name, nil
	}
}
