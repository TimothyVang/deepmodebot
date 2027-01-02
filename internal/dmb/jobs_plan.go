package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

// How often clashing jobs may start ahead of a waiting job before its files are kept for it.
const jobMaxPasses int = 3

const jobReady string = "ready"

const jobWorking string = "working"

// Finished in its worktree and waiting to land.
const jobBuiltValue string = "built"

const jobLanded string = "landed"

const jobParked string = "parked"

type WorkJob struct {
	ID    string `json:"id,required"`
	Title string `json:"title,required"`
	// What a worker has to know beyond the title.
	Details string   `json:"details"`
	Needs   []string `json:"needs,required"`
	// Paths or globs the job expects to change.
	Files []string `json:"files,required"`
	// Paths Git says the job has changed.
	Touched []string `json:"touched,required"`
	Minutes int      `json:"minutes,required"`
	State   string   `json:"state,required"`
	// Sent back after a failed check, so nearly finished.
	Fix   bool   `json:"fix,required"`
	Owner string `json:"owner,required"`
	// Why the job was sent back or set aside.
	Note     string `json:"note,required"`
	Worktree string `json:"worktree,required"`
	// Unix seconds of the last sign of progress.
	Progress int64 `json:"progress,required"`
	// Times a clashing job started while this one was waiting.
	PassedOver int `json:"passed_over,required"`
	// The commit whose merge was undone, so that it does not count as landed again.
	Undone string `json:"undone"`
	// How often a worker ended without a result.
	Failed int `json:"failed"`
	// How often the merge queue sent it back. That is progress.
	Returned int `json:"returned"`
	// The head commit the job had when it landed.
	Head string `json:"head"`
	// The commit that put the job on the trunk, empty when unknown.
	TrunkCommit string `json:"trunk_commit"`
}

type JobClash struct {
	A     string   `json:"a,required"`
	B     string   `json:"b,required"`
	Files []string `json:"files,required"`
}

type JobPlan struct {
	// Jobs in one group can run side by side. A group starts after the groups its jobs need.
	Groups [][]string
	// The longest chain of jobs that need each other. Only shortening it finishes everything sooner.
	LongestChain        []string
	LongestChainMinutes int
	Clashes             []JobClash
	// The job that clashes with the most others, and how many.
	MostConnected *rt.Tuple2[string, int]
}

type JobTail struct {
	Minutes int
	Next    string
}

func jobOpen(job WorkJob) bool {
	return job.State != jobLanded && job.State != jobParked
}

func jobOccupies(job WorkJob) bool {
	return job.State == jobWorking || job.State == jobBuiltValue
}

func jobStalled(job WorkJob, now, stallAfter int64) bool {
	return job.State == jobWorking && now-job.Progress > stallAfter
}

func jobLiteralPrefix(glob string) string {
	for i := range len(glob) {
		c := glob[i]
		if c == 42 || c == 63 || c == 91 || c == 123 {
			return glob[:i]
		}
	}
	return glob
}

func jobPathsOverlap(a, b string) bool {
	left := jobLiteralPrefix(a)
	right := jobLiteralPrefix(b)
	exactA := len(left) == len(a)
	exactB := len(right) == len(b)
	if exactA && exactB {
		return a == b
	}
	if exactB {
		return hookSegMatch(a, b) || slopGlob(a, b)
	}
	if exactA {
		return hookSegMatch(b, a) || slopGlob(b, a)
	}
	return strings.HasPrefix(left, right) || strings.HasPrefix(right, left)
}

func jobScope(job WorkJob) []string {
	all := slices.Clone(job.Files)
	for _, file := range job.Touched {
		all = append(all, file)
	}
	rt.Sort(all)
	var out []string
	for _, file2 := range all {
		if len(out) == 0 || out[len(out)-1] != file2 {
			out = append(out, file2)
		}
	}
	return out
}

func jobSharedFiles(a, b WorkJob) []string {
	theirs := jobScope(b)
	var out []string
	for _, mine := range jobScope(a) {
		for _, other := range theirs {
			if jobPathsOverlap(mine, other) {
				out = append(out, mine)
				break
			}
		}
	}
	return out
}

func jobIndex(jobs []WorkJob, id string) *int {
	for i := range len(jobs) {
		if jobs[i].ID == id {
			return new(i)
		}
	}
	return nil
}

func jobPlaceable(jobs []WorkJob, placed []bool, at int) bool {
	if placed[at] {
		return false
	}
	for _, need := range jobs[at].Needs {
		if !placed[rt.Or(jobIndex(jobs, need), at)] {
			return false
		}
	}
	return true
}

func jobFirstPlaceable(jobs []WorkJob, placed []bool) *int {
	var best *int
	for i := range len(jobs) {
		if !jobPlaceable(jobs, placed, i) {
			continue
		}
		if best != nil {
			b := *best
			if jobs[b].ID <= jobs[i].ID {
				continue
			}
		}
		best = new(i)
	}
	return best
}

// Positions of the jobs in the order their needs allow, or the reason there is no such order.
func jobsOrdered(jobs []WorkJob) ([]int, error) {
	for _, job := range jobs {
		for _, need := range job.Needs {
			if jobIndex(jobs, need) == nil {
				return nil, DbError{Message: "job " + job.ID + " needs unknown job " + need}
			}
		}
	}
	placed := rt.Filled[bool](len(jobs), false)
	var order []int
	for len(order) < len(jobs) {
		found := jobFirstPlaceable(jobs, placed)
		if found == nil {
			var left []string
			for i := range len(jobs) {
				if !placed[i] {
					left = append(left, jobs[i].ID)
				}
			}
			rt.Sort(left)
			return nil, DbError{Message: "these jobs need each other in a circle: " + strings.Join(left, ", ")}
		}
		placed[*found] = true
		order = append(order, *found)
	}
	return order, nil
}

// Minutes from the start of each open job to the end of the longest chain that needs it.
func jobsRemaining(jobs []WorkJob, order []int) rt.Map[string, JobTail] {
	var tail rt.Map[string, JobTail]
	for back := range len(order) {
		job := jobs[order[len(order)-1-back]]
		if !jobOpen(job) {
			continue
		}
		after := 0
		next := ""
		for _, other := range jobs {
			if !jobOpen(other) || !ciIn(other.Needs, job.ID) {
				continue
			}
			minutes := jobTail(tail, other.ID)
			if next == "" || minutes > after || minutes == after && other.ID < next {
				after = minutes
				next = other.ID
			}
		}
		tail.Insert(job.ID, JobTail{Minutes: job.Minutes + after, Next: next})
	}
	return tail
}

func jobTail(tail rt.Map[string, JobTail], id string) int {
	tValue, ok := tail.Get(id)
	if !ok {
		return 0
	}
	return tValue.Minutes
}

func jobClashes(open []WorkJob) []JobClash {
	var found []JobClash
	for i := range len(open) {
		end := len(open)
		for k := i + 1; k < end; k++ {
			files := jobSharedFiles(open[i], open[k])
			if !(len(files) == 0) {
				found = append(found, JobClash{A: open[i].ID, B: open[k].ID, Files: files})
			}
		}
	}
	return found
}

func jobMeets(clashes []JobClash, group []string, id string) bool {
	for _, c := range clashes {
		if c.A == id && ciIn(group, c.B) || c.B == id && ciIn(group, c.A) {
			return true
		}
	}
	return false
}

func jobGroups(open []WorkJob, clashes []JobClash) [][]string {
	var groups [][]string
	for _, job := range open {
		at := 0
		for i := range len(groups) {
			for _, id := range groups[i] {
				if ciIn(job.Needs, id) {
					at = i + 1
				}
			}
		}
		for at < len(groups) && jobMeets(clashes, groups[at], job.ID) {
			at++
		}
		if at < len(groups) {
			groups[at] = append(groups[at], job.ID)
		} else {
			groups = append(groups, []string{job.ID})
		}
	}
	return groups
}

func jobLongest(open []WorkJob, tail rt.Map[string, JobTail]) string {
	cursor := ""
	for _, job := range open {
		minutes := jobTail(tail, job.ID)
		best := jobTail(tail, cursor)
		if cursor == "" || minutes > best || minutes == best && job.ID < cursor {
			cursor = job.ID
		}
	}
	return cursor
}

func jobMostConnected(open []WorkJob, clashes []JobClash) *rt.Tuple2[string, int] {
	var most *rt.Tuple2[string, int]
	for _, job := range open {
		count := 0
		for _, c := range clashes {
			if c.A == job.ID || c.B == job.ID {
				count++
			}
		}
		if count == 0 {
			continue
		}
		if most != nil && (most.B > count || most.B == count && most.A < job.ID) {
			continue
		}
		most = new(rt.Tuple2[string, int]{A: job.ID, B: count})
	}
	return most
}

func jobsPlan(jobs []WorkJob) (JobPlan, error) {
	order, err := jobsOrdered(jobs)
	if err != nil {
		return JobPlan{}, err
	}
	tail := jobsRemaining(jobs, order)
	var open []WorkJob
	for _, i := range order {
		if jobOpen(jobs[i]) {
			open = append(open, rt.Clone(jobs[i]))
		}
	}
	clashes := jobClashes(open)
	cursor := jobLongest(open, tail)
	minutes := jobTail(tail, cursor)
	var chain []string
	for !(cursor == "") {
		chain = append(chain, cursor)
		tValue, ok := tail.Get(cursor)
		if !ok {
			break
		}
		cursor = tValue.Next
	}
	most := jobMostConnected(open, clashes)
	return JobPlan{
		Groups:              jobGroups(open, clashes),
		LongestChain:        chain,
		LongestChainMinutes: minutes,
		Clashes:             clashes,
		MostConnected:       most,
	}, nil
}

func jobUnmet(job WorkJob, jobs []WorkJob) []string {
	var out []string
	for _, need := range job.Needs {
		landed := false
		for _, other := range jobs {
			if other.ID == need && other.State == jobLanded {
				landed = true
			}
		}
		if !landed {
			out = append(out, need)
		}
	}
	return out
}

// Whether nothing on the board can move any more: every job has landed, is set aside, or waits for one
// that is set aside.
func jobsSettled(jobs []WorkJob) bool {
	var dead []string
	for _, job := range jobs {
		if job.State == jobParked {
			dead = append(dead, job.ID)
		}
	}
	grew := true
	for grew {
		grew = false
		for _, job2 := range jobs {
			if job2.State != jobReady || ciIn(dead, job2.ID) {
				continue
			}
			for _, need := range job2.Needs {
				if ciIn(dead, need) {
					dead = append(dead, job2.ID)
					grew = true
					break
				}
			}
		}
	}
	for _, job2 := range jobs {
		if job2.State != jobLanded && !ciIn(dead, job2.ID) {
			return false
		}
	}
	return true
}

// Why a ready job cannot start now, or `None` when it can.
func jobHeldBack(job WorkJob, jobs []WorkJob) *string {
	unmet := jobUnmet(job, jobs)
	if !(len(unmet) == 0) {
		return new("needs " + strings.Join(unmet, ", "))
	}
	// Returned work already changed its files and is nearly done, so waiting could only make it older.
	if job.Fix {
		return nil
	}
	for _, other := range jobs {
		if other.ID == job.ID || !jobOccupies(other) {
			continue
		}
		files := jobSharedFiles(job, other)
		if !(len(files) == 0) {
			return new("changes the same files as " + other.ID + ": " + strings.Join(files, ", "))
		}
	}
	if job.PassedOver >= jobMaxPasses {
		return nil
	}
	for _, other2 := range jobs {
		if other2.ID != job.ID && other2.State == jobReady && other2.PassedOver >= jobMaxPasses && len(jobUnmet(other2, jobs)) == 0 && !(len(jobSharedFiles(job, other2)) == 0) {
			return new("lets " + other2.ID + " go first, which has waited " + strconv.Itoa(other2.PassedOver) + " times")
		}
	}
	return nil
}

// True when starting `job` before the jobs it clashes with finishes everything sooner.
func jobBetterFirst(job WorkJob, rivals []WorkJob, tail rt.Map[string, JobTail]) bool {
	if len(rivals) == 0 {
		return true
	}
	rivalTail := 0
	rivalMinutes := 0
	for _, rival := range rivals {
		rivalTail = max(rivalTail, jobTail(tail, rival.ID))
		rivalMinutes = max(rivalMinutes, rival.Minutes)
	}
	own := jobTail(tail, job.ID)
	return max(own, job.Minutes+rivalTail) < max(rivalTail, rivalMinutes+own)
}

func jobRivals(job WorkJob, free []WorkJob) []WorkJob {
	var rivals []WorkJob
	for _, other := range free {
		if other.ID != job.ID && !(len(jobSharedFiles(job, other)) == 0) {
			rivals = append(rivals, rt.Clone(other))
		}
	}
	return rivals
}

func jobRank(job WorkJob, rivals []WorkJob, tail rt.Map[string, JobTail], total int) []int {
	var started int
	if job.Fix {
		started = 2
	} else if job.State == jobWorking {
		started = 1
	} else {
		started = 0
	}
	var waited int
	if job.PassedOver >= jobMaxPasses {
		waited = 1
	} else {
		waited = 0
	}
	var first int
	if jobBetterFirst(job, rivals, tail) {
		first = 1
	} else {
		first = 0
	}
	return []int{started, waited, first, total - len(rivals), jobTail(tail, job.ID)}
}

func jobOutranks(rank []int, id string, best []int, pick string) bool {
	if pick == "" {
		return true
	}
	for i := range len(rank) {
		if rank[i] != best[i] {
			return rank[i] > best[i]
		}
	}
	return id < pick
}

// The job a free worker should take: work sent back first, then work another worker left behind,
// then the job that keeps the most other workers busy.
func jobsNext(jobs []WorkJob, now, stallAfter int64) (*string, error) {
	v, err := jobsOrdered(jobs)
	if err != nil {
		return nil, err
	}
	tail := jobsRemaining(jobs, v)
	var free []WorkJob
	for _, job := range jobs {
		if job.State == jobReady && jobHeldBack(job, jobs) == nil {
			free = append(free, rt.Clone(job))
		}
	}
	choices := rt.Clone(free)
	for _, job2 := range jobs {
		if jobStalled(job2, now, stallAfter) {
			choices = append(choices, rt.Clone(job2))
		}
	}
	var best []int
	pick := ""
	for _, job3 := range choices {
		rank := jobRank(job3, jobRivals(job3, free), tail, len(jobs))
		if jobOutranks(rank, job3.ID, best, pick) {
			best = rank
			pick = job3.ID
		}
	}
	if pick == "" {
		return nil, nil
	}
	return new(pick), nil
}

// Records which waiting jobs were passed over because `started` changes the same files.
func jobsCountPassedOver(jobs *[]WorkJob, started string) {
	found := jobIndex(*jobs, started)
	if found == nil {
		return
	}
	at := *found
	snapshotValue := rt.Clone(*jobs)
	for i := range len(*jobs) {
		if (*jobs)[i].State == jobReady && i != at && len(jobUnmet(snapshotValue[i], snapshotValue)) == 0 && !(len(jobSharedFiles(snapshotValue[i], snapshotValue[at])) == 0) {
			(*jobs)[i].PassedOver++
		}
	}
}

func jobNew(id, title string, minutes int, needs, files []string) WorkJob {
	return WorkJob{
		ID:         id,
		Title:      title,
		Needs:      slices.Clone(needs),
		Files:      slices.Clone(files),
		Touched:    []string{},
		Minutes:    minutes,
		State:      jobReady,
		Fix:        false,
		Owner:      "",
		Note:       "",
		Worktree:   "",
		Progress:   0,
		PassedOver: 0,
	}
}

func jobCovers(a, b string) bool {
	return !(len(jobSharedFiles(jobNew("a", "", 1, []string{}, []string{a}), jobNew("b", "", 1, []string{}, []string{b}))) == 0)
}
