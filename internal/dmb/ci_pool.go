package dmb

import (
	"encoding/hex"
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type CiPoolConfig struct {
	Worker   string
	Cargo    string
	Rustc    string
	Common   string
	Identity string
}

type CiPool struct {
	Config  CiPoolConfig
	Storage string
	Port    uint16
	Started bool
}

func ciPoolOutput(h *Host, cmd sys.Command) (string, error) {
	out, err := h.Process.RunBytes(cmd, 0)
	if err != nil {
		failure := err.(sys.IoError)
		return "", UsageError{Message: "build worker command failed: " + gateMapError(failure.Kind)}
	}
	if out.Truncated || out.Status != sys.ExitCode(0) {
		message := rt.Trim(rt.Lossy(out.Stderr[:len(out.Stderr)]))
		return "", UsageError{Message: "build worker command failed: " + message}
	}
	v, err := rt.Text(out.Stdout)
	if err != nil {
		return "", UsageError{Message: "build worker command returned non-UTF-8 output"}
	}
	return v, nil
}

func ciPoolRun(h *Host, exe string, args []string, cwd string) (string, error) {
	cmd := sys.NewCommand(exe)
	cmd.Args = slices.Clone(args)
	cmd.Cwd = cwd
	v, err := ciPoolOutput(h, cmd)
	if err != nil {
		return "", err
	}
	return v, nil
}

func ciPoolPath(h *Host, path string) (string, error) {
	resolved, err := h.Fs.Resolve(path)
	if err != nil {
		failure := err.(sys.IoError)
		return "", UsageError{Message: "cannot resolve build path: " + gateMapError(failure.Kind)}
	}
	return stripWinNamespace(resolved), nil
}

func ciPoolExecutable(h *Host, path, root string, selected bool) (string, error) {
	if !rt.IsAbsolute(path) {
		return "", UsageError{Message: "build worker executables must have absolute paths"}
	}
	resolved, err := ciPoolPath(h, path)
	if err != nil {
		return "", err
	}
	info, err := h.Fs.Lstat(resolved)
	if err != nil {
		failure := err.(sys.IoError)
		return "", UsageError{Message: gateMapError(failure.Kind)}
	}
	ok2 := info.Kind != sys.KindFile
	if !ok2 {
		ok := !selected
		if ok {
			v, err := inside(h, resolved, root)
			if err != nil {
				v = true
			}
			ok = v
		}
		ok2 = ok
	}
	if ok2 {
		return "", UsageError{Message: "discovered build executable must be a file outside the source worktree"}
	}
	if sys.Target() == sys.Windows {
		if !strings.HasSuffix(rt.AsciiLower(resolved), ".exe") {
			return "", UsageError{Message: "build executable must be a native .exe"}
		}
	} else if info.Mode&73 == 0 {
		return "", UsageError{Message: "build executable is not executable"}
	}
	return resolved, nil
}

func ciPoolInstalled(h *Host, root, name string) (string, error) {
	found := ciResolveTool(h, root, name)
	if found == nil {
		return "", UsageError{Message: "build worker requires " + name + " on PATH"}
	}
	exe := *found
	v, err := ciPoolExecutable(h, exe, root, false)
	if err != nil {
		return "", err
	}
	return v, nil
}

func ciPoolTool(h *Host, root, name string) (string, error) {
	rustup, err := ciPoolInstalled(h, root, "rustup")
	if err != nil {
		v, err := ciPoolInstalled(h, root, name)
		if err != nil {
			return "", err
		}
		return v, nil
	}
	path, err := ciPoolRun(h, rustup, []string{"which", name}, root)
	if err != nil {
		return "", err
	}
	v, err := ciPoolExecutable(h, rt.Trim(path), root, false)
	if err != nil {
		return "", err
	}
	return v, nil
}

func ciPoolDiscover(h *Host, dir, path string) (CiPoolConfig, error) {
	root, err := ciPoolPath(h, dir)
	if err != nil {
		return CiPoolConfig{}, err
	}
	worker, err := ciPoolExecutable(h, path, root, true)
	if err != nil {
		return CiPoolConfig{}, err
	}
	git, err := ciPoolInstalled(h, root, "git")
	if err != nil {
		return CiPoolConfig{}, err
	}
	v, err := ciPoolRun(h, git, []string{"rev-parse", "--path-format=absolute", "--git-common-dir"}, root)
	if err != nil {
		return CiPoolConfig{}, err
	}
	common, err := ciPoolPath(h, rt.Trim(v))
	if err != nil {
		return CiPoolConfig{}, err
	}
	v2, err := ciPoolRun(h, git, []string{"rev-parse", "--absolute-git-dir"}, root)
	if err != nil {
		return CiPoolConfig{}, err
	}
	admin, err := ciPoolPath(h, rt.Trim(v2))
	if err != nil {
		return CiPoolConfig{}, err
	}
	if admin != common {
		v3, _ := inside(h, admin, nativeJoin(common, "worktrees"))
		if !v3 {
			return CiPoolConfig{}, UsageError{Message: "Git worktree is not registered in its common directory"}
		}
	}
	cargo, err := ciPoolTool(h, root, "cargo")
	if err != nil {
		return CiPoolConfig{}, err
	}
	rustc, err := ciPoolTool(h, root, "rustc")
	if err != nil {
		return CiPoolConfig{}, err
	}
	version, err := ciPoolRun(h, worker, []string{"--version"}, "")
	if err != nil {
		return CiPoolConfig{}, err
	}
	if !strings.HasPrefix(rt.Trim(version), "sccache ") {
		return CiPoolConfig{}, UsageError{Message: "DMB_CI_BUILD_WORKER must name sccache"}
	}
	rustVersion, err := ciPoolRun(h, rustc, []string{"-vV"}, "")
	if err != nil {
		return CiPoolConfig{}, err
	}
	cargoVersion, err := ciPoolRun(h, cargo, []string{"-V"}, "")
	if err != nil {
		return CiPoolConfig{}, err
	}
	var input strings.Builder
	input.WriteString("build-pool-v1\x00" + common + "\x00" + version + "\x00" + rustVersion + "\x00" + cargoVersion)
	for _, exe := range []string{worker, cargo, rustc} {
		found := ciFileIdentity(h, exe)
		if found == nil {
			return CiPoolConfig{}, UsageError{Message: "cannot fingerprint " + exe}
		}
		digest := *found
		input.WriteString("\x00" + exe + "\x00" + digest)
	}
	return CiPoolConfig{
		Worker:   worker,
		Cargo:    cargo,
		Rustc:    rustc,
		Common:   common,
		Identity: hex.EncodeToString(rt.SHA256([]byte(input.String()))),
	}, nil
}

func ciBuildIdentity(h *Host, root string) (string, error) {
	found := h.Env.Var("DMB_CI_BUILD_WORKER")
	if found == nil {
		return "disabled", nil
	}
	worker := *found
	v, err := ciPoolDiscover(h, root, worker)
	if err != nil {
		return "", err
	}
	return v.Identity, nil
}

func ciPoolDirectory(h *Host, parent, name string) (string, error) {
	path := nativeJoin(parent, name)
	if result := rt.TryUnit(h.Fs.CreateDirMode(path, 448)); result.Err != nil {
		errValue := result.Err.(sys.IoError)
		if errValue.Kind != sys.Exists {
			return "", UsageError{Message: "cannot create build cache: " + gateMapError(errValue.Kind)}
		}
	}
	info, err := h.Fs.Lstat(path)
	if err != nil {
		failure := err.(sys.IoError)
		return "", UsageError{Message: gateMapError(failure.Kind)}
	}
	ok := info.Kind != sys.KindDir
	if !ok {
		v, err := ciPoolPath(h, path)
		if err != nil {
			return "", err
		}
		ok = v != path
	}
	if ok {
		return "", UsageError{Message: "build cache directories must not be symlinks or redirected directories"}
	}
	return path, nil
}

func ciPoolConf(h *Host, storage string) error {
	path := nativeJoin(storage, "sccache.toml")
	if result := rt.Try(h.Fs.Lstat(path)); result.Err == nil {
		ok := result.Value.Kind != sys.KindFile || result.Value.Len != 0
		if !ok {
			v, err := ciPoolPath(h, path)
			if err != nil {
				return err
			}
			ok = v != path
		}
		if ok {
			return UsageError{Message: "build pool sccache configuration must be an empty regular file"}
		}
		return nil
	}
	fd, err := h.Fs.OpenMode(path, sys.OpenCreateNew, 384)
	if err != nil {
		failure := err.(sys.IoError)
		return UsageError{Message: "cannot create isolated sccache configuration: " + gateMapError(failure.Kind)}
	}
	_ = h.Fs.Close(fd)
	return nil
}

func ciPoolEnv(h *Host, pool CiPool, root, targets string, existing *[]string) ([]string, error) {
	var inherited []string
	if existing != nil {
		inherited = slices.Clone(*existing)
	} else {
		for _, pair := range h.Env.Entries() {
			key, err := rt.Text(pair.Key)
			if err != nil {
				continue
			}
			value, err := rt.Text(pair.Value)
			if err != nil {
				continue
			}
			inherited = append(inherited, key+"="+value)
		}
	}
	var out []string
	for _, entry := range inherited {
		key := rt.AsciiUpper(rt.SplitN(entry, "=", 2)[0])
		if strings.HasPrefix(key, "SCCACHE_") {
			continue
		}
		switch key {
		case "PATH", "RUSTC", "RUSTC_WRAPPER", "RUSTC_WORKSPACE_WRAPPER", "CARGO_INCREMENTAL", "CARGO_TARGET_DIR":
		default:
			out = append(out, entry)
		}
	}
	dir, err := rt.ParentPathIn(rt.HostFlavor(), pool.Config.Cargo)
	if err != nil {
		return nil, UsageError{Message: "missing cargo parent"}
	}
	var sep string
	if sys.Target() == sys.Windows {
		sep = ";"
	} else {
		sep = ":"
	}
	var bin string
	if strings.Contains(dir, sep) {
		if sys.Target() != sys.Windows {
			return nil, UsageError{Message: "path segment contains separator"}
		}
		bin = "\"" + dir + "\""
	} else {
		bin = dir
	}
	path := rt.Or(ciProgramFolders(h), "")
	out = append(out, "PATH="+bin+sep+path)
	out = append(out, "RUSTC="+pool.Config.Rustc)
	out = append(out, "RUSTC_WRAPPER="+pool.Config.Worker)
	out = append(out, "CARGO_INCREMENTAL=0")
	out = append(out, "CARGO_TARGET_DIR="+targets)
	out = append(out, "SCCACHE_DIR="+nativeJoin(pool.Storage, "cache"))
	out = append(out, "SCCACHE_CONF="+nativeJoin(pool.Storage, "sccache.toml"))
	out = append(out, "SCCACHE_SERVER_PORT="+strconv.Itoa(int(pool.Port)))
	out = append(out, "SCCACHE_IDLE_TIMEOUT=120")
	out = append(out, "SCCACHE_CACHE_SIZE=2G")
	out = append(out, "SCCACHE_BASEDIRS="+root)
	return out, nil
}

func ciPoolConfigure(h *Host, pool CiPool, root string, cmd *sys.Command) error {
	base, err := ciPoolPath(h, root)
	if err != nil {
		return err
	}
	key := hex.EncodeToString(rt.SHA256([]byte(base)))
	targets, err := ciPoolDirectory(h, nativeJoin(pool.Storage, "targets"), key)
	if err != nil {
		return err
	}
	env, err := ciPoolEnv(h, pool, base, targets, cmd.Env)
	if err != nil {
		return err
	}
	cmd.Env = new(env)
	return nil
}

// Hold the ephemeral port through configuration. Release it immediately before
// --start-server, which refuses a port claimed by another process.
func ciPoolWorker(h *Host, config CiPoolConfig, storage, root string, cmd *sys.Command) (CiPool, error) {
	address, err := sys.ParseSocket("127.0.0.1:0")
	if err != nil {
		return CiPool{}, UsageError{Message: "invalid loopback address"}
	}
	listener, err := h.Net.Listen(address, sys.ListenOptions{})
	if err != nil {
		failure := err.(sys.IoError)
		return CiPool{}, UsageError{Message: gateMapError(failure.Kind)}
	}
	defer func() {
		h.Net.CloseQuiet(listener)
	}()
	port, err := h.Net.LocalPort(listener)
	if err != nil {
		failure := err.(sys.IoError)
		return CiPool{}, UsageError{Message: gateMapError(failure.Kind)}
	}
	pool := CiPool{Config: config, Storage: storage, Port: port}
	if err := ciPoolConfigure(h, pool, root, cmd); err != nil {
		return CiPool{}, err
	}
	return pool, nil
}

func ciPoolStart(h *Host, root string, additional *string) (*CiPool, error) {
	found := h.Env.Var("DMB_CI_BUILD_WORKER")
	if found == nil {
		if additional != nil {
			return nil, UsageError{Message: "--build-worktree requires DMB_CI_BUILD_WORKER"}
		}
		return nil, nil
	}
	config, err := ciPoolDiscover(h, root, *found)
	if err != nil {
		return nil, err
	}
	if additional != nil {
		v, err := ciPoolDiscover(h, *additional, *found)
		if err != nil {
			return nil, err
		}
		if v.Identity != config.Identity {
			return nil, UsageError{Message: "additional build worktree must share the Git common directory and exact toolchain"}
		}
	}
	base, err := ciPoolDirectory(h, config.Common, "dmb-build-pool")
	if err != nil {
		return nil, err
	}
	storage, err := ciPoolDirectory(h, base, config.Identity)
	if err != nil {
		return nil, err
	}
	if _, err := ciPoolDirectory(h, storage, "cache"); err != nil {
		return nil, err
	}
	if _, err := ciPoolDirectory(h, storage, "targets"); err != nil {
		return nil, err
	}
	if err := ciPoolConf(h, storage); err != nil {
		return nil, err
	}
	cmd := sys.NewCommand(config.Worker)
	cmd.Args = []string{"--start-server"}
	pool, err := ciPoolWorker(h, config, storage, root, &cmd)
	if err != nil {
		return nil, err
	}
	if _, err := ciPoolOutput(h, cmd); err != nil {
		return nil, err
	}
	pool.Started = true
	return new(pool), nil
}

func ciPoolStop(h *Host, pool CiPool) {
	if !pool.Started {
		return
	}
	cmd := sys.NewCommand(pool.Config.Worker)
	if err := ciPoolConfigure(h, pool, pool.Config.Common, &cmd); err != nil {
		return
	}
	cmd.Args = []string{"--stop-server"}
	_, _ = ciPoolOutput(h, cmd)
}
