package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

const landMoved string = "the trunk moved while its batch was checked"

// The default branch of origin as it is right now.
type LandTrunk struct {
	Name   string
	Commit string
}

type LandVerdict interface{ isLandVerdict() }

type LandVerdictReady struct{}

// Checks or reviews are still running.
type LandVerdictPending struct{ What string }

// The worker has to change something first.
type LandVerdictRejected struct{ Why string }

// Cannot be merged into the trunk as it is.
type LandVerdictConflicts struct{}

// Merged already, as when the queue stopped before it could tell the board.
type LandVerdictMerged struct{}

func (LandVerdictReady) isLandVerdict()     {}
func (LandVerdictPending) isLandVerdict()   {}
func (LandVerdictRejected) isLandVerdict()  {}
func (LandVerdictConflicts) isLandVerdict() {}
func (LandVerdictMerged) isLandVerdict()    {}

// A pull request as the host reports it for exactly this commit.
type LandPull struct {
	Number  int
	Head    string
	Verdict LandVerdict
}

// What a review said: a comment to leave, and why the job goes back (empty when it is accepted).
type LandDecision struct {
	News    string
	Refusal string
}

// Where pull requests live. GitHub in use, a local repository in the tests.
type LandHost interface {
	// The open pull request of `branch` at `head`, opened if there is none.
	Pull(job WorkJob, branch string, head, trunk string) (LandPull, error)
	// Merges exactly this commit and returns the commit that put it on the trunk.
	Merge(pull LandPull, trunk string) (string, error)
	// Leaves a comment for whoever reads the pull request later.
	Comment(pull LandPull, text string) error
	// Merges `branch`, which undoes a merge, without waiting for checks.
	Undo(branch, title string, why, trunk string) error
}

// The project's own checks and the review of a change.
type LandJudge interface {
	// Runs every check in a folder. Returns what failed.
	Check(dir string) *string
	// Whether the host's checks count, so that only `rest` is left for a job tested on the newest trunk.
	TrustsHost() bool
	Rest(dir string) *string
	// Reviews a job against the trunk. A failure means that nobody can review it now.
	Review(job WorkJob, head, trunk string) (LandDecision, error)
}

type LandReport struct {
	Landed   []string   `json:"landed"`
	SentBack [][]string `json:"sent_back"`
	Waiting  [][]string `json:"waiting"`
	Undone   []string   `json:"undone"`
	// Set when the trunk fails its own checks, so that no job is to blame.
	TrunkBroken *string `json:"trunk_broken"`
}

type LandCandidate struct {
	Job    WorkJob
	Branch string
	Pull   LandPull
}

// One tested state of the trunk plus some jobs, in a worktree of its own.
type LandTrial struct {
	Dir  string
	Base string
	// What the checks said about the trunk alone, once they ran on it.
	TrunkKnown   bool
	TrunkFailure *string
}

// What a batch came to: jobs that pass together, and jobs to send back with the reason.
type LandOutcome struct {
	Good []LandCandidate
	// Exact commit and tree of the accepted prefix. Never resolve HEAD after a judge ran.
	Commit      string
	Tested      string
	Bad         []rt.Tuple2[LandCandidate, string]
	TrunkBroken *string
}

func landGit(h *Host, root string, args []string) (string, error) {
	ok, out, errValue := coverageGit(h, root, args)
	if !ok {
		return "", DbError{Message: "git " + strings.Join(args, " ") + ": " + rt.Trim(errValue)}
	}
	return rt.Trim(out), nil
}

func landOK(h *Host, root string, args []string) bool {
	v, _, _ := coverageGit(h, root, args)
	return v
}

func landAsDmb(args []string) []string {
	full := []string{"-c", "user.name=dmb", "-c", "user.email=dmb@localhost"}
	for _, arg := range args {
		full = append(full, arg)
	}
	return full
}

func landTree(h *Host, root, commit string) (string, error) {
	v, err := landGit(h, root, []string{"rev-parse", commit + "^{tree}"})
	if err != nil {
		return "", err
	}
	return v, nil
}

// Fetches origin and returns its default branch.
func landFetchedTrunk(h *Host, root string) (LandTrunk, error) {
	ok, _, errValue := coverageGit(h, root, []string{"fetch", "-q", "--prune", "origin"})
	if !ok {
		return LandTrunk{}, DbError{Message: "cannot fetch origin: " + rt.Trim(errValue)}
	}
	landOK(h, root, []string{"remote", "set-head", "origin", "--auto"})
	head := rt.Or(jobsLine(h, root, []string{"symbolic-ref", "-q", "--short", "refs/remotes/origin/HEAD"}), "")
	v, _ := strings.CutPrefix(head, "origin/")
	names := []string{v, "main", "master"}
	for _, name := range names {
		if name == "" {
			continue
		}
		commit := rt.Or(jobsLine(h, root, []string{"rev-parse", "-q", "--verify", "refs/remotes/origin/" + name}), "")
		if !(commit == "") {
			return LandTrunk{Name: name, Commit: commit}, nil
		}
	}
	return LandTrunk{}, DbError{Message: "origin has no default branch"}
}

// The parent of the squash commit when `head` merged into that parent gives exactly the tree of the squash commit.
func landSquashedFrom(h *Host, dir string, squash, head string) *string {
	parents, err := landGit(h, dir, []string{"rev-list", "--parents", "-n1", squash})
	if err != nil {
		return nil
	}
	ids := rt.Split(parents, " ")
	if len(ids) != 2 {
		return nil
	}
	ok, out, _ := coverageGit(h, dir, []string{"merge-tree", "--write-tree", ids[1], head})
	if !ok {
		return nil
	}
	wanted, err := landTree(h, dir, squash)
	if err != nil {
		return nil
	}
	if rt.Trim(rt.Split(out, "\n")[0]) != wanted {
		return nil
	}
	return new(ids[1])
}

// Merges a commit into the checked out branch of `dir`. A conflict is taken back and its files are returned.
func landMergeIn(h *Host, dir, commit string, ours bool) *string {
	args := landAsDmb([]string{"merge", "--no-edit", "-q"})
	if ours {
		args = append(args, "-s")
		args = append(args, "ours")
	}
	args = append(args, commit)
	if landOK(h, dir, args) {
		return nil
	}
	files, _ := landGit(h, dir, []string{"diff", "--name-only", "--diff-filter=U"})
	landOK(h, dir, []string{"merge", "--abort"})
	return new(rt.Replace(files, "\n", ", "))
}

// Merges the parent of each squash commit and then the squash commit itself, which adds nothing, and then the trunk.
// A conflict puts the branch back where it was and returns its files.
func landMergeAround(h *Host, dir string, around []rt.Tuple2[string, string], trunk string) (*string, error) {
	before, err := landGit(h, dir, []string{"rev-parse", "HEAD"})
	if err != nil {
		return nil, err
	}
	var steps []rt.Tuple2[string, bool]
	for _, pair := range around {
		steps = append(steps, rt.Tuple2[string, bool]{A: pair.B, B: false})
		steps = append(steps, rt.Tuple2[string, bool]{A: pair.A, B: true})
	}
	steps = append(steps, rt.Tuple2[string, bool]{A: trunk, B: false})
	for _, step := range steps {
		if found := landMergeIn(h, dir, step.A, step.B); found != nil {
			if _, err := landGit(h, dir, []string{"reset", "--hard", "-q", before}); err != nil {
				return nil, err
			}
			return new(*found), nil
		}
	}
	return nil, nil
}

// The last part of a check's output, enough to act on without flooding the board.
func landShortened(output string) string {
	text := rt.Trim(output)
	at := len(text)
	left := 4001
	for at > 0 && left > 0 {
		at--
		if text[at] < 128 || text[at] >= 192 {
			left--
		}
	}
	return text[at:]
}

func landReset(h *Host, dir, commit string) error {
	landOK(h, dir, []string{"merge", "--abort"})
	if _, err := landGit(h, dir, []string{"reset", "--hard", "-q", commit}); err != nil {
		return err
	}
	if _, err := landGit(h, dir, []string{"clean", "-fdq"}); err != nil {
		return err
	}
	return nil
}

// Puts the jobs on top of the accepted prefix in order. Returns the job that does not fit and the files it clashes in.
func landCombine(h *Host, trial LandTrial, prefixValue string, jobs []LandCandidate) (*rt.Tuple2[string, string], error) {
	if err := landReset(h, trial.Dir, prefixValue); err != nil {
		return nil, err
	}
	for _, one := range jobs {
		ok, _, errValue := coverageGit(h, trial.Dir, landAsDmb([]string{"merge", "--no-ff", "--no-edit", "-q", one.Pull.Head}))
		if ok {
			continue
		}
		files, err := landGit(h, trial.Dir, []string{"diff", "--name-only", "--diff-filter=U"})
		if err != nil {
			return nil, err
		}
		if files == "" {
			return nil, DbError{Message: "cannot combine " + one.Job.ID + ": " + rt.Trim(errValue)}
		}
		return new(rt.Tuple2[string, string]{A: one.Job.ID, B: rt.Replace(files, "\n", ", ")}), nil
	}
	return nil, nil
}

// What fails on the trunk alone, checked once.
func landTrunkFailure(h *Host, trial *LandTrial) (*string, error) {
	if !trial.TrunkKnown {
		if err := landReset(h, trial.Dir, trial.Base); err != nil {
			return nil, err
		}
		trial.TrunkFailure = h.LandJudge.Check(trial.Dir)
		trial.TrunkKnown = true
	}
	return trial.TrunkFailure, nil
}

func landCheckBatch(h *Host, trial LandTrial, jobs []LandCandidate, outcome *LandOutcome) (*string, string, error) {
	snapshotValue, err := landGit(h, trial.Dir, []string{"rev-parse", "HEAD", "HEAD^{tree}"})
	if err != nil {
		return nil, "", err
	}
	ids := rt.Split(snapshotValue, "\n")
	commit := rt.Trim(ids[0])
	failure := h.LandJudge.Check(trial.Dir)
	if failure == nil {
		for _, one := range jobs {
			outcome.Good = append(outcome.Good, rt.Clone(one))
		}
		outcome.Commit = commit
		outcome.Tested = rt.Trim(ids[1])
	}
	return failure, commit, nil
}

func landRejectConflict(jobs []LandCandidate, clash rt.Tuple2[string, string], hasAccepted bool, outcome *LandOutcome) ([]LandCandidate, error) {
	var rest []LandCandidate
	var others string
	if !hasAccepted && len(jobs) == 1 {
		others = "the trunk"
	} else {
		others = "the trunk or a job that lands before it"
	}
	for _, one := range jobs {
		if one.Job.ID == clash.A {
			outcome.Bad = append(outcome.Bad, rt.Tuple2[LandCandidate, string]{A: rt.Clone(one), B: "changes the same lines as " + others + ": " + clash.B})
		} else {
			rest = append(rest, rt.Clone(one))
		}
	}
	if len(rest) == len(jobs) {
		return nil, DbError{Message: clash.A + " no longer combines: " + clash.B}
	}
	return rest, nil
}

// Finds the jobs that pass together. A failing batch is halved until the job to blame is alone, so
// one bad job among n costs about log n more checks and never holds back the others.
func landSortOut(h *Host, trial *LandTrial, jobs []LandCandidate, outcome *LandOutcome) error {
	if len(jobs) == 0 || outcome.TrunkBroken != nil {
		return nil
	}
	v, err := landCombine(h, *trial, outcome.Commit, jobs)
	if err != nil {
		return err
	}
	if v != nil {
		hasAccepted := !(len(outcome.Good) == 0)
		rest, err := landRejectConflict(jobs, *v, hasAccepted, outcome)
		if err != nil {
			return err
		}
		if len(rest) == 0 {
			if err := landReset(h, trial.Dir, outcome.Commit); err != nil {
				return err
			}
			return nil
		}
		if err := landSortOut(h, trial, rest, outcome); err != nil {
			return err
		}
		return nil
	}
	result, commit, err := landCheckBatch(h, *trial, jobs, outcome)
	if err != nil {
		return err
	}
	if result == nil {
		return nil
	}
	failure := *result
	if len(jobs) == 1 {
		if len(outcome.Good) == 0 {
			v2, err := landTrunkFailure(h, trial)
			if err != nil {
				return err
			}
			if v2 != nil {
				outcome.TrunkBroken = new(landShortened(*v2))
				return nil
			}
		}
		// Once more before blaming the job, because a check can fail by chance.
		if err := landReset(h, trial.Dir, commit); err != nil {
			return err
		}
		retry, _, err := landCheckBatch(h, *trial, jobs, outcome)
		if err != nil {
			return err
		}
		if retry == nil {
			return nil
		}
		outcome.Bad = append(outcome.Bad, rt.Tuple2[LandCandidate, string]{A: rt.Clone(jobs[0]), B: "the checks fail with it on top of the trunk and the jobs that land before it:\n" + landShortened(failure)})
		return nil
	}
	half := len(jobs) / 2
	var first []LandCandidate
	var second []LandCandidate
	for i := range len(jobs) {
		if i < half {
			first = append(first, rt.Clone(jobs[i]))
		} else {
			second = append(second, rt.Clone(jobs[i]))
		}
	}
	if err := landSortOut(h, trial, first, outcome); err != nil {
		return err
	}
	if err := landSortOut(h, trial, second, outcome); err != nil {
		return err
	}
	return nil
}

// The lock of the one queue a repository may have.
func landLock(h *Host, root string) (*sys.File, error) {
	dir, err := scratchDir(h, root)
	if err != nil {
		switch failure := err.(type) {
		case sys.IoError:
			return nil, DbError{Message: gateMapError(failure.Kind)}
		case DbError:
			return nil, DbError{Message: failure.Message}
		default:
			panic("unreachable")
		}
	}
	path := nativeJoin(dir, "landing.lock")
	fd, err := h.Fs.Open(path, sys.OpenReadWriteCreateNoFollow)
	if err != nil {
		failure := err.(sys.IoError)
		return nil, DbError{Message: gateMapError(failure.Kind)}
	}
	subject := rt.TryUnit(h.Fs.Lock(fd, sys.TryLockExclusive))
	if subject.Err == nil {
		return fd, nil
	}
	errValue := subject.Err.(sys.IoError)
	_ = h.Fs.Close(fd)
	if errValue.Kind == sys.WouldBlock {
		return nil, DbError{Message: "another merge queue already runs for this repository"}
	}
	return nil, DbError{Message: "cannot lock " + path + ": " + gateMapError(errValue.Kind)}
}

func landUnlock(h *Host, fd *sys.File) {
	_ = h.Fs.Lock(fd, sys.Unlock)
	_ = h.Fs.Close(fd)
}

func landSendBack(board WorkBoard, id, why string, report *LandReport) error {
	if _, err := jobsChange(board.DB, JobEditSendBack{ID: id, Why: why}); err != nil {
		return err
	}
	report.SentBack = append(report.SentBack, []string{id, why})
	return nil
}

// Takes every finished job as far as it can go now.
func landPass(h *Host, board WorkBoard) (LandReport, error) {
	report := LandReport{}
	var built []WorkJob
	v, err := jobsRead(board.DB)
	if err != nil {
		return LandReport{}, err
	}
	for _, job := range v {
		if job.State == jobBuiltValue {
			built = append(built, rt.Clone(job))
		}
	}
	if len(built) == 0 {
		return report, nil
	}
	trunk, err := landFetchedTrunk(h, board.Root)
	if err != nil {
		return LandReport{}, err
	}
	var ready []LandCandidate
	for _, job2 := range built {
		branch := "job/" + job2.ID
		head, err := landGit(h, board.Root, []string{"rev-parse", "--verify", "refs/heads/" + branch})
		if err != nil {
			return LandReport{}, err
		}
		pull, err := h.LandHost.Pull(job2, branch, head, trunk.Name)
		if err != nil {
			failure := err.(DbError)
			report.Waiting = append(report.Waiting, []string{job2.ID, failure.Message})
			continue
		}
		verdict := landReviewed(h, job2, pull, trunk)
		switch kind := verdict.(type) {
		case LandVerdictReady:
			ready = append(ready, LandCandidate{Job: rt.Clone(job2), Branch: branch, Pull: pull})
		case LandVerdictPending:
			report.Waiting = append(report.Waiting, []string{job2.ID, kind.What})
		case LandVerdictRejected:
			if err := landSendBack(board, job2.ID, kind.Why, &report); err != nil {
				return LandReport{}, err
			}
		case LandVerdictConflicts:
			if err := landMergeTrunkIn(h, board, job2, trunk, &report); err != nil {
				return LandReport{}, err
			}
		case LandVerdictMerged:
			if err := landCatchUp(h, board, LandCandidate{Job: rt.Clone(job2), Branch: branch, Pull: pull}, trunk, &report); err != nil {
				return LandReport{}, err
			}
		}
	}
	slices.SortStableFunc(ready, landOrder)
	if len(ready) == 0 {
		return report, nil
	}
	good, tested, err := landGoodTogether(h, board, trunk, ready, &report)
	if err != nil {
		return LandReport{}, err
	}
	if !(len(good) == 0) {
		if err := landMergeAll(h, board, trunk, good, tested, &report); err != nil {
			return LandReport{}, err
		}
	}
	return report, nil
}

// Jobs that waited longest come first.
func landOrder(a, b LandCandidate) int {
	if a.Job.PassedOver > b.Job.PassedOver {
		return -1
	}
	if a.Job.PassedOver < b.Job.PassedOver {
		return 1
	}
	if a.Job.ID < b.Job.ID {
		return -1
	}
	if a.Job.ID > b.Job.ID {
		return 1
	}
	return 0
}

// Lets the review decide about a pull request that is ready in every other way.
func landReviewed(h *Host, job WorkJob, pull LandPull, trunk LandTrunk) LandVerdict {
	is := false
	if _, ok := pull.Verdict.(LandVerdictReady); ok {
		is = true
	}
	if !is {
		return pull.Verdict
	}
	decision, err := h.LandJudge.Review(job, pull.Head, trunk.Commit)
	if err != nil {
		failure := err.(DbError)
		return LandVerdictPending{What: failure.Message}
	}
	if !(decision.News == "") {
		if err := h.LandHost.Comment(pull, decision.News); err != nil {
			switch failure := err.(type) {
			case DbError:
				h.Stdio.Eprintln("land: " + job.ID + ": " + failure.Message)
			}
		}
	}
	if decision.Refusal == "" {
		return LandVerdictReady{}
	}
	return LandVerdictRejected{Why: decision.Refusal}
}

// Merges the trunk into the job. Git follows moved files where the host does not, so many conflicts
// need no worker. A real one goes back with its files.
func landMergeTrunkIn(h *Host, board WorkBoard, job WorkJob, trunk LandTrunk, report *LandReport) error {
	if !landClean(h, job.Worktree) {
		if err := landSendBack(board, job.ID, "conflicts with "+trunk.Name+", and its worktree has uncommitted changes", report); err != nil {
			return err
		}
		return nil
	}
	merged := trunk.Name + " was merged into it, so its checks start again"
	found := landMergeIn(h, job.Worktree, trunk.Commit, false)
	if found == nil {
		report.Waiting = append(report.Waiting, []string{job.ID, merged})
		return nil
	}
	files := *found
	// The squash commits of landed jobs hide that the branch has their work already: merge around them.
	around, err := landSquashedIn(h, board, job.Worktree, trunk)
	if err != nil {
		return err
	}
	if !(len(around) == 0) {
		v, err := landMergeAround(h, job.Worktree, around, trunk.Commit)
		if err != nil {
			return err
		}
		if v == nil {
			report.Waiting = append(report.Waiting, []string{job.ID, merged})
			return nil
		}
		found2 := *v
		if !(found2 == "") {
			files = found2
		}
	}
	if err := landSendBack(board, job.ID, "conflicts with "+trunk.Name+" in "+files+"; merge "+trunk.Name+" into the branch and resolve it", report); err != nil {
		return err
	}
	return nil
}

// The squash commits on the trunk, oldest first with their parents, of landed jobs whose commits the
// branch in `dir` contains: a squash commit that holds exactly what its job's head adds to its parent.
func landSquashedIn(h *Host, board WorkBoard, dir string, trunk LandTrunk) ([]rt.Tuple2[string, string], error) {
	var found []rt.Tuple3[int, string, string]
	v, err := jobsRead(board.DB)
	if err != nil {
		return nil, err
	}
	for _, job := range v {
		if job.State != jobLanded || job.Head == "" || job.TrunkCommit == "" {
			continue
		}
		if !landAncestor(h, dir, job.Head, "HEAD") || landAncestor(h, dir, job.TrunkCommit, "HEAD") || !landAncestor(h, dir, job.TrunkCommit, trunk.Commit) {
			continue
		}
		found2 := landSquashedFrom(h, dir, job.TrunkCommit, job.Head)
		if found2 == nil {
			continue
		}
		parent := *found2
		count, err := landGit(h, dir, []string{"rev-list", "--count", job.TrunkCommit})
		if err != nil {
			continue
		}
		age, err := rt.ParseCount(count)
		if err != nil {
			continue
		}
		found = append(found, rt.Tuple3[int, string, string]{A: age, B: job.TrunkCommit, C: parent})
	}
	slices.SortStableFunc(found, landOlder)
	var pairs []rt.Tuple2[string, string]
	for _, one := range found {
		pairs = append(pairs, rt.Tuple2[string, string]{A: one.B, B: one.C})
	}
	return pairs, nil
}

func landOlder(a, b rt.Tuple3[int, string, string]) int {
	if a.A < b.A {
		return -1
	}
	if a.A > b.A {
		return 1
	}
	if a.B < b.B {
		return -1
	}
	if a.B > b.B {
		return 1
	}
	return 0
}

func landAncestor(h *Host, dir string, old, newValue string) bool {
	return landOK(h, dir, []string{"merge-base", "--is-ancestor", old, newValue})
}

// Whether a worktree exists and holds nothing uncommitted.
func landClean(h *Host, dir string) bool {
	if dir == "" {
		return false
	}
	ok, out, _ := coverageGit(h, dir, []string{"status", "--porcelain"})
	return ok && rt.Trim(out) == ""
}

// The recent trunk commit that is the squash of `head`, or nothing when none can be found.
func landBecame(h *Host, root, head string, trunk LandTrunk) string {
	listed, _ := landGit(h, root, []string{"rev-list", "--parents", "--first-parent", "-n", "200", trunk.Commit})
	for _, line := range rt.Lines(listed) {
		ids := rt.Split(line, " ")
		if len(ids) == 2 && landSquashedFrom(h, root, ids[0], head) != nil {
			return ids[0]
		}
	}
	return ""
}

// Tells the board about a merge it never heard of.
func landCatchUp(h *Host, board WorkBoard, one LandCandidate, trunk LandTrunk, report *LandReport) error {
	if one.Job.Undone == one.Pull.Head {
		if err := landSendBack(board, one.Job.ID, "this commit was merged and undone before; commit a fix first", report); err != nil {
			return err
		}
		return nil
	}
	// The commit is found again by its content, for the stacked jobs that come later.
	if err := landLanded(h, board, one, landBecame(h, board.Root, one.Pull.Head, trunk), report); err != nil {
		return err
	}
	return nil
}

func landLanded(h *Host, board WorkBoard, one LandCandidate, commit string, report *LandReport) error {
	if _, err := jobsChange(board.DB, JobEditLanded{ID: one.Job.ID, Head: one.Pull.Head, TrunkCommit: commit}); err != nil {
		return err
	}
	landClearAway(h, board.Root, one)
	report.Landed = append(report.Landed, one.Job.ID)
	return nil
}

// Removes the worktree and branch of a landed job unless they hold something that did not land.
func landClearAway(h *Host, root string, one LandCandidate) {
	if !landClean(h, one.Job.Worktree) {
		return
	}
	landOK(h, root, []string{"-c", "core.longpaths=true", "worktree", "remove", one.Job.Worktree})
	head, _ := landGit(h, root, []string{"rev-parse", one.Branch})
	if head == one.Pull.Head {
		landOK(h, root, []string{"branch", "-D", "-q", one.Branch})
	}
}

// The tree of a job that needs no full check, if the rest of the checks passes too.
func landTestedByHost(h *Host, root string, trial LandTrial, ready []LandCandidate) (*string, error) {
	if len(ready) != 1 || !h.LandJudge.TrustsHost() {
		return nil, nil
	}
	head := ready[0].Pull.Head
	if !landAncestor(h, root, trial.Base, head) {
		return nil, nil
	}
	if err := landReset(h, trial.Dir, head); err != nil {
		return nil, err
	}
	if h.LandJudge.Rest(trial.Dir) != nil {
		return nil, nil
	}
	v, err := landTree(h, root, head)
	if err != nil {
		return nil, err
	}
	return new(v), nil
}

// The jobs that pass together, and the tree that passed.
func landGoodTogether(h *Host, board WorkBoard, trunk LandTrunk, ready []LandCandidate, report *LandReport) ([]LandCandidate, string, error) {
	trial, err := landTrial(h, board.Root, trunk.Commit)
	if err != nil {
		return nil, "", err
	}
	v, err := landTestedByHost(h, board.Root, trial, ready)
	if err != nil {
		return nil, "", err
	}
	if v != nil {
		return rt.Clone(ready), *v, nil
	}
	outcome := LandOutcome{Good: []LandCandidate{}, Commit: trial.Base, Tested: "", Bad: []rt.Tuple2[LandCandidate, string]{}, TrunkBroken: nil}
	if err := landSortOut(h, &trial, ready, &outcome); err != nil {
		return nil, "", err
	}
	for _, one := range outcome.Bad {
		if err := landSendBack(board, one.A.Job.ID, one.B, report); err != nil {
			return nil, "", err
		}
	}
	if outcome.TrunkBroken != nil {
		if err := landAskForRepair(board, trunk, *outcome.TrunkBroken); err != nil {
			return nil, "", err
		}
		report.TrunkBroken = new(*outcome.TrunkBroken)
		return []LandCandidate{}, "", nil
	}
	return rt.Clone(outcome.Good), outcome.Tested, nil
}

func landAskForRepair(board WorkBoard, trunk LandTrunk, broken string) error {
	id := "repair-" + trunk.Commit[:8]
	v, err := jobsRead(board.DB)
	if err != nil {
		return err
	}
	for _, job := range v {
		if job.ID == id {
			return nil
		}
	}
	job2 := jobNew(id, "Make the checks pass on "+trunk.Name+" again", 10, []string{}, []string{})
	job2.Note = broken
	job2.Fix = true
	if _, err := jobsChange(board.DB, JobEditAdd{Job: job2}); err != nil {
		return err
	}
	return nil
}

func landTrial(h *Host, root, base string) (LandTrial, error) {
	dir := nativeJoin(nativeJoin(root, ".worktrees"), "landing")
	if !jobsFolder(h, dir) {
		if _, err := landGit(h, root, []string{"worktree", "add", "-q", "--detach", dir, base}); err != nil {
			return LandTrial{}, err
		}
		if err := jobsWarm(h, dir); err != nil {
			switch failure := err.(type) {
			case DbError:
				h.Stdio.Eprintln("land: the first check starts from nothing: " + failure.Message)
			}
		}
	}
	return LandTrial{Dir: dir, Base: base, TrunkKnown: false, TrunkFailure: nil}, nil
}

func landTrunkUnchanged(h *Host, root string, before LandTrunk) (bool, error) {
	advertised, _ := landGit(h, root, []string{"ls-remote", "--symref", "origin", "HEAD"})
	if advertised == "ref: refs/heads/"+before.Name+"\tHEAD\n"+before.Commit+"\tHEAD" {
		return true, nil
	}
	now, err := landFetchedTrunk(h, root)
	if err != nil {
		return false, err
	}
	return now.Commit == before.Commit && now.Name == before.Name, nil
}

func landMergeAll(h *Host, board WorkBoard, before LandTrunk, good []LandCandidate, tested string, report *LandReport) error {
	v, err := landTrunkUnchanged(h, board.Root, before)
	if err != nil {
		return err
	}
	if !v {
		for _, one := range good {
			report.Waiting = append(report.Waiting, []string{one.Job.ID, landMoved})
		}
		return nil
	}
	var merged []rt.Tuple2[LandCandidate, string]
	for _, one := range good {
		commit, err := h.LandHost.Merge(one.Pull, before.Name)
		if err != nil {
			failure := err.(DbError)
			report.Waiting = append(report.Waiting, []string{one.Job.ID, failure.Message})
			continue
		}
		merged = append(merged, rt.Tuple2[LandCandidate, string]{A: rt.Clone(one), B: commit})
	}
	if len(merged) == 0 {
		return nil
	}
	after, err := landFetchedTrunk(h, board.Root)
	if err != nil {
		return err
	}
	// Another tree than the tested one means that someone else merged too, or that a merge was refused.
	v2, err := landTree(h, board.Root, after.Commit)
	if err != nil {
		return err
	}
	if v2 != tested {
		trial, err := landTrial(h, board.Root, after.Commit)
		if err != nil {
			return err
		}
		v3, err := landTrunkFailure(h, &trial)
		if err != nil {
			return err
		}
		if v3 != nil {
			if err := landUndo(h, board, after, merged, *v3, report); err != nil {
				return err
			}
			return nil
		}
	}
	for _, one2 := range merged {
		if err := landLanded(h, board, one2.A, one2.B, report); err != nil {
			return err
		}
	}
	return nil
}

// Takes the merges of this pass off the trunk again, and nobody else's, and sends those jobs back.
func landUndo(h *Host, board WorkBoard, after LandTrunk, merged []rt.Tuple2[LandCandidate, string], failure string, report *LandReport) error {
	trial, err := landTrial(h, board.Root, after.Commit)
	if err != nil {
		return err
	}
	if err := landReset(h, trial.Dir, after.Commit); err != nil {
		return err
	}
	var names []string
	for i := range len(merged) {
		commit := merged[len(merged)-1-i].B
		line, err := landGit(h, trial.Dir, []string{"rev-list", "--parents", "-n1", commit})
		if err != nil {
			return err
		}
		args := landAsDmb([]string{"revert", "--no-edit"})
		if len(rt.Split(line, " ")) > 2 {
			args = append(args, "-m")
			args = append(args, "1")
		}
		args = append(args, commit)
		if _, err := landGit(h, trial.Dir, args); err != nil {
			return err
		}
		names = append(names, merged[i].A.Job.ID)
	}
	branch := "undo/" + after.Commit[:12]
	if _, err := landGit(h, trial.Dir, []string{"branch", "-f", branch, "HEAD"}); err != nil {
		return err
	}
	why := "the checks fail on the trunk after merging it:\n" + landShortened(failure)
	// Written down first: a queue that stops halfway must not take these merges for landed jobs.
	for _, one := range merged {
		if _, err := jobsChange(board.DB, JobEditUndone{ID: one.A.Job.ID, Head: one.A.Pull.Head}); err != nil {
			return err
		}
		if err := landSendBack(board, one.A.Job.ID, why, report); err != nil {
			return err
		}
	}
	if err := h.LandHost.Undo(branch, "Undo "+strings.Join(names, ", "), why, after.Name); err != nil {
		return err
	}
	for _, name := range names {
		report.Undone = append(report.Undone, name)
	}
	return nil
}
