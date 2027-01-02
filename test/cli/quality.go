package main

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

const priceSimple string = "def price(item):\n    return 0\n"

const priceGuarded string = "def price(item):\n    if item.paid: return 1\n    return 0\n"

const priceNested string = `def price(item):
    if item.paid:
        if item.ready:
            if item.express:
                return 20
    return 0
`

type Quality struct {
	Local     GitFixture
	Writer    string
	Reader    string
	Reference string
	Records   []jsonx.Value
}

func qualityPath(c Quality, name string) string {
	return join(c.Local.Repo, ".scratch/code-quality/"+name+".json")
}

func qualityRecord(value jsonx.Value, key string) (jsonx.Value, error) {
	if key == "observed_utc" || key == "acked_utc" {
		if _, err := rt.ParseTime(rt.Or(value.AsString(), "")); err != nil {
			return jsonx.Value{}, Failure{Message: "invalid " + key}
		}
		v, err := parse("\"<time>\"")
		if err != nil {
			return jsonx.Value{}, err
		}
		return v, nil
	}
	var rows []string
	if value.IsObject() {
		keys := value.Keys()
		values := value.Items()
		for i := range len(keys) {
			v, err := qualityRecord(values[i], keys[i])
			if err != nil {
				return jsonx.Value{}, err
			}
			rows = append(rows, jsonx.Encode(keys[i])+":"+v.Encode())
		}
		v, err := parse("{" + strings.Join(rows, ",") + "}")
		if err != nil {
			return jsonx.Value{}, err
		}
		return v, nil
	}
	if value.IsList() {
		items := value.Items()
		for i := range len(items) {
			v2, err := qualityRecord(items[i], "")
			if err != nil {
				return jsonx.Value{}, err
			}
			rows = append(rows, v2.Encode())
		}
		v2, err := parse("[" + strings.Join(rows, ",") + "]")
		if err != nil {
			return jsonx.Value{}, err
		}
		return v2, nil
	}
	return value, nil
}

func qualityInvoke(h *Host, c *Quality, exe string, command []string, status byte, json, normalizeLines bool) (jsonx.Value, error) {
	r, err := isolatedRun(h, exe, command, c.Local.Repo, c.Local.Env, 30000000000)
	if err != nil {
		return jsonx.Value{}, err
	}
	if r.Status != status || status == 2 && !(r.Out == "") || status != 2 && !(r.Err == "") {
		return jsonx.Value{}, Failure{Message: jsonx.Encode(command) + " expected " + strconv.Itoa(int(status)) + " got " + strconv.Itoa(int(r.Status)) + ": " + r.Err + " " + r.Out}
	}
	var raw string
	if status == 2 {
		raw = r.Err
	} else if normalizeLines {
		raw = rt.Replace(r.Out, "\r\n", "\n")
	} else {
		raw = r.Out
	}
	var output jsonx.Value
	if json {
		v, err := parse(raw)
		if err != nil {
			return jsonx.Value{}, err
		}
		output = v
	} else {
		v, err := parse(jsonx.Encode(raw))
		if err != nil {
			return jsonx.Value{}, err
		}
		output = v
	}
	v2, err := parse(jsonx.Encode(command))
	if err != nil {
		return jsonx.Value{}, err
	}
	c.Records = append(c.Records, v2)
	c.Records = append(c.Records, output)
	return output, nil
}

func qualityAbsent(h *Host, c Quality) error {
	v, err := h.Fs.Exists(qualityPath(c, "receipt"))
	if err != nil {
		return err
	}
	if err := require(!v, "unexpected quality receipt"); err != nil {
		return err
	}
	return nil
}

func qualityScan(h *Host, c *Quality, args []string, status byte, alias bool) (jsonx.Value, error) {
	cmd := []string{"gate"}
	if alias {
		cmd = append(cmd, "codequality")
	} else {
		cmd = append(cmd, "quality")
		cmd = append(cmd, "scan")
	}
	argv := extended(extended(cmd, []string{"--root", c.Local.Repo, "--no-receipt"}), args)
	exe := c.Writer
	result, err := qualityInvoke(h, c, exe, argv, status, status == 0 && slices.Contains(args, "--json"), false)
	if err != nil {
		return jsonx.Value{}, err
	}
	if err := qualityAbsent(h, *c); err != nil {
		return jsonx.Value{}, err
	}
	return result, nil
}

func qualityDiff(h *Host, c *Quality, args []string, cmd string, status byte) (jsonx.Value, error) {
	var exe string
	if cmd == "verdict" {
		exe = c.Reference
	} else {
		exe = c.Writer
	}
	argv := extended([]string{"gate", "quality", cmd, "--root", c.Local.Repo}, args)
	v, err := qualityInvoke(h, c, exe, argv, status, slices.Contains(args, "--json"), true)
	if err != nil {
		return jsonx.Value{}, err
	}
	return v, nil
}

func qualityBool(doc jsonx.Value, key string, want bool) error {
	v, err := field(doc, key)
	if err != nil {
		return err
	}
	if err := require(rt.Equal(v.AsBool(), new(want)), "wrong "+key+" in "+doc.Encode()); err != nil {
		return err
	}
	return nil
}

func qualityReadback(h *Host, c *Quality, mode string, staged bool, status byte) error {
	receipt, err := readSnapshot(h, qualityPath(*c, "receipt"))
	if err != nil {
		return err
	}
	v, err := field(receipt, "observed_utc")
	if err != nil {
		return err
	}
	stamp := rt.Or(v.AsString(), "")
	if _, err := rt.ParseTime(stamp); err != nil {
		return Failure{Message: "invalid receipt timestamp"}
	}
	v2, err := field(receipt, "mode")
	if err != nil {
		return err
	}
	if err := require(rt.Equal(v2.AsString(), new(mode)), "wrong receipt mode"); err != nil {
		return err
	}
	if err := qualityBool(receipt, "staged", staged); err != nil {
		return err
	}
	if err := qualityBool(receipt, "has_function_delta", true); err != nil {
		return err
	}
	v3, err := field(receipt, "files_compared")
	if err != nil {
		return err
	}
	v4, err := parse("[\"src/price.py\"]")
	if err != nil {
		return err
	}
	if err := require(rt.Equal(v3, v4), "wrong receipt files"); err != nil {
		return err
	}
	v5, err := jsonWithout(receipt, []string{"observed_utc"}, []string{})
	if err != nil {
		return err
	}
	c.Records = append(c.Records, v5)
	args := []string{"--json", "--require-receipt"}
	if staged {
		args = append(args, "--staged")
	}
	verdict, err := qualityDiff(h, c, args, "verdict", status)
	if err != nil {
		return err
	}
	if err := qualityBool(verdict, "receipt_fresh", true); err != nil {
		return err
	}
	v6, err := field(verdict, "code_tree_sha")
	if err != nil {
		return err
	}
	v7, err := field(receipt, "code_tree_sha")
	if err != nil {
		return err
	}
	if err := require(rt.Equal(v6, v7), "receipt tree mismatch"); err != nil {
		return err
	}
	if err := qualityBool(verdict, "staged_checked", staged); err != nil {
		return err
	}
	if err := qualityBool(verdict, "passed", status == 0); err != nil {
		return err
	}
	return nil
}

func qualityDiffCases(h *Host, c *Quality, label string) error {
	repo := c.Local.Repo
	if err := writeJSON(h, repo, "src/price.py", priceNested); err != nil {
		return err
	}
	if _, err := gitOutput(h, c.Local, []string{"add", "src/price.py"}); err != nil {
		return err
	}
	if err := writeJSON(h, repo, "src/price.py", priceGuarded); err != nil {
		return err
	}
	if label == "receipts" {
		if _, err := qualityDiff(h, c, []string{"--json", "--no-receipt"}, "scan", 0); err != nil {
			return err
		}
		if _, err := qualityDiff(h, c, []string{"--json", "src/discount.py"}, "scan", 0); err != nil {
			return err
		}
		if _, err := qualityDiff(h, c, []string{"--json", "--files", "src/price.py"}, "diff", 0); err != nil {
			return err
		}
		if err := qualityAbsent(h, *c); err != nil {
			return err
		}
		if _, err := qualityDiff(h, c, []string{"--json"}, "scan", 0); err != nil {
			return err
		}
		if err := qualityReadback(h, c, "scan", false, 0); err != nil {
			return err
		}
		if _, err := qualityDiff(h, c, []string{"--staged", "--json"}, "diff", 0); err != nil {
			return err
		}
		if err := qualityReadback(h, c, "diff", true, 1); err != nil {
			return err
		}
		if _, err := qualityDiff(h, c, []string{"--json"}, "diff", 0); err != nil {
			return err
		}
		if err := qualityReadback(h, c, "diff", false, 0); err != nil {
			return err
		}
		return nil
	}
	if err := writeJSON(h, repo, "src/discount.py", rt.Replace(priceSimple, "price", "discount")); err != nil {
		return err
	}
	if err := writeJSON(h, repo, "src/price.spec.ts", "function example() { if (paid) return 1; return 0; }\n"); err != nil {
		return err
	}
	if err := writeJSON(h, repo, "src/new code.py", "def proxy(item): return fetch(item)\n"); err != nil {
		return err
	}
	staged, err := qualityDiff(h, c, []string{"--json", "--staged", "--no-receipt"}, "diff", 0)
	if err != nil {
		return err
	}
	v, err := field(staged, "files_compared")
	if err != nil {
		return err
	}
	v2, err := parse("[\"src/price.py\"]")
	if err != nil {
		return err
	}
	if err := require(rt.Equal(v, v2), "wrong staged files"); err != nil {
		return err
	}
	v3, err := firstOf(staged, "blocking_worse")
	if err != nil {
		return err
	}
	v4, err := field(v3, "name")
	if err != nil {
		return err
	}
	if err := require(rt.Equal(v4.AsString(), new("price")), "missing price regression"); err != nil {
		return err
	}
	work, err := qualityDiff(h, c, []string{"--json", "--no-receipt"}, "diff", 0)
	if err != nil {
		return err
	}
	v5, err := field(work, "files_compared")
	if err != nil {
		return err
	}
	v6, err := parse(`["src/discount.py","src/new code.py","src/price.py"]`)
	if err != nil {
		return err
	}
	if err := require(rt.Equal(v5, v6), "wrong worktree files"); err != nil {
		return err
	}
	v7, err := field(work, "blocking_worse")
	if err != nil {
		return err
	}
	v8, err := arrayOf(v7)
	if err != nil {
		return err
	}
	if err := require(len(v8) == 0, "unexpected worktree regression"); err != nil {
		return err
	}
	v9, err := firstOf(work, "significant_better")
	if err != nil {
		return err
	}
	v10, err := field(v9, "name")
	if err != nil {
		return err
	}
	if err := require(rt.Equal(v10.AsString(), new("discount")), "missing improvement"); err != nil {
		return err
	}
	v11, err := firstOf(work, "new_trivial_wrappers")
	if err != nil {
		return err
	}
	v12, err := field(v11, "name")
	if err != nil {
		return err
	}
	if err := require(rt.Equal(v12.AsString(), new("proxy")), "missing proxy"); err != nil {
		return err
	}
	all, err := qualityDiff(h, c, []string{"--json", "--include-tests", "--no-receipt"}, "diff", 0)
	if err != nil {
		return err
	}
	v13, err := field(all, "files_compared")
	if err != nil {
		return err
	}
	files, err := arrayOf(v13)
	if err != nil {
		return err
	}
	found := false
	for i := range len(files) {
		if rt.Equal(files[i].AsString(), new("src/price.spec.ts")) {
			found = true
		}
	}
	if err := require(found, "missing tests in diff"); err != nil {
		return err
	}
	v14, err := qualityDiff(h, c, []string{"--staged", "--markdown", "--no-receipt"}, "diff", 0)
	if err != nil {
		return err
	}
	if err := require(strings.Contains(rt.Or(v14.AsString(), ""), "**Worse**"), "missing regression summary"); err != nil {
		return err
	}
	v15, err := qualityDiff(h, c, []string{"--brief", "--no-receipt"}, "diff", 0)
	if err != nil {
		return err
	}
	if err := require(strings.Contains(rt.Or(v15.AsString(), ""), "**Better**"), "missing improvement summary"); err != nil {
		return err
	}
	brief, err := qualityDiff(h, c, []string{"--brief", "--base", "HEAD", "--files", "./src/price.py,src/price.py"}, "diff", 0)
	if err != nil {
		return err
	}
	if err := require(strings.HasPrefix(rt.Or(brief.AsString(), ""), "Code Quality Delta:"), "missing delta"); err != nil {
		return err
	}
	if err := qualityAbsent(h, *c); err != nil {
		return err
	}
	return nil
}

func qualitySuite(h *Host, pair Pair, base string) error {
	for _, label := range []string{"languages", "selection", "text", "arguments", "views", "receipts", "freshness", "acks", "wrappers"} {
		v, err := fixture(h, base, label)
		if err != nil {
			return err
		}
		local, err := gitFixture(h, v)
		if err != nil {
			return err
		}
		diff := label == "views" || label == "receipts"
		gate := label == "freshness" || label == "acks" || label == "wrappers"
		if diff || gate {
			if err := writeJSON(h, local.Repo, ".gitignore", "/.scratch/\n"); err != nil {
				return err
			}
			if gate {
				if err := writeJSON(h, local.Repo, handlerPath, handlerBase); err != nil {
					return err
				}
				if _, err := commitFixture(h, local, "Initial handler"); err != nil {
					return err
				}
			} else {
				if err := writeJSON(h, local.Repo, "src/price.py", priceSimple); err != nil {
					return err
				}
				if err := writeJSON(h, local.Repo, "src/discount.py", rt.Replace(priceNested, "price", "discount")); err != nil {
					return err
				}
				if err := writeJSON(h, local.Repo, "src/price.spec.ts", "function example() { return 1; }\n"); err != nil {
					return err
				}
				if _, err := commitFixture(h, local, "Pricing functions"); err != nil {
					return err
				}
			}
		} else {
			if err := qualitySources(h, local.Repo); err != nil {
				return err
			}
			if _, err := commitFixture(h, local, "Polyglot inputs"); err != nil {
				return err
			}
		}
		var expected []jsonx.Value
		for _, second := range []bool{false, true} {
			if second {
				if gate {
					if err := writeJSON(h, local.Repo, handlerPath, handlerBase); err != nil {
						return err
					}
					if _, err := gitOutput(h, local, []string{"add", handlerPath}); err != nil {
						return err
					}
				}
				scratch := join(local.Repo, ".scratch")
				v2, err := h.Fs.Exists(scratch)
				if err != nil {
					return err
				}
				if v2 {
					if err := h.Fs.Rename(scratch, join(local.Home, "reference-scratch")); err != nil {
						return err
					}
				}
			}
			var writer string
			if second {
				writer = pair.Candidate
			} else {
				writer = pair.Reference
			}
			var reader string
			if second {
				reader = pair.Reference
			} else {
				reader = pair.Candidate
			}
			c := Quality{Local: rt.Clone(local), Writer: writer, Reader: reader, Reference: pair.Reference}
			if gate {
				if err := qualityGateCases(h, &c, label); err != nil {
					return err
				}
			} else if diff {
				if err := qualityDiffCases(h, &c, label); err != nil {
					return err
				}
			} else if err := scanCases(h, &c, label); err != nil {
				return err
			}
			if second {
				if err := compareRecords(label, expected, c.Records); err != nil {
					return err
				}
			} else {
				expected = slices.Clone(c.Records)
			}
		}
		if err := h.Stdio.Write([]byte("ok: quality " + label + "\n")); err != nil {
			return err
		}
	}
	return nil
}
