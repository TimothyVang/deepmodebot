package main

import (
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type ControlCase struct {
	Local GitFixture
	Exe   string
}

type Controls struct {
	Reference ControlCase
	Candidate ControlCase
}

type Evidence struct {
	Command jsonx.Value
	Out     string
	Err     string
}

func controls(h *Host, pair Pair, base, label string) (Controls, error) {
	v, err := boardFixture(h, base, label+"-reference")
	if err != nil {
		return Controls{}, err
	}
	v3 := ControlCase{Local: v, Exe: pair.Reference}
	v2, err := boardFixture(h, base, label+"-candidate")
	if err != nil {
		return Controls{}, err
	}
	return Controls{Reference: v3, Candidate: ControlCase{Local: v2, Exe: pair.Candidate}}, nil
}

func cleanControl(text, repo string) string {
	encoded := jsonx.Encode(repo)
	return rt.Replace(rt.Replace(text, encoded[1:len(encoded)-1], "ROOT"), repo, "ROOT")
}

func controlRun(h *Host, c ControlCase, args []string, status byte, input string) (Ran, error) {
	r, err := inputRun(h, c.Local, c.Exe, extended([]string{"verify-control"}, args), input, 20000000000)
	if err != nil {
		return Ran{}, err
	}
	if err := require(r.Status == status, jsonx.Encode(args)+" expected "+strconv.Itoa(int(status))+", got "+strconv.Itoa(int(r.Status))+": "+r.Err+" "+r.Out); err != nil {
		return Ran{}, err
	}
	if !(r.Out == "") {
		if _, err := parse(r.Out); err != nil {
			return Ran{}, err
		}
	}
	return Ran{Status: r.Status, Out: cleanControl(r.Out, c.Local.Repo), Err: cleanControl(r.Err, c.Local.Repo)}, nil
}

func controlBoth(h *Host, c Controls, args []string, status byte, input string) (string, error) {
	expected, err := controlRun(h, c.Reference, args, status, input)
	if err != nil {
		return "", err
	}
	v2 := jsonx.Encode(args)
	v, err := controlRun(h, c.Candidate, args, status, input)
	if err != nil {
		return "", err
	}
	if err := same(v2, v, expected); err != nil {
		return "", err
	}
	return expected.Out, nil
}

func evidenceFile(h *Host, local GitFixture, id, name string) (string, error) {
	path := join(local.Repo, ".scratch/evidence/"+id+"/"+name)
	text, err := h.Fs.ReadText(path)
	if err != nil {
		return "", Failure{Message: "missing evidence " + path}
	}
	return cleanControl(text, local.Repo), nil
}

func evidence(h *Host, c ControlCase, id string, status byte) (Evidence, error) {
	v, err := evidenceFile(h, c.Local, id, "result.json")
	if err != nil {
		return Evidence{}, err
	}
	result, err := parse(v)
	if err != nil {
		return Evidence{}, err
	}
	v2, err := parse("{\"exit\":" + strconv.Itoa(int(status)) + "}")
	if err != nil {
		return Evidence{}, err
	}
	if err := require(equivalent(result, v2), "wrong "+id+" evidence: "+result.Encode()); err != nil {
		return Evidence{}, err
	}
	v3, err := evidenceFile(h, c.Local, id, "command.json")
	if err != nil {
		return Evidence{}, err
	}
	v4, err := parse(v3)
	if err != nil {
		return Evidence{}, err
	}
	v5, err := evidenceFile(h, c.Local, id, "stdout.txt")
	if err != nil {
		return Evidence{}, err
	}
	v6, err := evidenceFile(h, c.Local, id, "stderr.txt")
	if err != nil {
		return Evidence{}, err
	}
	return Evidence{Command: v4, Out: v5, Err: v6}, nil
}

func bothEvidence(h *Host, c Controls, id string, status byte) (Evidence, error) {
	expected, err := evidence(h, c.Reference, id, status)
	if err != nil {
		return Evidence{}, err
	}
	actual, err := evidence(h, c.Candidate, id, status)
	if err != nil {
		return Evidence{}, err
	}
	if err := require(equivalent(expected.Command, actual.Command) && expected.Out == actual.Out && expected.Err == actual.Err, id+" evidence differs"); err != nil {
		return Evidence{}, err
	}
	return expected, nil
}

func controlChecks(h *Host, c Controls) error {
	invalid := [][]string{[]string{"run"}, []string{"run", "--id", "../outside"}, []string{"run", "--id", "demo", "check", "--", "oops"}, []string{"run", "--root", "--id", "demo"}, []string{"run", "--id", "demo", "unknown"}, []string{"impact-grade", "--root"}}
	for _, args := range invalid {
		if _, err := controlBoth(h, c, args, 2, ""); err != nil {
			return err
		}
	}
	check := []string{"run", "--id", "demo", "--root", "."}
	v, err := controlBoth(h, c, check, 0, "")
	if err != nil {
		return err
	}
	v2, err := parse(v)
	if err != nil {
		return err
	}
	if err := count(v2, "exit", 0); err != nil {
		return err
	}
	saved, err := bothEvidence(h, c, "demo", 0)
	if err != nil {
		return err
	}
	v3, err := parse(saved.Out)
	if err != nil {
		return err
	}
	v4, err := field(v3, "ok")
	if err != nil {
		return err
	}
	if err := require(rt.Equal(v4.AsBool(), new(true)), "default evidence check failed"); err != nil {
		return err
	}
	if _, err := controlBoth(h, c, check, 1, ""); err != nil {
		return err
	}
	after, err := bothEvidence(h, c, "demo", 0)
	if err != nil {
		return err
	}
	if err := require(equivalent(saved.Command, after.Command) && saved.Out == after.Out && saved.Err == after.Err, "reused evidence changed"); err != nil {
		return err
	}
	return nil
}

func controlEval(h *Host, c Controls) error {
	args := []string{"run", "impact", "--root", ".", "--id"}
	if _, err := controlBoth(h, c, extended(args, []string{"valid", "--", "calibration"}), 0, "[]"); err != nil {
		return err
	}
	v, err := bothEvidence(h, c, "valid", 0)
	if err != nil {
		return err
	}
	v2, err := parse(v.Out)
	if err != nil {
		return err
	}
	if err := count(v2, "assigned", 0); err != nil {
		return err
	}
	if _, err := controlBoth(h, c, extended(args, []string{"invalid", "--", "grade", "unexpected"}), 2, ""); err != nil {
		return err
	}
	v3, err := bothEvidence(h, c, "invalid", 2)
	if err != nil {
		return err
	}
	if err := require(strings.Contains(v3.Err, "grading packet"), "missing grading packet error"); err != nil {
		return err
	}
	if _, err := controlBoth(h, c, extended(args, []string{"scheduler", "--", "scheduler", "validate-limits"}), 2, "{}"); err != nil {
		return err
	}
	v4, err := bothEvidence(h, c, "scheduler", 2)
	if err != nil {
		return err
	}
	argv, err := arrayOf(v4.Command)
	if err != nil {
		return err
	}
	if err := require(len(argv) > 2 && rt.Equal(argv[2].AsString(), new("impact-schedule")), "wrong scheduler command"); err != nil {
		return err
	}
	return nil
}

func controlHelp(h *Host, c Controls, action string) error {
	if _, err := controlRun(h, c.Reference, []string{"run", "--id", "missing", "impact", "--", action, "--help"}, 2, ""); err != nil {
		return err
	}
	missingValue, err := evidence(h, c.Reference, "missing", 2)
	if err != nil {
		return err
	}
	original, err := arrayOf(missingValue.Command)
	if err != nil {
		return err
	}
	if err := require(strings.Contains(missingValue.Err, "target runner script not found") && len(original) > 0 && strings.HasSuffix(rt.Replace(rt.Or(original[0].AsString(), ""), "\\", "/"), "evals/impact/run.py"), "unexpected reference runner"); err != nil {
		return err
	}
	contracts := action == "contracts"
	var id string
	if contracts {
		id = "native"
	} else {
		id = "unknown"
	}
	var status byte
	if contracts {
		status = 0
	} else {
		status = 2
	}
	result, err := controlRun(h, c.Candidate, []string{"run", "--id", id, "impact", "--", action, "--help"}, status, "")
	if err != nil {
		return err
	}
	saved, err := evidence(h, c.Candidate, id, status)
	if err != nil {
		return err
	}
	args, err := arrayOf(saved.Command)
	if err != nil {
		return err
	}
	n := len(args)
	if err := require(n >= 4 && rt.Equal(args[0].AsString(), new("dmb")) && rt.Equal(args[n-3].AsString(), new("--")) && rt.Equal(args[n-2].AsString(), new(action)) && rt.Equal(args[n-1].AsString(), new("--help")), "wrong native help command"); err != nil {
		return err
	}
	if contracts {
		v, err := parse(result.Out)
		if err != nil {
			return err
		}
		if err := count(v, "exit", 0); err != nil {
			return err
		}
		if err := require(strings.Contains(saved.Out, "--trust-programs"), "missing contracts help"); err != nil {
			return err
		}
		return nil
	}
	if err := require(strings.Contains(saved.Err, "Usage: dmb verify-control run"), "missing usage"); err != nil {
		return err
	}
	for _, group := range []string{"", "strategy", "skills", "scheduler", "failures"} {
		var key string
		if group == "" {
			key = "top"
		} else {
			key = group
		}
		argv := []string{"run", "--id", key, "impact", "--"}
		if !(group == "") {
			argv = append(argv, group)
		}
		argv = append(argv, "--help")
		if _, err := controlRun(h, c.Candidate, argv, 0, ""); err != nil {
			return err
		}
		help, err := evidence(h, c.Candidate, key, 0)
		if err != nil {
			return err
		}
		cmd, err := arrayOf(help.Command)
		if err != nil {
			return err
		}
		ok := len(cmd) > 0 && rt.Equal(cmd[0].AsString(), new("dmb"))
		if ok {
			var v2 string
			if group == "" {
				v2 = "contracts"
			} else {
				v2 = group
			}
			ok = strings.Contains(help.Out, v2)
		}
		if err := require(ok, "bad help for "+key); err != nil {
			return err
		}
	}
	return nil
}

func controlOracle(h *Host, c Controls) error {
	packet := `{"required":["test"],"maintenance":[],"baseline_required":["test"],"fixes":["test"]}`
	v, err := controlBoth(h, c, []string{"outcome-oracle-digest"}, 0, packet)
	if err != nil {
		return err
	}
	v2, err := parse(v)
	if err != nil {
		return err
	}
	digest := rt.Or(v2.AsString(), "")
	if err := require(digestText(digest), "invalid oracle digest"); err != nil {
		return err
	}
	v3, err := controlBoth(h, c, []string{"outcome-parse-tap"}, 0, `{"code":0,"stdout":"ok 1 - test\n1..1\n"}`)
	if err != nil {
		return err
	}
	result, err := parse(v3)
	if err != nil {
		return err
	}
	v4, err := controlBoth(h, c, []string{"outcome-parse-tap"}, 0, `{"code":1,"stdout":"not ok 1 - test\n1..1\n"}`)
	if err != nil {
		return err
	}
	baseline, err := parse(v4)
	if err != nil {
		return err
	}
	oracle := packet[:len(packet)-1] + `,"digest":"` + digest + "\"}"
	prefix := "{\"result\":" + result.Encode() + ",\"baseline\":" + baseline.Encode() + ",\"oracle\":"
	if _, err := controlBoth(h, c, []string{"outcome-verdict"}, 0, prefix+oracle+"}"); err != nil {
		return err
	}
	changed := rt.Replace(oracle, `"required":["test"]`, `"required":["test","other"]`)
	if _, err := controlBoth(h, c, []string{"outcome-verdict"}, 2, prefix+changed+"}"); err != nil {
		return err
	}
	return nil
}

func controlSuite(h *Host, pair Pair, base string) error {
	v, err := controls(h, pair, base, "validation")
	if err != nil {
		return err
	}
	if err := controlChecks(h, v); err != nil {
		return err
	}
	if err := h.Stdio.Write([]byte("ok: verify-control arguments and evidence reuse\n")); err != nil {
		return err
	}
	v2, err := controls(h, pair, base, "impact")
	if err != nil {
		return err
	}
	if err := controlEval(h, v2); err != nil {
		return err
	}
	if err := h.Stdio.Write([]byte("ok: successful and failed evaluation evidence\n")); err != nil {
		return err
	}
	v3, err := controls(h, pair, base, "unknown")
	if err != nil {
		return err
	}
	if err := controlHelp(h, v3, "unknown"); err != nil {
		return err
	}
	if err := h.Stdio.Write([]byte("ok: unknown impact actions and native help groups\n")); err != nil {
		return err
	}
	v4, err := controls(h, pair, base, "contracts")
	if err != nil {
		return err
	}
	if err := controlHelp(h, v4, "contracts"); err != nil {
		return err
	}
	if err := h.Stdio.Write([]byte("ok: native contracts run without a checkout\n")); err != nil {
		return err
	}
	v5, err := controls(h, pair, base, "oracle")
	if err != nil {
		return err
	}
	if err := controlOracle(h, v5); err != nil {
		return err
	}
	if err := h.Stdio.Write([]byte("ok: outcome digest, TAP reports and frozen verdicts\n")); err != nil {
		return err
	}
	return nil
}
