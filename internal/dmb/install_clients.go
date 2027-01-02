package dmb

import (
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

const installMarketplaceValue string = "deepmodebot"

const installPlugin string = "deepmodebot"

const installPluginID string = "deepmodebot@deepmodebot"

type ClientResult struct {
	ID     string `json:"id,required"`
	OK     bool   `json:"ok,required"`
	Detail string `json:"detail,required"`
}

type ClientMeta struct {
	ID    string
	Label string
	Bin   string
}

var installClients []ClientMeta = []ClientMeta{ClientMeta{ID: "claude", Label: "Claude Code", Bin: "claude"}, ClientMeta{ID: "omp", Label: "omp", Bin: "omp"}, ClientMeta{ID: "codex", Label: "Codex", Bin: "codex"}, ClientMeta{ID: "agy", Label: "Google Antigravity", Bin: "agy"}}

func installClientByID(id string) *ClientMeta {
	for _, meta := range installClients {
		if meta.ID == id {
			return new(meta)
		}
	}
	return nil
}

type InstallCommand struct {
	OK     bool
	Code   int32
	Stdout string
	Stderr string
	Out    string
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *InstallCommand) SetDefaults() {
	v.Code = 1
}

func installCommand(h *Host, bin string, args []string) InstallCommand {
	var exe string
	if sys.Target() == sys.Windows {
		exe = rt.Or(proofPathProgram(h, bin), bin)
	} else {
		exe = bin
	}
	cmd, err := ompCommand(h, exe, args)
	if err != nil {
		failure := err.(UsageError)
		return InstallCommand{Stderr: failure.Message, Out: failure.Message, Code: 1}
	}
	result, err := h.Process.Run(cmd)
	if err != nil {
		switch failure := err.(type) {
		case sys.Nonzero:
			result = failure.Output
		case sys.IoError:
			text := gateMapError(failure.Kind)
			return InstallCommand{Stderr: text, Out: text, Code: 1}
		}
	}
	var exit int32
	if result.Status.Exited() {
		exit = int32(result.Status.Number)
	} else {
		exit = 1
	}
	out := result.Stdout + result.Stderr
	return InstallCommand{OK: exit == 0, Code: exit, Stdout: result.Stdout, Stderr: result.Stderr, Out: out}
}

func installFailed(id, step string, result InstallCommand) ClientResult {
	lines := rt.Split(result.Out, "\n")
	var start int
	if len(lines) > 3 {
		start = len(lines) - 3
	} else {
		start = 0
	}
	var tail []string
	end := len(lines)
	for i := start; i < end; i++ {
		tail = append(tail, lines[i])
	}
	summary := firstChars(strings.Join(tail, " "), 300)
	return ClientResult{ID: id, OK: false, Detail: step + " failed (" + strconv.Itoa(int(result.Code)) + "): " + summary}
}

func installCommandJSON(result InstallCommand) *jsonx.Value {
	if !result.OK {
		return nil
	}
	v, err := jsonx.Parse(rt.Trim(result.Stdout))
	if err != nil {
		return nil
	}
	return new(v)
}

func installInstalledPlugins(id string, inventory jsonx.Value) ([]jsonx.Value, error) {
	var entries jsonx.Value
	switch id {
	case "claude", "agy":
		entries = inventory
	case "omp":
		v, _ := inventory.Get("marketplace")
		entries = v
	case "codex":
		v2, _ := inventory.Get("installed")
		entries = v2
	default:
		entries = jsonx.Value{}
	}
	if !entries.IsList() {
		return nil, UsageError{Message: "unexpected plugin inventory format"}
	}
	items := entries.Items()
	var key string
	switch id {
	case "agy":
		key = "name"
	case "codex":
		key = "pluginId"
	default:
		key = "id"
	}
	var identity string
	if id == "agy" {
		identity = installPlugin
	} else {
		identity = installPluginID
	}
	var out []jsonx.Value
	for i := range len(items) {
		var plugin jsonx.Value = items[i]
		if rt.Or(hookString(plugin, key), "") != identity {
			continue
		}
		if id == "omp" {
			v3, _ := plugin.Get("entries")
			if !v3.IsList() {
				return nil, UsageError{Message: "unexpected omp plugin entries format"}
			}
			children := v3.Items()
			for j := range len(children) {
				out = append(out, children[j])
			}
		} else {
			out = append(out, plugin)
		}
	}
	return out, nil
}

func installFirstPlugin(id string, inventory jsonx.Value) *jsonx.Value {
	// Setup follows the first matching omp group even when a later group has entries.
	if id == "omp" {
		for _, row := range rulesRows(inventory, "marketplace") {
			if rt.Equal(hookString(row, "id"), new(installPluginID)) {
				entries := rulesRows(row, "entries")
				if len(entries) == 0 {
					return nil
				}
				return new(entries[0])
			}
		}
		return nil
	}
	entries, err := installInstalledPlugins(id, inventory)
	if err != nil {
		return nil
	}
	if len(entries) == 0 {
		return nil
	}
	return new(entries[0])
}

func installPluginInfo(h *Host, id string) *jsonx.Value {
	found := installClientByID(id)
	if found == nil {
		return nil
	}
	client := *found
	found2 := installCommandJSON(installCommand(h, client.Bin, []string{"plugin", "list", "--json"}))
	if found2 == nil {
		return nil
	}
	var data jsonx.Value = *found2
	return installFirstPlugin(id, data)
}

func installInstalledVersion(h *Host, id string) *string {
	found := installPluginInfo(h, id)
	if found == nil {
		return nil
	}
	var plugin jsonx.Value = *found
	return hookString(plugin, "version")
}

func installMentions(h *Host, value jsonx.Value, pkgRoot string) bool {
	source := rt.AsciiLower(rt.Replace(value.Encode(), "\\\\", "/"))
	root := rt.AsciiLower(rt.Replace(wsReal(h, pkgRoot), "\\", "/"))
	end := len(root)
	for end > 0 && root[end-1] == 47 {
		end--
	}
	return strings.Contains(source, root[:end])
}

func installSource(id string, result InstallCommand) *jsonx.Value {
	if id == "omp" {
		if !result.OK {
			return nil
		}
		for _, line := range rt.Lines(result.Stdout) {
			text := rt.Trim(line)
			if !strings.HasPrefix(text, installMarketplaceValue) || len(text) == len(installMarketplaceValue) {
				continue
			}
			rest := text[len(installMarketplaceValue):len(text)]
			if rt.IsSpace(rt.DecodeChar(rest, 0).C) {
				return new(cockpitStr(rt.Trim(rest)))
			}
		}
		return nil
	}
	found := installCommandJSON(result)
	if found == nil {
		return nil
	}
	var inventory jsonx.Value = *found
	var list jsonx.Value
	if id == "codex" {
		v, _ := inventory.Get("marketplaces")
		list = v
	} else {
		list = inventory
	}
	if list.IsList() {
		items := list.Items()
		for i := range len(items) {
			if rt.Equal(hookString(items[i], "name"), new(installMarketplaceValue)) {
				return new(items[i])
			}
		}
	}
	return nil
}

func installMarketplace(h *Host, meta ClientMeta, pkgRoot string) *ClientResult {
	args := []string{"plugin", "marketplace", "list"}
	if meta.ID != "omp" {
		args = append(args, "--json")
	}
	source := installSource(meta.ID, installCommand(h, meta.Bin, args))
	if source != nil {
		if installMentions(h, *source, pkgRoot) {
			if meta.ID == "codex" {
				return nil
			}
			refresh := installCommand(h, meta.Bin, []string{"plugin", "marketplace", "update", installMarketplaceValue})
			if !refresh.OK {
				return new(installFailed(meta.ID, "refresh marketplace", refresh))
			}
			return nil
		}
		removed := installCommand(h, meta.Bin, []string{"plugin", "marketplace", "remove", installMarketplaceValue})
		if !removed.OK {
			return new(installFailed(meta.ID, "remove old marketplace", removed))
		}
	}
	added := installCommand(h, meta.Bin, []string{"plugin", "marketplace", "add", pkgRoot})
	if !added.OK {
		return new(installFailed(meta.ID, "add marketplace", added))
	}
	return nil
}

func installUpdateArgs(id string, fresh bool) []string {
	if id == "codex" {
		return []string{"plugin", "add", installPluginID}
	}
	if fresh {
		return []string{"plugin", "install", installPluginID}
	}
	if id == "omp" {
		return []string{"plugin", "upgrade", installPlugin}
	}
	return []string{"plugin", "update", installPluginID}
}

func installEnsureClient(h *Host, id string, source InstallSource) ClientResult {
	pkgRoot := source.Root
	home := source.Home
	version := source.Version
	if id == "agy" {
		return installEnsureAgy(h, pkgRoot, version, home)
	}
	found := installClientByID(id)
	if found == nil {
		return ClientResult{ID: id, OK: false, Detail: "unknown client: " + id}
	}
	meta := *found
	if found2 := installMarketplace(h, meta, pkgRoot); found2 != nil {
		return *found2
	}
	before := installInstalledVersion(h, id)
	current := rt.Equal(before, new(version))
	if !current {
		var step string
		if before == nil {
			step = "install"
		} else {
			step = "update"
		}
		update := installCommand(h, meta.Bin, installUpdateArgs(id, before == nil))
		if !update.OK {
			return installFailed(id, step, update)
		}
	}
	after := installInstalledVersion(h, id)
	if !rt.Equal(after, new(version)) {
		return ClientResult{ID: id, OK: false, Detail: "installed version is " + rt.Or(after, "none") + ", expected " + version}
	}
	count, err := installSyncClientCache(h, id, source)
	if err != nil {
		failure := err.(UsageError)
		return ClientResult{ID: id, OK: false, Detail: failure.Message}
	}
	var detail string
	if current {
		detail = "already " + version
	} else {
		detail = rt.Or(before, "none") + " -> " + version
	}
	if count > 0 && current {
		detail += " (cache synced)"
	}
	if id == "omp" {
		pruned := installPruneStaleOmpShadows(h, nativeJoin(home, ".omp/agent/skills"))
		if !(len(pruned) == 0) {
			detail += (" (removed stale shadow: " + strings.Join(pruned, ", ") + ")")
		}
		if installOmpContainExtension(h, pkgRoot, home) {
			detail += " (omp-contain-link.ts installed)"
		}
	}
	return ClientResult{ID: id, OK: true, Detail: detail}
}
