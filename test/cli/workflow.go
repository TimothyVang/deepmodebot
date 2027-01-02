package main

import (
	"encoding/hex"
	"strconv"
	"strings"
	"time"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func proofWorker(h *Host, args []string) byte {
	if len(args) != 2 {
		return 2
	}
	id := args[1]
	if id == "slow" {
		h.Clock.Sleep(time.Duration(8000) * time.Millisecond)
		return 2
	}
	text, err := h.Fs.ReadText("README.md")
	if err != nil {
		return 1
	}
	if !strings.Contains(text, "fixture") {
		return 1
	}
	if id == "pipes" {
		out := strings.Repeat("o", 32768)
		errValue := strings.Repeat("e", 32768)
		for range 40 {
			if err := h.Stdio.Write([]byte(out)); err != nil {
				return 3
			}
			if err := h.Stdio.WriteErr([]byte(errValue)); err != nil {
				return 3
			}
		}
		if err := h.Stdio.Write([]byte("out-end")); err != nil {
			return 3
		}
		if err := h.Stdio.WriteErr([]byte("err-end")); err != nil {
			return 3
		}
		return 0
	}
	if id != "first" && id != "second" {
		return 2
	}
	if err := h.Fs.WriteText(".scratch/"+id, "started"); err != nil {
		return 1
	}
	var peer string
	if id == "first" {
		peer = "second"
	} else {
		peer = "first"
	}
	deadline := h.Clock.Now() + 6000000000
	for {
		v, _ := h.Fs.Exists(".scratch/" + peer)
		if v {
			break
		}
		if h.Clock.Now() > deadline {
			return 2
		}
		h.Clock.Sleep(time.Duration(25) * time.Millisecond)
	}
	return 0
}

type Flow struct {
	Local GitFixture
	Exe   string
}

func flowRun(h *Host, f Flow, args []string, status byte) (jsonx.Value, error) {
	v, err := boardRun(h, f.Local, f.Exe, extended(args, []string{"--json"}), status)
	if err != nil {
		return jsonx.Value{}, err
	}
	v2, err := parse(v.Out)
	if err != nil {
		return jsonx.Value{}, err
	}
	return v2, nil
}

func flowInit(h *Host, f Flow, name string, commandsValue []string) error {
	args := []string{"spec", "init", "--slug", name, "--session", "local", "--title", "Read tracked files"}
	for i := range len(commandsValue) {
		args = append(args, "--spec")
		args = append(args, "S"+strconv.Itoa(i+1)+"|Read file "+strconv.Itoa(i)+"|cmd:"+commandsValue[i])
	}
	doc, err := flowRun(h, f, args, 0)
	if err != nil {
		return err
	}
	v, err := field(doc, "lock_ok")
	if err != nil {
		return err
	}
	if err := require(rt.Equal(v.AsBool(), new(true)), "spec lock failed"); err != nil {
		return err
	}
	v2, err := field(doc, "total")
	if err != nil {
		return err
	}
	if err := require(rt.Equal(v2.AsInt(), new(len(commandsValue))), "wrong number of specs"); err != nil {
		return err
	}
	return nil
}

func checkStop(h *Host, f Flow, blocked bool) error {
	doc, err := flowRun(h, f, []string{"spec", "hook-check", "--event", "stop", "--require-board", "--dirty"}, 0)
	if err != nil {
		return err
	}
	v, err := field(doc, "block")
	if err != nil {
		return err
	}
	if err := require(rt.Equal(v.AsBool(), new(blocked)), "unexpected stop verdict: "+doc.Encode()); err != nil {
		return err
	}
	return nil
}

func lifecycle(h *Host, f Flow) error {
	if err := flowInit(h, f, "native", []string{"git grep -q fixture README.md"}); err != nil {
		return err
	}
	if _, err := flowRun(h, f, []string{"spec", "add-spec", "--spec", "S2|Track readme|cmd:git ls-files --error-unmatch README.md"}, 0); err != nil {
		return err
	}
	note, err := flowRun(h, f, []string{"note", "--probe", "Check tracked content", "--spec-id", "S1"}, 0)
	if err != nil {
		return err
	}
	v, err := field(note, "slug")
	if err != nil {
		return err
	}
	if err := require(rt.Equal(v.AsString(), new("native")), "wrong note slug"); err != nil {
		return err
	}
	checkpoint, err := flowRun(h, f, []string{"checkpoint", "--pause"}, 0)
	if err != nil {
		return err
	}
	v2, err := field(checkpoint, "board")
	if err != nil {
		return err
	}
	v3, err := field(v2, "paused")
	if err != nil {
		return err
	}
	if err := require(rt.Equal(v3.AsBool(), new(true)), "pause failed"); err != nil {
		return err
	}
	v4, err := flowRun(h, f, []string{"resume", "--session", "new"}, 0)
	if err != nil {
		return err
	}
	resumed, err := field(v4, "board")
	if err != nil {
		return err
	}
	v5, err := field(resumed, "session_id")
	if err != nil {
		return err
	}
	if err := require(rt.Equal(v5.AsString(), new("new")), "wrong session"); err != nil {
		return err
	}
	v6, err := firstOf(resumed, "notes")
	if err != nil {
		return err
	}
	v7, err := field(v6, "body")
	if err != nil {
		return err
	}
	v8, err := field(note, "body")
	if err != nil {
		return err
	}
	if err := require(rt.Equal(v7, v8), "note lost on resume"); err != nil {
		return err
	}
	if err := checkStop(h, f, true); err != nil {
		return err
	}
	v9, err := flowRun(h, f, []string{"spec", "verify", "--id", "S1"}, 0)
	if err != nil {
		return err
	}
	proof, err := field(v9, "verify")
	if err != nil {
		return err
	}
	v10, err := field(proof, "passed")
	if err != nil {
		return err
	}
	if err := require(rt.Equal(v10.AsBool(), new(true)), "verification failed"); err != nil {
		return err
	}
	pending, err := flowRun(h, f, []string{"spec", "reverify-all", "--stale-only", "--include-pending"}, 0)
	if err != nil {
		return err
	}
	v11, err := field(pending, "reverified")
	if err != nil {
		return err
	}
	v12, err := arrayOf(v11)
	if err != nil {
		return err
	}
	if err := require(len(v12) == 1, "wrong pending count"); err != nil {
		return err
	}
	if err := checkStop(h, f, false); err != nil {
		return err
	}
	if err := h.Fs.WriteText(join(f.Local.Repo, "README.md"), "Changed fixture\n"); err != nil {
		return err
	}
	if err := checkStop(h, f, true); err != nil {
		return err
	}
	dirty, err := flowRun(h, f, []string{"spec", "reverify-all", "--stale-only"}, 0)
	if err != nil {
		return err
	}
	v13, err := field(dirty, "reverified")
	if err != nil {
		return err
	}
	v14, err := arrayOf(v13)
	if err != nil {
		return err
	}
	if err := require(len(v14) == 2, "wrong stale count"); err != nil {
		return err
	}
	v15, err := flowRun(h, f, []string{"spec", "verdict"}, 0)
	if err != nil {
		return err
	}
	if err := count(v15, "verified_fresh", 2); err != nil {
		return err
	}
	if err := checkStop(h, f, false); err != nil {
		return err
	}
	return nil
}

func workers(h *Host, f Flow, program string) error {
	var commandsValue []string
	var plan []string
	for _, id := range []string{"first", "second"} {
		command := "\"" + program + "\" --proof-worker " + id
		commandsValue = append(commandsValue, command)
		plan = append(plan, "{\"command\":"+jsonx.Encode(command)+`,"effect":"read-only"}`)
	}
	if err := flowInit(h, f, "parallel", commandsValue); err != nil {
		return err
	}
	scratch := join(f.Local.Repo, ".scratch")
	if err := h.Fs.WriteText(join(scratch, "plan.json"), "["+strings.Join(plan, ",")+"]"); err != nil {
		return err
	}
	batch, err := flowRun(h, f, []string{"spec", "reverify-all", "--include-pending", "--jobs", "2", "--execution-plan", ".scratch/plan.json"}, 0)
	if err != nil {
		return err
	}
	v, err := field(batch, "board")
	if err != nil {
		return err
	}
	if err := count(v, "verified_fresh", 2); err != nil {
		return err
	}
	for _, id2 := range []string{"first", "second"} {
		v2, err := h.Fs.Exists(join(scratch, id2))
		if err != nil {
			return err
		}
		if err := require(v2, "worker "+id2+" did not start"); err != nil {
			return err
		}
	}
	if _, err := flowRun(h, f, []string{"spec", "add-spec", "--spec", "S3|Check timeout|cmd:\"" + program + "\" --proof-worker slow"}, 0); err != nil {
		return err
	}
	failed, err := flowRun(h, f, []string{"spec", "verify", "--id", "S3", "--timeout", "1"}, 1)
	if err != nil {
		return err
	}
	v2, err := field(failed, "verify")
	if err != nil {
		return err
	}
	v3, err := field(v2, "output_tail")
	if err != nil {
		return err
	}
	tail := rt.Or(v3.AsString(), "")
	parts := rt.Split(tail, "exit 124")
	if err := require(len(parts) > 1 && strings.Contains(parts[1], "timed out after 1s"), "wrong timeout: "+tail); err != nil {
		return err
	}
	check, err := flowRun(h, f, []string{"spec", "hook-check", "--event", "pre-write", "--target", "README.md"}, 0)
	if err != nil {
		return err
	}
	v4, err := field(check, "block")
	if err != nil {
		return err
	}
	if err := require(rt.Equal(v4.AsBool(), new(false)), "worker left board locked"); err != nil {
		return err
	}
	return nil
}

func boundedPipes(h *Host, f Flow, program string) error {
	if err := flowInit(h, f, "bounded", []string{"\"" + program + "\" --proof-worker pipes"}); err != nil {
		return err
	}
	result, err := flowRun(h, f, []string{"spec", "verify", "--id", "S1", "--timeout", "10"}, 0)
	if err != nil {
		return err
	}
	captured := strings.Repeat("o", 1048569) + "out-end\n" + strings.Repeat("e", 1048569) + "err-end"
	hash := hex.EncodeToString(rt.SHA256([]byte(captured)))
	db := join(f.Local.Repo, ".scratch/spec-rubric/bounded.db")
	if err := seed(db, "CREATE TEMP TABLE expected(digest TEXT NOT NULL CHECK(digest='"+hash+"')); INSERT INTO expected SELECT json_extract((SELECT proof_receipt FROM specs ORDER BY id LIMIT 1),'$.output_sha256');"); err != nil {
		return err
	}
	v, err := field(result, "verify")
	if err != nil {
		return err
	}
	v2, err := field(v, "output_tail")
	if err != nil {
		return err
	}
	tail := rt.Or(v2.AsString(), "")
	if err := require(tail == strings.Repeat("e", 593)+"err-end", "wrong bounded output tail"); err != nil {
		return err
	}
	return nil
}

func workflowSuite(h *Host, pair Pair, base, program string) error {
	v, err := boardFixture(h, base, "native")
	if err != nil {
		return err
	}
	if err := lifecycle(h, Flow{Local: v, Exe: pair.Candidate}); err != nil {
		return err
	}
	if err := h.Stdio.Write([]byte("ok: board lifecycle and stop verdicts\n")); err != nil {
		return err
	}
	v2, err := boardFixture(h, base, "parallel")
	if err != nil {
		return err
	}
	if err := workers(h, Flow{Local: v2, Exe: pair.Candidate}, program); err != nil {
		return err
	}
	if err := h.Stdio.Write([]byte("ok: proof workers overlap and timeouts release locks\n")); err != nil {
		return err
	}
	v3, err := boardFixture(h, base, "bounded")
	if err != nil {
		return err
	}
	if err := boundedPipes(h, Flow{Local: v3, Exe: pair.Candidate}, program); err != nil {
		return err
	}
	if err := h.Stdio.Write([]byte("ok: proof receipts retain the last MiB of each pipe in order\n")); err != nil {
		return err
	}
	return nil
}
