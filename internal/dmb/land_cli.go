package dmb

import (
	"strconv"
	"strings"
	"time"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

const landLookEveryMs int64 = 30000

const landUsage string = `Usage: dmb land [OPTIONS]

Opens a pull request for every finished job of the work board, tests the ready ones together, merges
those that pass, and sends the others back to the board with the reason. Undoes a merge that breaks
the trunk. Asks no one.

  --watch                 Keep going until every job has landed or is set aside
  --check COMMAND         What must pass before a merge (default: dmb gate ci run --cached)
  --rest COMMAND          What to run instead of --check for a job that is alone and holds the newest
                          trunk. The checks of its pull request already ran on the same files, so
                          name only what they leave out. Without it everything is checked again
  --reviewer LOGIN[=ASK]  Wait for this account's review of the exact commit. ASK is a comment that
                          asks it to look again after a push. May be given more than once.
  --review-model MODEL    Let this model, PROVIDER/MODEL, review each change through omp, and send the
                          job back with what it finds. Needs no outside account. Given more than
                          once, the next model takes over when one cannot answer
  --no-review             Merge on passing checks alone. One of these three must be given
  --root DIR              Any folder of the repository (default: .)
  --json                  Print each pass as one line of JSON`

type LandOptions struct {
	Root      string
	Watch     bool
	JSON      bool
	Check     *string
	Rest      *string
	Reviewers []LandReviewer
	Models    []Worker
	NoReview  bool
}

func landReviewer(given string) (LandReviewer, error) {
	split, ok := rt.Find(given, "=")
	if !ok {
		split = len(given)
	}
	if split == 0 {
		return LandReviewer{}, UsageError{Message: "--reviewer needs a login"}
	}
	var ask *string
	if split == len(given) {
		ask = nil
	} else {
		ask = new(given[split+1 : len(given)])
	}
	return LandReviewer{Login: given[:split], Ask: ask}, nil
}

func landOptions(args []string) (LandOptions, error) {
	options := LandOptions{
		Root:      ".",
		Watch:     false,
		JSON:      false,
		Check:     nil,
		Rest:      nil,
		Reviewers: []LandReviewer{},
		Models:    []Worker{},
		NoReview:  false,
	}
	known := []string{"--root", "--check", "--rest", "--review-model", "--reviewer"}
	at := 0
	for at < len(args) {
		flag := args[at]
		at++
		switch flag {
		case "--watch":
			options.Watch = true
			continue
		case "--json":
			options.JSON = true
			continue
		case "--no-review":
			options.NoReview = true
			continue
		default:
		}
		if !ciIn(known, flag) {
			return LandOptions{}, UsageError{Message: "unexpected argument " + flag}
		}
		if at >= len(args) || strings.HasPrefix(args[at], "--") {
			return LandOptions{}, UsageError{Message: flag + " needs a value"}
		}
		value := args[at]
		at++
		switch flag {
		case "--root":
			options.Root = value
		case "--check":
			options.Check = new(value)
		case "--rest":
			options.Rest = new(value)
		case "--review-model":
			v, err := workerModel(value)
			if err != nil {
				return LandOptions{}, err
			}
			options.Models = append(options.Models, v)
		default:
			v2, err := landReviewer(value)
			if err != nil {
				return LandOptions{}, err
			}
			options.Reviewers = append(options.Reviewers, v2)
		}
	}
	if (len(options.Reviewers) == 0 && len(options.Models) == 0) != options.NoReview {
		return LandOptions{}, UsageError{Message: "say who reviews with --reviewer or --review-model, or that nobody does with --no-review"}
	}
	return options, nil
}

func landCheckCommand(h *Host, custom *string, dir string) (sys.Command, error) {
	if custom != nil {
		return boardShell(h, dir, *custom), nil
	}
	if !fileExists(h, nativeJoin(dir, ".deepmodebot/ci.yml")) {
		return sys.Command{}, DbError{Message: "the project has no .deepmodebot/ci.yml, so name its checks with --check"}
	}
	v, err := h.Process.SelfPath()
	if err != nil {
		return sys.Command{}, DbError{Message: "cannot find this program"}
	}
	cmd := sys.NewCommand(v)
	cmd.Args = []string{"gate", "ci", "run", "--cached", "--root", "."}
	cmd.Cwd = dir
	return cmd, nil
}

// What went wrong, or `None` when the check passed.
func landRunCheck(h *Host, custom *string, dir string) *string {
	cmd, err := landCheckCommand(h, custom, dir)
	if err != nil {
		failure := err.(DbError)
		return new(failure.Message)
	}
	machine := h.Tasks.Width()
	held, err := loadTake(h, loadDirectory(h), machine, "landing", max(1, machine/4), "merge queue")
	if err != nil {
		failure := err.(sys.IoError)
		return new(gateMapError(failure.Kind))
	}
	defer func() {
		loadRelease(h, held)
	}()
	cmd.Env = new(loadEnv(h, loadLimits(h, held, false)))
	if _, err := h.Process.Run(cmd); err != nil {
		switch failure := err.(type) {
		case sys.Nonzero:
			return new(failure.Output.Stdout + failure.Output.Stderr)
		case sys.IoError:
			return new("cannot start the checks: " + gateMapError(failure.Kind))
		default:
			panic("unreachable")
		}
	}
	return nil
}

func landFirstLine(text string) string {
	v, _ := rt.At(rt.Lines(text), 0)
	return v
}

func landTell(h *Host, report LandReport, asJSON bool) {
	if asJSON {
		rulesPrint(h, jsonx.Encode(report))
		return
	}
	for _, id := range report.Landed {
		rulesPrint(h, id+": landed")
	}
	for _, id2 := range report.Undone {
		rulesPrint(h, id2+": undone, because it broke the trunk")
	}
	for _, pair := range report.SentBack {
		rulesPrint(h, pair[0]+": sent back, "+landFirstLine(pair[1]))
	}
	for _, pair2 := range report.Waiting {
		rulesPrint(h, pair2[0]+": waits, "+landFirstLine(pair2[1]))
	}
	if report.TrunkBroken != nil {
		rulesPrint(h, "The trunk fails its own checks. Its repair is now a job on the board.\n"+*report.TrunkBroken)
	}
}

type LandOnGitHub struct {
	h   *Host
	hub LandGitHub
}

func (l LandOnGitHub) Pull(job WorkJob, branch string, head, trunk string) (LandPull, error) {
	h := l.h
	v, err := landHubPull(h, l.hub, job, branch, head, trunk)
	if err != nil {
		return LandPull{}, err
	}
	return v, nil
}

func (l LandOnGitHub) Merge(pull LandPull, trunk string) (string, error) {
	h := l.h
	if err := landLookAgain(h, l.hub, pull, trunk); err != nil {
		return "", err
	}
	v, err := landMergeNow(h, l.hub, pull.Number, pull.Head)
	if err != nil {
		return "", err
	}
	return v, nil
}

func (l LandOnGitHub) Comment(pull LandPull, text string) error {
	h := l.h
	if _, err := landGh(h, l.hub.Root, []string{"pr", "comment", strconv.Itoa(pull.Number), "--body", firstChars(text, landLongestText)}); err != nil {
		return err
	}
	return nil
}

func (l LandOnGitHub) Undo(branch, title string, why, trunk string) error {
	h := l.h
	if err := landHubUndo(h, l.hub, branch, title, why, trunk); err != nil {
		return err
	}
	return nil
}

type LandByCommand struct {
	h       *Host
	options LandOptions
	hub     LandGitHub
}

func (l LandByCommand) Check(dir string) *string {
	h := l.h
	return landRunCheck(h, l.options.Check, dir)
}

func (l LandByCommand) TrustsHost() bool {
	return l.options.Rest != nil
}

func (l LandByCommand) Rest(dir string) *string {
	h := l.h
	return landRunCheck(h, l.options.Rest, dir)
}

func (l LandByCommand) Review(job WorkJob, head, trunk string) (LandDecision, error) {
	h := l.h
	if len(l.options.Models) == 0 {
		return LandDecision{News: "", Refusal: ""}, nil
	}
	v, err := landReview(h, l.hub.Root, job, head, trunk)
	if err != nil {
		return LandDecision{}, err
	}
	return v, nil
}

type LandByModels struct {
	h       *Host
	options LandOptions
	hub     LandGitHub
}

func (l LandByModels) Read(job WorkJob, folder, task string) (LandAnswer, error) {
	h := l.h
	v, err := landAskModels(h, l.hub.Root, l.options.Models, job, folder, task)
	if err != nil {
		return LandAnswer{}, err
	}
	return v, nil
}

func landUntilDone(h *Host, options LandOptions, board WorkBoard) (byte, error) {
	last := ""
	for {
		report, err := landPass(h, board)
		if err != nil {
			return 0, err
		}
		text := jsonx.Encode(report)
		if text != last {
			landTell(h, report, options.JSON)
		}
		if !options.Watch {
			if report.TrunkBroken != nil {
				return 1, nil
			}
			return 0, nil
		}
		v, err := jobsRead(board.DB)
		if err != nil {
			return 0, err
		}
		if jobsSettled(v) {
			return 0, nil
		}
		last = text
		h.Clock.Sleep(time.Duration(landLookEveryMs) * time.Millisecond)
	}
}

func landRun(h *Host, options LandOptions) (byte, error) {
	board, err := jobsOpen(h, options.Root)
	if err != nil {
		return 0, err
	}
	defer func() {
		SqliteClose(board.DB)
	}()
	if _, err := landCheckCommand(h, options.Check, board.Root); err != nil {
		return 0, err
	}
	hub, err := landGithub(h, board.Root, options.Reviewers)
	if err != nil {
		return 0, err
	}
	lock, err := landLock(h, board.Root)
	if err != nil {
		return 0, err
	}
	defer func() {
		landUnlock(h, lock)
	}()
	v, err := landReviewFolder(h, board.Root)
	if err != nil {
		return 0, err
	}
	_ = h.Fs.Remove(landRestFile(v))
	{
		h := h.Clone()
		h.LandHost = LandOnGitHub{h: h, hub: hub}
		h.LandReader = LandByModels{h: h, options: options, hub: hub}
		h.LandJudge = LandByCommand{h: h, options: options, hub: hub}
		v2, err := landUntilDone(h, options, board)
		if err != nil {
			return 0, err
		}
		return v2, nil
	}
}

func landCLI(h *Host, args []string) byte {
	for _, arg := range args {
		if arg == "--help" || arg == "-h" {
			rulesPrint(h, landUsage)
			return 0
		}
	}
	options, err := landOptions(args)
	if err != nil {
		failure := err.(UsageError)
		h.Stdio.Eprintln("land: " + failure.Message + "\n" + landUsage)
		return 2
	}
	v, err := landRun(h, options)
	if err != nil {
		switch failure := err.(type) {
		case DbError:
			h.Stdio.Eprintln("land: " + failure.Message)
			v = 1
		}
	}
	return v
}
