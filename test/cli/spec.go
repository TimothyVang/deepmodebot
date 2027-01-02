package main

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func arrayOf(doc jsonx.Value) ([]jsonx.Value, error) {
	if !doc.IsList() {
		return nil, Failure{Message: "expected array: " + doc.Encode()}
	}
	items := doc.Items()
	return slices.Clone(items), nil
}

func firstOf(doc jsonx.Value, key string) (jsonx.Value, error) {
	v, err := field(doc, key)
	if err != nil {
		return jsonx.Value{}, err
	}
	values, err := arrayOf(v)
	if err != nil {
		return jsonx.Value{}, err
	}
	if err := require(len(values) > 0, "empty "+key); err != nil {
		return jsonx.Value{}, err
	}
	return values[0], nil
}

func digestText(text string) bool {
	if len(text) != 64 {
		return false
	}
	for i := range 64 {
		c := text[i]
		if !(c >= 48 && c <= 57) && !(c >= 97 && c <= 102) {
			return false
		}
	}
	return true
}

func extended(args, extra []string) []string {
	full := slices.Clone(args)
	for _, item := range extra {
		full = append(full, item)
	}
	return full
}

// Use one board for both readers so paths, times and proof receipts are identical.
type SpecCase struct {
	Pair  Pair
	Local GitFixture
}

func prepareSpec(h *Host, c SpecCase, action string, extra []string) error {
	args := []string{"spec", action, "--root", c.Local.Repo, "--slug", "fixture-board"}
	if action == "init" {
		args = extended(args, []string{"--session", "board-session", "--title", "Verify local fixture", "--size", "S", "--spec", "S1|Read the tracked file|cmd:git grep -q fixture README.md"})
	}
	if _, err := boardRun(h, c.Local, c.Pair.Reference, extended(args, extra), 0); err != nil {
		return err
	}
	return nil
}

func specText(h *Host, c SpecCase, args []string, status byte) (string, error) {
	expected, err := boardRun(h, c.Local, c.Pair.Reference, args, status)
	if err != nil {
		return "", err
	}
	v, err := boardRun(h, c.Local, c.Pair.Candidate, args, status)
	if err != nil {
		return "", err
	}
	if err := same("spec output", v, expected); err != nil {
		return "", err
	}
	return expected.Out, nil
}

func specJSON(h *Host, c SpecCase, args []string, status byte) (jsonx.Value, error) {
	argv := extended(args, []string{"--json"})
	expected, err := boardRun(h, c.Local, c.Pair.Reference, argv, status)
	if err != nil {
		return jsonx.Value{}, err
	}
	actual, err := boardRun(h, c.Local, c.Pair.Candidate, argv, status)
	if err != nil {
		return jsonx.Value{}, err
	}
	doc, err := parse(expected.Out)
	if err != nil {
		return jsonx.Value{}, err
	}
	v, err := boardJSON(actual.Out)
	if err != nil {
		return jsonx.Value{}, err
	}
	difference := jsonDifference(v, doc, "$")
	if err := require(actual.Err == expected.Err && difference == "", "spec mismatch: "+jsonx.Encode(argv)+" "+difference); err != nil {
		return jsonx.Value{}, err
	}
	return doc, nil
}

func specState(h *Host, c SpecCase, passed bool, flags []string) (jsonx.Value, error) {
	var status byte
	if passed {
		status = 0
	} else {
		status = 1
	}
	report, err := specJSON(h, c, extended([]string{"spec", "status", "--root", c.Local.Repo}, flags), 0)
	if err != nil {
		return jsonx.Value{}, err
	}
	v, err := field(report, "passed")
	if err != nil {
		return jsonx.Value{}, err
	}
	if err := require(rt.Equal(v.AsBool(), new(passed)), "wrong pass state: "+report.Encode()); err != nil {
		return jsonx.Value{}, err
	}
	v2, err := field(report, "slug")
	if err != nil {
		return jsonx.Value{}, err
	}
	if err := require(rt.Equal(v2.AsString(), new("fixture-board")), "wrong board slug"); err != nil {
		return jsonx.Value{}, err
	}
	v3, err := field(report, "current_tree_sha")
	if err != nil {
		return jsonx.Value{}, err
	}
	tree := rt.Or(v3.AsString(), "")
	if err := require(digestText(tree), "wrong tree digest"); err != nil {
		return jsonx.Value{}, err
	}
	v4, err := specJSON(h, c, extended([]string{"spec-rubric", "verdict"}, flags), status)
	if err != nil {
		return jsonx.Value{}, err
	}
	if err := require(equivalent(v4, report), "status/verdict mismatch"); err != nil {
		return jsonx.Value{}, err
	}
	md, err := specText(h, c, extended([]string{"spec-rubric", "status"}, flags), 0)
	if err != nil {
		return jsonx.Value{}, err
	}
	if err := require(strings.HasPrefix(md, "# Spec-to-100 Scoreboard: Verify local fixture"), "wrong scoreboard title"); err != nil {
		return jsonx.Value{}, err
	}
	v5, err := field(report, "verdict")
	if err != nil {
		return jsonx.Value{}, err
	}
	verdict := rt.Or(v5.AsString(), "")
	if err := require(!(verdict == "") && strings.Contains(md, verdict) && strings.Contains(md, tree[:12]), "missing verdict or tree"); err != nil {
		return jsonx.Value{}, err
	}
	v6, err := specText(h, c, extended([]string{"spec", "verdict", "--root=."}, flags), status)
	if err != nil {
		return jsonx.Value{}, err
	}
	if err := require(v6 == md, "different markdown verdict"); err != nil {
		return jsonx.Value{}, err
	}
	return report, nil
}

func pendingSpec(h *Host, c SpecCase) error {
	for _, cmd := range []string{"status", "verdict"} {
		missingValue, err := specJSON(h, c, []string{"spec", cmd}, 1)
		if err != nil {
			return err
		}
		v, err := field(missingValue, "exists")
		if err != nil {
			return err
		}
		ok := rt.Equal(v.AsBool(), new(false))
		if ok {
			v2, err := field(missingValue, "verdict")
			if err != nil {
				return err
			}
			ok = rt.Equal(v2.AsString(), new("NO_SPEC_BOARD"))
		}
		if err := require(ok, "missing board"); err != nil {
			return err
		}
		v3, err := specText(h, c, []string{"spec-rubric", cmd}, 1)
		if err != nil {
			return err
		}
		if err := require(strings.Contains(rt.AsciiLower(v3), "no active"), "missing board message"); err != nil {
			return err
		}
	}
	if err := prepareSpec(h, c, "init", []string{"--spec", "S2|Write the report|artifact:report.md"}); err != nil {
		return err
	}
	unknown := [][]string{[]string{"spec", "status", "--session", "unknown"}, []string{"spec-rubric", "verdict", "--slug=unknown"}}
	for _, args := range unknown {
		v, err := specJSON(h, c, args, 1)
		if err != nil {
			return err
		}
		v2, err := field(v, "exists")
		if err != nil {
			return err
		}
		if err := require(rt.Equal(v2.AsBool(), new(false)), "unexpected board"); err != nil {
			return err
		}
	}
	if err := prepareSpec(h, c, "update", []string{"--id", "S1", "--score", "50", "--gap", "Needs proof | check", "--next", "Run verification"}); err != nil {
		return err
	}
	if err := prepareSpec(h, c, "note", []string{"--kind", "hypothesis", "--id", "S1", "--text", "Check the fixture first"}); err != nil {
		return err
	}
	pending, err := specState(h, c, false, []string{"--session=board-session"})
	if err != nil {
		return err
	}
	v, err := field(pending, "open_ids")
	if err != nil {
		return err
	}
	v2, err := parse(`["S1","S2"]`)
	if err != nil {
		return err
	}
	if err := require(rt.Equal(v, v2), "wrong open IDs"); err != nil {
		return err
	}
	v3, err := field(pending, "avg_score")
	if err != nil {
		return err
	}
	if err := require(rt.Equal(v3.AsFloat(), new(float64(25.0))), "wrong average"); err != nil {
		return err
	}
	v4, err := field(pending, "notes")
	if err != nil {
		return err
	}
	v5, err := arrayOf(v4)
	if err != nil {
		return err
	}
	if err := require(len(v5) == 1, "missing note"); err != nil {
		return err
	}
	if err := prepareSpec(h, c, "pause", []string{"--reason", "Waiting for local review"}); err != nil {
		return err
	}
	paused, err := specState(h, c, false, []string{"--slug", "Fixture Board"})
	if err != nil {
		return err
	}
	v6, err := field(paused, "verdict")
	if err != nil {
		return err
	}
	ok := rt.Equal(v6.AsString(), new("SPEC_RUBRIC_PAUSED"))
	if ok {
		v7, err := field(paused, "paused_at")
		if err != nil {
			return err
		}
		ok = rt.Or(v7.AsFloat(), 0.0) > 0.0
	}
	if err := require(ok, "missing pause"); err != nil {
		return err
	}
	return nil
}

func receiptSpec(h *Host, c SpecCase) error {
	path := join(c.Local.Repo, "README.md")
	original, err := h.Fs.ReadText(path)
	if err != nil {
		return Failure{Message: "cannot read README"}
	}
	if err := prepareSpec(h, c, "init", []string{"--subcheck", "S1|tracked|File is tracked|cmd:git ls-files --error-unmatch README.md"}); err != nil {
		return err
	}
	if err := prepareSpec(h, c, "verify", []string{"--id", "S1"}); err != nil {
		return err
	}
	fresh, err := specState(h, c, true, []string{})
	if err != nil {
		return err
	}
	if err := count(fresh, "verified_fresh", 1); err != nil {
		return err
	}
	v, err := field(fresh, "lock_ok")
	if err != nil {
		return err
	}
	if err := require(rt.Equal(v.AsBool(), new(true)), "unlocked fresh board"); err != nil {
		return err
	}
	if err := h.Fs.WriteText(path, "Edited fixture\n"); err != nil {
		return err
	}
	if _, err := gitOutput(h, c.Local, []string{"add", "README.md"}); err != nil {
		return err
	}
	stale, err := specState(h, c, false, []string{})
	if err != nil {
		return err
	}
	v2, err := field(stale, "stale_ids")
	if err != nil {
		return err
	}
	v3, err := parse("[\"S1\"]")
	if err != nil {
		return err
	}
	ok := rt.Equal(v2, v3)
	if ok {
		v4, err := field(stale, "current_tree_sha")
		if err != nil {
			return err
		}
		v5, err := field(fresh, "current_tree_sha")
		if err != nil {
			return err
		}
		ok = !rt.Equal(v4, v5)
	}
	if err := require(ok, "stale receipt ignored"); err != nil {
		return err
	}
	v6, err := firstOf(stale, "specs")
	if err != nil {
		return err
	}
	if err := count(v6, "effective_score", 80); err != nil {
		return err
	}
	if err := h.Fs.WriteText(path, original); err != nil {
		return err
	}
	if _, err := gitOutput(h, c.Local, []string{"add", "README.md"}); err != nil {
		return err
	}
	v7, err := specState(h, c, true, []string{})
	if err != nil {
		return err
	}
	if err := require(equivalent(v7, fresh), "restored content changed freshness"); err != nil {
		return err
	}
	if err := seed(join(c.Local.Repo, ".scratch/spec-rubric/fixture-board.db"), "CREATE TEMP TABLE changed(n INTEGER CHECK(n=1)); UPDATE specs SET receipt_sha256='deadbeef' WHERE id='S1'; INSERT INTO changed VALUES(changes());"); err != nil {
		return err
	}
	bad, err := specState(h, c, false, []string{})
	if err != nil {
		return err
	}
	v8, err := field(bad, "tampered_ids")
	if err != nil {
		return err
	}
	v9, err := parse("[\"S1\"]")
	if err != nil {
		return err
	}
	ok2 := rt.Equal(v8, v9)
	if ok2 {
		v10, err := field(bad, "lock_ok")
		if err != nil {
			return err
		}
		ok2 = rt.Equal(v10.AsBool(), new(true))
	}
	if err := require(ok2, "modified receipt not identified"); err != nil {
		return err
	}
	v11, err := firstOf(bad, "specs")
	if err != nil {
		return err
	}
	if err := count(v11, "effective_score", 0); err != nil {
		return err
	}
	return nil
}

func specSuite(h *Host, pair Pair, base string) error {
	v, err := boardFixture(h, base, "pending")
	if err != nil {
		return err
	}
	if err := pendingSpec(h, SpecCase{Pair: pair, Local: v}); err != nil {
		return err
	}
	if err := h.Stdio.Write([]byte("ok: missing, open and paused boards\n")); err != nil {
		return err
	}
	v2, err := boardFixture(h, base, "receipts")
	if err != nil {
		return err
	}
	if err := receiptSpec(h, SpecCase{Pair: pair, Local: v2}); err != nil {
		return err
	}
	if err := h.Stdio.Write([]byte("ok: content freshness and modified receipts\n")); err != nil {
		return err
	}
	v3, err := boardFixture(h, base, "blocked")
	if err != nil {
		return err
	}
	c := SpecCase{Pair: pair, Local: v3}
	if err := prepareSpec(h, c, "init", []string{"--spec", "S2|Read the supplied artifact|artifact:README.md"}); err != nil {
		return err
	}
	if err := prepareSpec(h, c, "verify", []string{"--id", "S2", "--critic-verdict", "approve", "--critic-notes", "The disposable repository README contains the local fixture text."}); err != nil {
		return err
	}
	if err := prepareSpec(h, c, "block", []string{"--id", "S1", "--evidence", "Fixture pending review", "--unblock", "Review fixture"}); err != nil {
		return err
	}
	blocked, err := specState(h, c, false, []string{})
	if err != nil {
		return err
	}
	ids, err := parse("[\"S1\"]")
	if err != nil {
		return err
	}
	v4, err := field(blocked, "blocked_ids")
	if err != nil {
		return err
	}
	ok := rt.Equal(v4, ids)
	if ok {
		v5, err := field(blocked, "open_ids")
		if err != nil {
			return err
		}
		ok = rt.Equal(v5, ids)
	}
	if err := require(ok, "missing blocker"); err != nil {
		return err
	}
	if err := count(blocked, "verified_fresh", 1); err != nil {
		return err
	}
	allowed, err := specState(h, c, true, []string{"--allow-blocked"})
	if err != nil {
		return err
	}
	v6, err := field(allowed, "blocked_ids")
	if err != nil {
		return err
	}
	ok2 := rt.Equal(v6, ids)
	if ok2 {
		v7, err := field(allowed, "open_ids")
		if err != nil {
			return err
		}
		v8, err := arrayOf(v7)
		if err != nil {
			return err
		}
		ok2 = len(v8) == 0
	}
	if err := require(ok2, "allow-blocked mismatch"); err != nil {
		return err
	}
	if err := h.Stdio.Write([]byte("ok: documented blockers require explicit opt-in\n")); err != nil {
		return err
	}
	return nil
}
