package providers

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"gopkg.in/yaml.v3"
)

//go:embed catalog.json
var embeddedCatalogJSON []byte

// Catalog matches the compiled @oh-my-pi/pi-catalog auth & provider schema (MIT).
type Catalog struct {
	Version   any                       `json:"version"`
	Source    string                    `json:"source"`
	Auth      AuthCatalog               `json:"auth"`
	Providers map[string]ProviderConfig `json:"providers"`
}

type AuthCatalog struct {
	Providers []AuthProviderRule `json:"providers"`
}

type ResolvedString struct {
	Value    string   `json:"value,omitempty"`
	Encoding string   `json:"encoding,omitempty"`
	Env      []string `json:"env,omitempty"`
}

func (r *ResolvedString) Resolve() string {
	if r == nil {
		return ""
	}
	for _, k := range r.Env {
		if v := strings.TrimSpace(os.Getenv(k)); v != "" {
			return v
		}
	}
	v := r.Value
	if r.Encoding == "base64" && v != "" {
		if dec, err := base64.StdEncoding.DecodeString(v); err == nil {
			return string(dec)
		}
	}
	return v
}

type CallbackSpec struct {
	Port         int             `json:"port"`
	Path         string          `json:"path"`
	Hostname     string          `json:"hostname"`
	PortFallback *bool           `json:"portFallback,omitempty"`
	ManualOnly   bool            `json:"manualOnly,omitempty"`
	RedirectURI  *ResolvedString `json:"redirectUri,omitempty"`
}

type TokenRequestSpec struct {
	URL       *ResolvedString   `json:"url,omitempty"`
	Body      string            `json:"body,omitempty"` // "form" | "json"
	TimeoutMs int               `json:"timeoutMs,omitempty"`
	Params    map[string]string `json:"params,omitempty"`
	Headers   map[string]string `json:"headers,omitempty"`
}

type FieldSelector struct {
	Path    string   `json:"path,omitempty"`
	Literal string   `json:"literal,omitempty"`
	Claim   []string `json:"claim,omitempty"`
}

type CredentialMapping struct {
	Access        *FieldSelector `json:"access,omitempty"`
	Refresh       *FieldSelector `json:"refresh,omitempty"`
	AccountID     *FieldSelector `json:"accountId,omitempty"`
	Email         *FieldSelector `json:"email,omitempty"`
	OrgID         *FieldSelector `json:"orgId,omitempty"`
	OrgName       *FieldSelector `json:"orgName,omitempty"`
	EnterpriseURL *FieldSelector `json:"enterpriseUrl,omitempty"`
	Expires       *struct {
		Mode       string `json:"mode,omitempty"`
		Kind       string `json:"kind,omitempty"`
		Path       string `json:"path,omitempty"`
		SkewMs     int64  `json:"skewMs,omitempty"`
		FallbackMs int64  `json:"fallbackMs,omitempty"`
	} `json:"expires,omitempty"`
}

type LoginRule struct {
	Kind                    string             `json:"kind"` // "oauth-code" | "device-code" | "api-key" | "custom"
	Hook                    string             `json:"hook,omitempty"`
	Scopes                  []string           `json:"scopes,omitempty"`
	ScopeSeparator          string             `json:"scopeSeparator,omitempty"`
	PKCE                    bool               `json:"pkce,omitempty"`
	State                   string             `json:"state,omitempty"`
	AuthorizeParams         map[string]string  `json:"authorizeParams,omitempty"`
	ClientID                *ResolvedString    `json:"clientId,omitempty"`
	ClientSecret            *ResolvedString    `json:"clientSecret,omitempty"`
	AuthorizeURL            *ResolvedString    `json:"authorizeUrl,omitempty"`
	BaseURL                 *ResolvedString    `json:"baseUrl,omitempty"`
	Instructions            string             `json:"instructions,omitempty"`
	Callback                *CallbackSpec      `json:"callback,omitempty"`
	Device                  *TokenRequestSpec  `json:"device,omitempty"`
	Token                   *TokenRequestSpec  `json:"token,omitempty"`
	Credential              *CredentialMapping `json:"credential,omitempty"`
	Response                *DeviceRespSpec    `json:"response,omitempty"`
	Userinfo                *UserinfoSpec      `json:"userinfo,omitempty"`
}

type DeviceRespSpec struct {
	UserCode                string `json:"userCode,omitempty"`
	DeviceCode              string `json:"deviceCode,omitempty"`
	VerificationURI         string `json:"verificationUri,omitempty"`
	VerificationURIComplete string `json:"verificationUriComplete,omitempty"`
	Interval                string `json:"interval,omitempty"`
	ExpiresIn               string `json:"expiresIn,omitempty"`
}

type UserinfoSpec struct {
	URL   string `json:"url,omitempty"`
	Email string `json:"email,omitempty"`
}

type RefreshRule struct {
	Kind       string             `json:"kind,omitempty"`
	Hook       string             `json:"hook,omitempty"`
	Require    []string           `json:"require,omitempty"`
	Token      *TokenRequestSpec  `json:"token,omitempty"`
	Credential *CredentialMapping `json:"credential,omitempty"`
}

type EnvRule struct {
	Vars []string `json:"vars,omitempty"`
	Hook string   `json:"hook,omitempty"`
}

type AuthProviderRule struct {
	ID                 string       `json:"id"`
	Name               string       `json:"name"`
	APIKeyFormat       string       `json:"apiKeyFormat,omitempty"`
	Disabled           string       `json:"disabled,omitempty"`
	LoginWarning       string       `json:"loginWarning,omitempty"`
	StoreCredentialsAs string       `json:"storeCredentialsAs,omitempty"`
	OrgScopedIdentity  bool         `json:"orgScopedIdentity,omitempty"`
	Env                *EnvRule     `json:"env,omitempty"`
	Login              *LoginRule   `json:"login,omitempty"`
	Refresh            *RefreshRule `json:"refresh,omitempty"`
}

type ProviderConfig struct {
	ID           string   `json:"id"`
	DefaultModel string   `json:"defaultModel,omitempty"`
	EnvVars      []string `json:"envVars,omitempty"`
	Seed         *struct {
		Models []SeedModel `json:"models,omitempty"`
	} `json:"seed,omitempty"`
}

type SeedModel struct {
	ID       string `json:"id"`
	Name     string `json:"name,omitempty"`
	API      string `json:"api,omitempty"`
	Provider string `json:"provider,omitempty"`
	BaseURL  string `json:"baseUrl,omitempty"`
}

// CustomProviderEntry mirrors ~/.omp/agent/models.yml provider entries.
type CustomProviderEntry struct {
	BaseURL    string            `yaml:"baseUrl" json:"base_url"`
	API        string            `yaml:"api" json:"api"`
	APIKey     string            `yaml:"apiKey" json:"-"`
	AuthHeader bool              `yaml:"authHeader" json:"auth_header"`
	Headers    map[string]string `yaml:"headers" json:"headers,omitempty"`
	Models     []CustomModelDef  `yaml:"models" json:"models,omitempty"`
}

type CustomModelDef struct {
	ID   string `yaml:"id" json:"id"`
	Name string `yaml:"name" json:"name,omitempty"`
}

type modelsYAMLFile struct {
	Providers map[string]CustomProviderEntry `yaml:"providers"`
}

type cachedAPIKey struct {
	val     string
	expires time.Time
}

type inFlightKey struct {
	done chan struct{}
	val  string
	err  error
}

// Registry combines the 109 embedded omp providers with user custom providers from models.yml.
type Registry struct {
	Catalog *Catalog
	ByID    map[string]AuthProviderRule
	Custom  map[string]CustomProviderEntry
	OmpDir  string

	keyMu       sync.Mutex
	keyCache    map[string]cachedAPIKey
	keyInFlight map[string]*inFlightKey
	keyTTL      time.Duration
}

// LoadRegistry loads the embedded omp catalog and merges ~/.omp/agent/models.yml.
func LoadRegistry(ompAgentDir string) (*Registry, error) {
	var cat Catalog
	if err := json.Unmarshal(embeddedCatalogJSON, &cat); err != nil {
		return nil, fmt.Errorf("parse embedded catalog: %w", err)
	}
	reg := &Registry{
		Catalog:     &cat,
		ByID:        make(map[string]AuthProviderRule, len(cat.Auth.Providers)),
		Custom:      make(map[string]CustomProviderEntry),
		OmpDir:      ompAgentDir,
		keyCache:    make(map[string]cachedAPIKey),
		keyInFlight: make(map[string]*inFlightKey),
		keyTTL:      60 * time.Second,
	}
	for _, p := range cat.Auth.Providers {
		reg.ByID[p.ID] = p
	}
	if ompAgentDir != "" {
		reg.loadModelsYAML(filepath.Join(ompAgentDir, "models.yml"))
	}
	return reg, nil
}

func (r *Registry) loadModelsYAML(path string) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var mf modelsYAMLFile
	if err := yaml.Unmarshal(raw, &mf); err != nil {
		return
	}
	for id, entry := range mf.Providers {
		r.Custom[id] = entry
		if _, exists := r.ByID[id]; !exists {
			r.ByID[id] = AuthProviderRule{
				ID:           id,
				Name:         id + " (omp models.yml)",
				APIKeyFormat: "bearer",
				Login:        &LoginRule{Kind: "api-key"},
			}
		}
	}
}

// DefaultBaseURLAndAPI returns the effective base URL, API dialect, and default model for a provider.
func (r *Registry) DefaultBaseURLAndAPI(providerID string) (baseURL, apiDialect, defaultModel string) {
	if custom, ok := r.Custom[providerID]; ok {
		model := ""
		if len(custom.Models) > 0 {
			model = custom.Models[0].ID
		}
		return strings.TrimRight(custom.BaseURL, "/"), custom.API, model
	}
	if pc, ok := r.Catalog.Providers[providerID]; ok {
		defaultModel = pc.DefaultModel
		if pc.Seed != nil && len(pc.Seed.Models) > 0 {
			baseURL = strings.TrimRight(pc.Seed.Models[0].BaseURL, "/")
			apiDialect = pc.Seed.Models[0].API
			if defaultModel == "" {
				defaultModel = pc.Seed.Models[0].ID
			}
		}
	}
	switch providerID {
	case "anthropic":
		if baseURL == "" {
			baseURL = "https://api.anthropic.com"
		}
		apiDialect = "anthropic-messages"
	case "openai":
		if baseURL == "" {
			baseURL = "https://api.openai.com/v1"
		}
		if apiDialect == "" {
			apiDialect = "openai-responses"
		}
	case "openai-codex":
		if baseURL == "" {
			baseURL = "https://chatgpt.com/backend-api/codex"
		}
		apiDialect = "openai-codex-responses"
	case "openrouter":
		if baseURL == "" {
			baseURL = "https://openrouter.ai/api/v1"
		}
		if apiDialect == "" {
			apiDialect = "openai-completions"
		}
	case "google":
		if baseURL == "" {
			baseURL = "https://generativelanguage.googleapis.com/v1beta"
		}
		if apiDialect == "" {
			apiDialect = "google-generative-ai"
		}
	}
	return baseURL, apiDialect, defaultModel
}

// ResolveCustomAPIKey evaluates a models.yml apiKey value:
//   - `!command ...` runs the helper command (like omp's `qwen-subscription-key.cjs` or `spark-llm-key.cjs`)
//   - ALL_CAPS_ENV_NAME reads os.Getenv(name)
//   - literal string is returned directly
func (r *Registry) ResolveCustomAPIKey(ctx context.Context, raw string) (string, error) {
	spec := strings.TrimSpace(raw)
	if spec == "" {
		return "", nil
	}
	if strings.HasPrefix(spec, "!") {
		ttl := r.keyTTL
		if ttl <= 0 {
			ttl = 60 * time.Second
		}
		r.keyMu.Lock()
		if r.keyCache == nil {
			r.keyCache = make(map[string]cachedAPIKey)
		}
		if r.keyInFlight == nil {
			r.keyInFlight = make(map[string]*inFlightKey)
		}
		if hit, ok := r.keyCache[spec]; ok && time.Now().Before(hit.expires) {
			r.keyMu.Unlock()
			return hit.val, nil
		}
		if fl, ok := r.keyInFlight[spec]; ok {
			r.keyMu.Unlock()
			select {
			case <-fl.done:
				return fl.val, fl.err
			case <-ctx.Done():
				return "", ctx.Err()
			}
		}
		fl := &inFlightKey{done: make(chan struct{})}
		r.keyInFlight[spec] = fl
		r.keyMu.Unlock()

		cmdline := strings.TrimSpace(strings.TrimPrefix(spec, "!"))
		cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		var cmd *exec.Cmd
		if runtime.GOOS == "windows" {
			cmd = exec.CommandContext(cctx, "cmd", "/C", cmdline)
		} else {
			cmd = exec.CommandContext(cctx, "sh", "-c", cmdline)
		}
		if r.OmpDir != "" {
			cmd.Dir = r.OmpDir
		}
		var out bytes.Buffer
		cmd.Stdout = &out
		err := cmd.Run()
		cancel()
		val := strings.TrimSpace(out.String())
		if err != nil {
			err = fmt.Errorf("resolve custom apiKey command: %w", err)
		}

		r.keyMu.Lock()
		fl.val, fl.err = val, err
		if err == nil && val != "" {
			r.keyCache[spec] = cachedAPIKey{val: val, expires: time.Now().Add(ttl)}
		}
		delete(r.keyInFlight, spec)
		close(fl.done)
		r.keyMu.Unlock()
		return val, err
	}
	if v := strings.TrimSpace(os.Getenv(spec)); v != "" {
		return v, nil
	}
	// If it looks like an unset env var name, treat as missing rather than literal token.
	if isEnvVarName(spec) {
		return "", nil
	}
	return spec, nil
}

func isEnvVarName(s string) bool {
	if s == "" {
		return false
	}
	for i, ch := range s {
		if ch == '_' || (ch >= 'A' && ch <= 'Z') || (i > 0 && ch >= '0' && ch <= '9') {
			continue
		}
		return false
	}
	return true
}

// EnvVarsForProvider returns all declared env var names for a provider.
func (r *Registry) EnvVarsForProvider(providerID string) []string {
	seen := map[string]bool{}
	var out []string
	add := func(list []string) {
		for _, v := range list {
			if v != "" && !seen[v] {
				seen[v] = true
				out = append(out, v)
			}
		}
	}
	if p, ok := r.ByID[providerID]; ok && p.Env != nil {
		add(p.Env.Vars)
	}
	if pc, ok := r.Catalog.Providers[providerID]; ok {
		add(pc.EnvVars)
	}
	if custom, ok := r.Custom[providerID]; ok && isEnvVarName(custom.APIKey) {
		add([]string{custom.APIKey})
	}
	return out
}

// AllProviderIDs returns sorted provider IDs (custom + 109 catalog providers).
func (r *Registry) AllProviderIDs() []string {
	ids := make([]string, 0, len(r.ByID))
	for id := range r.ByID {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}
