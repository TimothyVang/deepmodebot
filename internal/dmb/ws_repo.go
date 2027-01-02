package dmb

import (
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

// RepoInfo paths are resolved once at discovery. Keep formatting independent
// of the filesystem so the same keys can be used when reading cached rows.
func wsDisplay(path string) string {
	return rt.Replace(stripWinNamespace(path), "\\", "/")
}

func wsKey(path string) string {
	normalized := wsDisplay(path)
	end := len(normalized)
	for end > 0 && normalized[end-1] == 47 {
		end--
	}
	if end == 0 {
		return "/"
	}
	return fenceCase(normalized[:end])
}

func wsAbsolute(h *Host, path string) string {
	flavor := rt.HostFlavor()
	var full string
	if rt.IsAbsolute(path) {
		full = path
	} else {
		v, err := h.Fs.Resolve(".")
		if err != nil {
			v = "."
		}
		full = rt.JoinPathIn(flavor, v, path)
	}
	return rt.NormalizePathIn(flavor, full)
}

func wsReal(h *Host, path string) string {
	if path == "" {
		return ""
	}
	v, err := realPath(h, path)
	if err != nil {
		v = wsAbsolute(h, path)
	}
	return v
}

func wsIsDir(h *Host, path string) bool {
	info, err := h.Fs.StatFollow(path)
	if err != nil {
		return false
	}
	return info.Kind == sys.KindDir
}

func wsGlobalDBPath(h *Host) string {
	return nativeJoin(homeDir(h), ".cache/deepmodebot/workspace-map.db")
}

func wsDBPath(h *Host, db *string, global bool, repo *WsRepo) string {
	if db != nil && !(rt.Trim(*db) == "") {
		return wsAbsolute(h, *db)
	}
	if global {
		return wsGlobalDBPath(h)
	}
	override := rt.Trim(rt.Or(h.Env.Var("DEEPMODEBOT_MAP_DB"), ""))
	if !(override == "") {
		return wsAbsolute(h, override)
	}
	if repo != nil {
		return nativeJoin(repo.MainCheckout, ".scratch/workspace-map.db")
	}
	return wsGlobalDBPath(h)
}

func wsGitText(h *Host, root string, args []string) *string {
	cmd := sys.NewCommand("git")
	cmd.Args = []string{"-C", root}
	for _, arg := range args {
		cmd.Args = append(cmd.Args, arg)
	}
	output, err := h.Process.Run(cmd)
	if err != nil {
		return nil
	}
	if output.Status != sys.ExitCode(0) {
		return nil
	}
	return new(rt.Trim(output.Stdout))
}

func wsRemoteSlug(url string) string {
	remote := rt.Trim(url)
	if remote == "" {
		return ""
	}
	pat := compileRule("(?i)(?:github\\.com[:/]|[:/])([A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+?)(?:\\.git)?/?$")
	found := findRule(pat, remote, 0)
	if found == nil {
		return ""
	}
	return found.Groups[1]
}

func wsOrigin(h *Host, common string) *string {
	config, err := h.Fs.ReadText(nativeJoin(common, "config"))
	if err != nil {
		return nil
	}
	origin := false
	includes := false
	for _, raw := range rt.Lines(config) {
		line := rt.Trim(raw)
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			header := rt.AsciiLower(rt.Trim(line[1 : len(line)-1]))
			origin = header == "remote \"origin\""
			if strings.HasPrefix(header, "include") {
				includes = true
			}
			continue
		}
		if origin {
			eq, ok := rt.Find(line, "=")
			if !ok {
				continue
			}
			if rt.AsciiLower(rt.Trim(line[:eq])) == "url" {
				return new(rt.Trim(line[eq+1 : len(line)]))
			}
		}
	}
	if includes {
		return nil
	}
	return new("")
}

func wsBranch(h *Host, path, prefixValue string) *string {
	text, err := h.Fs.ReadText(path)
	if err != nil {
		return nil
	}
	if text == "" {
		return nil
	}
	v, ok := rt.Find(text, "\n")
	if !ok {
		v = len(text)
	}
	line := rt.Trim(text[:v])
	if !strings.HasPrefix(line, prefixValue) {
		return new("")
	}
	return new(rt.Trim(line[len(prefixValue):len(line)]))
}

func wsGitDirs(h *Host, probe string) *rt.Tuple3[string, string, string] {
	rev := rt.Or(wsGitText(h, probe, []string{"rev-parse", "--path-format=absolute", "--show-toplevel", "--git-common-dir", "--git-dir"}), "")
	var paths []string
	for _, line := range rt.Lines(rev) {
		if !(rt.Trim(line) == "") {
			paths = append(paths, wsReal(h, rt.Trim(line)))
		}
	}
	if len(paths) >= 3 {
		return new(rt.Tuple3[string, string, string]{A: paths[0], B: paths[1], C: paths[2]})
	}
	// Older Git versions report the metadata directories relative to the checkout.
	found := wsGitText(h, probe, []string{"rev-parse", "--show-toplevel"})
	if found == nil {
		return nil
	}
	top := *found
	if top == "" {
		return nil
	}
	co := wsReal(h, top)
	found2 := wsGitText(h, co, []string{"rev-parse", "--git-common-dir"})
	if found2 == nil {
		return nil
	}
	shared := *found2
	if shared == "" {
		return nil
	}
	local := rt.Or(wsGitText(h, co, []string{"rev-parse", "--git-dir"}), "")
	common := wsReal(h, nativeJoin(co, shared))
	var v string
	if local == "" {
		v = ".git"
	} else {
		v = local
	}
	gitdir := wsReal(h, nativeJoin(co, v))
	return new(rt.Tuple3[string, string, string]{A: co, B: common, C: gitdir})
}

func wsRepoInfo(h *Host, checkout string, common, gitdir string) WsRepo {
	flavor := rt.HostFlavor()
	base, _ := rt.FileNameIn(flavor, common)
	var mainValue string
	if rt.AsciiLower(base) == ".git" {
		v, err := rt.ParentPathIn(flavor, common)
		if err != nil {
			v = common
		}
		mainValue = wsReal(h, v)
	} else {
		mainValue = common
	}
	found := wsOrigin(h, common)
	if found == nil {
		found = new(rt.Or(wsGitText(h, checkout, []string{"config", "--get", "remote.origin.url"}), ""))
	}
	url := *found
	slug := wsRemoteSlug(url)
	found2 := wsBranch(h, nativeJoin(gitdir, "HEAD"), "ref: refs/heads/")
	if found2 == nil {
		found2 = new(rt.Or(wsGitText(h, checkout, []string{"symbolic-ref", "--short", "HEAD"}), ""))
	}
	branch := *found2
	defaultBranch := rt.Or(wsBranch(h, nativeJoin(common, "refs/remotes/origin/HEAD"), "ref: refs/remotes/origin/"), "")
	var name string
	if !(slug == "") {
		name = slug
	} else {
		v, err := rt.FileNameIn(flavor, mainValue)
		if err != nil {
			v = "repo"
		}
		name = v
	}
	v3 := wsKey(mainValue)
	v4 := wsKey(checkout)
	var v2 string
	if defaultBranch == "" {
		v2 = branch
	} else {
		v2 = defaultBranch
	}
	return WsRepo{
		RepoKey:       v3,
		Name:          name,
		CheckoutRoot:  checkout,
		WorktreeKey:   v4,
		MainCheckout:  mainValue,
		CommonDir:     common,
		RemoteURL:     url,
		RemoteSlug:    slug,
		DefaultBranch: v2,
		CurrentBranch: branch,
	}
}

func wsRepo(h *Host, path string) *WsRepo {
	probe := wsAbsolute(h, path)
	if !wsIsDir(h, probe) {
		v, err := rt.ParentPathIn(rt.HostFlavor(), probe)
		if err != nil {
			return nil
		}
		probe = v
	}
	for {
		v, _ := h.Fs.Exists(probe)
		if v {
			break
		}
		parent, err := rt.ParentPathIn(rt.HostFlavor(), probe)
		if err != nil {
			return nil
		}
		if parent == probe {
			return nil
		}
		probe = parent
	}
	if !wsIsDir(h, probe) {
		return nil
	}
	found := wsGitDirs(h, probe)
	if found == nil {
		return nil
	}
	return new(wsRepoInfo(h, found.A, found.B, found.C))
}
