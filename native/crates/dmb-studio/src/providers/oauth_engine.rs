use crate::providers::omp_store::{CredentialData, Pool};
use crate::providers::registry::{
    resolve_opt_str, AuthProviderRule, CredentialMapping, FieldSelector, TokenRequestSpec,
};
use crate::store::LocalCredential;
use base64::Engine as _;
use chrono::{DateTime, Utc};
use rand::RngCore;
use serde::{Deserialize, Serialize};
use serde_json::Value;
use sha2::{Digest, Sha256};
use std::collections::HashMap;
use std::sync::{Arc, Mutex};
use std::time::Duration;
use tokio::io::{AsyncReadExt, AsyncWriteExt};
use tokio::net::TcpListener;
use tokio::sync::oneshot;
use url::Url;

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct OAuthSession {
    pub session_id: String,
    pub provider_id: String,
    pub provider_name: String,
    pub flow_kind: String,
    pub auth_url: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub user_code: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub instructions: String,
    pub status: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub error: String,
    pub created_at: DateTime<Utc>,
}

struct SessionState {
    pub public: OAuthSession,
    pub state: String,
    pub verifier: String,
    pub redirect_uri: String,
    pub shutdown: Option<oneshot::Sender<()>>,
}

pub struct OAuthManager {
    pool: Arc<Pool>,
    sessions: Arc<Mutex<HashMap<String, SessionState>>>,
}

fn generate_pkce() -> (String, String) {
    let mut buf = [0u8; 32];
    rand::thread_rng().fill_bytes(&mut buf);
    let verifier = base64::engine::general_purpose::URL_SAFE_NO_PAD.encode(buf);
    let sum = Sha256::digest(verifier.as_bytes());
    let challenge = base64::engine::general_purpose::URL_SAFE_NO_PAD.encode(sum);
    (verifier, challenge)
}

impl OAuthManager {
    pub fn new(pool: Arc<Pool>) -> Self {
        Self {
            pool,
            sessions: Arc::new(Mutex::new(HashMap::new())),
        }
    }

    pub fn get(&self, id: &str) -> Option<OAuthSession> {
        self.sessions
            .lock()
            .unwrap_or_else(|e| e.into_inner())
            .get(id)
            .map(|s| s.public.clone())
    }

    fn prune_sessions_locked(sessions: &mut HashMap<String, SessionState>) -> Result<(), String> {
        let cutoff = Utc::now() - chrono::Duration::minutes(15);
        let expired: Vec<String> = sessions
            .iter()
            .filter(|(_, s)| s.public.created_at < cutoff)
            .map(|(k, _)| k.clone())
            .collect();
        for k in expired {
            if let Some(mut s) = sessions.remove(&k) {
                if let Some(tx) = s.shutdown.take() {
                    let _ = tx.send(());
                }
            }
        }
        let active = sessions
            .values()
            .filter(|s| s.public.status == "pending")
            .count();
        if active >= 32 {
            return Err("too many concurrent pending oauth sessions".to_string());
        }
        Ok(())
    }

    pub async fn start_login(&self, provider_id: &str) -> Result<OAuthSession, String> {
        let Some(rule) = self.pool.registry.get_rule(provider_id) else {
            return Err(format!("unknown provider \"{provider_id}\""));
        };
        let Some(lr) = rule.login.clone() else {
            return Err(format!(
                "provider \"{provider_id}\" has no login flow configured"
            ));
        };
        match lr.kind.as_str() {
            "oauth-code" => self.start_oauth_code(rule).await,
            "device-code" => self.start_device_code(rule).await,
            other => Err(format!(
                "provider \"{provider_id}\" uses login kind \"{other}\" (use API key or native CLI login)"
            )),
        }
    }

    async fn start_oauth_code(&self, rule: AuthProviderRule) -> Result<OAuthSession, String> {
        let lr = rule.login.as_ref().ok_or("missing login rule")?;
        let client_id = resolve_opt_str(lr.client_id.as_ref());
        let auth_url_str = resolve_opt_str(lr.authorize_url.as_ref());
        if client_id.is_empty() || auth_url_str.is_empty() {
            return Err(format!(
                "provider \"{}\" missing clientId or authorizeUrl",
                rule.id
            ));
        }
        let (verifier, challenge) = generate_pkce();
        let state = dmb_core::crypto::random_hex(16);

        let mut cb_host = "127.0.0.1".to_string();
        let mut cb_port: u16 = 0;
        let mut cb_path = "/callback".to_string();
        let mut redirect_uri = String::new();
        let mut port_fallback = true;
        let mut manual_only = false;
        if let Some(cb) = &lr.callback {
            if !cb.hostname.is_empty() {
                cb_host = cb.hostname.clone();
            }
            if cb.port > 0 {
                cb_port = cb.port;
            }
            if !cb.path.is_empty() {
                cb_path = cb.path.clone();
            }
            if let Some(pf) = cb.port_fallback {
                port_fallback = pf;
            }
            manual_only = cb.manual_only;
            if let Some(ruri) = &cb.redirect_uri {
                redirect_uri = ruri.resolve();
            }
        }

        let mut listener: Option<TcpListener> = None;
        if !manual_only {
            let addr = format!("{cb_host}:{cb_port}");
            match TcpListener::bind(&addr).await {
                Ok(ln) => listener = Some(ln),
                Err(e) => {
                    if port_fallback {
                        match TcpListener::bind(format!("{cb_host}:0")).await {
                            Ok(ln) => listener = Some(ln),
                            Err(e2) if redirect_uri.is_empty() => {
                                return Err(format!("bind oauth callback listener on {addr}: {e2}"));
                            }
                            Err(_) => {}
                        }
                    } else if redirect_uri.is_empty() {
                        return Err(format!("bind oauth callback listener on {addr}: {e}"));
                    }
                }
            }
        }

        if redirect_uri.is_empty() {
            if let Some(ln) = &listener {
                if let Ok(local_addr) = ln.local_addr() {
                    let host_for_uri = if cb_host == "127.0.0.1"
                        && lr.callback.as_ref().map(|c| c.hostname.is_empty()).unwrap_or(false)
                    {
                        "localhost"
                    } else {
                        cb_host.as_str()
                    };
                    redirect_uri = format!("http://{}:{}{}", host_for_uri, local_addr.port(), cb_path);
                }
            }
        }

        let mut u = Url::parse(&auth_url_str).map_err(|e| format!("invalid authorizeUrl: {e}"))?;
        {
            let mut q = u.query_pairs_mut();
            q.append_pair("response_type", "code");
            q.append_pair("client_id", &client_id);
            if !redirect_uri.is_empty() {
                q.append_pair("redirect_uri", &redirect_uri);
            }
            if !lr.scopes.is_empty() {
                let sep = if lr.scope_separator.is_empty() {
                    " "
                } else {
                    &lr.scope_separator
                };
                q.append_pair("scope", &lr.scopes.join(sep));
            }
            if lr.pkce {
                q.append_pair("code_challenge", &challenge);
                q.append_pair("code_challenge_method", "S256");
            }
            q.append_pair("state", &state);
            let mut extra_keys: Vec<&String> = lr.authorize_params.keys().collect();
            extra_keys.sort();
            for k in extra_keys {
                q.append_pair(k, &lr.authorize_params[k]);
            }
        }

        let (shutdown_tx, mut shutdown_rx) = oneshot::channel::<()>();
        let session_id = dmb_core::crypto::random_hex(12);
        let pub_sess = OAuthSession {
            session_id: session_id.clone(),
            provider_id: rule.id.clone(),
            provider_name: rule.name.clone(),
            flow_kind: "oauth-code".to_string(),
            auth_url: u.to_string(),
            user_code: String::new(),
            instructions: lr.instructions.clone(),
            status: "pending".to_string(),
            error: String::new(),
            created_at: Utc::now(),
        };

        {
            let mut sessions = self.sessions.lock().unwrap_or_else(|e| e.into_inner());
            Self::prune_sessions_locked(&mut sessions)?;
            sessions.insert(
                session_id.clone(),
                SessionState {
                    public: pub_sess.clone(),
                    state: state.clone(),
                    verifier: verifier.clone(),
                    redirect_uri: redirect_uri.clone(),
                    shutdown: Some(shutdown_tx),
                },
            );
        }

        if let Some(ln) = listener {
            let pool = self.pool.clone();
            let sessions = self.sessions.clone();
            let sid = session_id.clone();
            let expected_path = cb_path.clone();
            let expected_state = state.clone();
            let verifier_clone = verifier.clone();
            let redirect_clone = redirect_uri.clone();
            let rule_clone = rule.clone();
            tokio::spawn(async move {
                let deadline = tokio::time::sleep(Duration::from_secs(600));
                tokio::pin!(deadline);
                loop {
                    tokio::select! {
                        _ = &mut deadline => {
                            fail_session_map(&sessions, &sid, "oauth login timed out");
                            break;
                        }
                        _ = &mut shutdown_rx => {
                            break;
                        }
                        res = ln.accept() => {
                            let Ok((mut stream, _)) = res else { break; };
                            let mut buf = vec![0u8; 8192];
                            let n = match tokio::time::timeout(
                                Duration::from_secs(5),
                                stream.read(&mut buf),
                            )
                            .await
                            {
                                Ok(Ok(n)) if n > 0 => n,
                                _ => continue,
                            };
                            let req_str = String::from_utf8_lossy(&buf[..n]);
                            let code = match parse_oauth_callback_request(
                                &req_str,
                                &expected_path,
                                &expected_state,
                            ) {
                                OAuthCallbackOutcome::Code(c) => c,
                                OAuthCallbackOutcome::Error(msg) => {
                                    fail_session_map(&sessions, &sid, &msg);
                                    let _ = tokio::time::timeout(
                                        Duration::from_secs(5),
                                        write_http_resp(
                                            &mut stream,
                                            400,
                                            "text/plain",
                                            "Deepmode OAuth failed. You may close this window.",
                                        ),
                                    )
                                    .await;
                                    break;
                                }
                                OAuthCallbackOutcome::NotFound => {
                                    let _ = tokio::time::timeout(
                                        Duration::from_secs(5),
                                        write_http_resp(&mut stream, 404, "text/plain", "Not found"),
                                    )
                                    .await;
                                    continue;
                                }
                                OAuthCallbackOutcome::BadRequest(msg) => {
                                    let _ = tokio::time::timeout(
                                        Duration::from_secs(5),
                                        write_http_resp(&mut stream, 400, "text/plain", msg),
                                    )
                                    .await;
                                    continue;
                                }
                            };
                            match exchange_code_inner(&pool, &rule_clone, &expected_state, &verifier_clone, &redirect_clone, &code).await {
                                Ok(()) => {
                                    mark_complete_map(&sessions, &sid);
                                    let _ = write_http_resp(
                                        &mut stream,
                                        200,
                                        "text/html; charset=utf-8",
                                        "<html><body style='font-family:sans-serif;background:#0d1117;color:#e6edf3;padding:2rem'><h2>Connected to Deepmode Studio</h2><p>You can close this tab and return to Deepmode Studio.</p></body></html>",
                                    ).await;
                                    break;
                                }
                                Err(e) => {
                                    fail_session_map(&sessions, &sid, &e);
                                    let _ = write_http_resp(&mut stream, 500, "text/plain", &format!("Token exchange failed: {e}")).await;
                                    break;
                                }
                            }
                        }
                    }
                }
            });
        }

        Ok(pub_sess)
    }

    pub async fn complete_manual_code(
        &self,
        session_id: &str,
        pasted: &str,
    ) -> Result<(), String> {
        let (provider_id, state, verifier, redirect_uri) = {
            let sessions = self.sessions.lock().unwrap_or_else(|e| e.into_inner());
            let Some(s) = sessions.get(session_id) else {
                return Err(format!("oauth session \"{session_id}\" not found"));
            };
            if s.public.status != "pending" && s.public.status != "awaiting" {
                return Err(format!(
                    "oauth session \"{session_id}\" is not pending/awaiting (status: {})",
                    s.public.status
                ));
            }
            (
                s.public.provider_id.clone(),
                s.state.clone(),
                s.verifier.clone(),
                s.redirect_uri.clone(),
            )
        };
        let rule = self
            .pool
            .registry
            .get_rule(&provider_id)
            .ok_or_else(|| format!("unknown provider \"{provider_id}\""))?;

        let code = parse_and_verify_manual_code(pasted, &state)?;
        exchange_code_inner(&self.pool, &rule, &state, &verifier, &redirect_uri, &code).await?;
        mark_complete_map(&self.sessions, session_id);
        Ok(())
    }

    async fn start_device_code(&self, rule: AuthProviderRule) -> Result<OAuthSession, String> {
        let lr = rule.login.as_ref().ok_or("missing login rule")?;
        let device_spec = lr
            .device
            .as_ref()
            .ok_or_else(|| format!("provider \"{}\" missing device/token spec", rule.id))?;
        let token_spec = lr
            .token
            .as_ref()
            .ok_or_else(|| format!("provider \"{}\" missing device/token spec", rule.id))?
            .clone();

        let client_id = resolve_opt_str(lr.client_id.as_ref());
        let base = resolve_opt_str(lr.base_url.as_ref())
            .trim_end_matches('/')
            .to_string();
        let scope = lr.scopes.join(" ");

        let mut vars = HashMap::new();
        vars.insert("client_id".to_string(), client_id.clone());
        vars.insert("base".to_string(), base.clone());
        vars.insert("scope".to_string(), scope.clone());

        let mut params = HashMap::new();
        params.insert("client_id".to_string(), client_id.clone());
        if !scope.is_empty() {
            params.insert("scope".to_string(), scope);
        }

        let resp_map = self
            .pool
            .post_token_request(device_spec, &params, &vars)
            .await?;

        let mut user_code_path = "user_code";
        let mut dev_code_path = "device_code";
        let mut uri_path = "verification_uri";
        let mut uri_complete_path = "verification_uri_complete";
        let mut interval_path = "interval";
        if let Some(r) = &lr.response {
            if !r.user_code.is_empty() {
                user_code_path = &r.user_code;
            }
            if !r.device_code.is_empty() {
                dev_code_path = &r.device_code;
            }
            if !r.verification_uri.is_empty() {
                uri_path = &r.verification_uri;
            }
            if !r.verification_uri_complete.is_empty() {
                uri_complete_path = &r.verification_uri_complete;
            }
            if !r.interval.is_empty() {
                interval_path = &r.interval;
            }
        }

        let user_code = json_string_path(&resp_map, user_code_path);
        let device_code = json_string_path(&resp_map, dev_code_path);
        let mut verify_uri = json_string_path(&resp_map, uri_complete_path);
        if verify_uri.is_empty() {
            verify_uri = json_string_path(&resp_map, uri_path);
        }
        let mut interval_sec = json_f64_path(&resp_map, interval_path) as u64;
        if interval_sec < 2 {
            interval_sec = 5;
        }

        let mut tpl_vars = HashMap::new();
        tpl_vars.insert("user_code".to_string(), user_code.clone());
        let (shutdown_tx, mut shutdown_rx) = oneshot::channel::<()>();
        let session_id = dmb_core::crypto::random_hex(12);
        let pub_sess = OAuthSession {
            session_id: session_id.clone(),
            provider_id: rule.id.clone(),
            provider_name: rule.name.clone(),
            flow_kind: "device-code".to_string(),
            auth_url: verify_uri,
            user_code,
            instructions: apply_template(&lr.instructions, &tpl_vars),
            status: "pending".to_string(),
            error: String::new(),
            created_at: Utc::now(),
        };

        {
            let mut sessions = self.sessions.lock().unwrap_or_else(|e| e.into_inner());
            Self::prune_sessions_locked(&mut sessions)?;
            sessions.insert(
                session_id.clone(),
                SessionState {
                    public: pub_sess.clone(),
                    state: String::new(),
                    verifier: String::new(),
                    redirect_uri: String::new(),
                    shutdown: Some(shutdown_tx),
                },
            );
        }

        let pool = self.pool.clone();
        let sessions = self.sessions.clone();
        let sid = session_id.clone();
        let cred_spec = lr.credential.clone();
        let target_provider = if rule.store_credentials_as.is_empty() {
            rule.id.clone()
        } else {
            rule.store_credentials_as.clone()
        };

        tokio::spawn(async move {
            let deadline = tokio::time::Instant::now() + Duration::from_secs(600);
            let mut step_secs = interval_sec;
            loop {
                let sleep = tokio::time::sleep(Duration::from_secs(step_secs));
                tokio::select! {
                    _ = tokio::time::sleep_until(deadline) => {
                        fail_session_map(&sessions, &sid, "device authorization timed out");
                        return;
                    }
                    _ = &mut shutdown_rx => {
                        return;
                    }
                    _ = sleep => {
                        let mut poll_vars = HashMap::new();
                        poll_vars.insert("client_id".to_string(), client_id.clone());
                        poll_vars.insert("base".to_string(), base.clone());
                        poll_vars.insert("device_code".to_string(), device_code.clone());

                        let mut poll_params = HashMap::new();
                        poll_params.insert("grant_type".to_string(), "urn:ietf:params:oauth:grant-type:device_code".to_string());
                        poll_params.insert("client_id".to_string(), client_id.clone());
                        poll_params.insert("device_code".to_string(), device_code.clone());

                        match pool.post_token_request(&token_spec, &poll_params, &poll_vars).await {
                            Err(e) => {
                                if e.contains("slow_down") {
                                    step_secs += 5;
                                    continue;
                                }
                                if e.contains("authorization_pending") {
                                    continue;
                                }
                                fail_session_map(&sessions, &sid, &e);
                                return;
                            }
                            Ok(body) => {
                                let err_code = json_string_path(&body, "error");
                                if !err_code.is_empty() {
                                    if err_code == "slow_down" {
                                        step_secs += 5;
                                        continue;
                                    }
                                    if err_code == "authorization_pending" {
                                        continue;
                                    }
                                    fail_session_map(&sessions, &sid, &err_code);
                                    return;
                                }
                                let cred = map_credential_json(
                                    cred_spec.as_ref(),
                                    &body,
                                    CredentialData {
                                        cred_type: "oauth".to_string(),
                                        ..Default::default()
                                    },
                                );
                                if let Err(e) = persist_credential(&pool, &target_provider, "oauth", &cred) {
                                    fail_session_map(&sessions, &sid, &e);
                                    return;
                                }
                                mark_complete_map(&sessions, &sid);
                                return;
                            }
                        }
                    }
                }
            }
        });

        Ok(pub_sess)
    }

    pub fn save_api_key(&self, provider_id: &str, api_key: &str) -> Result<(), String> {
        let key = api_key.trim();
        if key.is_empty() {
            return Err("api_key is required".to_string());
        }
        persist_credential(
            &self.pool,
            provider_id,
            "api_key",
            &CredentialData {
                cred_type: "api_key".to_string(),
                key: key.to_string(),
                ..Default::default()
            },
        )
    }
}

async fn write_http_resp(
    stream: &mut tokio::net::TcpStream,
    status: u16,
    content_type: &str,
    body: &str,
) -> std::io::Result<()> {
    let reason = match status {
        200 => "OK",
        400 => "Bad Request",
        404 => "Not Found",
        _ => "Internal Server Error",
    };
    let resp = format!(
        "HTTP/1.1 {status} {reason}\r\nContent-Type: {content_type}\r\nContent-Length: {}\r\nConnection: close\r\n\r\n{body}",
        body.len()
    );
    stream.write_all(resp.as_bytes()).await?;
    stream.flush().await
}

fn mark_complete_map(sessions: &Mutex<HashMap<String, SessionState>>, sid: &str) {
    let mut map = sessions.lock().unwrap_or_else(|e| e.into_inner());
    if let Some(s) = map.get_mut(sid) {
        s.public.status = "complete".to_string();
        if let Some(tx) = s.shutdown.take() {
            let _ = tx.send(());
        }
    }
}

fn fail_session_map(sessions: &Mutex<HashMap<String, SessionState>>, sid: &str, msg: &str) {
    let mut map = sessions.lock().unwrap_or_else(|e| e.into_inner());
    if let Some(s) = map.get_mut(sid) {
        if s.public.status == "pending" {
            s.public.status = "error".to_string();
            s.public.error = msg.to_string();
        }
        if let Some(tx) = s.shutdown.take() {
            let _ = tx.send(());
        }
    }
}

fn persist_credential(
    pool: &Pool,
    provider_id: &str,
    cred_type: &str,
    cred: &CredentialData,
) -> Result<(), String> {
    let db = pool
        .studio_db
        .as_ref()
        .ok_or_else(|| "studio database unavailable".to_string())?;
    let val = serde_json::to_value(cred).map_err(|e| format!("marshal cred: {e}"))?;
    let identity = if !cred.email.is_empty() {
        cred.email.clone()
    } else {
        cred.account_id.clone()
    };
    let mut rec = LocalCredential {
        provider: provider_id.to_string(),
        credential_type: cred_type.to_string(),
        data: val,
        identity_key: identity,
        ..Default::default()
    };
    db.save_local_credential(&mut rec)
}

async fn exchange_code_inner(
    pool: &Pool,
    rule: &AuthProviderRule,
    state: &str,
    verifier: &str,
    redirect_uri: &str,
    code: &str,
) -> Result<(), String> {
    let lr = rule.login.as_ref().ok_or("missing login rule")?;
    let token_spec = lr
        .token
        .as_ref()
        .filter(|t| t.url.is_some())
        .ok_or("missing token endpoint in provider rule")?;

    let client_id = resolve_opt_str(lr.client_id.as_ref());
    let client_secret = resolve_opt_str(lr.client_secret.as_ref());
    let base = resolve_opt_str(lr.base_url.as_ref())
        .trim_end_matches('/')
        .to_string();

    let mut vars = HashMap::new();
    vars.insert("code".to_string(), code.to_string());
    vars.insert("state".to_string(), state.to_string());
    vars.insert("code_verifier".to_string(), verifier.to_string());
    vars.insert("redirect_uri".to_string(), redirect_uri.to_string());
    vars.insert("client_id".to_string(), client_id.clone());
    vars.insert("client_secret".to_string(), client_secret.clone());
    vars.insert("base".to_string(), base);

    let mut params = HashMap::new();
    params.insert("grant_type".to_string(), "authorization_code".to_string());
    params.insert("code".to_string(), code.to_string());
    params.insert("client_id".to_string(), client_id);
    params.insert("redirect_uri".to_string(), redirect_uri.to_string());
    if !client_secret.is_empty() {
        params.insert("client_secret".to_string(), client_secret);
    }
    if lr.pkce {
        params.insert("code_verifier".to_string(), verifier.to_string());
    }
    for (k, v) in &token_spec.params {
        params.insert(k.clone(), apply_template(v, &vars));
    }

    let body_map = pool.post_token_request(token_spec, &params, &vars).await?;
    let mut cred = map_credential_json(
        lr.credential.as_ref(),
        &body_map,
        CredentialData {
            cred_type: "oauth".to_string(),
            ..Default::default()
        },
    );
    if let Some(ui) = &lr.userinfo {
        if !ui.url.is_empty() && !cred.access.is_empty() && cred.email.is_empty() {
            if let Some(email) = pool
                .fetch_userinfo_email(&ui.url, &ui.email, &cred.access)
                .await
            {
                cred.email = email;
            }
        }
    }
    let target = if rule.store_credentials_as.is_empty() {
        rule.id.as_str()
    } else {
        rule.store_credentials_as.as_str()
    };
    persist_credential(pool, target, "oauth", &cred)
}

impl Pool {
    pub async fn refresh_oauth(
        &self,
        provider_id: &str,
        cur: CredentialData,
        reason: &str,
    ) -> Result<CredentialData, String> {
        let Some(rule) = self.registry.get_rule(provider_id) else {
            return Err(format!(
                "provider \"{provider_id}\" has no declarative token refresh rule"
            ));
        };
        let Some(rr) = rule.refresh.as_ref() else {
            return Err(format!(
                "provider \"{provider_id}\" has no declarative token refresh rule"
            ));
        };
        let Some(token_spec) = rr.token.as_ref() else {
            return Err(format!(
                "provider \"{provider_id}\" has no declarative token refresh rule"
            ));
        };
        if cur.refresh.is_empty() {
            return Err(format!("provider \"{provider_id}\" missing refresh_token"));
        }
        let (client_id, client_secret, base) = if let Some(lr) = &rule.login {
            (
                resolve_opt_str(lr.client_id.as_ref()),
                resolve_opt_str(lr.client_secret.as_ref()),
                resolve_opt_str(lr.base_url.as_ref())
                    .trim_end_matches('/')
                    .to_string(),
            )
        } else {
            (String::new(), String::new(), String::new())
        };
        let reason_str = if reason.is_empty() {
            "proactive_expiry"
        } else {
            reason
        };
        let mut vars = HashMap::new();
        vars.insert("refresh_token".to_string(), cur.refresh.clone());
        vars.insert("client_id".to_string(), client_id.clone());
        vars.insert("client_secret".to_string(), client_secret.clone());
        vars.insert("base".to_string(), base);
        vars.insert("refresh_reason".to_string(), reason_str.to_string());
        vars.insert("claude_code_sdk_version".to_string(), "1.0.0".to_string());

        let mut params = HashMap::new();
        params.insert("grant_type".to_string(), "refresh_token".to_string());
        params.insert("refresh_token".to_string(), cur.refresh.clone());
        if !client_id.is_empty() {
            params.insert("client_id".to_string(), client_id);
        }
        if !client_secret.is_empty() {
            params.insert("client_secret".to_string(), client_secret);
        }
        if !cur.active_organization_id.is_empty() {
            params.insert(
                "organization_id".to_string(),
                cur.active_organization_id.clone(),
            );
        }
        for (k, v) in &token_spec.params {
            params.insert(k.clone(), apply_template(v, &vars));
        }

        let body_map = self.post_token_request(token_spec, &params, &vars).await?;
        Ok(map_credential_json(rr.credential.as_ref(), &body_map, cur))
    }

    pub async fn post_token_request(
        &self,
        spec: &TokenRequestSpec,
        params: &HashMap<String, String>,
        vars: &HashMap<String, String>,
    ) -> Result<Value, String> {
        let raw_url = apply_template(&resolve_opt_str(spec.url.as_ref()), vars);
        let mut req = self
            .http_client
            .post(&raw_url)
            .header("Accept", "application/json");
        if spec.body == "json" {
            req = req
                .header("Content-Type", "application/json")
                .json(params);
        } else {
            let filtered: Vec<(&str, &str)> = params
                .iter()
                .filter(|(_, v)| !v.is_empty())
                .map(|(k, v)| (k.as_str(), v.as_str()))
                .collect();
            req = req
                .header("Content-Type", "application/x-www-form-urlencoded")
                .form(&filtered);
        }
        for (k, v) in &spec.headers {
            req = req.header(k.as_str(), apply_template(v, vars));
        }
        let resp = req
            .send()
            .await
            .map_err(|e| format!("token request to {raw_url}: {e}"))?;
        let status = resp.status();
        let raw = resp.bytes().await.unwrap_or_default();
        let parsed: Value = serde_json::from_slice(&raw).unwrap_or(Value::Null);
        if !status.is_success() {
            return Err(format!(
                "token endpoint {raw_url} returned {}: {}",
                status.as_u16(),
                String::from_utf8_lossy(&raw).trim()
            ));
        }
        Ok(parsed)
    }

    async fn fetch_userinfo_email(
        &self,
        raw_url: &str,
        email_path: &str,
        access_token: &str,
    ) -> Option<String> {
        let resp = self
            .http_client
            .get(raw_url)
            .header("Authorization", format!("Bearer {access_token}"))
            .send()
            .await
            .ok()?;
        let val: Value = resp.json().await.ok()?;
        let path = if email_path.is_empty() {
            "email"
        } else {
            email_path
        };
        let found = json_string_path(&val, path);
        if found.is_empty() {
            None
        } else {
            Some(found)
        }
    }
}

pub fn apply_template(tpl: &str, vars: &HashMap<String, String>) -> String {
    let mut out = tpl.to_string();
    for (k, v) in vars {
        out = out.replace(&format!("{{{k}}}"), v);
    }
    out
}

pub fn json_path_value<'a>(obj: &'a Value, dotted: &str) -> Option<&'a Value> {
    if dotted.is_empty() {
        return None;
    }
    let mut cur = obj;
    for seg in dotted.split('.') {
        cur = cur.as_object()?.get(seg)?;
    }
    Some(cur)
}

pub fn json_string_path(obj: &Value, dotted: &str) -> String {
    json_path_value(obj, dotted)
        .and_then(|v| v.as_str())
        .unwrap_or("")
        .to_string()
}

pub fn json_f64_path(obj: &Value, dotted: &str) -> f64 {
    json_path_value(obj, dotted)
        .and_then(|v| v.as_f64())
        .unwrap_or(0.0)
}

fn resolve_selector(sel: Option<&FieldSelector>, body: &Value, fallback_path: &str) -> String {
    if let Some(s) = sel {
        if !s.literal.is_empty() {
            return s.literal.clone();
        }
        if !s.path.is_empty() {
            let v = json_string_path(body, &s.path);
            if !v.is_empty() {
                return v;
            }
        }
    }
    if !fallback_path.is_empty() {
        return json_string_path(body, fallback_path);
    }
    String::new()
}

pub fn map_credential_json(
    spec: Option<&CredentialMapping>,
    body: &Value,
    prev: CredentialData,
) -> CredentialData {
    let default_spec = CredentialMapping::default();
    let spec = spec.unwrap_or(&default_spec);
    let mut out = prev;
    out.cred_type = "oauth".to_string();

    let v = resolve_selector(spec.access.as_ref(), body, "access_token");
    if !v.is_empty() {
        out.access = v;
    }
    let v = resolve_selector(spec.refresh.as_ref(), body, "refresh_token");
    if !v.is_empty() {
        out.refresh = v;
    }
    let v = resolve_selector(spec.account_id.as_ref(), body, "");
    if !v.is_empty() {
        out.account_id = v;
    }
    let v = resolve_selector(spec.email.as_ref(), body, "");
    if !v.is_empty() {
        out.email = v;
    }
    let v = resolve_selector(spec.org_id.as_ref(), body, "");
    if !v.is_empty() {
        out.organization_id = v;
    }
    let v = resolve_selector(spec.org_name.as_ref(), body, "");
    if !v.is_empty() {
        out.organization_name = v;
    }
    let v = resolve_selector(spec.enterprise_url.as_ref(), body, "");
    if !v.is_empty() {
        out.enterprise_url = v;
    }

    let mut exp_path = "expires_in";
    let mut skew_ms: i64 = 60_000;
    if let Some(exp) = &spec.expires {
        if exp.mode == "never" {
            return out;
        }
        if !exp.path.is_empty() {
            exp_path = &exp.path;
        }
        skew_ms = exp.skew_ms;
    }
    let sec = json_f64_path(body, exp_path);
    if sec > 0.0 {
        out.expires = dmb_core::time::now_unix_ms() + (sec * 1000.0) as i64 - skew_ms;
    }
    out
}

fn parse_and_verify_manual_code(pasted: &str, expected_state: &str) -> Result<String, String> {
    let trimmed = pasted.trim();
    let (raw_code, raw_state) = if trimmed.contains("://") {
        let u = Url::parse(trimmed).map_err(|e| format!("invalid pasted redirect URL: {e}"))?;
        let pairs: HashMap<String, String> = u.query_pairs().into_owned().collect();
        let c = pairs.get("code").cloned().unwrap_or_default();
        let st = pairs.get("state").cloned().unwrap_or_default();
        (c, st)
    } else if let Some((c, st)) = trimmed.split_once('#') {
        (c.to_string(), st.to_string())
    } else {
        (trimmed.to_string(), String::new())
    };
    let code = raw_code.trim().to_string();
    let provided_state = raw_state.trim();
    if code.is_empty() {
        return Err("authorization code is required".to_string());
    }
    if !expected_state.is_empty()
        && (provided_state.is_empty()
            || !dmb_core::crypto::constant_time_eq(
                provided_state.as_bytes(),
                expected_state.as_bytes(),
            ))
    {
        return Err("oauth state missing or mismatched".to_string());
    }
    Ok(code)
}

#[derive(Debug, Eq, PartialEq)]
enum OAuthCallbackOutcome {
    Code(String),
    Error(String),
    NotFound,
    BadRequest(&'static str),
}

fn parse_oauth_callback_request(
    req_str: &str,
    expected_path: &str,
    expected_state: &str,
) -> OAuthCallbackOutcome {
    let first_line = req_str.lines().next().unwrap_or("");
    let Some(target) = first_line.split_whitespace().nth(1) else {
        return OAuthCallbackOutcome::BadRequest("Bad request");
    };
    if !target.starts_with('/') || target.starts_with("//") {
        return OAuthCallbackOutcome::BadRequest("Bad request");
    }
    let Ok(parsed_url) = Url::parse(&format!("http://localhost{target}")) else {
        return OAuthCallbackOutcome::BadRequest("Bad request");
    };
    if parsed_url.host_str() != Some("localhost") {
        return OAuthCallbackOutcome::BadRequest("Bad request");
    }
    if parsed_url.path() != expected_path {
        return OAuthCallbackOutcome::NotFound;
    }
    let params: HashMap<String, String> = parsed_url.query_pairs().into_owned().collect();
    let got_state = params.get("state").map(String::as_str).unwrap_or("");
    if got_state.is_empty()
        || !dmb_core::crypto::constant_time_eq(got_state.as_bytes(), expected_state.as_bytes())
    {
        return OAuthCallbackOutcome::BadRequest("Invalid or mismatched OAuth callback state.");
    }
    if let Some(err_param) = params.get("error") {
        let desc = params.get("error_description").cloned().unwrap_or_default();
        return OAuthCallbackOutcome::Error(format!("oauth error: {err_param} {desc}"));
    }
    let code = params.get("code").cloned().unwrap_or_default();
    if code.is_empty() {
        return OAuthCallbackOutcome::BadRequest("Missing OAuth authorization code.");
    }
    OAuthCallbackOutcome::Code(code)
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::providers::Registry;

    fn insert_test_session(mgr: &OAuthManager, sid: &str, status: &str, state: &str) {
        let mut sessions = mgr.sessions.lock().unwrap();
        sessions.insert(
            sid.to_string(),
            SessionState {
                public: OAuthSession {
                    session_id: sid.to_string(),
                    provider_id: "anthropic".to_string(),
                    provider_name: "Anthropic".to_string(),
                    flow_kind: "oauth-code".to_string(),
                    auth_url: "https://claude.ai/oauth/authorize".to_string(),
                    user_code: String::new(),
                    instructions: String::new(),
                    status: status.to_string(),
                    error: String::new(),
                    created_at: Utc::now(),
                },
                state: state.to_string(),
                verifier: "test-verifier".to_string(),
                redirect_uri: "http://127.0.0.1:54545/callback".to_string(),
                shutdown: None,
            },
        );
    }

    #[test]
    fn parse_and_verify_manual_code_enforces_state() {
        let expected = "state-abc-123";
        assert_eq!(
            parse_and_verify_manual_code(
                "http://localhost:54545/callback?code=auth-code-1&state=state-abc-123",
                expected
            )
            .unwrap(),
            "auth-code-1"
        );
        assert_eq!(
            parse_and_verify_manual_code("auth-code-2#state-abc-123", expected).unwrap(),
            "auth-code-2"
        );
        assert!(parse_and_verify_manual_code("auth-code-only", expected).is_err());
        assert!(parse_and_verify_manual_code(
            "http://localhost:54545/callback?code=auth-code-1",
            expected
        )
        .is_err());
        assert!(parse_and_verify_manual_code(
            "http://localhost:54545/callback?code=auth-code-1&state=",
            expected
        )
        .is_err());
        assert!(parse_and_verify_manual_code(
            "http://localhost:54545/callback?code=auth-code-1&state=wrong-state",
            expected
        )
        .is_err());
        assert!(parse_and_verify_manual_code("auth-code-2#wrong-state", expected).is_err());
        assert!(parse_and_verify_manual_code("auth-code-2#", expected).is_err());
        assert!(parse_and_verify_manual_code("#state-abc-123", expected).is_err());
        // When expected state is empty, bare code is permitted
        assert_eq!(
            parse_and_verify_manual_code("bare-code", "").unwrap(),
            "bare-code"
        );
    }

    #[tokio::test]
    async fn complete_manual_code_rejects_bad_state_and_non_pending_sessions() {
        let reg = Arc::new(Registry::load("").unwrap());
        let pool = Arc::new(Pool::new(reg, None, "", reqwest::Client::new()));
        let mgr = OAuthManager::new(pool);

        insert_test_session(&mgr, "s-pending", "pending", "expected-state-xyz");
        insert_test_session(&mgr, "s-complete", "complete", "expected-state-xyz");
        insert_test_session(&mgr, "s-error", "error", "expected-state-xyz");
        insert_test_session(&mgr, "s-awaiting", "awaiting", "expected-state-xyz");

        // Non-pending / non-awaiting sessions must be rejected even with matching state
        let err_done = mgr
            .complete_manual_code(
                "s-complete",
                "http://localhost:54545/callback?code=c1&state=expected-state-xyz",
            )
            .await
            .expect_err("completed session must reject manual completion");
        assert!(err_done.contains("not pending/awaiting"), "got: {err_done}");

        let err_failed = mgr
            .complete_manual_code("s-error", "c1#expected-state-xyz")
            .await
            .expect_err("errored session must reject manual completion");
        assert!(
            err_failed.contains("not pending/awaiting"),
            "got: {err_failed}"
        );

        // Pending and awaiting sessions reject missing, empty, or mismatched state
        for sid in ["s-pending", "s-awaiting"] {
            for bad_input in [
                "bare-code-without-state",
                "http://localhost:54545/callback?code=c1",
                "http://localhost:54545/callback?code=c1&state=",
                "http://localhost:54545/callback?code=c1&state=wrong-state",
                "c1#wrong-state",
                "c1#",
            ] {
                let err = mgr
                    .complete_manual_code(sid, bad_input)
                    .await
                    .expect_err("missing/mismatched state must be rejected");
                assert!(
                    err.contains("state"),
                    "expected state error for {sid}/{bad_input:?}, got: {err}"
                );
            }
        }
    }

    #[test]
    fn oauth_callback_validates_target_and_state_before_error_param() {
        assert_eq!(
            parse_oauth_callback_request("GET @evil.com/cb?state=s1&code=c1 HTTP/1.1\r\n", "/cb", "s1"),
            OAuthCallbackOutcome::BadRequest("Bad request")
        );
        assert_eq!(
            parse_oauth_callback_request("GET //evil.com/cb?state=s1&code=c1 HTTP/1.1\r\n", "/cb", "s1"),
            OAuthCallbackOutcome::BadRequest("Bad request")
        );
        assert_eq!(
            parse_oauth_callback_request("GET http://evil.com/cb?state=s1&code=c1 HTTP/1.1\r\n", "/cb", "s1"),
            OAuthCallbackOutcome::BadRequest("Bad request")
        );
        assert_eq!(
            parse_oauth_callback_request("GET /cb?error=access_denied HTTP/1.1\r\n", "/cb", "expected-state"),
            OAuthCallbackOutcome::BadRequest("Invalid or mismatched OAuth callback state.")
        );
        assert_eq!(
            parse_oauth_callback_request("GET /cb?error=access_denied&state=wrong HTTP/1.1\r\n", "/cb", "expected-state"),
            OAuthCallbackOutcome::BadRequest("Invalid or mismatched OAuth callback state.")
        );
        assert_eq!(
            parse_oauth_callback_request(
                "GET /cb?error=access_denied&error_description=nope&state=expected-state HTTP/1.1\r\n",
                "/cb",
                "expected-state"
            ),
            OAuthCallbackOutcome::Error("oauth error: access_denied nope".to_string())
        );
        assert_eq!(
            parse_oauth_callback_request("GET /cb?code=auth123&state=expected-state HTTP/1.1\r\n", "/cb", "expected-state"),
            OAuthCallbackOutcome::Code("auth123".to_string())
        );
    }
}
