package dmb

import (
	"math"
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

// The work board every worktree of one repository shares, kept in its main checkout.
type WorkBoard struct {
	Root string
	DB   int
}

func jobsGit(h *Host, root string, args []string) *string {
	full := []string{"--no-optional-locks", "-c", "core.quotePath=false"}
	for _, arg := range args {
		full = append(full, arg)
	}
	ok, out, _ := coverageGit(h, root, full)
	if ok {
		return new(out)
	}
	return nil
}

func jobsLine(h *Host, root string, args []string) *string {
	found := jobsGit(h, root, args)
	if found == nil {
		return nil
	}
	text := *found
	line := rt.Trim(text)
	if line == "" {
		return nil
	}
	return new(line)
}

func jobsCheckout(h *Host, start string) (string, error) {
	found := jobsLine(h, start, []string{"rev-parse", "--path-format=absolute", "--git-common-dir"})
	if found == nil {
		return "", DbError{Message: start + " is not in a Git repository"}
	}
	common := *found
	common2 := rt.Replace(common, "\\", "/")
	if !strings.HasSuffix(common2, "/.git") {
		return "", DbError{Message: "the board needs a repository with a main checkout"}
	}
	return common2[:len(common2)-5], nil
}

func jobsOpen(h *Host, start string) (_ WorkBoard, err error) {
	root, err := jobsCheckout(h, start)
	if err != nil {
		return WorkBoard{}, err
	}
	dir, err := scratchDir(h, root)
	if err != nil {
		switch failure := err.(type) {
		case sys.IoError:
			return WorkBoard{}, DbError{Message: root + "/.scratch: " + gateMapError(failure.Kind)}
		case DbError:
			return WorkBoard{}, DbError{Message: failure.Message}
		default:
			panic("unreachable")
		}
	}
	db, err := openDB(nativeJoin(dir, "board.db"), false)
	if err != nil {
		return WorkBoard{}, err
	}
	defer func() {
		if err != nil {
			SqliteClose(db)
		}
	}()
	if err := execute(db, "PRAGMA busy_timeout=5000; PRAGMA journal_mode=WAL; PRAGMA synchronous=NORMAL;"); err != nil {
		return WorkBoard{}, err
	}
	if err := execute(db, "CREATE TABLE IF NOT EXISTS jobs (id TEXT PRIMARY KEY, body TEXT NOT NULL)"); err != nil {
		return WorkBoard{}, err
	}
	return WorkBoard{Root: root, DB: db}, nil
}

func jobsRead(db int) ([]WorkJob, error) {
	stmt, err := prepare(db, "SELECT body FROM jobs ORDER BY id")
	if err != nil {
		return nil, err
	}
	defer func() {
		SqliteFinalize(stmt)
	}()
	var jobs []WorkJob
	for {
		v, err := nextRow(db, stmt)
		if err != nil {
			return nil, err
		}
		if !v {
			break
		}
		v2, err := jsonx.Decode[WorkJob](columnText(stmt, 0))
		if err != nil {
			return nil, DbError{Message: "unreadable job on the board"}
		}
		jobs = append(jobs, v2)
	}
	return jobs, nil
}

// Applies one change while no other process can change the board.
func jobsChange(db int, edit JobEdit) (_ string, err error) {
	if err := execute(db, "BEGIN IMMEDIATE"); err != nil {
		return "", err
	}
	defer func() {
		if err != nil {
			_ = execute(db, "ROLLBACK")
		}
	}()
	jobs, err := jobsRead(db)
	if err != nil {
		return "", err
	}
	var before rt.Map[string, string]
	for _, job := range jobs {
		before.Insert(job.ID, jsonx.Encode(job))
	}
	answer, err := jobEdit(&jobs, edit)
	if err != nil {
		return "", err
	}
	if _, err := jobsPlan(jobs); err != nil {
		return "", err
	}
	for _, id := range slices.Clone(before.Keys()) {
		if jobIndex(jobs, id) == nil {
			if err := executeBound(db, "DELETE FROM jobs WHERE id = ?1", []Param{ParamText{id}}); err != nil {
				return "", err
			}
		}
	}
	for _, job2 := range jobs {
		body := jsonx.Encode(job2)
		v, _ := before.Get(job2.ID)
		if v != body {
			if err := executeBound(db, "INSERT OR REPLACE INTO jobs (id, body) VALUES (?1, ?2)", []Param{ParamText{job2.ID}, ParamText{body}}); err != nil {
				return "", err
			}
		}
	}
	if err := execute(db, "COMMIT"); err != nil {
		return "", err
	}
	return answer, nil
}

// The newest commit of the default branch, on this machine or on origin.
func jobsTrunk(h *Host, root string) *string {
	refs := rt.Or(jobsGit(h, root, []string{"for-each-ref", "--format=%(refname) %(objectname) %(symref)", "refs/heads", "refs/remotes/origin"}), "")
	var commits rt.Map[string, string]
	name := ""
	for _, line := range rt.Lines(refs) {
		parts := rt.Fields(line)
		if len(parts) < 2 {
			continue
		}
		commits.Insert(parts[0], parts[1])
		if parts[0] == "refs/remotes/origin/HEAD" && len(parts) > 2 {
			v, _ := strings.CutPrefix(parts[2], "refs/remotes/origin/")
			name = v
		}
	}
	if name == "" {
		for _, usual := range []string{"main", "master"} {
			v, _ := commits.Get("refs/heads/" + usual)
			if !(v == "") {
				name = usual
				break
			}
		}
	}
	local, _ := commits.Get("refs/heads/" + name)
	remote, _ := commits.Get("refs/remotes/origin/" + name)
	if !(local == "") && !(remote == "") {
		if local == remote || jobsGit(h, root, []string{"merge-base", "--is-ancestor", remote, local}) != nil {
			return new(local)
		}
		return new(remote)
	}
	if !(local == "") {
		return new(local)
	}
	if !(remote == "") {
		return new(remote)
	}
	return jobsLine(h, root, []string{"rev-parse", "-q", "--verify", "HEAD"})
}

// The checked out commit and the files that differ from it.
func jobsUncommitted(status string) *rt.Tuple2[string, []string] {
	head := ""
	var files []string
	for _, entry := range rt.Split(status, "\x00") {
		if strings.HasPrefix(entry, "# branch.oid ") {
			head = entry[13:len(entry)]
			continue
		}
		if strings.HasPrefix(entry, "? ") {
			files = append(files, entry[2:len(entry)])
			continue
		}
		var skip int
		if strings.HasPrefix(entry, "1 ") {
			skip = 8
		} else if strings.HasPrefix(entry, "u ") {
			skip = 10
		} else {
			continue
		}
		at := 0
		spaces := 0
		for at < len(entry) && spaces < skip {
			if entry[at] == 32 {
				spaces++
			}
			at++
		}
		if spaces == skip {
			files = append(files, entry[at:len(entry)])
		}
	}
	if head == "" {
		return nil
	}
	return new(rt.Tuple2[string, []string]{A: head, B: files})
}

// What a job changed since it left the trunk, and when it last changed something.
func jobsObserved(h *Host, id string, trunk, worktree string) *JobSeen {
	found := jobsGit(h, worktree, []string{"status", "--porcelain=v2", "--branch", "-z", "-uall", "--no-renames"})
	if found == nil {
		return nil
	}
	status := *found
	found2 := jobsUncommitted(status)
	if found2 == nil {
		return nil
	}
	head, files := (*found2).A, (*found2).B
	var left string
	if head == trunk {
		left = head
	} else {
		found3 := jobsLine(h, worktree, []string{"merge-base", trunk, head})
		if found3 == nil {
			return nil
		}
		left = *found3
	}
	var changed int64
	for _, file := range files {
		info, err := h.Fs.Stat(worktree + "/" + file)
		if err != nil {
			continue
		}
		changed = max(changed, info.Modified.Ns/1000000000)
	}
	if head != left {
		found4 := jobsLine(h, worktree, []string{"log", "-1", "--format=%ct"})
		if found4 == nil {
			return nil
		}
		at := *found4
		v, _ := rt.ParseInt(at, int64(math.MaxInt64))
		changed = max(changed, v)
		for _, file2 := range rt.Lines(rt.Or(jobsGit(h, worktree, []string{"diff", "--name-only", left + "...HEAD"}), "")) {
			if !(file2 == "") {
				files = append(files, file2)
			}
		}
	}
	rt.Sort(files)
	var touched []string
	for _, file2 := range files {
		if len(touched) == 0 || touched[len(touched)-1] != file2 {
			touched = append(touched, file2)
		}
	}
	return new(JobSeen{ID: id, Touched: touched, ChangedAt: changed})
}

// Reads from Git what the running jobs really changed.
func jobsRefresh(h *Host, board WorkBoard) error {
	var busy []WorkJob
	v, err := jobsRead(board.DB)
	if err != nil {
		return err
	}
	for _, job := range v {
		if jobOccupies(job) && !(job.Worktree == "") {
			busy = append(busy, rt.Clone(job))
		}
	}
	if len(busy) == 0 {
		return nil
	}
	found := jobsTrunk(h, board.Root)
	if found == nil {
		return DbError{Message: "the repository has no commit yet"}
	}
	trunk := *found
	found2 := rt.ForN(h.Tasks, len(busy), 8, func(i int) *JobSeen { return jobsObserved(h, busy[i].ID, trunk, busy[i].Worktree) })
	var seen []JobSeen
	for _, one := range found2 {
		if one != nil {
			seen = append(seen, rt.Clone(*one))
		}
	}
	if _, err := jobsChange(board.DB, JobEditSeen{Seen: seen}); err != nil {
		return err
	}
	return nil
}

func jobsFolder(h *Host, path string) bool {
	if path == "" {
		return false
	}
	info, err := h.Fs.Stat(path)
	if err != nil {
		return false
	}
	return info.Kind == sys.KindDir
}

func jobsAddWorktree(h *Host, root, id string) (string, error) {
	path := root + "/.worktrees/" + id
	branch := "job/" + id
	if jobsFolder(h, path) && rt.Or(jobsLine(h, path, []string{"symbolic-ref", "-q", "HEAD"}), "") == "refs/heads/"+branch {
		return path, nil
	}
	args := []string{"worktree", "add"}
	if jobsLine(h, root, []string{"rev-parse", "-q", "--verify", "refs/heads/" + branch}) != nil {
		args = append(args, path)
		args = append(args, branch)
	} else {
		found := jobsTrunk(h, root)
		if found == nil {
			return "", DbError{Message: "the repository has no commit yet"}
		}
		trunk := *found
		for _, arg := range []string{"-b", branch, path, trunk} {
			args = append(args, arg)
		}
	}
	ok, _, errValue := coverageGit(h, root, args)
	if !ok {
		return "", DbError{Message: "cannot create the worktree for " + id + ": " + rt.Trim(errValue)}
	}
	return path, nil
}

// Adding two worktrees at once collides on `.git/config`, so they take turns.
func jobsCreateWorktree(h *Host, root, id string) (string, error) {
	lock := nativeJoin(root, ".scratch/board.lock")
	fd, err := h.Fs.Open(lock, sys.OpenReadWriteCreateNoFollow)
	if err != nil {
		failure := err.(sys.IoError)
		return "", DbError{Message: lock + ": " + gateMapError(failure.Kind)}
	}
	var made rt.Result[string, error]
	subject := rt.TryUnit(h.Fs.Lock(fd, sys.LockExclusive))
	if subject.Err == nil {
		made = rt.Try(jobsAddWorktree(h, root, id))
	} else {
		errValue := subject.Err.(sys.IoError)
		made = rt.Result[string, error]{Err: DbError{Message: lock + ": " + gateMapError(errValue.Kind)}}
	}
	_ = h.Fs.Close(fd)
	if made.Err != nil {
		return "", made.Err
	}
	path := made.Value
	if err := jobsWarm(h, path); err != nil {
		switch failure := err.(type) {
		case DbError:
			h.Stdio.Eprintln("board: the first build of " + id + " starts from nothing: " + failure.Message)
		}
	}
	return path, nil
}

// The best free job for `owner` in a worktree of its own. An owner who has a job gets that one.
func jobsClaim(h *Host, board WorkBoard, owner string, now, stallAfter int64) (*WorkJob, error) {
	if rt.Trim(owner) == "" {
		return nil, DbError{Message: "a claim needs --owner"}
	}
	if err := jobsRefresh(h, board); err != nil {
		return nil, err
	}
	id, err := jobsChange(board.DB, JobEditClaim{Owner: owner, Now: now, StallAfter: stallAfter})
	if err != nil {
		return nil, err
	}
	if id == "" {
		return nil, nil
	}
	jobs, err := jobsRead(board.DB)
	if err != nil {
		return nil, err
	}
	v, err := jobFind(jobs, id)
	if err != nil {
		return nil, err
	}
	job := rt.Clone(jobs[v])
	if jobsFolder(h, job.Worktree) {
		return new(job), nil
	}
	made, err := jobsCreateWorktree(h, board.Root, id)
	if err != nil {
		failure := err.(DbError)
		if _, err := jobsChange(board.DB, JobEditSettle{ID: id, Owner: owner, Worktree: ""}); err != nil {
			return nil, err
		}
		return nil, DbError{Message: failure.Message}
	}
	if _, err := jobsChange(board.DB, JobEditSettle{ID: id, Owner: owner, Worktree: made}); err != nil {
		return nil, err
	}
	job.Worktree = made
	return new(job), nil
}

// Marks a job finished. Its work must be committed, because only commits can land.
func jobsFinish(h *Host, board WorkBoard, id, owner string) error {
	jobs, err := jobsRead(board.DB)
	if err != nil {
		return err
	}
	v, err := jobHeld(jobs, id, owner)
	if err != nil {
		return err
	}
	job := rt.Clone(jobs[v])
	if !(job.Worktree == "") {
		found := jobsGit(h, job.Worktree, []string{"status", "--porcelain"})
		if found == nil {
			return DbError{Message: "cannot read " + job.Worktree}
		}
		status := *found
		if !(rt.Trim(status) == "") {
			return DbError{Message: "job " + id + " has uncommitted changes in " + job.Worktree}
		}
	}
	if err := jobsRefresh(h, board); err != nil {
		return err
	}
	if _, err := jobsChange(board.DB, JobEditBuilt{ID: id, Owner: owner}); err != nil {
		return err
	}
	return nil
}

// Sends a job back whose merge of `head` was taken off the trunk again.
func jobsUndone(db int, id string, head, why string) error {
	if _, err := jobsChange(db, JobEditUndone{ID: id, Head: head}); err != nil {
		return err
	}
	if _, err := jobsChange(db, JobEditSendBack{ID: id, Why: why}); err != nil {
		return err
	}
	return nil
}
