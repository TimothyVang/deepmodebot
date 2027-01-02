package dmb

import (
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func homeDir(h *Host) string {
	for _, key := range []string{"HOME", "USERPROFILE"} {
		value := rt.Or(h.Env.Var(key), "")
		if !(rt.Trim(value) == "") {
			return value
		}
	}
	if found := h.Env.Var("HOMEDRIVE"); found != nil {
		if found2 := h.Env.Var("HOMEPATH"); found2 != nil {
			combined := *found + *found2
			if !(rt.Trim(combined) == "") {
				return combined
			}
		}
	}
	return "."
}

func nativeJoin(base, child string) string {
	if sys.Target() == sys.Windows {
		if rt.IsAbsolute(child) {
			return child
		}
		return rt.Replace(rt.JoinPath(rt.Replace(base, "\\", "/"), child), "/", "\\")
	}
	return rt.JoinPath(base, child)
}

func deepmodebotHome(h *Host) string {
	override := rt.Trim(rt.Or(h.Env.Var("DEEPMODEBOT_HOME"), ""))
	if !(override == "") {
		return override
	}
	return nativeJoin(homeDir(h), ".deepmodebot")
}

func expandHome(h *Host, path string) string {
	if path == "~" {
		return homeDir(h)
	}
	if strings.HasPrefix(path, "~/") || strings.HasPrefix(path, "~\\") {
		return nativeJoin(homeDir(h), path[2:len(path)])
	}
	return path
}

func stripWinNamespace(path string) string {
	if sys.Target() == sys.Windows {
		if strings.HasPrefix(path, `\\?\UNC\`) {
			return "\\\\" + path[8:len(path)]
		}
		if strings.HasPrefix(path, `\\?\`) {
			return path[4:len(path)]
		}
	}
	return path
}

// Fs.resolve rejects missing components immediately before "..". Walk
// that case one component at a time so existing symlinks still take effect.
func realPath(h *Host, path string) (string, error) {
	raw := stripWinNamespace(path)
	resolved, err := h.Fs.Resolve(raw)
	if err != nil {
		if failure, ok := err.(sys.IoError); ok && failure.Kind == sys.NotFound {
			base, err := h.Fs.Resolve(".")
			if err != nil {
				return "", err
			}
			walk := rt.StartResolve(rt.HostFlavor(), base, raw)
			for {
				found := walk.Next()
				if found == nil {
					break
				}
				// Inspect each component once, including dangling links.
				info, err := h.Fs.Lstat(*found)
				if err != nil {
					if failure2, ok2 := err.(sys.IoError); ok2 && failure2.Kind == sys.NotFound {
						continue
					}
					return "", err
				}
				if info.Kind == sys.KindSymlink {
					v, err := h.Fs.ReadLink(*found)
					if err != nil {
						return "", err
					}
					if err := sys.FollowLink(&walk, v, raw); err != nil {
						return "", err
					}
				}
			}
			resolved = walk.Path()
		} else if failure2, ok2 := err.(sys.IoError); ok2 {
			return "", sys.IoError{Kind: failure2.Kind, Path: failure2.Path}
		}
	}
	return stripWinNamespace(resolved), nil
}

func normCompareKey(h *Host, path string) (string, error) {
	v, err := realPath(h, path)
	if err != nil {
		return "", err
	}
	key := rt.Replace(stripWinNamespace(v), "\\", "/")
	n := len(key)
	for n > 1 && key[n-1] == 47 {
		n--
	}
	trimmed := key[:n]
	if sys.Target() == sys.Windows || sys.Target() == sys.MacOS {
		return rt.AsciiLower(trimmed), nil
	}
	return trimmed, nil
}

func inside(h *Host, target, root string) (bool, error) {
	path, err := normCompareKey(h, target)
	if err != nil {
		return false, err
	}
	base, err := normCompareKey(h, root)
	if err != nil {
		return false, err
	}
	ok := path == base
	if !ok {
		var v string
		if strings.HasSuffix(base, "/") {
			v = base
		} else {
			v = base + "/"
		}
		ok = strings.HasPrefix(path, v)
	}
	return ok, nil
}

func gitMetadataRoot(h *Host, worktree, marker string) (*string, error) {
	text, err := h.Fs.ReadText(marker)
	if err != nil {
		return nil, nil
	}
	for _, raw := range rt.Lines(text) {
		line := rt.Trim(raw)
		if !strings.HasPrefix(line, "gitdir:") && !strings.HasPrefix(line, "GITDIR:") {
			continue
		}
		path := rt.Trim(line[7:len(line)])
		gitdir, err := realPath(h, nativeJoin(worktree, path))
		if err != nil {
			return nil, err
		}
		v, _ := h.Fs.ReadText(rt.JoinPath(gitdir, "commondir"))
		common := rt.Trim(v)
		var dir string
		if common == "" {
			dir = gitdir
		} else {
			v2, err := realPath(h, nativeJoin(gitdir, common))
			if err != nil {
				return nil, err
			}
			dir = v2
		}
		if !strings.HasSuffix(rt.AsciiLower(rt.Replace(dir, "\\", "/")), "/.git") {
			return nil, nil
		}
		parent, err := rt.ParentPathIn(rt.HostFlavor(), dir)
		if err != nil {
			return nil, nil
		}
		v3, err := realPath(h, parent)
		if err != nil {
			return nil, err
		}
		return new(v3), nil
	}
	return nil, nil
}

// Preserve the checkout first, then append the main repository only for a
// linked worktree whose common directory actually names a .git directory.
func gitWorktreeRoots(h *Host, dir, marker string) ([]string, error) {
	roots := []string{dir}
	v, err := gitMetadataRoot(h, dir, marker)
	if err != nil {
		return nil, err
	}
	if v != nil {
		v2, err := normCompareKey(h, *v)
		if err != nil {
			return nil, err
		}
		v3, err := normCompareKey(h, dir)
		if err != nil {
			return nil, err
		}
		if v2 != v3 {
			roots = append(roots, *v)
		}
	}
	return roots, nil
}

func gitProjectRoots(h *Host, cwd string) (*[]string, error) {
	dir, err := realPath(h, cwd)
	if err != nil {
		return nil, err
	}
	v, err := h.Fs.Exists(dir)
	if err != nil {
		return nil, err
	}
	if v {
		v2, err := h.Fs.Stat(dir)
		if err != nil {
			return nil, err
		}
		if v2.Kind == sys.KindFile {
			v3, err := rt.ParentPathIn(rt.HostFlavor(), dir)
			if err != nil {
				return nil, nil
			}
			dir = v3
		}
	}
	for {
		marker := rt.JoinPath(dir, ".git")
		v4, err := h.Fs.Exists(marker)
		if err != nil {
			return nil, err
		}
		if v4 {
			v5, err := h.Fs.StatFollow(marker)
			if err != nil {
				return nil, err
			}
			kind := v5.Kind
			if kind == sys.KindDir {
				return new([]string{dir}), nil
			}
			if kind == sys.KindFile {
				v6, err := gitWorktreeRoots(h, dir, marker)
				if err != nil {
					return nil, err
				}
				return new(v6), nil
			}
		}
		parent, err := rt.ParentPathIn(rt.HostFlavor(), dir)
		if err != nil {
			return nil, nil
		}
		if parent == dir {
			return nil, nil
		}
		dir = parent
	}
}

func projectRoots(h *Host, cwd string) ([]string, error) {
	v, err := gitProjectRoots(h, cwd)
	if err != nil {
		return nil, err
	}
	found := v
	if found == nil {
		v2, err := realPath(h, cwd)
		if err != nil {
			return nil, err
		}
		found = new([]string{v2})
	}
	return *found, nil
}
