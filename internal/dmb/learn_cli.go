package dmb

import (
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

var learnCommands []string = []string{"on", "off", "status", "cases", "case", "run", "worker", "undo", "allow"}

const learnUsage string = `  on [--repo DIR]   Learn from your chats after every prompt. DIR is your Deepmode checkout
  off               Stop learning. Lessons stay as they are
  off <number>      Turn one lesson off now
  undo              Turn the newest lesson off
  allow <number>    Put a lesson in use that waits for your yes, or that is off
  status            What was read, found and put in use, and whether struggles came back
  cases             Every struggle found, with its state
  case <number>     One struggle with your words and its lessons
  run               Read and review now, until nothing is left or the daily limit is reached`

func learnTakeNotes(h *Host, db int) (int, error) {
	taken := 0
	for _, entry := range learnFolder(h, learnFile(h, "inbox")) {
		if !strings.HasSuffix(entry.Name, ".json") {
			continue
		}
		path := learnFile(h, "inbox/"+entry.Name)
		v, _ := h.Fs.ReadText(path)
		if result := rt.Try(jsonx.Decode[LearnNote](v)); result.Err == nil {
			for _, id := range result.Value.Shown {
				if err := executeBound(db, "INSERT INTO shown(lesson_id,session,at) VALUES(?1,?2,?3)", []Param{ParamInteger{id}, ParamText{result.Value.Session}, ParamText{result.Value.At}}); err != nil {
					return 0, err
				}
			}
			if result.Value.Wrong {
				last, err := learnCount(db, "SELECT COALESCE(max(lesson_id),0) FROM shown WHERE session=?1 AND at=(SELECT max(at) FROM shown WHERE session=?1)", []Param{ParamText{result.Value.Session}})
				if err != nil {
					return 0, err
				}
				if last > 0 {
					if _, err := learnDrop(h, db, last, "the user said it is wrong"); err != nil {
						return 0, err
					}
				}
			}
		}
		_ = h.Fs.Remove(path)
		taken++
	}
	return taken, nil
}

// One step of work. Reading comes first, so a lesson is judged only after the newest chats had their say.
func learnStep(h *Host, db int, config LearnConfig) (bool, error) {
	v, err := learnFind(h, db, config)
	if err != nil {
		return false, err
	}
	if v {
		return true, nil
	}
	v2, err := learnWord(h, db, config)
	if err != nil {
		return false, err
	}
	if v2 {
		return true, nil
	}
	v3, err := learnReword(h, db, config)
	if err != nil {
		return false, err
	}
	if v3 {
		return true, nil
	}
	v4, err := learnChallenge(h, db, config)
	if err != nil {
		return false, err
	}
	if v4 {
		return true, nil
	}
	v5, err := learnReplay(h, db, config)
	if err != nil {
		return false, err
	}
	return v5, nil
}

func learnTell(h *Host, db int, since string) error {
	var lines []string
	v, err := learnRows(db, "SELECT id,text FROM lessons WHERE state='live' AND live_at>=?1 ORDER BY id", []Param{ParamText{since}}, 2)
	if err != nil {
		return err
	}
	for _, row := range v {
		lines = append(lines, row[0]+": "+row[1])
	}
	waiting, err := learnCount(db, "SELECT count(*) FROM lessons WHERE state='asks' AND live_at>=?1", []Param{ParamText{since}})
	if err != nil {
		return err
	}
	if len(lines) == 0 && waiting == 0 {
		return nil
	}
	if waiting > 0 {
		lines = append(lines, strconv.FormatInt(waiting, 10)+" waiting for your yes: dmb lessons status")
	}
	watchToast(h, "Deepmode learned "+strconv.Itoa(len(lines))+" lesson(s). Undo: dmb lessons undo", strings.Join(lines, "\n"))
	return nil
}

func learnLock(h *Host) **sys.File {
	if err := h.Fs.MakeDirAll(learnDir(h)); err != nil {
		return nil
	}
	fd, err := h.Fs.Open(learnFile(h, "worker.lock"), sys.OpenReadWriteCreateNoFollow)
	if err != nil {
		return nil
	}
	subject := rt.TryUnit(h.Fs.Lock(fd, sys.TryLockExclusive))
	if subject.Err == nil {
		return new(fd)
	}
	_ = h.Fs.Close(fd)
	return nil
}

type LearnSpent struct {
	Steps int
	More  bool
}

// The background worker stops before its next step once learning is off. A run the user typed goes on.
func learnMayWork(h *Host, asked bool) bool {
	return asked || learnConfig(h).On
}

// Works until nothing is left or the daily limit is near. One replay takes three calls, so a step starts only when three are left.
func learnSpend(h *Host, db int, config LearnConfig, loud bool) (LearnSpent, error) {
	steps := 0
	for {
		if !(learnMayWork(h, loud) && config.DailyCalls > 2) {
			break
		}
		v, err := learnCallsLeft(h, db, config.DailyCalls-2)
		if err != nil {
			return LearnSpent{}, err
		}
		if !v {
			break
		}
		v2, err := learnStep(h, db, config)
		if err != nil {
			return LearnSpent{}, err
		}
		if !v2 {
			return LearnSpent{Steps: steps, More: false}, nil
		}
		steps++
		if _, err := learnApply(h, db); err != nil {
			return LearnSpent{}, err
		}
		if loud {
			v3, err := learnLineStatus(db)
			if err != nil {
				return LearnSpent{}, err
			}
			h.Stdio.Eprintln(v3)
		}
	}
	return LearnSpent{Steps: steps, More: true}, nil
}

func learnDeliver(h *Host, db int, config LearnConfig, loud bool) error {
	sent, err := learnPublish(h, db, config)
	if err != nil {
		return err
	}
	if strings.HasPrefix(sent, "http") {
		watchToast(h, "Deepmode offered its lessons to the repository", sent)
	}
	landed, err := learnLand(h, db, config)
	if err != nil {
		switch failure := err.(type) {
		case DbError:
			landed = "not merged: " + failure.Message
		}
	}
	if strings.HasPrefix(landed, "merged") {
		watchToast(h, "Deepmode added its lessons to the repository", landed)
	}
	if loud && !(landed == "") {
		h.Stdio.Eprintln(landed)
	}
	return nil
}

func learnWork(h *Host, loud bool) error {
	db, err := learnOpen(h)
	if err != nil {
		return err
	}
	defer func() {
		SqliteClose(db)
	}()
	since := learnNow(h)
	steps := 0
	for {
		config := learnConfig(h)
		notes, err := learnTakeNotes(h, db)
		if err != nil {
			return err
		}
		added, err := learnSync(h, db)
		if err != nil {
			return err
		}
		if loud && added > 0 {
			h.Stdio.Eprintln("read " + strconv.Itoa(added) + " new prompts")
		}
		spent, err := learnSpend(h, db, config, loud)
		if err != nil {
			return err
		}
		steps += spent.Steps
		on := learnConfig(h).On
		if on {
			retired, err := learnRetire(h, db)
			if err != nil {
				return err
			}
			if !(len(retired) == 0) {
				watchToast(h, "Deepmode turned off "+strconv.Itoa(len(retired))+" lesson(s) that did not help. See: dmb lessons status", strings.Join(retired, "\n"))
			}
			if !spent.More {
				if err := learnDeliver(h, db, config, loud); err != nil {
					return err
				}
			}
		}
		if notes == 0 || !on {
			break
		}
		h.Clock.Sleep(time.Duration(20000) * time.Millisecond)
	}
	if steps > 0 {
		if err := learnTell(h, db, since); err != nil {
			return err
		}
	}
	return nil
}

func learnLineStatus(db int) (string, error) {
	left, err := learnCount(db, "SELECT count(*) FROM turns WHERE state='new' AND session IN (SELECT session FROM turns WHERE deep=1)", []Param{})
	if err != nil {
		return "", err
	}
	cases, err := learnCount(db, "SELECT count(*) FROM cases", []Param{})
	if err != nil {
		return "", err
	}
	live, err := learnCount(db, "SELECT count(*) FROM lessons WHERE state='live'", []Param{})
	if err != nil {
		return "", err
	}
	return strconv.FormatInt(left, 10) + " prompts left to review, " + strconv.FormatInt(cases, 10) + " struggles, " + strconv.FormatInt(live, 10) + " lessons in use", nil
}

func learnStatus(h *Host, db int, config LearnConfig) (string, error) {
	var v string
	if config.On {
		v = "on"
	} else {
		v = "off"
	}
	v2, err := learnLineStatus(db)
	if err != nil {
		return "", err
	}
	var out strings.Builder
	out.WriteString("Learning is " + v + ". " + v2 + ".\n")
	v3, err := learnCount(db, "SELECT count(*) FROM runs WHERE at>?1", []Param{ParamText{learnAgo(h, 24)}})
	if err != nil {
		return "", err
	}
	out.WriteString("Model calls in the last day: " + strconv.FormatInt(v3, 10) + " of " + strconv.Itoa(config.DailyCalls) + ".\n")
	fault, err := learnText(db, "SELECT model||': '||note FROM runs WHERE ok=0 AND id=(SELECT max(id) FROM runs)", []Param{})
	if err != nil {
		return "", err
	}
	if !(fault == "") {
		out.WriteString("Last call failed. " + fault + "\n")
	}
	v4, err := h.Fs.ReadText(learnFile(h, "sent.json"))
	if err != nil {
		v4 = "{}"
	}
	sent, err := jsonx.Decode[LearnSent](v4)
	if err != nil {
		sent = LearnSent{}
	}
	if !(sent.Note == "") {
		out.WriteString("Deepmode repository: " + sent.Note + "\n")
	}
	v5, err := learnRows(db, "SELECT state,count(*) FROM cases GROUP BY state ORDER BY state", []Param{}, 2)
	if err != nil {
		return "", err
	}
	for _, row := range v5 {
		out.WriteString("Struggles " + row[0] + ": " + row[1] + "\n")
	}
	for _, item := range []rt.Tuple2[string, string]{rt.Tuple2[string, string]{A: "live", B: "\nIn use in every omp chat, and in Claude Code and Codex when a prompt fits:\n"}, rt.Tuple2[string, string]{A: "hint", B: "\nShown only with fitting prompts:\n"}, rt.Tuple2[string, string]{A: "asks", B: "\nWaiting for your yes (dmb lessons allow <number>):\n"}} {
		rows, err := learnRows(db, "SELECT id,text,(SELECT count(*) FROM shown WHERE lesson_id=l.id) FROM lessons l WHERE state=?1 ORDER BY id", []Param{ParamText{item.A}}, 3)
		if err != nil {
			return "", err
		}
		if len(rows) == 0 {
			continue
		}
		out.WriteString(item.B)
		for _, row2 := range rows {
			out.WriteString(row2[0] + ". " + row2[1] + "\n")
			if item.A == "asks" {
				continue
			}
			v6, _ := rt.ParseInt(row2[0], int64(math.MaxInt64))
			use, err := learnUse(db, v6)
			if err != nil {
				return "", err
			}
			out.WriteString("   before: in " + strconv.FormatInt(use.Before, 10) + " of " + strconv.FormatInt(use.BeforeAll, 10) + " chats; since: in " + strconv.FormatInt(use.Since, 10) + " of " + strconv.FormatInt(use.SinceAll, 10) + "; shown " + row2[2] + " times\n")
			if use.Since > 0 {
				var v7 string
				if use.Since == 1 {
					v7 = "test"
				} else {
					v7 = "code change"
				}
				out.WriteString("   Came back after it was written down. It needs a " + v7 + ", not more words.\n")
			}
		}
	}
	retired, err := learnRows(db, "SELECT id,text,reason FROM lessons WHERE state='off' AND reason LIKE '"+learnRetired+"%' ORDER BY id", []Param{}, 3)
	if err != nil {
		return "", err
	}
	if !(len(retired) == 0) {
		out.WriteString("\nTurned off by Deepmode (dmb lessons allow <number> brings one back for good):\n")
	}
	for _, row2 := range retired {
		out.WriteString(row2[0] + ". " + row2[1] + "\n   " + row2[2] + "\n")
	}
	return out.String(), nil
}

func learnCases(db int) (string, error) {
	var out strings.Builder
	v, err := learnRows(db, "SELECT c.id,c.state,c.title,count(DISTINCT t.session),substr(min(t.at),1,10),substr(max(t.at),1,10) FROM cases c JOIN evidence e ON e.case_id=c.id AND e.kind='struggle'\n        JOIN turns t ON t.id=e.turn_id GROUP BY c.id ORDER BY count(DISTINCT t.session) DESC,c.id", []Param{}, 6)
	if err != nil {
		return "", err
	}
	for _, row := range v {
		out.WriteString(row[0] + ". [" + row[1] + "] " + row[2] + ": " + row[3] + " chats, " + row[4] + " to " + row[5] + "\n")
	}
	return out.String(), nil
}

func learnCase(db int, id int64) (string, error) {
	rows, err := learnRows(db, "SELECT title,state,struggle,cause,solution FROM cases WHERE id=?1", []Param{ParamInteger{id}}, 5)
	if err != nil {
		return "", err
	}
	if len(rows) == 0 {
		return "", DbError{Message: "there is no struggle " + strconv.FormatInt(id, 10) + "; see dmb lessons cases"}
	}
	v2 := rows[0][0]
	v3 := rows[0][1]
	v4 := rows[0][2]
	v5 := rows[0][3]
	var v string
	if rows[0][4] == "" {
		v = "none found"
	} else {
		v = rows[0][4]
	}
	var out strings.Builder
	out.WriteString(v2 + " [" + v3 + "]\n" + v4 + "\nCause: " + v5 + "\nSolution: " + v + "\n\n")
	v6, err := learnRows(db, "SELECT substr(t.at,1,16),e.kind,e.quote,substr(t.session,1,8) FROM evidence e JOIN turns t ON t.id=e.turn_id WHERE e.case_id=?1 ORDER BY t.at", []Param{ParamInteger{id}}, 4)
	if err != nil {
		return "", err
	}
	for _, row := range v6 {
		out.WriteString(row[0] + " " + row[3] + " " + row[1] + ": \"" + row[2] + "\"\n")
	}
	v7, err := learnRows(db, "SELECT id,state,text,replay,reason FROM lessons WHERE case_id=?1 ORDER BY id", []Param{ParamInteger{id}}, 5)
	if err != nil {
		return "", err
	}
	for _, row2 := range v7 {
		v9 := row2[0]
		v10 := row2[1]
		var v8 string
		if row2[3] == "" {
			v8 = ""
		} else {
			v8 = ", replay " + row2[3]
		}
		out.WriteString("\nLesson " + v9 + " [" + v10 + v8 + "]: " + row2[2] + "\n  " + row2[4] + "\n")
	}
	return out.String(), nil
}

func learnTurnOn(h *Host, args []string) (string, error) {
	config := learnConfig(h)
	for i := range len(args) {
		if args[i] == "--repo" {
			v, ok := rt.At(args, i+1)
			if !ok {
				return "", DbError{Message: "--repo needs a folder"}
			}
			config.Repo = wsAbsolute(h, v)
		}
	}
	config.On = true
	if err := learnWrite(h, "config.json", jsonx.Encode(config)); err != nil {
		return "", err
	}
	db, err := learnOpen(h)
	if err != nil {
		return "", err
	}
	defer func() {
		SqliteClose(db)
	}()
	if _, err := learnApply(h, db); err != nil {
		return "", err
	}
	if !learnWorking(h) {
		learnStartWorker(h)
	}
	return "Learning is on. It reads your chats in the background after every prompt.\n", nil
}

func learnNumber(args []string) (int64, error) {
	v, _ := rt.At(args, 1)
	v2, err := rt.ParseInt(v, int64(math.MaxInt64))
	if err != nil {
		return 0, DbError{Message: "give the number of the lesson; see dmb lessons status"}
	}
	return v2, nil
}

func learnCommand(h *Host, args []string) (string, error) {
	command := args[0]
	if command == "on" {
		v, err := learnTurnOn(h, args)
		if err != nil {
			return "", err
		}
		return v, nil
	}
	if command == "off" && len(args) == 1 {
		config := learnConfig(h)
		config.On = false
		if err := learnWrite(h, "config.json", jsonx.Encode(config)); err != nil {
			return "", err
		}
		return "Learning is off. Lessons stay as they are.\n", nil
	}
	if command == "worker" || command == "run" {
		var out string
		leave, err := func() (leave bool, err error) {
			found := learnLock(h)
			if found == nil {
				if command == "run" {
					out = "A background run is already working.\n"
					return true, nil
				}
				out = ""
				return true, nil
			}
			defer func() {
				_ = h.Fs.Close(*found)
			}()
			if err := learnWork(h, command == "run"); err != nil {
				return false, err
			}
			if command == "worker" {
				out = ""
				return true, nil
			}
			command = "status"
			return false, nil
		}()
		if err != nil {
			return "", err
		}
		if leave {
			return out, nil
		}
	}
	db, err := learnOpen(h)
	if err != nil {
		return "", err
	}
	defer func() {
		SqliteClose(db)
	}()
	switch command {
	case "status":
		v, err := learnStatus(h, db, learnConfig(h))
		if err != nil {
			return "", err
		}
		return v, nil
	case "cases":
		v2, err := learnCases(db)
		if err != nil {
			return "", err
		}
		return v2, nil
	case "case":
		v3, err := learnNumber(args)
		if err != nil {
			return "", err
		}
		v4, err := learnCase(db, v3)
		if err != nil {
			return "", err
		}
		return v4, nil
	case "allow":
		v5, err := learnNumber(args)
		if err != nil {
			return "", err
		}
		v6, err := learnAllow(h, db, v5)
		if err != nil {
			return "", err
		}
		if v6 {
			return "Lesson " + args[1] + " is in use.\n", nil
		}
		return "", DbError{Message: "lesson " + args[1] + " is not waiting or off"}
	case "undo":
		id, err := learnCount(db, "SELECT id FROM lessons WHERE state='live' ORDER BY live_at DESC,id DESC LIMIT 1", []Param{})
		if err != nil {
			return "", err
		}
		ok := id == 0
		if !ok {
			v7, err := learnDrop(h, db, id, "undone by the user")
			if err != nil {
				return "", err
			}
			ok = !v7
		}
		if ok {
			return "", DbError{Message: "no lesson is in use"}
		}
		return "Lesson " + strconv.FormatInt(id, 10) + " is off.\n", nil
	default:
		v7, err := learnNumber(args)
		if err != nil {
			return "", err
		}
		v8, err := learnDrop(h, db, v7, "turned off by the user")
		if err != nil {
			return "", err
		}
		if v8 {
			return "Lesson " + args[1] + " is off.\n", nil
		}
		return "", DbError{Message: "lesson " + args[1] + " is not in use"}
	}
}

func learnCLI(h *Host, args []string) (byte, error) {
	text, err := learnCommand(h, args)
	if err != nil {
		failure := err.(DbError)
		h.Stdio.Eprintln("lessons: " + failure.Message)
		return 1, nil
	}
	if err := h.Stdio.Write([]byte(text)); err != nil {
		return 0, err
	}
	return 0, nil
}
