package main

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func hookExpect(h *Host, records *[]jsonx.Value, local GitFixture, exe string, block bool, args []string, body, alias string) (jsonx.Value, error) {
	argv := []string{"hook", alias}
	for _, arg := range args {
		argv = append(argv, arg)
	}
	result, err := inputRun(h, local, exe, argv, body, 20000000000)
	if err != nil {
		return jsonx.Value{}, err
	}
	json := slices.Contains(args, "--json")
	var expectedStatus byte
	if json {
		expectedStatus = 0
	} else if block {
		expectedStatus = 2
	} else {
		expectedStatus = 0
	}
	if err := require(result.Status == expectedStatus, "git hook "+jsonx.Encode(argv)+": "+strconv.Itoa(int(result.Status))+" "+result.Out+" "+result.Err); err != nil {
		return jsonx.Value{}, err
	}
	var value jsonx.Value
	if json && !(rt.Trim(result.Out) == "") {
		v, err := parse(result.Out)
		if err != nil {
			return jsonx.Value{}, err
		}
		value = v
	} else {
		v, err := parse(jsonx.Encode(result.Err))
		if err != nil {
			return jsonx.Value{}, err
		}
		value = v
	}
	if json {
		if err := require(result.Err == "", "unexpected JSON stderr: "+result.Err); err != nil {
			return jsonx.Value{}, err
		}
		if block {
			v2, err := field(value, "block")
			if err != nil {
				return jsonx.Value{}, err
			}
			if err := require(rt.Equal(v2.AsBool(), new(true)), "blocked JSON result missing block"); err != nil {
				return jsonx.Value{}, err
			}
			v3, err := field(value, "reason")
			if err != nil {
				return jsonx.Value{}, err
			}
			if err := require(!(rt.Or(v3.AsString(), "") == ""), "blocked JSON result missing reason"); err != nil {
				return jsonx.Value{}, err
			}
		} else {
			v2, err := parse("{}")
			if err != nil {
				return jsonx.Value{}, err
			}
			if err := require(equivalent(value, v2), "allowed JSON result was not empty"); err != nil {
				return jsonx.Value{}, err
			}
		}
	} else {
		if err := require(result.Out == "", "non-JSON hook wrote stdout"); err != nil {
			return jsonx.Value{}, err
		}
		if err := require(!(result.Err == "") == block, "unexpected non-JSON stderr"); err != nil {
			return jsonx.Value{}, err
		}
	}
	canonicalInput := rt.Replace(body, local.Home, "<home>")
	canonicalOut := rt.Replace(result.Out, local.Home, "<home>")
	canonicalErr := rt.Replace(result.Err, local.Home, "<home>")
	var output jsonx.Value
	if json {
		if rt.Trim(canonicalOut) == "" {
			v2, err := parse("null")
			if err != nil {
				return jsonx.Value{}, err
			}
			output = v2
		} else {
			v2, err := parse(canonicalOut)
			if err != nil {
				return jsonx.Value{}, err
			}
			output = v2
		}
	} else {
		v2, err := parse(jsonx.Encode(canonicalOut))
		if err != nil {
			return jsonx.Value{}, err
		}
		output = v2
	}
	v3, err := parse("{\"argv\":" + jsonx.Encode(argv) + ",\"input\":" + jsonx.Encode(canonicalInput) + ",\"output\":" + output.Encode() + ",\"stderr\":" + jsonx.Encode(canonicalErr) + ",\"status\":" + strconv.Itoa(int(result.Status)) + "}")
	if err != nil {
		return jsonx.Value{}, err
	}
	*records = append(*records, v3)
	return value, nil
}

func hookCheck(h *Host, records *[]jsonx.Value, local GitFixture, exe, command string, block bool, cwd string) (jsonx.Value, error) {
	var target string
	if cwd == "" {
		target = local.Repo
	} else {
		target = cwd
	}
	v, err := hookExpect(h, records, local, exe, block, []string{"--json", "--command", command, "--cwd", target}, "", "git")
	if err != nil {
		return jsonx.Value{}, err
	}
	return v, nil
}

func hookGitScenario(h *Host, records *[]jsonx.Value, local *GitFixture, exe, label string) error {
	if _, err := gitOutput(h, *local, []string{"branch", "-M", "main"}); err != nil {
		return err
	}
	feature := join(local.Home, "feature notes")
	if _, err := gitOutput(h, *local, []string{"worktree", "add", "-q", "-b", "feature/notes", feature}); err != nil {
		return err
	}
	v, err := gitOutput(h, *local, []string{"remote"})
	if err != nil {
		return err
	}
	if err := require(v == "", "fixture unexpectedly has a remote"); err != nil {
		return err
	}
	switch label {
	case "aliases":
		deny := "git reset --hard"
		v2, err := hookExpect(h, records, *local, exe, true, []string{"--command", deny}, "", "git")
		if err != nil {
			return err
		}
		reason := rt.Or(v2.AsString(), "")
		if err := require(strings.Contains(reason, "Blocked by the git guard"), "missing git guard reason"); err != nil {
			return err
		}
		checked, err := hookExpect(h, records, *local, exe, true, []string{"--check", deny, "--json"}, "", "git-guard")
		if err != nil {
			return err
		}
		v3, err := field(checked, "reason")
		if err != nil {
			return err
		}
		if err := require(rt.Or(v3.AsString(), "") == rt.TrimEnd(reason), "alias reason mismatch"); err != nil {
			return err
		}
		if _, err := hookExpect(h, records, *local, exe, false, []string{"-c", "git status"}, deny, "git-guard"); err != nil {
			return err
		}
		if _, err := hookExpect(h, records, *local, exe, true, []string{"--check=" + deny, "--json"}, "", "git"); err != nil {
			return err
		}
		if _, err := hookExpect(h, records, *local, exe, true, []string{"--command=" + deny, "--cwd", local.Repo}, "git status", "git"); err != nil {
			return err
		}
		if _, err := hookExpect(h, records, *local, exe, false, []string{"--cwd=" + feature, "--command=git push", "--json"}, "", "git"); err != nil {
			return err
		}
		if _, err := hookExpect(h, records, *local, exe, true, []string{}, deny+"\r\n", "git-guard"); err != nil {
			return err
		}
		if _, err := hookExpect(h, records, *local, exe, false, []string{}, "git diff --stat\n", "git"); err != nil {
			return err
		}
		if _, err := hookExpect(h, records, *local, exe, false, []string{"--json"}, "", "git"); err != nil {
			return err
		}
		if _, err := hookExpect(h, records, *local, exe, false, []string{"--json"}, "{}", "git"); err != nil {
			return err
		}
		if _, err := hookExpect(h, records, *local, exe, false, []string{"--json"}, "{\"command\":17}", "git"); err != nil {
			return err
		}
	case "events":
		command := "git push origin HEAD"
		mainValue := `{"command":"` + command + `","cwd":` + jsonx.Encode(local.Repo) + "}"
		topicValue := `{"command":"` + command + `","cwd":` + jsonx.Encode(feature) + "}"
		for _, payload := range []string{mainValue, "{\"cwd\":" + jsonx.Encode(feature) + `,"tool_name":"Bash","tool_input":` + mainValue + "}", `{"ctx":{"cwd":` + jsonx.Encode(local.Repo) + `},"event":{"toolName":"bash","input":{"command":"` + command + "\"}}}", `{"tool_name":"omp_sh","input":` + mainValue + "}", `{"toolName":"sh","input":` + mainValue + "}", `{"event":{"toolName":"omp_eval","input":{"code":"` + command + `","cwd":` + jsonx.Encode(local.Repo) + "}}}", `{"toolCall":{"name":"run_command","args":{"CommandLine":"` + command + `","Cwd":` + jsonx.Encode(local.Repo) + "}}}", `{"toolCall":{"args":{"cmd":"` + command + `","cwd":` + jsonx.Encode(local.Repo) + "}}}"} {
			if _, err := hookExpect(h, records, *local, exe, true, []string{"--json", "--cwd", feature}, payload, "git-guard"); err != nil {
				return err
			}
		}
		for _, payload2 := range []string{topicValue, "{\"cwd\":" + jsonx.Encode(local.Repo) + ",\"tool_input\":" + topicValue + "}", `{"ctx":{"cwd":` + jsonx.Encode(feature) + `},"event":{"toolName":"omp_bash","input":{"command":"` + command + "\"}}}", `{"toolName":"eval","input":{"code":"` + command + `","cwd":` + jsonx.Encode(feature) + "}}", `{"toolName":"read","input":` + mainValue + "}", `{"toolCall":{"args":` + topicValue + "}}"} {
			if _, err := hookExpect(h, records, *local, exe, false, []string{"--json"}, payload2, "git"); err != nil {
				return err
			}
		}
		if _, err := hookExpect(h, records, *local, exe, true, []string{}, "{\"tool_input\":"+mainValue+"}", "git"); err != nil {
			return err
		}
	case "policy":
		for _, cmd := range []string{"git status --short", "git diff -- README.md", "git restore -- README.md", "git clean --dry-run", "git stash list", "git branch -d notes", "git push origin feature/notes", "git push --force-with-lease origin feature/notes", "git commit -m \"Document git reset --hard\"", "rg \"git clean -fd\" README.md", "git log --oneline"} {
			if _, err := hookCheck(h, records, *local, exe, cmd, false, ""); err != nil {
				return err
			}
		}
		for _, cmd2 := range []string{"git\treset\t--hard", "git --no-pager reset --hard", "git clean -fd", "git restore .", "git checkout HEAD -- .", "git stash drop", "git worktree remove --force old", "git push origin HEAD:main", "git push origin refs/heads/trunk", "git push --all", "git push --force origin feature/notes", "git push origin --delete feature/notes", "git commit --no-verify", "git status\ngit stash clear", "git.exe reset --hard"} {
			if _, err := hookCheck(h, records, *local, exe, cmd2, true, ""); err != nil {
				return err
			}
		}
		reason2, err := hookCheck(h, records, *local, exe, "git commit -n", true, "")
		if err != nil {
			return err
		}
		v4, err := field(reason2, "reason")
		if err != nil {
			return err
		}
		if err := require(strings.Contains(rt.Or(v4.AsString(), ""), "anti-reward-hacking"), "missing no-verify policy reason"); err != nil {
			return err
		}
	case "branches":
		mainValue2 := rt.Replace(local.Repo, "\\", "/")
		topicValue2 := rt.Replace(feature, "\\", "/")
		for _, cmd := range []string{"git push", "git push origin", "git push origin HEAD"} {
			if _, err := hookCheck(h, records, *local, exe, cmd, true, ""); err != nil {
				return err
			}
			if _, err := hookCheck(h, records, *local, exe, cmd, false, feature); err != nil {
				return err
			}
		}
		if _, err := hookCheck(h, records, *local, exe, "git -C \""+topicValue2+"\" push", false, ""); err != nil {
			return err
		}
		if _, err := hookCheck(h, records, *local, exe, "git -C \""+mainValue2+"\" push", true, feature); err != nil {
			return err
		}
		if _, err := hookCheck(h, records, *local, exe, "cd \""+topicValue2+"\"\ngit push", false, ""); err != nil {
			return err
		}
		if _, err := hookCheck(h, records, *local, exe, "cd \""+mainValue2+"\" && git push", true, feature); err != nil {
			return err
		}
		if _, err := hookCheck(h, records, *local, exe, "git --git-dir=\""+mainValue2+"/.git\" push", true, feature); err != nil {
			return err
		}
		if _, err := hookCheck(h, records, *local, exe, "cd \""+topicValue2+"\"\ngit push; cd \""+mainValue2+"\" && git push", true, ""); err != nil {
			return err
		}
	case "merged":
		if _, err := gitOutput(h, *local, []string{"branch", "finished"}); err != nil {
			return err
		}
		if _, err := hookCheck(h, records, *local, exe, "git branch -D finished", true, ""); err != nil {
			return err
		}
		if _, err := gitOutput(h, *local, []string{"update-ref", "refs/remotes/origin/main", "HEAD"}); err != nil {
			return err
		}
		if _, err := hookCheck(h, records, *local, exe, "git branch -D finished", false, ""); err != nil {
			return err
		}
		if _, err := hookCheck(h, records, *local, exe, "git branch --delete --force finished", false, ""); err != nil {
			return err
		}
		if _, err := hookCheck(h, records, *local, exe, "git branch -D missing", true, ""); err != nil {
			return err
		}
		if _, err := hookCheck(h, records, *local, exe, "git branch -D main", true, ""); err != nil {
			return err
		}
		if err := h.Fs.WriteText(join(feature, "notes.txt"), "Draft notes\n"); err != nil {
			return err
		}
		if _, err := gitOutput(h, *local, []string{"-C", feature, "add", "notes.txt"}); err != nil {
			return err
		}
		if _, err := gitOutput(h, *local, []string{"-C", feature, "commit", "-qm", "Draft"}); err != nil {
			return err
		}
		deleteBoth := "git branch -D finished feature/notes"
		first, err := hookCheck(h, records, *local, exe, deleteBoth, true, "")
		if err != nil {
			return err
		}
		v5, err := field(first, "reason")
		if err != nil {
			return err
		}
		if err := require(strings.Contains(rt.Or(v5.AsString(), ""), "not provably merged"), "missing merge proof reason"); err != nil {
			return err
		}
		if err := h.Fs.WriteText(join(local.Repo, "notes.txt"), "Draft notes\n"); err != nil {
			return err
		}
		if err := h.Fs.WriteText(join(local.Repo, "extra.txt"), "Independent change\n"); err != nil {
			return err
		}
		if _, err := gitOutput(h, *local, []string{"add", "notes.txt", "extra.txt"}); err != nil {
			return err
		}
		if _, err := gitOutput(h, *local, []string{"commit", "-qm", "Integrate notes separately"}); err != nil {
			return err
		}
		if _, err := gitOutput(h, *local, []string{"update-ref", "refs/remotes/origin/main", "HEAD"}); err != nil {
			return err
		}
		if _, err := hookCheck(h, records, *local, exe, deleteBoth, false, ""); err != nil {
			return err
		}
		v6, err := gitOutput(h, *local, []string{"branch", "--list", "finished", "--format=%(refname:short)"})
		if err != nil {
			return err
		}
		if err := require(v6 == "finished", "finished branch disappeared"); err != nil {
			return err
		}
	default:
		file := join(local.Home, "custom patterns.txt")
		local.Env = append(local.Env, "DEEPMODEBOT_GIT_GUARD_PATTERNS="+file)
		missingValue, err := hookCheck(h, records, *local, exe, "git status", true, "")
		if err != nil {
			return err
		}
		v7, err := field(missingValue, "reason")
		if err != nil {
			return err
		}
		if err := require(strings.Contains(rt.Or(v7.AsString(), ""), "cannot read"), "missing pattern read error"); err != nil {
			return err
		}
		if err := h.Fs.WriteText(file, "# local test policy\r\n\r\n^git +status$\r\n@branch main git +log\r\n@unless-requested git +diff\r\n"); err != nil {
			return err
		}
		if _, err := hookCheck(h, records, *local, exe, "git status", true, ""); err != nil {
			return err
		}
		if _, err := hookCheck(h, records, *local, exe, "git status --short", false, ""); err != nil {
			return err
		}
		if _, err := hookCheck(h, records, *local, exe, "git log", true, ""); err != nil {
			return err
		}
		if _, err := hookCheck(h, records, *local, exe, "git log", false, feature); err != nil {
			return err
		}
		if _, err := hookCheck(h, records, *local, exe, "git diff", true, ""); err != nil {
			return err
		}
		if err := h.Fs.WriteText(file, "# no local restrictions\n"); err != nil {
			return err
		}
		if _, err := hookCheck(h, records, *local, exe, "git status", false, ""); err != nil {
			return err
		}
		if err := h.Fs.WriteText(file, "[unfinished\n"); err != nil {
			return err
		}
		invalid, err := hookCheck(h, records, *local, exe, "git status", true, "")
		if err != nil {
			return err
		}
		v8, err := field(invalid, "reason")
		if err != nil {
			return err
		}
		if err := require(strings.Contains(rt.Or(v8.AsString(), ""), "invalid pattern file"), "invalid pattern error missing"); err != nil {
			return err
		}
	}
	v9, err := gitOutput(h, *local, []string{"status", "--porcelain"})
	if err != nil {
		return err
	}
	if err := require(v9 == "", "root worktree changed"); err != nil {
		return err
	}
	v10, err := gitOutput(h, *local, []string{"-C", feature, "status", "--porcelain"})
	if err != nil {
		return err
	}
	if err := require(v10 == "", "feature worktree changed"); err != nil {
		return err
	}
	v11, err := gitOutput(h, *local, []string{"remote"})
	if err != nil {
		return err
	}
	if err := require(v11 == "", "remote was configured"); err != nil {
		return err
	}
	return nil
}

func gitHookSuite(h *Host, pair Pair, base string) error {
	for _, label := range []string{"aliases", "events", "policy", "branches", "merged", "patterns"} {
		referenceLocal, err := boardFixture(h, base, label)
		if err != nil {
			return err
		}
		home := referenceLocal.Home
		var referenceRecords []jsonx.Value
		if err := hookGitScenario(h, &referenceRecords, &referenceLocal, pair.Reference, label); err != nil {
			return err
		}
		if err := h.Fs.Rename(home, home+"-reference"); err != nil {
			return err
		}
		candidateLocal, err := boardFixture(h, base, label)
		if err != nil {
			return err
		}
		var candidateRecords []jsonx.Value
		if err := hookGitScenario(h, &candidateRecords, &candidateLocal, pair.Candidate, label); err != nil {
			return err
		}
		if err := require(len(referenceRecords) == len(candidateRecords), "git hook "+label+" record count differs"); err != nil {
			return err
		}
		for i := range len(referenceRecords) {
			if err := require(equivalent(referenceRecords[i], candidateRecords[i]), "git hook "+label+" differs at "+strconv.Itoa(i)); err != nil {
				return err
			}
		}
		if err := h.Stdio.Write([]byte("ok: hook git " + label + "\n")); err != nil {
			return err
		}
	}
	return nil
}
