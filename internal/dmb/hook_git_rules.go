package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

// The global options prefix is shared by all built-in Git subcommands.
const hookGitPrefix string = `git( +(-[cC]|--git-dir|--work-tree|--namespace) +("[^"]*"|'[^']*'|[^ "'-])("[^"]*"|'[^']*'|[^ "'])*| +-("[^"]*"|'[^']*'|[^ "';&|])+)*`

var hookGitRulesValue []string = []string{"@git +reset( +[^ ;&|]+)* +--hard", "@git +clean( +[^ ;&|]+)* +(-[a-zA-Z]*f|--force)", `@git +(checkout|restore)( +[^ ;&|]+)* +(\.[/\\]*|"\.[/\\]*"|'\.[/\\]*'|:/|":/"|':/'|:\(top\)\.?|":\(top\)\.?"|':\(top\)\.?')( |;|&|\||\)|$)`, "@git +stash +(clear|drop)", "@git +worktree +remove( +[^ ;&|]+)* +(-f|--force)", "@unless-merged @git +branch( +[^ ;&|]+)* +(-[a-zA-Z]*D[a-zA-Z]*|-[a-zA-Z]*d[a-zA-Z]*f[a-zA-Z]*|-[a-zA-Z]*f[a-zA-Z]*d[a-zA-Z]*|(--delete|-[a-zA-Z]*d[a-zA-Z]*)( +[^ ;&|]+)* +(--force|-[a-zA-Z]*f[a-zA-Z]*)|(--force|-[a-zA-Z]*f[a-zA-Z]*)( +[^ ;&|]+)* +(--delete|-[a-zA-Z]*d[a-zA-Z]*))( |;|&|\\||\\)|$)", "@git +(filter-branch|filter-repo)", "@git +update-ref( +[^ ;&|]+)* +(-d|--delete)( |;|&|\\||\\)|$)", "@git +reflog +expire", "@git +gc( +[^ ;&|]+)* +--prune=now", "@git +push( +[^ ;&|]+)* +(--force|-f)( |;|&|\\||\\)|$)", "@git +push( +[^ ;&|]+)* +-[a-zA-Z]*f[a-zA-Z]*( |;|&|\\||\\)|$)", "@git +push( +[^ ;&|]+)* +[\"']?\\+[^ ;&|]+", "@git +push( +[^ ;&|]+)* +(--mirror|--delete|-d|--prune)( |;|&|\\||\\)|$)", "@git +push( +[^ ;&|]+)* +[\"']?:[^ ;&|]+", `@unless-requested @git +push( +[^ ;&|]+)* +["']?([^ ;&|'"]*:)?(refs/heads/)?(main|master|trunk)["']?( |;|&|\||\)|$)`, "@git +push( +[^ ;&|]+)* +--all( |;|&|\\||\\)|$)", "@branch (main|master|trunk) @git +push( +-[^ ]+)*( +[^- ;&|)][^ ;&|)]*)?( +-[^ ]+)* *(;|&|\\||\\)|$)", `@branch (main|master|trunk) @git +push( +[^ ;&|]+)* +["']?(HEAD|@)["']?( |;|&|\||\)|$)`, "@git +commit( +[^ ;&|]+)* +(-n|--no-verify)( |;|&|\\||\\)|$)", `(^|[ ;&|(])["']?--(skip-reference|skip-fidelity|skip-gates?|skip-verify|skip-validation|bypass-gate|pass-if-no-tests|passWithNoTests|no-cov|(update-snapshots|snapshot-update|overwrite-snapshots|updateSnapshot)(=[^ ;&|)'"]+)?)["']?( |;|&|\||\)|$)`, `(^|[ ;&|(])["']?(--require-spark-receipt( +|=)["']?false|--gate-mode( +|=)["']?off|--measured-gates( +|=)["']?off|--check-360( +|=)["']?(false|0))["']?( |;|&|\||\)|$)`, `(^|[ ;&|(])((jest|vitest|playwright +test)( +[^ ;&|]+)* +["']?(-u|--update)["']?|cargo( +[^ ;&|]+)* +insta +accept|(UPDATE_SNAPSHOTS|SNAPSHOT_UPDATE|INSTA_UPDATE)=["']?(1|true|always|all)["']?|go +test( +[^ ;&|]+)* +-run(=| +)["']?\^\$["']?)( |;|&|\||\)|$)`, `(reward-guard\.db|contract-lock\.json|judge_verdicts|reward_guard\.py +[^;&|]*record-judge)`}

var hookGitGlobalArgFlags []string = []string{"-C", "-c", "--git-dir", "--work-tree", "--namespace", "--super-prefix", "--config-env"}

func hookWordBase(word string) string {
	low := rt.AsciiLower(word)
	rel := strings.Contains(word, "\\") && !strings.Contains(word, "/") && (strings.HasSuffix(low, ".exe") || strings.HasSuffix(low, ".cmd") || strings.HasSuffix(low, ".bat") || strings.HasSuffix(low, ".ps1"))
	var path string
	if rel || hookIsWindowsPathValue(word) {
		path = rt.Replace(word, "\\", "/")
	} else {
		path = hookStripPosixUnquotedEscapesToken(word)
	}
	v, _ := rt.FileName(path)
	name := rt.AsciiLower(v)
	v2, ok := strings.CutSuffix(name, ".exe")
	if !ok {
		v2 = name
	}
	return v2
}

func hookLeadIndex(words []string) int {
	prefixValue := []string{"sudo", "time", "command", "env", "nohup", "exec", "builtin", "nice", "then", "do", "else", "{"}
	assign := compileRule("^[A-Za-z_]\\w*=")
	prefixed := false
	for i := range len(words) {
		w := words[i]
		if findRule(assign, w, 0) != nil || slices.Contains(prefixValue, hookWordBase(w)) {
			prefixed = true
		} else if !prefixed || !strings.HasPrefix(w, "-") {
			return i
		}
	}
	return len(words)
}

type HookGitRule struct {
	Command   Pattern
	Git       bool
	Branch    *Pattern
	Merged    bool
	Requested bool
}

func hookGitParse(raw string, builtin bool) (HookGitRule, error) {
	line := rt.TrimStart(raw)
	merged := strings.HasPrefix(line, "@unless-merged ")
	requested := strings.HasPrefix(line, "@unless-requested ")
	var branch *Pattern
	expr := raw
	if merged {
		expr = rt.TrimStart(line[15:len(line)])
	} else if requested {
		expr = line[18:len(line)]
	} else if found := findRule(compileRule("^@branch +([^ ]+) +(.+)$"), line, 0); found != nil {
		v, err := guardCompile("^(" + found.Groups[1] + ")$")
		if err != nil {
			return HookGitRule{}, DbError{Message: "invalid @branch regex"}
		}
		branch = new(v)
		expr = found.Groups[2]
	}
	if builtin {
		expr = rt.Replace(expr, "@git", hookGitPrefix)
	}
	command, err := guardCompile(expr)
	if err != nil {
		return HookGitRule{}, DbError{Message: "invalid git-guard regex: " + hookRegexError("(?m)"+expr)}
	}
	v2, ok := strings.CutPrefix(expr, "(?m)")
	if !ok {
		v2 = expr
	}
	return HookGitRule{Command: command, Git: strings.HasPrefix(v2, "git("), Branch: branch, Merged: merged, Requested: requested}, nil
}

func hookGitRules(h *Host) ([]HookGitRule, bool, error) {
	path := rt.Trim(rt.Or(h.Env.Var("DEEPMODEBOT_GIT_GUARD_PATTERNS"), ""))
	builtin := path == ""
	var raw string
	if builtin {
		raw = strings.Join(hookGitRulesValue, "\n")
	} else {
		v, err := h.Fs.ReadText(path)
		if err != nil {
			return nil, false, DbError{Message: "git guard: cannot read " + path + "; blocking until it is restored."}
		}
		raw = v
	}
	var rules []HookGitRule
	for _, line := range rt.Lines(raw) {
		if rt.Trim(line) == "" || strings.HasPrefix(rt.TrimStart(line), "#") {
			continue
		}
		var rule HookGitRule
		subject := rt.Try(hookGitParse(line, builtin))
		if subject.Err == nil {
			rule = subject.Value
		} else {
			e := subject.Err.(DbError)
			return nil, false, DbError{Message: "git guard: invalid pattern file " + path + " (" + e.Message + "); blocking until it is restored."}
		}
		rules = append(rules, rule)
	}
	return rules, builtin, nil
}
