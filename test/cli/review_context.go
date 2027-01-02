package main

import (
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type GitFixture struct {
	Home string
	Repo string
	Git  string
	Env  []string
}

func gitOutput(h *Host, local GitFixture, args []string) (string, error) {
	v, err := isolatedRun(h, local.Git, args, local.Repo, local.Env, 30000000000)
	if err != nil {
		return "", err
	}
	v2, err := success(v)
	if err != nil {
		return "", err
	}
	return rt.Trim(v2), nil
}

func commitFixture(h *Host, local GitFixture, message string) (string, error) {
	if _, err := gitOutput(h, local, []string{"add", "-A"}); err != nil {
		return "", err
	}
	if _, err := gitOutput(h, local, []string{"commit", "-qm", message}); err != nil {
		return "", err
	}
	v, err := gitOutput(h, local, []string{"rev-parse", "HEAD"})
	if err != nil {
		return "", err
	}
	return v, nil
}

// Linux test runs can overlap a Windows scratch audit on the same checkout.
// Keep executable files inside each fixture without broadening its PATH.
func fixtureTool(h *Host, source, dest string) error {
	if sys.Target() == sys.Linux {
		v, err := h.Fs.Resolve(source)
		if err != nil {
			return err
		}
		if _, err := h.Fs.CopyFile(v, dest); err != nil {
			return err
		}
		v2, err := run(h, "/bin/chmod", []string{"700", dest})
		if err != nil {
			return err
		}
		if _, err := success(v2); err != nil {
			return err
		}
		v3, err := h.Fs.Resolve(dest)
		if err != nil {
			return err
		}
		if err := require(v3 == dest, "fixture executable escaped its directory"); err != nil {
			return err
		}
	} else if err := h.Fs.Symlink(source, dest); err != nil {
		return err
	}
	return nil
}

func gitFixture(h *Host, home string) (GitFixture, error) {
	repo, err := fixture(h, home, "repo")
	if err != nil {
		return GitFixture{}, err
	}
	found := discover(h, "git")
	if found == nil {
		return GitFixture{}, Failure{Message: "Git required for review fixtures"}
	}
	gitBin := *found
	var bin string
	if sys.Target() == sys.Windows {
		v, err := rt.ParentPathIn(rt.HostFlavor(), gitBin)
		if err != nil {
			return GitFixture{}, Failure{Message: "invalid Git path"}
		}
		bin = v
	} else {
		dir, err := fixture(h, home, "bin")
		if err != nil {
			return GitFixture{}, err
		}
		if err := fixtureTool(h, gitBin, join(dir, "git")); err != nil {
			return GitFixture{}, err
		}
		bin = dir
	}
	local := GitFixture{Home: home, Repo: repo, Git: gitBin, Env: isolatedEnv(h, home, home, bin)}
	if _, err := gitOutput(h, local, []string{"init", "-q"}); err != nil {
		return GitFixture{}, err
	}
	top, err := gitOutput(h, local, []string{"rev-parse", "--show-toplevel"})
	if err != nil {
		return GitFixture{}, err
	}
	v, err := h.Fs.Resolve(top)
	if err != nil {
		return GitFixture{}, err
	}
	v2, err := h.Fs.Resolve(repo)
	if err != nil {
		return GitFixture{}, err
	}
	if err := require(v == v2, "fixture Git root mismatch"); err != nil {
		return GitFixture{}, err
	}
	if _, err := gitOutput(h, local, []string{"config", "user.name", "Studio Fixture"}); err != nil {
		return GitFixture{}, err
	}
	if _, err := gitOutput(h, local, []string{"config", "user.email", "fixture@example.invalid"}); err != nil {
		return GitFixture{}, err
	}
	if _, err := gitOutput(h, local, []string{"config", "core.autocrlf", "false"}); err != nil {
		return GitFixture{}, err
	}
	if err := h.Fs.WriteText(join(repo, "README.md"), "Local fixture\n"); err != nil {
		return GitFixture{}, err
	}
	if _, err := commitFixture(h, local, "Initial fixture"); err != nil {
		return GitFixture{}, err
	}
	return local, nil
}

func reviewPacket(h *Host, pair Pair, local GitFixture, base, head string, options []string, status byte) (string, error) {
	args := []string{"github-app", "review-context", "--repo", local.Repo, "--base", base, "--head", head}
	for _, option := range options {
		args = append(args, option)
	}
	expected, err := isolatedRun(h, pair.Reference, args, local.Home, local.Env, 30000000000)
	if err != nil {
		return "", err
	}
	actual, err := isolatedRun(h, pair.Candidate, args, local.Home, local.Env, 30000000000)
	if err != nil {
		return "", err
	}
	expected.Out = rt.Replace(expected.Out, "\r\n", "\n")
	expected.Err = rt.Replace(expected.Err, "\r\n", "\n")
	actual.Out = rt.Replace(actual.Out, "\r\n", "\n")
	actual.Err = rt.Replace(actual.Err, "\r\n", "\n")
	if err := require(expected.Status == status, "unexpected review-context status: "+expected.Err); err != nil {
		return "", err
	}
	var v bool
	if status == 0 {
		v = expected.Err == ""
	} else {
		v = expected.Out == ""
	}
	if err := require(v, "unexpected review-context output stream"); err != nil {
		return "", err
	}
	if err := same("review-context", actual, expected); err != nil {
		return "", err
	}
	if status == 0 {
		return actual.Out, nil
	}
	return actual.Err, nil
}

func checkPacket(packet string, base, head string) error {
	if err := require(strings.HasPrefix(packet, "Committed source context: base="+base+" head="+head+"\n"), "wrong pinned range"); err != nil {
		return err
	}
	var files []string
	for _, line := range rt.Split(packet, "\n") {
		if !strings.HasPrefix(line, "--- ") {
			continue
		}
		fields := rt.Split(line, " ")
		if err := require(len(fields) >= 3, "malformed source header"); err != nil {
			return err
		}
		if strings.HasSuffix(line, ", changed) ---") {
			files = append(files, "changed:"+fields[1])
		} else if strings.HasSuffix(line, ", direct import) ---") {
			files = append(files, "import:"+fields[1])
		} else {
			return Failure{Message: "unexpected context header " + line}
		}
	}
	expected := []string{"changed:pkg/main.py", "changed:src/main.ts", "import:pkg/helpers.py", "import:src/color/index.ts"}
	if err := require(rt.Equal(files, expected), "changed files or direct imports out of order"); err != nil {
		return err
	}
	if err := require(strings.Contains(packet, "answer = 42") && strings.Contains(packet, "export const color = 'blue'"), "missing committed imports"); err != nil {
		return err
	}
	for _, excluded := range []string{"Uncommitted", "Transitive dependency", "Excluded fixture", "Old version"} {
		if err := require(!strings.Contains(packet, excluded), "unexpected review content: "+excluded); err != nil {
			return err
		}
	}
	for _, reason := range []string{"unsafe or excluded changed path", "unsafe or excluded import path", "src/binary.c: binary", "src/bad.cpp: unreadable or non-UTF-8 blob", "src/removed.rs: absent at head or non-regular file"} {
		if err := require(strings.Contains(packet, "- "+reason+"\n"), "missing exclusion: "+reason); err != nil {
			return err
		}
	}
	return nil
}

func reviewContext(h *Host, pair Pair, home string) error {
	local, err := gitFixture(h, home)
	if err != nil {
		return err
	}
	repo := local.Repo
	src, err := fixture(h, repo, "src")
	if err != nil {
		return err
	}
	color, err := fixture(h, src, "color")
	if err != nil {
		return err
	}
	pkg, err := fixture(h, repo, "pkg")
	if err != nil {
		return err
	}
	if err := h.Fs.WriteText(join(color, "index.ts"), "import '../palette';\nexport const color = 'blue';\n"); err != nil {
		return err
	}
	if err := h.Fs.WriteText(join(src, "palette.ts"), "// Transitive dependency\n"); err != nil {
		return err
	}
	if err := h.Fs.WriteText(join(pkg, "helpers.py"), "from . import nested\nanswer = 42\n"); err != nil {
		return err
	}
	if err := h.Fs.WriteText(join(pkg, "nested.py"), "# Transitive dependency\n"); err != nil {
		return err
	}
	if err := h.Fs.WriteText(join(src, "removed.rs"), "// Old version\n"); err != nil {
		return err
	}
	base, err := commitFixture(h, local, "Add libraries")
	if err != nil {
		return err
	}
	if err := h.Fs.WriteText(join(pkg, "main.py"), "from .helpers import answer\nprint(answer)\n"); err != nil {
		return err
	}
	if err := h.Fs.WriteText(join(src, "main.ts"), "import {color} from './color';\nimport './config';\nexport default color;\n"); err != nil {
		return err
	}
	if _, err := gitOutput(h, local, []string{"rm", "-q", "src/removed.rs"}); err != nil {
		return err
	}
	for _, path := range []string{"src/config.ts", ".hidden.py", "README.md", "two words.rs", "AGENTS.md"} {
		if err := h.Fs.WriteText(join(repo, path), "Excluded fixture content\n"); err != nil {
			return err
		}
	}
	if err := h.Fs.Write(join(src, "binary.c"), []byte{97, 0, 98}); err != nil {
		return err
	}
	if err := h.Fs.Write(join(src, "bad.cpp"), []byte{97, 255, 98}); err != nil {
		return err
	}
	head, err := commitFixture(h, local, "Use direct local imports")
	if err != nil {
		return err
	}
	first := "// café\n"
	if err := h.Fs.WriteText(join(repo, "a.rs"), first); err != nil {
		return err
	}
	if err := h.Fs.WriteText(join(repo, "b.rs"), "// b\n"); err != nil {
		return err
	}
	last, err := commitFixture(h, local, "Add two small files")
	if err != nil {
		return err
	}
	if err := h.Fs.WriteText(join(src, "main.ts"), "// Uncommitted text\n"); err != nil {
		return err
	}
	if err := h.Fs.WriteText(join(pkg, "helpers.py"), "# Uncommitted text\n"); err != nil {
		return err
	}
	blob, err := gitOutput(h, local, []string{"rev-parse", head + ":src/main.ts"})
	if err != nil {
		return err
	}
	before, err := gitOutput(h, local, []string{"status", "--porcelain"})
	if err != nil {
		return err
	}
	packet, err := reviewPacket(h, pair, local, base, head, []string{}, 0)
	if err != nil {
		return err
	}
	if err := require(strings.Contains(packet, "--- src/main.ts (head "+head+", blob "+blob+","), "wrong pinned blob"); err != nil {
		return err
	}
	if err := checkPacket(packet, base, head); err != nil {
		return err
	}
	limited, err := reviewPacket(h, pair, local, head, last, []string{"--max-files", "1"}, 0)
	if err != nil {
		return err
	}
	if err := require(strings.Contains(limited, "--- a.rs ") && !strings.Contains(limited, "--- b.rs ") && strings.Contains(limited, "file count limit"), "file limit ignored"); err != nil {
		return err
	}
	perFile, err := reviewPacket(h, pair, local, head, last, []string{"--max-file-bytes", strconv.Itoa(len(first) - 1)}, 0)
	if err != nil {
		return err
	}
	if err := require(strings.Contains(perFile, "a.rs: byte limit") && strings.Contains(perFile, "--- b.rs ") && !strings.Contains(perFile, "// caf"), "per-file byte limit ignored"); err != nil {
		return err
	}
	total, err := reviewPacket(h, pair, local, head, last, []string{"--max-total-bytes", strconv.Itoa(len(first))}, 0)
	if err != nil {
		return err
	}
	if err := require(strings.Contains(total, first) && strings.Contains(total, "b.rs: byte limit"), "total byte limit ignored"); err != nil {
		return err
	}
	v, err := reviewPacket(h, pair, local, head, head, []string{}, 0)
	if err != nil {
		return err
	}
	for _, line := range rt.Split(v, "\n") {
		if err := require(!strings.HasPrefix(line, "--- "), "unchanged range returned a file"); err != nil {
			return err
		}
	}
	bad := [][]string{[]string{"--max-files", "0"}, []string{"--max-file-bytes", "1048577"}, []string{"--max-total-bytes", "4194305"}}
	for _, options := range bad {
		v2, err := reviewPacket(h, pair, local, base, head, options, 1)
		if err != nil {
			return err
		}
		if err := require(v2 == "review-context: invalid context limits\n", "invalid limits accepted"); err != nil {
			return err
		}
	}
	v2, err := reviewPacket(h, pair, local, base, "HEAD", []string{}, 1)
	if err != nil {
		return err
	}
	if err := require(v2 == "review-context: base and head must be full lowercase object IDs\n", "symbolic HEAD accepted"); err != nil {
		return err
	}
	v3, err := reviewPacket(h, pair, local, base, blob, []string{}, 1)
	if err != nil {
		return err
	}
	if err := require(v3 == "review-context: base and head must identify commits\n", "blob accepted as a commit"); err != nil {
		return err
	}
	v4, err := gitOutput(h, local, []string{"status", "--porcelain"})
	if err != nil {
		return err
	}
	ok := v4 == before
	if ok {
		v5, err := gitOutput(h, local, []string{"rev-parse", "HEAD"})
		if err != nil {
			return err
		}
		ok = v5 == last
	}
	if err := require(ok, "review changed worktree or HEAD"); err != nil {
		return err
	}
	return nil
}
