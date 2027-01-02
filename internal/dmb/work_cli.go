package dmb

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

const workUsage string = `Usage: dmb work (--model PROVIDER/MODEL | --agent COMMAND)... [OPTIONS]

Keeps workers busy with the jobs of the work board until every job has landed or is set aside. Each
worker takes the best free job, starts the agent in the job's own worktree, and hands the committed
result to the merge queue (dmb land --watch). A job that comes back is done again. Asks no one.

  --model MODEL    Works with omp and this model, for example anthropic/claude-sonnet-5-5. Starts it
                   without skills and other extras, which makes every step several times smaller
  --agent COMMAND  Starts any other AI worker. It gets the job on its standard input, for example
                   "claude -p" or "codex exec -"
                   Give several, cheapest first: the next one takes over when a job failed, or when
                   the one before it cannot work, as at a usage limit
  --tokens N       Most tokens one try with --model may use, in thousands (default: 3000)
  --workers N      How many work at once (default: 3)
  --tries N        How often a worker may end without a result before the job is set aside (default: 8).
                   A job that comes back from the merge queue (review comments, conflict, failed check)
                   is progress and does not count; after 25 times back it is set aside as well. An agent
                   that cannot work, as at a usage limit, also does not count: the next one goes on
                   from what is in the worktree
  --minutes N      How long one try may take (default: 90)
  --root DIR       Any folder of the repository (default: .)

Each try is logged in .scratch/work/. A try with --model also says how many tokens it used.`

const workSecond int = 1000000000

const workLookEvery int = 10000000000

const workCountEvery int = 5000000000

const workBeatEvery int = 60000000000

const workFirstPause int = 30000000000

const workLongestPause int = 900000000000

type WorkOptions struct {
	Root    string
	Agents  []Worker
	Tokens  int
	Workers int
	Tries   int
	Minutes int
}

// An agent that could not work, and when.
type WorkRest struct {
	Agent int
	Since int
}

// A worker between two agents: it looks for a job again at `wake`.
type WorkHand struct {
	Owner  string
	Pause  int
	Wake   int
	Rested []WorkRest
	Busy   bool
	Done   bool
}

// One try of one agent. Its process is at the same place in the list of processes.
type WorkTry struct {
	Hand     int
	Agent    int
	Job      WorkJob
	Log      string
	Sessions string
	Started  int
	Counted  int
	Beaten   int
	Meter    WorkMeter
}

type WorkPlace struct {
	Board    WorkBoard
	Logs     string
	TooShort int
}

func workNumber(flag, text string, most int) (int, error) {
	number, _ := rt.ParseCount(text)
	if number < 1 || number > most {
		return 0, UsageError{Message: flag + " needs a number from 1 to " + strconv.Itoa(most)}
	}
	return number, nil
}

func workOptions(args []string) (WorkOptions, error) {
	options := WorkOptions{Root: ".", Agents: []Worker{}, Tokens: 3000000, Workers: 3, Tries: 8, Minutes: 90}
	known := []string{"--root", "--agent", "--model", "--tokens", "--workers", "--tries", "--minutes"}
	at := 0
	for at < len(args) {
		flag := args[at]
		if !ciIn(known, flag) {
			return WorkOptions{}, UsageError{Message: "unexpected argument " + flag}
		}
		if at+1 >= len(args) || strings.HasPrefix(args[at+1], "--") {
			return WorkOptions{}, UsageError{Message: flag + " needs a value"}
		}
		value := args[at+1]
		switch flag {
		case "--root":
			options.Root = value
		case "--tokens":
			v, err := workNumber(flag, value, 1000000)
			if err != nil {
				return WorkOptions{}, err
			}
			options.Tokens = v * 1000
		case "--workers":
			v2, err := workNumber(flag, value, 1000)
			if err != nil {
				return WorkOptions{}, err
			}
			options.Workers = v2
		case "--tries":
			v3, err := workNumber(flag, value, 1000)
			if err != nil {
				return WorkOptions{}, err
			}
			options.Tries = v3
		case "--minutes":
			v4, err := workNumber(flag, value, 1000)
			if err != nil {
				return WorkOptions{}, err
			}
			options.Minutes = v4
		default:
			v5, err := workerGiven(flag, value)
			if err != nil {
				return WorkOptions{}, err
			}
			options.Agents = append(options.Agents, v5)
		}
		at += 2
	}
	if len(options.Agents) == 0 {
		return WorkOptions{}, UsageError{Message: "say who works with --model or --agent"}
	}
	return options, nil
}

// Whether the end of the log says that a usage limit stopped the agent.
func workLimitReached(h *Host, log string) bool {
	bytesValue, err := h.Fs.Read(log)
	if err != nil {
		return false
	}
	var from int
	if len(bytesValue) > 2000 {
		from = len(bytesValue) - 2000
	} else {
		from = 0
	}
	text := rt.Lower(rt.Lossy(slices.Clone(bytesValue[from:len(bytesValue)])))
	for _, word := range []string{"usage_limit_reached", "usage limit", "rate limit", "quota", "at capacity"} {
		if strings.Contains(text, word) {
			return true
		}
	}
	return false
}

// The last thing a worker said, which is its reason when it gave up.
func workLastLine(h *Host, log string) string {
	bytesValue, err := h.Fs.Read(log)
	if err != nil {
		return "it said nothing"
	}
	last := ""
	for _, line := range rt.Split(rt.Lossy(bytesValue), "\n") {
		if !(rt.Trim(line) == "") {
			last = rt.Trim(line)
		}
	}
	if last == "" {
		return "it said nothing"
	}
	return firstChars(last, 500)
}

func workFailed(why string, counts bool) *WorkFailure {
	return new(WorkFailure{Why: why, Counts: counts})
}

// Starts an agent in the job's worktree, with the job on its standard input.
func workStart(h *Host, lock *sys.File, command, brief string, folder, log string) (LeasedChild, error) {
	if err := h.Fs.WriteAtomic(log, []byte("")); err != nil {
		return LeasedChild{}, err
	}
	opts := sys.SpawnOptions{
		Stdin:        sys.StdinPipe,
		Stdout:       sys.ToFile(log, true),
		Stderr:       sys.ToFile(log, true),
		OwnGroup:     true,
		ResetSigpipe: true,
		Detached:     false,
	}
	child, err := leasedSpawn(h, lock, boardShell(h, folder, command), opts)
	if err != nil {
		return LeasedChild{}, err
	}
	_ = child.Child.WriteAll([]byte(brief))
	child.Child.CloseStdin()
	return child, nil
}

// Why a running agent has to be stopped, if it has to. Tells the board every minute that it is alive.
func workOverLimit(h *Host, options WorkOptions, board WorkBoard, owner string, attempt *WorkTry) *WorkFailure {
	now := h.Clock.Now()
	if now > attempt.Started+options.Minutes*60*workSecond {
		return workFailed("it took longer than "+strconv.Itoa(options.Minutes)+" minutes", true)
	}
	if now > attempt.Counted+workCountEvery {
		attempt.Counted = now
		tokens := workUsed(h, &attempt.Meter, attempt.Sessions).Tokens
		if tokens > options.Tokens {
			return workFailed("it used "+strconv.Itoa(tokens/1000)+" thousand tokens, and "+strconv.Itoa(options.Tokens/1000)+" are allowed", true)
		}
	}
	if now > attempt.Beaten+workBeatEvery {
		attempt.Beaten = now
		if _, err := jobsChange(board.DB, JobEditBeat{ID: attempt.Job.ID, Owner: owner, Now: jobsNow(h)}); err != nil {
			failure := err.(DbError)
			return workFailed(failure.Message, true)
		}
	}
	return nil
}

func workExitText(status sys.Exit) string {
	if status.Exited() {
		if sys.Target() == sys.Windows {
			return worldWindowsStatus(uint32(status.Number))
		}
		return "exit status: " + strconv.Itoa(int(status.Number))
	}
	if status.Signaled() {
		return "signal: " + strconv.Itoa(int(status.Number))
	}
	return "unknown exit status"
}

// What came of an agent that ended by itself.
func workEnded(h *Host, place WorkPlace, name string, attempt *WorkTry, status sys.Exit) *WorkFailure {
	used := workUsed(h, &attempt.Meter, attempt.Sessions)
	if used.Steps > 0 {
		rulesPrint(h, attempt.Job.ID+": "+name+" used "+strconv.Itoa(used.Tokens/1000)+" thousand tokens in "+strconv.Itoa(used.Steps)+" steps")
	}
	var good bool
	if status.Exited() {
		good = status.Number == 0
	} else {
		good = false
	}
	last := workLastLine(h, attempt.Log)
	if !good {
		short := h.Clock.Now() < attempt.Started+place.TooShort*workSecond
		return workFailed("the agent failed ("+workExitText(status)+"): "+last, !short && !workLimitReached(h, attempt.Log))
	}
	clean := rt.Trim(rt.Or(jobsGit(h, attempt.Job.Worktree, []string{"status", "--porcelain"}), "")) == ""
	if clean && workHasCommits(h, place.Board.Root, attempt.Job) {
		return nil
	}
	var what string
	if clean {
		what = "ended without a commit"
	} else {
		what = "left uncommitted changes, which are still in the worktree"
	}
	return workFailed("the agent "+what+". Its last words: "+last, true)
}

// Says what became of a job and when the worker looks again. Trouble only makes it pause, longer each time.
func workNext(h *Host, hand *WorkHand, agents, agent int, result rt.Result[WorkStep, error]) {
	now := h.Clock.Now()
	owner := hand.Owner
	hand.Busy = false
	hand.Wake = now
	if result.Err != nil {
		failure := result.Err.(DbError)
		rulesPrint(h, owner+" pauses, "+failure.Message)
	} else {
		switch step := result.Value.(type) {
		case WorkStepFinished:
			hand.Done = true
			return
		case WorkStepIdle:
			hand.Wake = now + workLookEvery
			return
		case WorkStepStart:
			return
		case WorkStepBuilt:
			rulesPrint(h, step.ID+": finished by "+owner+", waits to land")
			hand.Pause = workFirstPause
			return
		case WorkStepGaveBack:
			rulesPrint(h, step.ID+": not done by "+owner+", will be tried again: "+step.Why)
			hand.Pause = workFirstPause
			return
		case WorkStepSetAside:
			rulesPrint(h, step.ID+": set aside, "+step.Why)
			hand.Pause = workFirstPause
			return
		case WorkStepNoAgent:
			rulesPrint(h, step.ID+": "+owner+" pauses, "+step.Why)
			if len(hand.Rested)+1 < agents {
				hand.Rested = append(hand.Rested, WorkRest{Agent: agent, Since: now})
				return
			}
		default:
			panic("unexpected work step")
		}
	}
	hand.Rested = []WorkRest{}
	hand.Wake = now + hand.Pause
	hand.Pause = min(workLongestPause, hand.Pause*2)
}

func workResting(hand *WorkHand, now int) []int {
	var rested []WorkRest
	var resting []int
	for _, rest := range hand.Rested {
		if now < rest.Since+workLongestPause {
			rested = append(rested, rest)
			resting = append(resting, rest.Agent)
		}
	}
	hand.Rested = rested
	return resting
}

// Gives a free worker its next job and starts the agent on it.
func workGive(h *Host, options WorkOptions, place WorkPlace, lock *sys.File, n int, hand *WorkHand, tries *[]WorkTry, kids *[]LeasedChild) {
	now := h.Clock.Now()
	if hand.Busy || hand.Done || hand.Wake > now {
		return
	}
	count := len(options.Agents)
	resting := workResting(hand, now)
	owner := hand.Owner
	taken := rt.Try(workTake(h, place.Board, owner))
	if taken.Err != nil {
		workNext(h, hand, count, 0, taken)
		return
	}
	start, ok := taken.Value.(WorkStepStart)
	if !ok {
		workNext(h, hand, count, 0, taken)
		return
	}
	agent := workerChoose(count, start.Job.Failed, resting)
	stem := nativeJoin(place.Logs, start.Job.ID+"-"+strconv.FormatInt(jobsNow(h), 10))
	begun := rt.Try(func() (LeasedChild, error) {
		command, err := workerCommand(h, options.Agents[agent], false, place.Logs, stem+".sessions")
		if err != nil {
			return LeasedChild{}, err
		}
		v, err := workStart(h, lock, command, workBrief(start.Job), start.Job.Worktree, stem+".log")
		if err != nil {
			return LeasedChild{}, err
		}
		return v, nil
	}())
	if begun.Err == nil {
		start2 := h.Clock.Now()
		*kids = append(*kids, begun.Value)
		*tries = append(*tries, WorkTry{
			Hand:     n,
			Agent:    agent,
			Job:      rt.Clone(start.Job),
			Log:      stem + ".log",
			Sessions: stem + ".sessions",
			Started:  start2,
			Counted:  start2,
			Beaten:   start2,
			Meter:    workMeter(),
		})
		hand.Busy = true
	} else {
		errValue := begun.Err.(sys.IoError)
		why := workFailed("cannot run the agent: "+gateMapError(errValue.Kind), false)
		workNext(h, hand, count, agent, rt.Try(workSettle(h, place.Board, owner, start.Job, why, options.Tries)))
	}
}

// How an agent's run ended; both are empty while it still works.
func workPoll(h *Host, options WorkOptions, place WorkPlace, owner string, attempt *WorkTry, kid *LeasedChild) (*sys.Exit, *WorkFailure) {
	subject := rt.Try(kid.Child.TryWait())
	if subject.Err == nil && subject.Value != nil {
		return new(sys.Exit(*subject.Value)), nil
	}
	if subject.Err == nil && subject.Value == nil {
		return nil, workOverLimit(h, options, place.Board, owner, attempt)
	}
	errValue := subject.Err.(sys.IoError)
	return nil, workFailed("cannot watch the agent: "+gateMapError(errValue.Kind), false)
}

func workAnyOpen(hands []WorkHand) bool {
	for _, hand := range hands {
		if !hand.Done {
			return true
		}
	}
	return false
}

// Works until nothing is left that any worker could take.
func workAll(h *Host, options WorkOptions, place WorkPlace, lock *sys.File) {
	var hands []WorkHand
	for n := range options.Workers {
		hands = append(hands, WorkHand{Owner: "worker-" + strconv.Itoa(n+1), Pause: workFirstPause, Wake: 0, Rested: []WorkRest{}, Busy: false, Done: false})
	}
	var tries []WorkTry
	var kids []LeasedChild
	count := len(options.Agents)
	for {
		for n := range len(hands) {
			workGive(h, options, place, lock, n, &hands[n], &tries, &kids)
		}
		at := 0
		for at < len(tries) {
			owner := hands[tries[at].Hand].Owner
			status, ended := workPoll(h, options, place, owner, &tries[at], &kids[at])
			if status == nil && ended == nil {
				at++
				continue
			}
			// This also ends what the agent left running.
			v, v2 := rt.RemoveAt(&kids, at)
			subject := rt.TryOK(v, v2, rt.NotFound{})
			if subject.Err == nil {
				leasedAbort(h, subject.Value)
			}
			attempt, ok := rt.RemoveAt(&tries, at)
			if !ok {
				break
			}
			if status != nil {
				ended = workEnded(h, place, options.Agents[attempt.Agent].Name, &attempt, *status)
			}
			workNext(h, &hands[attempt.Hand], count, attempt.Agent, rt.Try(workSettle(h, place.Board, owner, attempt.Job, ended, options.Tries)))
		}
		if !workAnyOpen(hands) {
			break
		}
		h.Clock.Sleep(time.Duration(250) * time.Millisecond)
	}
	rt.Each(kids, func(held LeasedChild) { leasedAbort(h, held) })
}

func workReport(jobs []WorkJob) (byte, string) {
	var open []string
	for _, job := range jobs {
		if job.State == jobLanded {
			continue
		}
		var v string
		if job.State == jobParked {
			v = job.Note
		} else {
			v = "waits for " + strings.Join(job.Needs, ", ")
		}
		open = append(open, "  "+job.ID+": "+v)
	}
	if len(open) == 0 {
		return 0, "Every job has landed."
	}
	return 1, "Not landed:\n" + strings.Join(open, "\n")
}

func workRun(h *Host, options WorkOptions) (byte, error) {
	board, err := jobsOpen(h, options.Root)
	if err != nil {
		return 0, err
	}
	defer func() {
		SqliteClose(board.DB)
	}()
	scratch, err := scratchDir(h, board.Root)
	if err != nil {
		return 0, err
	}
	only, err := h.Fs.Open(nativeJoin(scratch, "work.lock"), sys.OpenReadWriteCreateNoFollow)
	if err != nil {
		return 0, err
	}
	defer func() {
		_ = h.Fs.Close(only)
	}()
	if rt.TryUnit(h.Fs.Lock(only, sys.TryLockExclusive)).Err != nil {
		return 0, UsageError{Message: "workers already run for this repository"}
	}
	logs := nativeJoin(scratch, "work")
	if err := h.Fs.MakeDirAll(logs); err != nil {
		return 0, err
	}
	loadBindChildren()
	tooShort, err := rt.ParseCount(rt.Or(h.Env.Var("DMB_WORK_TOO_SHORT_SECS"), ""))
	if err != nil {
		tooShort = 300
	}
	workAll(h, options, WorkPlace{Board: board, Logs: logs, TooShort: tooShort}, only)
	v, err := jobsRead(board.DB)
	if err != nil {
		return 0, err
	}
	code, text := workReport(v)
	rulesPrint(h, text)
	return code, nil
}

func workCLI(h *Host, args []string) byte {
	for _, arg := range args {
		if arg == "--help" || arg == "-h" {
			rulesPrint(h, workUsage)
			return 0
		}
	}
	options, err := workOptions(args)
	if err != nil {
		failure := err.(UsageError)
		h.Stdio.Eprintln("work: " + failure.Message + "\n" + workUsage)
		return 2
	}
	v, err := workRun(h, options)
	if err != nil {
		switch failure := err.(type) {
		case UsageError:
			h.Stdio.Eprintln("work: " + failure.Message)
			v = 2
		case DbError:
			h.Stdio.Eprintln("work: " + failure.Message)
			v = 2
		case sys.IoError:
			h.Stdio.Eprintln("work: " + gateMapError(failure.Kind))
			v = 2
		}
	}
	return v
}

func workRefuses(args []string) string {
	if _, err := workOptions(args); err != nil {
		failure := err.(UsageError)
		return failure.Message
	}
	return ""
}
