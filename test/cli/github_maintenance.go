package main

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type Maintenance struct {
	Local   GitFixture
	Exe     string
	Records []jsonx.Value
	Errors  []string
}

func maintRun(h *Host, c *Maintenance, args []string, status byte) (jsonx.Value, error) {
	r, err := inputRun(h, c.Local, c.Exe, extended([]string{"github-app"}, args), "", 30000000000)
	if err != nil {
		return jsonx.Value{}, err
	}
	if err := require(r.Status == status, "maintenance "+jsonx.Encode(args)+": "+strconv.Itoa(int(r.Status))+" "+r.Out+" "+r.Err); err != nil {
		return jsonx.Value{}, err
	}
	var doc jsonx.Value
	if slices.Contains(args, "--json") {
		v, err := parse(r.Out)
		if err != nil {
			return jsonx.Value{}, err
		}
		doc = v
	} else {
		v, err := parse(jsonx.Encode(rt.Replace(r.Out, "\r\n", "\n")))
		if err != nil {
			return jsonx.Value{}, err
		}
		doc = v
	}
	c.Records = append(c.Records, doc)
	c.Errors = append(c.Errors, r.Err)
	return doc, nil
}

func maintGit(h *Host, c Maintenance, dir string, args []string) (string, error) {
	v, err := gitOutput(h, c.Local, extended([]string{"-C", dir}, args))
	if err != nil {
		return "", err
	}
	return v, nil
}

func maintInit(h *Host, c Maintenance, dir string) error {
	if err := h.Fs.MakeDirAll(dir); err != nil {
		return err
	}
	if _, err := maintGit(h, c, dir, []string{"init", "-qb", "main"}); err != nil {
		return err
	}
	if _, err := maintGit(h, c, dir, []string{"config", "user.name", "Offline Fixture"}); err != nil {
		return err
	}
	if _, err := maintGit(h, c, dir, []string{"config", "user.email", "test@example.invalid"}); err != nil {
		return err
	}
	if _, err := maintGit(h, c, dir, []string{"config", "protocol.allow", "never"}); err != nil {
		return err
	}
	if err := h.Fs.WriteText(join(dir, "file.txt"), "original\n"); err != nil {
		return err
	}
	if err := h.Fs.WriteText(join(dir, ".gitignore"), "personal.tmp\n"); err != nil {
		return err
	}
	if _, err := maintGit(h, c, dir, []string{"add", "."}); err != nil {
		return err
	}
	if _, err := maintGit(h, c, dir, []string{"commit", "-qm", "Initial"}); err != nil {
		return err
	}
	return nil
}

func maintFile(h *Host, dir string, file, expected string) error {
	data, err := h.Fs.ReadText(join(dir, file))
	if err != nil {
		return Failure{Message: "cannot read " + dir + "/" + file}
	}
	if err := require(data == expected, "unexpected contents of "+dir+"/"+file); err != nil {
		return err
	}
	return nil
}

func maintRefusal(h *Host, c *Maintenance, args []string, why string) error {
	response, err := maintRun(h, c, args, 1)
	if err != nil {
		return err
	}
	v, err := field(response, "error")
	if err != nil {
		return err
	}
	if err := require(strings.Contains(rt.Or(v.AsString(), ""), why), "missing refusal: "+why); err != nil {
		return err
	}
	return nil
}

func maintCheckout(h *Host, c *Maintenance) error {
	source := join(c.Local.Home, "source")
	target := join(c.Local.Home, "checkout")
	if err := maintInit(h, *c, source); err != nil {
		return err
	}
	if _, err := maintGit(h, *c, source, []string{"switch", "-qc", "source"}); err != nil {
		return err
	}
	if _, err := maintGit(h, *c, source, []string{"worktree", "add", "-q", target, "main"}); err != nil {
		return err
	}
	if _, err := maintGit(h, *c, source, []string{"remote", "add", "origin", "https://github.com/TimothyVang/deepmodebot.git"}); err != nil {
		return err
	}
	before, err := maintGit(h, *c, target, []string{"rev-parse", "HEAD"})
	if err != nil {
		return err
	}
	preview := []string{"update", "--target", target, "--source", source, "--dry-run", "--json"}
	v, err := maintRun(h, c, preview, 0)
	if err != nil {
		return err
	}
	v2, err := field(v, "action")
	if err != nil {
		return err
	}
	if err := require(rt.Equal(v2.AsString(), new("current")), "checkout not current"); err != nil {
		return err
	}
	if err := h.Fs.WriteText(join(source, "file.txt"), "source\n"); err != nil {
		return err
	}
	if _, err := maintGit(h, *c, source, []string{"commit", "-qam", "New version"}); err != nil {
		return err
	}
	plan, err := maintRun(h, c, preview, 0)
	if err != nil {
		return err
	}
	v3, err := field(plan, "action")
	if err != nil {
		return err
	}
	if err := require(rt.Equal(v3.AsString(), new("would fast-forward")), "wrong update plan"); err != nil {
		return err
	}
	v4, err := field(plan, "record")
	if err != nil {
		return err
	}
	v5, err := field(v4, "sha")
	if err != nil {
		return err
	}
	v7 := v5.AsString()
	v6, err := maintGit(h, *c, source, []string{"rev-parse", "HEAD"})
	if err != nil {
		return err
	}
	if err := require(rt.Equal(v7, new(v6)), "incorrect target commit"); err != nil {
		return err
	}
	v8, err := maintGit(h, *c, target, []string{"rev-parse", "HEAD"})
	if err != nil {
		return err
	}
	if err := require(v8 == before, "preview advanced checkout"); err != nil {
		return err
	}
	if err := maintFile(h, target, "file.txt", "original\n"); err != nil {
		return err
	}
	if _, err := maintGit(h, *c, target, []string{"switch", "-qc", "feature"}); err != nil {
		return err
	}
	if err := maintRefusal(h, c, preview, "feature branches"); err != nil {
		return err
	}
	if _, err := maintGit(h, *c, target, []string{"switch", "-q", "main"}); err != nil {
		return err
	}
	if err := h.Fs.WriteText(join(target, "file.txt"), "personal edits\n"); err != nil {
		return err
	}
	if err := maintRefusal(h, c, preview, "dirty checkout"); err != nil {
		return err
	}
	if err := maintFile(h, target, "file.txt", "personal edits\n"); err != nil {
		return err
	}
	if _, err := maintGit(h, *c, target, []string{"commit", "-qam", "Local work"}); err != nil {
		return err
	}
	local, err := maintGit(h, *c, target, []string{"rev-parse", "HEAD"})
	if err != nil {
		return err
	}
	if err := maintRefusal(h, c, preview, "diverged history"); err != nil {
		return err
	}
	if _, err := maintGit(h, *c, target, []string{"remote", "set-url", "origin", source}); err != nil {
		return err
	}
	if err := maintRefusal(h, c, preview, "fork or unknown"); err != nil {
		return err
	}
	v9, err := maintGit(h, *c, target, []string{"rev-parse", "HEAD"})
	if err != nil {
		return err
	}
	if err := require(v9 == local, "local commit lost"); err != nil {
		return err
	}
	return nil
}

func maintCopy(h *Host, c *Maintenance) error {
	source := join(c.Local.Home, "source")
	target := join(c.Local.Home, "copy")
	plugin := join(source, "plugins/deepmodebot")
	if err := maintInit(h, *c, source); err != nil {
		return err
	}
	if sys.Target() != sys.Windows {
		if _, err := maintGit(h, *c, source, []string{"config", "core.filemode", "true"}); err != nil {
			return err
		}
	}
	for _, dir := range []string{target, plugin} {
		if err := h.Fs.MakeDirAll(dir); err != nil {
			return err
		}
		if err := h.Fs.WriteText(join(dir, "note.md"), "old\n"); err != nil {
			return err
		}
	}
	if err := h.Fs.WriteText(join(target, "local.md"), "personal\n"); err != nil {
		return err
	}
	if _, err := maintGit(h, *c, source, []string{"add", "."}); err != nil {
		return err
	}
	if _, err := maintGit(h, *c, source, []string{"commit", "-qm", "Old snapshot"}); err != nil {
		return err
	}
	if err := h.Fs.WriteText(join(plugin, "note.md"), "new\n"); err != nil {
		return err
	}
	if err := h.Fs.MakeDirAll(join(plugin, "skills")); err != nil {
		return err
	}
	if err := h.Fs.WriteText(join(plugin, "skills/help.md"), "help\n"); err != nil {
		return err
	}
	if _, err := maintGit(h, *c, source, []string{"add", "."}); err != nil {
		return err
	}
	if _, err := maintGit(h, *c, source, []string{"commit", "-qm", "New snapshot"}); err != nil {
		return err
	}
	update := []string{"update", "--source", source, "--target", target, "--prefix", "plugins/deepmodebot", "--json"}
	preview := extended(update, []string{"--dry-run"})
	v, err := maintRun(h, c, preview, 0)
	if err != nil {
		return err
	}
	v2, err := field(v, "action")
	if err != nil {
		return err
	}
	if err := require(rt.Equal(v2.AsString(), new("would update")), "wrong local copy plan"); err != nil {
		return err
	}
	if err := maintFile(h, target, "note.md", "old\n"); err != nil {
		return err
	}
	v3, err := h.Fs.Exists(join(target, "skills/help.md"))
	if err != nil {
		return err
	}
	if err := require(!v3, "preview wrote help"); err != nil {
		return err
	}
	applied, err := maintRun(h, c, update, 0)
	if err != nil {
		return err
	}
	v4, err := field(applied, "action")
	if err != nil {
		return err
	}
	if err := require(rt.Equal(v4.AsString(), new("updated")), "copy not updated"); err != nil {
		return err
	}
	v5, err := field(applied, "record")
	if err != nil {
		return err
	}
	v6, err := field(v5, "sha")
	if err != nil {
		return err
	}
	v8 := v6.AsString()
	v7, err := maintGit(h, *c, source, []string{"rev-parse", "HEAD"})
	if err != nil {
		return err
	}
	if err := require(rt.Equal(v8, new(v7)), "incorrect snapshot commit"); err != nil {
		return err
	}
	if err := maintFile(h, target, "note.md", "new\n"); err != nil {
		return err
	}
	if err := maintFile(h, target, "skills/help.md", "help\n"); err != nil {
		return err
	}
	v9, err := maintRun(h, c, update, 0)
	if err != nil {
		return err
	}
	v10, err := field(v9, "action")
	if err != nil {
		return err
	}
	if err := require(rt.Equal(v10.AsString(), new("current")), "copy not current"); err != nil {
		return err
	}
	if err := h.Fs.WriteText(join(target, "note.md"), "private\n"); err != nil {
		return err
	}
	if err := maintRefusal(h, c, preview, "historical snapshot"); err != nil {
		return err
	}
	if err := maintFile(h, target, "note.md", "private\n"); err != nil {
		return err
	}
	if err := maintFile(h, target, "local.md", "personal\n"); err != nil {
		return err
	}
	return nil
}

func maintPreview(h *Host, c *Maintenance, config string) error {
	cleanup := []string{"cleanup", "--json"}
	v, err := maintRun(h, c, cleanup, 0)
	if err != nil {
		return err
	}
	v2, err := arrayOf(v)
	if err != nil {
		return err
	}
	if err := require(len(v2) == 0, "unexpected initial workspace"); err != nil {
		return err
	}
	if err := h.Fs.MakeDirAll(config); err != nil {
		return err
	}
	if err := h.Fs.WriteText(join(config, "bot-state.json"), `{"items":{
        "org/repo#pr:1":{"status":"reviewed","workspaceCleanupReady":true,"workspacePaths":["pr1-review","pr1-review","pr2-review"]},
        "org/repo#pr:2":{"status":"reviewed","workspaceCleanupReady":true,"workspaceActive":true},
        "org/repo#pr:3":{"status":"reviewed","workspaceCleanupReady":true,"workspaceSessions":["open"]},
        "org/repo#issue:4":{"status":"discussed"},"org/other#issue:5":{"status":"blocked"}}}`); err != nil {
		return err
	}
	v3, err := maintRun(h, c, extended(cleanup, []string{"--repo", "org/repo"}), 0)
	if err != nil {
		return err
	}
	rows, err := arrayOf(v3)
	if err != nil {
		return err
	}
	if err := require(len(rows) == 5, "wrong filtered cleanup length"); err != nil {
		return err
	}
	absent := 0
	var reasons []string
	for i := range len(rows) {
		v4, err := field(rows[i], "action")
		if err != nil {
			return err
		}
		action := rt.Or(v4.AsString(), "")
		if action == "absent" {
			absent++
		}
		if action == "retain" {
			v5, err := field(rows[i], "reason")
			if err != nil {
				return err
			}
			reasons = append(reasons, rt.Or(v5.AsString(), ""))
		}
	}
	if err := require(absent == 1, "wrong absent count"); err != nil {
		return err
	}
	for _, part := range []string{"does not belong", "unfinished", "sessions", "legacy"} {
		if err := require(strings.Contains(strings.Join(reasons, "\n"), part), "missing retain reason "+part); err != nil {
			return err
		}
	}
	v4, err := maintRun(h, c, cleanup, 0)
	if err != nil {
		return err
	}
	v5, err := arrayOf(v4)
	if err != nil {
		return err
	}
	if err := require(len(v5) == 6, "wrong unfiltered cleanup length"); err != nil {
		return err
	}
	missingValue, err := maintRun(h, c, []string{"cleanup", "--repo", "org/missing"}, 0)
	if err != nil {
		return err
	}
	if err := require(strings.Contains(rt.Or(missingValue.AsString(), ""), "no recorded workspaces"), "unexpected workspace match"); err != nil {
		return err
	}
	return nil
}

func maintDirty(h *Host, c *Maintenance, config string) error {
	cache := join(c.Local.Home, ".cache/deepmodebot/bot")
	repo := join(cache, "repos/org-project")
	trees := join(cache, "worktrees/org-project")
	if err := maintInit(h, *c, repo); err != nil {
		return err
	}
	var items []string
	var files []string
	for _, item := range []rt.Tuple2[string, string]{rt.Tuple2[string, string]{A: "1", B: "file.txt"}, rt.Tuple2[string, string]{A: "2", B: "unknown.txt"}, rt.Tuple2[string, string]{A: "3", B: "personal.tmp"}} {
		tree := join(trees, "issue"+item.A)
		if _, err := maintGit(h, *c, repo, []string{"worktree", "add", "-q", "--detach", tree, "HEAD"}); err != nil {
			return err
		}
		path := join(tree, item.B)
		if err := h.Fs.WriteText(path, "personal\n"); err != nil {
			return err
		}
		files = append(files, path)
		items = append(items, "\"org/project#issue:"+item.A+`":{"status":"discussed","workspaceCleanupReady":true,"workspacePaths":["issue`+item.A+"\"]}")
	}
	if err := h.Fs.MakeDirAll(config); err != nil {
		return err
	}
	state := join(config, "bot-state.json")
	data := "{\"items\":{" + strings.Join(items, ",") + "}}"
	if err := h.Fs.WriteText(state, data); err != nil {
		return err
	}
	list := []string{"worktree", "list", "--porcelain"}
	before, err := maintGit(h, *c, repo, list)
	if err != nil {
		return err
	}
	preview, err := maintRun(h, c, []string{"cleanup", "--json"}, 0)
	if err != nil {
		return err
	}
	rows, err := arrayOf(preview)
	if err != nil {
		return err
	}
	if err := require(len(rows) == 4, "wrong worktree count"); err != nil {
		return err
	}
	dirty := 0
	for i := range len(rows) {
		v, err := field(rows[i], "action")
		if err != nil {
			return err
		}
		if err := require(rt.Equal(v.AsString(), new("retain")), "unsafe cleanup plan"); err != nil {
			return err
		}
		v2, err := field(rows[i], "reason")
		if err != nil {
			return err
		}
		reason := rt.Or(v2.AsString(), "")
		if strings.Contains(reason, "modified or untracked") {
			dirty++
		}
		if i == 2 {
			if err := require(strings.Contains(reason, "ignored files remain without"), "missing ignored file warning"); err != nil {
				return err
			}
		}
		if i == 3 {
			if err := require(strings.Contains(reason, "preexisting clone"), "missing ownership warning"); err != nil {
				return err
			}
		}
	}
	if err := require(dirty == 2, "wrong dirty tree count"); err != nil {
		return err
	}
	v, err := maintRun(h, c, []string{"cleanup", "--json", "--apply"}, 0)
	if err != nil {
		return err
	}
	if err := require(equivalent(v, preview), "cleanup ignored refusals"); err != nil {
		return err
	}
	v2, err := maintGit(h, *c, repo, list)
	if err != nil {
		return err
	}
	if err := require(v2 == before, "worktree list changed"); err != nil {
		return err
	}
	for _, file := range files {
		v3, _ := h.Fs.ReadText(file)
		if err := require(v3 == "personal\n", "lost personal file "+file); err != nil {
			return err
		}
	}
	v3, _ := h.Fs.ReadText(state)
	v4, err := parse(v3)
	if err != nil {
		return err
	}
	v5, err := parse(data)
	if err != nil {
		return err
	}
	if err := require(equivalent(v4, v5), "cleanup changed state"); err != nil {
		return err
	}
	return nil
}

func maintenanceSuite(h *Host, pair Pair, base string) error {
	found := discover(h, "git")
	if found == nil {
		return Failure{Message: "Git required for app maintenance"}
	}
	gitValue := *found
	path := rt.Or(h.Env.Var("PATH"), "")
	for _, label := range []string{"checkout", "copy", "preview", "dirty"} {
		var expected []jsonx.Value
		var errorsValue []string
		for _, exe := range []string{pair.Reference, pair.Candidate} {
			home, err := fixture(h, base, label)
			if err != nil {
				return err
			}
			config := join(home, "config")
			env := isolatedEnv(h, home, home, path)
			env = append(env, "DEEPMODEBOT_CONFIG_DIR="+config)
			env = append(env, "XDG_CONFIG_HOME="+home)
			env = append(env, "GIT_ALLOW_PROTOCOL=")
			env = append(env, "GIT_AUTHOR_DATE=2025-01-01T00:00:00Z")
			env = append(env, "GIT_COMMITTER_DATE=2025-01-01T00:00:00Z")
			if err := h.Fs.WriteText(join(home, "gitconfig"), `[protocol]
	allow = never
[core]
	autocrlf = false
`); err != nil {
				return err
			}
			local := GitFixture{Home: home, Repo: home, Git: gitValue, Env: env}
			c := Maintenance{Local: local, Exe: exe, Records: []jsonx.Value{}, Errors: []string{}}
			switch label {
			case "checkout":
				if err := maintCheckout(h, &c); err != nil {
					return err
				}
			case "copy":
				if err := maintCopy(h, &c); err != nil {
					return err
				}
			case "preview":
				if err := maintPreview(h, &c, config); err != nil {
					return err
				}
			default:
				if err := maintDirty(h, &c, config); err != nil {
					return err
				}
			}
			if exe == pair.Reference {
				expected = slices.Clone(c.Records)
				errorsValue = slices.Clone(c.Errors)
				if err := h.Fs.Rename(home, home+"-reference"); err != nil {
					return err
				}
			} else {
				if err := require(rt.Equal(c.Errors, errorsValue) && len(expected) == len(c.Records), "maintenance "+label+" stderr or count mismatch"); err != nil {
					return err
				}
				for i := range len(expected) {
					if err := require(equivalent(expected[i], c.Records[i]), "maintenance "+label+" ["+strconv.Itoa(i)+"] "+expected[i].Encode()+" vs "+c.Records[i].Encode()); err != nil {
						return err
					}
				}
			}
		}
		if err := h.Stdio.Write([]byte("ok: github-app maintenance " + label + "\n")); err != nil {
			return err
		}
	}
	return nil
}
