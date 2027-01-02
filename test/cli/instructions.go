package main

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type Instructions struct {
	Home      string
	Repo      string
	Env       []string
	Exe       string
	Personal  string
	Engine    string
	Confirmed bool
	Records   []jsonx.Value
}

func backupName(path string) bool {
	prefix := ".scratch/agents-md-backup/"
	if !strings.HasPrefix(path, prefix) || len(path) != len(prefix)+15 {
		return false
	}
	for i := range 15 {
		ch := path[len(prefix)+i]
		if i == 8 {
			if ch != 84 {
				return false
			}
		} else if !rt.IsASCIIDigit(ch) {
			return false
		}
	}
	return true
}

func instructionRun(h *Host, c *Instructions, args []string, status byte) (jsonx.Value, error) {
	user := args[0] == "user"
	if user && slices.Contains(args, "--write") {
		if err := require(c.Confirmed, "unconfirmed personal instructions path"); err != nil {
			return jsonx.Value{}, err
		}
	}
	argv := extended(extended([]string{"gate", "agents"}, args), []string{"--root", c.Repo})
	r, err := isolatedRun(h, c.Exe, argv, c.Repo, c.Env, 30000000000)
	if err != nil {
		return jsonx.Value{}, err
	}
	if err := require(r.Status == status, "agents "+jsonx.Encode(args)+": "+strconv.Itoa(int(r.Status))+" "+r.Out+" "+r.Err); err != nil {
		return jsonx.Value{}, err
	}
	v, err := parse(jsonx.Encode(rt.Replace(r.Err, c.Home, "<home>")))
	if err != nil {
		return jsonx.Value{}, err
	}
	c.Records = append(c.Records, v)
	if !slices.Contains(args, "--json") || r.Out == "" {
		v2, err := parse(jsonx.Encode(rt.Replace(r.Out, c.Home, "<home>")))
		if err != nil {
			return jsonx.Value{}, err
		}
		c.Records = append(c.Records, v2)
		var v3 string
		if r.Out == "" {
			v3 = r.Err
		} else {
			v3 = r.Out
		}
		v4, err := parse(jsonx.Encode(v3))
		if err != nil {
			return jsonx.Value{}, err
		}
		return v4, nil
	}
	doc, err := parse(r.Out)
	if err != nil {
		return jsonx.Value{}, err
	}
	var omit []string
	var extra []string
	if args[0] == "check" || args[0] == "--json" {
		v5, err := field(doc, "engine")
		if err != nil {
			return jsonx.Value{}, err
		}
		if err := require(rt.Equal(v5.AsString(), new(c.Engine)), "incorrect agent check engine"); err != nil {
			return jsonx.Value{}, err
		}
		omit = append(omit, "engine")
	}
	v6, v7 := doc.Get("path")
	if result := rt.TryOK(v6, v7, rt.NotFound{}); result.Err == nil {
		if err := require(rt.Equal(result.Value.AsString(), new(c.Personal)), "personal path outside fixture"); err != nil {
			return jsonx.Value{}, err
		}
		if user && !slices.Contains(args, "--write") {
			c.Confirmed = true
		}
		omit = append(omit, "path")
		extra = append(extra, `"path":"<home>/.claude/CLAUDE.md"`)
	}
	v8, v9 := doc.Get("backup")
	if result2 := rt.TryOK(v8, v9, rt.NotFound{}); result2.Err == nil && !rt.Equal(result2.Value, jsonx.Value{}) {
		if err := require(backupName(rt.Or(result2.Value.AsString(), "")), "invalid backup path"); err != nil {
			return jsonx.Value{}, err
		}
		omit = append(omit, "backup")
		extra = append(extra, `"backup":".scratch/agents-md-backup/<time>"`)
	}
	v10, err := jsonWithout(doc, omit, extra)
	if err != nil {
		return jsonx.Value{}, err
	}
	c.Records = append(c.Records, v10)
	return doc, nil
}

func instructionText(h *Host, c *Instructions, args []string, status byte, fragment string) error {
	out, err := instructionRun(h, c, args, status)
	if err != nil {
		return err
	}
	if err := require(strings.Contains(rt.Or(out.AsString(), ""), fragment), "expected "+fragment+" in "+out.Encode()); err != nil {
		return err
	}
	return nil
}

func instructionRead(h *Host, c *Instructions, path string) (string, error) {
	text, err := h.Fs.ReadText(join(c.Repo, path))
	if err != nil {
		return "", Failure{Message: "cannot read " + path}
	}
	v, err := parse(jsonx.Encode(text))
	if err != nil {
		return "", err
	}
	c.Records = append(c.Records, v)
	return text, nil
}

func instructionStatus(doc jsonx.Value, expected string) error {
	v, err := field(doc, "status")
	if err != nil {
		return err
	}
	if err := require(rt.Equal(v.AsString(), new(expected)), "expected "+expected+" in "+doc.Encode()); err != nil {
		return err
	}
	return nil
}

func instructionFiles(doc jsonx.Value, statuses []string) error {
	v, err := field(doc, "files")
	if err != nil {
		return err
	}
	files, err := arrayOf(v)
	if err != nil {
		return err
	}
	if err := require(len(files) == len(statuses), "wrong managed document count"); err != nil {
		return err
	}
	for i := range len(files) {
		if err := instructionStatus(files[i], statuses[i]); err != nil {
			return err
		}
	}
	return nil
}

func instructionIssues(doc jsonx.Value, fragment string) (int, error) {
	v, err := field(doc, "issues")
	if err != nil {
		return 0, err
	}
	issues, err := arrayOf(v)
	if err != nil {
		return 0, err
	}
	total := 0
	for i := range len(issues) {
		if strings.Contains(rt.Or(issues[i].AsString(), ""), fragment) {
			total++
		}
	}
	return total, nil
}

func instructionBuild(h *Host, c *Instructions, overwrite bool) error {
	managed := []string{"AGENTS.md", "CLAUDE.md", ".omp/RULES.md"}
	args := []string{"build"}
	if overwrite {
		for _, file := range managed {
			if err := writeJSON(h, c.Repo, file, "old "+file+"\n"); err != nil {
				return err
			}
		}
		args = append(args, "--overwrite")
	} else {
		if err := writeJSON(h, c.Repo, "AGENTS.md", "# Local notes\nKeep this.\n"); err != nil {
			return err
		}
		if err := writeJSON(h, c.Repo, "CLAUDE.md", "# Local import\n@AGENTS.md\n"); err != nil {
			return err
		}
		if err := writeJSON(h, c.Repo, "Cargo.toml", "[workspace]\n"); err != nil {
			return err
		}
		if err := writeJSON(h, c.Repo, "package.json", `{"scripts":{"typecheck":"tsc","lint":"eslint","test":"node --test"}}`); err != nil {
			return err
		}
		if err := writeJSON(h, c.Repo, "pyproject.toml", "[tool.ruff]\n[tool.pytest.ini_options]\n"); err != nil {
			return err
		}
		if err := writeJSON(h, c.Repo, "src/page.tsx", "export function View() { return <main />; }\n"); err != nil {
			return err
		}
	}
	preview, err := instructionRun(h, c, extended(args, []string{"--dry-run", "--json"}), 0)
	if err != nil {
		return err
	}
	v, err := field(preview, "files")
	if err != nil {
		return err
	}
	files, err := arrayOf(v)
	if err != nil {
		return err
	}
	v2, err := field(preview, "dry_run")
	if err != nil {
		return err
	}
	if err := require(rt.Equal(v2.AsBool(), new(true)) && len(files) == 3, "bad build preview"); err != nil {
		return err
	}
	if overwrite {
		v3, err := field(preview, "backup")
		if err != nil {
			return err
		}
		ok := rt.Equal(v3, jsonx.Value{})
		if ok {
			v4, err := h.Fs.Exists(join(c.Repo, ".scratch/agents-md-backup"))
			if err != nil {
				return err
			}
			ok = !v4
		}
		if err := require(ok, "preview created backups"); err != nil {
			return err
		}
		for _, file := range managed {
			v5, err := instructionRead(h, c, file)
			if err != nil {
				return err
			}
			if err := require(v5 == "old "+file+"\n", "preview changed "+file); err != nil {
				return err
			}
		}
	} else {
		if err := instructionFiles(preview, []string{"would change", "up to date", "would change"}); err != nil {
			return err
		}
		v3, err := field(files[0], "preview")
		if err != nil {
			return err
		}
		text := rt.Or(v3.AsString(), "")
		for _, command := range []string{"npm run lint", "npm run typecheck", "cargo test", "pytest", "ruff check .", "npm test", "TASTE.md"} {
			if err := require(strings.Contains(text, command), "missing project check "+command); err != nil {
				return err
			}
		}
		v4, err := instructionRead(h, c, "AGENTS.md")
		if err != nil {
			return err
		}
		if err := require(v4 == "# Local notes\nKeep this.\n", "preview changed AGENTS.md"); err != nil {
			return err
		}
		v5, err := h.Fs.Exists(join(c.Repo, ".omp/RULES.md"))
		if err != nil {
			return err
		}
		if err := require(!v5, "preview created rules"); err != nil {
			return err
		}
	}
	built, err := instructionRun(h, c, extended(args, []string{"--json"}), 0)
	if err != nil {
		return err
	}
	if !overwrite {
		if err := instructionFiles(built, []string{"written", "up to date", "created"}); err != nil {
			return err
		}
	}
	for i := range len(files) {
		v6, err := field(files[i], "file")
		if err != nil {
			return err
		}
		path := rt.Or(v6.AsString(), "")
		if err := require(path == managed[i], "unexpected managed path "+path); err != nil {
			return err
		}
		v7, err := field(files[i], "preview")
		if err != nil {
			return err
		}
		text2 := rt.Or(v7.AsString(), "")
		if overwrite {
			v8, err := field(built, "backup")
			if err != nil {
				return err
			}
			backup := rt.Or(v8.AsString(), "")
			if err := require(backupName(backup) && strings.HasPrefix(text2, "# "), "invalid backup or new heading"); err != nil {
				return err
			}
			v9, err := instructionRead(h, c, join(backup, path))
			if err != nil {
				return err
			}
			if err := require(v9 == "old "+path+"\n", "missing original "+path); err != nil {
				return err
			}
		}
		v10, err := instructionRead(h, c, path)
		if err != nil {
			return err
		}
		if err := require(v10 == text2, "preview mismatch for "+path); err != nil {
			return err
		}
	}
	if !overwrite {
		v6, err := instructionRead(h, c, "CLAUDE.md")
		if err != nil {
			return err
		}
		if err := require(v6 == "# Local import\n@AGENTS.md\n", "lost local import"); err != nil {
			return err
		}
	}
	if err := instructionText(h, c, []string{"check"}, 0, "agents [OK]"); err != nil {
		return err
	}
	if !overwrite {
		v7, err := instructionRun(h, c, []string{"build", "--json"}, 0)
		if err != nil {
			return err
		}
		if err := instructionFiles(v7, []string{"up to date", "up to date", "up to date"}); err != nil {
			return err
		}
	}
	return nil
}

// The reference predates managed-script validation. Exercise the new contract
// after comparing every shared build result.
func instructionDrift(h *Host, c *Instructions) error {
	original, err := instructionRead(h, c, "AGENTS.md")
	if err != nil {
		return err
	}
	if err := writeJSON(h, c.Repo, "package.json", `{"scripts":{"verify":"check","test":"node --test"}}`); err != nil {
		return err
	}
	stale, err := instructionRun(h, c, []string{"check", "--json"}, 1)
	if err != nil {
		return err
	}
	for _, name := range []string{"AGENTS.md:", ".omp/RULES.md:", "npm run lint", "npm run typecheck"} {
		v, err := instructionIssues(stale, name)
		if err != nil {
			return err
		}
		if err := require(v == 2, "unexpected missing script diagnostics for "+name); err != nil {
			return err
		}
	}
	preview, err := instructionRun(h, c, []string{"build", "--dry-run", "--json"}, 0)
	if err != nil {
		return err
	}
	v, err := firstOf(preview, "files")
	if err != nil {
		return err
	}
	v2, err := field(v, "preview")
	if err != nil {
		return err
	}
	proposed := rt.Or(v2.AsString(), "")
	if err := require(!strings.Contains(proposed, "npm run lint") && strings.Contains(proposed, "Keep this."), "repair did not preserve local notes"); err != nil {
		return err
	}
	v3, err := instructionRead(h, c, "AGENTS.md")
	if err != nil {
		return err
	}
	if err := require(v3 == original, "preview changed managed instructions"); err != nil {
		return err
	}
	if _, err := instructionRun(h, c, []string{"build", "--json"}, 0); err != nil {
		return err
	}
	repaired, err := instructionRun(h, c, []string{"check", "--json"}, 0)
	if err != nil {
		return err
	}
	v4, err := field(repaired, "ok")
	if err != nil {
		return err
	}
	if err := require(rt.Equal(v4.AsBool(), new(true)), "repair left stale checks"); err != nil {
		return err
	}
	return nil
}

func instructionMarkers(h *Host, c *Instructions) error {
	begin := "<!-- deepmodebot:begin -->"
	end := "<!-- deepmodebot:end -->"
	block := begin + "\r\nold\r\n" + end + "\r\n"
	fenced := "~~~md\n" + end + "\n~~~\n"
	if err := writeJSON(h, c.Repo, "AGENTS.md", fenced+block+"Keep prose\n"+block); err != nil {
		return err
	}
	if err := writeJSON(h, c.Repo, "CLAUDE.md", begin+"\n"+block+end+"\n"); err != nil {
		return err
	}
	check := []string{"check", "--json"}
	v, err := instructionRun(h, c, check, 1)
	if err != nil {
		return err
	}
	v2, err := instructionIssues(v, "duplicate or nested")
	if err != nil {
		return err
	}
	if err := require(v2 == 2, "missing duplicate warnings"); err != nil {
		return err
	}
	if _, err := instructionRun(h, c, []string{"build"}, 0); err != nil {
		return err
	}
	text, err := instructionRead(h, c, "AGENTS.md")
	if err != nil {
		return err
	}
	if err := require(strings.HasPrefix(text, fenced) && strings.Contains(text, "Keep prose"), "lost fenced or local text"); err != nil {
		return err
	}
	if err := require(len(rt.Split(text, "<!-- deepmodebot:begin")) == 2, "duplicate begin marker"); err != nil {
		return err
	}
	v3, err := instructionRead(h, c, "CLAUDE.md")
	if err != nil {
		return err
	}
	if err := require(len(rt.Split(v3, "@AGENTS.md")) == 2, "wrong import count"); err != nil {
		return err
	}
	v4, err := instructionRun(h, c, check, 0)
	if err != nil {
		return err
	}
	v5, err := field(v4, "ok")
	if err != nil {
		return err
	}
	if err := require(rt.Equal(v5.AsBool(), new(true)), "rebuilt check failed"); err != nil {
		return err
	}
	if err := writeJSON(h, c.Repo, "AGENTS.md", "user text\n"); err != nil {
		return err
	}
	if err := writeJSON(h, c.Repo, ".omp/RULES.md", begin+"\n"); err != nil {
		return err
	}
	if err := instructionText(h, c, []string{"build"}, 1, "without its end marker"); err != nil {
		return err
	}
	v6, err := instructionRead(h, c, "AGENTS.md")
	if err != nil {
		return err
	}
	if err := require(v6 == "user text\n", "partial write"); err != nil {
		return err
	}
	if err := writeJSON(h, c.Repo, ".omp/RULES.md", end+"\n"); err != nil {
		return err
	}
	if err := instructionText(h, c, []string{"build"}, 1, "without a matching begin"); err != nil {
		return err
	}
	v7, err := h.Fs.Exists(join(c.Repo, ".scratch/agents-md-backup"))
	if err != nil {
		return err
	}
	if err := require(!v7, "unexpected backup"); err != nil {
		return err
	}
	if err := writeJSON(h, c.Repo, "AGENTS.md", strings.Repeat("line\n", 201)); err != nil {
		return err
	}
	if err := writeJSON(h, c.Repo, ".omp/RULES.md", strings.Repeat("line\n", 121)); err != nil {
		return err
	}
	v8, err := instructionRun(h, c, check, 1)
	if err != nil {
		return err
	}
	v9, err := instructionIssues(v8, "budget")
	if err != nil {
		return err
	}
	if err := require(v9 == 2, "wrong budget warnings"); err != nil {
		return err
	}
	return nil
}

func instructionMirror(h *Host, c *Instructions) error {
	dest := ".agents/skills/verify-demo"
	other := ".agents/skills/verify-new/SKILL.md"
	orphan := ".agents/skills/verify-own/SKILL.md"
	if err := writeJSON(h, c.Repo, ".omp/skills/verify-demo/SKILL.md", "canonical\n"); err != nil {
		return err
	}
	if err := writeJSON(h, c.Repo, ".omp/skills/verify-demo/features/one.md", "one\n"); err != nil {
		return err
	}
	if err := writeJSON(h, c.Repo, ".omp/skills/verify-new/SKILL.md", "new\n"); err != nil {
		return err
	}
	if err := writeJSON(h, c.Repo, dest+"/SKILL.md", "canonical\n"); err != nil {
		return err
	}
	if err := writeJSON(h, c.Repo, dest+"/features/one.md", "drift\n"); err != nil {
		return err
	}
	if err := writeJSON(h, c.Repo, dest+"/stale.md", "obsolete\n"); err != nil {
		return err
	}
	if err := writeJSON(h, c.Repo, orphan, "keep\n"); err != nil {
		return err
	}
	check, err := instructionRun(h, c, []string{"check", "--json"}, 1)
	if err != nil {
		return err
	}
	for _, issue := range []string{"features/one.md, stale.md", "verify-new", "no canonical counterpart"} {
		v, err := instructionIssues(check, issue)
		if err != nil {
			return err
		}
		if err := require(v > 0, "missing issue "+issue); err != nil {
			return err
		}
	}
	preview, err := instructionRun(h, c, []string{"build", "--dry-run", "--json"}, 0)
	if err != nil {
		return err
	}
	v, err := field(preview, "files")
	if err != nil {
		return err
	}
	v2, err := arrayOf(v)
	if err != nil {
		return err
	}
	if err := require(len(v2) == 6, "wrong mirror preview size"); err != nil {
		return err
	}
	v3, err := instructionRead(h, c, dest+"/features/one.md")
	if err != nil {
		return err
	}
	if err := require(v3 == "drift\n", "preview changed mirror"); err != nil {
		return err
	}
	stale := join(c.Repo, dest+"/stale.md")
	v4, err := h.Fs.Exists(stale)
	if err != nil {
		return err
	}
	ok := v4
	if ok {
		v5, err := h.Fs.Exists(join(c.Repo, other))
		if err != nil {
			return err
		}
		ok = !v5
	}
	if err := require(ok, "preview changed files"); err != nil {
		return err
	}
	built, err := instructionRun(h, c, []string{"build", "--json"}, 0)
	if err != nil {
		return err
	}
	v6, err := field(built, "files")
	if err != nil {
		return err
	}
	files, err := arrayOf(v6)
	if err != nil {
		return err
	}
	removed := false
	for i := range len(files) {
		v7, err := field(files[i], "file")
		if err != nil {
			return err
		}
		if rt.Equal(v7.AsString(), new(dest+"/stale.md")) {
			if err := instructionStatus(files[i], "removed"); err != nil {
				return err
			}
			removed = true
		}
	}
	ok2 := removed
	if ok2 {
		v7, err := h.Fs.Exists(stale)
		if err != nil {
			return err
		}
		ok2 = !v7
	}
	if err := require(ok2, "stale mirror not removed"); err != nil {
		return err
	}
	v8, err := instructionRead(h, c, dest+"/features/one.md")
	if err != nil {
		return err
	}
	if err := require(v8 == "one\n", "nested mirror differs"); err != nil {
		return err
	}
	v9, err := instructionRead(h, c, other)
	if err != nil {
		return err
	}
	if err := require(v9 == "new\n", "missing mirror"); err != nil {
		return err
	}
	v10, err := instructionRead(h, c, orphan)
	if err != nil {
		return err
	}
	if err := require(v10 == "keep\n", "orphan changed"); err != nil {
		return err
	}
	audit, err := instructionRun(h, c, []string{"check", "--json"}, 1)
	if err != nil {
		return err
	}
	v11, err := field(audit, "issues")
	if err != nil {
		return err
	}
	v12, err := arrayOf(v11)
	if err != nil {
		return err
	}
	if err := require(len(v12) == 1, "expected orphan warning"); err != nil {
		return err
	}
	return nil
}

func instructionLink(h *Host, c *Instructions) error {
	if err := writeJSON(h, c.Repo, "local-copy/RULES.md", "safe\n"); err != nil {
		return err
	}
	link := join(c.Repo, ".omp")
	target := join(c.Repo, "local-copy")
	if sys.Target() == sys.Windows {
		found := h.Env.Var("SystemRoot")
		if found == nil {
			return Failure{Message: "missing Windows directory"}
		}
		root := *found
		shell := join(root, "System32\\cmd.exe")
		v, err := isolatedRun(h, shell, []string{"/d", "/c", "mklink", "/J", ".omp", "local-copy"}, c.Repo, c.Env, 15000000000)
		if err != nil {
			return err
		}
		if _, err := success(v); err != nil {
			return err
		}
	} else if err := h.Fs.Symlink(target, link); err != nil {
		return err
	}
	v, err := h.Fs.Resolve(link)
	if err != nil {
		return err
	}
	v2, err := h.Fs.Resolve(target)
	if err != nil {
		return err
	}
	if err := require(v == v2, "junction target mismatch"); err != nil {
		return err
	}
	if err := instructionText(h, c, []string{"build"}, 1, "symlink or junction"); err != nil {
		return err
	}
	for _, file := range []string{"AGENTS.md", "CLAUDE.md"} {
		v3, err := h.Fs.Exists(join(c.Repo, file))
		if err != nil {
			return err
		}
		if err := require(!v3, "partial write of "+file); err != nil {
			return err
		}
	}
	if err := h.Fs.Remove(link); err != nil {
		return err
	}
	v3, err := instructionRead(h, c, "local-copy/RULES.md")
	if err != nil {
		return err
	}
	if err := require(v3 == "safe\n", "linked target changed"); err != nil {
		return err
	}
	return nil
}

func instructionUser(h *Host, c *Instructions) error {
	inspect := []string{"user", "--json"}
	write := []string{"user", "--write", "--json"}
	preview, err := instructionRun(h, c, inspect, 0)
	if err != nil {
		return err
	}
	if err := instructionStatus(preview, "would change"); err != nil {
		return err
	}
	v, err := h.Fs.Exists(c.Personal)
	if err != nil {
		return err
	}
	if err := require(!v, "preview wrote personal instructions"); err != nil {
		return err
	}
	v2, err := instructionRun(h, c, write, 0)
	if err != nil {
		return err
	}
	if err := instructionStatus(v2, "created"); err != nil {
		return err
	}
	v3, err := field(preview, "content")
	if err != nil {
		return err
	}
	v5 := v3.AsString()
	v4, err := h.Fs.ReadText(c.Personal)
	if err != nil {
		return Failure{Message: "cannot read personal instructions"}
	}
	if err := require(rt.Equal(v5, new(v4)), "personal preview mismatch"); err != nil {
		return err
	}
	v6, err := instructionRun(h, c, inspect, 0)
	if err != nil {
		return err
	}
	if err := instructionStatus(v6, "unchanged"); err != nil {
		return err
	}
	v7, err := instructionRun(h, c, write, 0)
	if err != nil {
		return err
	}
	if err := instructionStatus(v7, "up to date"); err != nil {
		return err
	}
	if err := h.Fs.WriteText(c.Personal, "Personal notes\n"); err != nil {
		return err
	}
	result, err := instructionRun(h, c, write, 0)
	if err != nil {
		return err
	}
	if err := instructionStatus(result, "written"); err != nil {
		return err
	}
	v8, err := h.Fs.ReadText(c.Personal + ".bak")
	if err != nil {
		return Failure{Message: "cannot read personal instructions"}
	}
	if err := require(v8 == "Personal notes\n", "lost previous personal file"); err != nil {
		return err
	}
	contentValue, err := h.Fs.ReadText(c.Personal)
	if err != nil {
		return Failure{Message: "cannot read personal instructions"}
	}
	v9, err := field(result, "content")
	if err != nil {
		return err
	}
	if err := require(rt.Equal(v9.AsString(), new(contentValue)) && strings.Contains(contentValue, "Personal notes"), "personal notes lost"); err != nil {
		return err
	}
	v10, err := h.Fs.Exists(join(c.Repo, "CLAUDE.md"))
	if err != nil {
		return err
	}
	if err := require(!v10, "user write changed repo"); err != nil {
		return err
	}
	return nil
}

func instructionsSuite(h *Host, pair Pair, base string) error {
	scratch, err := h.Fs.Resolve(".scratch")
	if err != nil {
		return err
	}
	v2 := rt.HostFlavor()
	v, err := h.Fs.Resolve(base)
	if err != nil {
		return err
	}
	v3, _ := rt.ParentPathIn(v2, v)
	if err := require(v3 == scratch, "expected scratch fixture"); err != nil {
		return err
	}
	for _, label := range []string{"usage", "build", "markers", "overwrite", "mirror", "link", "user"} {
		var expected []jsonx.Value
		for _, side := range []string{"reference", "candidate"} {
			home, err := fixture(h, base, "agents-"+label+"-"+side)
			if err != nil {
				return err
			}
			repo, err := fixture(h, home, "repo")
			if err != nil {
				return err
			}
			v4, err := h.Fs.Resolve(home)
			if err != nil {
				return err
			}
			ok := v4 == home
			if ok {
				v5, err := h.Fs.Resolve(repo)
				if err != nil {
					return err
				}
				ok = v5 == join(home, "repo")
			}
			if err := require(ok, "unexpected home or repository"); err != nil {
				return err
			}
			v6, err := fixture(h, home, "bin")
			if err != nil {
				return err
			}
			env := isolatedEnv(h, home, home, v6)
			var exe string
			if side == "reference" {
				exe = pair.Reference
			} else {
				exe = pair.Candidate
			}
			personal := join(join(home, ".claude"), "CLAUDE.md")
			var engine string
			if side == "reference" {
				engine = "rust"
			} else {
				engine = "go"
			}
			c := Instructions{Home: home, Repo: repo, Env: env, Exe: exe, Personal: personal, Engine: engine}
			switch label {
			case "usage":
				if err := instructionText(h, &c, []string{"--help"}, 0, "Usage: dmb gate agents"); err != nil {
					return err
				}
				if err := instructionText(h, &c, []string{"build", "--invalid"}, 2, "unexpected argument"); err != nil {
					return err
				}
				audit, err := instructionRun(h, &c, []string{"--json"}, 1)
				if err != nil {
					return err
				}
				v7, err := field(audit, "issues")
				if err != nil {
					return err
				}
				v8, err := parse(`["AGENTS.md is missing","CLAUDE.md is missing",".omp/RULES.md is missing"]`)
				if err != nil {
					return err
				}
				if err := require(rt.Equal(v7, v8), "wrong missing files"); err != nil {
					return err
				}
				if err := instructionText(h, &c, []string{"check"}, 1, "agents [FAIL]"); err != nil {
					return err
				}
			case "markers":
				if err := instructionMarkers(h, &c); err != nil {
					return err
				}
			case "mirror":
				if err := instructionMirror(h, &c); err != nil {
					return err
				}
			case "link":
				if err := instructionLink(h, &c); err != nil {
					return err
				}
			case "user":
				if err := instructionUser(h, &c); err != nil {
					return err
				}
			default:
				if err := instructionBuild(h, &c, label == "overwrite"); err != nil {
					return err
				}
			}
			if side == "reference" {
				expected = slices.Clone(c.Records)
			} else {
				if err := compareRecords(label, expected, c.Records); err != nil {
					return err
				}
				if label == "build" {
					if err := instructionDrift(h, &c); err != nil {
						return err
					}
				}
			}
		}
		if err := h.Stdio.Write([]byte("ok: gate agents " + label + "\n")); err != nil {
			return err
		}
	}
	return nil
}
