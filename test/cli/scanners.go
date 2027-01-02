package main

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type ScannerCase struct {
	Local   GitFixture
	Exe     string
	Gate    string
	Records []string
}

func scannerRun(h *Host, c *ScannerCase, status byte, args []string) (string, error) {
	argv := extended(extended([]string{"gate", c.Gate}, args), []string{"--root", c.Local.Repo})
	r, err := isolatedRun(h, c.Exe, argv, c.Local.Repo, c.Local.Env, 30000000000)
	if err != nil {
		return "", err
	}
	if err := require(r.Status == status, jsonx.Encode(argv)+" expected "+strconv.Itoa(int(status))+" got "+strconv.Itoa(int(r.Status))+": "+r.Out+" "+r.Err); err != nil {
		return "", err
	}
	c.Records = append(c.Records, r.Out)
	c.Records = append(c.Records, r.Err)
	return r.Out, nil
}

func scannerFile(h *Host, c *ScannerCase, path string) (string, error) {
	text, err := h.Fs.ReadText(join(c.Local.Repo, path))
	if err != nil {
		return "", Failure{Message: "could not read " + path}
	}
	c.Records = append(c.Records, text)
	return text, nil
}

func scannerCase(h *Host, c *ScannerCase, label string) error {
	repo := c.Local.Repo
	if label == "usage" {
		v, err := scannerRun(h, c, 0, []string{"--help"})
		if err != nil {
			return err
		}
		if err := require(strings.Contains(v, "Usage:"), "missing scanner usage"); err != nil {
			return err
		}
		if _, err := scannerRun(h, c, 2, []string{"--unknown"}); err != nil {
			return err
		}
		if c.Gate != "structure" {
			if _, err := scannerRun(h, c, 2, []string{"--files"}); err != nil {
				return err
			}
		}
	} else if label == "queries" {
		if err := writeJSON(h, repo, "src/load.py", `async def load():
    requests.get(url)
    for item in items:
        await db.execute(item)
        await process(item)
        await asyncio.sleep(1)
`); err != nil {
			return err
		}
		if err := writeJSON(h, repo, "src/tests/query.sql", "PRAGMA synchronous = FULL;"); err != nil {
			return err
		}
		if err := writeJSON(h, repo, "node_modules/vendor.py", "async def fetch():\n    requests.post(url)"); err != nil {
			return err
		}
		v, err := scannerRun(h, c, 1, []string{"--json", "--fail-on-high"})
		if err != nil {
			return err
		}
		report, err := parse(v)
		if err != nil {
			return err
		}
		v2, err := field(report, "findings")
		if err != nil {
			return err
		}
		rows, err := arrayOf(v2)
		if err != nil {
			return err
		}
		var ids []string
		for i := range len(rows) {
			v3, err := field(rows[i], "rule_id")
			if err != nil {
				return err
			}
			ids = append(ids, rt.Or(v3.AsString(), ""))
		}
		if err := require(rt.Equal(ids, []string{"PERF-ASYNC-001", "PERF-DB-001", "PERF-ASYNC-002"}), "unexpected query findings"); err != nil {
			return err
		}
		v3, err := scannerRun(h, c, 1, []string{"--json", "--include-tests"})
		if err != nil {
			return err
		}
		all, err := parse(v3)
		if err != nil {
			return err
		}
		v4, err := field(all, "findings")
		if err != nil {
			return err
		}
		v5, err := arrayOf(v4)
		if err != nil {
			return err
		}
		if err := require(len(v5) == 4, "missing test query"); err != nil {
			return err
		}
		selected, err := scannerRun(h, c, 0, []string{"--files", "src/tests/query.sql", "--fail-on-high"})
		if err != nil {
			return err
		}
		if err := require(strings.Contains(selected, "PERF-SQLITE-002"), "missing SQLite finding"); err != nil {
			return err
		}
		v6, err := scannerRun(h, c, 1, []string{"--json", "--files", "missing", "src/load.py"})
		if err != nil {
			return err
		}
		v7, err := parse(v6)
		if err != nil {
			return err
		}
		if err := count(v7, "files", 1); err != nil {
			return err
		}
	} else if label == "timers" {
		if err := writeJSON(h, repo, "service.ts", `async function fill(keys:string[]) {
  for (const key of keys) {
    await new Promise(resolve => setTimeout(resolve, 30));
    await fetch(key);
    db.query(key);
  }
}
`); err != nil {
			return err
		}
		v, err := scannerRun(h, c, 1, []string{"--json", "--fail-on-high"})
		if err != nil {
			return err
		}
		report, err := parse(v)
		if err != nil {
			return err
		}
		v2, err := field(report, "findings")
		if err != nil {
			return err
		}
		rows, err := arrayOf(v2)
		if err != nil {
			return err
		}
		if err := require(len(rows) == 2, "unexpected timer finding count"); err != nil {
			return err
		}
		if err := count(rows[0], "line", 4); err != nil {
			return err
		}
		if err := count(rows[1], "line", 5); err != nil {
			return err
		}
	} else if label == "languages" {
		if err := writeJSON(h, repo, "main.go", "import \"github.com/gin-contrib/gzip\""); err != nil {
			return err
		}
		if err := writeJSON(h, repo, "main.sql", "PRAGMA mmap_size=0;\nSELECT * FROM users LIMIT 30 OFFSET 40;\n"); err != nil {
			return err
		}
		if err := writeJSON(h, repo, "reader.cs", "using var stream = new GZipStream(data, mode);"); err != nil {
			return err
		}
		if err := writeJSON(h, repo, "map.cpp", "std::unordered_map<int,int> seen;"); err != nil {
			return err
		}
		v, err := scannerRun(h, c, 1, []string{"--json"})
		if err != nil {
			return err
		}
		report, err := parse(v)
		if err != nil {
			return err
		}
		v2, err := field(report, "findings")
		if err != nil {
			return err
		}
		rows, err := arrayOf(v2)
		if err != nil {
			return err
		}
		if err := require(len(rows) == 4, "expected four performance findings"); err != nil {
			return err
		}
		if _, err := scannerRun(h, c, 1, []string{"--fail-on-high"}); err != nil {
			return err
		}
		if _, err := scannerRun(h, c, 0, []string{"--advisory"}); err != nil {
			return err
		}
		if _, err := scannerRun(h, c, 1, []string{"--advisory", "--fail-on-high"}); err != nil {
			return err
		}
	} else if label == "composition" {
		if err := writeJSON(h, repo, "src/compositions/Hero.tsx", `import {useCurrentFrame} from "remotion";
const jitter = Math.random();
const now = Date.now();
`); err != nil {
			return err
		}
		if err := writeJSON(h, repo, "src/App.tsx", "const x = Math.random();"); err != nil {
			return err
		}
		v, err := scannerRun(h, c, 1, []string{"scan", "--json", "--fail-on-p1"})
		if err != nil {
			return err
		}
		report, err := parse(v)
		if err != nil {
			return err
		}
		v2, err := field(report, "findings")
		if err != nil {
			return err
		}
		rows, err := arrayOf(v2)
		if err != nil {
			return err
		}
		if err := count(report, "motion_files", 1); err != nil {
			return err
		}
		found := false
		for i := range len(rows) {
			v3, err := field(rows[i], "rule")
			if err != nil {
				return err
			}
			if rt.Equal(v3.AsString(), new("motion-nondeterministic-random")) {
				found = true
			}
		}
		if err := require(found, "missing random finding"); err != nil {
			return err
		}
		if err := qualityBool(report, "storyboard_present", false); err != nil {
			return err
		}
		if _, err := scannerRun(h, c, 0, []string{"init"}); err != nil {
			return err
		}
		v3, err := scannerFile(h, c, "STORYBOARD.md")
		if err != nil {
			return err
		}
		if err := require(len(v3) > 100, "short storyboard"); err != nil {
			return err
		}
		v4, err := scannerRun(h, c, 1, []string{"--json", "--fail-on-p1"})
		if err != nil {
			return err
		}
		v5, err := parse(v4)
		if err != nil {
			return err
		}
		if err := qualityBool(v5, "storyboard_present", true); err != nil {
			return err
		}
	} else if label == "export" {
		if err := writeJSON(h, repo, "export.js", `spawn("ffmpeg", ["-i","a.mov","-c:v","libx264","-c:a","aac","b.mp4"]);`); err != nil {
			return err
		}
		v, err := scannerRun(h, c, 1, []string{"--json", "--fail-on-p1"})
		if err != nil {
			return err
		}
		report, err := parse(v)
		if err != nil {
			return err
		}
		v2, err := field(report, "findings")
		if err != nil {
			return err
		}
		rows, err := arrayOf(v2)
		if err != nil {
			return err
		}
		if err := require(len(rows) > 0, "export missing findings"); err != nil {
			return err
		}
		if err := count(report, "motion_files", 0); err != nil {
			return err
		}
	} else if label == "index" {
		if err := writeJSON(h, repo, "notes/idea.md", "# Idea\n"); err != nil {
			return err
		}
		if _, err := scannerRun(h, c, 0, []string{"init"}); err != nil {
			return err
		}
		v, err := scannerRun(h, c, 0, []string{"init"})
		if err != nil {
			return err
		}
		if err := require(strings.Contains(v, "nothing to add"), "init repeated changes"); err != nil {
			return err
		}
		if _, err := scannerRun(h, c, 0, []string{"index", "notes"}); err != nil {
			return err
		}
		v2, err := scannerFile(h, c, "notes/_index.md")
		if err != nil {
			return err
		}
		if err := require(strings.Contains(v2, "idea"), "missing idea index"); err != nil {
			return err
		}
		if _, err := scannerRun(h, c, 1, []string{"index", "../outside"}); err != nil {
			return err
		}
	} else if label == "empty" {
		v, err := scannerRun(h, c, 1, []string{"scan", "--json"})
		if err != nil {
			return err
		}
		report, err := parse(v)
		if err != nil {
			return err
		}
		v2, err := field(report, "findings")
		if err != nil {
			return err
		}
		rows, err := arrayOf(v2)
		if err != nil {
			return err
		}
		if err := qualityBool(report, "required", false); err != nil {
			return err
		}
		ok := len(rows) > 0
		if ok {
			v3, err := field(rows[0], "rule")
			if err != nil {
				return err
			}
			ok = rt.Equal(v3.AsString(), new("entry-missing"))
		}
		if err := require(ok, "missing entry finding"); err != nil {
			return err
		}
		if _, err := scannerRun(h, c, 1, []string{"--staged"}); err != nil {
			return err
		}
	} else {
		return Failure{Message: "unknown scanner case " + label}
	}
	return nil
}

func scannerSuite(h *Host, pair Pair, base string) error {
	for _, gate := range []string{"perf", "motion", "structure"} {
		cases := []string{"usage"}
		if gate == "perf" {
			cases = extended(cases, []string{"queries", "timers", "languages"})
		} else if gate == "motion" {
			cases = extended(cases, []string{"composition", "export"})
		} else {
			cases = extended(cases, []string{"index", "empty"})
		}
		for _, label := range cases {
			name := gate + "-" + label
			var expected []string
			for _, second := range []bool{false, true} {
				v, err := fixture(h, base, name)
				if err != nil {
					return err
				}
				local, err := gitFixture(h, v)
				if err != nil {
					return err
				}
				var exe string
				if second {
					exe = pair.Candidate
				} else {
					exe = pair.Reference
				}
				c := ScannerCase{Local: local, Exe: exe, Gate: gate}
				if err := scannerCase(h, &c, label); err != nil {
					return err
				}
				if !second {
					expected = slices.Clone(c.Records)
					if err := h.Fs.Rename(join(base, name), join(base, name+"-reference")); err != nil {
						return err
					}
				} else {
					if err := require(len(c.Records) == len(expected), name+" output count differs"); err != nil {
						return err
					}
					for i := range len(expected) {
						if err := require(c.Records[i] == expected[i], name+" output "+strconv.Itoa(i)+" differs: "+c.Records[i]+" vs "+expected[i]); err != nil {
							return err
						}
					}
				}
			}
			if err := h.Stdio.Write([]byte("ok: gate " + gate + " " + label + "\n")); err != nil {
				return err
			}
		}
	}
	return nil
}
