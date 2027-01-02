package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

// Seconds a worker may stay silent before its job counts as abandoned.
const jobStallAfter int64 = 1200

type JobSeen struct {
	ID        string
	Touched   []string
	ChangedAt int64
}

// One change to the board. Its answer is the job it concerns, or the note a job was set aside with.
type JobEdit interface{ isJobEdit() }

type JobEditAdd struct{ Job WorkJob }
type JobEditRemove struct{ ID string }
type JobEditSeen struct{ Seen []JobSeen }
type JobEditClaim struct {
	Owner      string
	Now        int64
	StallAfter int64
}
type JobEditSettle struct {
	ID       string
	Owner    string
	Worktree string
}
type JobEditBeat struct {
	ID    string
	Owner string
	Now   int64
}
type JobEditBuilt struct {
	ID    string
	Owner string
}
type JobEditRelease struct {
	ID    string
	Owner string
}
type JobEditGiveBack struct {
	ID    string
	Owner string
	Why   string
	Tries int
}
type JobEditSendBack struct {
	ID  string
	Why string
}
type JobEditUndone struct {
	ID   string
	Head string
}
type JobEditLanded struct {
	ID          string
	Head        string
	TrunkCommit string
}
type JobEditPark struct {
	ID  string
	Why string
}
type JobEditUnpark struct{ ID string }

func (JobEditAdd) isJobEdit()      {}
func (JobEditRemove) isJobEdit()   {}
func (JobEditSeen) isJobEdit()     {}
func (JobEditClaim) isJobEdit()    {}
func (JobEditSettle) isJobEdit()   {}
func (JobEditBeat) isJobEdit()     {}
func (JobEditBuilt) isJobEdit()    {}
func (JobEditRelease) isJobEdit()  {}
func (JobEditGiveBack) isJobEdit() {}
func (JobEditSendBack) isJobEdit() {}
func (JobEditUndone) isJobEdit()   {}
func (JobEditLanded) isJobEdit()   {}
func (JobEditPark) isJobEdit()     {}
func (JobEditUnpark) isJobEdit()   {}

func jobIDOK(id string) bool {
	if id == "" || len(id) > 48 || strings.Contains(id, "..") {
		return false
	}
	for i := range len(id) {
		c := id[i]
		plain := c >= 48 && c <= 57 || c >= 65 && c <= 90 || c >= 97 && c <= 122
		joins := c == 45 || c == 46 || c == 95
		if !plain && (!joins || i == 0) {
			return false
		}
	}
	return !strings.HasSuffix(id, ".") && !strings.HasSuffix(id, "-")
}

func jobFind(jobs []WorkJob, id string) (int, error) {
	found := jobIndex(jobs, id)
	if found == nil {
		return 0, DbError{Message: "no job " + id + " on the board"}
	}
	return *found, nil
}

func jobHeld(jobs []WorkJob, id, owner string) (int, error) {
	i, err := jobFind(jobs, id)
	if err != nil {
		return 0, err
	}
	if jobs[i].State != jobWorking {
		return 0, DbError{Message: "job " + id + " is not being worked on"}
	}
	if jobs[i].Owner != owner {
		return 0, DbError{Message: "job " + id + " now belongs to " + jobs[i].Owner + "; stop working on it"}
	}
	return i, nil
}

func jobBuilt(jobs []WorkJob, id, so string) (int, error) {
	i, err := jobFind(jobs, id)
	if err != nil {
		return 0, err
	}
	if jobs[i].State != jobBuiltValue {
		return 0, DbError{Message: "job " + id + " is not finished, so it cannot " + so}
	}
	return i, nil
}

func jobClaim(jobs *[]WorkJob, owner string, now, stallAfter int64) (string, error) {
	for _, job := range *jobs {
		if job.State == jobWorking && job.Owner == owner {
			return job.ID, nil
		}
	}
	v, err := jobsNext(*jobs, now, stallAfter)
	if err != nil {
		return "", err
	}
	if v == nil {
		return "", nil
	}
	id := *v
	i, err := jobFind(*jobs, id)
	if err != nil {
		return "", err
	}
	if (*jobs)[i].State == jobReady {
		jobsCountPassedOver(jobs, id)
	}
	(*jobs)[i].State = jobWorking
	(*jobs)[i].Owner = owner
	(*jobs)[i].Progress = now
	(*jobs)[i].PassedOver = 0
	return id, nil
}

func jobGiveBack(jobs *[]WorkJob, id string, owner, why string, tries int) (string, error) {
	i, err := jobHeld(*jobs, id, owner)
	if err != nil {
		return "", err
	}
	(*jobs)[i].Failed++
	(*jobs)[i].Owner = ""
	if (*jobs)[i].Failed < tries {
		(*jobs)[i].State = jobReady
		(*jobs)[i].Note = why
		return "", nil
	}
	note := "failed " + strconv.Itoa((*jobs)[i].Failed) + " times, last because: " + why
	(*jobs)[i].State = jobParked
	(*jobs)[i].Note = note
	return note, nil
}

func jobAdd(jobs *[]WorkJob, job WorkJob) (string, error) {
	if !jobIDOK(job.ID) {
		return "", DbError{Message: "job id " + jsonx.Encode(job.ID) + " must be 1 to 48 letters, digits, dots, dashes or underscores"}
	}
	for _, other := range *jobs {
		if rt.Lower(other.ID) == rt.Lower(job.ID) {
			return "", DbError{Message: "job " + other.ID + " is already on the board"}
		}
	}
	*jobs = append(*jobs, rt.Clone(job))
	return job.ID, nil
}

func jobSeen(jobs *[]WorkJob, seen []JobSeen) {
	for _, one := range seen {
		found := jobIndex(*jobs, one.ID)
		if found == nil {
			continue
		}
		i := *found
		(*jobs)[i].Touched = slices.Clone(one.Touched)
		(*jobs)[i].Progress = max((*jobs)[i].Progress, one.ChangedAt)
	}
}

// `worktree` is empty when the job's folder could not be made; the job is then free again.
func jobSettle(jobs *[]WorkJob, id string, owner, worktree string) error {
	i, err := jobHeld(*jobs, id, owner)
	if err != nil {
		return err
	}
	if worktree == "" {
		(*jobs)[i].State = jobReady
		(*jobs)[i].Owner = ""
	} else {
		(*jobs)[i].Worktree = worktree
	}
	return nil
}

func jobEdit(jobs *[]WorkJob, edit JobEdit) (string, error) {
	switch kind := edit.(type) {
	case JobEditAdd:
		v, err := jobAdd(jobs, kind.Job)
		if err != nil {
			return "", err
		}
		return v, nil
	case JobEditRemove:
		if _, err := jobFind(*jobs, kind.ID); err != nil {
			return "", err
		}
		var kept []WorkJob
		for _, job := range *jobs {
			if job.ID != kind.ID {
				kept = append(kept, rt.Clone(job))
			}
		}
		*jobs = kept
	case JobEditSeen:
		jobSeen(jobs, kind.Seen)
	case JobEditClaim:
		v, err := jobClaim(jobs, kind.Owner, kind.Now, kind.StallAfter)
		if err != nil {
			return "", err
		}
		return v, nil
	case JobEditSettle:
		if err := jobSettle(jobs, kind.ID, kind.Owner, kind.Worktree); err != nil {
			return "", err
		}
	case JobEditBeat:
		i, err := jobHeld(*jobs, kind.ID, kind.Owner)
		if err != nil {
			return "", err
		}
		(*jobs)[i].Progress = kind.Now
	case JobEditBuilt:
		i2, err := jobHeld(*jobs, kind.ID, kind.Owner)
		if err != nil {
			return "", err
		}
		(*jobs)[i2].State = jobBuiltValue
		(*jobs)[i2].Fix = false
	case JobEditRelease:
		if err := jobSettle(jobs, kind.ID, kind.Owner, ""); err != nil {
			return "", err
		}
	case JobEditGiveBack:
		v2, err := jobGiveBack(jobs, kind.ID, kind.Owner, kind.Why, kind.Tries)
		if err != nil {
			return "", err
		}
		return v2, nil
	case JobEditSendBack:
		i3, err := jobBuilt(*jobs, kind.ID, "be sent back")
		if err != nil {
			return "", err
		}
		(*jobs)[i3].State = jobReady
		(*jobs)[i3].Fix = true
		(*jobs)[i3].Owner = ""
		(*jobs)[i3].Note = kind.Why
		(*jobs)[i3].Returned++
	case JobEditUndone:
		i4, err := jobFind(*jobs, kind.ID)
		if err != nil {
			return "", err
		}
		(*jobs)[i4].Undone = kind.Head
	case JobEditLanded:
		i5, err := jobBuilt(*jobs, kind.ID, "have landed")
		if err != nil {
			return "", err
		}
		(*jobs)[i5].State = jobLanded
		(*jobs)[i5].Head = kind.Head
		(*jobs)[i5].TrunkCommit = kind.TrunkCommit
	case JobEditPark:
		i6, err := jobFind(*jobs, kind.ID)
		if err != nil {
			return "", err
		}
		(*jobs)[i6].State = jobParked
		(*jobs)[i6].Owner = ""
		(*jobs)[i6].Note = kind.Why
	case JobEditUnpark:
		i7, err := jobFind(*jobs, kind.ID)
		if err != nil {
			return "", err
		}
		if (*jobs)[i7].State != jobParked {
			return "", DbError{Message: "job " + kind.ID + " is not parked"}
		}
		(*jobs)[i7].State = jobReady
		(*jobs)[i7].Failed = 0
		(*jobs)[i7].Returned = 0
	}
	return "", nil
}

func jobEditError(jobs *[]WorkJob, edit JobEdit) string {
	if _, err := jobEdit(jobs, edit); err != nil {
		failure := err.(DbError)
		return failure.Message
	}
	return ""
}
