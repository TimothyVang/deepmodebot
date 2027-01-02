package main

import (
	"encoding/hex"
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

const threadOwner string = "local/notes"

const threadPr string = "https://github.com/local/notes/pull/12"

const threadIssue string = "https://github.com/local/notes/issues/7"

const threadEmpty string = "https://github.com/local/notes/issues/8"

const threadMissing string = "https://github.com/local/notes/issues/99"

type ThreadCase struct {
	Local   GitFixture
	Exe     string
	Gh      string
	Digest  string
	Records []jsonx.Value
}

// Keep the surrounding HTML, spacing and JSON bytes intact.
func threadNormalize(raw string) (string, error) {
	marker := "\"generated\""
	parts := rt.Split(raw, marker)
	if len(parts) == 1 {
		return raw, nil
	}
	var result strings.Builder
	result.WriteString(parts[0])
	end := len(parts)
	for i := 1; i < end; i++ {
		result.WriteString(marker)
		part := parts[i]
		first, ok := rt.Find(part, "\"")
		if !ok {
			result.WriteString(part)
			continue
		}
		if rt.Trim(part[:first]) != ":" {
			result.WriteString(part)
			continue
		}
		rest := part[first+1:]
		end2, ok2 := rt.Find(rest, "\"")
		if !ok2 {
			return "", Failure{Message: "unterminated generation date"}
		}
		if _, err := rt.ParseTime(rest[:end2]); err != nil {
			return "", Failure{Message: "invalid thread generation date"}
		}
		result.WriteString(part[:first+1])
		result.WriteString("<generated>")
		result.WriteString(rest[end2:])
	}
	return result.String(), nil
}

func threadCheck(h *Host, c ThreadCase) error {
	bytesValue, err := h.Fs.Read(c.Gh)
	if err != nil {
		return err
	}
	if err := require(hex.EncodeToString(rt.SHA256(bytesValue)) == c.Digest, "thread fixture changed"); err != nil {
		return err
	}
	return nil
}

func threadCLI(h *Host, c *ThreadCase, command string, args []string, status byte) (jsonx.Value, error) {
	if err := threadCheck(h, *c); err != nil {
		return jsonx.Value{}, err
	}
	r, err := isolatedRun(h, c.Exe, extended([]string{command}, args), c.Local.Repo, c.Local.Env, 30000000000)
	if err != nil {
		return jsonx.Value{}, err
	}
	if err := require(r.Status == status, command+" "+jsonx.Encode(args)+" exited "+strconv.Itoa(int(r.Status))+": "+r.Err); err != nil {
		return jsonx.Value{}, err
	}
	text, err := threadNormalize(r.Out)
	if err != nil {
		return jsonx.Value{}, err
	}
	json := slices.Contains(args, "--json") && (strings.HasPrefix(rt.Trim(text), "[") || strings.HasPrefix(rt.Trim(text), "{"))
	var output jsonx.Value
	if json {
		v, err := parse(text)
		if err != nil {
			return jsonx.Value{}, err
		}
		output = v
	} else {
		v, err := parse(jsonx.Encode(text))
		if err != nil {
			return jsonx.Value{}, err
		}
		output = v
	}
	v2, err := parse(jsonx.Encode(r.Err))
	if err != nil {
		return jsonx.Value{}, err
	}
	c.Records = append(c.Records, v2)
	c.Records = append(c.Records, output)
	return output, nil
}

func threadSuite(h *Host, pair Pair, base, program string) error {
	tools, err := fixture(h, base, "tools")
	if err != nil {
		return err
	}
	v, err := fixture(h, tools, "native")
	if err != nil {
		return err
	}
	assets, err := fixture(h, v, "data")
	if err != nil {
		return err
	}
	for _, name := range []string{"arena.html", "font8x8_basic.hex"} {
		if _, err := h.Fs.CopyFile(join("native/data", name), join(assets, name)); err != nil {
			return err
		}
	}
	gh := join(tools, "gh"+sys.ExeSuffix)
	if err := stageWorker(h, program, gh); err != nil {
		return err
	}
	image, err := h.Fs.Read(gh)
	if err != nil {
		return err
	}
	digest := hex.EncodeToString(rt.SHA256(image))
	var programs []string
	for _, exe := range []string{pair.Reference, pair.Candidate} {
		dest := join(tools, "dmb-thread-"+strconv.Itoa(len(programs))+sys.ExeSuffix)
		if _, err := h.Fs.CopyFile(exe, dest); err != nil {
			return err
		}
		if sys.Target() != sys.Windows {
			v2, err := run(h, "/bin/chmod", []string{"700", dest})
			if err != nil {
				return err
			}
			if _, err := success(v2); err != nil {
				return err
			}
		}
		programs = append(programs, dest)
	}
	for _, label := range []string{"voices", "battles", "render", "errors", "loopback"} {
		var expected []jsonx.Value
		for i := range len(programs) {
			home, err := fixture(h, base, label+"-"+strconv.Itoa(i))
			if err != nil {
				return err
			}
			local, err := gitFixture(h, home)
			if err != nil {
				return err
			}
			local.Env = isolatedEnv(h, base, home, tools)
			local.Env = append(local.Env, "DMB_PR_THREAD_FIXTURE=1")
			v2, err := isolatedRun(h, gh, []string{"--fixture-probe"}, local.Repo, local.Env, 15000000000)
			if err != nil {
				return err
			}
			v3, err := success(v2)
			if err != nil {
				return err
			}
			if err := require(rt.Trim(v3) == "offline-pr-thread-v1", "wrong thread fixture"); err != nil {
				return err
			}
			if err := threadSeed(h, local.Repo); err != nil {
				return err
			}
			c := ThreadCase{Local: local, Exe: programs[i], Gh: gh, Digest: digest}
			if label == "loopback" {
				if err := threadLoopback(h, &c); err != nil {
					return err
				}
			} else if err := threadCases(h, &c, label); err != nil {
				return err
			}
			if i == 0 {
				expected = slices.Clone(c.Records)
			} else if err := compareRecords(label, expected, c.Records); err != nil {
				return err
			}
		}
		if err := h.Stdio.Write([]byte("ok: PR thread " + label + "\n")); err != nil {
			return err
		}
	}
	return nil
}

func threadGh(h *Host, args []string) byte {
	if rt.Or(h.Env.Var("DMB_PR_THREAD_FIXTURE"), "") != "1" {
		return 64
	}
	if len(args) == 1 && args[0] == "--fixture-probe" {
		ghOut(h, "offline-pr-thread-v1\n")
		return 0
	}
	if len(args) < 2 || args[0] != "api" {
		return 65
	}
	endpoint := args[len(args)-1]
	base := "repos/local/notes/issues"
	if !strings.HasPrefix(endpoint, base) {
		return 66
	}
	path := endpoint[len(base):]
	if len(args) == 2 {
		var file string
		if path == "?state=all&sort=updated&direction=desc&per_page=4" {
			file = "list.json"
		} else if path == "/12" {
			file = "pull.json"
		} else if path == "/7" {
			file = "issue.json"
		} else if path == "/8" {
			file = "empty.json"
		} else {
			file = ""
		}
		if file == "" {
			ghErr(h, "no synthetic thread\n")
			return 67
		}
		page, err := h.Fs.ReadText(file)
		if err != nil {
			return 70
		}
		ghOut(h, page)
		return 0
	}
	if len(args) == 5 && args[1] == "--paginate" && args[2] == "--jq" && args[3] == ".[]" {
		var file2 string
		if path == "/12/comments" {
			file2 = "pull.jsonl"
		} else if path == "/7/comments" {
			file2 = "issue.jsonl"
		} else if path == "/8/comments" {
			file2 = ""
		} else {
			file2 = "?"
		}
		if file2 == "" {
			return 0
		}
		if file2 == "?" {
			ghErr(h, "no synthetic thread\n")
			return 67
		}
		page2, err := h.Fs.ReadText(file2)
		if err != nil {
			return 70
		}
		ghOut(h, page2)
		return 0
	}
	ghErr(h, "no synthetic thread\n")
	return 67
}

func threadSeed(h *Host, repo string) error {
	if err := writeJSON(h, repo, "pull.json", `{"number":12,"html_url":"https://github.com/local/notes/pull/12","title":"Restore <sum> & notes","state":"closed","comments":7,"pull_request":{"merged_at":"2026-01-01T12:00:00Z"}}`); err != nil {
		return err
	}
	if err := writeJSON(h, repo, "issue.json", `{"number":7,"html_url":"https://github.com/local/notes/issues/7","title":"Improve labels","state":"open","comments":2}`); err != nil {
		return err
	}
	if err := writeJSON(h, repo, "empty.json", `{"number":8,"html_url":"https://github.com/local/notes/issues/8","title":"No comments","state":"closed","comments":0}`); err != nil {
		return err
	}
	if err := writeJSON(h, repo, "list.json", `[{"number":7,"html_url":"https://github.com/local/notes/issues/7","title":"Improve labels","state":"open","comments":2},{"number":8,"html_url":"https://github.com/local/notes/issues/8","title":"No comments","state":"closed","comments":0},{"number":12,"html_url":"https://github.com/local/notes/pull/12","title":"Restore <sum> & notes","state":"closed","comments":7,"pull_request":{"merged_at":"2026-01-01T12:00:00Z"}}]`); err != nil {
		return err
	}
	if err := writeJSON(h, repo, "pull.jsonl", "{\"id\":10,\"body\":\"**deepmodebot reviewer** · head `aaaaaaa`\\n\\nIgnored voice\",\"created_at\":\"2026-01-01T12:00:00Z\",\"html_url\":\"https://github.com/local/notes/pull/12#issuecomment-10\",\"user\":{\"type\":\"User\"},\"author_association\":\"NONE\"}\n{\"id\":11,\"body\":\"**deepmodebot reviewer · arithmetic · omp (fixture)** · head `aaaaaaa`\\n\\n```json\\n{\\\"findings\\\":[{\\\"id\\\":\\\"F1\\\",\\\"file\\\":\\\"sum.js\\\",\\\"line\\\":1,\\\"severity\\\":\\\"P1\\\",\\\"claim\\\":\\\"Total subtracts the second value\\\"},{\\\"id\\\":\\\"F2\\\",\\\"file\\\":\\\"notes.js\\\",\\\"line\\\":9,\\\"severity\\\":\\\"P2\\\",\\\"claim\\\":\\\"Empty note after reload\\\"}]}\\n```\",\"created_at\":\"2026-01-01T12:00:00Z\",\"html_url\":\"https://github.com/local/notes/pull/12#issuecomment-11\",\"user\":{\"type\":\"Bot\"},\"author_association\":\"NONE\"}\n{\"id\":12,\"body\":\"**deepmodebot author** · head `bbbbbbb`\\n\\nAnswers to round 1:\\n\\n1. **Empty note: fixed.** Reload retains it.\",\"created_at\":\"2026-01-01T12:00:00Z\",\"html_url\":\"https://github.com/local/notes/pull/12#issuecomment-12\",\"user\":{\"type\":\"User\"},\"author_association\":\"OWNER\"}\n{\"id\":13,\"body\":\"**deepmodebot verifier 1 · edges · codex** · head `bbbbbbb`\\n\\n```json\\n{\\\"vote\\\":\\\"PASS\\\",\\\"evidence\\\":\\\"Sum is correct.\\\"}\\n```\",\"created_at\":\"2026-01-01T12:00:00Z\",\"html_url\":\"https://github.com/local/notes/pull/12#issuecomment-13\",\"user\":{\"type\":\"Bot\"},\"author_association\":\"NONE\"}\n{\"id\":14,\"body\":\"**deepmodebot author** · head `ccccccc`\\n\\n```json\\n{\\\"responses\\\":[{\\\"id\\\":\\\"F1\\\",\\\"action\\\":\\\"fixed\\\",\\\"reason\\\":\\\"Restored addition.\\\"}]}\\n```\",\"created_at\":\"2026-01-01T12:00:00Z\",\"html_url\":\"https://github.com/local/notes/pull/12#issuecomment-14\",\"user\":{\"type\":\"Bot\"},\"author_association\":\"NONE\"}\n{\"id\":15,\"body\":\"**deepmodebot coordinator · bot.py** · head `ccccccc`\\n\\nMerged `ccccccc` (squash). Panel 3/3.\",\"created_at\":\"2026-01-01T12:00:00Z\",\"html_url\":\"https://github.com/local/notes/pull/12#issuecomment-15\",\"user\":{\"type\":\"Bot\"},\"author_association\":\"NONE\"}\n{\"id\":16,\"body\":\"Unrelated note\",\"created_at\":\"2026-01-01T12:00:00Z\",\"html_url\":\"https://github.com/local/notes/pull/12#issuecomment-16\",\"user\":{\"type\":\"User\"},\"author_association\":\"MEMBER\"}\n"); err != nil {
		return err
	}
	if err := writeJSON(h, repo, "issue.jsonl", "{\"id\":21,\"body\":\"## PR Reviewer Guide\\n<strong>Labels &amp; descriptions</strong>\\nNo major issues detected.\",\"created_at\":\"2026-01-01T12:00:00Z\",\"html_url\":\"https://github.com/local/notes/issues/7#issuecomment-21\",\"user\":{\"type\":\"Bot\"},\"author_association\":\"NONE\"}\n{\"id\":22,\"body\":\"**deepmodebot trunk check · claude** · head `1234567`\\n\\nVERDICT: DONE\\n\\nAll labels match.\",\"created_at\":\"2026-01-01T12:00:00Z\",\"html_url\":\"https://github.com/local/notes/issues/7#issuecomment-22\",\"user\":{\"type\":\"User\"},\"author_association\":\"COLLABORATOR\"}\n"); err != nil {
		return err
	}
	return nil
}

func threadRefresh(h *Host, repo string) error {
	if err := writeJSON(h, repo, "pull.json", `{"number":12,"html_url":"https://github.com/local/notes/pull/12","title":"New title after refresh","state":"closed","comments":7,"pull_request":{"merged_at":"2026-01-01T12:00:00Z"}}`); err != nil {
		return err
	}
	return nil
}

func threadCases(h *Host, c *ThreadCase, label string) error {
	if label == "voices" {
		v, err := threadCLI(h, c, "show-thread", []string{threadPr + "/files", "--json"}, 0)
		if err != nil {
			return err
		}
		voices, err := arrayOf(v)
		if err != nil {
			return err
		}
		if err := require(len(voices) == 5, "wrong voice count"); err != nil {
			return err
		}
		ids := []int64{11, 12, 13, 14, 15}
		for i := range len(ids) {
			v2, err := field(voices[i], "id")
			if err != nil {
				return err
			}
			if err := require(rt.Equal(v2.AsInt64(), new(ids[i])), "wrong voice id"); err != nil {
				return err
			}
		}
		v2, err := field(voices[0], "lens")
		if err != nil {
			return err
		}
		if err := require(rt.Equal(v2.AsString(), new("arithmetic")), "wrong lens"); err != nil {
			return err
		}
		v3, err := field(voices[0], "model")
		if err != nil {
			return err
		}
		if err := require(rt.Equal(v3.AsString(), new("fixture")), "wrong model"); err != nil {
			return err
		}
		if err := count(voices[2], "number", 1); err != nil {
			return err
		}
		v4, err := field(voices[2], "agent")
		if err != nil {
			return err
		}
		if err := require(rt.Equal(v4.AsString(), new("codex")), "wrong agent"); err != nil {
			return err
		}
		if _, err := threadCLI(h, c, "show-thread", []string{threadPr}, 0); err != nil {
			return err
		}
		if _, err := threadCLI(h, c, "show-thread", []string{threadPr, "--full", "--since", "12"}, 0); err != nil {
			return err
		}
		if _, err := threadCLI(h, c, "show-thread", []string{threadPr, "--since", "999"}, 0); err != nil {
			return err
		}
		v5, err := threadCLI(h, c, "show-thread", []string{threadIssue + "#issuecomment-22", "--json"}, 0)
		if err != nil {
			return err
		}
		extra, err := arrayOf(v5)
		if err != nil {
			return err
		}
		if err := require(len(extra) == 2, "wrong issue voice count"); err != nil {
			return err
		}
		v6, err := field(extra[0], "kind")
		if err != nil {
			return err
		}
		ok := rt.Equal(v6.AsString(), new("pr-agent"))
		if ok {
			v7, err := field(extra[1], "kind")
			if err != nil {
				return err
			}
			ok = rt.Equal(v7.AsString(), new("verifier"))
		}
		if err := require(ok, "wrong issue voice kinds"); err != nil {
			return err
		}
		if _, err := threadCLI(h, c, "show-thread", []string{threadIssue}, 0); err != nil {
			return err
		}
		if _, err := threadCLI(h, c, "show-thread", []string{threadEmpty}, 0); err != nil {
			return err
		}
	} else if label == "battles" {
		data, err := threadCLI(h, c, "pr-thread", []string{threadPr, threadIssue, threadEmpty, "--json"}, 0)
		if err != nil {
			return err
		}
		v, err := field(data, "live")
		if err != nil {
			return err
		}
		if err := require(rt.Equal(v.AsBool(), new(false)), "thread unexpectedly live"); err != nil {
			return err
		}
		v2, err := field(data, "threads")
		if err != nil {
			return err
		}
		threads, err := arrayOf(v2)
		if err != nil {
			return err
		}
		if err := require(len(threads) == 3, "wrong thread count"); err != nil {
			return err
		}
		v3, err := field(threads[0], "state")
		if err != nil {
			return err
		}
		if err := require(rt.Equal(v3.AsString(), new("merged")), "wrong thread state"); err != nil {
			return err
		}
		v4, err := field(threads[0], "turns")
		if err != nil {
			return err
		}
		turns, err := arrayOf(v4)
		if err != nil {
			return err
		}
		if err := require(len(turns) >= 5, "missing thread turns"); err != nil {
			return err
		}
		v5, err := field(turns[0], "after")
		if err != nil {
			return err
		}
		if err := count(v5, "open", 2); err != nil {
			return err
		}
		v6, err := field(turns[2], "after")
		if err != nil {
			return err
		}
		v7, err := field(v6, "votes")
		if err != nil {
			return err
		}
		votes, err := arrayOf(v7)
		if err != nil {
			return err
		}
		if err := require(len(votes) > 0 && rt.Equal(votes[0].AsString(), new("PASS")), "wrong verifier vote"); err != nil {
			return err
		}
		v8, err := field(turns[4], "after")
		if err != nil {
			return err
		}
		if err := count(v8, "open", 0); err != nil {
			return err
		}
		v9, err := field(turns[4], "after")
		if err != nil {
			return err
		}
		v10, err := field(v9, "merged")
		if err != nil {
			return err
		}
		if err := require(rt.Equal(v10.AsBool(), new(true)), "thread not merged"); err != nil {
			return err
		}
		list, err := threadCLI(h, c, "pr-thread", []string{"--repo", threadOwner, "--limit", "4", "--json"}, 0)
		if err != nil {
			return err
		}
		v11, err := field(list, "threads")
		if err != nil {
			return err
		}
		listed, err := arrayOf(v11)
		if err != nil {
			return err
		}
		ok := len(listed) == 2
		if ok {
			v12, err := field(listed[0], "number")
			if err != nil {
				return err
			}
			ok = rt.Equal(v12.AsInt64(), new(int64(7)))
		}
		ok2 := ok
		if ok2 {
			v13, err := field(listed[1], "number")
			if err != nil {
				return err
			}
			ok2 = rt.Equal(v13.AsInt64(), new(int64(12)))
		}
		if err := require(ok2, "wrong thread listing"); err != nil {
			return err
		}
		if _, err := threadCLI(h, c, "pr-thread", []string{"--repo", threadOwner, "--pr", "#12"}, 0); err != nil {
			return err
		}
		if _, err := threadCLI(h, c, "pr-thread", []string{threadPr, threadIssue, "--full", "--since", "11", "--last", "2"}, 0); err != nil {
			return err
		}
		if _, err := threadCLI(h, c, "pr-thread", []string{threadPr, threadMissing, "--json"}, 0); err != nil {
			return err
		}
	} else if label == "render" {
		frame, err := threadCLI(h, c, "arena-tui", []string{threadPr, "--ascii", "--width", "80", "--last", "2"}, 0)
		if err != nil {
			return err
		}
		frameText := rt.Or(frame.AsString(), "")
		if err := require(strings.Contains(frameText, "TURN 5/5") && strings.Contains(frameText, "newest comment 15"), "arena frame missing details"); err != nil {
			return err
		}
		if _, err := threadCLI(h, c, "pr-thread", []string{threadIssue, "--frames", "--since", "21"}, 0); err != nil {
			return err
		}
		if _, err := threadCLI(h, c, "pr-thread", []string{threadPr, "--frames", "--color", "--last", "1"}, 0); err != nil {
			return err
		}
		if _, err := threadCLI(h, c, "arena-tui", []string{threadPr, threadMissing, "--last", "1"}, 1); err != nil {
			return err
		}
		html, err := threadCLI(h, c, "pr-thread", []string{threadPr, "--format", "html"}, 0)
		if err != nil {
			return err
		}
		htmlText := rt.Or(html.AsString(), "")
		if err := require(strings.Contains(htmlText, "\\u003csum>"), "HTML escaping changed"); err != nil {
			return err
		}
		if _, err := threadCLI(h, c, "arena-tui", []string{threadPr, "--out", "report.html"}, 0); err != nil {
			return err
		}
		v, err := h.Fs.ReadText(join(c.Local.Repo, "report.html"))
		if err != nil {
			return Failure{Message: "missing report.html"}
		}
		saved, err := threadNormalize(v)
		if err != nil {
			return err
		}
		if err := require(saved == htmlText, "saved HTML differs"); err != nil {
			return err
		}
		v2, err := parse(jsonx.Encode(saved))
		if err != nil {
			return err
		}
		c.Records = append(c.Records, v2)
	} else if label == "errors" {
		for _, command := range []string{"pr-thread", "show-thread", "arena-tui"} {
			if _, err := threadCLI(h, c, command, []string{"--help"}, 0); err != nil {
				return err
			}
			if _, err := threadCLI(h, c, command, []string{}, 0); err != nil {
				return err
			}
		}
		if _, err := threadCLI(h, c, "show-thread", []string{"https://example.invalid/a/b/pull/12"}, 2); err != nil {
			return err
		}
		if _, err := threadCLI(h, c, "show-thread", []string{threadMissing}, 1); err != nil {
			return err
		}
		if _, err := threadCLI(h, c, "pr-thread", []string{threadMissing, "--json"}, 1); err != nil {
			return err
		}
		if _, err := threadCLI(h, c, "arena-tui", []string{threadMissing}, 1); err != nil {
			return err
		}
		invalid := [][]string{[]string{"--repo", "invalid"}, []string{"--last", "0"}, []string{"--width", "5"}, []string{"--unknown"}, []string{"--ascii", "--color"}, []string{"--format", "xml"}, []string{"not-a-thread"}}
		for _, args := range invalid {
			if _, err := threadCLI(h, c, "pr-thread", args, 2); err != nil {
				return err
			}
		}
	}
	return nil
}
