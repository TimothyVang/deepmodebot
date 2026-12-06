use crate::providers::omp_store::{Pool, ResolvedCredential};
use serde::{Deserialize, Serialize};
use serde_json::{json, Value};
use std::time::Duration;

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
pub struct ChatMessage {
    pub role: String,
    pub content: String,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
pub struct CompletionRequest {
    #[serde(default)]
    pub model: String,
    #[serde(default)]
    pub messages: Vec<ChatMessage>,
    #[serde(default, skip_serializing_if = "is_zero_i32")]
    pub max_tokens: i32,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub temperature: Option<f64>,
    #[serde(default)]
    pub stream: bool,
}

fn is_zero_i32(v: &i32) -> bool {
    *v == 0
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
pub struct CompletionResult {
    pub provider: String,
    pub model: String,
    pub text: String,
    pub prompt_tokens: i64,
    pub completion_tokens: i64,
    pub total_tokens: i64,
    #[serde(skip)]
    pub raw_response: Vec<u8>,
}

pub fn validate_model_id(model_id: &str) -> Result<(), String> {
    if model_id.is_empty()
        || model_id.starts_with('/')
        || model_id.contains("..")
        || model_id.contains('?')
        || model_id.contains('#')
        || model_id.contains('\\')
        || model_id.contains('%')
        || model_id.chars().any(|c| c.is_whitespace() || c.is_control())
        || model_id.split('/').any(|seg| seg.is_empty() || seg == ".")
    {
        return Err(format!("invalid model_id \"{model_id}\""));
    }
    Ok(())
}
impl Pool {
    pub fn parse_model_spec(&self, spec: &str) -> (String, String) {
        let spec = spec.trim();
        if let Some(idx) = spec.find('/') {
            if idx > 0 {
                let cand = &spec[..idx];
                if self.registry.has_provider(cand) {
                    return (cand.to_string(), spec[idx + 1..].to_string());
                }
            }
        }
        for (id, custom) in self.registry.all_custom() {
            for m in custom.models {
                if m.id == spec {
                    return (id, spec.to_string());
                }
            }
        }
        for s in self.list_summaries(true) {
            if !s.default_model.is_empty() || !spec.is_empty() {
                if spec.is_empty() {
                    return (s.id, s.default_model);
                }
                return (s.id, spec.to_string());
            }
        }
        ("openai".to_string(), spec.to_string())
    }

    pub async fn complete(&self, req: CompletionRequest) -> Result<CompletionResult, String> {
        let (provider_id, mut model_id) = self.parse_model_spec(&req.model);
        let (base_url, dialect, def_model) = self.registry.default_base_url_and_api(&provider_id);
        if model_id.is_empty() {
            model_id = def_model;
        }
        validate_model_id(&model_id)?;
        let cred = self.acquire(&provider_id).await?;
        if base_url.is_empty() {
            return Err(format!(
                "provider \"{provider_id}\" has no base URL configured"
            ));
        }

        if dialect == "anthropic-messages" || provider_id == "anthropic" {
            return self
                .complete_anthropic(&provider_id, &base_url, &model_id, &cred, &req)
                .await;
        }
        if dialect == "google-generative-ai"
            || provider_id == "google"
            || provider_id.contains("gemini")
        {
            return self
                .complete_google_gemini(&provider_id, &base_url, &model_id, &cred, &req)
                .await;
        }
        if dialect == "openai-responses" || dialect == "openai-codex-responses" {
            return self
                .complete_openai_responses(&provider_id, &base_url, &model_id, &cred, &req)
                .await;
        }
        self.complete_openai_chat(&provider_id, &base_url, &model_id, &cred, &req)
            .await
    }

    async fn complete_anthropic(
        &self,
        provider_id: &str,
        base_url: &str,
        model_id: &str,
        cred: &ResolvedCredential,
        req: &CompletionRequest,
    ) -> Result<CompletionResult, String> {
        let mut sys_parts = Vec::new();
        let mut msgs = Vec::with_capacity(req.messages.len());
        for m in &req.messages {
            if m.role == "system" {
                sys_parts.push(m.content.as_str());
                continue;
            }
            let role = if m.role == "user" || m.role == "assistant" {
                m.role.as_str()
            } else {
                "user"
            };
            msgs.push(json!({"role": role, "content": m.content}));
        }
        let max_tok = if req.max_tokens > 0 {
            req.max_tokens
        } else {
            2048
        };
        let mut payload = json!({
            "model": model_id,
            "max_tokens": max_tok,
            "messages": msgs,
        });
        if !sys_parts.is_empty() {
            payload["system"] = json!(sys_parts.join("\n\n"));
        }
        if let Some(temp) = req.temperature {
            payload["temperature"] = json!(temp);
        }
        let endpoint = format!("{}/v1/messages", base_url.trim_end_matches('/'));
        let mut hreq = self
            .http_client
            .post(&endpoint)
            .header("Content-Type", "application/json")
            .header("anthropic-version", "2023-06-01")
            .json(&payload);
        if cred.credential_type == "oauth" {
            hreq = hreq
                .header("Authorization", format!("Bearer {}", cred.bearer_token()))
                .header("anthropic-beta", "oauth-2025-04-20");
        } else {
            hreq = hreq.header("x-api-key", cred.bearer_token());
        }
        let resp = hreq.send().await.map_err(|e| e.to_string())?;
        let status = resp.status();
        let raw = resp.bytes().await.unwrap_or_default().to_vec();
        if status.as_u16() == 429 {
            self.mark_blocked(cred, Duration::from_secs(60));
        }
        if !status.is_success() {
            return Err(format!(
                "anthropic {}: {}",
                status.as_u16(),
                String::from_utf8_lossy(&raw).trim()
            ));
        }
        let parsed: Value = serde_json::from_slice(&raw).unwrap_or(Value::Null);
        let mut text = String::new();
        if let Some(arr) = parsed.get("content").and_then(|v| v.as_array()) {
            for c in arr {
                if let Some(t) = c.get("text").and_then(|v| v.as_str()) {
                    text.push_str(t);
                }
            }
        }
        let in_tok = parsed
            .pointer("/usage/input_tokens")
            .and_then(|v| v.as_i64())
            .unwrap_or(0);
        let out_tok = parsed
            .pointer("/usage/output_tokens")
            .and_then(|v| v.as_i64())
            .unwrap_or(0);
        Ok(CompletionResult {
            provider: provider_id.to_string(),
            model: model_id.to_string(),
            text,
            prompt_tokens: in_tok,
            completion_tokens: out_tok,
            total_tokens: in_tok + out_tok,
            raw_response: raw,
        })
    }

    async fn complete_openai_responses(
        &self,
        provider_id: &str,
        base_url: &str,
        model_id: &str,
        cred: &ResolvedCredential,
        req: &CompletionRequest,
    ) -> Result<CompletionResult, String> {
        let input: Vec<Value> = req
            .messages
            .iter()
            .map(|m| json!({"role": m.role, "content": m.content}))
            .collect();
        let mut payload = json!({
            "model": model_id,
            "input": input,
        });
        if req.max_tokens > 0 {
            payload["max_output_tokens"] = json!(req.max_tokens);
        }
        if let Some(temp) = req.temperature {
            payload["temperature"] = json!(temp);
        }
        let endpoint = format!("{}/responses", base_url.trim_end_matches('/'));
        let mut hreq = self
            .http_client
            .post(&endpoint)
            .header("Content-Type", "application/json")
            .json(&payload);
        let token = cred.bearer_token();
        if !token.is_empty() {
            hreq = hreq.header("Authorization", format!("Bearer {token}"));
        }
        if let Some(custom) = self.registry.get_custom(provider_id) {
            for (k, v) in custom.headers {
                hreq = hreq.header(k, v);
            }
        }
        let resp = hreq.send().await.map_err(|e| e.to_string())?;
        let status = resp.status();
        let raw = resp.bytes().await.unwrap_or_default().to_vec();
        if status.as_u16() == 429 {
            self.mark_blocked(cred, Duration::from_secs(60));
        }
        if !status.is_success() {
            return Err(format!(
                "{provider_id} responses {}: {}",
                status.as_u16(),
                String::from_utf8_lossy(&raw).trim()
            ));
        }
        let parsed: Value = serde_json::from_slice(&raw).unwrap_or(Value::Null);
        let mut text = parsed
            .get("output_text")
            .and_then(|v| v.as_str())
            .unwrap_or("")
            .to_string();
        if text.is_empty() {
            if let Some(outs) = parsed.get("output").and_then(|v| v.as_array()) {
                for o in outs {
                    if let Some(cs) = o.get("content").and_then(|v| v.as_array()) {
                        for c in cs {
                            if let Some(t) = c.get("text").and_then(|v| v.as_str()) {
                                text.push_str(t);
                            }
                        }
                    }
                }
            }
        }
        let in_tok = parsed
            .pointer("/usage/input_tokens")
            .and_then(|v| v.as_i64())
            .unwrap_or(0);
        let out_tok = parsed
            .pointer("/usage/output_tokens")
            .and_then(|v| v.as_i64())
            .unwrap_or(0);
        let mut tot = parsed
            .pointer("/usage/total_tokens")
            .and_then(|v| v.as_i64())
            .unwrap_or(0);
        if tot == 0 {
            tot = in_tok + out_tok;
        }
        Ok(CompletionResult {
            provider: provider_id.to_string(),
            model: model_id.to_string(),
            text,
            prompt_tokens: in_tok,
            completion_tokens: out_tok,
            total_tokens: tot,
            raw_response: raw,
        })
    }

    async fn complete_openai_chat(
        &self,
        provider_id: &str,
        base_url: &str,
        model_id: &str,
        cred: &ResolvedCredential,
        req: &CompletionRequest,
    ) -> Result<CompletionResult, String> {
        let mut payload = json!({
            "model": model_id,
            "messages": req.messages,
        });
        if req.max_tokens > 0 {
            payload["max_tokens"] = json!(req.max_tokens);
        }
        if let Some(temp) = req.temperature {
            payload["temperature"] = json!(temp);
        }
        let endpoint = format!("{}/chat/completions", base_url.trim_end_matches('/'));
        let mut hreq = self
            .http_client
            .post(&endpoint)
            .header("Content-Type", "application/json")
            .json(&payload);
        let token = cred.bearer_token();
        if !token.is_empty() {
            hreq = hreq.header("Authorization", format!("Bearer {token}"));
        }
        if let Some(custom) = self.registry.get_custom(provider_id) {
            for (k, v) in custom.headers {
                hreq = hreq.header(k, v);
            }
        }
        let resp = hreq.send().await.map_err(|e| e.to_string())?;
        let status = resp.status();
        let raw = resp.bytes().await.unwrap_or_default().to_vec();
        if status.as_u16() == 429 {
            self.mark_blocked(cred, Duration::from_secs(60));
        }
        if !status.is_success() {
            return Err(format!(
                "{provider_id} chat {}: {}",
                status.as_u16(),
                String::from_utf8_lossy(&raw).trim()
            ));
        }
        let parsed: Value = serde_json::from_slice(&raw).unwrap_or(Value::Null);
        let text = parsed
            .pointer("/choices/0/message/content")
            .and_then(|v| v.as_str())
            .unwrap_or("")
            .to_string();
        let p_tok = parsed
            .pointer("/usage/prompt_tokens")
            .and_then(|v| v.as_i64())
            .unwrap_or(0);
        let c_tok = parsed
            .pointer("/usage/completion_tokens")
            .and_then(|v| v.as_i64())
            .unwrap_or(0);
        let t_tok = parsed
            .pointer("/usage/total_tokens")
            .and_then(|v| v.as_i64())
            .unwrap_or(p_tok + c_tok);
        Ok(CompletionResult {
            provider: provider_id.to_string(),
            model: model_id.to_string(),
            text,
            prompt_tokens: p_tok,
            completion_tokens: c_tok,
            total_tokens: t_tok,
            raw_response: raw,
        })
    }

    async fn complete_google_gemini(
        &self,
        provider_id: &str,
        base_url: &str,
        model_id: &str,
        cred: &ResolvedCredential,
        req: &CompletionRequest,
    ) -> Result<CompletionResult, String> {
        let mut contents = Vec::new();
        let mut sys_parts = Vec::new();
        for m in &req.messages {
            if m.role == "system" {
                sys_parts.push(json!({"text": m.content}));
                continue;
            }
            let role = if m.role == "assistant" || m.role == "model" {
                "model"
            } else {
                "user"
            };
            contents.push(json!({
                "role": role,
                "parts": [{"text": m.content}],
            }));
        }
        let mut payload = json!({"contents": contents});
        if !sys_parts.is_empty() {
            payload["systemInstruction"] = json!({"parts": sys_parts});
        }
        let mut gen_cfg = serde_json::Map::new();
        if req.max_tokens > 0 {
            gen_cfg.insert("maxOutputTokens".into(), json!(req.max_tokens));
        }
        if let Some(temp) = req.temperature {
            gen_cfg.insert("temperature".into(), json!(temp));
        }
        if !gen_cfg.is_empty() {
            payload["generationConfig"] = Value::Object(gen_cfg);
        }
        validate_model_id(model_id)?;
        let endpoint = format!(
            "{}/models/{}:generateContent",
            base_url.trim_end_matches('/'),
            model_id
        );
        let mut hreq = self
            .http_client
            .post(&endpoint)
            .header("Content-Type", "application/json")
            .json(&payload);
        let token = cred.bearer_token();
        let custom_opt = self.registry.get_custom(provider_id);
        if !token.is_empty() {
            if custom_opt.as_ref().map(|c| c.auth_header).unwrap_or(false) {
                hreq = hreq.header("Authorization", format!("Bearer {token}"));
            } else {
                hreq = hreq.header("x-goog-api-key", token);
            }
        }
        if let Some(custom) = custom_opt {
            for (k, v) in custom.headers {
                hreq = hreq.header(k, v);
            }
        }
        let resp = hreq.send().await.map_err(|e| e.to_string())?;
        let status = resp.status();
        let raw = resp.bytes().await.unwrap_or_default().to_vec();
        if status.as_u16() == 429 {
            self.mark_blocked(cred, Duration::from_secs(60));
        }
        if !status.is_success() {
            return Err(format!(
                "{provider_id} gemini {}: {}",
                status.as_u16(),
                String::from_utf8_lossy(&raw).trim()
            ));
        }
        let parsed: Value = serde_json::from_slice(&raw).unwrap_or(Value::Null);
        let mut text = String::new();
        if let Some(parts) = parsed
            .pointer("/candidates/0/content/parts")
            .and_then(|v| v.as_array())
        {
            for pt in parts {
                if let Some(t) = pt.get("text").and_then(|v| v.as_str()) {
                    text.push_str(t);
                }
            }
        }
        let p_tok = parsed
            .pointer("/usageMetadata/promptTokenCount")
            .and_then(|v| v.as_i64())
            .unwrap_or(0);
        let c_tok = parsed
            .pointer("/usageMetadata/candidatesTokenCount")
            .and_then(|v| v.as_i64())
            .unwrap_or(0);
        let t_tok = parsed
            .pointer("/usageMetadata/totalTokenCount")
            .and_then(|v| v.as_i64())
            .unwrap_or(p_tok + c_tok);
        Ok(CompletionResult {
            provider: provider_id.to_string(),
            model: model_id.to_string(),
            text,
            prompt_tokens: p_tok,
            completion_tokens: c_tok,
            total_tokens: t_tok,
            raw_response: raw,
        })
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::providers::Registry;
    use std::sync::Arc;

    #[test]
    fn validate_model_id_accepts_valid_and_rejects_injection() {
        for ok in [
            "gpt-4o",
            "claude-sonnet-4-5-20250929",
            "gemini-2.5-pro",
            "meta-llama/llama-3.3-70b-instruct",
            "anthropic.claude-3-5-sonnet-20241022-v2:0",
            "llama3.2:latest",
        ] {
            assert!(validate_model_id(ok).is_ok(), "expected valid model_id: {ok}");
        }
        for bad in [
            "",
            "../secret",
            "models/../v1/other",
            "gemini..pro",
            "gemini-2.5-pro?key=leak",
            "gemini-2.5-pro#frag",
            "/gemini-2.5-pro",
            "gemini-2.5-pro/",
            "foo//bar",
            "./gemini",
            "foo/./bar",
            "gemini 2.5",
            "gemini\t2.5",
            "gemini\n2.5",
            "gemini\r\nHost: evil",
            "gemini\0pro",
            "gemini\x1fpro",
            "foo\\bar",
            "gemini%2f..%2fadmin",
        ] {
            assert!(validate_model_id(bad).is_err(), "expected invalid model_id: {bad:?}");
        }
    }

    #[tokio::test]
    async fn complete_rejects_malicious_model_id_before_request() {
        let reg = Arc::new(Registry::load("").unwrap());
        let pool = Pool::new(reg, None, "", reqwest::Client::new());
        for bad in [
            "google/../v1/models",
            "google/gemini-2.5-pro?alt=json",
            "google/gemini-2.5-pro#frag",
            "google//leading-slash",
            "google/bad model",
            "google/bad\x07ctrl",
        ] {
            let err = pool
                .complete(CompletionRequest {
                    model: bad.to_string(),
                    messages: vec![ChatMessage {
                        role: "user".to_string(),
                        content: "hi".to_string(),
                    }],
                    ..Default::default()
                })
                .await
                .expect_err("malicious model_id must be rejected");
            assert!(
                err.contains("invalid model_id"),
                "expected invalid model_id error for {bad:?}, got: {err}"
            );
        }
    }
}
