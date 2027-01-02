package dmb

import (
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func installPruneStaleOmpShadows(h *Host, skillsDir string) []string {
	var removed []string
	if !installPlain(h, skillsDir) {
		return removed
	}
	for _, name := range []string{installPlugin, "deep-mode"} {
		path := nativeJoin(skillsDir, name)
		entry, err := h.Fs.Lstat(path)
		if err != nil {
			continue
		}
		if entry.Kind != sys.KindDir {
			continue
		}
		if err := h.Fs.RemoveTree(path); err != nil {
			continue
		}
		removed = append(removed, name)
	}
	return removed
}

func installOmpContainExtension(h *Host, pkgRoot, home string) bool {
	src := nativeJoin(pkgRoot, "plugins/"+installPlugin+"/skills/"+installPlugin+"/assets/contain/omp-contain-link.ts")
	dir := nativeJoin(home, ".omp/agent/extensions")
	if !wsIsDir(h, dir) || !installPlain(h, dir) || !fileExists(h, src) {
		return false
	}
	dst, err := agentsSafeTarget(h, dir, "omp-contain-link.ts")
	if err != nil {
		return false
	}
	v, _ := h.Fs.Exists(dst + ".disabled")
	if v {
		v2, _ := h.Fs.Exists(dst)
		if !v2 {
			return false
		}
	}
	if installEqual(h, src, dst) {
		return false
	}
	bytesValue, err := h.Fs.Read(src)
	if err != nil {
		return false
	}
	if err := h.Fs.WriteAtomic(dst, bytesValue); err != nil {
		return false
	}
	return true
}

func installVersionName(version string) bool {
	if version == "" || strings.HasSuffix(version, ".") {
		return false
	}
	for i := range len(version) {
		b := version[i]
		if !(rt.IsASCIIAlnum(b) || b == 45 || b == 46 || b == 43 || b == 95) {
			return false
		}
	}
	return true
}

func installCacheDirs(id string, version, home string) []string {
	if !installVersionName(version) {
		return []string{}
	}
	switch id {
	case "claude", "codex":
		return []string{nativeJoin(home, "."+id+"/plugins/cache/"+installMarketplaceValue+"/"+installPlugin+"/"+version)}
	case "omp":
		slug := installMarketplaceValue + "___" + installPlugin + "___" + version
		return []string{nativeJoin(home, ".omp/plugins/cache/plugins/"+slug), nativeJoin(home, ".omp/agent/plugins/cache/plugins/"+slug)}
	default:
		return []string{}
	}
}

func installCacheTarget(h *Host, dir string) string {
	nested := nativeJoin(dir, "plugins/"+installPlugin)
	v, _ := h.Fs.Exists(nested)
	if v {
		return nested
	}
	return dir
}

func installSyncClientCache(h *Host, id string, source InstallSource) (int, error) {
	version := source.Version
	home := source.Home
	src := nativeJoin(source.Root, "plugins/"+installPlugin)
	if !wsIsDir(h, src) {
		return 0, UsageError{Message: "plugin source missing: " + src}
	}
	if !installVersionName(version) {
		return 0, UsageError{Message: "invalid plugin version: " + version}
	}
	updated := 0
	for _, dir := range installCacheDirs(id, version, home) {
		v, _ := h.Fs.Exists(dir)
		if !v {
			continue
		}
		dst := installCacheTarget(h, dir)
		if len(installTreeDiffs(h, src, dst, 5)) == 0 {
			continue
		}
		if err := installMirror(h, src, dst); err != nil {
			failure := err.(UsageError)
			return 0, UsageError{Message: "cannot sync " + dst + ": " + failure.Message}
		}
		remaining := installTreeDiffs(h, src, dst, 1)
		if !(len(remaining) == 0) {
			return 0, UsageError{Message: "cache mismatch after sync at " + dst + ": " + remaining[0]}
		}
		updated++
	}
	return updated, nil
}

func installInventoryRuntimePaths(id string, plugin *jsonx.Value) ([]string, error) {
	var field string
	switch id {
	case "agy":
		field = "path"
	case "claude", "omp":
		field = "installPath"
	default:
		return []string{}, nil
	}
	if plugin == nil {
		return nil, UsageError{Message: "installed plugin not listed"}
	}
	var item jsonx.Value = *plugin
	v, _ := item.Get(field)
	path := rt.Or(v.AsString(), "")
	if !rt.IsAbsolute(path) {
		return nil, UsageError{Message: "inventory did not provide an absolute plugin path"}
	}
	paths := []string{path}
	if id == "claude" {
		v2, v3 := item.Get("readFromFolder")
		if result := rt.TryOK(v2, v3, rt.NotFound{}); result.Err == nil {
			folder := rt.Or(result.Value.AsString(), "")
			if !rt.IsAbsolute(folder) {
				return nil, UsageError{Message: "inventory did not provide an absolute readFromFolder path"}
			}
			if path != folder {
				paths = append(paths, folder)
			}
		}
	}
	return paths, nil
}

func installRuntimeDiffs(h *Host, id string, source InstallSource, plugin *jsonx.Value) []string {
	version := source.Version
	home := source.Home
	src := nativeJoin(source.Root, "plugins/"+installPlugin)
	paths, err := installInventoryRuntimePaths(id, plugin)
	if err != nil {
		failure := err.(UsageError)
		return []string{failure.Message}
	}
	if len(paths) == 0 {
		if !installVersionName(version) && id == "codex" {
			return []string{"invalid plugin version: " + version}
		}
		dirs := installCacheDirs(id, version, home)
		for _, dir := range dirs {
			v, _ := h.Fs.Exists(dir)
			if v {
				paths = append(paths, installCacheTarget(h, dir))
			}
		}
		if !(len(dirs) == 0) && len(paths) == 0 {
			return []string{"managed cache not found"}
		}
	}
	var diffs []string
	for _, dst := range paths {
		for _, diff := range installTreeDiffs(h, src, dst, 5) {
			diffs = append(diffs, dst+": "+diff)
		}
	}
	return diffs
}
