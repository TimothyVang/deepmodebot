package dmb

import (
	"encoding/hex"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func installPackageValid(h *Host, dir string) bool {
	return !(dir == "") && fileExists(h, nativeJoin(dir, "package.json")) && wsIsDir(h, nativeJoin(dir, "plugins/deepmodebot"))
}

func installGitRoot(h *Host) *string {
	dir := wsReal(h, ".")
	for {
		v, _ := h.Fs.Exists(nativeJoin(dir, ".git"))
		if v {
			return new(dir)
		}
		parent, err := rt.ParentPathIn(rt.HostFlavor(), dir)
		if err != nil {
			return nil
		}
		if parent == dir {
			return nil
		}
		dir = parent
	}
}

func installPkgLocal(h *Host, state InstallState) *string {
	saved := rt.Trim(rt.Or(state.PkgRoot, ""))
	if installPackageValid(h, saved) {
		return new(wsReal(h, saved))
	}
	for _, key := range []string{"DMB_DEEPMODE_ROOT", "DEEPMODE_REPO_ROOT"} {
		dir := rt.Trim(rt.Or(h.Env.Var(key), ""))
		ok := dir == ""
		if !ok {
			v, _ := h.Fs.Exists(dir)
			ok = !v
		}
		if ok {
			continue
		}
		if installPackageValid(h, dir) {
			return new(wsReal(h, dir))
		}
		break
	}
	exe, _ := studioExecutable(h)
	for !(exe == "") {
		parent, err := rt.ParentPathIn(rt.HostFlavor(), exe)
		if err != nil {
			break
		}
		if parent == exe {
			break
		}
		if installPackageValid(h, parent) {
			return new(wsReal(h, parent))
		}
		exe = parent
	}
	if installPackageValid(h, ".") {
		return new(wsReal(h, "."))
	}
	found := installGitRoot(h)
	if found == nil {
		return nil
	}
	git := *found
	if installPackageValid(h, git) {
		return new(git)
	}
	return nil
}

func installNpmRoot(h *Host, doctor bool) *string {
	output := ""
	if doctor {
		code, stdout, err := installDoctorCommand(h, "npm", []string{"root", "-g"})
		if err != nil {
			failure := err.(UsageError)
			h.Stdio.Eprintln("deepmodebot doctor: npm package lookup " + failure.Message)
			return nil
		}
		if code != 0 {
			return nil
		}
		output = stdout
	} else {
		result := installCommand(h, "npm", []string{"root", "-g"})
		if !result.OK {
			return nil
		}
		output = result.Stdout
	}
	if rt.Trim(output) == "" {
		return nil
	}
	dir := nativeJoin(rt.Trim(output), "deepmodebot")
	if installPackageValid(h, dir) {
		return new(wsReal(h, dir))
	}
	return nil
}

func installPkgRoot(h *Host, state InstallState, doctor bool) (string, error) {
	if found := installPkgLocal(h, state); found != nil {
		return *found, nil
	}
	if found2 := installNpmRoot(h, doctor); found2 != nil {
		return *found2, nil
	}
	return "", UsageError{Message: "cannot locate a verified deepmodebot package root containing plugins/deepmodebot; run `dmb setup` from a deepmodebot checkout or set DMB_DEEPMODE_ROOT (or DEEPMODE_REPO_ROOT)"}
}

func installPkgVersion(h *Host, root string) string {
	raw, err := h.Fs.ReadText(nativeJoin(root, "package.json"))
	if err != nil {
		return dmbVersion
	}
	value, err := jsonx.Parse(raw)
	if err != nil {
		return dmbVersion
	}
	return boardDisplay(value, "version", dmbVersion)
}

func installExecutableFingerprint(h *Host, path string) (string, error) {
	data, err := h.Fs.Read(path)
	if err != nil {
		failure := err.(sys.IoError)
		return "", UsageError{Message: path + ": " + gateMapError(failure.Kind)}
	}
	return hex.EncodeToString(rt.SHA256(data)), nil
}

func installRuntimeFingerprint(h *Host, root string) (string, error) {
	plugin := nativeJoin(root, "plugins/deepmodebot")
	stack := []string{""}
	var files []string
	for !(len(stack) == 0) {
		rel, ok := rt.Pop(&stack)
		if !ok {
			break
		}
		dir := nativeJoin(plugin, rel)
		entries, err := h.Fs.List(dir)
		if err != nil {
			failure := err.(sys.IoError)
			return "", UsageError{Message: dir + ": " + gateMapError(failure.Kind)}
		}
		for _, entry := range entries {
			name := entry.Name
			var path string
			if rel == "" {
				path = name
			} else {
				path = rel + "/" + name
			}
			if entry.Kind == sys.KindSymlink {
				return "", UsageError{Message: "runtime contains symlink: " + nativeJoin(plugin, path)}
			}
			if entry.Kind == sys.KindDir {
				stack = append(stack, path)
			} else if entry.Kind == sys.KindFile {
				files = append(files, path)
			}
		}
	}
	rt.Sort(files)
	var rows [][]string
	for _, path := range files {
		digest, err := installExecutableFingerprint(h, nativeJoin(plugin, path))
		if err != nil {
			return "", err
		}
		rows = append(rows, []string{path, digest})
	}
	return hex.EncodeToString(rt.SHA256([]byte(jsonx.Encode(rows)))), nil
}
