package providers

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"deepmodebot/dmb-studio/internal/store"
	_ "modernc.org/sqlite"
)

// CredentialData mirrors omp's AuthCredential JSON stored in agent.db and studio.db.
type CredentialData struct {
	Type                 string `json:"type"` // "oauth" | "api_key"
	Access               string `json:"access,omitempty"`
	Refresh              string `json:"refresh,omitempty"`
	Expires              int64  `json:"expires,omitempty"` // epoch ms
	Key                  string `json:"key,omitempty"`
	Email                string `json:"email,omitempty"`
	AccountID            string `json:"accountId,omitempty"`
	OrganizationID       string `json:"organizationId,omitempty"`
	ActiveOrganizationID string `json:"activeOrganizationId,omitempty"`
	OrganizationName     string `json:"organizationName,omitempty"`
	ProjectID            string `json:"projectId,omitempty"`
	EnterpriseURL        string `json:"enterpriseUrl,omitempty"`
}

// ResolvedCredential is an in-memory credential ready for auth dispatch (NEVER serialized to HTTP APIs).
type ResolvedCredential struct {
	Source         string // "omp" | "local" | "env" | "models.yml"
	RowID          int64
	Provider       string
	CredentialType string
	Data           CredentialData
	IdentityKey    string
	DisabledCause  string
	BlockedUntilMs int64
}

// ProviderSummary is the safe, redacted view returned to CLI / Studio UI (zero secrets!).
type ProviderSummary struct {
	ID            string           `json:"id"`
	Name          string           `json:"name"`
	LoginKind     string           `json:"login_kind"`
	Disabled      string           `json:"disabled,omitempty"`
	LoginWarning  string           `json:"login_warning,omitempty"`
	BaseURL       string           `json:"base_url,omitempty"`
	APIDialect    string           `json:"api_dialect,omitempty"`
	DefaultModel  string           `json:"default_model,omitempty"`
	Models        []string         `json:"models,omitempty"`
	Connected     bool             `json:"connected"`
	Accounts      []AccountSummary `json:"accounts,omitempty"`
	Custom        bool             `json:"custom,omitempty"`
	EnvVars       []string         `json:"env_vars,omitempty"`
}

type AccountSummary struct {
	Source         string `json:"source"`
	CredentialType string `json:"credential_type"`
	Identity       string `json:"identity,omitempty"`
	Email          string `json:"email,omitempty"`
	OrgName        string `json:"org_name,omitempty"`
	ExpiresAt      string `json:"expires_at,omitempty"`
	Expired        bool   `json:"expired"`
	Active         bool   `json:"active"`
	BlockedUntil   string `json:"blocked_until,omitempty"`
	DisabledCause  string `json:"disabled_cause,omitempty"`
}

// Pool manages multi-account credentials across ~/.omp/agent/agent.db, models.yml, studio.db, and env vars.
type Pool struct {
	Registry   *Registry
	StudioDB   *store.Store
	OmpDBPath  string
	HTTPClient *http.Client

	mu        sync.Mutex
	blocks    map[string]int64 // "provider:source:rowID" -> blockedUntilMs
	rrCursor  map[string]int
	refreshed map[string]CredentialData
	refreshMu map[string]*sync.Mutex
}

func NewPool(reg *Registry, studioDB *store.Store, ompAgentDir string, httpClient *http.Client) *Pool {
	ompDB := ""
	if ompAgentDir != "" {
		candidate := filepath.Join(ompAgentDir, "agent.db")
		if _, err := os.Stat(candidate); err == nil {
			ompDB = candidate
		}
	}
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 60 * time.Second}
	}
	return &Pool{
		Registry:   reg,
		StudioDB:   studioDB,
		OmpDBPath:  ompDB,
		HTTPClient: httpClient,
		blocks:     make(map[string]int64),
		rrCursor:   make(map[string]int),
		refreshed:  make(map[string]CredentialData),
		refreshMu:  make(map[string]*sync.Mutex),
	}
}

func credKey(c ResolvedCredential) string {
	return fmt.Sprintf("%s:%s:%d", c.Provider, c.Source, c.RowID)
}

func (p *Pool) lockForCred(key string) *sync.Mutex {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.refreshMu == nil {
		p.refreshMu = make(map[string]*sync.Mutex)
	}
	m := p.refreshMu[key]
	if m == nil {
		m = &sync.Mutex{}
		p.refreshMu[key] = m
	}
	return m
}

func (p *Pool) readOmpCredentials(ctx context.Context, provider string) []ResolvedCredential {
	if p.OmpDBPath == "" {
		return nil
	}
	dsn := "file:" + filepath.ToSlash(p.OmpDBPath) + "?mode=ro&_pragma=busy_timeout(3000)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil
	}
	defer db.Close()

	nowMs := time.Now().UnixMilli()
	blockMap := map[int64]int64{}
	if bRows, err := db.QueryContext(ctx, `SELECT credential_id, MAX(blocked_until_ms) FROM auth_credential_blocks WHERE blocked_until_ms > ? GROUP BY credential_id`, nowMs); err == nil {
		for bRows.Next() {
			var cid, until int64
			if bRows.Scan(&cid, &until) == nil {
				blockMap[cid] = until
			}
		}
		bRows.Close()
	}

	q := `SELECT id, provider, credential_type, data, COALESCE(disabled_cause, ''), COALESCE(identity_key, '') FROM auth_credentials`
	var args []any
	if provider != "" {
		q += ` WHERE provider = ?`
		args = append(args, provider)
	}
	q += ` ORDER BY id ASC`
	rows, err := db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil
	}
	defer rows.Close()

	var out []ResolvedCredential
	for rows.Next() {
		var rc ResolvedCredential
		var dataStr string
		if err := rows.Scan(&rc.RowID, &rc.Provider, &rc.CredentialType, &dataStr, &rc.DisabledCause, &rc.IdentityKey); err != nil {
			continue
		}
		var cd CredentialData
		if err := json.Unmarshal([]byte(dataStr), &cd); err != nil {
			continue
		}
		rc.Source = "omp"
		rc.Data = cd
		rc.BlockedUntilMs = blockMap[rc.RowID]
		p.mu.Lock()
		if cached, ok := p.refreshed[credKey(rc)]; ok && cached.Expires > rc.Data.Expires {
			rc.Data = cached
		}
		p.mu.Unlock()
		out = append(out, rc)
	}
	return out
}

func (p *Pool) readLocalCredentials(ctx context.Context, provider string) []ResolvedCredential {
	if p.StudioDB == nil {
		return nil
	}
	rows, err := p.StudioDB.ListLocalCredentials(ctx, provider)
	if err != nil {
		return nil
	}
	var out []ResolvedCredential
	for _, r := range rows {
		var cd CredentialData
		if json.Unmarshal(r.Data, &cd) != nil {
			continue
		}
		out = append(out, ResolvedCredential{
			Source:         "local",
			RowID:          r.ID,
			Provider:       r.Provider,
			CredentialType: r.CredentialType,
			Data:           cd,
			IdentityKey:    r.IdentityKey,
			DisabledCause:  r.DisabledCause,
		})
	}
	return out
}

// CredentialsFor returns all credentials (local + omp + env + models.yml) for a provider.
func (p *Pool) CredentialsFor(ctx context.Context, providerID string) []ResolvedCredential {
	var all []ResolvedCredential
	all = append(all, p.readLocalCredentials(ctx, providerID)...)
	all = append(all, p.readOmpCredentials(ctx, providerID)...)

	// Custom models.yml key resolver
	if custom, ok := p.Registry.Custom[providerID]; ok && strings.TrimSpace(custom.APIKey) != "" {
		if key, err := p.Registry.ResolveCustomAPIKey(ctx, custom.APIKey); err == nil && key != "" {
			all = append(all, ResolvedCredential{
				Source:         "models.yml",
				Provider:       providerID,
				CredentialType: "api_key",
				Data:           CredentialData{Type: "api_key", Key: key},
				IdentityKey:    "models.yml:" + providerID,
			})
		}
	}

	// Environment variable fallback
	for _, envName := range p.Registry.EnvVarsForProvider(providerID) {
		if val := strings.TrimSpace(os.Getenv(envName)); val != "" {
			all = append(all, ResolvedCredential{
				Source:         "env",
				Provider:       providerID,
				CredentialType: "api_key",
				Data:           CredentialData{Type: "api_key", Key: val},
				IdentityKey:    "env:" + envName,
			})
			break
		}
	}
	return all
}

// Acquire picks the best active credential for providerID, auto-refreshing expiring OAuth grants.
func (p *Pool) Acquire(ctx context.Context, providerID string) (*ResolvedCredential, error) {
	creds := p.CredentialsFor(ctx, providerID)
	nowMs := time.Now().UnixMilli()

	p.mu.Lock()
	var eligible []ResolvedCredential
	for _, c := range creds {
		if c.DisabledCause != "" {
			continue
		}
		key := credKey(c)
		until := c.BlockedUntilMs
		if localUntil := p.blocks[key]; localUntil > until {
			until = localUntil
		}
		if until > nowMs {
			continue
		}
		eligible = append(eligible, c)
	}
	if len(eligible) == 0 {
		p.mu.Unlock()
		return nil, fmt.Errorf("no active credentials available for provider %q", providerID)
	}
	startIdx := p.rrCursor[providerID] % len(eligible)
	p.rrCursor[providerID] = startIdx + 1
	p.mu.Unlock()

	var lastErr error
	for offset := 0; offset < len(eligible); offset++ {
		chosen := eligible[(startIdx+offset)%len(eligible)]
		key := credKey(chosen)
		// Auto-refresh OAuth credentials nearing expiry (within 60s), serialized per credential key.
		if chosen.CredentialType == "oauth" && chosen.Data.Expires > 0 && chosen.Data.Expires < nowMs+60_000 {
			if chosen.Data.Refresh == "" {
				if chosen.Data.Expires <= nowMs {
					lastErr = fmt.Errorf("oauth token expired for %s with no refresh token", providerID)
					continue
				}
				return &chosen, nil
			}
			rm := p.lockForCred(key)
			rm.Lock()
			p.mu.Lock()
			if cached, ok := p.refreshed[key]; ok && cached.Expires >= time.Now().UnixMilli()+60_000 {
				chosen.Data = cached
				p.mu.Unlock()
				rm.Unlock()
				return &chosen, nil
			}
			p.mu.Unlock()

			refreshed, err := p.RefreshOAuth(ctx, providerID, chosen.Data, "proactive_expiry")
			if err == nil && refreshed.Access != "" {
				chosen.Data = refreshed
				p.mu.Lock()
				if p.refreshed == nil {
					p.refreshed = make(map[string]CredentialData)
				}
				p.refreshed[key] = refreshed
				p.mu.Unlock()
				if p.StudioDB != nil {
					raw, _ := json.Marshal(refreshed)
					rowID := chosen.RowID
					if chosen.Source != "local" {
						rowID = 0
					}
					_ = p.StudioDB.SaveLocalCredential(ctx, &store.LocalCredential{
						ID:             rowID,
						Provider:       providerID,
						CredentialType: "oauth",
						Data:           raw,
						IdentityKey:    chosen.IdentityKey,
					})
				}
				rm.Unlock()
				return &chosen, nil
			}
			rm.Unlock()
			if chosen.Data.Expires <= nowMs {
				p.MarkBlocked(&chosen, 60*time.Second)
				lastErr = fmt.Errorf("oauth refresh failed for %s: %w", providerID, err)
				continue
			}
		}
		return &chosen, nil
	}
	if lastErr != nil {
		return nil, lastErr
	}
	return nil, fmt.Errorf("no valid credentials available for provider %q", providerID)
}

// MarkBlocked puts a credential in temporary cooldown after a 429 or quota error.
func (p *Pool) MarkBlocked(c *ResolvedCredential, cooldown time.Duration) {
	if c == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	key := fmt.Sprintf("%s:%s:%d", c.Provider, c.Source, c.RowID)
	p.blocks[key] = time.Now().Add(cooldown).UnixMilli()
}

// BearerToken extracts the usable bearer / API key string from a credential.
func (c *ResolvedCredential) BearerToken() string {
	if c == nil {
		return ""
	}
	if c.Data.Access != "" {
		return c.Data.Access
	}
	return c.Data.Key
}

// ListSummaries returns redacted status for all providers (connected first, then catalog order).
func (p *Pool) ListSummaries(ctx context.Context, connectedOnly bool) []ProviderSummary {
	ompAll := p.readOmpCredentials(ctx, "")
	localAll := p.readLocalCredentials(ctx, "")
	byProv := map[string][]ResolvedCredential{}
	for _, c := range localAll {
		byProv[c.Provider] = append(byProv[c.Provider], c)
	}
	for _, c := range ompAll {
		byProv[c.Provider] = append(byProv[c.Provider], c)
	}

	nowMs := time.Now().UnixMilli()
	ids := p.Registry.AllProviderIDs()
	out := make([]ProviderSummary, 0, len(ids))
	for _, id := range ids {
		rule := p.Registry.ByID[id]
		baseURL, apiDialect, defModel := p.Registry.DefaultBaseURLAndAPI(id)
		_, isCustom := p.Registry.Custom[id]

		creds := append([]ResolvedCredential(nil), byProv[id]...)
		if isCustom && strings.TrimSpace(p.Registry.Custom[id].APIKey) != "" {
			if k, err := p.Registry.ResolveCustomAPIKey(ctx, p.Registry.Custom[id].APIKey); err == nil && k != "" {
				creds = append(creds, ResolvedCredential{
					Source:         "models.yml",
					Provider:       id,
					CredentialType: "api_key",
					IdentityKey:    "models.yml:" + id,
				})
			}
		}
		for _, envName := range p.Registry.EnvVarsForProvider(id) {
			if strings.TrimSpace(os.Getenv(envName)) != "" {
				creds = append(creds, ResolvedCredential{
					Source:         "env",
					Provider:       id,
					CredentialType: "api_key",
					IdentityKey:    "env:" + envName,
				})
				break
			}
		}

		var accounts []AccountSummary
		connected := false
		p.mu.Lock()
		blocksCopy := make(map[string]int64, len(p.blocks))
		for bk, bv := range p.blocks {
			blocksCopy[bk] = bv
		}
		p.mu.Unlock()
		for _, c := range creds {
			until := c.BlockedUntilMs
			if localUntil := blocksCopy[credKey(c)]; localUntil > until {
				until = localUntil
			}
			expired := c.CredentialType == "oauth" && c.Data.Expires > 0 && c.Data.Expires < nowMs
			active := c.DisabledCause == "" && (until == 0 || until <= nowMs)
			if active {
				connected = true
			}
			acc := AccountSummary{
				Source:         c.Source,
				CredentialType: c.CredentialType,
				Identity:       c.IdentityKey,
				Email:          c.Data.Email,
				OrgName:        c.Data.OrganizationName,
				Expired:        expired,
				Active:         active,
				DisabledCause:  c.DisabledCause,
			}
			if c.Data.Expires > 0 {
				acc.ExpiresAt = time.UnixMilli(c.Data.Expires).UTC().Format(time.RFC3339)
			}
			if until > nowMs {
				acc.BlockedUntil = time.UnixMilli(until).UTC().Format(time.RFC3339)
			}
			accounts = append(accounts, acc)
		}

		if connectedOnly && !connected {
			continue
		}

		loginKind := "none"
		if rule.Login != nil && rule.Login.Kind != "" {
			loginKind = rule.Login.Kind
		}
		var models []string
		if custom, ok := p.Registry.Custom[id]; ok {
			for _, m := range custom.Models {
				models = append(models, m.ID)
			}
		} else if pc, ok := p.Registry.Catalog.Providers[id]; ok && pc.Seed != nil {
			for _, m := range pc.Seed.Models {
				models = append(models, m.ID)
			}
		}

		out = append(out, ProviderSummary{
			ID:           id,
			Name:         rule.Name,
			LoginKind:    loginKind,
			Disabled:     rule.Disabled,
			LoginWarning: rule.LoginWarning,
			BaseURL:      baseURL,
			APIDialect:   apiDialect,
			DefaultModel: defModel,
			Models:       models,
			Connected:    connected,
			Accounts:     accounts,
			Custom:       isCustom,
			EnvVars:      p.Registry.EnvVarsForProvider(id),
		})
	}
	return out
}
