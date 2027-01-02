package dmb

import (
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type LiveSandbox struct {
	RootPath    string
	BaseCommit  string
	ContainerID string
	SshHost     string
}

type SandboxPaths struct {
	RepoRoot     string `json:"repo_root"`
	WorktreesDir string `json:"worktrees_dir"`
}

func sandboxName(tid string) (string, error) {
	var id strings.Builder
	for c := range rt.Chars(tid) {
		if len(id.String()) == 8 {
			break
		}
		if !(c >= 48 && c <= 57 || c >= 65 && c <= 90 || c >= 97 && c <= 122 || c == 45 || c == 95) {
			return "", DbError{Message: "invalid sandbox thread ID"}
		}
		id.WriteRune(rune(c))
	}
	if id.String() == "" {
		return "", DbError{Message: "invalid sandbox thread ID"}
	}
	return "th-" + id.String(), nil
}

func sandboxRepo(h *Host, base, requested string) (string, error) {
	raw := rt.Trim(requested)
	if strings.HasPrefix(raw, "-") || raw == "" {
		return "", DbError{Message: "invalid repo path"}
	}
	var path string
	if base == "" {
		path = raw
	} else {
		path = nativeJoin(base, raw)
	}
	resolved, err := h.Fs.Resolve(path)
	if err != nil {
		return "", DbError{Message: "cannot resolve repo path " + path}
	}
	root := stripWinNamespace(resolved)
	info, err := h.Fs.Stat(root)
	if err != nil {
		return "", DbError{Message: "cannot inspect repo path " + root}
	}
	if info.Kind != sys.KindDir {
		return "", DbError{Message: "not a directory: " + root}
	}
	if !(base == "") {
		v, _ := inside(h, root, base)
		if !v {
			return "", DbError{Message: "repo path outside configured workspace root"}
		}
	}
	return root, nil
}

func sandboxDestination(h *Host, base string, parent, name string) (string, error) {
	v, _ := inside(h, parent, base)
	if !v {
		return "", DbError{Message: "worktrees dir outside configured root"}
	}
	if err := h.Fs.MakeDirAll(parent); err != nil {
		return "", DbError{Message: "mkdir worktrees dir: " + parent}
	}
	dir, err := sandboxRepo(h, base, parent)
	if err != nil {
		return "", err
	}
	target := nativeJoin(dir, name)
	// lstat also detects dangling links. Do not adopt an existing checkout.
	occupied, err := func() (bool, error) {
		if _, err := h.Fs.Lstat(target); err != nil {
			return false, err
		}
		return true, nil
	}()
	if err != nil {
		if failure, ok := err.(sys.IoError); ok && failure.Kind == sys.NotFound {
			occupied = false
		} else if _, ok := err.(sys.IoError); ok {
			occupied = true
		}
	}
	ok := occupied
	if !ok {
		v2, _ := inside(h, target, dir)
		ok = !v2
	}
	if ok {
		return "", DbError{Message: "unsafe or occupied sandbox path: " + target}
	}
	return target, nil
}

func createSandbox(h *Host, repo string, tier, tid string) (LiveSandbox, error) {
	var name string
	if tier == "none" || tier == "local" {
		name = ""
	} else {
		v, err := sandboxName(tid)
		if err != nil {
			return LiveSandbox{}, err
		}
		name = v
	}
	v2, err := namedSandbox(h, repo, tier, name)
	if err != nil {
		return LiveSandbox{}, err
	}
	return v2, nil
}

func namedSandbox(h *Host, repo string, tier, name string) (LiveSandbox, error) {
	if tier == "ssh" {
		v, err := sshSandbox(h, repo, name)
		if err != nil {
			return LiveSandbox{}, err
		}
		return v, nil
	}
	if !(tier == "") && tier != "none" && tier != "local" && tier != "worktree" && tier != "docker" {
		return LiveSandbox{}, DbError{Message: "unsupported sandbox tier \"" + tier + "\""}
	}
	home := deepmodebotHome(h)
	runtimeValue := nativeJoin(home, "runtime.json")
	raw, err := h.Fs.ReadText(runtimeValue)
	if err != nil {
		if failure, ok := err.(sys.IoError); ok && failure.Kind == sys.NotFound {
			raw = "{}"
		} else {
			return LiveSandbox{}, DbError{Message: "cannot read " + runtimeValue}
		}
	}
	cfg, err := jsonx.Decode[SandboxPaths](raw)
	if err != nil {
		return LiveSandbox{}, DbError{Message: "invalid sandbox paths in " + runtimeValue}
	}
	root, err := sandboxRepo(h, cfg.RepoRoot, repo)
	if err != nil {
		return LiveSandbox{}, err
	}
	if tier == "none" {
		return LiveSandbox{RootPath: root, BaseCommit: ""}, nil
	}
	marker, err := h.Fs.Exists(nativeJoin(root, ".git"))
	if err != nil {
		marker = true
	}
	if tier == "docker" {
		if !boxValidName(name) {
			return LiveSandbox{}, DbError{Message: "invalid sandbox name \"" + name + "\""}
		}
		base, parent, err := sandboxParent(h, root, home, cfg, marker)
		if err != nil {
			return LiveSandbox{}, err
		}
		v, err := sandboxDestination(h, base, parent, name)
		if err != nil {
			return LiveSandbox{}, err
		}
		v2, err := boxDockerCreate(h, parent, v, name)
		if err != nil {
			return LiveSandbox{}, err
		}
		return v2, nil
	}
	for _, key := range []string{"GIT_DIR", "GIT_WORK_TREE", "GIT_COMMON_DIR", "GIT_INDEX_FILE"} {
		if h.Env.Var(key) != nil {
			return LiveSandbox{}, DbError{Message: "cannot select sandbox repository while " + key + " is set"}
		}
	}
	head := rt.Or(gitText(h, root, []string{"rev-parse", "--verify", "HEAD"}), "")
	if tier == "local" {
		return LiveSandbox{RootPath: root, BaseCommit: head}, nil
	}
	if !boxValidName(name) {
		return LiveSandbox{}, DbError{Message: "invalid sandbox name \"" + name + "\""}
	}
	git := rt.Or(gitText(h, root, []string{"rev-parse", "--is-inside-work-tree"}), "") == "true"
	if marker && !git || git && head == "" {
		return LiveSandbox{}, DbError{Message: "git worktree add failed: no usable repository HEAD"}
	}
	base2, parent2, err := sandboxParent(h, root, home, cfg, marker)
	if err != nil {
		return LiveSandbox{}, err
	}
	target, err := sandboxDestination(h, base2, parent2, name)
	if err != nil {
		return LiveSandbox{}, err
	}
	if err := sandboxCheckout(h, root, head, git, target); err != nil {
		return LiveSandbox{}, err
	}
	path, err := sandboxRepo(h, parent2, target)
	if err != nil {
		return LiveSandbox{}, err
	}
	var v3 string
	if git {
		v3 = head
	} else {
		v3 = ""
	}
	return LiveSandbox{RootPath: path, BaseCommit: v3}, nil
}

func sandboxCheckout(h *Host, root, head string, git bool, target string) error {
	if git {
		cmd := sys.NewCommand("git")
		cmd.Cwd = root
		// Pin the checkout to the base recorded for this run.
		cmd.Args = []string{"worktree", "add", "--detach", target, head}
		if _, err := h.Process.Run(cmd); err != nil {
			switch failure := err.(type) {
			case sys.Nonzero:
				msg := rt.Trim(failure.Output.Stderr)
				return DbError{Message: "git worktree add failed: " + msg}
			case sys.IoError:
				return DbError{Message: "git worktree add failed: cannot launch git"}
			default:
				panic("unreachable")
			}
		}
	} else if err := h.Fs.MakeDirAll(target); err != nil {
		return DbError{Message: "mkdir sandbox dir: " + target}
	}
	return nil
}

func sandboxParent(h *Host, root, home string, cfg SandboxPaths, marker bool) (string, string, error) {
	if !(cfg.WorktreesDir == "") {
		dir, err := realPath(h, cfg.WorktreesDir)
		if err != nil {
			return "", "", DbError{Message: "invalid configured worktrees directory"}
		}
		return dir, dir, nil
	}
	var base string
	if marker {
		base = root
	} else {
		v, err := realPath(h, home)
		if err != nil {
			v = home
		}
		base = v
	}
	var v2 string
	if marker {
		v2 = nativeJoin(root, ".deepmodebot")
	} else {
		v2 = base
	}
	parent := nativeJoin(v2, "worktrees")
	return base, parent, nil
}
