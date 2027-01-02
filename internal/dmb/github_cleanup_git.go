package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

// The bounded runner supplies null stdin, strips inherited Git routing and
// config overrides, and disables replacements, lazy fetches and optional locks.
func ghbCleanupGit(h *Host, dir string, args []string) (string, error) {
	var null string
	if sys.Target() == sys.Windows {
		null = "NUL"
	} else {
		null = "/dev/null"
	}
	argv := []string{"--no-optional-locks", "-c", "core.hooksPath=" + null, "-c", "core.untrackedCache=false", "-c", "protocol.allow=never", "-c", "protocol.file.allow=always", "-c", "protocol.https.allow=always", "-c", "protocol.ssh.allow=always"}
	for _, arg := range args {
		argv = append(argv, arg)
	}
	data, err := rvGitBounded(h, dir, argv, 67108864, 60)
	if err != nil {
		failure := err.(UsageError)
		return "", UsageError{Message: "git " + args[0] + " inspection/removal failed: " + failure.Message}
	}
	v, err := rt.Text(data)
	if err != nil {
		return "", UsageError{Message: "git " + args[0] + " produced non-UTF-8 output"}
	}
	return v, nil
}

func ghbIgnored(h *Host, path string) ([]string, error) {
	raw, err := ghbCleanupGit(h, path, []string{"ls-files", "--others", "--ignored", "--exclude-standard", "-z"})
	if err != nil {
		return nil, err
	}
	var result []string
	for _, entry := range rt.Split(raw, "\x00") {
		if !(entry == "") {
			result = append(result, entry)
		}
	}
	return result, nil
}

func ghbCleanFiles(h *Host, path string, ownership *jsonx.Value) error {
	v, err := ghbCleanupGit(h, path, []string{"status", "--porcelain=v1", "--untracked-files=all", "--ignore-submodules=none"})
	if err != nil {
		return err
	}
	if !(v == "") {
		return UsageError{Message: "modified or untracked files remain"}
	}
	tracked, err := ghbCleanupGit(h, path, []string{"ls-files", "-v", "-z"})
	if err != nil {
		return err
	}
	for _, entry := range rt.Split(tracked, "\x00") {
		if !(entry == "") && !strings.HasPrefix(entry, "H ") {
			return UsageError{Message: "tracked files cannot be verified clean"}
		}
	}
	ignored, err := ghbIgnored(h, path)
	if err != nil {
		return err
	}
	if len(ignored) == 0 && ownership == nil {
		return nil
	}
	missing := UsageError{Message: "ignored files remain without a matching creation-ownership receipt"}
	if ownership == nil {
		return missing
	}
	var receipt jsonx.Value = *ownership
	v2, _ := receipt.Get("identity")
	v3, err := ghbTreeIdentity(h, path)
	if err != nil {
		return err
	}
	if !rt.Equal(v2, v3) {
		return missing
	}
	if len(ignored) == 0 {
		return nil
	}
	preserve := UsageError{Message: "ignored non-cache or original files remain"}
	v4, _ := receipt.Get("initialIgnored")
	initial, err := jsonx.Decode[[]string](v4.Encode())
	if err != nil {
		return preserve
	}
	for _, name := range ignored {
		if slices.Contains(initial, name) || !ghbCacheFile(name) {
			return preserve
		}
	}
	return nil
}

type GhbMember struct {
	Path     string
	Unlocked bool
}

func ghbMembers(raw string) ([]GhbMember, error) {
	var records []GhbMember
	for _, block := range rt.Split(raw, "\x00\x00") {
		if block == "" {
			continue
		}
		parts := rt.Split(block, "\x00")
		if !strings.HasPrefix(parts[0], "worktree ") || len(parts[0]) <= 9 {
			return nil, UsageError{Message: "invalid Git worktree membership records"}
		}
		unlocked := true
		for _, part := range parts {
			if strings.HasPrefix(part, "locked") || strings.HasPrefix(part, "prunable") {
				unlocked = false
			}
		}
		records = append(records, GhbMember{Path: parts[0][9:], Unlocked: unlocked})
	}
	if len(records) == 0 {
		return nil, UsageError{Message: "Git returned no worktree membership records"}
	}
	return records, nil
}

func ghbMembership(h *Host, p GhbPaths, path string, primary bool) error {
	v, err := ghbPlainDir(h, p.Git)
	if err != nil {
		return err
	}
	if !v {
		return UsageError{Message: "shared clone is itself a linked worktree"}
	}
	v2, err := ghbCleanupGit(h, p.Clone, []string{"worktree", "list", "--porcelain", "-z"})
	if err != nil {
		return err
	}
	members, err := ghbMembers(v2)
	if err != nil {
		return err
	}
	key, err := ghbKey(h, path)
	if err != nil {
		return err
	}
	matched := 0
	unlocked := false
	for _, member := range members {
		v3, err := ghbKey(h, member.Path)
		if err != nil {
			return err
		}
		if v3 == key {
			matched++
			unlocked = member.Unlocked
		}
	}
	if primary && (len(members) != 1 || matched != 1 || !unlocked) {
		return UsageError{Message: "registered, locked or foreign worktrees still depend on this clone"}
	}
	if matched != 1 || !unlocked {
		return UsageError{Message: "not a unique unlocked, non-prunable member of the shared clone"}
	}
	v3, err := ghbCleanupGit(h, path, []string{"rev-parse", "--show-toplevel"})
	if err != nil {
		return err
	}
	top := rt.Trim(v3)
	ok := top == ""
	if !ok {
		v4, err := ghbKey(h, top)
		if err != nil {
			return err
		}
		ok = v4 != key
	}
	if ok {
		return UsageError{Message: "Git inspection resolves to a different working directory"}
	}
	v5, err := ghbCleanupGit(h, path, []string{"rev-parse", "--absolute-git-dir"})
	if err != nil {
		return err
	}
	gitdir := rt.Trim(v5)
	if err := ghbCheckPlain(h, gitdir); err != nil {
		return err
	}
	if primary {
		v6, err := ghbKey(h, gitdir)
		if err != nil {
			return err
		}
		v7, err := ghbKey(h, p.Git)
		if err != nil {
			return err
		}
		if v6 != v7 {
			return UsageError{Message: "clone Git directory is external"}
		}
		return nil
	}
	v8, err := ghbCleanupGit(h, path, []string{"rev-parse", "--path-format=absolute", "--git-common-dir"})
	if err != nil {
		return err
	}
	common := rt.Trim(v8)
	foreign := UsageError{Message: "worktree Git metadata belongs to another repository"}
	parent, err := rt.ParentPathIn(rt.HostFlavor(), gitdir)
	if err != nil {
		return foreign
	}
	ok2 := common == ""
	if !ok2 {
		v9, err := ghbKey(h, common)
		if err != nil {
			return err
		}
		v10, err := ghbKey(h, p.Git)
		if err != nil {
			return err
		}
		ok2 = v9 != v10
	}
	ok3 := ok2
	if !ok3 {
		v11, err := ghbKey(h, parent)
		if err != nil {
			return err
		}
		v12, err := ghbKey(h, nativeJoin(common, "worktrees"))
		if err != nil {
			return err
		}
		ok3 = v11 != v12
	}
	if ok3 {
		return foreign
	}
	return nil
}

func ghbAdvertised(raw string) ([]string, error) {
	var seen rt.Set[string]
	var oids []string
	for _, line := range rt.Lines(raw) {
		if line == "" {
			continue
		}
		oid := rt.Split(line, "\t")[0]
		if !rvHexID(cockpitStr(oid), []int32{40, 64}) {
			return nil, UsageError{Message: "invalid remote object id"}
		}
		if !seen.Has(oid) {
			seen.Insert(oid)
			oids = append(oids, oid)
		}
	}
	return oids, nil
}

func ghbOriginProof(h *Host, p GhbPaths, primary bool, refs []string) ([]string, error) {
	args := []string{"ls-remote", "origin", "refs/heads/*", "refs/tags/*"}
	for _, refname := range refs {
		args = append(args, refname)
	}
	v, err := ghbCleanupGit(h, p.Clone, args)
	if err != nil {
		return nil, err
	}
	advertised, err := ghbAdvertised(v)
	if err != nil {
		return nil, err
	}
	var revs []string
	if primary {
		revs = []string{"rev-list", "--max-count=1", "--all", "--reflog", "--not"}
	} else {
		revs = []string{"rev-list", "--max-count=1", "--reflog", "HEAD", "--not"}
	}
	for _, oid := range advertised {
		verified, err := ghbCleanupGit(h, p.Clone, []string{"rev-parse", "--verify", oid + "^{commit}"})
		if err != nil {
			continue
		}
		commit := rt.Trim(verified)
		if !rvHexID(cockpitStr(commit), []int32{40, 64}) {
			return nil, UsageError{Message: "invalid remote object id"}
		}
		revs = append(revs, commit)
	}
	if len(revs) == 5 {
		return nil, UsageError{Message: "no locally inspectable commits advertised by origin"}
	}
	return revs, nil
}

func ghbRecoverable(h *Host, path string, primary bool, revs []string) error {
	v, err := ghbCleanupGit(h, path, revs)
	if err != nil {
		return err
	}
	if !(rt.Trim(v) == "") {
		var reason string
		if primary {
			reason = "clone contains local commits or refs not recoverable from origin"
		} else {
			reason = "HEAD or reflog contains commits not recoverable from current origin refs"
		}
		return UsageError{Message: reason}
	}
	return nil
}
