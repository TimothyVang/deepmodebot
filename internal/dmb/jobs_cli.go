package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

const jobsUsage string = `Usage: dmb board <command> [--root DIR] [--json]
  show                                     every job, what it waits for and what holds up the most
  add ID --title TEXT [--details TEXT] [--files A,B] [--needs X,Y] [--minutes N]
  claim --owner NAME                       take the best free job, in a worktree of its own
  beat ID --owner NAME                     still working, such as during a long test
  built ID --owner NAME                    finished and committed
  back ID --why TEXT                       a check failed; the job goes to the front
  landed ID                                merged
  park ID --why TEXT | unpark ID           set a job aside, or bring it back`

type JobArgs struct {
	Words []string
	Flags rt.Map[string, string]
	JSON  bool
}

func jobArgs(args, known []string) (JobArgs, error) {
	out := JobArgs{Words: []string{}, Flags: rt.Map[string, string]{}, JSON: false}
	i := 0
	for i < len(args) {
		arg := args[i]
		i++
		flag, ok := strings.CutPrefix(arg, "--")
		if !ok {
			out.Words = append(out.Words, arg)
			continue
		}
		if flag == "json" {
			out.JSON = true
			continue
		}
		if flag != "root" && !ciIn(known, flag) {
			return JobArgs{}, UsageError{Message: "unknown option --" + flag}
		}
		value, ok2 := rt.At(args, i)
		if !ok2 {
			value = "--"
		}
		if strings.HasPrefix(value, "--") {
			return JobArgs{}, UsageError{Message: "--" + flag + " needs a value"}
		}
		out.Flags.Insert(flag, value)
		i++
	}
	return out, nil
}

func jobFlag(args JobArgs, name string) (string, error) {
	v, ok := args.Flags.Get(name)
	if !ok {
		return "", DbError{Message: "--" + name + " is required"}
	}
	return v, nil
}

func jobListFlag(args JobArgs, name string) []string {
	var out []string
	v, _ := args.Flags.Get(name)
	for _, part := range rt.Split(v, ",") {
		item := rt.Replace(rt.Trim(part), "\\", "/")
		if !(item == "") {
			out = append(out, item)
		}
	}
	return out
}

func jobWord(args JobArgs) (string, error) {
	if len(args.Words) != 1 {
		return "", DbError{Message: "name exactly one job"}
	}
	return args.Words[0], nil
}

func jobFromArgs(args JobArgs) (WorkJob, error) {
	v, ok := args.Flags.Get("minutes")
	if !ok {
		v = "30"
	}
	minutes, err := rt.ParseCount(v)
	if err != nil {
		return WorkJob{}, DbError{Message: "--minutes must be a whole number"}
	}
	v2, err := jobWord(args)
	if err != nil {
		return WorkJob{}, err
	}
	v3, err := jobFlag(args, "title")
	if err != nil {
		return WorkJob{}, err
	}
	job := jobNew(v2, v3, minutes, jobListFlag(args, "needs"), jobListFlag(args, "files"))
	v4, _ := args.Flags.Get("details")
	job.Details = v4
	return job, nil
}

func jobsNow(h *Host) int64 {
	return h.Clock.Wall().Ns / 1000000000
}

func jobStatus(job WorkJob, jobs []WorkJob, now int64) (int, string) {
	silent := max(0, now-job.Progress) / 60
	if job.State == jobWorking {
		if jobStalled(job, now, jobStallAfter) {
			return 0, "STALLED, " + job.Owner + " silent for " + strconv.FormatInt(silent, 10) + " min"
		}
		return 1, job.Owner + " at work, last change " + strconv.FormatInt(silent, 10) + " min ago"
	}
	if job.State == jobBuiltValue {
		return 2, "finished, waiting to land"
	}
	if job.State == jobParked {
		return 5, "set aside: " + job.Note
	}
	if job.State == jobLanded {
		return 6, "landed"
	}
	if found := jobHeldBack(job, jobs); found != nil {
		return 4, "waits: " + *found
	}
	if job.Fix {
		return 3, "free to take, sent back: " + job.Note
	}
	return 3, "free to take"
}

func jobsRender(jobs []WorkJob, now int64) (string, error) {
	plan, err := jobsPlan(jobs)
	if err != nil {
		return "", err
	}
	var rows []string
	for _, job := range jobs {
		rank, status := jobStatus(job, jobs, now)
		rows = append(rows, strconv.Itoa(rank)+outcomeJudgePad(job.ID, 20, false)+" "+outcomeJudgePad(job.Title, 40, false)+" "+status+"\n")
	}
	rt.Sort(rows)
	var out []string
	for _, row := range rows {
		out = append(out, row[1:len(row)])
	}
	if plan.MostConnected != nil && plan.MostConnected.B > 1 {
		out = append(out, "\nHolds up the most: "+plan.MostConnected.A+" clashes with "+strconv.Itoa(plan.MostConnected.B)+" jobs. Split it or land the others first.\n")
	}
	if len(plan.LongestChain) > 1 {
		out = append(out, "Longest chain: "+strings.Join(plan.LongestChain, " > ")+" ("+strconv.Itoa(plan.LongestChainMinutes)+" min)\n")
	}
	return strings.Join(out, ""), nil
}

func jobsJSON(jobs []WorkJob) (string, error) {
	plan, err := jobsPlan(jobs)
	if err != nil {
		return "", err
	}
	var most string
	if plan.MostConnected != nil {
		most = "[" + jsonx.Encode(plan.MostConnected.A) + "," + strconv.Itoa(plan.MostConnected.B) + "]"
	} else {
		most = "null"
	}
	shown := "{\"groups\":" + jsonx.Encode(plan.Groups) + ",\"longest_chain\":" + jsonx.Encode(plan.LongestChain) + ",\"longest_chain_minutes\":" + strconv.Itoa(plan.LongestChainMinutes) + ",\"clashes\":" + jsonx.Encode(plan.Clashes) + ",\"most_connected\":" + most + "}"
	return prettyJSON("{\"jobs\":" + jsonx.Encode(jobs) + ",\"plan\":" + shown + "}"), nil
}

func jobsShow(h *Host, board WorkBoard, asJSON bool) error {
	if err := jobsRefresh(h, board); err != nil {
		return err
	}
	jobs, err := jobsRead(board.DB)
	if err != nil {
		return err
	}
	if asJSON {
		v, err := jobsJSON(jobs)
		if err != nil {
			return err
		}
		rulesPrint(h, v)
		return nil
	}
	if len(jobs) == 0 {
		rulesPrint(h, "The board is empty. Add a job with: dmb board add ID --title TEXT --files A,B")
		return nil
	}
	v2, err := jobsRender(jobs, jobsNow(h))
	if err != nil {
		return err
	}
	_ = h.Stdio.Write([]byte(v2))
	return nil
}

func jobsClaimCLI(h *Host, board WorkBoard, args JobArgs) (byte, error) {
	v, err := jobFlag(args, "owner")
	if err != nil {
		return 0, err
	}
	v2, err := jobsClaim(h, board, v, jobsNow(h), jobStallAfter)
	if err != nil {
		return 0, err
	}
	if v2 == nil {
		if args.JSON {
			rulesPrint(h, "null")
		} else {
			v3, err := jobsRead(board.DB)
			if err != nil {
				return 0, err
			}
			v4, err := jobsRender(v3, jobsNow(h))
			if err != nil {
				return 0, err
			}
			_ = h.Stdio.Write([]byte("Nothing is free to take now.\n\n" + v4))
		}
		return 3, nil
	}
	if args.JSON {
		rulesPrint(h, prettyJSON(jsonx.Encode(*v2)))
		return 0, nil
	}
	rulesPrint(h, v2.ID+": "+v2.Title+"\nWork only in "+v2.Worktree)
	if !(v2.Details == "") {
		rulesPrint(h, v2.Details)
	}
	if !(v2.Note == "") {
		rulesPrint(h, "Sent back: "+v2.Note)
	}
	return 0, nil
}

func jobsExecute(h *Host, command string, args JobArgs) (byte, error) {
	v, ok := args.Flags.Get("root")
	if !ok {
		v = "."
	}
	board, err := jobsOpen(h, v)
	if err != nil {
		return 0, err
	}
	defer func() {
		SqliteClose(board.DB)
	}()
	if command == "show" {
		if err := jobsShow(h, board, args.JSON); err != nil {
			return 0, err
		}
		return 0, nil
	}
	if command == "claim" {
		v2, err := jobsClaimCLI(h, board, args)
		if err != nil {
			return 0, err
		}
		return v2, nil
	}
	if command == "built" {
		v3, err := jobWord(args)
		if err != nil {
			return 0, err
		}
		v4, err := jobFlag(args, "owner")
		if err != nil {
			return 0, err
		}
		if err := jobsFinish(h, board, v3, v4); err != nil {
			return 0, err
		}
		return 0, nil
	}
	var edit JobEdit
	switch command {
	case "add":
		v5, err := jobFromArgs(args)
		if err != nil {
			return 0, err
		}
		edit = JobEditAdd{Job: v5}
	case "beat":
		v6, err := jobWord(args)
		if err != nil {
			return 0, err
		}
		v7, err := jobFlag(args, "owner")
		if err != nil {
			return 0, err
		}
		edit = JobEditBeat{ID: v6, Owner: v7, Now: jobsNow(h)}
	case "back":
		v8, err := jobWord(args)
		if err != nil {
			return 0, err
		}
		v9, err := jobFlag(args, "why")
		if err != nil {
			return 0, err
		}
		edit = JobEditSendBack{ID: v8, Why: v9}
	case "park":
		v10, err := jobWord(args)
		if err != nil {
			return 0, err
		}
		v11, err := jobFlag(args, "why")
		if err != nil {
			return 0, err
		}
		edit = JobEditPark{ID: v10, Why: v11}
	case "unpark":
		v12, err := jobWord(args)
		if err != nil {
			return 0, err
		}
		edit = JobEditUnpark{ID: v12}
	default:
		v13, err := jobWord(args)
		if err != nil {
			return 0, err
		}
		edit = JobEditLanded{ID: v13, Head: "", TrunkCommit: ""}
	}
	if _, err := jobsChange(board.DB, edit); err != nil {
		return 0, err
	}
	return 0, nil
}

func jobsCLI(h *Host, args []string) byte {
	command, ok := rt.At(args, 0)
	if !ok {
		command = "show"
	}
	if ciIn([]string{"--help", "-h", "help"}, command) {
		rulesPrint(h, jobsUsage)
		return 0
	}
	var known []string
	switch command {
	case "show", "landed", "unpark":
		known = []string{}
	case "add":
		known = []string{"title", "details", "files", "needs", "minutes"}
	case "claim", "beat", "built":
		known = []string{"owner"}
	case "back", "park":
		known = []string{"why"}
	default:
		h.Stdio.Eprintln("board: unknown command " + command + "\n" + jobsUsage)
		return 2
	}
	var v []string
	if len(args) == 0 {
		v = args
	} else {
		v = slices.Clone(args[1:len(args)])
	}
	parsed, err := jobArgs(v, known)
	if err != nil {
		failure := err.(UsageError)
		h.Stdio.Eprintln("board: " + failure.Message + "\n" + jobsUsage)
		return 2
	}
	v2, err := jobsExecute(h, command, parsed)
	if err != nil {
		switch failure := err.(type) {
		case DbError:
			h.Stdio.Eprintln("board: " + failure.Message)
			v2 = 1
		}
	}
	return v2
}
