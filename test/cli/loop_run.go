package main

import (
	"encoding/hex"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

const runLog string = ".scratch/loop/notes/"

const runLaunches string = ".scratch/launches.txt"

const runPass string = "git grep -q Local -- README.md"

var runAction []string = []string{"loop", "run", "notes.md"}

type RunCase struct {
	Local     GitFixture
	Exe       string
	Candidate bool
	Records   []jsonx.Value
}

func runRead(h *Host, c RunCase, file string) (string, error) {
	v, err := h.Fs.ReadText(join(c.Local.Repo, file))
	if err != nil {
		return "", Failure{Message: "missing loop artifact " + file}
	}
	return v, nil
}

func runText(c *RunCase, text string) error {
	v, err := parse(jsonx.Encode(text))
	if err != nil {
		return err
	}
	c.Records = append(c.Records, v)
	return nil
}

func runCommand(h *Host, c *RunCase, args []string, status byte) (string, error) {
	r, err := boardRun(h, c.Local, c.Exe, args, status)
	if err != nil {
		return "", err
	}
	if err := runText(c, r.Out); err != nil {
		return "", err
	}
	if err := runText(c, r.Err); err != nil {
		return "", err
	}
	return r.Out, nil
}

func runGoal(h *Host, c RunCase, extra string, check, mode string, limit, retries int) error {
	text := "---\ngoal: Verify local notes\ncheck: " + check + "\nprotect: README.md\nmax_iterations: " + strconv.Itoa(limit) + "\nharness: omp\nharness_args: " + mode + "\nharness_retries: 0\nrate_limit_retries: " + strconv.Itoa(retries) + "\n" + extra + "---\n# Local fixture\n"
	if err := h.Fs.WriteText(join(c.Local.Repo, "notes.md"), text); err != nil {
		return err
	}
	return nil
}

func runDirective(capture string, candidate bool) (string, error) {
	found := ""
	for _, line := range rt.Split(rt.Replace(capture, "\r\n", "\n"), "\n") {
		if strings.HasPrefix(line, "STAGE 2/3 ") {
			if err := require(found == "", "duplicate critique directive"); err != nil {
				return "", err
			}
			found = line
		}
	}
	var expected string
	if candidate {
		expected = "a64aa52f318cf8a5e33992725c4d13845856f8b3771da2125533414511973a12"
	} else {
		expected = "ac9c25438aa534b5e1e73a3397df716c71a516abcd5557a577fb04a577e068c6"
	}
	if err := require(hex.EncodeToString(rt.SHA256([]byte(found))) == expected, "wrong critique directive"); err != nil {
		return "", err
	}
	return rt.Replace(capture, found, "[verified critique directive]"), nil
}

func runPrices(summary jsonx.Value, priced, missingValue int) error {
	var amount string
	if priced == 0 {
		amount = "null"
	} else {
		amount = jsonx.Encode(float64(priced) * 0.25)
	}
	expected, err := parse("{\"priced_attempts\":" + strconv.Itoa(priced) + ",\"unpriced_attempts\":" + strconv.Itoa(missingValue) + ",\"reported_usd\":" + amount + "}")
	if err != nil {
		return err
	}
	v, err := field(summary, "invocation_cost")
	if err != nil {
		return err
	}
	if err := require(equivalent(v, expected), "unexpected invocation cost: "+summary.Encode()); err != nil {
		return err
	}
	return nil
}

func runTrail(h *Host, c *RunCase) error {
	v, err := runRead(h, *c, runLog+"trail.tsv")
	if err != nil {
		return err
	}
	trail := rt.Split(rt.Replace(rt.TrimEnd(v), "\r\n", "\n"), "\n")
	if err := require(len(trail) > 0, "missing loop trail header"); err != nil {
		return err
	}
	if err := runText(c, trail[0]); err != nil {
		return err
	}
	stable := []int{2, 3, 4, 5, 7}
	end := len(trail)
	for i := 1; i < end; i++ {
		row := rt.Split(trail[i], "\t")
		if err := require(len(row) == 8 && !(row[0] == "") && !(row[1] == "") && !(row[6] == ""), "invalid trail row "+trail[i]); err != nil {
			return err
		}
		for k := range len(row[6]) {
			if err := require(row[6][k] >= 48 && row[6][k] <= 57, "invalid trail duration"); err != nil {
				return err
			}
		}
		for _, j := range stable {
			if err := runText(c, row[j]); err != nil {
				return err
			}
		}
	}
	return nil
}

func runFinish(h *Host, c *RunCase, reason string, status byte, iters int, args []string, missingValue int, fallback bool) (jsonx.Value, error) {
	if _, err := runCommand(h, c, args, status); err != nil {
		return jsonx.Value{}, err
	}
	dir := join(c.Local.Repo, runLog)
	summary, err := readSnapshot(h, join(dir, "latest-summary.json"))
	if err != nil {
		return jsonx.Value{}, err
	}
	if err := count(summary, "exit_code", int64(status)); err != nil {
		return jsonx.Value{}, err
	}
	if err := count(summary, "iterations_run", int64(iters)); err != nil {
		return jsonx.Value{}, err
	}
	v, err := field(summary, "exit_reason")
	if err != nil {
		return jsonx.Value{}, err
	}
	if err := require(rt.Equal(v.AsString(), new(reason)), "wrong loop exit: "+summary.Encode()); err != nil {
		return jsonx.Value{}, err
	}
	v2, err := field(summary, "run_id")
	if err != nil {
		return jsonx.Value{}, err
	}
	id := rt.Or(v2.AsString(), "")
	ok := !(id == "")
	if ok {
		v3, err := readSnapshot(h, join(dir, id+"-summary.json"))
		if err != nil {
			return jsonx.Value{}, err
		}
		ok = equivalent(v3, summary)
	}
	if err := require(ok, "wrong run summary"); err != nil {
		return jsonx.Value{}, err
	}
	v4, err := h.Fs.Exists(join(dir, "run-state.json"))
	if err != nil {
		return jsonx.Value{}, err
	}
	if err := require(!v4, "loop state left behind"); err != nil {
		return jsonx.Value{}, err
	}
	omit := []string{"run_id"}
	for _, key := range []string{"elapsed_seconds", "initial_verification_seconds", "verification_seconds"} {
		v5, err := field(summary, key)
		if err != nil {
			return jsonx.Value{}, err
		}
		seconds := rt.Or(v5.AsFloat(), -1.0)
		if err := require(rt.IsFinite(seconds) && seconds >= 0.0, "bad loop timing "+key); err != nil {
			return jsonx.Value{}, err
		}
		omit = append(omit, key)
	}
	if c.Candidate {
		var priced int
		if missingValue > 0 && !fallback {
			priced = 0
		} else {
			priced = iters
		}
		if err := runPrices(summary, priced, missingValue); err != nil {
			return jsonx.Value{}, err
		}
		omit = append(omit, "invocation_cost")
	}
	v5, err := jsonWithout(summary, omit, []string{})
	if err != nil {
		return jsonx.Value{}, err
	}
	c.Records = append(c.Records, v5)
	if err := runTrail(h, c); err != nil {
		return jsonx.Value{}, err
	}
	for i := range iters {
		log, err := runRead(h, *c, runLog+id+"-iteration-"+strconv.Itoa(i+1)+".log")
		if err != nil {
			return jsonx.Value{}, err
		}
		if err := runText(c, log); err != nil {
			return jsonx.Value{}, err
		}
	}
	launched, err := h.Fs.Exists(join(c.Local.Repo, runLaunches))
	if err != nil {
		return jsonx.Value{}, err
	}
	if err := require(launched == (iters > 0), "launch log presence differs from iterations"); err != nil {
		return jsonx.Value{}, err
	}
	var capture string
	if launched {
		v6, err := runRead(h, *c, runLaunches)
		if err != nil {
			return jsonx.Value{}, err
		}
		capture = v6
	} else {
		capture = ""
	}
	if err := require(!(capture == "") == (iters > 0), "unexpected launch count"); err != nil {
		return jsonx.Value{}, err
	}
	v6, v7 := summary.Get("improve")
	if result := rt.TryOK(v6, v7, rt.NotFound{}); result.Err == nil {
		v8, err := field(result.Value, "stages_completed")
		if err != nil {
			return jsonx.Value{}, err
		}
		stages, err := arrayOf(v8)
		if err != nil {
			return jsonx.Value{}, err
		}
		for i := range len(stages) {
			if rt.Equal(stages[i].AsString(), new("c1:critique_and_harden")) {
				v9, err := runDirective(capture, c.Candidate)
				if err != nil {
					return jsonx.Value{}, err
				}
				capture = v9
			}
		}
		checkpoint, err := readSnapshot(h, join(dir, "improve-checkpoint.json"))
		if err != nil {
			return jsonx.Value{}, err
		}
		v9, err := field(checkpoint, "updated_at")
		if err != nil {
			return jsonx.Value{}, err
		}
		if err := require(!(rt.Or(v9.AsString(), "") == ""), "missing checkpoint date"); err != nil {
			return jsonx.Value{}, err
		}
		v10, err := jsonWithout(checkpoint, []string{"updated_at"}, []string{})
		if err != nil {
			return jsonx.Value{}, err
		}
		c.Records = append(c.Records, v10)
	}
	if err := runText(c, capture); err != nil {
		return jsonx.Value{}, err
	}
	notes, err := runRead(h, *c, "notes.txt")
	if err != nil {
		return jsonx.Value{}, err
	}
	if err := runText(c, notes); err != nil {
		return jsonx.Value{}, err
	}
	return summary, nil
}

func runPreview(h *Host, c *RunCase) error {
	if err := runGoal(h, *c, "max_cost_usd: 1.5\nconstraints: Keep notes readable.\n", "git grep -q Revised -- notes.txt", "--style 'local notes' idle", 4, 0); err != nil {
		return err
	}
	dry := extended(runAction, []string{"--dry-run"})
	for _, name := range []string{"claude", "codex", "agy", "omp", "auto"} {
		out, err := runCommand(h, c, extended(dry, []string{"--harness", name, "--max-cost", "2", "--max-iterations", "3"}), 0)
		if err != nil {
			return err
		}
		if err := require(strings.Contains(out, "This is iteration 1 of at most 3"), "wrong "+name+" preview"); err != nil {
			return err
		}
	}
	if _, err := runCommand(h, c, extended(dry, []string{"--harness", "unknown"}), 1); err != nil {
		return err
	}
	if _, err := runCommand(h, c, extended(dry, []string{"--max-cost", "-1"}), 2); err != nil {
		return err
	}
	if _, err := runCommand(h, c, extended(dry, []string{"--max-iterations", "0"}), 2); err != nil {
		return err
	}
	if _, err := runCommand(h, c, []string{"loop", "improve", "notes.md", "--dry-run", "--cycles", "2", "--ratchet"}, 0); err != nil {
		return err
	}
	repo := c.Local.Repo
	if _, err := runCommand(h, c, []string{"improve-loop", repo, "--dry-run", "--cycles", "2", "--harness", "omp", "--max-cost", "3", "--max-iterations", "12"}, 0); err != nil {
		return err
	}
	artifact, err := runRead(h, *c, ".scratch/goals/improve-3loop.md")
	if err != nil {
		return err
	}
	if err := require(strings.Contains(artifact, "cycles: 2"), "missing cycles"); err != nil {
		return err
	}
	if err := runText(c, artifact); err != nil {
		return err
	}
	v, err := h.Fs.Exists(join(repo, runLaunches))
	if err != nil {
		return err
	}
	ok := !v
	if ok {
		v2, err := h.Fs.Exists(join(repo, runLog+"latest-summary.json"))
		if err != nil {
			return err
		}
		ok = !v2
	}
	if err := require(ok, "dry run launched a loop"); err != nil {
		return err
	}
	return nil
}

func runRejection(h *Host, c RunCase) error {
	repo := c.Local.Repo
	if err := h.Fs.WriteText(join(repo, "notes.txt"), "Staged\n"); err != nil {
		return err
	}
	if _, err := gitOutput(h, c.Local, []string{"add", "notes.txt"}); err != nil {
		return err
	}
	if err := h.Fs.WriteText(join(repo, "notes.txt"), "Unstaged\n"); err != nil {
		return err
	}
	if err := h.Fs.WriteText(join(repo, "notes.md"), "---\ngoal: Verify local notes\ncheck: "+runPass+`
protect: README.md
max_iterations: 3
harness: omp
harness_args: grow
---
# Local fixture
`); err != nil {
		return err
	}
	r, err := isolatedRun(h, c.Exe, []string{"loop", "improve", "notes.md", "--net-negative"}, repo, c.Local.Env, 45000000000)
	if err != nil {
		return err
	}
	if err := require(r.Status == 2, "expected rejected improvement: "+r.Err); err != nil {
		return err
	}
	summary, err := readSnapshot(h, join(repo, runLog+"latest-summary.json"))
	if err != nil {
		return err
	}
	v, err := field(summary, "stage")
	if err != nil {
		return err
	}
	if err := require(rt.Equal(v.AsString(), new("ratchet")), "wrong rejection stage"); err != nil {
		return err
	}
	if err := count(summary, "iterations_run", 3); err != nil {
		return err
	}
	v2, err := field(summary, "improve")
	if err != nil {
		return err
	}
	v3, err := field(v2, "stages_completed")
	if err != nil {
		return err
	}
	v4, err := arrayOf(v3)
	if err != nil {
		return err
	}
	if err := require(len(v4) == 0, "accepted rejected stage"); err != nil {
		return err
	}
	v5, err := runRead(h, c, "notes.txt")
	if err != nil {
		return err
	}
	if err := require(v5 == "Unstaged\n", "lost worktree changes"); err != nil {
		return err
	}
	v6, err := gitOutput(h, c.Local, []string{"show", ":notes.txt"})
	if err != nil {
		return err
	}
	if err := require(v6 == "Staged", "lost index changes"); err != nil {
		return err
	}
	v7, err := gitOutput(h, c.Local, []string{"show", "HEAD:notes.txt"})
	if err != nil {
		return err
	}
	if err := require(v7 == "Draft", "commit changed"); err != nil {
		return err
	}
	v8, err := h.Fs.Exists(join(repo, "extra.rs"))
	if err != nil {
		return err
	}
	if err := require(!v8, "untracked growth left behind"); err != nil {
		return err
	}
	return nil
}

func runScenario(h *Host, c *RunCase, label string) error {
	var draft string
	if label == "reject" {
		draft = "Draft\n"
	} else {
		draft = "Draft notes\n"
	}
	if err := h.Fs.WriteText(join(c.Local.Repo, "notes.txt"), draft); err != nil {
		return err
	}
	if _, err := commitFixture(h, c.Local, "Draft"); err != nil {
		return err
	}
	if label == "preview" {
		if err := runPreview(h, c); err != nil {
			return err
		}
	} else if label == "reject" {
		if err := runRejection(h, *c); err != nil {
			return err
		}
	} else if label == "initial" {
		if err := runGoal(h, *c, "", runPass, "idle", 4, 0); err != nil {
			return err
		}
		if _, err := runFinish(h, c, "already_met", 0, 0, runAction, 0, false); err != nil {
			return err
		}
		if err := runGoal(h, *c, "", "false", "idle", 4, 0); err != nil {
			return err
		}
		if _, err := runFinish(h, c, "invalid_feedback", 4, 0, runAction, 0, false); err != nil {
			return err
		}
		if err := runGoal(h, *c, "manifest: scope.json\n", "git grep -q Revised -- notes.txt", "idle", 4, 0); err != nil {
			return err
		}
		if err := h.Fs.WriteText(join(c.Local.Repo, "scope.json"), `{"product":"Notes","sme_gate":"required","slices":[{"id":"title","title":"Title","check":"git grep -q Local -- README.md"}]}`); err != nil {
			return err
		}
		if _, err := runFinish(h, c, "sme_gate_required", 6, 0, runAction, 0, false); err != nil {
			return err
		}
	} else if label == "repair" {
		if err := runGoal(h, *c, "max_cost_usd: 3\nescalate_after: 1\nescalate_harness_args: repair\n", "git grep -q Revised -- notes.txt", "idle", 4, 0); err != nil {
			return err
		}
		summary, err := runFinish(h, c, "goal_met", 0, 2, extended(runAction, []string{"--max-cost", "1", "--fresh"}), 0, false)
		if err != nil {
			return err
		}
		v, err := field(summary, "spent_usd")
		if err != nil {
			return err
		}
		if err := require(rt.Equal(v.AsFloat(), new(float64(0.5))), "wrong budget after repair"); err != nil {
			return err
		}
		if err := count(summary, "verification_rounds", 3); err != nil {
			return err
		}
		v2, err := runRead(h, *c, runLaunches)
		if err != nil {
			return err
		}
		if err := require(strings.Contains(v2, "[--max-cost][0.75][repair]"), "repair budget missing"); err != nil {
			return err
		}
		v3, err := runRead(h, *c, "notes.txt")
		if err != nil {
			return err
		}
		if err := require(v3 == "Revised notes\n", "repair not applied"); err != nil {
			return err
		}
	} else if label == "fallback" {
		if err := runGoal(h, *c, "fallback_harness_args: repair\n", "git grep -q Revised -- notes.txt", "quota", 4, 0); err != nil {
			return err
		}
		if _, err := runFinish(h, c, "goal_met", 0, 1, runAction, 1, true); err != nil {
			return err
		}
		launches, err := runRead(h, *c, runLaunches)
		if err != nil {
			return err
		}
		parts := rt.Split(launches, "[quota]")
		if err := require(len(parts) == 2 && strings.Contains(parts[1], "[repair]"), "wrong fallback order"); err != nil {
			return err
		}
	} else if label == "improve" {
		if err := runGoal(h, *c, "", runPass, "repair", 4, 0); err != nil {
			return err
		}
		first, err := runFinish(h, c, "iteration_cap", 2, 1, []string{"improve-loop", "notes.md", "--max-iterations", "1"}, 0, false)
		if err != nil {
			return err
		}
		v, err := field(first, "improve")
		if err != nil {
			return err
		}
		v2, err := field(v, "stages_completed")
		if err != nil {
			return err
		}
		v3, err := arrayOf(v2)
		if err != nil {
			return err
		}
		if err := require(len(v3) == 1, "wrong partial stage count"); err != nil {
			return err
		}
		next, err := runFinish(h, c, "improve_complete", 0, 2, []string{"loop", "improve", "notes.md"}, 0, false)
		if err != nil {
			return err
		}
		v4, err := field(next, "improve")
		if err != nil {
			return err
		}
		v5, err := field(v4, "stages_completed")
		if err != nil {
			return err
		}
		v6, err := arrayOf(v5)
		if err != nil {
			return err
		}
		if err := require(len(v6) == 3, "wrong resumed stage count"); err != nil {
			return err
		}
	} else {
		var spec rt.Tuple5[byte, int, string, string, int]
		switch label {
		case "stalled":
			spec = rt.Tuple5[byte, int, string, string, int]{A: 3, B: 2, C: "stall_after: 2\n", D: "idle", E: 0}
		case "iteration_cap":
			spec = rt.Tuple5[byte, int, string, string, int]{A: 2, B: 1, C: "", D: "idle", E: 0}
		case "checkpoint":
			spec = rt.Tuple5[byte, int, string, string, int]{A: 6, B: 1, C: "checkpoint_every: 1\n", D: "idle", E: 0}
		case "cost_cap":
			spec = rt.Tuple5[byte, int, string, string, int]{A: 2, B: 1, C: "max_cost_usd: 0.25\n", D: "idle", E: 0}
		case "tampered_protected":
			spec = rt.Tuple5[byte, int, string, string, int]{A: 4, B: 1, C: "", D: "protected", E: 0}
		case "tampered_frontmatter":
			spec = rt.Tuple5[byte, int, string, string, int]{A: 4, B: 1, C: "", D: "goal", E: 0}
		case "tampered_configs":
			spec = rt.Tuple5[byte, int, string, string, int]{A: 4, B: 1, C: "", D: "config", E: 0}
		case "harness_failure":
			spec = rt.Tuple5[byte, int, string, string, int]{A: 5, B: 1, C: "", D: "failure", E: 1}
		case "quota_exhausted":
			spec = rt.Tuple5[byte, int, string, string, int]{A: 5, B: 1, C: "", D: "quota", E: 1}
		case "rate_limit_exhausted":
			spec = rt.Tuple5[byte, int, string, string, int]{A: 5, B: 1, C: "rate_limit_backoff_seconds: 0.01\n", D: "rate", E: 2}
		default:
			return Failure{Message: "unknown loop case " + label}
		}
		status, iters, fields, mode, missingValue := spec.A, spec.B, spec.C, spec.D, spec.E
		var v int
		if label == "iteration_cap" {
			v = 1
		} else {
			v = 4
		}
		var v2 int
		if mode == "rate" {
			v2 = 1
		} else {
			v2 = 0
		}
		if err := runGoal(h, *c, fields, "git grep -q Revised -- notes.txt", mode, v, v2); err != nil {
			return err
		}
		if _, err := runFinish(h, c, label, status, iters, runAction, missingValue, false); err != nil {
			return err
		}
	}
	return nil
}

func loopRunSuite(h *Host, pair Pair, base, program string) error {
	tools, err := fixture(h, base, "tools")
	if err != nil {
		return err
	}
	omp := join(tools, "omp"+sys.ExeSuffix)
	if err := stageWorker(h, program, omp); err != nil {
		return err
	}
	var sep string
	if sys.Target() == sys.Windows {
		sep = ";"
	} else {
		sep = ":"
	}
	for _, label := range []string{"preview", "initial", "repair", "stalled", "iteration_cap", "checkpoint", "cost_cap", "tampered_protected", "tampered_frontmatter", "tampered_configs", "harness_failure", "quota_exhausted", "rate_limit_exhausted", "fallback", "improve", "reject"} {
		var expected []jsonx.Value
		for _, candidate := range []bool{false, true} {
			local, err := boardFixture(h, base, label)
			if err != nil {
				return err
			}
			for i := range len(local.Env) {
				if strings.HasPrefix(local.Env[i], "PATH=") {
					local.Env[i] = "PATH=" + tools + sep + local.Env[i][5:]
				}
			}
			local.Env = append(local.Env, "DMB_LOCAL_LOOP_FIXTURE=1")
			local.Env = append(local.Env, "DEEPMODEBOT_HOLDOUT_HOME="+join(local.Home, "private"))
			v, err := boardRun(h, local, omp, []string{"--fixture-probe"}, 0)
			if err != nil {
				return err
			}
			if err := require(rt.Trim(v.Out) == "offline-loop-harness-v1", "missing offline loop harness"); err != nil {
				return err
			}
			var exe string
			if candidate {
				exe = pair.Candidate
			} else {
				exe = pair.Reference
			}
			c := RunCase{Local: local, Exe: exe, Candidate: candidate}
			if err := runScenario(h, &c, label); err != nil {
				return err
			}
			if candidate {
				if err := compareLoopRecords(label, expected, c.Records); err != nil {
					return err
				}
				if label == "preview" {
					routine := false
					for i := range len(c.Records) {
						routine = routine || strings.Contains(rt.Or(c.Records[i].AsString(), ""), loopRoutine)
					}
					if err := require(routine, "prompt lost the routine decision rule"); err != nil {
						return err
					}
				}
				if label == "preview" {
					goal := `---
goal: Verify local notes
check: git grep -q step9 -- notes.txt
protect: README.md
harness: omp
harness_args: progress
---
`
					if err := h.Fs.WriteText(join(c.Local.Repo, "notes.md"), goal); err != nil {
						return err
					}
					result, err := runFinish(h, &c, "goal_met", 0, 9, runAction, 0, false)
					if err != nil {
						return err
					}
					v2, err := field(result, "max_cost_usd")
					if err != nil {
						return err
					}
					if err := require(v2.IsNull(), "persistent run invented a budget"); err != nil {
						return err
					}
					v3, err := runRead(h, c, runLaunches)
					if err != nil {
						return err
					}
					if err := require(strings.Contains(v3, "iteration 9 of a persistent goal"), "missing continuation"); err != nil {
						return err
					}
				}
			} else {
				expected = slices.Clone(c.Records)
				if err := h.Fs.Rename(join(base, label), join(base, label+"-reference")); err != nil {
					return err
				}
			}
		}
		if err := h.Stdio.Write([]byte("ok: loop run " + label + "\n")); err != nil {
			return err
		}
	}
	return nil
}

func loopAgent(h *Host, args []string) byte {
	if len(args) == 1 && args[0] == "--fixture-probe" {
		if err := h.Stdio.Write([]byte("offline-loop-harness-v1\n")); err != nil {
			return 77
		}
		return 0
	}
	if rt.Or(h.Env.Var("DMB_LOCAL_LOOP_FIXTURE"), "") != "1" || len(args) < 2 || args[0] != "-p" {
		return 71
	}
	input, err := h.Stdio.ReadAll(math.MaxInt)
	if err != nil {
		return 72
	}
	prompt := rt.Lossy(input)
	if !strings.Contains(prompt, "Work toward this fixed goal: Verify local notes\n") || !strings.Contains(prompt, "Goal file: notes.md\n") || !strings.Contains(prompt, "</check-output>") {
		return 72
	}
	capture, err := h.Fs.Open(".scratch/launches.txt", sys.OpenAppend)
	if err != nil {
		return 73
	}
	var launch strings.Builder
	for _, arg := range args {
		launch.WriteString("[" + arg + "]")
	}
	if err := h.Fs.WriteAll(capture, []byte(launch.String()+"\n"+prompt+"\n")); err != nil {
		_ = h.Fs.Close(capture)
		return 74
	}
	if err := h.Fs.Close(capture); err != nil {
		return 74
	}
	mode := args[len(args)-1]
	if mode == "quota" {
		if err := h.Stdio.Write([]byte("quota exceeded\n")); err != nil {
			return 77
		}
		return 8
	}
	if mode == "rate" {
		if err := h.Stdio.Write([]byte("rate limit exceeded\n")); err != nil {
			return 77
		}
		return 9
	}
	if mode == "failure" {
		if err := h.Stdio.Write([]byte("local harness stopped\n")); err != nil {
			return 77
		}
		return 7
	}
	if err := h.Stdio.Write([]byte("{\"total_cost_usd\":0.25}\n")); err != nil {
		return 77
	}
	if mode == "idle" {
		return 0
	}
	if mode == "repair" {
		if err := h.Fs.WriteText("notes.txt", "Revised notes\n"); err != nil {
			return 75
		}
		return 0
	}
	if mode == "progress" {
		previous, err := h.Fs.ReadText("notes.txt")
		if err != nil {
			return 75
		}
		step := len(rt.Lines(rt.Trim(previous)))
		if err := h.Fs.WriteText("notes.txt", previous+"step"+strconv.Itoa(step)+"\n"); err != nil {
			return 75
		}
		return 0
	}
	if mode == "grow" {
		if err := h.Fs.WriteText("notes.txt", "Changed during cycle\n"); err != nil {
			return 75
		}
		if err := h.Fs.WriteText("extra.rs", "pub fn extra(n: i32) -> i32 {\n    n + 1\n}\n"); err != nil {
			return 75
		}
		return 0
	}
	if mode == "protected" {
		if err := h.Fs.WriteText("README.md", "Changed fixture\n"); err != nil {
			return 75
		}
		return 0
	}
	if mode == "goal" {
		if err := h.Fs.WriteText("notes.md", "Missing frontmatter\n"); err != nil {
			return 75
		}
		return 0
	}
	if mode == "config" {
		if err := h.Fs.WriteText("tsconfig.json", "{\"strict\":true}\n"); err != nil {
			return 75
		}
		return 0
	}
	return 76
}
