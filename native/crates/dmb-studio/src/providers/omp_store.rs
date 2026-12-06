use crate::providers::registry::Registry;
use crate::store::{LocalCredential, Store};
use chrono::{DateTime, SecondsFormat};
use rusqlite::params;
use serde::{Deserialize, Serialize};
use std::collections::HashMap;
use std::path::Path;
use std::sync::{Arc, Mutex};
use std::time::Duration;

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
pub struct CredentialData {
    #[serde(default, rename = "type")]
    pub cred_type: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub access: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub refresh: String,
    #[serde(default, skip_serializing_if = "is_zero_i64")]
    pub expires: i64,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub key: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub email: String,
    #[serde(default, rename = "accountId", skip_serializing_if = "String::is_empty")]
    pub account_id: String,
    #[serde(
        default,
        rename = "organizationId",
        skip_serializing_if = "String::is_empty"
    )]
    pub organization_id: String,
    #[serde(
        default,
        rename = "activeOrganizationId",
        skip_serializing_if = "String::is_empty"
    )]
    pub active_organization_id: String,
    #[serde(
        default,
        rename = "organizationName",
        skip_serializing_if = "String::is_empty"
    )]
    pub organization_name: String,
    #[serde(default, rename = "projectId", skip_serializing_if = "String::is_empty")]
    pub project_id: String,
    #[serde(
        default,
        rename = "enterpriseUrl",
        skip_serializing_if = "String::is_empty"
    )]
    pub enterprise_url: String,
}

fn is_zero_i64(v: &i64) -> bool {
    *v == 0
}

#[derive(Debug, Clone, Default)]
pub struct ResolvedCredential {
    pub source: String,
    pub row_id: i64,
    pub provider: String,
    pub credential_type: String,
    pub data: CredentialData,
    pub identity_key: String,
    pub disabled_cause: String,
    pub blocked_until_ms: i64,
}

impl ResolvedCredential {
    pub fn bearer_token(&self) -> &str {
        if !self.data.access.is_empty() {
            &self.data.access
        } else {
            &self.data.key
        }
    }

    pub fn cred_key(&self) -> String {
        format!("{}:{}:{}", self.provider, self.source, self.row_id)
    }
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
pub struct ProviderSummary {
    pub id: String,
    pub name: String,
    pub login_kind: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub disabled: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub login_warning: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub base_url: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub api_dialect: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub default_model: String,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub models: Vec<String>,
    pub connected: bool,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub accounts: Vec<AccountSummary>,
    #[serde(default, skip_serializing_if = "std::ops::Not::not")]
    pub custom: bool,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub env_vars: Vec<String>,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
pub struct AccountSummary {
    pub source: String,
    pub credential_type: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub identity: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub email: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub org_name: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub expires_at: String,
    pub expired: bool,
    pub active: bool,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub blocked_until: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub disabled_cause: String,
}

pub struct Pool {
    pub registry: Arc<Registry>,
    pub studio_db: Option<Arc<Store>>,
    pub omp_db_path: String,
    pub http_client: reqwest::Client,

    blocks: Mutex<HashMap<String, i64>>,
    rr_cursor: Mutex<HashMap<String, usize>>,
    refreshed: Mutex<HashMap<String, CredentialData>>,
    refresh_locks: Mutex<HashMap<String, Arc<tokio::sync::Mutex<()>>>>,
}

fn format_millis_rfc3339(ms: i64) -> String {
    DateTime::from_timestamp_millis(ms)
        .map(|dt| dt.to_rfc3339_opts(SecondsFormat::Secs, true))
        .unwrap_or_default()
}

impl Pool {
    pub fn new(
        registry: Arc<Registry>,
        studio_db: Option<Arc<Store>>,
        omp_agent_dir: &str,
        http_client: reqwest::Client,
    ) -> Self {
        let mut omp_db_path = String::new();
        if !omp_agent_dir.is_empty() {
            let candidate = Path::new(omp_agent_dir).join("agent.db");
            if candidate.is_file() {
                omp_db_path = candidate.to_string_lossy().to_string();
            }
        }
        Self {
            registry,
            studio_db,
            omp_db_path,
            http_client,
            blocks: Mutex::new(HashMap::new()),
            rr_cursor: Mutex::new(HashMap::new()),
            refreshed: Mutex::new(HashMap::new()),
            refresh_locks: Mutex::new(HashMap::new()),
        }
    }

    fn lock_for_cred(&self, key: &str) -> Arc<tokio::sync::Mutex<()>> {
        let mut map = self.refresh_locks.lock().unwrap_or_else(|e| e.into_inner());
        map.entry(key.to_string())
            .or_insert_with(|| Arc::new(tokio::sync::Mutex::new(())))
            .clone()
    }

    pub fn read_omp_credentials(&self, provider: &str) -> Vec<ResolvedCredential> {
        if self.omp_db_path.is_empty() {
            return Vec::new();
        }
        let Ok(conn) = dmb_core::db::open_sqlite_readonly(Path::new(&self.omp_db_path)) else {
            return Vec::new();
        };
        let now_ms = dmb_core::time::now_unix_ms();
        let mut block_map: HashMap<i64, i64> = HashMap::new();
        if let Ok(mut stmt) = conn.prepare(
            "SELECT credential_id, MAX(blocked_until_ms) FROM auth_credential_blocks WHERE blocked_until_ms > ?1 GROUP BY credential_id",
        ) {
            if let Ok(rows) = stmt.query_map(params![now_ms], |r| Ok((r.get::<_, i64>(0)?, r.get::<_, i64>(1)?))) {
                for (cid, until) in rows.flatten() {
                    block_map.insert(cid, until);
                }
            }
        }

        let mut out = Vec::new();
        let map_row = |row: &rusqlite::Row<'_>| -> rusqlite::Result<(i64, String, String, String, String, String)> {
            Ok((
                row.get(0)?,
                row.get(1)?,
                row.get(2)?,
                row.get(3)?,
                row.get(4)?,
                row.get(5)?,
            ))
        };

        let raw_rows: Vec<(i64, String, String, String, String, String)> = if provider.is_empty() {
            conn.prepare(
                "SELECT id, provider, credential_type, data, COALESCE(disabled_cause, ''), COALESCE(identity_key, '') FROM auth_credentials ORDER BY id ASC",
            )
            .and_then(|mut s| {
                let it = s.query_map([], map_row)?;
                Ok(it.flatten().collect())
            })
            .unwrap_or_default()
        } else {
            conn.prepare(
                "SELECT id, provider, credential_type, data, COALESCE(disabled_cause, ''), COALESCE(identity_key, '') FROM auth_credentials WHERE provider = ?1 ORDER BY id ASC",
            )
            .and_then(|mut s| {
                let it = s.query_map(params![provider], map_row)?;
                Ok(it.flatten().collect())
            })
            .unwrap_or_default()
        };

        let refreshed_guard = self.refreshed.lock().unwrap_or_else(|e| e.into_inner());
        for (row_id, prov, cred_type, data_str, disabled_cause, identity_key) in raw_rows {
            let Ok(cd) = serde_json::from_str::<CredentialData>(&data_str) else {
                continue;
            };
            let mut rc = ResolvedCredential {
                source: "omp".to_string(),
                row_id,
                provider: prov,
                credential_type: cred_type,
                data: cd,
                identity_key,
                disabled_cause,
                blocked_until_ms: *block_map.get(&row_id).unwrap_or(&0),
            };
            if let Some(cached) = refreshed_guard.get(&rc.cred_key()) {
                if cached.expires > rc.data.expires {
                    rc.data = cached.clone();
                }
            }
            out.push(rc);
        }
        out
    }

    pub fn read_local_credentials(&self, provider: &str) -> Vec<ResolvedCredential> {
        let Some(db) = &self.studio_db else {
            return Vec::new();
        };
        let Ok(rows) = db.list_local_credentials(provider) else {
            return Vec::new();
        };
        let mut out = Vec::new();
        for r in rows {
            let Ok(cd) = serde_json::from_value::<CredentialData>(r.data) else {
                continue;
            };
            out.push(ResolvedCredential {
                source: "local".to_string(),
                row_id: r.id,
                provider: r.provider,
                credential_type: r.credential_type,
                data: cd,
                identity_key: r.identity_key,
                disabled_cause: r.disabled_cause,
                blocked_until_ms: 0,
            });
        }
        out
    }

    pub fn credentials_for(&self, provider_id: &str) -> Vec<ResolvedCredential> {
        let mut all = Vec::new();
        all.extend(self.read_local_credentials(provider_id));
        all.extend(self.read_omp_credentials(provider_id));

        if let Some(custom) = self.registry.get_custom(provider_id) {
            if !custom.api_key.trim().is_empty() {
                if let Ok(key) = self.registry.resolve_custom_api_key(&custom.api_key) {
                    if !key.is_empty() {
                        all.push(ResolvedCredential {
                            source: "models.yml".to_string(),
                            row_id: 0,
                            provider: provider_id.to_string(),
                            credential_type: "api_key".to_string(),
                            data: CredentialData {
                                cred_type: "api_key".to_string(),
                                key,
                                ..Default::default()
                            },
                            identity_key: format!("models.yml:{provider_id}"),
                            disabled_cause: String::new(),
                            blocked_until_ms: 0,
                        });
                    }
                }
            }
        }

        for env_name in self.registry.env_vars_for_provider(provider_id) {
            if let Ok(val) = std::env::var(&env_name) {
                let t = val.trim();
                if !t.is_empty() {
                    all.push(ResolvedCredential {
                        source: "env".to_string(),
                        row_id: 0,
                        provider: provider_id.to_string(),
                        credential_type: "api_key".to_string(),
                        data: CredentialData {
                            cred_type: "api_key".to_string(),
                            key: t.to_string(),
                            ..Default::default()
                        },
                        identity_key: format!("env:{env_name}"),
                        disabled_cause: String::new(),
                        blocked_until_ms: 0,
                    });
                    break;
                }
            }
        }
        all
    }

    pub async fn acquire(&self, provider_id: &str) -> Result<ResolvedCredential, String> {
        let creds = self.credentials_for(provider_id);
        let now_ms = dmb_core::time::now_unix_ms();

        let (eligible, start_idx) = {
            let blocks = self.blocks.lock().unwrap_or_else(|e| e.into_inner());
            let mut eligible = Vec::new();
            for c in creds {
                if !c.disabled_cause.is_empty() {
                    continue;
                }
                let mut until = c.blocked_until_ms;
                if let Some(&local_until) = blocks.get(&c.cred_key()) {
                    if local_until > until {
                        until = local_until;
                    }
                }
                if until > now_ms {
                    continue;
                }
                eligible.push(c);
            }
            if eligible.is_empty() {
                return Err(format!(
                    "no active credentials available for provider \"{provider_id}\""
                ));
            }
            let mut rr = self.rr_cursor.lock().unwrap_or_else(|e| e.into_inner());
            let idx = *rr.get(provider_id).unwrap_or(&0) % eligible.len();
            rr.insert(provider_id.to_string(), idx + 1);
            (eligible, idx)
        };

        let mut last_err: Option<String> = None;
        for offset in 0..eligible.len() {
            let mut chosen = eligible[(start_idx + offset) % eligible.len()].clone();
            let key = chosen.cred_key();
            if chosen.credential_type == "oauth"
                && chosen.data.expires > 0
                && chosen.data.expires < now_ms + 60_000
            {
                if chosen.data.refresh.is_empty() {
                    if chosen.data.expires <= now_ms {
                        last_err = Some(format!(
                            "oauth token expired for {provider_id} with no refresh token"
                        ));
                        continue;
                    }
                    return Ok(chosen);
                }
                let rm = self.lock_for_cred(&key);
                let _guard = rm.lock().await;
                {
                    let ref_map = self.refreshed.lock().unwrap_or_else(|e| e.into_inner());
                    if let Some(cached) = ref_map.get(&key) {
                        if cached.expires >= dmb_core::time::now_unix_ms() + 60_000 {
                            chosen.data = cached.clone();
                            return Ok(chosen);
                        }
                    }
                }
                match self
                    .refresh_oauth(provider_id, chosen.data.clone(), "proactive_expiry")
                    .await
                {
                    Ok(refreshed) if !refreshed.access.is_empty() => {
                        chosen.data = refreshed.clone();
                        self.refreshed
                            .lock()
                            .unwrap_or_else(|e| e.into_inner())
                            .insert(key, refreshed.clone());
                        if let Some(db) = &self.studio_db {
                            if let Ok(val) = serde_json::to_value(&refreshed) {
                                let row_id = if chosen.source == "local" {
                                    chosen.row_id
                                } else {
                                    0
                                };
                                let mut rec = LocalCredential {
                                    id: row_id,
                                    provider: provider_id.to_string(),
                                    credential_type: "oauth".to_string(),
                                    data: val,
                                    identity_key: chosen.identity_key.clone(),
                                    ..Default::default()
                                };
                                let _ = db.save_local_credential(&mut rec);
                            }
                        }
                        return Ok(chosen);
                    }
                    Err(e) => {
                        if chosen.data.expires <= now_ms {
                            self.mark_blocked(&chosen, Duration::from_secs(60));
                            last_err = Some(format!("oauth refresh failed for {provider_id}: {e}"));
                            continue;
                        }
                    }
                    Ok(_) => {
                        if chosen.data.expires <= now_ms {
                            self.mark_blocked(&chosen, Duration::from_secs(60));
                            last_err = Some(format!(
                                "oauth refresh returned empty access token for {provider_id}"
                            ));
                            continue;
                        }
                    }
                }
            }
            return Ok(chosen);
        }
        Err(last_err.unwrap_or_else(|| {
            format!("no valid credentials available for provider \"{provider_id}\"")
        }))
    }

    pub fn mark_blocked(&self, c: &ResolvedCredential, cooldown: Duration) {
        let until = dmb_core::time::now_unix_ms() + cooldown.as_millis() as i64;
        self.blocks.lock().unwrap_or_else(|e| e.into_inner()).insert(c.cred_key(), until);
    }

    pub fn list_summaries(&self, connected_only: bool) -> Vec<ProviderSummary> {
        let omp_all = self.read_omp_credentials("");
        let local_all = self.read_local_credentials("");
        let mut by_prov: HashMap<String, Vec<ResolvedCredential>> = HashMap::new();
        for c in local_all {
            by_prov.entry(c.provider.clone()).or_default().push(c);
        }
        for c in omp_all {
            by_prov.entry(c.provider.clone()).or_default().push(c);
        }
        let blocks_copy = self.blocks.lock().unwrap_or_else(|e| e.into_inner()).clone();
        let now_ms = dmb_core::time::now_unix_ms();
        let ids = self.registry.all_provider_ids();
        let mut out = Vec::with_capacity(ids.len());

        for id in ids {
            let rule = self.registry.get_rule(&id).unwrap_or_default();
            let (base_url, api_dialect, def_model) = self.registry.default_base_url_and_api(&id);
            let custom_opt = self.registry.get_custom(&id);
            let is_custom = custom_opt.is_some();

            let mut creds = by_prov.get(&id).cloned().unwrap_or_default();
            if let Some(custom) = &custom_opt {
                if !custom.api_key.trim().is_empty() {
                    if let Ok(k) = self.registry.resolve_custom_api_key(&custom.api_key) {
                        if !k.is_empty() {
                            creds.push(ResolvedCredential {
                                source: "models.yml".to_string(),
                                provider: id.clone(),
                                credential_type: "api_key".to_string(),
                                identity_key: format!("models.yml:{id}"),
                                ..Default::default()
                            });
                        }
                    }
                }
            }
            let env_vars = self.registry.env_vars_for_provider(&id);
            for env_name in &env_vars {
                if let Ok(v) = std::env::var(env_name) {
                    if !v.trim().is_empty() {
                        creds.push(ResolvedCredential {
                            source: "env".to_string(),
                            provider: id.clone(),
                            credential_type: "api_key".to_string(),
                            identity_key: format!("env:{env_name}"),
                            ..Default::default()
                        });
                        break;
                    }
                }
            }

            let mut accounts = Vec::new();
            let mut connected = false;
            for c in creds {
                let mut until = c.blocked_until_ms;
                if let Some(&local_until) = blocks_copy.get(&c.cred_key()) {
                    if local_until > until {
                        until = local_until;
                    }
                }
                let expired =
                    c.credential_type == "oauth" && c.data.expires > 0 && c.data.expires < now_ms;
                let active = c.disabled_cause.is_empty() && (until == 0 || until <= now_ms);
                if active {
                    connected = true;
                }
                accounts.push(AccountSummary {
                    source: c.source,
                    credential_type: c.credential_type,
                    identity: c.identity_key,
                    email: c.data.email,
                    org_name: c.data.organization_name,
                    expires_at: if c.data.expires > 0 {
                        format_millis_rfc3339(c.data.expires)
                    } else {
                        String::new()
                    },
                    expired,
                    active,
                    blocked_until: if until > now_ms {
                        format_millis_rfc3339(until)
                    } else {
                        String::new()
                    },
                    disabled_cause: c.disabled_cause,
                });
            }

            if connected_only && !connected {
                continue;
            }

            let login_kind = rule
                .login
                .as_ref()
                .map(|l| l.kind.clone())
                .filter(|k| !k.is_empty())
                .unwrap_or_else(|| "none".to_string());

            let mut models = Vec::new();
            if let Some(custom) = &custom_opt {
                for m in &custom.models {
                    models.push(m.id.clone());
                }
            } else if let Some(pc) = self.registry.catalog.providers.get(&id) {
                if let Some(seed) = &pc.seed {
                    for m in &seed.models {
                        models.push(m.id.clone());
                    }
                }
            }

            out.push(ProviderSummary {
                id,
                name: rule.name,
                login_kind,
                disabled: rule.disabled,
                login_warning: rule.login_warning,
                base_url,
                api_dialect,
                default_model: def_model,
                models,
                connected,
                accounts,
                custom: is_custom,
                env_vars,
            });
        }
        out
    }
}
