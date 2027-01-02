package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type AgyCheckReport struct {
	OK                   bool     `json:"ok"`
	AgyCLI               *string  `json:"agy_cli"`
	AgyVersion           *string  `json:"agy_version"`
	SettingsPath         string   `json:"settings_path,required"`
	SettingsValid        bool     `json:"settings_valid"`
	PluginDir            string   `json:"plugin_dir,required"`
	PluginValid          bool     `json:"plugin_valid"`
	HooksValid           bool     `json:"hooks_valid"`
	GlobalMcpServers     []string `json:"global_mcp_servers"`
	WorkspaceMcpServers  []string `json:"workspace_mcp_servers"`
	ToolDispatchSelfTest bool     `json:"tool_dispatch_self_test"`
	Warnings             []string `json:"warnings"`
	Errors               []string `json:"errors"`
}

func agyJoin(base, child string) string {
	if base == "" || strings.HasSuffix(base, "/") || strings.HasSuffix(base, "\\") {
		return base + child
	}
	var sep string
	if sys.Target() == sys.Windows {
		sep = "\\"
	} else {
		sep = "/"
	}
	return base + sep + child
}

func agyCheckDoc(h *Host, path string) (jsonx.Value, error) {
	raw, err := h.Fs.ReadText(path)
	if err != nil {
		return jsonx.Value{}, UsageError{Message: "cannot read " + path}
	}
	v, err := jsonx.Parse(raw)
	if err != nil {
		bad := err.(jsonx.Bad)
		return jsonx.Value{}, UsageError{Message: guardJSONError(raw, bad)}
	}
	return v, nil
}

func agyCheckMcp(h *Host, path string, errorsValue *[]string) []string {
	if !fileExists(h, path) {
		return []string{}
	}
	doc, err := agyCheckDoc(h, path)
	if err != nil {
		failure := err.(UsageError)
		*errorsValue = append(*errorsValue, "invalid MCP config "+path+": "+failure.Message)
		return []string{}
	}
	v, _ := doc.Get("mcpServers")
	names := slices.Clone(decisionFields(v).Keys())
	rt.Sort(names)
	return names
}

func agyCheckSettings(h *Host, path string, errorsValue *[]string) bool {
	if !fileExists(h, path) {
		*errorsValue = append(*errorsValue, "settings.json not found at "+path)
		return false
	}
	doc, err := agyCheckDoc(h, path)
	if err != nil {
		failure := err.(UsageError)
		*errorsValue = append(*errorsValue, path+": invalid JSON ("+failure.Message+")")
		return false
	}
	if doc.IsObject() {
		return true
	}
	*errorsValue = append(*errorsValue, path+": settings.json is not a JSON object")
	return false
}

func agyCheckPlugin(h *Host, dir string, errorsValue *[]string) bool {
	path := agyJoin(dir, ".antigravity-plugin/plugin.json")
	if !fileExists(h, path) {
		*errorsValue = append(*errorsValue, "deepmodebot plugin not installed at "+dir)
		return false
	}
	doc, err := agyCheckDoc(h, path)
	if err != nil {
		failure := err.(UsageError)
		*errorsValue = append(*errorsValue, "invalid plugin.json: "+failure.Message)
		return false
	}
	if hookString(doc, "name") != nil && hookString(doc, "version") != nil {
		return true
	}
	*errorsValue = append(*errorsValue, path+": plugin.json missing required name or version")
	return false
}

func agyCheckHooks(h *Host, dir string, errorsValue *[]string) bool {
	path := agyJoin(dir, "hooks/hooks.json")
	if !fileExists(h, path) {
		path = agyJoin(dir, "hooks.json")
	}
	if !fileExists(h, path) {
		*errorsValue = append(*errorsValue, "hooks.json not found under "+dir)
		return false
	}
	doc, err := agyCheckDoc(h, path)
	if err != nil {
		failure := err.(UsageError)
		*errorsValue = append(*errorsValue, "invalid hooks JSON "+path+": "+failure.Message)
		return false
	}
	if doc.IsObject() {
		return true
	}
	*errorsValue = append(*errorsValue, path+" is not a JSON object")
	return false
}

func agyCheckDispatch(h *Host) bool {
	if found := sys.Which(h.Env, h.Fs, "dmb", sys.AllowScripts); found != nil && installCommand(h, *found, []string{"--version"}).OK {
		return true
	}
	exe, err := studioExecutable(h)
	if err != nil {
		return false
	}
	for range 2 {
		v, err := rt.ParentPathIn(rt.HostFlavor(), exe)
		if err != nil {
			break
		}
		exe = v
		binaryValue := agyJoin(exe, "dmb"+sys.ExeSuffix)
		if fileExists(h, binaryValue) {
			return installCommand(h, binaryValue, []string{"--version"}).OK
		}
	}
	return false
}

func agyCheckReport(h *Host, home, workspace string) AgyCheckReport {
	report := AgyCheckReport{
		SettingsPath: agyJoin(home, ".gemini/antigravity-cli/settings.json"),
		PluginDir:    agyJoin(home, ".gemini/config/plugins/deepmodebot"),
		AgyCLI:       doctorTool(h, "agy"),
	}
	if report.AgyCLI != nil {
		result := installCommand(h, *report.AgyCLI, []string{"--version"})
		if result.OK {
			report.AgyVersion = new(rt.Trim(result.Stdout))
		}
	} else {
		report.Warnings = append(report.Warnings, "`agy` CLI not found on PATH")
	}
	report.SettingsValid = agyCheckSettings(h, report.SettingsPath, &report.Errors)
	report.PluginValid = agyCheckPlugin(h, report.PluginDir, &report.Errors)
	report.HooksValid = agyCheckHooks(h, report.PluginDir, &report.Errors)
	report.GlobalMcpServers = agyCheckMcp(h, agyJoin(home, ".gemini/config/mcp_config.json"), &report.Errors)
	report.WorkspaceMcpServers = agyCheckMcp(h, agyJoin(workspace, ".agents/mcp_config.json"), &report.Errors)
	for _, name := range report.WorkspaceMcpServers {
		if slices.Contains(report.GlobalMcpServers, name) {
			report.Warnings = append(report.Warnings, "workspace .agents/mcp_config.json defines "+jsonx.Encode(name)+", which is shadowed by global mcp_config.json")
		}
	}
	report.ToolDispatchSelfTest = report.AgyVersion != nil || agyCheckDispatch(h)
	if !report.ToolDispatchSelfTest {
		report.Errors = append(report.Errors, "tool dispatch probe failed: neither `agy --version` nor `dmb --version` succeeded")
	}
	report.OK = len(report.Errors) == 0 && report.SettingsValid && report.PluginValid && report.HooksValid && report.ToolDispatchSelfTest
	return report
}

func agyCheckCLI(h *Host, args []string) byte {
	home := homeDir(h)
	workspace := wsAbsolute(h, ".")
	json := false
	i := 0
	for i < len(args) {
		arg := args[i]
		i++
		if arg == "-h" || arg == "--help" {
			rulesPrint(h, "Usage: dmb check-agy [--workspace DIR] [--home DIR] [--json]")
			return 0
		}
		if arg == "--json" {
			json = true
		}
		if i >= len(args) {
			continue
		}
		if arg == "--home" {
			home = args[i]
			i++
		} else if arg == "--workspace" {
			workspace = args[i]
			i++
		}
	}
	r := agyCheckReport(h, home, workspace)
	if json {
		rulesPrint(h, prettyJSON(jsonx.Encode(r)))
	} else {
		var cli string
		if r.AgyCLI != nil {
			cli = "Some(" + jsonx.Encode(*r.AgyCLI) + ")"
		} else {
			cli = "None"
		}
		rulesPrint(h, "check-agy: ok="+strconv.FormatBool(r.OK)+" cli="+cli+" plugin="+strconv.FormatBool(r.PluginValid)+" hooks="+strconv.FormatBool(r.HooksValid)+" global_mcp="+strconv.Itoa(len(r.GlobalMcpServers)))
		for _, warning := range r.Warnings {
			rulesPrint(h, "  warn: "+warning)
		}
		for _, errorValue := range r.Errors {
			rulesPrint(h, "  error: "+errorValue)
		}
	}
	if r.OK {
		return 0
	}
	return 1
}
