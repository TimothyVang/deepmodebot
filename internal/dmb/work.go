package dmb

import (
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

// How often the merge queue may send a job back before it is set aside.
const workMaxReturns int = 25

const workRules string = `- Look at the work that is already committed on this branch before you start. If files in it are changed but not committed, an earlier worker left them: go on from there.
- Prove the result with the project's own tests for what you changed. Start builds and test suites with: dmb load run --who JOB_ID -- COMMAND
- Never weaken a test, a threshold or a check to make it pass.
- Commit everything on this branch. Do not push, open a pull request or merge. The merge queue does that.
- If the reason above is a conflict, fetch and merge the named branch, and keep what both sides wanted.
- If the reason above is review comments, fix each one in the code, or answer it on the pull request with the reason why it is wrong. Then resolve its thread.
- If the job cannot be done, commit nothing and give the reason in your last line.
`

// Why an agent brought no result. Only what `counts` is a failed try: an agent that could not work,
// as at a usage limit, says nothing about the job.
type WorkFailure struct {
	Why    string
	Counts bool
}

type WorkStep interface{ isWorkStep() }

// The job is this worker's now.
type WorkStepStart struct{ Job WorkJob }
type WorkStepBuilt struct{ ID string }
type WorkStepGaveBack struct {
	ID  string
	Why string
}
type WorkStepSetAside struct {
	ID  string
	Why string
}
type WorkStepNoAgent struct {
	ID  string
	Why string
}

// Nothing is free now, but other jobs still run or wait to land.
type WorkStepIdle struct{}

// Nothing is left that a worker could ever take.
type WorkStepFinished struct{}

func (WorkStepStart) isWorkStep()    {}
func (WorkStepBuilt) isWorkStep()    {}
func (WorkStepGaveBack) isWorkStep() {}
func (WorkStepSetAside) isWorkStep() {}
func (WorkStepNoAgent) isWorkStep()  {}
func (WorkStepIdle) isWorkStep()     {}
func (WorkStepFinished) isWorkStep() {}

// What a worker is told. It has to be enough for someone who knows nothing else.
func workBrief(job WorkJob) string {
	text := "You are one of several workers. Do this one job completely and on your own. Nobody can answer questions.\n\nJob " + job.ID + ": " + job.Title + "\n"
	if !(job.Details == "") {
		text = text + "\n" + job.Details + "\n"
	}
	if !(len(job.Files) == 0) {
		text = text + "\nFiles it is expected to change: " + strings.Join(job.Files, ", ") + "\n"
	}
	if !(job.Note == "") {
		text = text + "\nAn earlier try did not land. The reason:\n" + job.Note + "\n"
	}
	place := "- Work only in " + job.Worktree + ", on the branch that is checked out there. Read its AGENTS.md or CLAUDE.md first, if there is one, and follow it."
	return text + "\nRules:\n" + place + "\n" + rt.Replace(workRules, "JOB_ID", job.ID)
}

// Whether the branch holds work that the trunk does not have.
func workHasCommits(h *Host, root string, job WorkJob) bool {
	found := jobsTrunk(h, root)
	if found == nil {
		return false
	}
	count := rt.Or(jobsGit(h, job.Worktree, []string{"rev-list", "--count", *found + "..HEAD"}), "0")
	return rt.Trim(count) != "0"
}

// Takes one job for `owner`. A job that keeps coming back from the merge queue is progress, but not for ever.
func workTake(h *Host, board WorkBoard, owner string) (WorkStep, error) {
	v, err := jobsClaim(h, board, owner, jobsNow(h), jobStallAfter)
	if err != nil {
		return nil, err
	}
	if v == nil {
		v2, err := jobsRead(board.DB)
		if err != nil {
			return nil, err
		}
		if jobsSettled(v2) {
			return WorkStepFinished{}, nil
		}
		return WorkStepIdle{}, nil
	}
	if v.Returned < workMaxReturns {
		return WorkStepStart{Job: *v}, nil
	}
	note := "came back " + strconv.Itoa(v.Returned) + " times, last because: " + v.Note
	if _, err := jobsChange(board.DB, JobEditPark{ID: v.ID, Why: note}); err != nil {
		return nil, err
	}
	return WorkStepSetAside{ID: v.ID, Why: note}, nil
}

// Hands over a job whose agent finished, or says why it does not count as finished.
func workHandOver(h *Host, board WorkBoard, owner string, job WorkJob) *WorkFailure {
	if !workHasCommits(h, board.Root, job) {
		return new(WorkFailure{Why: "the worker ended without a commit", Counts: true})
	}
	if err := jobsFinish(h, board, job.ID, owner); err != nil {
		failure := err.(DbError)
		return new(WorkFailure{Why: failure.Message, Counts: true})
	}
	return nil
}

// Brings a job to an end after its agent stopped. `tries` is how often a worker may end without a result
// before the job is set aside. A job that comes back from the merge queue is no failed try.
func workSettle(h *Host, board WorkBoard, owner string, job WorkJob, ended *WorkFailure, tries int) (WorkStep, error) {
	var found *WorkFailure
	if ended != nil {
		found = ended
	} else {
		found = workHandOver(h, board, owner, job)
	}
	if found == nil {
		return WorkStepBuilt{ID: job.ID}, nil
	}
	why := found.Why
	// Someone else may have taken the job over or set it aside in the meantime.
	ours := false
	v, err := jobsRead(board.DB)
	if err != nil {
		return nil, err
	}
	for _, now := range v {
		if now.ID == job.ID && now.State == jobWorking && now.Owner == owner {
			ours = true
		}
	}
	if !ours {
		return WorkStepGaveBack{ID: job.ID, Why: why}, nil
	}
	if !found.Counts {
		if _, err := jobsChange(board.DB, JobEditRelease{ID: job.ID, Owner: owner}); err != nil {
			return nil, err
		}
		return WorkStepNoAgent{ID: job.ID, Why: why}, nil
	}
	parked, err := jobsChange(board.DB, JobEditGiveBack{ID: job.ID, Owner: owner, Why: why, Tries: tries})
	if err != nil {
		return nil, err
	}
	if parked == "" {
		return WorkStepGaveBack{ID: job.ID, Why: why}, nil
	}
	return WorkStepSetAside{ID: job.ID, Why: parked}, nil
}
