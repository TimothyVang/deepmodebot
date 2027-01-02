package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

var harnessIds []string = []string{"agy", "claude", "codex", "omp", "direct"}

type StudioConfig struct {
	BindAddr         string   `json:"bind_addr"`
	UseSubscription  bool     `json:"use_subscription"`
	CaBundle         string   `json:"ca_bundle"`
	RepoRoot         string   `json:"repo_root"`
	WorktreesDir     string   `json:"worktrees_dir"`
	DefaultHarness   string   `json:"default_harness"`
	AllowedHarnesses []string `json:"allowed_harnesses"`
	HarnessPriority  []string `json:"harness_priority"`
	DefaultSandbox   string   `json:"default_sandbox"`
	MaxIterations    int32    `json:"max_iterations"`
	MaxRejections    int32    `json:"max_rejections"`
	StallLimit       int32    `json:"stall_limit"`
	DBPath           string   `json:"db_path"`
	OmpAgentDir      *string  `json:"omp_agent_dir"`
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *StudioConfig) SetDefaults() {
	v.BindAddr = "127.0.0.1:8765"
	v.UseSubscription = true
	v.DefaultHarness = "auto"
	v.AllowedHarnesses = []string{"agy", "claude", "codex", "omp", "direct"}
	v.HarnessPriority = []string{"agy", "claude", "codex", "omp", "direct"}
	v.DefaultSandbox = "worktree"
	v.MaxIterations = 8
	v.MaxRejections = 12
	v.StallLimit = 3
}

type RepoStudio struct {
	DefaultHarness  string   `json:"default_harness"`
	MaxRejections   int32    `json:"max_rejections"`
	StallLimit      int32    `json:"stall_limit"`
	DefaultSandbox  string   `json:"default_sandbox"`
	HarnessPriority []string `json:"harness_priority"`
}

type RepoSettings struct {
	Studio RepoStudio `json:"studio"`
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *RepoSettings) SetDefaults() {
	v.Studio = RepoStudio{}
}

func studioConfig(h *Host, repo string) StudioConfig {
	home := deepmodebotHome(h)
	raw, err := h.Fs.ReadText(nativeJoin(home, "runtime.json"))
	if err != nil {
		raw = "{}"
	}
	cfg, err := jsonx.Decode[StudioConfig](raw)
	if err != nil {
		cfg = StudioConfig{
			BindAddr:         "127.0.0.1:8765",
			UseSubscription:  true,
			DefaultHarness:   "auto",
			AllowedHarnesses: []string{"agy", "claude", "codex", "omp", "direct"},
			HarnessPriority:  []string{"agy", "claude", "codex", "omp", "direct"},
			DefaultSandbox:   "worktree",
			MaxIterations:    8,
			MaxRejections:    12,
			StallLimit:       3,
		}
	}
	bind := rt.Or(h.Env.Var("DMB_STUDIO_ADDR"), "")
	if !(bind == "") {
		cfg.BindAddr = bind
	}
	local, err := h.Fs.ReadText(nativeJoin(repo, ".deepmodebot.json"))
	if err != nil {
		local = "{}"
	}
	settings, err := jsonx.Decode[RepoSettings](local)
	if err != nil {
		settings = RepoSettings{Studio: RepoStudio{}}
	}
	pref := settings.Studio
	if cfg.RepoRoot == "" {
		cfg.RepoRoot = repo
	}
	if !(pref.DefaultHarness == "") {
		cfg.DefaultHarness = pref.DefaultHarness
	}
	if pref.MaxRejections > 0 {
		cfg.MaxRejections = pref.MaxRejections
	}
	if pref.StallLimit > 0 {
		cfg.StallLimit = pref.StallLimit
	}
	if cfg.MaxRejections <= 0 {
		cfg.MaxRejections = 12
	}
	if cfg.StallLimit <= 0 {
		cfg.StallLimit = 3
	}
	if !(pref.DefaultSandbox == "") {
		cfg.DefaultSandbox = pref.DefaultSandbox
	}
	if !(len(pref.HarnessPriority) == 0) {
		cfg.HarnessPriority = slices.Clone(pref.HarnessPriority)
	}
	db := rt.Or(h.Env.Var("DMB_STUDIO_DB"), "")
	if !(db == "") {
		cfg.DBPath = db
	}
	if cfg.DBPath == "" {
		git, _ := h.Fs.Exists(nativeJoin(repo, ".git"))
		var v string
		if git {
			v = nativeJoin(repo, ".deepmodebot")
		} else {
			v = home
		}
		cfg.DBPath = nativeJoin(v, "studio.db")
	}
	if cfg.OmpAgentDir == nil {
		cfg.OmpAgentDir = new(nativeJoin(homeDir(h), ".omp/agent"))
	}
	return cfg
}

func harnessPath(h *Host, id string) string {
	windows := sys.Target() == sys.Windows
	suffixes := []string{""}
	if windows {
		ext := rt.Or(h.Env.Var("PATHEXT"), ".COM;.EXE;.BAT;.CMD")
		for _, item := range rt.Split(ext, ";") {
			if !(rt.Trim(item) == "") {
				suffixes = append(suffixes, rt.AsciiLower(rt.Trim(item)))
			}
		}
	}
	path := rt.Or(h.Env.Var("PATH"), "")
	var v string
	if windows {
		v = ";"
	} else {
		v = ":"
	}
	for _, entry := range rt.Split(path, v) {
		var dir string
		if windows {
			dir = rt.Replace(entry, "\"", "")
		} else {
			dir = entry
		}
		for _, suffix := range suffixes {
			candidate := nativeJoin(dir, id+suffix)
			info, err := h.Fs.StatFollow(candidate)
			if err != nil {
				continue
			}
			if info.Kind == sys.KindFile {
				return candidate
			}
		}
	}
	return ""
}

func allowedHarness(cfg StudioConfig, id string) bool {
	return len(cfg.AllowedHarnesses) == 0 || slices.Contains(cfg.AllowedHarnesses, "*") || slices.Contains(cfg.AllowedHarnesses, id)
}

type Harness struct {
	ID        string
	Label     string
	Binary    string
	Installed bool
	Allowed   bool
	Mode      string
}

// Only query availability metadata. Never fetch credential data into the CLI.
func providerAvailable(h *Host, path string, local bool) (bool, error) {
	v, _ := h.Fs.Exists(path)
	if !v {
		return false, nil
	}
	db, err := openDB(path, true)
	if err != nil {
		return false, err
	}
	defer func() {
		SqliteClose(db)
	}()
	var table string
	if local {
		table = "local_credentials"
	} else {
		table = "auth_credentials"
	}
	ok := !local
	if ok {
		v2, _ := hasBlockTable(db)
		ok = v2
	}
	hasBlocks := ok
	var filter string
	if hasBlocks {
		filter = " AND NOT EXISTS (SELECT 1 FROM auth_credential_blocks WHERE credential_id=c.id AND blocked_until_ms > (julianday('now') - 2440587.5)*86400000)"
	} else {
		filter = ""
	}
	stmt, err := prepare(db, "SELECT DISTINCT provider FROM "+table+" c WHERE COALESCE(disabled_cause,'')=''"+filter)
	if err != nil {
		return false, err
	}
	defer func() {
		SqliteFinalize(stmt)
	}()
	for {
		v3, err := nextRow(db, stmt)
		if err != nil {
			return false, err
		}
		if !v3 {
			break
		}
		if providerKnown(columnText(stmt, 0)) {
			return true, nil
		}
	}
	return false, nil
}

func hasBlockTable(db int) (bool, error) {
	stmt, err := prepare(db, "SELECT 1 FROM sqlite_master WHERE type='table' AND name='auth_credential_blocks'")
	if err != nil {
		return false, err
	}
	defer func() {
		SqliteFinalize(stmt)
	}()
	v, err := nextRow(db, stmt)
	if err != nil {
		return false, err
	}
	return v, nil
}

func directAvailable(h *Host, cfg StudioConfig) bool {
	v, _ := providerAvailable(h, cfg.DBPath, true)
	if v {
		return true
	}
	omp := rt.Or(cfg.OmpAgentDir, "")
	if !(omp == "") {
		v2, _ := providerAvailable(h, nativeJoin(omp, "agent.db"), false)
		if v2 {
			return true
		}
	}
	for _, name := range providerEnvNames() {
		if !(rt.Trim(rt.Or(h.Env.Var(name), "")) == "") {
			return true
		}
	}
	return false
}

func detectHarnesses(h *Host, cfg StudioConfig) []Harness {
	var list []Harness
	for _, id := range harnessIds {
		var label string
		switch id {
		case "agy":
			label = "Google Antigravity CLI"
		case "claude":
			label = "Claude Code CLI"
		case "codex":
			label = "OpenAI Codex CLI"
		case "omp":
			label = "oh-my-pi (omp) CLI"
		default:
			label = "Direct Provider Agent (Blood Tool Loop over 109 omp OAuth/Maven/Spark providers)"
		}
		direct := id == "direct"
		var binaryValue string
		if direct {
			binaryValue = ""
		} else {
			binaryValue = harnessPath(h, id)
		}
		var installed bool
		if direct {
			installed = directAvailable(h, cfg)
		} else {
			installed = !(binaryValue == "")
		}
		var mode string
		if direct {
			mode = "provider-gateway"
		} else {
			mode = "subscription-cli"
		}
		list = append(list, Harness{ID: id, Label: label, Binary: binaryValue, Installed: installed, Allowed: allowedHarness(cfg, id), Mode: mode})
	}
	return list
}

func padField(value string, width int) string {
	var text strings.Builder
	text.WriteString(value)
	for len(text.String()) < width {
		text.WriteString(" ")
	}
	return text.String()
}

func harnessesCLI(h *Host, args []string) (byte, error) {
	v, err := realPath(h, ".")
	if err != nil {
		return 0, err
	}
	list := detectHarnesses(h, studioConfig(h, v))
	json := slices.Contains(args, "--json") || slices.Contains(args, "-json")
	var rows []string
	for _, hValue := range list {
		if json {
			var file string
			if hValue.Binary == "" {
				file = ""
			} else {
				file = ",\"binary\":" + jsonx.Encode(hValue.Binary)
			}
			rows = append(rows, `{"id":"`+hValue.ID+`","label":`+jsonx.Encode(hValue.Label)+file+",\"installed\":"+strconv.FormatBool(hValue.Installed)+",\"allowed\":"+strconv.FormatBool(hValue.Allowed)+`,"mode":"`+hValue.Mode+`","supports_fs":true}`)
		} else {
			var state string
			if hValue.Installed {
				state = "ready"
			} else {
				state = "missing"
			}
			if !hValue.Allowed {
				state += " (disabled)"
			}
			rows = append(rows, padField(hValue.ID, 8)+" "+padField(state, 18)+" "+padField(hValue.Mode, 18)+" "+hValue.Label)
		}
	}
	var text string
	if json {
		raw := "[" + strings.Join(rows, ",") + "]"
		v2, err := jsonx.Pretty(raw)
		if err != nil {
			v2 = raw
		}
		text = v2
	} else {
		text = strings.Join(rows, "\n")
	}
	if err := h.Stdio.Write([]byte(text + "\n")); err != nil {
		return 0, err
	}
	return 0, nil
}
