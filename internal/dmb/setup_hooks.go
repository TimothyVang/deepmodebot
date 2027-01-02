package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func setupSim(h *Host, root string) (bool, error) {
	path := nativeJoin(root, simRel)
	if err := boardNoLink(h, path, "SIM store"); err != nil {
		return false, err
	}
	if fileExists(h, path) {
		return false, nil
	}
	if _, err := simWrite(h, path, simEmpty(jsonx.Value{})); err != nil {
		failure := err.(UsageError)
		return false, DbError{Message: failure.Message}
	}
	return true, nil
}

func setupHookScript() string {
	lines := []string{"#!/bin/sh", "# deepmodebot:slop-gate", "set -e", "rules_check() {", "[ -f .deepmodebot/rules/ledger.json ] || git cat-file -e HEAD:.deepmodebot/rules/ledger.json 2>/dev/null || return 0", "dmb rules check --root . --staged", "}", "ui_check() {", "staged_ui=$(git diff --cached --name-only --diff-filter=ACMR | grep -E '\\.(html|htm|css|scss|jsx|tsx|vue|svelte|astro)$' || true)", "[ -z \"$staged_ui\" ] && return 0", "dmb gate ui --root . --fail-on-p1", "}", "rules_check", "ui_check", "exec dmb gate slop --root . --staged", ""}
	return strings.Join(lines, "\n")
}

func setupCommonGit(h *Host, root string) *string {
	dot := nativeJoin(root, ".git")
	meta, err := h.Fs.Lstat(dot)
	if err != nil {
		return nil
	}
	if meta.Kind == sys.KindSymlink {
		return nil
	}
	raw := rt.Or(gitText(h, root, []string{"rev-parse", "--git-common-dir"}), "")
	if raw == "" {
		if meta.Kind == sys.KindDir {
			return new(dot)
		}
		return nil
	}
	var path string
	if rt.IsAbsolute(raw) {
		path = raw
	} else {
		path = nativeJoin(root, raw)
	}
	info, err := h.Fs.Lstat(path)
	if err != nil {
		return nil
	}
	if info.Kind != sys.KindDir {
		return nil
	}
	return new(path)
}

func setupWrite(h *Host, path, body string) error {
	if err := agentsWrite(h, path, body); err != nil {
		failure := err.(UsageError)
		return DbError{Message: failure.Message}
	}
	return nil
}

func setupInstallHooks(h *Host, root string) (*string, error) {
	for _, manager := range []string{".husky", ".pre-commit-config.yaml", "lefthook.yml"} {
		if rt.Try(h.Fs.Stat(nativeJoin(root, manager))).Err == nil {
			return new("skipped pre-commit hook (existing hook manager detected)"), nil
		}
	}
	found := setupCommonGit(h, root)
	if found == nil {
		return nil, nil
	}
	common := *found
	custom := rt.Or(gitText(h, root, []string{"config", "--get", "core.hooksPath"}), "")
	if !(custom == "") {
		return new("skipped .git/hooks/pre-commit: git runs hooks from core.hooksPath=" + custom + ", so add `dmb rules check --root . --staged` and `dmb gate slop --root . --staged` to its pre-commit"), nil
	}
	dir := nativeJoin(common, "hooks")
	if err := boardNoLink(h, dir, "hooks directory"); err != nil {
		return nil, err
	}
	if err := h.Fs.MakeDirAll(dir); err != nil {
		failure := err.(sys.IoError)
		return nil, DbError{Message: gateMapError(failure.Kind)}
	}
	hook := nativeJoin(dir, "pre-commit")
	if err := boardNoLink(h, hook, "hook"); err != nil {
		return nil, err
	}
	if fileExists(h, hook) {
		v, _ := h.Fs.ReadText(hook)
		if !strings.Contains(v, "deepmodebot:slop-gate") {
			return new("skipped .git/hooks/pre-commit (custom hook already exists)"), nil
		}
	}
	if err := setupWrite(h, hook, setupHookScript()); err != nil {
		return nil, err
	}
	if sys.Target() != sys.Windows {
		cmd := sys.NewCommand("/bin/chmod")
		cmd.Args = []string{"755", hook}
		message := "could not make the pre-commit hook executable: " + hook
		out, err := h.Process.Run(cmd)
		if err != nil {
			return nil, DbError{Message: message}
		}
		if out.Status != sys.ExitCode(0) {
			return nil, DbError{Message: message}
		}
	}
	return new("installed .git/hooks/pre-commit"), nil
}

func setupRuleWrite(h *Host, root string, approval bool, name, wanted string) (string, error) {
	if !approval {
		if err := setupWrite(h, nativeJoin(root, name), wanted); err != nil {
			return "", err
		}
		return "", nil
	}
	if !fileExists(h, nativeJoin(root, ledgerPath)) {
		return "skipped " + name + ": rule approval is on but " + ledgerPath + " is missing; restore it with `git checkout HEAD -- .deepmodebot/rules`", nil
	}
	prop, err := rulesPropose(h, root, name, rulesBytes(wanted), "refresh the deepmodebot managed rules", "deepmodebot init")
	if err != nil {
		failure := err.(UsageError)
		return "", DbError{Message: failure.Message}
	}
	pid := boardDisplay(prop, "id", "")
	return "proposed " + name + " as [" + pid + "] for the owner (`deepmodebot rules approve " + pid + "`)", nil
}

func setupTestStem(name string) bool {
	dot, ok := rt.FindLast(name, ".")
	if !ok {
		dot = len(name)
	}
	stem := rt.AsciiLower(name[:dot])
	if strings.HasSuffix(rt.AsciiLower(name), ".blood") && (stem == "test" || stem == "tests" || strings.HasSuffix(stem, "_tests")) {
		return true
	}
	return strings.HasPrefix(stem, "test_") || strings.HasSuffix(stem, "_test") || strings.HasSuffix(stem, ".test") || strings.HasSuffix(stem, "_spec") || strings.HasSuffix(stem, ".spec")
}

func setupSourceCounts(h *Host, root string) (int, int) {
	exts := []string{"py", "js", "ts", "tsx", "jsx", "mjs", "rs", "blood", "go", "java", "cs", "cpp", "c"}
	dirs := []string{"test", "tests", "spec", "__tests__"}
	stack := []rt.Tuple2[string, bool]{rt.Tuple2[string, bool]{A: root, B: false}}
	source := 0
	tests := 0
	for !(len(stack) == 0) {
		pair, ok := rt.Pop(&stack)
		dir, underTests := pair.A, pair.B
		if !ok {
			break
		}
		entries, err := h.Fs.List(dir)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			name := entry.Name
			if entry.Kind == sys.KindDir && !slices.Contains(setupSkip, name) {
				stack = append(stack, rt.Tuple2[string, bool]{A: nativeJoin(dir, name), B: underTests || slices.Contains(dirs, name)})
			} else if entry.Kind == sys.KindFile {
				v, _ := rt.Extension(name)
				if slices.Contains(exts, rt.AsciiLower(v)) {
					source++
					tests = setupCountTest(tests, underTests, name)
				}
			}
		}
	}
	return source, tests
}

func setupCountTest(tests int, underTests bool, name string) int {
	if underTests || setupTestStem(name) {
		tests++
	}
	return tests
}

func setupVerifyTests(h *Host, root string) byte {
	source, tests := setupSourceCounts(h, root)
	if source == 0 {
		return 0
	}
	var detail string
	if tests > 0 {
		detail = "found " + strconv.Itoa(tests) + " test file(s), but no test command is configured"
	} else {
		detail = "found source code but no test files"
	}
	h.Stdio.Eprintln("verify-tests: " + detail + ". Add real behavioral tests and wire their command into .deepmodebot/ci.yml.")
	return 1
}
