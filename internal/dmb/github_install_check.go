package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

var ghbKeyVars []string = []string{"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "OPENAI_API_KEY", "CODEX_API_KEY", "GEMINI_API_KEY", "GOOGLE_API_KEY", "CLAUDE_CODE_USE_BEDROCK", "CLAUDE_CODE_USE_VERTEX", "CLAUDE_CODE_USE_FOUNDRY"}

func ghbSubscriptionEnv(h *Host) rt.Map[string, string] {
	var env rt.Map[string, string]
	for _, pair := range h.Env.Entries() {
		key, err := rt.Text(pair.Key)
		if err != nil {
			continue
		}
		if slices.Contains(ghbKeyVars, rt.AsciiUpper(key)) {
			continue
		}
		value, err := rt.Text(pair.Value)
		if err != nil {
			continue
		}
		env.Insert(key, value)
	}
	return env
}

func ghbOpenssl(h *Host) *string {
	if found := doctorTool(h, "openssl"); found != nil {
		return new(*found)
	}
	if sys.Target() == sys.Windows {
		for _, path := range []string{`C:\Program Files\Git\usr\bin\openssl.exe`, `C:\Program Files (x86)\Git\usr\bin\openssl.exe`} {
			if fileExists(h, path) {
				return new(path)
			}
		}
	}
	return nil
}

func ghbDetectAgents(h *Host) []string {
	var agents []string
	for _, name := range []string{"omp", "claude", "codex", "gemini", "agy", "cursor", "copilot", "opencode"} {
		if doctorTool(h, name) != nil {
			agents = append(agents, name)
		}
	}
	return agents
}

type GhbToolCheck struct {
	Name   string `json:"name,required"`
	OK     bool   `json:"ok,required"`
	Detail string `json:"detail,required"`
}

type GhbInstallReport struct {
	Brand           string         `json:"brand,required"`
	Tools           []GhbToolCheck `json:"tools,required"`
	Agents          []string       `json:"agents,required"`
	AppConfigured   bool           `json:"app_configured,required"`
	BotConfigExists bool           `json:"bot_config_exists,required"`
	Ready           bool           `json:"ready,required"`
}

func ghbInstalledTool(h *Host, name, hint string) GhbToolCheck {
	var found *string
	if name == "openssl" {
		found = ghbOpenssl(h)
	} else {
		found = doctorTool(h, name)
	}
	found2 := found
	if found2 == nil {
		found2 = new("missing (" + hint + ")")
	}
	return GhbToolCheck{Name: name, OK: found != nil, Detail: *found2}
}

func ghbToolChecks(h *Host) []GhbToolCheck {
	checks := []GhbToolCheck{ghbInstalledTool(h, "git", "https://git-scm.com/downloads"), ghbInstalledTool(h, "gh", "https://cli.github.com"), ghbInstalledTool(h, "openssl", "ships with Git for Windows; brew/apt install openssl"), ghbInstalledTool(h, "npm", "https://nodejs.org")}
	if checks[1].OK {
		code, stdout, err := installDoctorCommand(h, "gh", []string{"api", "user", "-q", ".login"})
		if err != nil {
			code, stdout = 1, ""
		}
		login := rt.Trim(stdout)
		var detail string
		if login == "" {
			detail = "gh is not logged in: run `gh auth login`"
		} else {
			detail = "gh logged in as " + login
		}
		checks = append(checks, GhbToolCheck{Name: "gh-auth", OK: code == 0 && !(login == ""), Detail: detail})
	}
	checks = append(checks, ghbInstalledTool(h, "acpx", "npm install -g acpx@0.22"))
	return checks
}

func ghbReady(tools []GhbToolCheck, agents []string, configured bool) bool {
	for _, tool := range tools {
		if ciIn([]string{"git", "gh", "openssl"}, tool.Name) && !tool.OK {
			return false
		}
	}
	return configured && !(len(agents) == 0)
}

func ghbReport(h *Host, brand jsonx.Value, app, bot string) GhbInstallReport {
	tools := ghbToolChecks(h)
	agents := ghbDetectAgents(h)
	appConfigured := fileExists(h, app)
	ready := ghbReady(tools, agents, appConfigured)
	return GhbInstallReport{
		Brand:           boardDisplay(brand, "name", ""),
		Tools:           tools,
		Agents:          agents,
		AppConfigured:   appConfigured,
		BotConfigExists: fileExists(h, bot),
		Ready:           ready,
	}
}

func ghbMark(ok bool) string {
	if ok {
		return "ok"
	}
	return "missing"
}

func ghbCheckText(report GhbInstallReport, app string) string {
	var text strings.Builder
	text.WriteString(report.Brand + " bots: checking the setup, changing nothing\n")
	for _, tValue := range report.Tools {
		text.WriteString("  [" + ghbMark(tValue.OK) + "] " + tValue.Name + ": " + tValue.Detail + "\n")
	}
	var agents string
	if len(report.Agents) == 0 {
		agents = "(none)"
	} else {
		agents = strings.Join(report.Agents, ", ")
	}
	text.WriteString("  agents: " + agents + "\n  [" + ghbMark(report.AppConfigured) + "] GitHub App config (" + app + ")\n")
	return text.String()
}
