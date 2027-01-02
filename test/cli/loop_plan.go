package main

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

const planManifestValue string = "docs/specs/notes-manifest.json"

const planContract string = `{"goal":"Reduce query p95 latency by 30%","constraints":"Keep existing behavior.","budget":{"max_iterations":6,"max_cost_usd":5}}`

const planBase string = `{"id":"base","kind":"baseline","title":"Capture p95 baseline"}`

const planIndex string = `{"id":"index","title":"Add covering index","after":["base"]}`

const planCriterion string = `{"description":"Reduce query p95 latency by >= 30%","denominator":"requests per second on fixture DB","workload":"1000 mixed read queries","sample_count":5,"anti_gaming":"Fixture DB is read-only and checksum-protected."}`

func planCandidate() string {
	prefix := `{"goal":"Reduce query p95 latency by 30%","check":"git grep -q Local -- README.md","protect":"README.md","max_iterations":5,"max_cost_usd":2.5,"fast_check":"git diff --check","manifest":"docs/specs/notes-manifest.json","criteria":[`
	return prefix + planCriterion + "],\"milestones\":[" + planBase + "," + planIndex + "]}"
}

func planVotes(status string) string {
	var rows []string
	for _, lens := range []string{"intent_fidelity", "measurement_validity", "feasibility_safety"} {
		i := len(rows)
		var vote string
		if status == "rejected" {
			vote = "reject"
		} else if status == "revise" || i == 2 {
			vote = "revise"
		} else {
			vote = "approve"
		}
		var extra string
		if status == "needs_context" {
			extra = `,"evidence_requests":["Benchmark receipt"]`
		} else {
			extra = ""
		}
		rows = append(rows, `{"lens":"`+lens+`","verdict":"`+vote+`","rationale":"Local condition `+strconv.Itoa(i)+`","issues":["Review `+strconv.Itoa(i)+"\"]"+extra+"}")
	}
	if status == "short" {
		return "[" + rows[1] + "," + rows[2] + "]"
	}
	if status == "duplicate" {
		rows[1] = rows[0]
	}
	if status == "unknown" {
		rows[2] = `{"lens":"unknown","verdict":"approve"}`
	}
	return "[" + strings.Join(rows, ",") + "]"
}

func planCall(h *Host, c *RunCase, args []string, status byte, reader string) (jsonx.Value, error) {
	var exe string
	if reader == "" {
		exe = c.Exe
	} else {
		exe = reader
	}
	r, err := boardRun(h, c.Local, exe, args, status)
	if err != nil {
		return jsonx.Value{}, err
	}
	var value jsonx.Value
	if slices.Contains(args, "--json") && !(rt.Trim(r.Out) == "") {
		v, err := parse(r.Out)
		if err != nil {
			return jsonx.Value{}, err
		}
		value = v
	} else {
		v, err := parse(jsonx.Encode(r.Out))
		if err != nil {
			return jsonx.Value{}, err
		}
		value = v
	}
	if err := runText(c, r.Err); err != nil {
		return jsonx.Value{}, err
	}
	c.Records = append(c.Records, value)
	return value, nil
}

func planRead(h *Host, c *RunCase, path string) (jsonx.Value, error) {
	raw, err := runRead(h, *c, path)
	if err != nil {
		return jsonx.Value{}, err
	}
	var value jsonx.Value
	if strings.HasSuffix(path, ".json") {
		v, err := parse(raw)
		if err != nil {
			return jsonx.Value{}, err
		}
		value = v
	} else {
		v, err := parse(jsonx.Encode(raw))
		if err != nil {
			return jsonx.Value{}, err
		}
		value = v
	}
	c.Records = append(c.Records, value)
	return value, nil
}

func planReview(h *Host, c *RunCase, invalid bool) error {
	repo := c.Local.Repo
	base := []string{"plan", "--contract", join(repo, "contract.json")}
	reviews := join(repo, "reviews.json")
	if invalid {
		if _, err := planCall(h, c, []string{"plan"}, 2, ""); err != nil {
			return err
		}
		if _, err := planCall(h, c, []string{"loop", "plan", "--invalid"}, 2, ""); err != nil {
			return err
		}
		if err := writeJSON(h, repo, "contract.json", "{}\n"); err != nil {
			return err
		}
		if _, err := planCall(h, c, base, 1, ""); err != nil {
			return err
		}
	}
	if err := writeJSON(h, repo, "contract.json", planContract); err != nil {
		return err
	}
	candidate := planCandidate()
	if invalid {
		plan := extended(base, []string{"--candidate", "candidate.json"})
		changes := []rt.Tuple2[string, string]{rt.Tuple2[string, string]{A: "max_iterations", B: "7"}, rt.Tuple2[string, string]{A: "max_cost_usd", B: "6"}, rt.Tuple2[string, string]{A: "criteria", B: "[]"}, rt.Tuple2[string, string]{A: "criteria", B: "[" + rt.Replace(planCriterion, "sample_count\":5", "sample_count\":0") + "]"}, rt.Tuple2[string, string]{A: "check", B: jsonx.Encode("one\ntwo")}, rt.Tuple2[string, string]{A: "milestones", B: "[" + planIndex + "]"}, rt.Tuple2[string, string]{A: "milestones", B: `[{"id":"base","kind":"baseline","title":"Capture p95 baseline","after":["base"]}]`}}
		for _, item := range changes {
			v, err := parse(candidate)
			if err != nil {
				return err
			}
			changed, err := jsonWithout(v, []string{item.A}, []string{"\"" + item.A + "\":" + item.B})
			if err != nil {
				return err
			}
			if err := writeJSON(h, repo, "candidate.json", changed.Encode()); err != nil {
				return err
			}
			if _, err := planCall(h, c, plan, 1, ""); err != nil {
				return err
			}
		}
		if err := writeJSON(h, repo, "candidate.json", candidate); err != nil {
			return err
		}
		for _, kind := range []string{"short", "duplicate", "unknown"} {
			if err := writeJSON(h, repo, "reviews.json", planVotes(kind)); err != nil {
				return err
			}
			if _, err := planCall(h, c, extended(plan, []string{"--reviews", reviews}), 1, ""); err != nil {
				return err
			}
		}
		return nil
	}
	v, err := planCall(h, c, extended(base, []string{"--json"}), 0, "")
	if err != nil {
		return err
	}
	if err := qualityBool(v, "contract_valid", true); err != nil {
		return err
	}
	if _, err := planCall(h, c, extended([]string{"loop"}, base), 0, ""); err != nil {
		return err
	}
	if err := writeJSON(h, repo, "candidate.json", candidate); err != nil {
		return err
	}
	plan2 := extended(base, []string{"--candidate", join(repo, "candidate.json")})
	if _, err := planCall(h, c, plan2, 0, ""); err != nil {
		return err
	}
	result, err := planCall(h, c, extended([]string{"loop"}, extended(plan2, []string{"--json"})), 0, "")
	if err != nil {
		return err
	}
	v2, err := field(result, "consensus")
	if err != nil {
		return err
	}
	if err := require(v2.IsNull(), "unexpected consensus"); err != nil {
		return err
	}
	goal := join(repo, "output/goal.md")
	reviewed := extended(plan2, []string{"--reviews", reviews, "-o", goal})
	for _, status := range []string{"rejected", "revise", "needs_context"} {
		if err := writeJSON(h, repo, "reviews.json", planVotes(status)); err != nil {
			return err
		}
		row, err := planCall(h, c, extended(reviewed, []string{"--json"}), 1, "")
		if err != nil {
			return err
		}
		v3, err := field(row, "status")
		if err != nil {
			return err
		}
		if err := require(rt.Equal(v3.AsString(), new(status)), "incorrect plan status "+status); err != nil {
			return err
		}
		if _, err := planCall(h, c, extended([]string{"loop"}, reviewed), 1, ""); err != nil {
			return err
		}
		v4, err := h.Fs.Exists(goal)
		if err != nil {
			return err
		}
		if err := require(!v4, "unapproved goal written"); err != nil {
			return err
		}
	}
	if err := writeJSON(h, repo, "reviews.json", planVotes("approved")); err != nil {
		return err
	}
	ok, err := planCall(h, c, extended([]string{"loop"}, extended(reviewed, []string{"--json"})), 0, "")
	if err != nil {
		return err
	}
	v3, err := field(ok, "status")
	if err != nil {
		return err
	}
	if err := require(rt.Equal(v3.AsString(), new("approved")), "plan not approved"); err != nil {
		return err
	}
	v4, err := field(ok, "goal_markdown")
	if err != nil {
		return err
	}
	v5, err := planRead(h, c, "output/goal.md")
	if err != nil {
		return err
	}
	if err := require(rt.Equal(v4, v5), "goal mismatch"); err != nil {
		return err
	}
	v6, err := field(ok, "consensus")
	if err != nil {
		return err
	}
	v7, err := field(v6, "minority_report")
	if err != nil {
		return err
	}
	v8, err := arrayOf(v7)
	if err != nil {
		return err
	}
	if err := require(len(v8) == 1, "missing minority report"); err != nil {
		return err
	}
	if _, err := planCall(h, c, reviewed, 0, ""); err != nil {
		return err
	}
	return nil
}

func planScaffold(h *Host, c *RunCase, path string) (string, error) {
	text, err := runRead(h, *c, path)
	if err != nil {
		return "", err
	}
	legacy := "max_iterations: 8\nmax_cost_usd: 2\n"
	if c.Candidate {
		if err := require(!strings.Contains(text, "max_iterations:") && !strings.Contains(text, "max_cost_usd:"), "unexpected budget in scaffold"); err != nil {
			return "", err
		}
	} else if err := require(strings.Contains(text, legacy), "unexpected reference budget"); err != nil {
		return "", err
	}
	if err := runText(c, rt.Replace(text, legacy, "")); err != nil {
		return "", err
	}
	return text, nil
}

func planAudit(h *Host, c *RunCase) error {
	repo := c.Local.Repo
	audit := []string{"loop", "audit", repo}
	if _, err := planCall(h, c, audit, 0, ""); err != nil {
		return err
	}
	v, err := planCall(h, c, extended(audit, []string{"--strict", "--json"}), 1, "")
	if err != nil {
		return err
	}
	if err := qualityBool(v, "ready", false); err != nil {
		return err
	}
	empty := extended(audit, []string{"--write-goal", "empty.md"})
	if _, err := planCall(h, c, empty, 0, ""); err != nil {
		return err
	}
	v2, err := planScaffold(h, c, "empty.md")
	if err != nil {
		return err
	}
	if err := require(strings.Contains(v2, "check: false"), "no empty check"); err != nil {
		return err
	}
	if _, err := planCall(h, c, empty, 1, ""); err != nil {
		return err
	}
	if _, err := planCall(h, c, extended(audit, []string{"--ratchet"}), 2, ""); err != nil {
		return err
	}
	if err := writeJSON(h, repo, "package.json", `{"scripts":{"typecheck":"tsc --noEmit","lint":"eslint .","test":"node --test"}}`); err != nil {
		return err
	}
	if err := writeJSON(h, repo, "pyproject.toml", `[tool.ruff]
line-length=80
[tool.pytest.ini_options]
testpaths=["tests"]
`); err != nil {
		return err
	}
	if err := writeJSON(h, repo, "Cargo.toml", `[package]
name="notes"
version="0.1.0"
`); err != nil {
		return err
	}
	if err := writeJSON(h, repo, "go.mod", "module notes\n"); err != nil {
		return err
	}
	if err := writeJSON(h, repo, ".pre-commit-config.yaml", "repos: []\n"); err != nil {
		return err
	}
	if err := writeJSON(h, repo, ".agents/skills/verify-demo/SKILL.md", "# Verify demo\n"); err != nil {
		return err
	}
	if err := writeJSON(h, repo, "src/format.ts", "export function format(n: number) { return n + 1; }\n"); err != nil {
		return err
	}
	if err := writeJSON(h, repo, "tests/format.test.ts", "import {format} from '../src/format';\nif (format(1)!==2) throw Error();\n"); err != nil {
		return err
	}
	if err := writeJSON(h, repo, planManifestValue, `{"product":"Notes","slices":[{"id":"title","title":"Title","check":"git grep -q Local -- README.md"}]}`); err != nil {
		return err
	}
	if err := writeJSON(h, repo, "docs/specs/ignored-manifest.json", "{}\n"); err != nil {
		return err
	}
	if _, err := commitFixture(h, c.Local, "Seed audit inputs"); err != nil {
		return err
	}
	report, err := planCall(h, c, extended(audit, []string{"--strict", "--json", "--init-ratchet", "--write-goal", "goal.md"}), 0, "")
	if err != nil {
		return err
	}
	if err := qualityBool(report, "ready", true); err != nil {
		return err
	}
	v3, err := field(report, "guardrails")
	if err != nil {
		return err
	}
	v4, err := field(v3, "manifests")
	if err != nil {
		return err
	}
	v5, err := parse("[\"" + planManifestValue + "\"]")
	if err != nil {
		return err
	}
	if err := require(rt.Equal(v4, v5), "wrong guardrail manifest"); err != nil {
		return err
	}
	if _, err := planScaffold(h, c, "goal.md"); err != nil {
		return err
	}
	path := ".deepmodebot/ratchet.json"
	v6, err := planRead(h, c, path)
	if err != nil {
		return err
	}
	v7, err := field(v6, "code_lines")
	if err != nil {
		return err
	}
	initial := rt.Or(v7.AsInt64(), -1)
	if err := require(initial >= 0, "missing floor"); err != nil {
		return err
	}
	if err := writeJSON(h, repo, "src/extra.ts", `export function extra(n: number) {
  if (n > 1) return n;
  return 0;
}
`); err != nil {
		return err
	}
	if _, err := gitOutput(h, c.Local, []string{"add", "src/extra.ts"}); err != nil {
		return err
	}
	if _, err := gitOutput(h, c.Local, []string{"commit", "-qm", "Grow source"}); err != nil {
		return err
	}
	if _, err := planCall(h, c, extended(audit, []string{"--init-ratchet"}), 0, ""); err != nil {
		return err
	}
	v8, err := planRead(h, c, path)
	if err != nil {
		return err
	}
	if err := count(v8, "code_lines", initial); err != nil {
		return err
	}
	if _, err := planCall(h, c, extended(audit, []string{"--reset-ratchet", "--json"}), 0, ""); err != nil {
		return err
	}
	v9, err := planRead(h, c, path)
	if err != nil {
		return err
	}
	v10, err := field(v9, "code_lines")
	if err != nil {
		return err
	}
	if err := require(rt.Or(v10.AsInt64(), -1) > initial, "floor did not increase"); err != nil {
		return err
	}
	return nil
}

func planManifest(h *Host, c *RunCase, reference string) error {
	path := join(c.Local.Repo, planManifestValue)
	init := []string{"loop", "manifest", "init", path, "--product", "Notes", "--slice", "title:Title:" + runPass}
	if _, err := planCall(h, c, extended(init, []string{"--json"}), 0, ""); err != nil {
		return err
	}
	if _, err := planRead(h, c, planManifestValue); err != nil {
		return err
	}
	if _, err := planCall(h, c, init, 1, ""); err != nil {
		return err
	}
	if _, err := planCall(h, c, extended(init, []string{"--force"}), 0, ""); err != nil {
		return err
	}
	add := []string{"loop", "manifest", "add", path, "--id", "body", "--title", "Body", "--check", "git grep -q Absent -- README.md", "--sprint", "2"}
	if _, err := planCall(h, c, add, 0, ""); err != nil {
		return err
	}
	if _, err := planCall(h, c, add, 1, ""); err != nil {
		return err
	}
	update := []string{"loop", "manifest", "update", path, "--id", "body"}
	if _, err := planCall(h, c, extended(update, []string{"--title", "Body text", "--json"}), 0, ""); err != nil {
		return err
	}
	v, err := planRead(h, c, planManifestValue)
	if err != nil {
		return err
	}
	v2, err := field(v, "slices")
	if err != nil {
		return err
	}
	v3, err := arrayOf(v2)
	if err != nil {
		return err
	}
	if err := require(len(v3) == 2, "slice count"); err != nil {
		return err
	}
	verify := []string{"loop", "manifest", "check", path}
	if _, err := planCall(h, c, []string{"loop", "manifest", path, "--dry-run"}, 0, ""); err != nil {
		return err
	}
	one := extended(verify, []string{"--sprint", "1", "--json"})
	dry, err := planCall(h, c, extended(one, []string{"--dry-run"}), 0, reference)
	if err != nil {
		return err
	}
	v4, err := field(dry, "deferred_slices")
	if err != nil {
		return err
	}
	v5, err := parse("[\"body\"]")
	if err != nil {
		return err
	}
	if err := require(rt.Equal(v4, v5), "missing deferred slice"); err != nil {
		return err
	}
	v6, err := planCall(h, c, one, 0, "")
	if err != nil {
		return err
	}
	if err := count(v6, "passed", 1); err != nil {
		return err
	}
	v7, err := planCall(h, c, extended(verify, []string{"--json"}), 1, "")
	if err != nil {
		return err
	}
	if err := qualityBool(v7, "ready", false); err != nil {
		return err
	}
	if _, err := planCall(h, c, verify, 1, ""); err != nil {
		return err
	}
	if _, err := planCall(h, c, extended(update, []string{"--check", runPass, "--sme-gate", "required"}), 0, ""); err != nil {
		return err
	}
	v8, err := planCall(h, c, extended(verify, []string{"--json"}), 1, "")
	if err != nil {
		return err
	}
	if err := qualityBool(v8, "sme_gate_blocked", true); err != nil {
		return err
	}
	if _, err := planCall(h, c, extended(update, []string{"--sme-gate", "cleared", "--json"}), 0, ""); err != nil {
		return err
	}
	if _, err := planRead(h, c, planManifestValue); err != nil {
		return err
	}
	v9, err := planCall(h, c, extended(verify, []string{"--check-minutes", "1", "--json"}), 0, "")
	if err != nil {
		return err
	}
	if err := qualityBool(v9, "scope_complete", true); err != nil {
		return err
	}
	if _, err := planCall(h, c, verify, 0, reference); err != nil {
		return err
	}
	return nil
}

func planInventory(h *Host, c *RunCase) error {
	repo := c.Local.Repo
	path := join(repo, planManifestValue)
	verify := []string{"loop", "manifest", "check", path}
	dry := extended(verify, []string{"--dry-run", "--json"})
	if _, err := planCall(h, c, []string{"loop", "manifest", "init", path, "--slice", "invalid"}, 2, ""); err != nil {
		return err
	}
	if _, err := planCall(h, c, extended(verify, []string{"--sprint", "0"}), 2, ""); err != nil {
		return err
	}
	if _, err := planCall(h, c, extended(verify, []string{"--check-minutes", "0"}), 2, ""); err != nil {
		return err
	}
	slice := `{"id":"title","title":"Title","check":"git grep -q Local -- README.md"}`
	data, err := parse(`{"product":"Notes","slices":[` + slice + "]}")
	if err != nil {
		return err
	}
	ledgerValue := `{"underlying_job":"Take notes","candidates":[{"id":"seed","ref":"README.md","status":"superseded","replaced_by":"title","evidence":"Measured locally"}]}`
	changed := []rt.Tuple2[string, string]{rt.Tuple2[string, string]{A: "product", B: "\"\""}, rt.Tuple2[string, string]{A: "slices", B: "[]"}, rt.Tuple2[string, string]{A: "slices", B: "[" + slice + "," + slice + "]"}, rt.Tuple2[string, string]{A: "slices", B: "[" + rt.Replace(slice, "}", ",\"sprint\":0}") + "]"}, rt.Tuple2[string, string]{A: "sme_gate", B: "\"unknown\""}, rt.Tuple2[string, string]{A: "inventory", B: `[{"id":"copy","status":"duplicate","duplicate_of":"missing"}]`}, rt.Tuple2[string, string]{A: "inventory", B: `[{"id":"later","status":"blocked"}]`}, rt.Tuple2[string, string]{A: "seed_ledger", B: rt.Replace(ledgerValue, "\"seed\"", `"seed","pinned":true`)}}
	for _, item := range changed {
		doc, err := jsonWithout(data, []string{item.A}, []string{"\"" + item.A + "\":" + item.B})
		if err != nil {
			return err
		}
		if err := writeJSON(h, repo, planManifestValue, doc.Encode()); err != nil {
			return err
		}
		if _, err := planCall(h, c, dry, 1, ""); err != nil {
			return err
		}
	}
	inventory := `[{"id":"copy","status":"duplicate","duplicate_of":"title"},{"id":"export","status":"non_target","reason":"Offline only"},{"id":"sync","status":"pending"}]`
	v, err := jsonWithout(data, []string{}, []string{"\"inventory\":" + inventory, "\"seed_ledger\":" + ledgerValue})
	if err != nil {
		return err
	}
	if err := writeJSON(h, repo, planManifestValue, v.Encode()); err != nil {
		return err
	}
	v2, err := planCall(h, c, dry, 0, "")
	if err != nil {
		return err
	}
	v3, err := field(v2, "pending_inventory")
	if err != nil {
		return err
	}
	v4, err := parse("[\"sync\"]")
	if err != nil {
		return err
	}
	if err := require(rt.Equal(v3, v4), "pending inventory"); err != nil {
		return err
	}
	v5, err := planCall(h, c, extended(verify, []string{"--json"}), 1, "")
	if err != nil {
		return err
	}
	if err := qualityBool(v5, "ready", false); err != nil {
		return err
	}
	if _, err := planCall(h, c, []string{"loop", "manifest", "update", path, "--id", "missing", "--title", "Invalid"}, 1, ""); err != nil {
		return err
	}
	return nil
}

func loopPlanSuite(h *Host, pair Pair, base string) error {
	for _, label := range []string{"plan", "validation", "audit", "manifest", "inventory"} {
		var expected []jsonx.Value
		for _, candidate := range []bool{false, true} {
			local, err := boardFixture(h, base, label)
			if err != nil {
				return err
			}
			var exe string
			if candidate {
				exe = pair.Candidate
			} else {
				exe = pair.Reference
			}
			c := RunCase{Local: local, Exe: exe, Candidate: candidate}
			if label == "audit" {
				if err := planAudit(h, &c); err != nil {
					return err
				}
			} else if label == "manifest" {
				if err := planManifest(h, &c, pair.Reference); err != nil {
					return err
				}
			} else if label == "inventory" {
				if err := planInventory(h, &c); err != nil {
					return err
				}
			} else if err := planReview(h, &c, label == "validation"); err != nil {
				return err
			}
			if candidate {
				if err := compareLoopRecords(label, expected, c.Records); err != nil {
					return err
				}
			} else {
				expected = slices.Clone(c.Records)
				if err := h.Fs.Rename(join(base, label), join(base, label+"-reference")); err != nil {
					return err
				}
			}
		}
		if err := h.Stdio.Write([]byte("ok: loop " + label + "\n")); err != nil {
			return err
		}
	}
	return nil
}
