package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

var rgShell []string = []string{"sh", "bash", "zsh", "dash", "ksh", "fish", "cmd"}

var rgInterpreter []string = []string{"python", "python3", "py", "node", "bun", "deno", "ruby", "perl", "php", "pwsh", "powershell"}

var rgDelete []string = []string{"rm", "unlink", "shred", "truncate", "rmdir", "del", "erase", "remove-item"}

var rgMove []string = []string{"mv", "move", "ren", "rename", "move-item"}

var rgCopyValue []string = []string{"cp", "ln", "install", "rsync", "scp", "copy", "copy-item"}

var rgPsValue []string = []string{"set-content", "add-content", "out-file", "sc", "ac", "clear-content", "clc", "new-item", "ni"}

var rgWrapper []string = []string{"sudo", "doas", "env", "command", "builtin", "exec", "nohup", "time", "timeout", "nice", "ionice", "stdbuf", "chronic"}

const rgHook string = "deepmodebot rule approval: skipping git hooks (`--no-verify`, `commit -n`, `core.hooksPath`) is blocked in a repo with owner rule approval, because those hooks run the rule gate."

const rgUnseen string = "deepmodebot rule approval: this command changes files chosen by `xargs` or `$(...)`, so the guard cannot tell whether it rewrites agent rule files. Name the files explicitly."

func rgLeafStart(path string) int {
	i, ok := rt.FindLast(path, "/")
	if !ok {
		return 0
	}
	return i + 1
}

func rgBase(word string) string {
	path := rt.AsciiLower(rt.Replace(word, "\\", "/"))
	start := rgLeafStart(path)
	var end int
	if strings.HasSuffix(path, ".exe") {
		end = len(path) - 4
	} else {
		end = len(path)
	}
	return path[start:end]
}

func rgOwnerSub(words []string, i int, owners []string) *string {
	var rest []string
	end := len(words)
	for j := i + 1; j < end; j++ {
		if !strings.HasPrefix(words[j], "-") {
			rest = append(rest, words[j])
		}
		if len(rest) == 3 {
			break
		}
	}
	for j := range len(rest) {
		if rest[j] == "rules" {
			if j+1 < len(rest) && slices.Contains(owners, rest[j+1]) {
				return new(rest[j+1])
			}
			break
		}
	}
	return nil
}

func rgOwner(words []string) *string {
	owners := []string{"init", "approve", "reject"}
	commands := []string{"status", "review", "log", "propose", "check", "guard"}
	for i := range len(words) {
		name := rgBase(words[i])
		if name == "rule_ledger.py" || name == "rule_ledger" {
			end := len(words)
			for j := i + 1; j < end; j++ {
				if slices.Contains(owners, words[j]) {
					return new(words[j])
				}
				if slices.Contains(commands, words[j]) {
					return nil
				}
			}
			return nil
		}
		if name == "deepmodebot" || name == "deepmodebot.mjs" || name == "dmb" || strings.HasPrefix(name, "deepmodebot@") {
			if found := rgOwnerSub(words, i, owners); found != nil {
				return new(*found)
			}
		}
	}
	return nil
}

func rgFlags(token, flag string, end bool) bool {
	if !strings.HasPrefix(token, "-") || len(token) < 2 {
		return false
	}
	end2 := len(token)
	for i := 1; i < end2; i++ {
		if !suppressionAlpha(token[i]) {
			return false
		}
	}
	if end {
		return strings.HasSuffix(token, flag)
	}
	return strings.Contains(token, flag)
}

func rgPlace(token string) bool {
	if token == "--in-place" || strings.HasPrefix(token, "--in-place=") {
		return true
	}
	if !strings.HasPrefix(token, "-") {
		return false
	}
	end := len(token)
	for i := 1; i < end; i++ {
		if token[i] == 105 {
			for c := range rt.Chars(token[i:len(token)]) {
				if rt.IsSpace(c) {
					return false
				}
			}
			return true
		}
		if !suppressionAlpha(token[i]) {
			break
		}
	}
	return false
}

func rgSkipSub(words []string, i int) bool {
	sub := words[i]
	reading := false
	hooks := false
	end := len(words)
	for j := i + 1; j < end; j++ {
		arg := words[j]
		if arg == "--no-verify" || sub == "commit" && rgFlags(arg, "n", false) {
			return true
		}
		if arg == "--get" || arg == "--get-all" || arg == "--get-regexp" || arg == "-l" || arg == "--list" {
			reading = true
		}
		if strings.HasPrefix(rt.AsciiLower(arg), "core.hookspath") {
			hooks = true
		}
	}
	return sub == "config" && !reading && hooks
}

func rgSkip(words []string) bool {
	if len(words) == 0 || rgBase(words[0]) != "git" {
		return false
	}
	i := 1
	for i < len(words) {
		arg := words[i]
		if arg == "-c" && i+1 < len(words) {
			if strings.HasPrefix(rt.AsciiLower(words[i+1]), "core.hookspath") {
				return true
			}
			i += 2
		} else {
			if strings.HasPrefix(arg, "-c") && strings.Contains(rt.AsciiLower(arg), "core.hookspath") {
				return true
			}
			if arg == "-C" || arg == "--git-dir" || arg == "--work-tree" || arg == "--namespace" {
				i += 2
			} else if strings.HasPrefix(arg, "-") {
				i++
			} else {
				break
			}
		}
	}
	if i >= len(words) {
		return false
	}
	return rgSkipSub(words, i)
}

func rgActive(h *Host, cwd string) bool {
	found := rulesOwningRoot(h, cwd)
	if found == nil {
		return false
	}
	return rulesEnabled(h, *found)
}

func rgPunct(c byte) bool {
	return c == 40 || c == 41 || c == 59 || c == 60 || c == 62 || c == 124 || c == 38 || c == 10
}

func rgAllPunct(token string) bool {
	for _, b := range []byte(token) {
		if !rgPunct(b) {
			return false
		}
	}
	return !(token == "")
}

func rgSeparator(text string, c byte, i *int, word *bool, cur *string, out *[]string) {
	if *word {
		*out = append(*out, *cur)
		*cur = ""
		*word = false
	}
	start := *i
	*i++
	if rgPunct(c) {
		for c != 10 && *i < len(text) && text[*i] != 10 && rgPunct(text[*i]) {
			*i++
		}
		*out = append(*out, text[start:*i])
	}
}

func rgTokens(text string) *[]string {
	var out []string
	cur := ""
	word := false
	var quote byte
	i := 0
	for i < len(text) {
		c := text[i]
		if quote == 0 && (c == 32 || c == 9 || c == 13 || rgPunct(c)) {
			rgSeparator(text, c, &i, &word, &cur, &out)
			continue
		}
		word = true
		if quote == 0 && (c == 39 || c == 34) {
			quote = c
			i++
			continue
		}
		if quote != 0 && c == quote {
			quote = 0
			i++
			continue
		}
		if c == 92 && quote != 39 {
			if i+1 >= len(text) {
				return nil
			}
			next := text[i+1]
			if quote == 0 || next == 34 || next == 92 || next == 36 || next == 96 || next == 10 {
				i++
			}
		}
		ch := rt.DecodeChar(text, i)
		cur += string(rune(ch.C))
		i += ch.Len
	}
	if quote != 0 {
		return nil
	}
	if word {
		out = append(out, cur)
	}
	return new(out)
}

func rgWrapperArg(name, flag string) bool {
	var flags []string
	switch name {
	case "sudo":
		flags = []string{"-u", "-g", "-C", "-h", "-p", "-U", "-r", "-t", "-D", "-R"}
	case "doas":
		flags = []string{"-u", "-C"}
	case "env":
		flags = []string{"-u", "-C", "-S"}
	case "timeout":
		flags = []string{"-s", "-k", "--signal", "--kill-after"}
	case "nice":
		flags = []string{"-n"}
	case "ionice":
		flags = []string{"-c", "-n", "-p"}
	default:
		flags = []string{}
	}
	return slices.Contains(flags, flag)
}

func rgAssignment(word string) bool {
	end, ok := rt.Find(word, "=")
	if !ok {
		return false
	}
	if end == 0 || !suppressionAlpha(word[0]) && word[0] != 95 {
		return false
	}
	for i := 1; i < end; i++ {
		if !suppressionWord(word[i]) {
			return false
		}
	}
	return true
}

func rgDigits(word string) bool {
	for _, c := range []byte(word) {
		if c < 48 || c > 57 {
			return false
		}
	}
	return true
}

func rgRedirects(tokens []string) ([]string, []string) {
	var words []string
	var targets []string
	i := 0
	for i < len(tokens) {
		tok := tokens[i]
		i++
		if !rgAllPunct(tok) {
			words = append(words, tok)
			continue
		}
		next, _ := rt.At(tokens, i)
		if strings.Contains(tok, ">") && !(strings.HasSuffix(tok, "&") && (next == "-" || !(next == "") && rgDigits(next))) {
			targets = append(targets, next)
		}
		if !(len(words) == 0) && rgDigits(words[len(words)-1]) {
			_, _ = rt.Pop(&words)
		}
		i++
	}
	return words, targets
}

func rgWords(tokens []string) ([]string, []string, bool) {
	words, targets := rgRedirects(tokens)
	via := false
	i := 0
	for i < len(words) {
		if rgAssignment(words[i]) {
			i++
			continue
		}
		name := rgBase(words[i])
		if name == "xargs" {
			via = true
		} else if !slices.Contains(rgWrapper, name) {
			break
		}
		i++
		for i < len(words) && strings.HasPrefix(words[i], "-") {
			takes := rgWrapperArg(name, words[i])
			i++
			if takes && i < len(words) {
				i++
			}
		}
		if name == "timeout" && i < len(words) {
			i++
		}
	}
	return slices.Clone(words[i:len(words)]), targets, via
}

func rgSubstitution(w string, i *int, out *[]string) {
	*i += 2
	start := *i
	depth := 1
	for *i < len(w) && depth > 0 {
		if w[*i] == 40 {
			depth++
		}
		if w[*i] == 41 {
			depth--
		}
		*i++
	}
	var end int
	if depth == 0 {
		end = *i - 1
	} else {
		end = *i
	}
	if end > start {
		*out = append(*out, w[start:end])
	}
}

func rgSubs(words []string) []string {
	var out []string
	for _, w := range words {
		i := 0
		for i < len(w) {
			if w[i] == 36 && i+1 < len(w) && w[i+1] == 40 {
				rgSubstitution(w, &i, &out)
			} else if w[i] == 96 {
				start := i + 1
				end, ok := rt.FindFrom(w, "`", start)
				if !ok {
					break
				}
				if end > start {
					out = append(out, w[start:end])
				}
				i = end + 1
			} else {
				i++
			}
		}
	}
	return out
}

func rgDest(args, plain []string) (string, []string) {
	for i := range len(args) {
		if args[i] == "-t" && i+1 < len(args) {
			var src []string
			for _, p := range plain {
				if p != args[i+1] {
					src = append(src, p)
				}
			}
			return args[i+1], src
		}
	}
	if len(plain) == 0 {
		return "", []string{}
	}
	return plain[len(plain)-1], slices.Clone(plain[0:(len(plain) - 1)])
}

func rgCopyTree(h *Host, stack *[]rt.Tuple2[string, string], out *[]string) bool {
	for !(len(*stack) == 0) {
		if len(*out) > 2000 {
			return false
		}
		pair, ok := rt.Pop(stack)
		source, target := pair.A, pair.B
		if !ok {
			break
		}
		v, _ := h.Fs.List(source)
		for _, entry := range v {
			dst := nativeJoin(target, entry.Name)
			if entry.Kind == sys.KindDir {
				if !rulesSkipSegment(entry.Name) {
					*stack = append(*stack, rt.Tuple2[string, string]{A: nativeJoin(source, entry.Name), B: dst})
				}
			} else {
				*out = append(*out, dst)
				if len(*out) > 2000 {
					return false
				}
			}
		}
	}
	return true
}

func rgCopy(h *Host, cmd, cwd string, args, plain []string) []string {
	dest, sources := rgDest(args, plain)
	if dest == "" && len(plain) == 0 {
		return []string{}
	}
	dir := slices.Contains(args, "-t") || strings.HasSuffix(dest, "/") || strings.HasSuffix(dest, "\\") || len(sources) > 1 || wsIsDir(h, nativeJoin(cwd, rulesExpandTilde(h, dest)))
	if !dir {
		return []string{dest}
	}
	var out []string
	for _, src := range sources {
		path := nativeJoin(cwd, rulesExpandTilde(h, src))
		clean := mdTrim(rt.Replace(src, "\\", "/"), "/")
		var name string
		if cmd == "rsync" && (strings.HasSuffix(src, "/") || strings.HasSuffix(src, "\\")) {
			name = ""
		} else {
			name = clean[rgLeafStart(clean):len(clean)]
		}
		var top string
		if name == "" {
			top = dest
		} else {
			top = nativeJoin(dest, name)
		}
		if !(name == "") {
			out = append(out, top)
		}
		meta, err := h.Fs.Lstat(path)
		if err != nil {
			continue
		}
		if meta.Kind != sys.KindDir {
			continue
		}
		stack := []rt.Tuple2[string, string]{rt.Tuple2[string, string]{A: path, B: top}}
		if !rgCopyTree(h, &stack, &out) {
			return out
		}
	}
	return out
}

func rgDownload(cmd string, args []string) []string {
	var out []string
	for i := range len(args) {
		a := args[i]
		var paired bool
		if cmd == "curl" {
			paired = a == "--output" || rgFlags(a, "o", true)
		} else {
			paired = a == "--output-document" || rgFlags(a, "O", true)
		}
		if paired && i+1 < len(args) {
			if args[i+1] != "-" {
				out = append(out, args[i+1])
			}
		} else if strings.HasPrefix(a, "--output=") || strings.HasPrefix(a, "--output-document=") {
			pos, ok := rt.Find(a, "=")
			if !ok {
				continue
			}
			value := a[pos+1 : len(a)]
			if value != "-" {
				out = append(out, value)
			}
		}
	}
	return out
}

func rgPs(args []string) []string {
	var out []string
	i := 0
	for i < len(args) {
		arg := args[i]
		low := rt.AsciiLower(arg)
		i++
		if low == "-path" || low == "-literalpath" || low == "-filepath" {
			if i < len(args) {
				out = append(out, args[i])
				i++
			}
		} else if low == "-value" || low == "-encoding" || low == "-inputobject" || low == "-itemtype" || low == "-width" {
			i++
		} else if !strings.HasPrefix(arg, "-") {
			out = append(out, arg)
		} else {
			for _, prefixValue := range []string{"-path:", "-path=", "-literalpath:", "-literalpath=", "-filepath:", "-filepath="} {
				if strings.HasPrefix(low, prefixValue) {
					out = append(out, arg[len(prefixValue):len(arg)])
					break
				}
			}
		}
	}
	return out
}

func rgFindWrites(args []string) bool {
	if slices.Contains(args, "-delete") {
		return true
	}
	for i := range len(args) {
		action := args[i]
		if action != "-exec" && action != "-execdir" && action != "-ok" && action != "-okdir" {
			continue
		}
		if i+1 >= len(args) {
			break
		}
		cmd := rgBase(args[i+1])
		if slices.Contains(rgDelete, cmd) || slices.Contains(rgMove, cmd) || slices.Contains(rgCopyValue, cmd) || slices.Contains(rgShell, cmd) || cmd == "tee" || cmd == "sd" {
			return true
		}
		if cmd == "sed" || cmd == "perl" || cmd == "ruby" {
			end := len(args)
			for j := i + 2; j < end; j++ {
				if j >= i+8 {
					break
				}
				if rgPlace(args[j]) {
					return true
				}
			}
		}
	}
	return false
}

func rgMatch(patterns []string, path string) bool {
	for _, pattern := range patterns {
		if rulesGlobMatch(pattern, path) {
			return true
		}
	}
	return len(patterns) == 0
}

func rgFindTargets(h *Host, cwd string, starts []string, names, paths []string) *string {
	for _, start := range starts {
		for _, pair := range rulesLocations(h, cwd, start, true) {
			root, rel := pair.A, pair.B
			if !rulesEnabled(h, root) {
				continue
			}
			prefixValue := rt.AsciiLower(mdTrim(rel, "/"))
			if !(prefixValue == "") {
				prefixValue += "/"
			}
			for _, item := range rulesFiles(h, root, false) {
				low := rt.AsciiLower(item)
				if !strings.HasPrefix(low, prefixValue) {
					continue
				}
				offset := rgLeafStart(low)
				if !rgMatch(names, low[offset:len(low)]) {
					continue
				}
				shown := rt.AsciiLower(rt.Replace(nativeJoin(start, item[len(prefixValue):len(item)]), "\\", "/"))
				if rgMatch(paths, shown) {
					return new(rulesScopeReason(h, root, item))
				}
			}
		}
	}
	return nil
}

func rgFind(h *Host, cwd string, args []string) *string {
	if !rgFindWrites(args) {
		return nil
	}
	var starts []string
	for _, a := range args {
		if strings.HasPrefix(a, "-") || a == "(" || a == ")" || a == "!" {
			break
		}
		starts = append(starts, a)
	}
	if len(starts) == 0 {
		starts = append(starts, ".")
	}
	var names []string
	var paths []string
	for i := range len(args) {
		if i+1 >= len(args) {
			break
		}
		a2 := args[i]
		if a2 == "-name" || a2 == "-iname" {
			names = append(names, rt.AsciiLower(args[i+1]))
		}
		if a2 == "-path" || a2 == "-ipath" || a2 == "-wholename" || a2 == "-iwholename" {
			paths = append(paths, rt.AsciiLower(args[i+1]))
		}
	}
	return rgFindTargets(h, cwd, starts, names, paths)
}

func rgInterpreterReason(h *Host, cwd, cmd string, depth int, body string) *string {
	if found := rulesCodeReason(h, cwd, body); found != nil {
		return new(*found)
	}
	if cmd == "pwsh" || cmd == "powershell" {
		if found2 := rulesShellReason(h, cwd, body, depth+1); found2 != nil {
			return new(*found2)
		}
	}
	return nil
}

func rgEvalFlag(low, arg string) bool {
	return low == "--eval" || low == "--print" || low == "-p" || low == "-command" || low == "-r" || rgFlags(arg, "c", true) || rgFlags(arg, "e", true)
}

func rgNested(h *Host, cwd, cmd string, args []string, depth int) *string {
	if cmd == "eval" {
		return rulesShellReason(h, cwd, strings.Join(args, " "), depth+1)
	}
	if !slices.Contains(rgShell, cmd) && !slices.Contains(rgInterpreter, cmd) {
		return nil
	}
	for i := range len(args) {
		if i+1 >= len(args) {
			break
		}
		arg := args[i]
		low := rt.AsciiLower(arg)
		if cmd == "cmd" {
			if low == "/c" || low == "/k" {
				return rulesShellReason(h, cwd, strings.Join(slices.Clone(args[(i+1):len(args)]), " "), depth+1)
			}
		} else if slices.Contains(rgShell, cmd) {
			if rgFlags(arg, "c", false) {
				return rulesShellReason(h, cwd, args[i+1], depth+1)
			}
		} else if rgEvalFlag(low, arg) {
			if found := rgInterpreterReason(h, cwd, cmd, depth, args[i+1]); found != nil {
				return new(*found)
			}
		}
	}
	return nil
}

func rgOutputArgs(cmd string, args []string, via bool) ([]string, []string, bool, bool) {
	var plain []string
	var outputs []string
	place := false
	unseen := via
	for _, arg := range args {
		if !strings.HasPrefix(arg, "-") {
			plain = append(plain, arg)
		}
		if cmd == "dd" && strings.HasPrefix(arg, "of=") {
			outputs = append(outputs, arg[3:len(arg)])
		}
		if (cmd == "sed" || cmd == "perl" || cmd == "ruby") && rgPlace(arg) {
			place = true
		}
		if (cmd == "awk" || cmd == "gawk") && arg == "inplace" {
			place = true
		}
		if arg == "$" || strings.Contains(arg, "$(") || strings.Contains(arg, "`") {
			unseen = true
		}
	}
	return plain, outputs, place, unseen
}

func rgCommandReason(h *Host, cwd, cmd string, args []string, plain, outputs []string, place bool, depth int) *string {
	if cmd == "git" && !(len(plain) == 0) && (plain[0] == "rm" || plain[0] == "mv") {
		return rulesFirstReason(h, cwd, slices.Clone(plain[1:len(plain)]), true)
	}
	if slices.Contains(rgPsValue, cmd) {
		return rulesFirstReason(h, cwd, rgPs(args), false)
	}
	if slices.Contains(rgDelete, cmd) {
		return rulesFirstReason(h, cwd, plain, true)
	}
	if slices.Contains(rgMove, cmd) {
		_, src := rgDest(args, plain)
		if found := rulesFirstReason(h, cwd, src, true); found != nil {
			return new(*found)
		}
	}
	if slices.Contains(rgMove, cmd) || slices.Contains(rgCopyValue, cmd) {
		return rulesFirstReason(h, cwd, rgCopy(h, cmd, cwd, args, plain), false)
	}
	if place || cmd == "tee" || cmd == "sd" {
		return rulesFirstReason(h, cwd, plain, false)
	}
	if cmd == "dd" {
		return rulesFirstReason(h, cwd, outputs, false)
	}
	if cmd == "curl" || cmd == "wget" {
		return rulesFirstReason(h, cwd, rgDownload(cmd, args), false)
	}
	if cmd == "find" {
		return rgFind(h, cwd, args)
	}
	return rgNested(h, cwd, cmd, args, depth)
}

func rgSimple(h *Host, cwd string, tokens []string, depth int) *string {
	words, targets, via := rgWords(tokens)
	if found := rgOwner(words); found != nil {
		return new(rulesOwnerReason(*found))
	}
	if rgSkip(words) && rgActive(h, cwd) {
		return new(rgHook)
	}
	if found2 := rulesFirstReason(h, cwd, targets, false); found2 != nil {
		return new(*found2)
	}
	if len(words) == 0 {
		return nil
	}
	for _, sub := range rgSubs(words) {
		if found3 := rulesShellReason(h, cwd, sub, depth+1); found3 != nil {
			return new(*found3)
		}
	}
	cmd := rgBase(words[0])
	args := slices.Clone(words[1:len(words)])
	plain, outputs, place, unseen := rgOutputArgs(cmd, args, via)
	writer := place || slices.Contains(rgDelete, cmd) || slices.Contains(rgMove, cmd) || slices.Contains(rgCopyValue, cmd) || slices.Contains(rgPsValue, cmd) || cmd == "tee" || cmd == "sd" || cmd == "dd"
	if writer && unseen && rgActive(h, cwd) {
		return new(rgUnseen)
	}
	return rgCommandReason(h, cwd, cmd, args, plain, outputs, place, depth)
}

func rgCd(tokens []string) *string {
	end := len(tokens)
	for i := 1; i < end; i++ {
		arg := tokens[i]
		low := rt.AsciiLower(arg)
		if low == "-path" || low == "-literalpath" || arg == "--" {
			if i+1 < len(tokens) {
				return new(tokens[i+1])
			}
			break
		}
		if !strings.HasPrefix(arg, "-") || arg == "-" {
			return new(arg)
		}
	}
	return nil
}

func rgChangeDirs(h *Host, simple []string, dirs *[]string, seen *rt.Set[string]) {
	found := rgCd(simple)
	if found == nil {
		return
	}
	if *found == "-" {
		return
	}
	target := rulesExpandTilde(h, *found)
	// A failed cd or a subshell can leave the original directory active.
	count := len(*dirs)
	for j := range count {
		if len(*dirs) >= 16 {
			break
		}
		next := rt.NormalizePathIn(rt.HostFlavor(), nativeJoin((*dirs)[j], target))
		if seen.Insert(wsKey(next)) {
			*dirs = append(*dirs, next)
		}
	}
}

func rgChain(h *Host, cwd string, tokens []string, depth int) *string {
	dirs := []string{cwd}
	var seen rt.Set[string]
	seen.Insert(wsKey(cwd))
	start := 0
	for i := range len(tokens) + 1 {
		if i < len(tokens) && (!rgAllPunct(tokens[i]) || strings.Contains(tokens[i], ">") || strings.Contains(tokens[i], "<")) {
			continue
		}
		simple := slices.Clone(tokens[start:i])
		start = i + 1
		if len(simple) == 0 {
			continue
		}
		cmd := rgBase(simple[0])
		if cmd == "cd" || cmd == "pushd" || cmd == "chdir" || cmd == "set-location" || cmd == "sl" {
			rgChangeDirs(h, simple, &dirs, &seen)
			continue
		}
		for _, dir := range dirs {
			if found := rgSimple(h, dir, simple, depth); found != nil {
				return new(*found)
			}
		}
	}
	return nil
}

func rgDelimQuoted(c byte, quote *byte, i *int) bool {
	if c == 92 && *quote != 39 {
		*i++
		return true
	}
	if *quote != 0 {
		if c == *quote {
			*quote = 0
		}
		return true
	}
	if c == 39 || c == 34 {
		*quote = c
		return true
	}
	return false
}

func rgDelimiter(line string, i *int, quote *byte) string {
	var delimiter strings.Builder
	for *i < len(line) {
		b := line[*i]
		if *quote == 0 && (rgPunct(b) || rt.IsSpace(rt.DecodeChar(line, *i).C)) {
			break
		}
		if *quote == 0 && (b == 39 || b == 34) {
			*quote = b
			*i++
			continue
		}
		if *quote != 0 && b == *quote {
			*quote = 0
			*i++
			continue
		}
		if b == 92 && *quote != 39 {
			*i++
			if *i >= len(line) {
				break
			}
		}
		ch := rt.DecodeChar(line, *i)
		delimiter.WriteRune(rune(ch.C))
		*i += ch.Len
	}
	return delimiter.String()
}

func rgDelims(line string) []rt.Tuple2[bool, string] {
	var out []rt.Tuple2[bool, string]
	var quote byte
	i := 0
	for i < len(line) {
		c := line[i]
		i++
		if rgDelimQuoted(c, &quote, &i) {
			continue
		}
		if c != 60 || i >= len(line) || line[i] != 60 || i >= 2 && line[i-2] == 60 {
			continue
		}
		i++
		if i < len(line) && line[i] == 60 {
			continue
		}
		tabs := i < len(line) && line[i] == 45
		if tabs {
			i++
		}
		for i < len(line) && (line[i] == 32 || line[i] == 9) {
			i++
		}
		delimiter := rgDelimiter(line, &i, &quote)
		if quote == 0 && !(delimiter == "") {
			out = append(out, rt.Tuple2[bool, string]{A: tabs, B: delimiter})
		}
	}
	return out
}

func rgBody(raw []string, i *int, tabs bool, delimiter string) string {
	var body []string
	for *i < len(raw) {
		candidate := raw[*i]
		*i++
		start := 0
		for tabs && start < len(candidate) && candidate[start] == 9 {
			start++
		}
		if candidate[start:len(candidate)] == delimiter {
			break
		}
		body = append(body, candidate)
	}
	return strings.Join(body, "\n")
}

func rgHeredocs(command string) ([]string, []rt.Tuple2[string, string]) {
	var raw []string
	for _, line := range rt.Split(command, "\n") {
		if strings.HasSuffix(line, "\r") {
			raw = append(raw, line[:len(line)-1])
		} else {
			raw = append(raw, line)
		}
	}
	var lines []string
	var bodies []rt.Tuple2[string, string]
	i := 0
	for i < len(raw) {
		var line2 strings.Builder
		line2.WriteString(raw[i])
		i++
		for i < len(raw) {
			end := len(line2.String())
			for end > 0 && line2.String()[end-1] == 92 {
				end--
			}
			if (len(line2.String())-end)%2 == 0 {
				break
			}
			text := line2.String()[:len(line2.String())-1]
			line2.Reset()
			line2.WriteString(text)
			line2.WriteString(raw[i])
			i++
		}
		lines = append(lines, line2.String())
		for _, pair := range rgDelims(line2.String()) {
			tabs, delimiter := pair.A, pair.B
			bodies = append(bodies, rt.Tuple2[string, string]{A: line2.String(), B: rgBody(raw, &i, tabs, delimiter)})
		}
	}
	return lines, bodies
}

func rgFallbackWords(line string) []string {
	var words []string
	start := 0
	i := 0
	for i < len(line) {
		ch := rt.DecodeChar(line, i)
		c := line[i]
		if rgPunct(c) || c == 39 || c == 34 || c == 96 || rt.IsSpace(ch.C) {
			if i > start {
				words = append(words, line[start:i])
			}
			start = i + ch.Len
		}
		i += ch.Len
	}
	if start < len(line) {
		words = append(words, line[start:len(line)])
	}
	return words
}

func rgFallback(h *Host, cwd, line string) *string {
	writers := []string{"rm", "mv", "cp", "tee", "sed", "perl", "truncate", "ln", "install", "rsync", "dd", "unlink", "shred", "del", "erase", "move", "copy", "set-content", "out-file", "add-content", "remove-item", "move-item", "copy-item", "sc", "ac", "cmd"}
	write := strings.Contains(line, ">")
	words := rgFallbackWords(line)
	if !write {
		low := rt.AsciiLower(line)
		for _, name := range writers {
			pos := 0
			for pos < len(low) {
				hit, ok := rt.FindFrom(low, name, pos)
				if !ok {
					break
				}
				pos = hit + len(name)
				if (hit == 0 || !suppressionWord(low[hit-1])) && (pos == len(low) || !suppressionWord(low[pos])) {
					write = true
					break
				}
			}
			if write {
				break
			}
		}
	}
	if write {
		return rulesFirstReason(h, cwd, words, false)
	}
	return nil
}

func rgBodyReason(h *Host, cwd string, bodies []rt.Tuple2[string, string], depth int) *string {
	for _, pair := range bodies {
		owner, body := pair.A, pair.B
		shell := false
		interpreter := false
		found := rgTokens(owner)
		if found == nil {
			found = new([]string{})
		}
		for _, token := range *found {
			name := rgBase(token)
			if slices.Contains(rgShell, name) {
				shell = true
			}
			if slices.Contains(rgInterpreter, name) {
				interpreter = true
			}
		}
		if shell {
			if found2 := rulesShellReason(h, cwd, body, depth+1); found2 != nil {
				return new(*found2)
			}
		} else if interpreter {
			if found2 := rulesCodeReason(h, cwd, body); found2 != nil {
				return new(*found2)
			}
		}
	}
	return nil
}

func rulesShellReason(h *Host, cwd, command string, depth int) *string {
	if depth > 4 {
		return nil
	}
	lines, bodies := rgHeredocs(command)
	if found := rgTokens(strings.Join(lines, "\n")); found != nil {
		if found2 := rgChain(h, cwd, *found, depth); found2 != nil {
			return new(*found2)
		}
	} else {
		for _, line := range lines {
			var result *string
			if found2 := rgTokens(line); found2 != nil {
				result = rgChain(h, cwd, *found2, depth)
			} else {
				result = rgFallback(h, cwd, line)
			}
			if result != nil {
				return result
			}
		}
	}
	return rgBodyReason(h, cwd, bodies, depth)
}
