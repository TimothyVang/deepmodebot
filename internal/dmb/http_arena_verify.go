package dmb

import (
	"slices"
	"strconv"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func httpArenaIdentity(h *Host, repo string, command []string) (string, error) {
	if len(command) == 0 || len(command) > 2 {
		return "", DbError{Message: "configure a standalone verifier or an interpreter and an external script"}
	}
	identity := ""
	for _, file := range command {
		ok := !rt.IsAbsolute(file)
		if !ok {
			v, err := inside(h, file, repo)
			if err != nil {
				v = true
			}
			ok = v
		}
		if ok {
			return "", DbError{Message: "acceptance files must be absolute paths outside the repository"}
		}
		digest := boardDigest(h, file)
		if len(digest) != 64 {
			return "", DbError{Message: "acceptance file: cannot read " + file}
		}
		identity = identity + digest
	}
	return identity, nil
}

func httpArenaGit(h *Host, root string, args []string, index string, timeout int) (string, error) {
	cmd := sys.NewCommand("git")
	cmd.Args = slices.Clone(args)
	cmd.Cwd = root
	cmd.TimeoutNs = timeout * 1000000000
	var env []string
	for _, pair := range h.Env.Entries() {
		key, err := rt.Text(pair.Key)
		if err != nil {
			continue
		}
		lower := rt.AsciiLower(key)
		if lower == "git_dir" || lower == "git_common_dir" || lower == "git_work_tree" || lower == "git_index_file" {
			continue
		}
		value, err := rt.Text(pair.Value)
		if err != nil {
			continue
		}
		env = append(env, key+"="+value)
	}
	if !(index == "") {
		env = append(env, "GIT_INDEX_FILE="+index)
	}
	cmd.Env = new(env)
	out, err := f2pCapture(h, cmd)
	if err != nil {
		return "", DbError{Message: "git failed or timed out"}
	}
	if out.Status != sys.ExitCode(0) {
		reason, _ := rt.Text(out.Stderr)
		return "", DbError{Message: "git failed: " + reason}
	}
	v, err := rt.Text(out.Stdout)
	if err != nil {
		return "", DbError{Message: "git output is not UTF-8"}
	}
	return v, nil
}

func httpArenaHead(h *Host, root string) string {
	v, _ := httpArenaGit(h, root, []string{"rev-parse", "--verify", "HEAD"}, "", 10)
	return rt.Trim(v)
}

func httpArenaScratch(h *Host) (string, error) {
	parent := nativeJoin(deepmodebotHome(h), "arena")
	path, err := f2pTemp(h, parent, "trial-")
	if err != nil {
		failure := err.(UsageError)
		return "", DbError{Message: failure.Message}
	}
	v, err := h.Fs.Resolve(path)
	if err != nil {
		return "", DbError{Message: "cannot resolve arena scratch"}
	}
	return stripWinNamespace(v), nil
}

// Build a disposable index outside the candidate so untracked files are
// included without changing its staging area.
func httpArenaPatch(h *Host, root, base string) (string, error) {
	dir, err := httpArenaScratch(h)
	if err != nil {
		return "", err
	}
	defer func() {
		f2pCleanup(h, dir)
	}()
	v, err := inside(h, dir, root)
	if err != nil {
		v = true
	}
	if v {
		return "", DbError{Message: "arena index must be outside the worktree"}
	}
	index := nativeJoin(dir, "index")
	if _, err := httpArenaGit(h, root, []string{"read-tree", base}, index, 10); err != nil {
		return "", err
	}
	if _, err := httpArenaGit(h, root, []string{"add", "-A", "--", "."}, index, 10); err != nil {
		return "", err
	}
	v2, err := httpArenaGit(h, root, []string{"diff", "--cached", "--binary", "--no-ext-diff", "--no-textconv", base, "--"}, index, 10)
	if err != nil {
		return "", err
	}
	return v2, nil
}

func httpArenaUnchanged(h *Host, root string, base, diff string) (bool, error) {
	ok := !(base == "") && !(rt.Trim(diff) == "") && httpArenaHead(h, root) == base
	if ok {
		v, err := httpArenaPatch(h, root, base)
		if err != nil {
			return false, err
		}
		ok = v == diff
	}
	return ok, nil
}

func httpArenaAccept(h *Host, task HttpArenaTask, root, diff string) (bool, error) {
	v, err := httpArenaUnchanged(h, root, task.Base, diff)
	if err != nil {
		return false, err
	}
	if !v {
		return false, nil
	}
	dir, err := httpArenaScratch(h)
	if err != nil {
		return false, err
	}
	defer func() {
		f2pCleanup(h, dir)
	}()
	trial := nativeJoin(dir, "checkout")
	if _, err := httpArenaGit(h, root, []string{"clone", "--quiet", "--shared", "--no-checkout", "--", ".", trial}, "", 10); err != nil {
		return false, err
	}
	if _, err := httpArenaGit(h, trial, []string{"checkout", "--quiet", "--detach", task.Base}, "", 10); err != nil {
		return false, err
	}
	patch := nativeJoin(dir, "candidate.patch")
	if err := h.Fs.WriteText(patch, diff); err != nil {
		return false, DbError{Message: "cannot write arena patch"}
	}
	if _, err := httpArenaGit(h, trial, []string{"apply", "--binary", "--", patch}, "", 10); err != nil {
		return false, err
	}
	v2, err := httpArenaUnchanged(h, trial, task.Base, diff)
	if err != nil {
		return false, err
	}
	ok := !v2
	if !ok {
		v3, err := httpArenaIdentity(h, root, task.Acceptance)
		if err != nil {
			return false, err
		}
		ok = v3 != task.Verifier
	}
	if ok {
		return false, nil
	}
	var args []string
	if len(task.Acceptance) == 2 {
		args = append(args, task.Acceptance[1])
	}
	result := runGateCmd(h, trial, task.Acceptance[0], args, 60000000000, false)
	ok2 := result.OK
	if ok2 {
		v4, err := httpArenaIdentity(h, root, task.Acceptance)
		if err != nil {
			return false, err
		}
		ok2 = v4 == task.Verifier
	}
	ok3 := ok2
	if ok3 {
		v5, err := httpArenaUnchanged(h, trial, task.Base, diff)
		if err != nil {
			return false, err
		}
		ok3 = v5
	}
	ok4 := ok3
	if ok4 {
		v6, err := httpArenaUnchanged(h, root, task.Base, diff)
		if err != nil {
			return false, err
		}
		ok4 = v6
	}
	return ok4, nil
}

func httpArenaWinner(rec HttpArenaMatch, index int) (HttpArenaCandidate, error) {
	if rec.MergedIndex != nil || rec.Status == "merged" {
		return HttpArenaCandidate{}, DbError{Message: "arena match \"" + rec.ID + "\" already merged"}
	}
	if index >= len(rec.Candidates) {
		return HttpArenaCandidate{}, DbError{Message: "invalid candidate index " + strconv.Itoa(index)}
	}
	c := rt.Clone(rec.Candidates[index])
	if rec.Status != "completed" || rec.WinnerIndex != int32(index) || !c.AcceptancePassed || c.Status != "success" || c.Index != index || c.BaseCommit == "" || c.Worktree == "" || c.Worktree == rec.RepoRoot || rt.Trim(c.Diff) == "" {
		return HttpArenaCandidate{}, DbError{Message: "candidate is not the verified winner at the target base"}
	}
	return c, nil
}

func httpArenaMerge(h *Host, server StudioMcp, id string, index int) (_ string, err error) {
	db := server.DB
	if err := execute(db, "BEGIN IMMEDIATE"); err != nil {
		return "", err
	}
	defer func() {
		if err != nil {
			_ = execute(db, "ROLLBACK")
		}
	}()
	rec, err := httpArenaRead(db, id)
	if err != nil {
		return "", err
	}
	c, err := httpArenaWinner(rec, index)
	if err != nil {
		return "", err
	}
	root, err := sandboxRepo(h, "", server.Cfg.RepoRoot)
	if err != nil {
		return "", err
	}
	ok := rec.RepoRoot != root
	if !ok {
		v, err := sandboxRepo(h, "", c.Worktree)
		if err != nil {
			return "", err
		}
		ok = v != c.Worktree
	}
	if ok || httpArenaHead(h, root) != c.BaseCommit {
		return "", DbError{Message: "candidate is not the verified winner at the target base"}
	}
	v2, err := httpArenaUnchanged(h, c.Worktree, c.BaseCommit, c.Diff)
	if err != nil {
		return "", err
	}
	if !v2 {
		return "", DbError{Message: "candidate changed after acceptance"}
	}
	dir, err := httpArenaScratch(h)
	if err != nil {
		return "", err
	}
	defer func() {
		f2pCleanup(h, dir)
	}()
	patch := nativeJoin(dir, "merge.patch")
	if err := h.Fs.WriteText(patch, c.Diff); err != nil {
		return "", DbError{Message: "cannot write arena patch"}
	}
	if _, err := httpArenaGit(h, root, []string{"apply", "--check", "--", patch}, "", 60); err != nil {
		return "", err
	}
	v3, err := httpArenaGit(h, root, []string{"status", "--porcelain", "--untracked-files=all"}, "", 10)
	if err != nil {
		return "", err
	}
	if !(v3 == "") || httpArenaHead(h, root) != c.BaseCommit {
		return "", DbError{Message: "target repository must be clean"}
	}
	v4, _ := h.Fs.ReadText(patch)
	if v4 != c.Diff {
		return "", DbError{Message: "changed arena patch"}
	}
	if _, err := httpArenaGit(h, root, []string{"apply", "--", patch}, "", 60); err != nil {
		return "", err
	}
	rec.MergedIndex = new(index)
	rec.Status = "merged"
	if err := httpArenaSave(h, db, rec); err != nil {
		return "", err
	}
	if err := execute(db, "COMMIT"); err != nil {
		return "", err
	}
	return "Merged candidate #" + strconv.Itoa(index) + " (" + c.Label + ") into " + root + " (" + strconv.Itoa(c.DiffLines) + " diff lines)", nil
}
