package dmb

import (
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type InstallAgyPaths struct {
	Src  string
	Dst  string
	Home string
}

func installAgyLocked(text string) bool {
	low := rt.AsciiLower(text)
	return strings.Contains(low, "being used by another process") || strings.Contains(low, "access is denied") || strings.Contains(low, "ebusy") || strings.Contains(low, "eperm")
}

func installAgyFinish(h *Host, paths InstallAgyPaths, version string, result InstallCommand) ClientResult {
	method := "agy plugin install"
	if !result.OK {
		ok := !installAgyLocked(result.Out)
		if !ok {
			v, _ := h.Fs.Exists(paths.Dst)
			ok = !v
		}
		if ok {
			return installFailed("agy", method, result)
		}
		// Only the plugin's own directory may be mirrored. Mirroring prunes stale files.
		name, _ := rt.FileNameIn(rt.HostFlavor(), paths.Dst)
		ok2 := name != installPlugin
		if !ok2 {
			v2, _ := inside(h, paths.Dst, paths.Home)
			ok2 = !v2
		}
		ok3 := ok2
		if !ok3 {
			v3, err := inside(h, paths.Home, paths.Dst)
			if err != nil {
				v3 = true
			}
			ok3 = v3
		}
		if ok3 {
			return ClientResult{ID: "agy", OK: false, Detail: "refusing unmanaged plugin destination: " + paths.Dst}
		}
		if err := installMirror(h, paths.Src, paths.Dst); err != nil {
			failure := err.(UsageError)
			return ClientResult{
				ID:     "agy",
				OK:     false,
				Detail: "agy is running and holds plugin files (" + failure.Message + "); close agy and it retries next hour",
			}
		}
		method = "in-place copy (agy was running)"
	}
	left := installTreeDiffs(h, paths.Src, paths.Dst, 5)
	if !(len(left) == 0) {
		return ClientResult{
			ID:     "agy",
			OK:     false,
			Detail: "files still differ after " + method + " (" + strings.Join(left, ", ") + "); retries next hour",
		}
	}
	return ClientResult{ID: "agy", OK: true, Detail: "installed " + version + " via " + method + " (files verified)"}
}

func installEnsureAgy(h *Host, pkgRoot string, version, home string) ClientResult {
	src := nativeJoin(pkgRoot, "plugins/"+installPlugin)
	found := installPluginInfo(h, "agy")
	if found == nil {
		found = new(jsonx.Value{})
	}
	var info jsonx.Value = *found
	found2 := hookString(info, "path")
	if found2 == nil {
		found2 = new(nativeJoin(home, ".gemini/config/plugins/"+installPlugin))
	}
	dst := *found2
	if len(installTreeDiffs(h, src, dst, 5)) == 0 {
		return ClientResult{ID: "agy", OK: true, Detail: "already " + version + " (files verified)"}
	}
	result := installCommand(h, "agy", []string{"plugin", "install", src})
	return installAgyFinish(h, InstallAgyPaths{Src: src, Dst: dst, Home: home}, version, result)
}

func installUninstallFailure(plugin, market InstallCommand) string {
	first := firstChars(rt.Trim(plugin.Out), 160)
	second := firstChars(rt.Trim(market.Out), 160)
	if !(first == "") && !(second == "") {
		return "plugin uninstall failed (" + first + "); marketplace remove failed (" + second + ")"
	}
	if !(first == "") {
		return "plugin uninstall failed (" + first + ")"
	}
	if !(second == "") {
		return "marketplace remove failed (" + second + ")"
	}
	return "plugin uninstall exited " + strconv.Itoa(int(plugin.Code)) + " and marketplace remove exited " + strconv.Itoa(int(market.Code))
}

func installUninstallClient(h *Host, id string) ClientResult {
	found := installClientByID(id)
	if found == nil {
		return ClientResult{ID: id, OK: false, Detail: "unknown client: " + id}
	}
	client := *found
	if id == "agy" {
		result := installCommand(h, client.Bin, []string{"plugin", "uninstall", installPlugin})
		var detail string
		if result.OK {
			detail = "removed plugin"
		} else if rt.Trim(result.Out) == "" {
			detail = "agy plugin uninstall exited " + strconv.Itoa(int(result.Code))
		} else {
			detail = firstChars(rt.Trim(result.Out), 200)
		}
		return ClientResult{ID: "agy", OK: result.OK, Detail: detail}
	}
	var action string
	if id == "codex" {
		action = "remove"
	} else {
		action = "uninstall"
	}
	plugin := installCommand(h, client.Bin, []string{"plugin", action, installPluginID})
	market := installCommand(h, client.Bin, []string{"plugin", "marketplace", "remove", installMarketplaceValue})
	ok := plugin.OK || market.OK
	var detail2 string
	if ok {
		detail2 = "removed plugin and marketplace"
	} else {
		detail2 = installUninstallFailure(plugin, market)
	}
	return ClientResult{ID: id, OK: ok, Detail: detail2}
}
