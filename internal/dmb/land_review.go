package dmb

import (
	"encoding/hex"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

const landReviewSeconds int = 1200

// A usage limit does not end within seconds, and every try may cost tokens.
const landReviewRestMs int = 900000

// A longer change goes to a file, which the reviewer reads in pieces.
const landLongestInline int = 200000

const landNoReview string = "no model can review now, the next try comes later"

// The last review of a job. `change` is of the change itself, so that merging the trunk into a job
// asks for no new review.
type LandLastReview struct {
	Change   string `json:"change"`
	Passed   bool   `json:"passed"`
	Findings string `json:"findings"`
}

// The model that answered, and what it found. Empty findings accept the change.
type LandAnswer struct {
	Model    string
	Findings string
}

type LandReader interface {
	Read(job WorkJob, folder, task string) (LandAnswer, error)
}

// What the reviewer decided: `None` when it gave no verdict, and nothing found when it accepts.
func landVerdict(answer string) *string {
	lines := rt.Lines(rt.Trim(answer))
	if len(lines) == 0 {
		return nil
	}
	last := rt.Replace(rt.Replace(lines[len(lines)-1], "*", ""), "`", "")
	findings := rt.Trim(strings.Join(slices.Clone(lines[0:(len(lines)-1)]), "\n"))
	subject := rt.Trim(last)
	switch subject {
	case "VERDICT: PASS":
		return new("")
	case "VERDICT: CHANGES":
		if findings == "" {
			return nil
		}
		return new(findings)
	default:
		return nil
	}
}

func landAsksChanges(findings string) string {
	return "the review asks for changes. Fix each finding. If one is wrong, say why in a commit message, with git commit --allow-empty if nothing else changes: the next review reads it.\n\n" + findings
}

func landReviewFolder(h *Host, root string) (string, error) {
	dir, err := scratchDir(h, root)
	if err != nil {
		switch failure := err.(type) {
		case sys.IoError:
			return "", DbError{Message: "cannot review it: " + gateMapError(failure.Kind)}
		case DbError:
			return "", DbError{Message: "cannot review it: " + failure.Message}
		default:
			panic("unreachable")
		}
	}
	folder := nativeJoin(dir, "reviews")
	if err := h.Fs.MakeDirAll(folder); err != nil {
		failure := err.(sys.IoError)
		return "", DbError{Message: "cannot review it: " + gateMapError(failure.Kind)}
	}
	return folder, nil
}

// Reviews what the job changes on the trunk. The same change is never reviewed twice. A failure means
// that nobody could review it now.
func landReview(h *Host, root string, job WorkJob, head, trunk string) (LandDecision, error) {
	diff, err := landGit(h, root, []string{"diff", "--no-ext-diff", trunk + "..." + head, "--", ".", ":(exclude).deepmodebot/sim/shards"})
	if err != nil {
		return LandDecision{}, err
	}
	messages, err := landGit(h, root, []string{"log", "--reverse", "--no-merges", "--format=%B", trunk + ".." + head})
	if err != nil {
		return LandDecision{}, err
	}
	folder, err := landReviewFolder(h, root)
	if err != nil {
		return LandDecision{}, err
	}
	record := nativeJoin(folder, job.ID+".json")
	v, err := h.Fs.ReadText(record)
	if err != nil {
		v = "{}"
	}
	last, err := jsonx.Decode[LandLastReview](v)
	if err != nil {
		last = LandLastReview{}
	}
	change := hex.EncodeToString(rt.SHA256([]byte(messages + "\x00" + diff)))
	if last.Change == change {
		var v2 string
		if last.Passed {
			v2 = ""
		} else {
			v2 = landAsksChanges(last.Findings)
		}
		return LandDecision{News: "", Refusal: v2}, nil
	}
	task := "Job " + job.ID + ": " + job.Title + "\n" + job.Details + "\n\nIts commit messages:\n" + messages + "\n"
	if !(last.Findings == "") {
		task += ("\nAn earlier review asked for the changes below. Check that each one is fixed or that a commit message shows why it is wrong. Add a new finding only if it is serious.\n" + last.Findings + "\n")
	}
	if len(diff) > landLongestInline {
		file := nativeJoin(folder, job.ID+".diff")
		if err := h.Fs.WriteAtomic(file, []byte(diff)); err != nil {
			failure := err.(sys.IoError)
			return LandDecision{}, DbError{Message: "cannot review it: " + gateMapError(failure.Kind)}
		}
		task += ("\nThe change is long. Read all of it in " + file + "\n")
	} else {
		task += ("\nThe change:\n" + diff + "\n")
	}
	answer, err := h.LandReader.Read(job, folder, task)
	if err != nil {
		return LandDecision{}, err
	}
	passed := answer.Findings == ""
	kept := LandLastReview{Change: change, Passed: passed, Findings: answer.Findings}
	if err := h.Fs.WriteAtomic(record, []byte(jsonx.Encode(kept))); err != nil {
		failure := err.(sys.IoError)
		return LandDecision{}, DbError{Message: "cannot keep the review: " + gateMapError(failure.Kind)}
	}
	var found string
	if passed {
		found = "nothing to change."
	} else {
		found = answer.Findings
	}
	var v3 string
	if passed {
		v3 = ""
	} else {
		v3 = landAsksChanges(answer.Findings)
	}
	return LandDecision{News: "Review of " + head + " by " + answer.Model + ": " + found, Refusal: v3}, nil
}

// Marks when no model could answer, so that a waiting queue does not ask again at once.
func landRestFile(folder string) string {
	return nativeJoin(folder, "resting")
}

func landResting(h *Host, folder string) bool {
	v, _ := h.Fs.ReadText(landRestFile(folder))
	since, err := rt.ParseCount(v)
	if err != nil {
		return false
	}
	now := loadNowMs(h)
	return now >= since && now-since < landReviewRestMs
}

// The answer of the first model that gives a verdict.
func landAskModels(h *Host, root string, models []Worker, job WorkJob, folder, task string) (LandAnswer, error) {
	if landResting(h, folder) {
		return LandAnswer{}, DbError{Message: landNoReview}
	}
	for _, model := range models {
		subject := rt.Try(landAnswerOf(h, root, model, job, folder, task))
		if subject.Err == nil {
			if found := landVerdict(subject.Value); found != nil {
				return LandAnswer{Model: model.Name, Findings: *found}, nil
			}
			h.Stdio.Eprintln("land: " + model.Name + " gave no verdict on " + job.ID)
		} else {
			errValue := subject.Err.(DbError)
			h.Stdio.Eprintln("land: " + model.Name + " cannot review " + job.ID + ": " + errValue.Message)
		}
	}
	_ = h.Fs.WriteAtomic(landRestFile(folder), []byte(strconv.Itoa(loadNowMs(h))))
	return LandAnswer{}, DbError{Message: landNoReview}
}

func landAnswerOf(h *Host, root string, model Worker, job WorkJob, folder, task string) (string, error) {
	v, err := landAnswerOrIo(h, root, model, job, folder, task)
	if err != nil {
		switch failure := err.(type) {
		case sys.IoError:
			return "", DbError{Message: gateMapError(failure.Kind)}
		case DbError:
			return "", DbError{Message: failure.Message}
		default:
			panic("unreachable")
		}
	}
	return v, nil
}

func landAnswerOrIo(h *Host, root string, model Worker, job WorkJob, folder, task string) (string, error) {
	sessions := nativeJoin(folder, job.ID+".sessions")
	_ = h.Fs.RemoveTree(sessions)
	command, err := workerCommand(h, model, true, folder, sessions)
	if err != nil {
		return "", err
	}
	answer := nativeJoin(folder, job.ID+".txt")
	errorsValue := nativeJoin(folder, job.ID+".log")
	var place string
	if jobsFolder(h, job.Worktree) {
		place = job.Worktree
	} else {
		place = root
	}
	lock, err := h.Fs.Open(nativeJoin(folder, "reviewer.lock"), sys.OpenReadWriteCreateNoFollow)
	if err != nil {
		return "", err
	}
	defer func() {
		_ = h.Fs.Close(lock)
	}()
	status, err := landReadBy(h, lock, boardShell(h, place, command), task, answer, errorsValue)
	if err != nil {
		return "", err
	}
	v := workMeter()
	spent := workUsed(h, &v, sessions)
	h.Stdio.Eprintln("land: " + model.Name + " read " + job.ID + " with " + strconv.Itoa(spent.Tokens/1000) + " thousand tokens in " + strconv.Itoa(spent.Steps) + " steps")
	var good bool
	if status.Exited() {
		good = status.Number == 0
	} else {
		good = false
	}
	v2, err := h.Fs.Read(answer)
	if err != nil {
		return "", err
	}
	said := rt.Lossy(v2)
	if good {
		return said, nil
	}
	v3, err := h.Fs.Read(errorsValue)
	if err != nil {
		return "", err
	}
	log := rt.Lossy(v3)
	v5 := workExitText(status)
	var v4 string
	if rt.Trim(log) == "" {
		v4 = answer
	} else {
		v4 = errorsValue
	}
	return "", DbError{Message: v5 + " " + workLastLine(h, v4)}
}

func landReadBy(h *Host, lock *sys.File, cmd sys.Command, task string, answer, errorsValue string) (sys.Exit, error) {
	opts := sys.SpawnOptions{
		Stdin:        sys.StdinPipe,
		Stdout:       sys.ToFile(answer),
		Stderr:       sys.ToFile(errorsValue),
		OwnGroup:     true,
		ResetSigpipe: true,
		Detached:     false,
	}
	held, err := leasedSpawn(h, lock, cmd, opts)
	if err != nil {
		return sys.Exit{}, err
	}
	defer func() {
		leasedAbort(h, held)
	}()
	_ = held.Child.WriteAll([]byte(task))
	held.Child.CloseStdin()
	started := h.Clock.Now()
	for {
		v, err := held.Child.TryWait()
		if err != nil {
			return sys.Exit{}, err
		}
		if v != nil {
			return *v, nil
		}
		if h.Clock.Now() > started+landReviewSeconds*1000000000 {
			return sys.Exit{}, DbError{Message: "it took too long"}
		}
		h.Clock.Sleep(time.Duration(250) * time.Millisecond)
	}
}
