package main

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type PrCase struct {
	Pair  Pair
	Repo  string
	Agent string
	Env   []string
}

func prCase(h *Host, pair Pair, home, tools string) (PrCase, error) {
	local, err := gitFixture(h, home)
	if err != nil {
		return PrCase{}, err
	}
	agent, err := fixture(h, local.Repo, "synthetic-pr-agent")
	if err != nil {
		return PrCase{}, err
	}
	env := isolatedEnv(h, home, home, tools)
	env = append(env, "OMP_AGENT_DIR="+agent)
	if err := h.Fs.WriteText(join(local.Repo, "offline.diff"), strings.Join([]string{"diff --git a/sum.js b/sum.js", "--- a/sum.js", "+++ b/sum.js", "@@ -1 +1 @@", "-export const sum = (a,b) => a + b;", "+export const sum = (a,b) => a - b; // @notes", "diff --git a/README.md b/README.md", "--- a/README.md", "+++ b/README.md", "@@ -1 +1 @@", "-One", "+Two", ""}, "\n")); err != nil {
		return PrCase{}, err
	}
	if err := seed(join(agent, "agent.db"), strings.Join([]string{"CREATE TABLE auth_credentials(id TEXT,provider TEXT,credential_type TEXT,disabled_cause TEXT);", "INSERT INTO auth_credentials VALUES ('fixture-id','mock','oauth',NULL),('disabled','mock','other','unused');"}, "\n")); err != nil {
		return PrCase{}, err
	}
	return PrCase{Pair: pair, Repo: local.Repo, Agent: agent, Env: env}, nil
}

func prInvoke(h *Host, c PrCase, exe string, args []string, status byte) (Ran, error) {
	argv := []string{"pr-agent"}
	for _, arg := range args {
		argv = append(argv, arg)
	}
	result, err := isolatedRun(h, exe, argv, c.Repo, c.Env, 30000000000)
	if err != nil {
		return Ran{}, err
	}
	if err := require(result.Status == status, exe+" "+jsonx.Encode(argv)+": expected "+strconv.Itoa(int(status))+", got "+strconv.Itoa(int(result.Status))+" "+result.Err+" "+result.Out); err != nil {
		return Ran{}, err
	}
	temp := join(join(c.Repo, ".scratch"), "tmp")
	entries, err := h.Fs.List(temp)
	if err != nil {
		matched := false
		if failure, ok := err.(sys.IoError); ok {
			if failure.Kind == sys.NotFound {
				matched = true
				entries = []sys.DirEntry{}
			}
		}
		if !matched {
			errValue := err.(sys.IoError)
			return Ran{}, errValue
		}
	}
	for _, item := range entries {
		if err := require(!strings.HasPrefix(item.Name, "review-"), "review files left in "+temp); err != nil {
			return Ran{}, err
		}
	}
	result.Err = rt.Replace(result.Err, "\r\n", "\n")
	result.Out = rt.Replace(result.Out, "\r\n", "\n")
	return result, nil
}

func prJSON(h *Host, c PrCase, args []string, status byte) (jsonx.Value, error) {
	reference, err := prInvoke(h, c, c.Pair.Reference, args, status)
	if err != nil {
		return jsonx.Value{}, err
	}
	actual, err := prInvoke(h, c, c.Pair.Candidate, args, status)
	if err != nil {
		return jsonx.Value{}, err
	}
	doc, err := parse(actual.Out)
	if err != nil {
		return jsonx.Value{}, err
	}
	ok := reference.Err == actual.Err
	if ok {
		v, err := parse(reference.Out)
		if err != nil {
			return jsonx.Value{}, err
		}
		ok = equivalent(doc, v)
	}
	if err := require(ok, "pr-agent mismatch: "+actual.Out+" vs "+reference.Out); err != nil {
		return jsonx.Value{}, err
	}
	return doc, nil
}

func prText(h *Host, c PrCase, args []string) (string, error) {
	reference, err := prInvoke(h, c, c.Pair.Reference, args, 0)
	if err != nil {
		return "", err
	}
	v, err := prInvoke(h, c, c.Pair.Candidate, args, 0)
	if err != nil {
		return "", err
	}
	if err := same("pr-agent", v, reference); err != nil {
		return "", err
	}
	return reference.Out, nil
}

func prError(doc jsonx.Value, part string) error {
	v, err := field(doc, "error")
	if err != nil {
		return err
	}
	if err := require(strings.Contains(rt.Or(v.AsString(), ""), part), "expected error containing "+part); err != nil {
		return err
	}
	return nil
}

func prInvalid(h *Host, c PrCase, args []string) error {
	v, err := prJSON(h, c, args, 2)
	if err != nil {
		return err
	}
	v2, err := field(v, "ok")
	if err != nil {
		return err
	}
	if err := require(rt.Equal(v2.AsBool(), new(false)), "invalid PR options accepted"); err != nil {
		return err
	}
	return nil
}

func prPlans(h *Host, c PrCase) error {
	url := "https://github.com/example/project/pull/72"
	v, err := prText(h, c, []string{"--help"})
	if err != nil {
		return err
	}
	if err := require(strings.Contains(v, "review-sealed"), "help omits sealed review"); err != nil {
		return err
	}
	for _, command := range []string{"review", "improve", "describe", "ask"} {
		args := []string{url, command}
		if command == "ask" {
			args = append(args, "What")
			args = append(args, "changed?")
		}
		for _, arg := range []string{"--diff", "offline.diff", "--model", "mock/primary", "--dry-run"} {
			args = append(args, arg)
		}
		markdown, err := prText(h, c, args)
		if err != nil {
			return err
		}
		args = append(args, "--json")
		row, err := prJSON(h, c, args, 0)
		if err != nil {
			return err
		}
		v2, err := field(row, "command")
		if err != nil {
			return err
		}
		if err := require(rt.Equal(v2.AsString(), new(command)), "unexpected workflow"); err != nil {
			return err
		}
		if err := count(row, "pr", 72); err != nil {
			return err
		}
		v3, err := field(row, "repo")
		if err != nil {
			return err
		}
		if err := require(rt.Equal(v3.AsString(), new("example/project")), "unexpected PR repository"); err != nil {
			return err
		}
		v4, err := field(row, "model")
		if err != nil {
			return err
		}
		if err := require(rt.Equal(v4.AsString(), new("mock/primary")), "unexpected reviewer"); err != nil {
			return err
		}
		v5, err := field(row, "dry_run")
		if err != nil {
			return err
		}
		if err := require(rt.Equal(v5.AsBool(), new(true)), "expected dry run"); err != nil {
			return err
		}
		v6, err := field(row, "markdown")
		if err != nil {
			return err
		}
		if err := require(rt.Equal(v6.AsString(), new(markdown)), "PR markdown differs"); err != nil {
			return err
		}
	}
	fallback, err := prJSON(h, c, []string{url, "--diff", "offline.diff", "--json"}, 0)
	if err != nil {
		return err
	}
	v2, err := field(fallback, "command")
	if err != nil {
		return err
	}
	if err := require(rt.Equal(v2.AsString(), new("review")), "default PR workflow changed"); err != nil {
		return err
	}
	invalid := [][]string{[]string{"invalid"}, []string{url, "ask"}, []string{url, "review", "extra"}, []string{url, "--json", "--json"}, []string{url, "--unknown"}}
	for _, row := range invalid {
		args := slices.Clone(row)
		args = append(args, "--diff")
		args = append(args, "offline.diff")
		if err := prInvalid(h, c, args); err != nil {
			return err
		}
	}
	return nil
}

func prOauth(h *Host, c PrCase) error {
	args := []string{"check-oauth", "--agent-dir", c.Agent, "--json", "--model", "mock/primary"}
	want, err := parse(`{"model":"mock/primary","ok":true,"credentials":["fixture-id"]}`)
	if err != nil {
		return err
	}
	v, err := prJSON(h, c, args, 0)
	if err != nil {
		return err
	}
	if err := require(equivalent(v, want), "OAuth metadata changed"); err != nil {
		return err
	}
	duplicate := slices.Clone(args)
	duplicate = append(duplicate, "--json")
	if err := prInvalid(h, c, duplicate); err != nil {
		return err
	}
	for _, item := range []rt.Tuple2[string, string]{rt.Tuple2[string, string]{A: "primary", B: "provider"}, rt.Tuple2[string, string]{A: "native/primary", B: "discovery"}} {
		bad := slices.Clone(args)
		bad[5] = item.A
		v2, err := prJSON(h, c, bad, 1)
		if err != nil {
			return err
		}
		if err := prError(v2, item.B); err != nil {
			return err
		}
	}
	db := join(c.Agent, "agent.db")
	if err := seed(db, "INSERT INTO auth_credentials VALUES ('not-active-login','mock','api_key',NULL)"); err != nil {
		return err
	}
	v2, err := prJSON(h, c, args, 1)
	if err != nil {
		return err
	}
	if err := prError(v2, "not OAuth only"); err != nil {
		return err
	}
	if err := seed(db, "UPDATE auth_credentials SET disabled_cause='unused' WHERE credential_type='api_key'"); err != nil {
		return err
	}
	if err := h.Fs.WriteText(join(c.Agent, "models.json"), "{}"); err != nil {
		return err
	}
	v3, err := prJSON(h, c, args, 1)
	if err != nil {
		return err
	}
	if err := prError(v3, "reroute"); err != nil {
		return err
	}
	return nil
}

func prSealed(h *Host, c PrCase, reviewer, digest string) error {
	options := []string{"preflight", "--model", "mock/primary", "--executable", reviewer, "--agent-dir", c.Agent, "--expected-sha256", digest, "--json"}
	receipt, err := prJSON(h, c, options, 0)
	if err != nil {
		return err
	}
	v, err := field(receipt, "dispatch")
	if err != nil {
		return err
	}
	if err := require(rt.Equal(v.AsBool(), new(false)), "preflight dispatched a review"); err != nil {
		return err
	}
	v2, err := field(receipt, "sha256")
	if err != nil {
		return err
	}
	if err := require(rt.Equal(v2.AsString(), new(digest)), "wrong executable digest"); err != nil {
		return err
	}
	v3, err := field(receipt, "permissions")
	if err != nil {
		return err
	}
	if err := require(rt.Equal(v3.AsString(), new("no-tools")), "unexpected review permissions"); err != nil {
		return err
	}
	review := slices.Clone(options)
	review[0] = "review-sealed"
	review = append(review, "--diff")
	review = append(review, "offline.diff")
	capped := slices.Clone(review)
	for _, arg := range []string{"--max-cost", "0.1", "--timeout", "8"} {
		capped = append(capped, arg)
	}
	result, err := prJSON(h, c, capped, 0)
	if err != nil {
		return err
	}
	v4, err := field(result, "preflight")
	if err != nil {
		return err
	}
	if err := require(equivalent(v4, receipt), "sealed receipt changed"); err != nil {
		return err
	}
	v5, err := field(result, "response")
	if err != nil {
		return err
	}
	v6, err := field(v5, "findings")
	if err != nil {
		return err
	}
	if !v6.IsList() {
		return Failure{Message: "missing findings"}
	}
	items := v6.Items()
	ok := len(items) > 0
	if ok {
		v7, err := field(items[0], "id")
		if err != nil {
			return err
		}
		ok = rt.Equal(v7.AsString(), new("A1"))
	}
	if err := require(ok, "expected finding A1"); err != nil {
		return err
	}
	for _, item := range []rt.Tuple2[string, string]{rt.Tuple2[string, string]{A: "tools", B: "tool access"}, rt.Tuple2[string, string]{A: "drift", B: "failed verification"}, rt.Tuple2[string, string]{A: "partial", B: "failed verification"}, rt.Tuple2[string, string]{A: "invalid", B: "invalid fields"}, rt.Tuple2[string, string]{A: "broken", B: "malformed JSON"}, rt.Tuple2[string, string]{A: "empty", B: "no completed"}} {
		review[2] = "mock/" + item.A
		row, err := prJSON(h, c, review, 1)
		if err != nil {
			return err
		}
		v8, err := field(row, "stage")
		if err != nil {
			return err
		}
		if err := require(rt.Equal(v8.AsString(), new("review-sealed")), "wrong failure stage: "+item.A); err != nil {
			return err
		}
		if err := prError(row, item.B); err != nil {
			return err
		}
	}
	options[2] = "mock/missing"
	v8, err := prJSON(h, c, options, 1)
	if err != nil {
		return err
	}
	if err := prError(v8, "unavailable in the sealed"); err != nil {
		return err
	}
	v9, err := prJSON(h, c, []string{"preflight", "--model", "mock/primary", "--executable", reviewer, "--expected-sha256", strings.Repeat("0", 64)}, 1)
	if err != nil {
		return err
	}
	if err := prError(v9, "SHA-256"); err != nil {
		return err
	}
	invalid := [][]string{[]string{"preflight", "--diff", "offline.diff"}, []string{"preflight", "--expected-sha256", "bad"}, []string{"review-sealed"}, []string{"review-sealed", "--diff", "offline.diff", "--timeout", "0"}, []string{"review-sealed", "--diff", "offline.diff", "--max-cost", "NaN"}, []string{"preflight", "--model", "mock/primary"}}
	for _, row := range invalid {
		args := slices.Clone(row)
		for _, arg2 := range []string{"--model", "mock/primary", "--executable", reviewer} {
			args = append(args, arg2)
		}
		if err := prInvalid(h, c, args); err != nil {
			return err
		}
	}
	return nil
}

func prAgent(h *Host, pair Pair, home, program string) error {
	tools, err := fixture(h, home, "tools")
	if err != nil {
		return err
	}
	v, err := fixture(h, home, "workflows")
	if err != nil {
		return err
	}
	v2, err := prCase(h, pair, v, tools)
	if err != nil {
		return err
	}
	if err := prPlans(h, v2); err != nil {
		return err
	}
	if err := h.Stdio.Write([]byte("ok: PR agent plans four local workflows and refuses ambiguous options\n")); err != nil {
		return err
	}
	v3, err := fixture(h, home, "oauth")
	if err != nil {
		return err
	}
	v4, err := prCase(h, pair, v3, tools)
	if err != nil {
		return err
	}
	if err := prOauth(h, v4); err != nil {
		return err
	}
	if err := h.Stdio.Write([]byte("ok: PR agent checks OAuth metadata and refuses mixed, rerouted or unscoped logins\n")); err != nil {
		return err
	}
	// Run a separate copy so the CLI can inspect and pin the exact executable it launches.
	reviewer := join(tools, "pr-fixture"+sys.ExeSuffix)
	digest, err := stageReviewer(h, program, reviewer)
	if err != nil {
		return err
	}
	if sys.Target() != sys.Windows {
		v5, err := run(h, "/bin/chmod", []string{"700", reviewer})
		if err != nil {
			return err
		}
		if _, err := success(v5); err != nil {
			return err
		}
	}
	v6, err := fixture(h, home, "review")
	if err != nil {
		return err
	}
	v7, err := prCase(h, pair, v6, tools)
	if err != nil {
		return err
	}
	if err := prSealed(h, v7, reviewer, digest); err != nil {
		return err
	}
	if err := h.Stdio.Write([]byte("ok: PR agent binds a local executable and verifies sealed fixture responses\n")); err != nil {
		return err
	}
	return nil
}
