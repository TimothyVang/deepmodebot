package config

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

// RuntimeConfig holds user-level and repo-level settings for dmb-studio.
type RuntimeConfig struct {
	BindAddr          string            `json:"bind_addr"`
	AuthToken         string            `json:"auth_token,omitempty"`
	DBPath            string            `json:"db_path"`
	ArtifactsDir      string            `json:"artifacts_dir"`
	WorktreesDir      string            `json:"worktrees_dir"`
	OmpAgentDir       string            `json:"omp_agent_dir"`
	CABundle          string            `json:"ca_bundle,omitempty"`
	UseSubscription   bool              `json:"use_subscription"`
	AllowedHarnesses  []string          `json:"allowed_harnesses"`
	HarnessPriority   []string          `json:"harness_priority"`
	DefaultHarness    string            `json:"default_harness"`
	DefaultSandbox    string            `json:"default_sandbox"`
	MaxRejections     int               `json:"max_rejections"`
	StallLimit        int               `json:"stall_limit"`
	MaxIterations     int               `json:"max_iterations"`
	ExtraEnv          map[string]string `json:"extra_env,omitempty"`
	DeepmodeRoot       string            `json:"deepmode_root,omitempty"`
	RepoRoot           string            `json:"repo_root,omitempty"`
	EnableOmpReadSync  bool              `json:"enable_omp_read_sync"`
	EnableMutate       bool              `json:"enable_mutate"`
	EnableBlindedJudge bool              `json:"enable_blinded_judge"`
	RevertOnFail       bool              `json:"revert_on_fail"`
}

func homeDir() string {
	h, err := os.UserHomeDir()
	if err != nil {
		return "."
	}
	return h
}

func detectCABundle() string {
	candidates := []string{
		os.Getenv("DMB_CA_BUNDLE"),
		os.Getenv("SSL_CERT_FILE"),
		os.Getenv("NODE_EXTRA_CA_CERTS"),
		filepath.Join(homeDir(), ".omp", "certs", "dod-pke-ca-chain.pem"),
	}
	for _, c := range candidates {
		if c != "" {
			if st, err := os.Stat(c); err == nil && !st.IsDir() {
				return c
			}
		}
	}
	return ""
}

// Default returns sensible defaults rooted under ~/.deepmodebot or the given repo.
func Default(repoRoot string) *RuntimeConfig {
	home := homeDir()
	base := filepath.Join(home, ".deepmodebot")
	if repoRoot != "" {
		if st, err := os.Stat(filepath.Join(repoRoot, ".git")); err == nil && (st.IsDir() || st.Mode().IsRegular()) {
			base = filepath.Join(repoRoot, ".deepmodebot")
		}
	}
	return &RuntimeConfig{
		BindAddr:          "127.0.0.1:8765",
		DBPath:            filepath.Join(base, "studio.db"),
		ArtifactsDir:      filepath.Join(base, "artifacts"),
		WorktreesDir:      filepath.Join(base, "worktrees"),
		OmpAgentDir:       filepath.Join(home, ".omp", "agent"),
		CABundle:          detectCABundle(),
		UseSubscription:   true,
		AllowedHarnesses:  []string{"agy", "claude", "codex", "omp", "direct"},
		HarnessPriority:   []string{"agy", "claude", "codex", "omp", "direct"},
		DefaultHarness:    "auto",
		DefaultSandbox:    "worktree",
		MaxRejections:     12,
		StallLimit:        3,
		MaxIterations:     8,
		RepoRoot:          repoRoot,
		EnableOmpReadSync: true,
	}
}

// Load merges defaults -> ~/.deepmodebot/runtime.json -> <repo>/.deepmodebot.json -> env overrides.
func Load(repoRoot string) *RuntimeConfig {
	cfg := Default(repoRoot)
	home := homeDir()
	mergeJSONFile(filepath.Join(home, ".deepmodebot", "runtime.json"), cfg)
	if repoRoot != "" {
		mergeRepoConfig(filepath.Join(repoRoot, ".deepmodebot.json"), cfg)
	}
	if v := os.Getenv("DMB_STUDIO_ADDR"); v != "" {
		cfg.BindAddr = v
	}
	if v := os.Getenv("DMB_STUDIO_DB"); v != "" {
		cfg.DBPath = v
	}
	if v := os.Getenv("DMB_STUDIO_TOKEN"); v != "" {
		cfg.AuthToken = v
	}
	if v := os.Getenv("DMB_DEEPMODE_ROOT"); v != "" {
		cfg.DeepmodeRoot = v
	}
	if v, ok := parseEnvBool("DMB_STUDIO_ENABLE_MUTATE"); ok {
		cfg.EnableMutate = v
	}
	if v, ok := parseEnvBool("DMB_STUDIO_ENABLE_BLINDED_JUDGE"); ok {
		cfg.EnableBlindedJudge = v
	}
	if v, ok := parseEnvBool("DMB_STUDIO_REVERT_ON_FAIL"); ok {
		cfg.RevertOnFail = v
	}
	if cfg.CABundle == "" {
		cfg.CABundle = detectCABundle()
	}
	return cfg
}

func parseEnvBool(key string) (bool, bool) {
	v, exists := os.LookupEnv(key)
	if !exists {
		return false, false
	}
	switch v {
	case "1", "true", "TRUE", "yes", "on":
		return true, true
	case "0", "false", "FALSE", "no", "off":
		return false, true
	default:
		return false, false
	}
}

func mergeJSONFile(path string, cfg *RuntimeConfig) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return
	}
	_ = json.Unmarshal(raw, cfg)
}

type repoStudioPatch struct {
	DefaultHarness     string   `json:"default_harness"`
	DefaultSandbox     string   `json:"default_sandbox"`
	HarnessPriority    []string `json:"harness_priority"`
	MaxRejections      int      `json:"max_rejections"`
	StallLimit         int      `json:"stall_limit"`
	EnableMutate       *bool    `json:"enable_mutate"`
	EnableBlindedJudge *bool    `json:"enable_blinded_judge"`
	RevertOnFail       *bool    `json:"revert_on_fail"`
}

type repoConfigFile struct {
	Studio *repoStudioPatch `json:"studio"`
}

func mergeRepoConfig(path string, cfg *RuntimeConfig) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var wrapper repoConfigFile
	if err := json.Unmarshal(raw, &wrapper); err == nil && wrapper.Studio != nil {
		s := wrapper.Studio
		if s.DefaultHarness != "" {
			cfg.DefaultHarness = s.DefaultHarness
		}
		if s.DefaultSandbox != "" {
			cfg.DefaultSandbox = s.DefaultSandbox
		}
		if len(s.HarnessPriority) > 0 {
			cfg.HarnessPriority = s.HarnessPriority
		}
		if s.MaxRejections > 0 {
			cfg.MaxRejections = s.MaxRejections
		}
		if s.StallLimit > 0 {
			cfg.StallLimit = s.StallLimit
		}
		if s.EnableMutate != nil {
			cfg.EnableMutate = *s.EnableMutate
		}
		if s.EnableBlindedJudge != nil {
			cfg.EnableBlindedJudge = *s.EnableBlindedJudge
		}
		if s.RevertOnFail != nil {
			cfg.RevertOnFail = *s.RevertOnFail
		}
	}
}

// SaveUserConfig persists user runtime settings to ~/.deepmodebot/runtime.json.
func SaveUserConfig(cfg *RuntimeConfig) error {
	dir := filepath.Join(homeDir(), ".deepmodebot")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "runtime.json"), append(raw, '\n'), 0o600)
}

// IsHarnessAllowed checks whether the given harness ID is permitted by user config.
func (c *RuntimeConfig) IsHarnessAllowed(id string) bool {
	if len(c.AllowedHarnesses) == 0 {
		return true
	}
	for _, h := range c.AllowedHarnesses {
		if h == id || h == "*" {
			return true
		}
	}
	return false
}

// HTTPClient returns an *http.Client that trusts both system roots and the configured CA bundle (e.g. DoD PKE).
func (c *RuntimeConfig) HTTPClient(timeout time.Duration) *http.Client {
	pool, err := x509.SystemCertPool()
	if err != nil || pool == nil {
		pool = x509.NewCertPool()
	}
	if c.CABundle != "" {
		if pemBytes, err := os.ReadFile(c.CABundle); err == nil {
			pool.AppendCertsFromPEM(pemBytes)
		}
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.TLSClientConfig = &tls.Config{
		RootCAs:    pool,
		MinVersion: tls.VersionTLS12,
	}
	if timeout <= 0 {
		timeout = 120 * time.Second
	}
	return &http.Client{
		Transport: tr,
		Timeout:   timeout,
	}
}
