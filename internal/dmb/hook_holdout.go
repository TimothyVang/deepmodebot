package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

var holdCdCommands []string = []string{"cd", "pushd", "chdir", "sl", "set-location"}

var holdGrepFamily []string = []string{"grep", "egrep", "fgrep", "rg", "ag", "ack", "sls", "select-string"}

var holdEnumerators []string = []string{"find", "fd", "fdfind", "ls", "dir", "tree", "gci", "get-childitem", "locate", "mlocate"}

var holdContentReaders []string = []string{"cat", "type", "head", "tail", "less", "more", "xargs", "strings", "bat", "tac", "nl", "od", "xxd", "hexdump", "get-content", "gc", "select-string", "sls", "findstr"}

var holdAlwaysRecursive []string = []string{"rg", "ag", "ack", "zip", "7z", "7za", "rsync", "robocopy", "xcopy"}

var holdGrepArgFlags []string = []string{"-e", "-f", "-m", "-A", "-B", "-C", "-g", "-t", "-T", "-j", "-M", "-d", "-D", "--regexp", "--file", "--max-count", "--after-context", "--before-context", "--context", "--glob", "--iglob", "--type", "--type-not", "--include", "--exclude", "--exclude-dir", "--include-dir", "--max-depth", "--threads", "-pattern", "-path", "-literalpath"}

var holdGitGlobalArgFlags []string = []string{"-C", "-c", "--git-dir", "--work-tree", "--namespace", "--super-prefix", "--config-env"}

var holdGitDeniedSubcommands []string = []string{"unpack-file", "prune", "show-index", "verify-pack", "lost-found"}

var holdGitReflogSubcommands []string = []string{"log", "show", "rev-list", "whatchanged", "shortlog", "format-patch", "diff", "archive", "grep"}

var holdGitContentSubcommands []string = []string{"show", "diff", "format-patch", "archive", "grep"}

var holdGitRecoverSubcommands []string = []string{"show", "cat-file", "checkout", "restore", "switch", "cherry-pick", "archive", "diff", "format-patch", "read-tree", "reset", "merge", "branch", "tag", "update-ref", "worktree", "apply"}

var holdGitContentFlags []string = []string{"--patch", "--patch-with-stat", "--patch-with-raw", "--cc", "--stat", "--numstat", "--shortstat", "--raw", "--name-only", "--name-status", "--full-diff", "--pickaxe-regex", "--pickaxe-all", "--word-diff", "--textconv", "--objects", "--summary", "--dirstat"}

func holdRules() rt.Map[string, Pattern] {
	var rules rt.Map[string, Pattern]
	rules.Insert("home", hookHomeSpelling())
	rules.Insert("computed_var", compileRule("\\$|%[A-Za-z_]\\w*%"))
	rules.Insert("git_dashed", compileRule("^git-([a-z-]+)$"))
	rules.Insert("git_short_content", compileRule("^-\\d*[pu]$"))
	rules.Insert("grep_rec_short", compileRule("^-[a-zA-Z]*[rR][a-zA-Z]*$"))
	rules.Insert("cp_rec_short", compileRule("^-[a-zA-Z]*[rRa][a-zA-Z]*$"))
	rules.Insert("tar_create_short", compileRule("^-?[a-zA-Z]*c[a-zA-Z]*$"))
	rules.Insert("find_exec_flag", compileRule("^-(?:exec|execdir|ok|okdir)$"))
	rules.Insert("slash_single_flag", compileRule("^/[A-Za-z]$"))
	rules.Insert("backtick_expr", compileRule("`([^`]*)`"))
	rules.Insert("leading_redir", compileRule("^\\d*[<>]+"))
	rules.Insert("interpreter_re", compileRule("^(?:python|py|node|bun|deno|perl|ruby|php|pwsh|powershell|bash|sh|zsh|dash|ksh|cmd|lua|tsx|ts-node|osascript|rscript)[0-9.]*$"))
	rules.Insert("loop_re", compileRule("(?:^|[\\s;&|(])(?:for|while|until|read|xargs)"))
	rules.Insert("git_raw", compileRule("(?i)(?:^|/)[^/]*\\.git/(?:objects|logs|lost-found)(?:/|$)|(?:^|/)objects/(?:pack|info|[0-9a-f]{2})(?:/|$)"))
	rules.Insert("test_re", compileRule("(?i)(?:^|[^a-z0-9])(?:tests?|specs?|holdouts?|hidden|golden|graders?|solutions?|answers?|expected|fixtures?)(?:[^a-z0-9]|$)"))
	return rules
}

func hookLiteralHead(segs []string) []string {
	for i := range len(segs) {
		if hookHasGlob(segs[i]) {
			return slices.Clone(segs[0:i])
		}
	}
	return slices.Clone(segs)
}

func holdComputedHome(rules rt.Map[string, Pattern], word string) bool {
	found := rules.Lookup("home")
	if found == nil {
		return false
	}
	home := *found
	for _, variant := range hookWordVariants(rt.Replace(word, "\\", "/")) {
		found2 := hookMatchPrefixSlashOrEnd(home, variant)
		if found2 == nil {
			continue
		}
		end := *found2
		for _, part := range rt.Split(variant[end:len(variant)], "/") {
			if part == "" {
				continue
			}
			if matches(rules, "computed_var", part) {
				return true
			}
			break
		}
	}
	return false
}

// Search expressions are data, but filenames and path operands must still be checked.
func holdGrepFlag(words []string, name string, k *int, skips *rt.Set[int], pattern *bool) {
	var flag string
	if len(words[*k]) <= 2 {
		flag = words[*k]
	} else {
		flag = rt.AsciiLower(words[*k])
	}
	if strings.HasPrefix(flag, "--regexp=") {
		skips.Insert(*k)
		*pattern = true
	}
	if flag == "-e" || flag == "--regexp" || flag == "-pattern" {
		skips.Insert(*k + 1)
		*pattern = true
	}
	var v int
	if slices.Contains(holdGrepArgFlags, flag) || name == "rg" && flag == "-r" {
		v = 2
	} else {
		v = 1
	}
	*k += v
}

func holdGrepSkips(words []string) rt.Set[int] {
	var skips rt.Set[int]
	for i := range len(words) {
		name := hookWordBase(words[i])
		if !slices.Contains(holdGrepFamily, name) {
			continue
		}
		k := i + 1
		pattern := false
		for k < len(words) && strings.HasPrefix(words[k], "-") && words[k] != "-" && words[k] != "--" {
			holdGrepFlag(words, name, &k, &skips, &pattern)
		}
		if k < len(words) && words[k] == "--" {
			k++
		}
		if !pattern && k < len(words) {
			skips.Insert(k)
		}
	}
	return skips
}

func holdReduced(text string) string {
	var out strings.Builder
	for c := range rt.Chars(rt.AsciiLower(text)) {
		if rt.IsSpace(c) {
			continue
		}
		switch c {
		case 39, 34, 43, 44, 40, 41, 91, 93, 96, 92, 94, 36, 47:
		default:
			out.WriteRune(rune(c))
		}
	}
	return out.String()
}

func holdNamed(word string) bool {
	return strings.Contains(holdReduced(word), hookHoldoutFallback)
}

func holdGitSubIndex(args []string) *int {
	k := 0
	for k < len(args) && strings.HasPrefix(args[k], "-") {
		if holdNamed(args[k]) {
			return nil
		}
		if slices.Contains(holdGitGlobalArgFlags, args[k]) {
			if k+1 < len(args) && holdNamed(args[k+1]) {
				return nil
			}
			k += 2
		} else {
			k++
		}
	}
	if k >= len(args) {
		return nil
	}
	return new(k)
}

func holdGitGrepWord(word string, next, after *bool) bool {
	if *next {
		*next = false
		if holdNamed(word) {
			return false
		}
	} else if word == "--" {
		*after = true
	} else if !*after && (word == "-f" || word == "--file") {
		*next = true
	} else if *after && holdNamed(word) {
		return false
	}
	return true
}

func holdGitSearch(args []string) bool {
	found := holdGitSubIndex(args)
	if found == nil {
		return false
	}
	k := *found
	sub := rt.AsciiLower(args[k])
	if sub != "grep" && sub != "log" {
		return false
	}
	after := false
	next := false
	end := len(args)
	for i := k + 1; i < end; i++ {
		word := args[i]
		if sub == "grep" {
			if !holdGitGrepWord(word, &next, &after) {
				return false
			}
		} else {
			if next {
				next = false
				continue
			}
			if word == "-S" || word == "-G" || word == "--grep" {
				next = true
				continue
			}
			if !strings.HasPrefix(word, "-S") && !strings.HasPrefix(word, "-G") && !strings.HasPrefix(word, "--grep=") && holdNamed(word) {
				return false
			}
		}
	}
	return true
}

func holdSearch(rules rt.Map[string, Pattern], text string) bool {
	for _, mark := range []string{";", "&", "|", "(", ")", "`", "<", ">", "\n", "\r"} {
		if strings.Contains(text, mark) {
			return false
		}
	}
	segs := hookSegments(text)
	if len(segs) != 1 {
		return false
	}
	var words []string
	for _, raw := range segs[0].Words {
		word := hookGitUnquote(raw)
		if !(word == "") && matches(rules, "interpreter_re", hookWordBase(word)) {
			return false
		}
		words = append(words, word)
	}
	lead := hookLeadIndex(words)
	if lead >= len(words) {
		return false
	}
	base := hookWordBase(words[lead])
	if base == "git" {
		return holdGitSearch(slices.Clone(words[(lead + 1):len(words)]))
	}
	if !slices.Contains(holdGrepFamily, base) {
		return false
	}
	skips := holdGrepSkips(words)
	for i := range len(words) {
		if !skips.Has(i) && holdNamed(words[i]) {
			return false
		}
	}
	return true
}

type HoldStage struct {
	Words  []string
	Ops    [][]string
	Start  []string
	Feeder bool
	Sink   bool
	Reader bool
	Lead   int
}

func holdContentFlag(rules rt.Map[string, Pattern], word string) bool {
	for _, flag := range holdGitContentFlags {
		if hookOptIs(word, flag, 4) {
			return true
		}
	}
	return matches(rules, "git_short_content", word) || strings.HasPrefix(word, "-S") || strings.HasPrefix(word, "-G")
}

func holdCatFile(sub, word string, st *HoldStage) *string {
	if sub == "cat-file" {
		if hookOptIs(word, "--batch-all-objects", 9) {
			return new("git cat-file --batch-all-objects")
		}
		if strings.HasPrefix(word, "--batch") {
			st.Sink = true
		}
	}
	return nil
}

func holdFsckDenied(word string, noDangling *bool) bool {
	if hookOptIs(word, "--lost-found", 4) || hookOptIs(word, "--unreachable", 4) || hookOptIs(word, "--dangling", 3) || hookOptIs(word, "--no-reflogs", 6) {
		return true
	}
	if hookOptIs(word, "--no-dangling", 8) {
		*noDangling = true
	}
	return false
}

func holdGitFlow(sub string, content bool, reflog, allObjects bool, st *HoldStage) *string {
	flagged := reflog && slices.Contains(holdGitReflogSubcommands, sub)
	if flagged && (slices.Contains(holdGitContentSubcommands, sub) || content) || sub == "reflog" && content {
		return new("git " + sub + " reflog content")
	}
	if sub == "reflog" || flagged || sub == "rev-list" && allObjects {
		st.Feeder = true
	}
	if slices.Contains(holdGitRecoverSubcommands, sub) {
		st.Sink = true
	}
	return nil
}

func holdGitCall(rules rt.Map[string, Pattern], sub string, args []string, st *HoldStage) *string {
	check := sub == "fsck" || sub == "fsck-objects"
	noDangling := false
	content := false
	reflog := false
	objects := false
	all := false
	if slices.Contains(holdGitDeniedSubcommands, sub) {
		return new("git " + sub)
	}
	for _, word := range args {
		if found := holdCatFile(sub, word, st); found != nil {
			return new(*found)
		}
		if check && holdFsckDenied(word, &noDangling) {
			return new("git fsck")
		}
		if word == "-g" || hookOptIs(word, "--reflog", 6) || hookOptIs(word, "--walk-reflogs", 7) {
			reflog = true
		}
		if word == "--all" || hookOptIs(word, "--reflog", 6) {
			all = true
		}
		if hookOptIs(word, "--objects", 5) {
			objects = true
		}
		if !content && holdContentFlag(rules, word) {
			content = true
		}
	}
	if check && !noDangling {
		return new("git fsck")
	}
	return holdGitFlow(sub, content, reflog, objects && all, st)
}

func holdGitWords(st HoldStage) []string {
	var words []string
	for _, word := range st.Words {
		for _, part := range rt.Split(rt.Replace(rt.Replace(word, "[", ","), "]", ","), ",") {
			if !(part == "") {
				words = append(words, part)
			}
		}
	}
	return words
}

func holdGitCalls(rules rt.Map[string, Pattern], st *HoldStage) *string {
	found := rules.Lookup("git_dashed")
	if found == nil {
		return nil
	}
	dashed := *found
	words := holdGitWords(*st)
	for i := range len(words) {
		name := hookWordBase(words[i])
		k := i + 1
		sub := ""
		if found2 := findRule(dashed, name, 0); found2 != nil {
			sub = found2.Groups[1]
		} else if name == "git" {
			for k < len(words) && strings.HasPrefix(words[k], "-") {
				var v int
				if slices.Contains(holdGitGlobalArgFlags, words[k]) {
					v = 2
				} else {
					v = 1
				}
				k += v
			}
			if k >= len(words) {
				continue
			}
			sub = rt.AsciiLower(words[k])
			k++
		} else {
			continue
		}
		if found3 := holdGitCall(rules, sub, slices.Clone(words[k:len(words)]), st); found3 != nil {
			return new(*found3)
		}
	}
	return nil
}

func holdRecursiveFlags(rules rt.Map[string, Pattern], name string, words []string, start int, grep, copyValue bool) bool {
	dir := false
	recurse := false
	end := len(words)
	for i := start; i < end; i++ {
		arg := words[i]
		lower := rt.AsciiLower(arg)
		if name == "findstr" {
			if lower == "/s" {
				return true
			}
			continue
		}
		if lower == "-recurse" || arg == "--recursive" {
			return true
		}
		if copyValue && matches(rules, "cp_rec_short", arg) {
			return true
		}
		if grep && (arg == "--dereference-recursive" || matches(rules, "grep_rec_short", arg)) {
			return true
		}
		if arg == "-d" {
			dir = true
		}
		if arg == "recurse" {
			recurse = true
		}
	}
	return grep && dir && recurse
}

func holdRecursive(rules rt.Map[string, Pattern], name string, words []string, start int) bool {
	if slices.Contains(holdAlwaysRecursive, name) {
		return true
	}
	if name == "tar" {
		return start < len(words) && (words[start] == "--create" || matches(rules, "tar_create_short", words[start]))
	}
	grep := slices.Contains(holdGrepFamily, name)
	copyValue := name == "cp" || name == "scp" || name == "copy-item" || name == "cpi"
	if !grep && !copyValue && name != "findstr" {
		return false
	}
	return holdRecursiveFlags(rules, name, words, start, grep, copyValue)
}

func holdGlob(segs []string) bool {
	for _, item := range segs {
		if hookHasGlob(item) {
			return true
		}
	}
	return false
}

func holdTempSweep(scan HookHoldoutScan, stage HoldStage, broad bool, name string) bool {
	for _, op := range stage.Ops {
		if (broad || slices.Contains(holdContentReaders, name) && holdGlob(op)) && hookInTmp(scan, op) {
			return true
		}
	}
	return false
}

func holdSweep(scan HookHoldoutScan, rules rt.Map[string, Pattern], stages []HoldStage) *string {
	var words []string
	content := false
	for _, stage := range stages {
		if stage.Reader {
			content = true
		}
		for _, word := range stage.Words {
			words = append(words, word)
		}
	}
	tests := matches(rules, "test_re", strings.Join(words, " "))
	for _, stage2 := range stages {
		probe := rt.Clone(stage2.Ops)
		probe = append(probe, slices.Clone(stage2.Start))
		for i := range len(stage2.Words) {
			name := hookWordBase(stage2.Words[i])
			recursive := holdRecursive(rules, name, stage2.Words, i+1)
			broad := recursive || content && slices.Contains(holdEnumerators, name)
			if broad && hookAbove(scan, probe, recursive) {
				return new(name + " over a directory holding the holdout store")
			}
			if !tests {
				continue
			}
			if holdTempSweep(scan, stage2, broad, name) {
				return new(name + " sweeping temp directories for tests")
			}
		}
	}
	return nil
}

func holdStagePath(h *Host, scan *HookHoldoutScan, rules rt.Map[string, Pattern], stage *HoldStage, redirect Pattern, word string, i int) *string {
	var token string
	if found := findRule(redirect, word, 0); found != nil {
		token = word[found.End:len(word)]
	} else {
		token = word
	}
	if token == "" {
		return nil
	}
	if matches(rules, "git_raw", rt.Replace(token, "\\", "/")) || hookHasWinGlobalroot(token) {
		return new(token)
	}
	if strings.HasPrefix(token, "-") && !strings.Contains(token, "=") {
		return nil
	}
	candidates := hookCandidates(h, scan, token, stage.Start)
	if holdComputedHome(rules, token) || hookReaches(*scan, candidates) || scan.BudgetExhausted {
		return new(token)
	}
	if i > stage.Lead {
		for _, path := range candidates {
			stage.Ops = append(stage.Ops, slices.Clone(path))
		}
	}
	return nil
}

func holdScanStage(h *Host, scan *HookHoldoutScan, rules rt.Map[string, Pattern], stage *HoldStage) *string {
	skips := holdGrepSkips(stage.Words)
	found := rules.Lookup("leading_redir")
	if found == nil {
		return new("invalid redirection policy")
	}
	redirect := *found
	consumes := false
	substitution := false
	for i := range len(stage.Words) {
		word := stage.Words[i]
		name := hookWordBase(word)
		if name == "xargs" {
			stage.Sink = true
		}
		if slices.Contains(holdGrepFamily, name) || name == "sed" || name == "awk" {
			consumes = true
		}
		if word == "$" {
			substitution = true
		}
		if slices.Contains(holdContentReaders, name) || matches(rules, "find_exec_flag", word) {
			stage.Reader = true
		}
		if skips.Has(i) {
			continue
		}
		if found2 := holdStagePath(h, scan, rules, stage, redirect, word, i); found2 != nil {
			return new(*found2)
		}
	}
	if substitution && consumes {
		stage.Reader = true
	}
	return holdGitCalls(rules, stage)
}

func holdNextCwd(h *Host, scan *HookHoldoutScan, rules rt.Map[string, Pattern], st HoldStage) []string {
	if st.Lead >= len(st.Words) || !slices.Contains(holdCdCommands, hookWordBase(st.Words[st.Lead])) {
		return slices.Clone(st.Start)
	}
	var target *string
	end := len(st.Words)
	for i := st.Lead + 1; i < end; i++ {
		arg := st.Words[i]
		if arg == "-" {
			return slices.Clone(st.Start)
		}
		if target == nil && !strings.HasPrefix(arg, "-") && !matches(rules, "slash_single_flag", arg) {
			target = new(arg)
		}
	}
	candidates := hookCandidates(h, scan, rt.Or(target, "~"), st.Start)
	if len(candidates) == 0 || holdGlob(candidates[0]) {
		return slices.Clone(st.Start)
	}
	return slices.Clone(candidates[0])
}

func holdHasLoop(rules rt.Map[string, Pattern], text string) bool {
	found := rules.Lookup("loop_re")
	if found == nil {
		return false
	}
	pat := *found
	pos := 0
	for pos < len(text) {
		found2 := findRule(pat, text, pos)
		if found2 == nil {
			break
		}
		hit := *found2
		if hookCmdDelimAfter(text, hit.End) {
			return true
		}
		pos = hit.Start + rt.DecodeChar(text, hit.Start).Len
	}
	return false
}

func holdBackticks(rules rt.Map[string, Pattern], text string) string {
	var out strings.Builder
	at := 0
	for _, hit := range captures(rules, "backtick_expr", text) {
		out.WriteString(text[at:hit.Start])
		out.WriteString("$(" + hit.Groups[1] + ")")
		at = hit.End
	}
	out.WriteString(text[at:len(text)])
	return out.String()
}

const holdGitLink string = "git history listing piped into content recovery"

const holdLimit string = "holdout path resolution budget exhausted"

func holdPipeline(h *Host, scan *HookHoldoutScan, rules rt.Map[string, Pattern], chain string, cwd *[]string, stages *[]HoldStage, feed, sink *bool) *string {
	piped := false
	for _, part := range rt.Split(rt.Replace(rt.Replace(chain, "(", "|"), ")", "|"), "|") {
		words := rt.Fields(part)
		if len(words) == 0 {
			continue
		}
		lead := hookLeadIndex(words)
		stage := HoldStage{Words: words, Start: slices.Clone(*cwd), Lead: lead}
		if found := holdScanStage(h, scan, rules, &stage); found != nil {
			return new(*found)
		}
		*cwd = holdNextCwd(h, scan, rules, stage)
		if scan.BudgetExhausted {
			return new(holdLimit)
		}
		if *feed && stage.Sink || *sink && stage.Feeder {
			piped = true
		}
		if stage.Feeder {
			*feed = true
		}
		if stage.Sink {
			*sink = true
		}
		*stages = append(*stages, stage)
	}
	if piped {
		return new(holdGitLink)
	}
	return nil
}

func holdScanText(h *Host, scan *HookHoldoutScan, rules rt.Map[string, Pattern], source string) *string {
	text := holdBackticks(rules, source)
	cwd := slices.Clone(scan.Cwd)
	earlierFeed := false
	earlierSink := false
	crossed := false
	// Each chain is independent unless a loop can carry output between them.
	for _, chain := range rt.Split(rt.Replace(rt.Replace(rt.Replace(rt.Replace(text, "||", ";"), "&", ";"), "\r", ";"), "\n", ";"), ";") {
		var stages []HoldStage
		feed := false
		sink := false
		if found := holdPipeline(h, scan, rules, chain, &cwd, &stages, &feed, &sink); found != nil {
			return new(*found)
		}
		if earlierFeed && sink || earlierSink && feed {
			crossed = true
		}
		if feed {
			earlierFeed = true
		}
		if sink {
			earlierSink = true
		}
		if found2 := holdSweep(*scan, rules, stages); found2 != nil {
			return new(*found2)
		}
	}
	if crossed && holdHasLoop(rules, text) {
		return new(holdGitLink)
	}
	return nil
}

func hookHoldoutCommandHit(h *Host, command, cwd string, evalMode bool) *string {
	text := rt.Replace(rt.Replace(hookScrubCommitMessages(command), "\\\r\n", " "), "\\\n", " ")
	rules := holdRules()
	if holdNamed(text) && (evalMode || !holdSearch(rules, text)) {
		return new(hookHoldoutDir)
	}
	scan := hookHoldoutScan(h, cwd)
	flat := rt.Replace(rt.Replace(rt.Replace(rt.Replace(text, "$'", "'"), "$\"", "\""), "'", ""), "\"", "")
	forward := rt.Replace(flat, "\\", "/")
	if found := holdScanText(h, &scan, rules, forward); found != nil {
		return new(*found)
	}
	joined := rt.Replace(rt.Replace(rt.Replace(flat, "\\", ""), "^", ""), "`", "")
	if found2 := holdScanText(h, &scan, rules, joined); found2 != nil {
		return new(*found2)
	}
	if scan.BudgetExhausted {
		return new(holdLimit)
	}
	return nil
}
