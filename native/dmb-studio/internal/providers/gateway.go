package providers

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// ChatMessage is the canonical OpenAI-style chat message for direct gateway calls.
type ChatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// CompletionRequest is an OpenAI-compatible request routed through the local provider gateway.
type CompletionRequest struct {
	Model       string        `json:"model"`
	Messages    []ChatMessage `json:"messages"`
	MaxTokens   int           `json:"max_tokens,omitempty"`
	Temperature *float64      `json:"temperature,omitempty"`
	Stream      bool          `json:"stream,omitempty"`
}

// CompletionResult captures normalized text + token usage from any connected provider.
type CompletionResult struct {
	Provider         string `json:"provider"`
	Model            string `json:"model"`
	Text             string `json:"text"`
	PromptTokens     int64  `json:"prompt_tokens"`
	CompletionTokens int64  `json:"completion_tokens"`
	TotalTokens      int64  `json:"total_tokens"`
	RawResponse      []byte `json:"-"`
}

// ParseModelSpec splits "provider/model" or defaults to the first connected provider.
func (p *Pool) ParseModelSpec(ctx context.Context, spec string) (providerID, modelID string) {
	spec = strings.TrimSpace(spec)
	if i := strings.Index(spec, "/"); i > 0 {
		cand := spec[:i]
		if _, ok := p.Registry.ByID[cand]; ok {
			return cand, spec[i+1:]
		}
	}
	// Try matching model ID against custom providers first (e.g. Maven models).
	for id, custom := range p.Registry.Custom {
		for _, m := range custom.Models {
			if m.ID == spec {
				return id, spec
			}
		}
	}
	// Fallback: pick first connected provider.
	for _, s := range p.ListSummaries(ctx, true) {
		if s.DefaultModel != "" || spec != "" {
			if spec == "" {
				return s.ID, s.DefaultModel
			}
			return s.ID, spec
		}
	}
	return "openai", spec
}

// Complete sends a chat completion to any connected omp/local provider (Anthropic OAuth, OpenAI/Maven, OpenRouter, Spark, Qwen).
func (p *Pool) Complete(ctx context.Context, req CompletionRequest) (*CompletionResult, error) {
	providerID, modelID := p.ParseModelSpec(ctx, req.Model)
	baseURL, dialect, defModel := p.Registry.DefaultBaseURLAndAPI(providerID)
	if modelID == "" {
		modelID = defModel
	}
	cred, err := p.Acquire(ctx, providerID)
	if err != nil {
		return nil, err
	}
	token := cred.BearerToken()
	if baseURL == "" {
		return nil, fmt.Errorf("provider %q has no base URL configured", providerID)
	}

	if dialect == "anthropic-messages" || providerID == "anthropic" {
		return p.completeAnthropic(ctx, providerID, baseURL, modelID, cred, req)
	}
	if dialect == "google-generative-ai" || providerID == "google" || strings.Contains(providerID, "gemini") {
		return p.completeGoogleGemini(ctx, providerID, baseURL, modelID, cred, token, req)
	}
	if dialect == "openai-responses" || dialect == "openai-codex-responses" {
		return p.completeOpenAIResponses(ctx, providerID, baseURL, modelID, cred, token, req)
	}
	return p.completeOpenAIChat(ctx, providerID, baseURL, modelID, cred, token, req)
}

func (p *Pool) completeAnthropic(ctx context.Context, providerID, baseURL, modelID string, cred *ResolvedCredential, req CompletionRequest) (*CompletionResult, error) {
	var sysParts []string
	msgs := make([]map[string]string, 0, len(req.Messages))
	for _, m := range req.Messages {
		if m.Role == "system" {
			sysParts = append(sysParts, m.Content)
			continue
		}
		role := m.Role
		if role != "user" && role != "assistant" {
			role = "user"
		}
		msgs = append(msgs, map[string]string{"role": role, "content": m.Content})
	}
	maxTok := req.MaxTokens
	if maxTok <= 0 {
		maxTok = 2048
	}
	payload := map[string]any{
		"model":      modelID,
		"max_tokens": maxTok,
		"messages":   msgs,
	}
	if len(sysParts) > 0 {
		payload["system"] = strings.Join(sysParts, "\n\n")
	}
	if req.Temperature != nil {
		payload["temperature"] = *req.Temperature
	}
	bodyBytes, _ := json.Marshal(payload)
	endpoint := strings.TrimRight(baseURL, "/") + "/v1/messages"
	hreq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, err
	}
	hreq.Header.Set("Content-Type", "application/json")
	hreq.Header.Set("anthropic-version", "2023-06-01")
	if cred.CredentialType == "oauth" {
		hreq.Header.Set("Authorization", "Bearer "+cred.BearerToken())
		hreq.Header.Set("anthropic-beta", "oauth-2025-04-20")
	} else {
		hreq.Header.Set("x-api-key", cred.BearerToken())
	}
	resp, err := p.HTTPClient.Do(hreq)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if resp.StatusCode == http.StatusTooManyRequests {
		p.MarkBlocked(cred, 60*time.Second)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("anthropic %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var parsed struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
		Usage struct {
			InputTokens  int64 `json:"input_tokens"`
			OutputTokens int64 `json:"output_tokens"`
		} `json:"usage"`
	}
	_ = json.Unmarshal(raw, &parsed)
	var text strings.Builder
	for _, c := range parsed.Content {
		if c.Text != "" {
			text.WriteString(c.Text)
		}
	}
	return &CompletionResult{
		Provider:         providerID,
		Model:            modelID,
		Text:             text.String(),
		PromptTokens:     parsed.Usage.InputTokens,
		CompletionTokens: parsed.Usage.OutputTokens,
		TotalTokens:      parsed.Usage.InputTokens + parsed.Usage.OutputTokens,
		RawResponse:      raw,
	}, nil
}

func (p *Pool) completeOpenAIResponses(ctx context.Context, providerID, baseURL, modelID string, cred *ResolvedCredential, token string, req CompletionRequest) (*CompletionResult, error) {
	input := make([]map[string]any, 0, len(req.Messages))
	for _, m := range req.Messages {
		input = append(input, map[string]any{"role": m.Role, "content": m.Content})
	}
	payload := map[string]any{
		"model": modelID,
		"input": input,
	}
	if req.MaxTokens > 0 {
		payload["max_output_tokens"] = req.MaxTokens
	}
	if req.Temperature != nil {
		payload["temperature"] = *req.Temperature
	}
	bodyBytes, _ := json.Marshal(payload)
	endpoint := strings.TrimRight(baseURL, "/") + "/responses"
	hreq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, err
	}
	hreq.Header.Set("Content-Type", "application/json")
	if token != "" {
		hreq.Header.Set("Authorization", "Bearer "+token)
	}
	if custom, ok := p.Registry.Custom[providerID]; ok {
		for k, v := range custom.Headers {
			hreq.Header.Set(k, v)
		}
	}
	resp, err := p.HTTPClient.Do(hreq)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if resp.StatusCode == http.StatusTooManyRequests {
		p.MarkBlocked(cred, 60*time.Second)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("%s responses %d: %s", providerID, resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var parsed struct {
		OutputText string `json:"output_text"`
		Output     []struct {
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
		} `json:"output"`
		Usage struct {
			InputTokens  int64 `json:"input_tokens"`
			OutputTokens int64 `json:"output_tokens"`
			TotalTokens  int64 `json:"total_tokens"`
		} `json:"usage"`
	}
	_ = json.Unmarshal(raw, &parsed)
	text := parsed.OutputText
	if text == "" {
		var sb strings.Builder
		for _, o := range parsed.Output {
			for _, c := range o.Content {
				sb.WriteString(c.Text)
			}
		}
		text = sb.String()
	}
	tot := parsed.Usage.TotalTokens
	if tot == 0 {
		tot = parsed.Usage.InputTokens + parsed.Usage.OutputTokens
	}
	return &CompletionResult{
		Provider:         providerID,
		Model:            modelID,
		Text:             text,
		PromptTokens:     parsed.Usage.InputTokens,
		CompletionTokens: parsed.Usage.OutputTokens,
		TotalTokens:      tot,
		RawResponse:      raw,
	}, nil
}

func (p *Pool) completeOpenAIChat(ctx context.Context, providerID, baseURL, modelID string, cred *ResolvedCredential, token string, req CompletionRequest) (*CompletionResult, error) {
	payload := map[string]any{
		"model":    modelID,
		"messages": req.Messages,
	}
	if req.MaxTokens > 0 {
		payload["max_tokens"] = req.MaxTokens
	}
	if req.Temperature != nil {
		payload["temperature"] = *req.Temperature
	}
	bodyBytes, _ := json.Marshal(payload)
	endpoint := strings.TrimRight(baseURL, "/") + "/chat/completions"
	hreq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, err
	}
	hreq.Header.Set("Content-Type", "application/json")
	if token != "" {
		hreq.Header.Set("Authorization", "Bearer "+token)
	}
	if custom, ok := p.Registry.Custom[providerID]; ok {
		for k, v := range custom.Headers {
			hreq.Header.Set(k, v)
		}
	}
	resp, err := p.HTTPClient.Do(hreq)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if resp.StatusCode == http.StatusTooManyRequests {
		p.MarkBlocked(cred, 60*time.Second)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("%s chat %d: %s", providerID, resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var parsed struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
		Usage struct {
			PromptTokens     int64 `json:"prompt_tokens"`
			CompletionTokens int64 `json:"completion_tokens"`
			TotalTokens      int64 `json:"total_tokens"`
		} `json:"usage"`
	}
	_ = json.Unmarshal(raw, &parsed)
	text := ""
	if len(parsed.Choices) > 0 {
		text = parsed.Choices[0].Message.Content
	}
	return &CompletionResult{
		Provider:         providerID,
		Model:            modelID,
		Text:             text,
		PromptTokens:     parsed.Usage.PromptTokens,
		CompletionTokens: parsed.Usage.CompletionTokens,
		TotalTokens:      parsed.Usage.TotalTokens,
		RawResponse:      raw,
	}, nil
}

func (p *Pool) completeGoogleGemini(ctx context.Context, providerID, baseURL, modelID string, cred *ResolvedCredential, token string, req CompletionRequest) (*CompletionResult, error) {
	var contents []map[string]any
	var sysParts []map[string]string
	for _, m := range req.Messages {
		if m.Role == "system" {
			sysParts = append(sysParts, map[string]string{"text": m.Content})
			continue
		}
		role := "user"
		if m.Role == "assistant" || m.Role == "model" {
			role = "model"
		}
		contents = append(contents, map[string]any{
			"role":  role,
			"parts": []map[string]string{{"text": m.Content}},
		})
	}
	payload := map[string]any{"contents": contents}
	if len(sysParts) > 0 {
		payload["systemInstruction"] = map[string]any{"parts": sysParts}
	}
	genCfg := map[string]any{}
	if req.MaxTokens > 0 {
		genCfg["maxOutputTokens"] = req.MaxTokens
	}
	if req.Temperature != nil {
		genCfg["temperature"] = *req.Temperature
	}
	if len(genCfg) > 0 {
		payload["generationConfig"] = genCfg
	}
	bodyBytes, _ := json.Marshal(payload)
	endpoint := fmt.Sprintf("%s/models/%s:generateContent", strings.TrimRight(baseURL, "/"), modelID)
	hreq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, err
	}
	hreq.Header.Set("Content-Type", "application/json")
	if token != "" {
		if custom, ok := p.Registry.Custom[providerID]; ok && custom.AuthHeader {
			hreq.Header.Set("Authorization", "Bearer "+token)
		} else {
			hreq.Header.Set("x-goog-api-key", token)
		}
	}
	if custom, ok := p.Registry.Custom[providerID]; ok {
		for k, v := range custom.Headers {
			hreq.Header.Set(k, v)
		}
	}
	resp, err := p.HTTPClient.Do(hreq)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if resp.StatusCode == http.StatusTooManyRequests {
		p.MarkBlocked(cred, 60*time.Second)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("%s gemini %d: %s", providerID, resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var parsed struct {
		Candidates []struct {
			Content struct {
				Parts []struct {
					Text string `json:"text"`
				} `json:"parts"`
			} `json:"content"`
		} `json:"candidates"`
		UsageMetadata struct {
			PromptTokenCount     int64 `json:"promptTokenCount"`
			CandidatesTokenCount int64 `json:"candidatesTokenCount"`
			TotalTokenCount      int64 `json:"totalTokenCount"`
		} `json:"usageMetadata"`
	}
	_ = json.Unmarshal(raw, &parsed)
	var sb strings.Builder
	if len(parsed.Candidates) > 0 {
		for _, pt := range parsed.Candidates[0].Content.Parts {
			sb.WriteString(pt.Text)
		}
	}
	return &CompletionResult{
		Provider:         providerID,
		Model:            modelID,
		Text:             sb.String(),
		PromptTokens:     parsed.UsageMetadata.PromptTokenCount,
		CompletionTokens: parsed.UsageMetadata.CandidatesTokenCount,
		TotalTokens:      parsed.UsageMetadata.TotalTokenCount,
		RawResponse:      raw,
	}, nil
}
