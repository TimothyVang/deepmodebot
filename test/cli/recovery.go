package main

import (
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func recoveryInit(h *Host, hValue History, slug, session string) error {
	args := []string{"spec", "init", "--root", hValue.Local.Repo, "--slug", slug, "--title", "Fixture " + slug, "--spec", "S1|Inspect local readme|cmd:git grep -q fixture README.md"}
	if !(session == "") {
		args = append(args, "--session")
		args = append(args, session)
	}
	if _, err := boardRun(h, hValue.Local, hValue.Reference, args, 0); err != nil {
		return err
	}
	return nil
}

func recovered(h *Host, hValue *History, args []string, slug string, env []string) (jsonx.Value, error) {
	result, err := recorded(h, hValue, extended(args, []string{"--json"}), 0, env)
	if err != nil {
		return jsonx.Value{}, err
	}
	doc, err := parse(result.Out)
	if err != nil {
		return jsonx.Value{}, err
	}
	v, err := field(doc, "ok")
	if err != nil {
		return jsonx.Value{}, err
	}
	ok := rt.Equal(v.AsBool(), new(true))
	if ok {
		v2, err := field(doc, "board")
		if err != nil {
			return jsonx.Value{}, err
		}
		v3, err := readback(h, *hValue, v2)
		if err != nil {
			return jsonx.Value{}, err
		}
		ok = v3 == slug
	}
	if err := require(ok, "wrong recovery board: "+result.Out); err != nil {
		return jsonx.Value{}, err
	}
	return doc, nil
}

func inspectRecovery(hValue *History, slug string) (jsonx.Value, jsonx.Value, error) {
	path := journalDB(hValue.Local, slug)
	board, err := boardRow(path)
	if err != nil {
		return jsonx.Value{}, jsonx.Value{}, err
	}
	events, err := eventRows(path)
	if err != nil {
		return jsonx.Value{}, jsonx.Value{}, err
	}
	hValue.Records = append(hValue.Records, board)
	hValue.Records = append(hValue.Records, events)
	return board, events, nil
}

func recoveryMissing(h *Host, hValue *History) error {
	for _, cmd := range []string{"resume", "checkpoint"} {
		v, err := recorded(h, hValue, []string{cmd, "--help"}, 0, []string{})
		if err != nil {
			return err
		}
		if err := require(strings.Contains(v.Out, "Usage: dmb"), "no "+cmd+" help"); err != nil {
			return err
		}
		var args []string
		if cmd == "checkpoint" {
			args = []string{"checkpoint", "--pause", "--json"}
		} else {
			args = []string{"resume", "--json"}
		}
		v2, err := recorded(h, hValue, args, 2, []string{})
		if err != nil {
			return err
		}
		if err := require(strings.Contains(v2.Err, "spec board not found"), "missing board error: "+cmd); err != nil {
			return err
		}
	}
	v, err := recorded(h, hValue, []string{"resume", "--session", "missing"}, 2, []string{})
	if err != nil {
		return err
	}
	if err := require(strings.Contains(v.Err, "not found to attach"), "missing session error"); err != nil {
		return err
	}
	return nil
}

func recoverySessions(h *Host, hValue *History) error {
	if err := recoveryInit(h, *hValue, "alpha", "one"); err != nil {
		return err
	}
	if err := recoveryInit(h, *hValue, "beta", ""); err != nil {
		return err
	}
	pause := []string{"checkpoint", "--pause"}
	resume := []string{"resume"}
	args := extended(pause, []string{"--root", hValue.Local.Repo, "--reason", "  Later today  "})
	sole, err := recovered(h, hValue, args, "alpha", []string{})
	if err != nil {
		return err
	}
	v, err := field(sole, "paused")
	if err != nil {
		return err
	}
	ok := rt.Equal(v.AsBool(), new(true))
	if ok {
		v2, err := field(sole, "board")
		if err != nil {
			return err
		}
		v3, err := field(v2, "pause_reason")
		if err != nil {
			return err
		}
		ok = rt.Equal(v3.AsString(), new("Later today"))
	}
	if err := require(ok, "wrong pause reason"); err != nil {
		return err
	}
	resumed, err := recovered(h, hValue, resume, "alpha", []string{})
	if err != nil {
		return err
	}
	v4, err := field(resumed, "board")
	if err != nil {
		return err
	}
	v5, err := field(v4, "paused")
	if err != nil {
		return err
	}
	ok2 := rt.Equal(v5.AsBool(), new(false))
	if ok2 {
		v6, err := field(resumed, "interrupted_loops")
		if err != nil {
			return err
		}
		v7, err := arrayOf(v6)
		if err != nil {
			return err
		}
		ok2 = len(v7) == 0
	}
	if err := require(ok2, "wrong resume state"); err != nil {
		return err
	}
	if err := recoveryInit(h, *hValue, "gamma", "three"); err != nil {
		return err
	}
	if _, err := recovered(h, hValue, pause, "alpha", []string{"CODEX_THREAD_ID=one"}); err != nil {
		return err
	}
	if _, err := recovered(h, hValue, resume, "alpha", []string{"OMP_SESSION_ID=one", "CLAUDE_SESSION_ID=three"}); err != nil {
		return err
	}
	if _, err := recovered(h, hValue, pause, "gamma", []string{"CLAUDE_SESSION_ID=unbound"}); err != nil {
		return err
	}
	if _, err := recovered(h, hValue, resume, "gamma", []string{}); err != nil {
		return err
	}
	if _, err := recovered(h, hValue, extended(pause, []string{"--session=one"}), "alpha", []string{"CODEX_THREAD_ID=three"}); err != nil {
		return err
	}
	attach, err := recovered(h, hValue, []string{"resume", "--root=.", "--slug", "alpha", "--session", "new:session"}, "alpha", []string{"OMP_SESSION_ID=three"})
	if err != nil {
		return err
	}
	board, err := field(attach, "board")
	if err != nil {
		return err
	}
	v8, err := field(board, "session_id")
	if err != nil {
		return err
	}
	ok3 := rt.Equal(v8.AsString(), new("newsession"))
	if ok3 {
		v9, err := field(board, "paused")
		if err != nil {
			return err
		}
		ok3 = rt.Equal(v9.AsBool(), new(false))
	}
	if err := require(ok3, "session transfer failed"); err != nil {
		return err
	}
	newPointer, err := pointer(h, hValue, "sessions/newsession.json")
	if err != nil {
		return err
	}
	v10, err := pointer(h, hValue, "latest.json")
	if err != nil {
		return err
	}
	if err := require(equivalent(newPointer, v10), "stale latest pointer"); err != nil {
		return err
	}
	v11, err := pointer(h, hValue, "sessions/one.json")
	if err != nil {
		return err
	}
	v12, err := field(v11, "slug")
	if err != nil {
		return err
	}
	if err := require(rt.Equal(v12.AsString(), new("alpha")), "original pointer lost"); err != nil {
		return err
	}
	v13, err := recorded(h, hValue, []string{"resume", "--session", "!!!"}, 2, []string{})
	if err != nil {
		return err
	}
	if err := require(strings.Contains(v13.Err, "session is required"), "invalid session accepted"); err != nil {
		return err
	}
	_, events, err := inspectRecovery(hValue, "alpha")
	if err != nil {
		return err
	}
	actions := []string{"init", "pause", "resume", "pause", "resume", "pause", "attach", "resume"}
	rows, err := arrayOf(events)
	if err != nil {
		return err
	}
	if err := require(len(rows) == len(actions), "unexpected event count"); err != nil {
		return err
	}
	for i := range len(rows) {
		v14, err := field(rows[i], "action")
		if err != nil {
			return err
		}
		if err := require(rt.Equal(v14.AsString(), new(actions[i])), "unexpected action "+strconv.Itoa(i)); err != nil {
			return err
		}
	}
	_, beta, err := inspectRecovery(hValue, "beta")
	if err != nil {
		return err
	}
	v14, err := arrayOf(beta)
	if err != nil {
		return err
	}
	if err := require(len(v14) == 1, "beta unexpectedly changed"); err != nil {
		return err
	}
	gamma, _, err := inspectRecovery(hValue, "gamma")
	if err != nil {
		return err
	}
	if err := count(gamma, "paused", 0); err != nil {
		return err
	}
	return nil
}

func recoveryLoops(h *Host, hValue *History) error {
	if err := recoveryInit(h, *hValue, "fixture", "first"); err != nil {
		return err
	}
	loops := join(hValue.Local.Repo, ".scratch/loop")
	full := `{"identity":{"frontmatter_sha256":"fixture-digest","harness":"claude","active_sprint":3,"is_improve":true},"run_id":"interrupted-z","args":["--goal","local example"],"pid":2345,"phase":"checking","updated_at":"2025-01-01T00:00:00Z","iteration":4,"limit":9,"spent_usd":1.25,"guard_digest":"local","escalated":true,"on_fallback":true,"consecutive_failures":1,"harness_failures":2,"unchanged":3,"quota_waited_minutes":0.5}`
	states := []rt.Tuple3[string, string, bool]{rt.Tuple3[string, string, bool]{A: "zeta", B: full, C: true}, rt.Tuple3[string, string, bool]{A: "alpha", B: `{"run_id":"interrupted-a","iteration":2,"limit":7,"ignored":"extra"}`, C: false}, rt.Tuple3[string, string, bool]{A: "invalid", B: "{", C: false}, rt.Tuple3[string, string, bool]{A: "mistyped", B: `{"iteration":"five"}`, C: false}}
	for _, item := range states {
		dir := join(loops, item.A)
		if err := h.Fs.MakeDirAll(dir); err != nil {
			return err
		}
		if err := h.Fs.WriteText(join(dir, "run-state.json"), item.B); err != nil {
			return err
		}
		if item.C {
			if err := h.Fs.WriteText(join(dir, "run.lock"), ""); err != nil {
				return err
			}
		}
	}
	if _, err := fixture(h, loops, "empty"); err != nil {
		return err
	}
	v, err := recorded(h, hValue, []string{"checkpoint", "--pause", "--slug", "fixture"}, 0, []string{})
	if err != nil {
		return err
	}
	if err := require(strings.Contains(v.Out, "paused by operator"), "default pause reason"); err != nil {
		return err
	}
	doc, err := recovered(h, hValue, []string{"resume"}, "fixture", []string{})
	if err != nil {
		return err
	}
	v2, err := field(doc, "interrupted_loops")
	if err != nil {
		return err
	}
	rows, err := arrayOf(v2)
	if err != nil {
		return err
	}
	ok := len(rows) == 2
	if ok {
		v3, err := field(rows[0], "run_id")
		if err != nil {
			return err
		}
		ok = rt.Equal(v3.AsString(), new("interrupted-a"))
	}
	ok2 := ok
	if ok2 {
		v4, err := parse(full)
		if err != nil {
			return err
		}
		v5, err := loopShared(v4, rows[1])
		if err != nil {
			return err
		}
		v6, err := parse(full)
		if err != nil {
			return err
		}
		ok2 = equivalent(v5, v6)
	}
	if err := require(ok2, "interrupted loop data or order changed"); err != nil {
		return err
	}
	is := false
	v7, err := field(rows[0], "identity")
	if err != nil {
		return err
	}
	v8, err := field(v7, "active_sprint")
	if err != nil {
		return err
	}
	if rt.Equal(v8, jsonx.Value{}) {
		v9, v10 := rows[0].Get("ignored")
		if rt.TryOK(v9, v10, rt.NotFound{}).Err != nil {
			is = true
		}
	}
	if err := require(is, "invalid optional fields"); err != nil {
		return err
	}
	v11, err := recorded(h, hValue, []string{"resume", "--slug=fixture"}, 0, []string{})
	if err != nil {
		return err
	}
	text := v11.Out
	parts := rt.Split(text, "Interrupted goal loop alpha: 2 of 7 iterations used")
	if err := require(len(parts) == 2 && strings.Contains(parts[1], "Interrupted goal loop zeta: 4 of 9 iterations used") && strings.Contains(text, "Resumed Spec-to-100 board"), "incorrect resume report"); err != nil {
		return err
	}
	board, _, err := inspectRecovery(hValue, "fixture")
	if err != nil {
		return err
	}
	if err := count(board, "paused", 0); err != nil {
		return err
	}
	for _, item2 := range states {
		dir := join(loops, item2.A)
		contents, err := h.Fs.ReadText(join(dir, "run-state.json"))
		if err != nil {
			return Failure{Message: "lost state " + item2.A}
		}
		ok3 := contents == item2.B
		if ok3 {
			v12, err := h.Fs.Exists(join(dir, "run.lock"))
			if err != nil {
				return err
			}
			ok3 = v12 == item2.C
		}
		if err := require(ok3, "modified loop "+item2.A); err != nil {
			return err
		}
	}
	return nil
}

func recoveryCase(h *Host, base, label string, pair Pair, candidate bool) (History, error) {
	var v string
	if candidate {
		v = "candidate"
	} else {
		v = "reference"
	}
	local, err := boardFixture(h, base, v)
	if err != nil {
		return History{}, err
	}
	var exe string
	if candidate {
		exe = pair.Candidate
	} else {
		exe = pair.Reference
	}
	hValue := History{Local: local, Exe: exe, Reference: pair.Reference, Records: []jsonx.Value{}}
	switch label {
	case "missing":
		if err := recoveryMissing(h, &hValue); err != nil {
			return History{}, err
		}
	case "sessions":
		if err := recoverySessions(h, &hValue); err != nil {
			return History{}, err
		}
	case "loops":
		if err := recoveryLoops(h, &hValue); err != nil {
			return History{}, err
		}
	default:
		return History{}, Failure{Message: "unknown recovery case " + label}
	}
	return hValue, nil
}

func recoverySuite(h *Host, pair Pair, base string) error {
	for _, label := range []string{"missing", "sessions", "loops"} {
		dir, err := fixture(h, base, label)
		if err != nil {
			return err
		}
		expected, err := recoveryCase(h, dir, label, pair, false)
		if err != nil {
			return err
		}
		actual, err := recoveryCase(h, dir, label, pair, true)
		if err != nil {
			return err
		}
		if err := require(len(actual.Records) == len(expected.Records), label+" record count mismatch"); err != nil {
			return err
		}
		for i := range len(actual.Records) {
			v, err := loopShared(expected.Records[i], actual.Records[i])
			if err != nil {
				return err
			}
			actual.Records[i] = v
		}
		if err := compareHistory(label, actual, expected, true); err != nil {
			return err
		}
		if err := h.Stdio.Write([]byte("ok: recovery " + label + "\n")); err != nil {
			return err
		}
	}
	return nil
}
