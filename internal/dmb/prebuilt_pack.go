package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

// npm selects files according to its own pack rules. Validate the full plan
// before copying anything, then check the final archive listing independently.
func packResult(raw, version string) (jsonx.Value, error) {
	invalid := UsageError{Message: "expected npm pack to report one deepmodebot archive for version " + version}
	v, err := jsonx.Parse(raw)
	if err != nil {
		v = jsonx.Value{}
	}
	if !v.IsList() {
		return jsonx.Value{}, invalid
	}
	items := v.Items()
	if len(items) != 1 {
		return jsonx.Value{}, invalid
	}
	name := boardDisplay(items[0], "filename", "")
	if name != "deepmodebot-"+version+".tgz" || !workerRelative(name) || strings.Contains(name, "/") || strings.Contains(name, "\\") || strings.Contains(name, ":") {
		return jsonx.Value{}, invalid
	}
	return items[0], nil
}

func packForbidden(path string) bool {
	name := rt.AsciiLower(structureLeaf(path))
	if ciIn([]string{"cargo.toml", "cargo.lock", "rust-toolchain", "rust-toolchain.toml", "pyproject.toml", "pipfile", "pipfile.lock", "uv.lock", "poetry.lock"}, name) {
		return true
	}
	for _, suffix := range []string{".py", ".pyc", ".pyi", ".pyw", ".pyz", ".ipynb", ".rs"} {
		if strings.HasSuffix(name, suffix) {
			return true
		}
	}
	return strings.HasPrefix(name, "requirements") && strings.HasSuffix(name, ".txt")
}

func packPaths(plan jsonx.Value) ([]string, error) {
	var paths []string
	var seen rt.Set[string]
	for _, entry := range rulesRows(plan, "files") {
		path := rt.Or(hookString(entry, "path"), "")
		if !workerRelative(path) || strings.Contains(path, "\\") || strings.Contains(path, ":") || seen.Has(path) {
			return nil, UsageError{Message: "invalid or duplicate npm file: " + path}
		}
		if packForbidden(path) {
			return nil, UsageError{Message: "Rust or Python file in release: " + path}
		}
		seen.Insert(path)
		paths = append(paths, path)
	}
	if !seen.Has("package.json") {
		return nil, UsageError{Message: "missing package.json in npm plan"}
	}
	return paths, nil
}

func packCommand(h *Host) (sys.Command, error) {
	cli := rt.Or(h.Env.Var("npm_execpath"), "")
	if cli == "" && sys.Target() != sys.Windows {
		return sys.NewCommand("npm"), nil
	}
	found := sys.Which(h.Env, h.Fs, "node", sys.BinaryOnly)
	if found == nil {
		return sys.Command{}, UsageError{Message: "node is required for npm pack"}
	}
	node := *found
	cmd := sys.NewCommand(node)
	dir, err := rt.ParentPathIn(rt.HostFlavor(), node)
	if err != nil {
		dir = "."
	}
	var script string
	if cli == "" {
		script = nativeJoin(dir, "node_modules/npm/bin/npm-cli.js")
	} else {
		script = wsAbsolute(h, cli)
	}
	if !fileExists(h, script) {
		return sys.Command{}, UsageError{Message: "cannot locate npm-cli.js, set npm_execpath"}
	}
	cmd.Args = append(cmd.Args, script)
	return cmd, nil
}

func packNpm(h *Host, root string, destination, version string) (jsonx.Value, error) {
	cmd, err := packCommand(h)
	if err != nil {
		return jsonx.Value{}, err
	}
	cmd.Cwd = root
	cmd.TimeoutNs = 120000000000
	for _, flag := range []string{"pack", "--offline", "--ignore-scripts", "--json", "--no-update-notifier"} {
		cmd.Args = append(cmd.Args, flag)
	}
	if destination == "" {
		cmd.Args = append(cmd.Args, "--dry-run")
	} else {
		cmd.Args = append(cmd.Args, "--pack-destination")
		cmd.Args = append(cmd.Args, destination)
	}
	output, err := h.Process.Run(cmd)
	if err != nil {
		switch failure := err.(type) {
		case sys.Nonzero:
			return jsonx.Value{}, UsageError{Message: "npm pack failed: " + rt.Trim(failure.Output.Stderr)}
		case sys.IoError:
			return jsonx.Value{}, UsageError{Message: "cannot run npm pack: " + gateMapError(failure.Kind)}
		default:
			panic("unreachable")
		}
	}
	v, err := packResult(output.Stdout, version)
	if err != nil {
		return jsonx.Value{}, err
	}
	return v, nil
}

func packCopy(h *Host, root, source string, paths []string) error {
	for _, path := range paths {
		if strings.HasPrefix(path, "prebuilt/") {
			continue
		}
		src := nativeJoin(root, path)
		dst := nativeJoin(source, path)
		if !installPlain(h, src) || !fileExists(h, src) {
			return UsageError{Message: "missing or linked npm file: " + path}
		}
		parent, err := rt.ParentPathIn(rt.HostFlavor(), dst)
		if err != nil {
			return UsageError{Message: "invalid package path: " + path}
		}
		if err := h.Fs.MakeDirAll(parent); err != nil {
			return UsageError{Message: "cannot create " + parent}
		}
		if _, err := h.Fs.CopyFileWith(src, dst, sys.CopyOptions{Overwrite: sys.FailIfExists}); err != nil {
			return UsageError{Message: "cannot stage npm file: " + path}
		}
	}
	return nil
}

func packLocal(h *Host, root string, source, version string) error {
	binaryValue, err := studioExecutable(h)
	if err != nil {
		return UsageError{Message: "cannot locate the running executable"}
	}
	v, err := packNpm(h, root, "", version)
	if err != nil {
		return err
	}
	paths, err := packPaths(v)
	if err != nil {
		return err
	}
	if err := h.Fs.CreateDirMode(source, 448); err != nil {
		return UsageError{Message: "cannot create " + source}
	}
	if err := packCopy(h, root, source, paths); err != nil {
		return err
	}
	if err := prebuiltStage(h, source, binaryValue, version, true); err != nil {
		return err
	}
	return nil
}

func packArchive(h *Host, root string, args []string) (_ string, err error) {
	staged := len(args) == 3 && args[2] == "--staged"
	if !staged && len(args) != 2 || args[1] == "" {
		return "", UsageError{Message: "usage: dmb prebuilt pack NEW_DIR [--staged]"}
	}
	version, err := prebuiltVersion(h, root)
	if err != nil {
		return "", err
	}
	dest := wsAbsolute(h, args[1])
	if !installPlain(h, dest) {
		return "", UsageError{Message: "refusing linked package destination"}
	}
	if staged {
		if err := prebuiltRun(h, root, []string{"verify"}); err != nil {
			return "", err
		}
	}
	if err := h.Fs.CreateDirMode(dest, 448); err != nil {
		return "", UsageError{Message: "expected a new directory: " + dest}
	}
	defer func() {
		if err != nil && !cqSymlink(h, dest) {
			_ = h.Fs.RemoveTree(dest)
		}
	}()
	var source string
	if staged {
		source = root
	} else {
		source = nativeJoin(dest, "source")
	}
	if !staged {
		if err := packLocal(h, root, source, version); err != nil {
			return "", err
		}
	}
	result, err := packNpm(h, source, dest, version)
	if err != nil {
		return "", err
	}
	paths, err := packPaths(result)
	if err != nil {
		return "", err
	}
	for _, path := range []string{"native/data/regression/main.go", "internal/dmb/relay_adapter.go", "prebuilt/manifest.json"} {
		if !slices.Contains(paths, path) {
			return "", UsageError{Message: "missing release file: " + path}
		}
	}
	if !fileExists(h, nativeJoin(dest, boardDisplay(result, "filename", ""))) {
		return "", UsageError{Message: "missing npm archive"}
	}
	if !staged {
		if err := h.Fs.RemoveTree(source); err != nil {
			return "", UsageError{Message: "cannot clean package staging directory"}
		}
	}
	return result.Encode(), nil
}
