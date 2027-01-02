package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func hookTargetRoot(h *Host, target string, allowed []string) *string {
	dir := target
	for {
		v, _ := h.Fs.Exists(nativeJoin(dir, ".git"))
		if v {
			found := wsGitText(h, dir, []string{"rev-parse", "--show-toplevel"})
			if found == nil {
				return nil
			}
			top := *found
			root := wsReal(h, top)
			if wsKey(root) != wsKey(dir) {
				return nil
			}
			return new(root)
		}
		parent, err := rt.ParentPathIn(rt.HostFlavor(), dir)
		if err != nil {
			break
		}
		if parent == dir {
			break
		}
		dir = parent
	}
	best := ""
	for _, path := range allowed {
		root := wsReal(h, path)
		if len(root) > len(best) {
			v, _ := inside(h, target, root)
			if v {
				best = root
			}
		}
	}
	if best == "" {
		return nil
	}
	return new(best)
}

func hookTargetCapture(h *Host, gates *HookTargetGates, target string, project []string) *string {
	path := wsReal(h, target)
	allowed := slices.Clone(project)
	for _, other := range hookExtraWriteRootsFor(h, project) {
		allowed = append(allowed, other)
	}
	if !hookPathInsideAny(h, path, allowed) {
		return nil
	}
	found := hookTargetRoot(h, path, allowed)
	if found == nil {
		return nil
	}
	root := *found
	if hookIsNonScratchRepoWrite(h, root, path) {
		for _, known := range gates.Roots {
			if wsKey(known) == wsKey(root) {
				return new(root)
			}
		}
		gates.Roots = append(gates.Roots, root)
	}
	return new(root)
}

func hookTargetRoots(h *Host, gates HookTargetGates, fallback string) []string {
	if len(gates.Roots) == 0 {
		return []string{wsReal(h, fallback)}
	}
	return slices.Clone(gates.Roots)
}

func hookTargetUnavailable(h *Host, root string) *string {
	ok := !wsIsDir(h, root)
	if !ok {
		v2 := wsKey(root)
		v, _ := realPath(h, root)
		ok = v2 != wsKey(v)
	}
	if ok {
		return new("Target " + root + " is missing or its canonical identity changed; restore the authorized target before verification.")
	}
	return nil
}

func hookTargetCommon(h *Host, root string) *string {
	return wsGitText(h, root, []string{"rev-parse", "--path-format=absolute", "--git-common-dir"})
}

func hookTargetRegistered(h *Host, list, root string, tip rt.Tuple2[string, string]) bool {
	sha, branch := tip.A, tip.B
	for _, row := range rt.Split(list, "\x00\x00") {
		fields := rt.Split(row, "\x00")
		if len(fields) == 0 || slices.Contains(fields, "detached") {
			continue
		}
		path, ok := strings.CutPrefix(fields[0], "worktree ")
		if !ok {
			continue
		}
		if slices.Contains(fields, "branch refs/heads/"+branch) && slices.Contains(fields, "HEAD "+sha) && wsKey(wsReal(h, path)) == wsKey(root) {
			return true
		}
	}
	return false
}

func hookPinnedWorktreeArgs(command string) *rt.Tuple3[string, string, string] {
	pattern := compileRule("^ *git +-C +(\\.worktrees/[a-zA-Z0-9_][a-zA-Z0-9_.-]*) +push +(?:--dry-run +)?origin +([0-9a-f]{40}|[0-9a-f]{64}):refs/heads/([a-zA-Z0-9_][a-zA-Z0-9_./-]*) *$")
	found := findRule(pattern, command, 0)
	if found == nil {
		return nil
	}
	args := *found
	branch := args.Groups[3]
	if ciIn([]string{"main", "master", "trunk"}, branch) {
		return nil
	}
	return new(rt.Tuple3[string, string, string]{A: args.Groups[1], B: args.Groups[2], C: branch})
}

func hookPinnedWorktree(h *Host, cwd string, sid, command string) (*string, error) {
	found := hookPinnedWorktreeArgs(command)
	if found == nil {
		return nil, nil
	}
	path, sha, branch := (*found).A, (*found).B, (*found).C
	root := wsReal(h, nativeJoin(cwd, path))
	list := rt.Or(wsGitText(h, cwd, []string{"worktree", "list", "--porcelain", "-z"}), "")
	dir, _ := rt.ParentPathIn(rt.HostFlavor(), root)
	if wsKey(dir) != wsKey(nativeJoin(wsReal(h, cwd), ".worktrees")) || !hookTargetRegistered(h, list, root, rt.Tuple2[string, string]{A: sha, B: branch}) {
		return nil, DbError{Message: "Push requires a registered worktree with matching HEAD and branch."}
	}
	found2 := hookTargetCommon(h, cwd)
	if found2 == nil {
		return nil, DbError{Message: "Cannot resolve the parent Git repository."}
	}
	parent := *found2
	found3 := hookPushOrigin(h, cwd)
	if found3 == nil {
		return nil, DbError{Message: "Cannot resolve one origin push URL for the parent."}
	}
	origin := *found3
	if !rt.Equal(hookTargetCommon(h, root), new(parent)) || !rt.Equal(hookPushOrigin(h, root), new(origin)) {
		return nil, DbError{Message: "Shipping worktree must share the parent Git repository and origin."}
	}
	if hookSpecRubricMode(h, root) == HookSpecModeOff || !hookHasSessionBoard(h, root, sid) {
		return nil, DbError{Message: "Push requires this session's verification board in " + root + "."}
	}
	if !hookPushConfig(h, root) {
		return nil, DbError{Message: "Cannot guarantee a single branch push with this Git configuration."}
	}
	return new(root), nil
}

func hookMergeDir(raw string) (string, error) {
	dir := rt.Trim(raw)
	var path string
	if hookShellQuoted(dir) {
		path = dir[1 : len(dir)-1]
	} else {
		path = dir
	}
	for _, token := range []string{";", "|", "&", "$", "`", "<", ">", "\n", "\r", "\"", "'"} {
		if path == "" || strings.Contains(path, token) {
			return "", DbError{Message: "Merge directory " + dir + " must be one plain path. Use `cd <worktree> && gh pr merge ...` with no other shell syntax."}
		}
	}
	return path, nil
}

func hookMergeOrigin(url, repo string) bool {
	for _, prefixValue := range []string{"https://github.com/", "git@github.com:", "ssh://git@github.com/"} {
		slug, ok := strings.CutPrefix(url, prefixValue)
		if !ok {
			continue
		}
		end := len(slug)
		for end > 0 && slug[end-1] == 47 {
			end--
		}
		clean := slug[:end]
		v, ok2 := strings.CutSuffix(clean, ".git")
		if !ok2 {
			v = clean
		}
		return rt.AsciiLower(v) == rt.AsciiLower(repo)
	}
	return false
}

func hookTargetPinned(h *Host, cwd string, sid, command string) (*string, error) {
	if strings.HasPrefix(rt.TrimStart(command), "git ") {
		v, err := hookPinnedWorktree(h, cwd, sid, command)
		if err != nil {
			return nil, err
		}
		return v, nil
	}
	pattern := compileRule("^ *(?:cd +(.+?) *&& *)?gh(?:\\.exe)? +pr +merge +[1-9][0-9]* +(?:-R|--repo) +([a-zA-Z0-9_-]+/[a-zA-Z0-9_.-]+) +--(?:squash|merge|rebase) +--match-head-commit +([0-9a-fA-F]{40}) *$")
	found := findRule(pattern, command, 0)
	if found == nil {
		return nil, nil
	}
	args := *found
	repo := args.Groups[2]
	sha := args.Groups[3]
	root := wsReal(h, cwd)
	hasDir := !(args.Groups[1] == "")
	if hasDir {
		v, err := hookMergeDir(args.Groups[1])
		if err != nil {
			return nil, err
		}
		root = wsReal(h, nativeJoin(cwd, v))
		common := rt.Or(hookTargetCommon(h, root), "")
		if !wsIsDir(h, root) || common == "" || wsKey(wsReal(h, common)) != wsKey(wsReal(h, rt.Or(hookTargetCommon(h, cwd), ""))) {
			return nil, DbError{Message: "Merge directory " + root + " is missing or belongs to a different repository. Merge from a worktree of this checkout."}
		}
	}
	top := rt.Or(wsGitText(h, root, []string{"rev-parse", "--show-toplevel"}), "")
	if top == "" || wsKey(wsReal(h, top)) != wsKey(root) {
		if hasDir {
			return nil, DbError{Message: "Merge directory " + root + " must be the worktree root, not a subdirectory."}
		}
		return nil, DbError{Message: "Run this merge from the worktree root, not subdirectory " + root + "."}
	}
	head := rt.Or(wsGitText(h, root, []string{"rev-parse", "HEAD"}), "")
	if rt.AsciiLower(head) != rt.AsciiLower(sha) {
		return nil, DbError{Message: "Run this merge from the verified worktree with HEAD at " + sha + ". Set the tool cwd there or prefix `cd <worktree> &&`, then retry."}
	}
	if !hookMergeOrigin(rt.Or(wsGitText(h, root, []string{"remote", "get-url", "origin"}), ""), repo) {
		return nil, DbError{Message: "Merge target " + repo + " does not match this checkout's GitHub origin. Retry in its verified worktree."}
	}
	return new(root), nil
}

func hookTargetShip(h *Host, gates HookTargetGates, fallback, sid string, enforced, edited bool, command string) *string {
	pinned, err := hookTargetPinned(h, fallback, sid, command)
	if err != nil {
		failure := err.(DbError)
		return new(failure.Message)
	}
	var roots []string
	if pinned != nil {
		roots = []string{*pinned}
	} else {
		roots = hookTargetRoots(h, gates, fallback)
	}
	for _, root := range roots {
		if found := hookTargetUnavailable(h, root); found != nil {
			return new(*found)
		}
		mode := hookSpecRubricMode(h, root)
		if found2 := hookCheckPreShipVerdictForCmd(h, root, sid, mode, enforced || mode == HookSpecModeAlways, edited, command); found2 != nil {
			return new("Target " + root + ": " + *found2)
		}
	}
	return nil
}

func hookTargetBusy(h *Host, root string) bool {
	path := nativeJoin(root, ".scratch/spec-rubric/verification.lock")
	ok := !fileExists(h, path)
	if !ok {
		v, _ := boardContained(h, root, path)
		ok = v != path
	}
	if ok {
		return false
	}
	fd, err := h.Fs.Open(path, sys.OpenReadWriteNoFollow)
	if err != nil {
		return false
	}
	defer func() {
		_ = h.Fs.Close(fd)
	}()
	if err := h.Fs.Lock(fd, sys.TryLockExclusive); err != nil {
		failure := err.(sys.IoError)
		return failure.Kind == sys.WouldBlock
	}
	return false
}

func hookTargetStopWithDeadline(h *Host, gates *HookTargetGates, fallback, sid string, deadline *int) *string {
	var open []string
	var retained rt.Map[string, *string]
	for _, root := range hookTargetRoots(h, *gates, fallback) {
		if hookTargetUnavailable(h, root) != nil {
			continue
		}
		deferred, _ := gates.DeferredRecovery.Get(root)
		goal := hookOpenGoal(h, root, sid, deadline, &deferred)
		if deferred != nil {
			retained.Insert(root, deferred)
		}
		if goal == nil {
			continue
		}
		reason := *goal
		if hookTargetBusy(h, root) {
			return new("Verification is still running in " + root + ". Check the board again before finishing. Do not start a second verifier.")
		}
		open = append(open, "Target "+root+": "+reason)
	}
	gates.DeferredRecovery = retained
	if len(open) == 0 {
		return nil
	}
	return new(strings.Join(open, "\n") + "\nKeep working on this goal. If only the user can unblock it, run `dmb checkpoint --root <target> --slug <slug> --pause --reason \"<what is needed>\"` and finish your turn.")
}

func hookTargetStop(h *Host, gates *HookTargetGates, fallback, sid string) *string {
	return hookTargetStopWithDeadline(h, gates, fallback, sid, nil)
}

func hookTargetStopRecovering(h *Host, gates *HookTargetGates, fallback, sid string) *string {
	return hookTargetStopWithDeadline(h, gates, fallback, sid, new(h.Clock.Now()+2000000000))
}
