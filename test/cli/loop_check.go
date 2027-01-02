package main

import (
	"encoding/hex"
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

const loopPass string = "git grep -q Local -- README.md"

const loopFail string = "git grep -q Missing -- README.md"

const loopFile string = "docs/notes.md"

const loopLog string = ".scratch/loop/notes"

const loopManifest string = "docs/scope.json"

const loopSlices string = `{"product":"Notes","slices":[{"id":"title","title":"Title","check":"git grep -q Local -- README.md","sprint":1},{"id":"body","title":"Body","check":"git grep -q Missing -- README.md","sprint":2}]}`

type LoopReport struct {
	Records []jsonx.Value
}

func loopWrite(h *Host, local GitFixture, path, text string) (string, error) {
	full := join(local.Repo, path)
	parent, _ := rt.ParentPathIn(rt.HostFlavor(), full)
	if !(parent == "") {
		if err := h.Fs.MakeDirAll(parent); err != nil {
			return "", err
		}
	}
	if err := h.Fs.WriteText(full, text); err != nil {
		return "", err
	}
	return full, nil
}

func loopJSON(h *Host, local GitFixture, path, raw string) error {
	if _, err := loopWrite(h, local, path, raw+"\n"); err != nil {
		return err
	}
	return nil
}

func loopGoal(h *Host, local GitFixture, fields []string) (string, error) {
	lines := []string{"---", "goal: Verify local notes"}
	for _, item := range []rt.Tuple2[string, string]{rt.Tuple2[string, string]{A: "check: ", B: "check: " + loopPass}, rt.Tuple2[string, string]{A: "protect: ", B: "protect: README.md"}, rt.Tuple2[string, string]{A: "max_iterations: ", B: "max_iterations: 4"}} {
		value := item.B
		for _, item2 := range fields {
			if strings.HasPrefix(item2, item.A) {
				value = item2
			}
		}
		lines = append(lines, value)
	}
	for _, item2 := range fields {
		if !strings.HasPrefix(item2, "check: ") && !strings.HasPrefix(item2, "protect: ") && !strings.HasPrefix(item2, "max_iterations: ") {
			lines = append(lines, item2)
		}
	}
	lines = append(lines, "---")
	lines = append(lines, "# Notes")
	lines = append(lines, "")
	v, err := loopWrite(h, local, loopFile, strings.Join(lines, "\n"))
	if err != nil {
		return "", err
	}
	return v, nil
}

func loopRun(h *Host, report *LoopReport, local GitFixture, exe string, args []string, status byte) (jsonx.Value, error) {
	argv := []string{"loop"}
	for _, arg := range args {
		argv = append(argv, arg)
	}
	r, err := isolatedRun(h, exe, argv, local.Repo, local.Env, 30000000000)
	if err != nil {
		return jsonx.Value{}, err
	}
	if err := require(r.Status == status, "loop "+jsonx.Encode(args)+": "+strconv.Itoa(int(r.Status))+" "+r.Out+" "+r.Err); err != nil {
		return jsonx.Value{}, err
	}
	var value jsonx.Value
	if slices.Contains(args, "--json") && !(rt.Trim(r.Out) == "") {
		parsed, err := parse(r.Out)
		if err != nil {
			return jsonx.Value{}, err
		}
		v, _ := rt.At(args, 0)
		if v == "check" {
			v2, err := field(parsed, "verification_seconds")
			if err != nil {
				return jsonx.Value{}, err
			}
			seconds := rt.Or(v2.AsFloat(), -1.0)
			if err := require(rt.IsFinite(seconds) && seconds >= 0.0, "bad loop verification timing"); err != nil {
				return jsonx.Value{}, err
			}
			if err := qualityBool(parsed, "ok", status == 0); err != nil {
				return jsonx.Value{}, err
			}
			if err := count(parsed, "exit_code", int64(status)); err != nil {
				return jsonx.Value{}, err
			}
			v3, err := jsonWithout(parsed, []string{"verification_seconds"}, []string{})
			if err != nil {
				return jsonx.Value{}, err
			}
			value = v3
		} else {
			value = parsed
		}
	} else {
		v, err := parse(jsonx.Encode(r.Out))
		if err != nil {
			return jsonx.Value{}, err
		}
		value = v
	}
	v2, err := parse(jsonx.Encode(args))
	if err != nil {
		return jsonx.Value{}, err
	}
	report.Records = append(report.Records, v2)
	report.Records = append(report.Records, value)
	v3, err := parse(jsonx.Encode(r.Err))
	if err != nil {
		return jsonx.Value{}, err
	}
	report.Records = append(report.Records, v3)
	return value, nil
}

func loopCheck(h *Host, report *LoopReport, local GitFixture, exe string, file, stage string, status byte, args []string) (jsonx.Value, error) {
	argv := []string{"check", file, "--json"}
	for _, arg := range args {
		argv = append(argv, arg)
	}
	result, err := loopRun(h, report, local, exe, argv, status)
	if err != nil {
		return jsonx.Value{}, err
	}
	v, err := field(result, "stage")
	if err != nil {
		return jsonx.Value{}, err
	}
	if err := require(rt.Equal(v.AsString(), new(stage)), "expected loop stage "+stage); err != nil {
		return jsonx.Value{}, err
	}
	return result, nil
}

func loopStatus(h *Host, report *LoopReport, local GitFixture, exe, file string, status byte, args []string) (jsonx.Value, error) {
	argv := []string{"status", file, "--json"}
	for _, arg := range args {
		argv = append(argv, arg)
	}
	v, err := loopRun(h, report, local, exe, argv, status)
	if err != nil {
		return jsonx.Value{}, err
	}
	return v, nil
}

func sortedJSON(value jsonx.Value) string {
	var parts []string
	if value.IsObject() {
		keys := value.Keys()
		var names []string
		for i := range len(keys) {
			names = append(names, keys[i])
		}
		rt.Sort(names)
		for _, name := range names {
			v2 := jsonx.Encode(name)
			v, ok := value.Get(name)
			if !ok {
				v = jsonx.Value{}
			}
			parts = append(parts, v2+":"+sortedJSON(v))
		}
		return "{" + strings.Join(parts, ",") + "}"
	}
	if value.IsList() {
		items := value.Items()
		for i := range len(items) {
			parts = append(parts, sortedJSON(items[i]))
		}
		return "[" + strings.Join(parts, ",") + "]"
	}
	return value.Encode()
}

// Blood reuses a summary only for the goal and manifest that produced it.
func loopBoundSummary(h *Host, local GitFixture, fields string) error {
	goal, err := h.Fs.ReadText(join(local.Repo, loopFile))
	if err != nil {
		return Failure{Message: "missing goal"}
	}
	end, ok := rt.Find(goal, "\n---\n")
	if !ok {
		return Failure{Message: "missing goal frontmatter"}
	}
	front := hex.EncodeToString(rt.SHA256([]byte(goal[4:end])))
	v, err := h.Fs.ReadText(join(local.Repo, loopManifest))
	if err != nil {
		return Failure{Message: "missing manifest"}
	}
	data, err := parse(v)
	if err != nil {
		return err
	}
	scope := hex.EncodeToString(rt.SHA256([]byte(sortedJSON(data))))
	if err := loopJSON(h, local, loopLog+"/latest-summary.json", "{"+fields+`,"frontmatter_sha256":"`+front+`","manifest_sha256":"`+scope+"\"}"); err != nil {
		return err
	}
	return nil
}

func loopUnbound(h *Host, local GitFixture, exe string) error {
	report := LoopReport{}
	if _, err := loopGoal(h, local, []string{"manifest: " + loopManifest}); err != nil {
		return err
	}
	if err := loopJSON(h, local, loopManifest, loopSlices); err != nil {
		return err
	}
	if err := h.Fs.Remove(join(local.Repo, loopLog+"/run-state.json")); err != nil {
		return err
	}
	if err := loopJSON(h, local, loopLog+"/latest-summary.json", `{"exit_code":0,"stage":"passed","scope":{"active_sprint":1}}`); err != nil {
		return err
	}
	status, err := loopStatus(h, &report, local, exe, loopFile, 0, []string{})
	if err != nil {
		return err
	}
	v, err := field(status, "guidance")
	if err != nil {
		return err
	}
	v2, err := field(v, "state")
	if err != nil {
		return err
	}
	if err := require(rt.Equal(v2.AsString(), new("not_started")), "unbound summary reused for current goal"); err != nil {
		return err
	}
	if _, err := loopGoal(h, local, []string{"manifest: " + loopManifest, "active_sprint: 2"}); err != nil {
		return err
	}
	cases := []rt.Tuple2[string, string]{rt.Tuple2[string, string]{A: "false", B: "incomplete"}, rt.Tuple2[string, string]{A: "true", B: "complete"}}
	for _, item := range cases {
		if err := loopBoundSummary(h, local, `"exit_code":0,"stage":"passed","active_sprint":2,"scope":{"active_sprint":2,"passed":2,"scope_complete":`+item.A+"}"); err != nil {
			return err
		}
		result, err := loopStatus(h, &report, local, exe, loopFile, 0, []string{})
		if err != nil {
			return err
		}
		v3, err := field(result, "guidance")
		if err != nil {
			return err
		}
		v4, err := field(v3, "state")
		if err != nil {
			return err
		}
		if err := require(rt.Equal(v4.AsString(), new(item.B)), "scope_complete="+item.A+" should report "+item.B); err != nil {
			return err
		}
	}
	return nil
}

func loopCheckStatus(h *Host, report *LoopReport, local GitFixture, exe string) error {
	file, err := loopGoal(h, local, []string{})
	if err != nil {
		return err
	}
	status, err := loopStatus(h, report, local, exe, loopFile, 0, []string{})
	if err != nil {
		return err
	}
	v, err := field(status, "goal_file")
	if err != nil {
		return err
	}
	if err := require(rt.Equal(v.AsString(), new(loopFile)), "wrong goal file"); err != nil {
		return err
	}
	if _, err := loopRun(h, report, local, exe, []string{"status", file}, 0); err != nil {
		return err
	}
	if _, err := loopGoal(h, local, []string{"delivery_repo: acme/notes", "delivery_head: feature/work", "delivery_base: main", "delivery_workflow: ci.yml"}); err != nil {
		return err
	}
	delivery, err := loopStatus(h, report, local, exe, loopFile, 0, []string{})
	if err != nil {
		return err
	}
	v2, err := field(delivery, "delivery")
	if err != nil {
		return err
	}
	v3, err := field(v2, "repo")
	if err != nil {
		return err
	}
	if err := require(rt.Equal(v3.AsString(), new("acme/notes")), "wrong delivery repo"); err != nil {
		return err
	}
	if _, err := loopGoal(h, local, []string{"manifest: " + loopManifest}); err != nil {
		return err
	}
	if err := loopJSON(h, local, loopManifest, loopSlices); err != nil {
		return err
	}
	if err := loopBoundSummary(h, local, `"exit_code":0,"stage":"passed","scope":{"active_sprint":1}`); err != nil {
		return err
	}
	guidance, err := loopStatus(h, report, local, exe, loopFile, 0, []string{})
	if err != nil {
		return err
	}
	v4, err := field(guidance, "guidance")
	if err != nil {
		return err
	}
	v5, err := field(v4, "state")
	if err != nil {
		return err
	}
	if err := require(rt.Equal(v5.AsString(), new("sprint_complete_deferred_remaining")), "wrong deferred state"); err != nil {
		return err
	}
	if _, err := loopStatus(h, report, local, exe, loopFile, 0, []string{"--sprint", "2"}); err != nil {
		return err
	}
	if _, err := loopGoal(h, local, []string{}); err != nil {
		return err
	}
	if err := loopJSON(h, local, loopLog+"/latest-summary.json", `{"exit_code":0,"stage":"passed"}`); err != nil {
		return err
	}
	complete, err := loopStatus(h, report, local, exe, loopFile, 0, []string{})
	if err != nil {
		return err
	}
	v6, err := field(complete, "guidance")
	if err != nil {
		return err
	}
	v7, err := field(v6, "state")
	if err != nil {
		return err
	}
	if err := require(rt.Equal(v7.AsString(), new("complete")), "wrong completed state"); err != nil {
		return err
	}
	if _, err := loopRun(h, report, local, exe, []string{"status", file}, 0); err != nil {
		return err
	}
	if _, err := loopGoal(h, local, []string{"manifest: " + loopManifest, "active_sprint: 2"}); err != nil {
		return err
	}
	states := []rt.Tuple2[byte, string]{rt.Tuple2[byte, string]{A: 4, B: "check"}, rt.Tuple2[byte, string]{A: 2, B: "check"}, rt.Tuple2[byte, string]{A: 6, B: "check"}, rt.Tuple2[byte, string]{A: 1, B: "delivery"}}
	for _, item := range states {
		if err := loopBoundSummary(h, local, "\"exit_code\":"+strconv.Itoa(int(item.A))+`,"stage":"`+item.B+`","active_sprint":2`); err != nil {
			return err
		}
		if _, err := loopStatus(h, report, local, exe, loopFile, 0, []string{}); err != nil {
			return err
		}
		if _, err := loopRun(h, report, local, exe, []string{"status", file}, 0); err != nil {
			return err
		}
	}
	if err := loopJSON(h, local, loopManifest, `{"product":"Notes","slices":[{"id":"title","title":"Title","check":"git grep -q Local -- README.md","sprint":1},{"id":"body","title":"Body","check":"git grep -q Missing -- README.md","sprint":2}],"sme_gate":"required"}`); err != nil {
		return err
	}
	if err := loopBoundSummary(h, local, `"exit_code":1,"stage":"delivery","active_sprint":2`); err != nil {
		return err
	}
	paused, err := loopStatus(h, report, local, exe, loopFile, 0, []string{})
	if err != nil {
		return err
	}
	v8, err := field(paused, "guidance")
	if err != nil {
		return err
	}
	v9, err := field(v8, "state")
	if err != nil {
		return err
	}
	if err := require(rt.Equal(v9.AsString(), new("paused_sme_gate")), "wrong SME state"); err != nil {
		return err
	}
	if _, err := loopGoal(h, local, []string{}); err != nil {
		return err
	}
	if err := loopJSON(h, local, loopLog+"/latest-summary.json", "{"); err != nil {
		return err
	}
	if err := loopJSON(h, local, loopLog+"/improve-checkpoint.json", `{"idx":1,"cycle":2,"stages_done":["audit_and_build"],"changed":["README.md"]}`); err != nil {
		return err
	}
	checkpoint, err := loopStatus(h, report, local, exe, loopFile, 0, []string{})
	if err != nil {
		return err
	}
	v10, err := field(checkpoint, "improve_checkpoint")
	if err != nil {
		return err
	}
	v11, err := field(v10, "cycle")
	if err != nil {
		return err
	}
	if err := require(rt.Equal(v11.AsInt64(), new(int64(2))), "wrong improve checkpoint"); err != nil {
		return err
	}
	if err := loopJSON(h, local, loopLog+"/improve-checkpoint.json", "{\"completed\":true}"); err != nil {
		return err
	}
	stateBody := `{"identity":{"frontmatter_sha256":"fixture","harness":"claude","active_sprint":null,"is_improve":false},"run_id":"local","args":["run","docs/notes.md"],"pid":1234,"phase":"checking","updated_at":"2025-01-01T00:00:00Z","iteration":1,"limit":4,"spent_usd":0.75,"guard_digest":"fixture","escalated":false,"on_fallback":false,"consecutive_failures":0,"harness_failures":0,"unchanged":0,"quota_waited_minutes":0}`
	if err := loopJSON(h, local, loopLog+"/run-state.json", rt.Replace(stateBody, jsonx.Encode(loopFile), jsonx.Encode(file))); err != nil {
		return err
	}
	state, err := loopStatus(h, report, local, exe, loopFile, 0, []string{})
	if err != nil {
		return err
	}
	v12, err := field(state, "run_state")
	if err != nil {
		return err
	}
	v13, err := field(v12, "run_id")
	if err != nil {
		return err
	}
	if err := require(rt.Equal(v13.AsString(), new("local")), "wrong run state"); err != nil {
		return err
	}
	if _, err := loopRun(h, report, local, exe, []string{"status", loopFile}, 0); err != nil {
		return err
	}
	return nil
}

func loopValidation(h *Host, report *LoopReport, local GitFixture, exe string) error {
	if _, err := loopRun(h, report, local, exe, []string{"status"}, 2); err != nil {
		return err
	}
	if _, err := loopRun(h, report, local, exe, []string{"check"}, 2); err != nil {
		return err
	}
	path, err := loopGoal(h, local, []string{})
	if err != nil {
		return err
	}
	if _, err := loopRun(h, report, local, exe, []string{"check", path, "--sprint", "1"}, 1); err != nil {
		return err
	}
	if _, err := loopRun(h, report, local, exe, []string{"status", loopFile, "--sprint", "0"}, 2); err != nil {
		return err
	}
	for _, text := range []string{"no frontmatter", `---
goal: one
goal: two
---
`, "---\ncheck: false\n---\n"} {
		bad, err := loopWrite(h, local, loopFile, text)
		if err != nil {
			return err
		}
		if _, err := loopRun(h, report, local, exe, []string{"status", bad}, 1); err != nil {
			return err
		}
	}
	fieldSets := [][]string{[]string{"max_iterations: 0"}, []string{"fast_check_minutes: -1"}, []string{"check_minutes: NaN"}, []string{"forbid_slop: maybe"}, []string{"rate_limit_retries: -1"}, []string{"escalate_after: 2"}, []string{"mode: unknown"}, []string{"checkpoint_every: 0"}, []string{"delivery_repo: acme/notes"}, []string{"protect: missing.md"}, []string{"protect: absent:README.md"}, []string{"protect: ."}, []string{"protect: ../outside"}, []string{"manifest: " + loopManifest}}
	for _, fields := range fieldSets {
		v, err := loopGoal(h, local, fields)
		if err != nil {
			return err
		}
		if _, err := loopRun(h, report, local, exe, []string{"status", v, "--json"}, 1); err != nil {
			return err
		}
	}
	return nil
}

func loopFeedback(h *Host, report *LoopReport, local GitFixture, exe string) error {
	file, err := loopGoal(h, local, []string{"check: git grep Local -- README.md"})
	if err != nil {
		return err
	}
	if _, err := loopRun(h, report, local, exe, []string{"check", file}, 0); err != nil {
		return err
	}
	passed, err := loopCheck(h, report, local, exe, loopFile, "passed", 0, []string{})
	if err != nil {
		return err
	}
	v, err := field(passed, "output")
	if err != nil {
		return err
	}
	if err := require(strings.Contains(rt.Or(v.AsString(), ""), "Local fixture"), "missing check output"); err != nil {
		return err
	}
	if _, err := loopGoal(h, local, []string{"check: " + loopFail}); err != nil {
		return err
	}
	if _, err := loopCheck(h, report, local, exe, loopFile, "check", 1, []string{}); err != nil {
		return err
	}
	if _, err := loopGoal(h, local, []string{"check: " + loopPass, "fast_check: " + loopFail}); err != nil {
		return err
	}
	if _, err := loopCheck(h, report, local, exe, loopFile, "fast_check", 1, []string{}); err != nil {
		return err
	}
	if _, err := loopGoal(h, local, []string{"check: false"}); err != nil {
		return err
	}
	if _, err := loopCheck(h, report, local, exe, loopFile, "invalid_feedback", 4, []string{}); err != nil {
		return err
	}
	if _, err := loopGoal(h, local, []string{"check: test:" + loopPass}); err != nil {
		return err
	}
	invalid, err := loopCheck(h, report, local, exe, loopFile, "invalid_feedback", 4, []string{})
	if err != nil {
		return err
	}
	v2, err := field(invalid, "output")
	if err != nil {
		return err
	}
	if err := require(strings.Contains(rt.Or(v2.AsString(), ""), "Test proof"), "missing test-proof rejection"); err != nil {
		return err
	}
	if _, err := loopGoal(h, local, []string{"check: " + loopPass, "fast_check: " + loopPass, "manifest: " + loopManifest, "active_sprint: 1"}); err != nil {
		return err
	}
	if err := loopJSON(h, local, loopManifest, loopSlices); err != nil {
		return err
	}
	if _, err := loopCheck(h, report, local, exe, loopFile, "manifest", 1, []string{"--sprint", "2"}); err != nil {
		return err
	}
	if _, err := loopGoal(h, local, []string{"check: " + loopPass, "fast_check: " + loopPass, "manifest: " + loopManifest, "active_sprint: 1"}); err != nil {
		return err
	}
	if err := loopJSON(h, local, loopManifest, rt.Replace(loopSlices, "Missing", "Local")); err != nil {
		return err
	}
	full, err := loopCheck(h, report, local, exe, loopFile, "passed", 0, []string{"--sprint", "2"})
	if err != nil {
		return err
	}
	v3, err := field(full, "manifest")
	if err != nil {
		return err
	}
	if err := qualityBool(v3, "scope_complete", true); err != nil {
		return err
	}
	if err := loopJSON(h, local, loopManifest, `{"product":"Notes","slices":[{"id":"title","title":"Title","check":"git grep -q Local -- README.md","sprint":1},{"id":"body","title":"Body","check":"git grep -q Missing -- README.md","sprint":2}],"sme_gate":"required"}`); err != nil {
		return err
	}
	if _, err := loopCheck(h, report, local, exe, loopFile, "sme_gate", 6, []string{}); err != nil {
		return err
	}
	if err := loopJSON(h, local, loopManifest, `{"product":"Notes","slices":[{"id":"title","title":"Title","check":"false","sprint":1}]}`); err != nil {
		return err
	}
	if _, err := loopCheck(h, report, local, exe, loopFile, "invalid_feedback", 4, []string{}); err != nil {
		return err
	}
	return nil
}

// The pinned reference passes a goal with deferred or blocked work, so only Blood runs these cases.
func loopIncomplete(h *Host, local GitFixture, exe string) error {
	report := LoopReport{}
	if _, err := loopGoal(h, local, []string{"check: " + loopPass, "fast_check: " + loopPass, "manifest: " + loopManifest, "active_sprint: 1"}); err != nil {
		return err
	}
	if err := loopJSON(h, local, loopManifest, loopSlices); err != nil {
		return err
	}
	deferred, err := loopCheck(h, &report, local, exe, loopFile, "sprint_checkpoint", 6, []string{})
	if err != nil {
		return err
	}
	v, err := field(deferred, "manifest")
	if err != nil {
		return err
	}
	v2, err := field(v, "deferred_slices")
	if err != nil {
		return err
	}
	v3, err := parse("[\"body\"]")
	if err != nil {
		return err
	}
	if err := require(rt.Equal(v2, v3), "wrong deferred slices"); err != nil {
		return err
	}
	blocked := `{"product":"Library","slices":[{"id":"search","title":"Search","check":"git grep -q Local -- README.md"}],"inventory":[{"id":"book","status":"blocked","evidence":"sample only","unblock":"provide full text"}]}`
	if _, err := loopGoal(h, local, []string{"check: " + loopPass, "manifest: " + loopManifest, "requirements: book"}); err != nil {
		return err
	}
	if err := loopJSON(h, local, loopManifest, blocked); err != nil {
		return err
	}
	incomplete, err := loopCheck(h, &report, local, exe, loopFile, "inventory_gate", 6, []string{})
	if err != nil {
		return err
	}
	v4, err := field(incomplete, "manifest")
	if err != nil {
		return err
	}
	if err := qualityBool(v4, "scope_complete", false); err != nil {
		return err
	}
	v5, err := field(incomplete, "manifest")
	if err != nil {
		return err
	}
	v6, err := field(v5, "blocked_inventory")
	if err != nil {
		return err
	}
	v7, err := parse("[\"book\"]")
	if err != nil {
		return err
	}
	if err := require(rt.Equal(v6, v7), "missing blocked item"); err != nil {
		return err
	}
	return nil
}

func loopProtected(h *Host, report *LoopReport, local GitFixture, exe, worker string) error {
	for _, item := range []rt.Tuple2[string, string]{rt.Tuple2[string, string]{A: "check", B: "README.md"}, rt.Tuple2[string, string]{A: "fast_check", B: "created.txt"}, rt.Tuple2[string, string]{A: "check", B: "docs/data.txt"}, rt.Tuple2[string, string]{A: "check", B: "package.json"}, rt.Tuple2[string, string]{A: "check", B: "tsconfig.json"}} {
		if item.B == "package.json" {
			if err := loopJSON(h, local, item.B, `{"name":"notes"}`); err != nil {
				return err
			}
		}
		if item.B == "tsconfig.json" {
			if err := loopJSON(h, local, item.B, `{"compilerOptions":{"strict":true}}`); err != nil {
				return err
			}
		}
		workerCmd := rt.Replace(worker, "\\", "/")
		command := "\"" + workerCmd + "\" --loop-check-worker mutate " + item.B
		var protect string
		if item.B == "created.txt" {
			protect = "absent:created.txt"
		} else if item.B == "docs/data.txt" {
			protect = "docs"
		} else if item.B == "tsconfig.json" {
			protect = "README.md"
		} else {
			protect = item.B
		}
		if _, err := loopGoal(h, local, []string{item.A + ": " + command, "protect: " + protect, "max_iterations: 4"}); err != nil {
			return err
		}
		result, err := loopCheck(h, report, local, exe, loopFile, "invalid_feedback", 4, []string{})
		if err != nil {
			return err
		}
		v, err := field(result, "output")
		if err != nil {
			return err
		}
		if err := require(strings.Contains(rt.Or(v.AsString(), ""), "changed protected inputs"), "missing protected-input warning"); err != nil {
			return err
		}
		v2, _ := h.Fs.ReadText(join(local.Repo, item.B))
		if err := require(v2 == "fixture change", "protected file mutation was not observed"); err != nil {
			return err
		}
	}
	return nil
}

func loopHoldout(h *Host, report *LoopReport, local GitFixture, exe string, oracle, worker string) error {
	private := join(local.Home, "private")
	base := []string{"holdout", "run", "--root", local.Repo}
	result := []string{"holdout", "run", "--root", local.Repo, "--json"}
	v, err := loopRun(h, report, local, exe, result, 0)
	if err != nil {
		return err
	}
	v2, err := field(v, "suites")
	if err != nil {
		return err
	}
	v3, err := arrayOf(v2)
	if err != nil {
		return err
	}
	if err := require(len(v3) == 0, "unexpected empty suites"); err != nil {
		return err
	}
	file, err := loopGoal(h, local, []string{})
	if err != nil {
		return err
	}
	source := join(local.Home, "suite-data")
	if err := h.Fs.MakeDirAll(source); err != nil {
		return err
	}
	if err := h.Fs.WriteText(join(source, "label.txt"), "Notes\n"); err != nil {
		return err
	}
	workerCmd := rt.Replace(worker, "\\", "/")
	if err := h.Fs.MakeDirAll(join(local.Repo, "local")); err != nil {
		return err
	}
	cmd := "\"" + workerCmd + "\" --loop-check-worker suite"
	register := []string{"holdout", "add", "--root", local.Repo, "--name", "notes", "--cmd", cmd, "--cwd", "local", "--timeout", "8", "--suite-dir", source}
	entry, err := loopRun(h, report, local, exe, extended(register, []string{"--json"}), 0)
	if err != nil {
		return err
	}
	v5 := rt.HostFlavor()
	v4, err := field(entry, "registry")
	if err != nil {
		return err
	}
	v6, _ := rt.ParentPathIn(v5, rt.Or(v4.AsString(), ""))
	if err := require(v6 == private, "wrong holdout registry"); err != nil {
		return err
	}
	if _, err := loopRun(h, report, local, exe, register, 1); err != nil {
		return err
	}
	if err := h.Fs.WriteText(join(source, "label.txt"), "Changed after registration"); err != nil {
		return err
	}
	if err := loopJSON(h, local, "local/result.json", `{"passed":3,"failed":0,"failures":[]}`); err != nil {
		return err
	}
	v7, err := loopRun(h, report, local, oracle, result, 0)
	if err != nil {
		return err
	}
	v8, err := field(v7, "passed")
	if err != nil {
		return err
	}
	if err := require(rt.Equal(v8.AsInt64(), new(int64(3))), "wrong holdout pass count"); err != nil {
		return err
	}
	v9, err := loopRun(h, report, local, exe, result, 0)
	if err != nil {
		return err
	}
	v10, err := field(v9, "passed")
	if err != nil {
		return err
	}
	if err := require(rt.Equal(v10.AsInt64(), new(int64(3))), "wrong holdout pass count"); err != nil {
		return err
	}
	if _, err := loopRun(h, report, local, exe, base, 0); err != nil {
		return err
	}
	if _, err := loopCheck(h, report, local, exe, loopFile, "passed", 0, []string{}); err != nil {
		return err
	}
	if err := loopJSON(h, local, "local/result.json", `{"passed":2,"failed":1,"failures":[{"case":"notes","symptom":"mismatch","detail":"fixture-private"}]}`); err != nil {
		return err
	}
	reportValue, err := loopRun(h, report, local, exe, result, 1)
	if err != nil {
		return err
	}
	if err := count(reportValue, "failed", 1); err != nil {
		return err
	}
	if err := require(!strings.Contains(reportValue.Encode(), "fixture-private"), "holdout leaked failure detail"); err != nil {
		return err
	}
	if _, err := loopRun(h, report, local, exe, base, 1); err != nil {
		return err
	}
	if _, err := loopCheck(h, report, local, exe, loopFile, "holdout", 1, []string{}); err != nil {
		return err
	}
	if err := loopJSON(h, local, "local/result.json", `{"passed":1,"failed":1,"failures":[]}`); err != nil {
		return err
	}
	invalid, err := loopRun(h, report, local, exe, result, 1)
	if err != nil {
		return err
	}
	v11, err := firstOf(invalid, "suites")
	if err != nil {
		return err
	}
	v12, err := firstOf(v11, "failures")
	if err != nil {
		return err
	}
	v13, err := field(v12, "symptom")
	if err != nil {
		return err
	}
	if err := require(rt.Equal(v13.AsString(), new("invalid_output")), "wrong invalid output symptom"); err != nil {
		return err
	}
	missingValue := []string{"holdout", "add", "--root", local.Repo, "--name", "missing-output", "--cmd", loopPass}
	if _, err := loopRun(h, report, local, exe, missingValue, 0); err != nil {
		return err
	}
	failedTwo, err := loopRun(h, report, local, exe, result, 1)
	if err != nil {
		return err
	}
	v14, err := field(failedTwo, "failed")
	if err != nil {
		return err
	}
	if err := require(rt.Equal(v14.AsInt64(), new(int64(2))), "wrong missing-output count"); err != nil {
		return err
	}
	v15, err := field(entry, "registry")
	if err != nil {
		return err
	}
	registry := rt.Or(v15.AsString(), "")
	if err := h.Fs.WriteText(join(registry, "unexpected"), "synthetic"); err != nil {
		return err
	}
	if _, err := loopRun(h, report, local, exe, result, 1); err != nil {
		return err
	}
	if _, err := loopCheck(h, report, local, exe, loopFile, "tampered_holdout", 4, []string{}); err != nil {
		return err
	}
	if _, err := loopRun(h, report, local, exe, []string{"check", file}, 4); err != nil {
		return err
	}
	return nil
}

func loopHoldoutErrors(h *Host, report *LoopReport, local GitFixture, exe string) error {
	if _, err := loopGoal(h, local, []string{}); err != nil {
		return err
	}
	if _, err := loopRun(h, report, local, exe, []string{"holdout"}, 2); err != nil {
		return err
	}
	if _, err := loopRun(h, report, local, exe, []string{"holdout", "other"}, 2); err != nil {
		return err
	}
	if _, err := loopRun(h, report, local, exe, []string{"holdout", "run", "--invalid"}, 2); err != nil {
		return err
	}
	if _, err := loopRun(h, report, local, exe, []string{"holdout", "add", "--name", "bad name", "--cmd", loopPass}, 1); err != nil {
		return err
	}
	if _, err := loopRun(h, report, local, exe, []string{"holdout", "add", "--name", "valid", "--cmd", loopPass, "--cwd", local.Repo}, 1); err != nil {
		return err
	}
	if _, err := loopRun(h, report, local, exe, []string{"holdout", "add", "--name", "valid", "--cmd", loopPass, "--cwd", ".."}, 1); err != nil {
		return err
	}
	if _, err := loopRun(h, report, local, exe, []string{"holdout", "add", "--name", "valid", "--cmd", loopPass, "--timeout", "0"}, 1); err != nil {
		return err
	}
	if _, err := loopRun(h, report, local, exe, []string{"holdout", "add", "--name", "valid", "--cmd", loopPass, "--suite-dir", local.Repo}, 1); err != nil {
		return err
	}
	return nil
}

func loopCheckScenario(h *Host, local *GitFixture, pair Pair, candidate bool, worker, label string) (LoopReport, error) {
	local.Env = append(local.Env, "DEEPMODEBOT_HOLDOUT_HOME="+join(local.Home, "private"))
	report := LoopReport{}
	var exe string
	if candidate {
		exe = pair.Candidate
	} else {
		exe = pair.Reference
	}
	switch label {
	case "status":
		if err := loopCheckStatus(h, &report, *local, exe); err != nil {
			return LoopReport{}, err
		}
	case "validation":
		if err := loopValidation(h, &report, *local, exe); err != nil {
			return LoopReport{}, err
		}
	case "feedback":
		if err := loopFeedback(h, &report, *local, exe); err != nil {
			return LoopReport{}, err
		}
	case "protected":
		if err := loopProtected(h, &report, *local, exe, worker); err != nil {
			return LoopReport{}, err
		}
	case "holdout":
		if err := loopHoldout(h, &report, *local, exe, pair.Reference, worker); err != nil {
			return LoopReport{}, err
		}
	default:
		if err := loopHoldoutErrors(h, &report, *local, exe); err != nil {
			return LoopReport{}, err
		}
	}
	return report, nil
}

func loopCheckWorker(h *Host, args []string) byte {
	if len(args) < 2 || args[0] != "--loop-check-worker" {
		return 2
	}
	if args[1] == "mutate" && len(args) == 3 {
		allowed := []string{"README.md", "created.txt", "docs/data.txt", "package.json", "tsconfig.json"}
		if !slices.Contains(allowed, args[2]) {
			return 2
		}
		if err := h.Fs.WriteText(args[2], "fixture change"); err != nil {
			switch err.(type) {
			case sys.IoError:
				return 2
			default:
				panic("unreachable")
			}
		}
		return 0
	}
	if args[1] == "suite" {
		found := h.Env.Var("DEEPMODEBOT_HOLDOUT_DIR")
		if found == nil {
			return 2
		}
		holdout := *found
		found2 := h.Env.Var("DEEPMODEBOT_HOLDOUT_RESULT")
		if found2 == nil {
			return 2
		}
		output := *found2
		label, err := h.Fs.ReadText(join(holdout, "label.txt"))
		if err != nil {
			return 2
		}
		if label != "Notes\n" {
			return 2
		}
		result, err := h.Fs.ReadText("result.json")
		if err != nil {
			return 2
		}
		if _, err := jsonx.Parse(result); err != nil {
			return 2
		}
		if err := h.Fs.WriteText(output, result); err != nil {
			switch err.(type) {
			case sys.IoError:
				return 2
			default:
				panic("unreachable")
			}
		}
		return 0
	}
	return 2
}

func loopCheckSuite(h *Host, pair Pair, base, program string) error {
	tools, err := fixture(h, base, "loop-tools")
	if err != nil {
		return err
	}
	worker := join(tools, "loop-worker"+sys.ExeSuffix)
	if err := stageWorker(h, program, worker); err != nil {
		return err
	}
	for _, label := range []string{"status", "validation", "feedback", "protected", "holdout", "holdout-errors"} {
		referenceLocal, err := boardFixture(h, base, label)
		if err != nil {
			return err
		}
		home := referenceLocal.Home
		reference, err := loopCheckScenario(h, &referenceLocal, pair, false, worker, label)
		if err != nil {
			return err
		}
		if err := h.Fs.Rename(home, home+"-reference"); err != nil {
			return err
		}
		candidateLocal, err := boardFixture(h, base, label)
		if err != nil {
			return err
		}
		candidate, err := loopCheckScenario(h, &candidateLocal, pair, true, worker, label)
		if err != nil {
			return err
		}
		if err := compareLoopRecords(label, reference.Records, candidate.Records); err != nil {
			return err
		}
		if label == "feedback" {
			if err := loopIncomplete(h, candidateLocal, pair.Candidate); err != nil {
				return err
			}
		}
		if label == "status" {
			if err := loopUnbound(h, candidateLocal, pair.Candidate); err != nil {
				return err
			}
		}
		if err := h.Stdio.Write([]byte("ok: loop checks " + label + "\n")); err != nil {
			return err
		}
	}
	return nil
}
