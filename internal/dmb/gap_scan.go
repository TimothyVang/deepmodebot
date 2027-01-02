package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type GapFinding struct {
	Severity string `json:"severity"`
	Rule     string `json:"rule,required"`
	File     string `json:"file,required"`
	Line     int    `json:"line,required"`
	Message  string `json:"message,required"`
	Fix      string `json:"fix,required"`
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *GapFinding) SetDefaults() {
	v.Severity = "P1"
}

var gapScanExts []string = []string{"md", "py", "mjs", "cjs", "js", "ts", "tsx", "jsx", "sh", "rs", "go", "blood", "json", "yml", "yaml", "toml"}

var gapWebExts []string = []string{"ts", "tsx", "js", "jsx", "mjs", "cjs"}

func gapHasCodeFiles(h *Host, root string) bool {
	return !(len(gateWalkFiles(h, root, gapCodeExts())) == 0)
}

func gapIsTest(rel string) bool {
	low := rt.AsciiLower(rel)
	for _, segment := range []string{"tests/", "test/", "spec/", "__tests__/", "evals/", "corpus/", "fixtures/"} {
		if strings.HasPrefix(low, segment) || strings.Contains(low, "/"+segment) {
			return true
		}
	}
	name := structureLeaf(low)
	return strings.HasPrefix(name, "test_") || strings.Contains(name, "_test.") || strings.Contains(name, ".test.") || strings.Contains(name, ".spec.")
}

type GapFile struct {
	Rel    string
	Name   string
	Ext    string
	IsTest bool
	Text   *string
}

type GapScript struct {
	Path  string
	Flags rt.Set[string]
}

type GapIndex struct {
	Live       rt.Set[string]
	Scripts    rt.Map[string, GapScript]
	Duplicates rt.Set[string]
	Gates      rt.Set[string]
	Net        rt.Set[string]
	GoGate     bool
	GoNet      bool
}

func gapLoadFile(h *Host, root, rel string, plugins bool) *GapFile {
	path := nativeJoin(root, rel)
	meta, err := h.Fs.Lstat(path)
	if err != nil {
		return nil
	}
	if meta.Kind != sys.KindFile || meta.Len > 512000 {
		return nil
	}
	name := structureLeaf(rel)
	v, _ := rt.Extension(name)
	ext := rt.AsciiLower(v)
	file := GapFile{Rel: rel, Name: name, Ext: ext, IsTest: gapIsTest(rel)}
	if slices.Contains(gapScanExts, ext) && (plugins || !(ext == "json" || ext == "yml" || ext == "yaml" || ext == "toml")) {
		text := rt.Try(h.Fs.ReadText(path)).Option()
		file.Text = text
	}
	return new(file)
}

func gapLetter(c byte) bool {
	return c >= 97 && c <= 122
}

func gapKey(c byte) bool {
	return gapLetter(c) || c >= 48 && c <= 57 || c == 45
}

// gapGoCommands lists the names that the dispatcher in text handles.
func gapGoCommands(text string) rt.Set[string] {
	var names rt.Set[string]
	name := compileRule("^\"([a-z][a-z0-9-]*)\"$")
	guard := compileRule(`\bcommand\s*==\s*"([a-z][a-z0-9-]*)"`)
	for _, line := range rt.Lines(text) {
		trimmed := rt.Trim(line)
		if strings.HasPrefix(trimmed, "if !standalone") {
			pos := 0
			for {
				found := findRule(guard, trimmed, pos)
				if found == nil {
					break
				}
				names.Insert(found.Groups[1])
				pos = found.End
			}
		}
		cases, ok := strings.CutPrefix(trimmed, "case ")
		if !ok {
			continue
		}
		cases, _, _ = strings.Cut(cases, ":")
		for _, token := range rt.Split(cases, ",") {
			if found := findRule(name, rt.Trim(token), 0); found != nil {
				names.Insert(found.Groups[1])
			}
		}
	}
	return names
}

const (
	gapGateSource = "internal/dmb/gate_cli.go"
	gapNetSource  = "internal/dmb/net.go"
)

func gapDiscover(h *Host, root string, index *GapIndex) {
	if text, err := h.Fs.ReadText(nativeJoin(root, gapGateSource)); err == nil {
		index.GoGate = true
		index.Gates = gapGoCommands(text)
	}
	if text, err := h.Fs.ReadText(nativeJoin(root, gapNetSource)); err == nil {
		index.GoNet = true
		index.Net = gapGoCommands(text)
	}
	gate := compileRule(`^"([a-z0-9-]+)"\s*=>`)
	net := compileRule("^case \"([a-z0-9-]+)\":")
	js := compileRule("^([a-z0-9-]+)\\s*:")
	if !index.GoGate {
		v, _ := h.Fs.ReadText(nativeJoin(root, "native/dmb-gate/src/main.rs"))
		for _, line := range rt.Lines(v) {
			if found := findRule(gate, rt.Trim(line), 0); found != nil {
				index.Gates.Insert(found.Groups[1])
			}
		}
	}
	if !index.GoNet {
		v2, _ := h.Fs.ReadText(nativeJoin(root, "native/dmb-net/main.go"))
		for _, line := range rt.Lines(v2) {
			if found := findRule(net, rt.Trim(line), 0); found != nil {
				index.Net.Insert(found.Groups[1])
			}
		}
	}
	if index.GoGate {
		return
	}
	launcher, err := h.Fs.ReadText(nativeJoin(root, "bin/deepmodebot.mjs"))
	if err != nil {
		return
	}
	marker := "const map = {"
	v3, ok := rt.Find(launcher, marker)
	if !ok {
		return
	}
	start := v3 + len(marker)
	end, ok2 := rt.FindFrom(launcher, "};", start)
	if !ok2 {
		return
	}
	for _, line := range rt.Lines(launcher[start:end]) {
		if found := findRule(js, rt.Trim(line), 0); found != nil {
			index.Gates.Insert(found.Groups[1])
		}
	}
}

func gapValidFlag(text string, start, end int) bool {
	for j := start; j < end; j++ {
		b := text[j]
		if !rt.IsASCIIAlnum(b) && b != 45 {
			return false
		}
	}
	return true
}

func gapArgumentFlags(text string, start, pos int, flags *rt.Set[string]) {
	i := start
	for i < pos {
		quote := text[i]
		i++
		if quote != 34 && quote != 39 {
			continue
		}
		end := i
		for end < pos && text[end] != quote {
			var v int
			if text[end] == 92 {
				v = 2
			} else {
				v = 1
			}
			end += v
		}
		if end >= pos {
			continue
		}
		if end-i > 2 && text[i] == 45 && text[i+1] == 45 && gapValidFlag(text, i+2, end) {
			flags.Insert(text[i:end])
		}
		i = end + 1
	}
}

func gapArgparse(text string) rt.Set[string] {
	var flags rt.Set[string]
	marker := ".add_argument("
	if strings.Contains(text, "parse_known_args") || strings.Contains(text, "REMAINDER") || strings.Contains(text, "parse_intermixed_args") {
		return flags
	}
	pos := 0
	for {
		v, ok := rt.FindFrom(text, marker, pos)
		if !ok {
			break
		}
		start := v + len(marker)
		pos = start
		depth := 1
		for pos < len(text) {
			c := text[pos]
			if c == 40 {
				depth++
			} else if c == 41 {
				depth--
				if depth == 0 {
					break
				}
			}
			pos++
		}
		gapArgumentFlags(text, start, pos, &flags)
	}
	if !(flags.Len() == 0) {
		flags.Insert("--help")
	}
	return flags
}

func gapScriptName(line string, dot, pos int) *string {
	start := dot
	for start > 0 && rewardWord(line[start-1]) && !(line[start-1] >= 65 && line[start-1] <= 90) {
		start--
	}
	if start == dot {
		return nil
	}
	if start > 0 {
		c := line[start-1]
		if c != 32 && c != 9 && c != 34 && c != 39 && c != 96 && c != 47 && c != 92 {
			return nil
		}
	}
	return new(line[start:pos])
}

func gapScriptFlags(file string, number int, line string, pos, end int, script GapScript, out *[]GapFinding) {
	j := pos + 1
	for j+2 < end {
		if line[j] != 45 || line[j+1] != 45 || !rewardAsciiSpace(line[j-1]) || !gapLetter(line[j+2]) {
			j++
			continue
		}
		a := j
		j += 2
		for j < end && gapKey(line[j]) {
			j++
		}
		if j < end {
			c := line[j]
			if !rewardAsciiSpace(c) && c != 61 && c != 34 && c != 39 {
				continue
			}
		}
		flag := line[a:j]
		if script.Flags.Has(flag) {
			continue
		}
		*out = append(*out, GapFinding{
			File:     file,
			Line:     number,
			Rule:     "doc-script-flag-drift",
			Message:  "Doc passes `" + flag + "` to `" + script.Path + "`, which does not define that flag.",
			Fix:      "Update `" + file + "` or add `" + flag + "` to `" + script.Path + "`'s argparse definition.",
			Severity: "P1",
		})
	}
}

func gapScanFlags(file string, number int, line string, index GapIndex, out *[]GapFinding) {
	pos := 0
	for {
		dot, ok := rt.FindFrom(line, ".py", pos)
		if !ok {
			break
		}
		pos = dot + 3
		if pos < len(line) && rewardWord(line[pos]) {
			continue
		}
		found := gapScriptName(line, dot, pos)
		if found == nil {
			continue
		}
		name := *found
		if index.Duplicates.Has(name) {
			continue
		}
		found2 := index.Scripts.Lookup(name)
		if found2 == nil {
			continue
		}
		script := *found2
		end := pos
		for end < len(line) {
			c := line[end]
			if c == 96 || c == 124 || c == 59 || c == 41 || c == 38 && end+1 < len(line) && line[end+1] == 38 {
				break
			}
			end++
		}
		if strings.Contains(line[pos:end], "--<") || strings.Contains(line[pos:end], "--{") {
			continue
		}
		gapScriptFlags(file, number, line, pos, end, script, out)
	}
}

func gapCLIParts(file string, number int, names string, net bool, index GapIndex, out *[]GapFinding) {
	for _, part := range rt.Split(names, "|") {
		if part == "" || part == "help" || net && index.Net.Has(part) || !net && index.Gates.Has(part) {
			continue
		}
		var tool string
		if net {
			tool = "dmb-net"
		} else {
			tool = "dmb-gate"
		}
		var fix string
		if net && index.GoNet {
			fix = "Update the documented dmb-net subcommand or add it to " + gapNetSource + "."
		} else if !net && index.GoGate {
			fix = "Update the documented gate subcommand or add it to " + gapGateSource + "."
		} else if net {
			fix = "Update the documented dmb-net subcommand or add it to native/dmb-net/main.go."
		} else {
			fix = "Update the documented gate subcommand or wire it into dmb-gate and bin/deepmodebot.mjs."
		}
		*out = append(*out, GapFinding{
			File:     file,
			Line:     number,
			Rule:     "doc-cli-subcommand-drift",
			Message:  "Doc references unknown " + tool + " subcommand `" + part + "`.",
			Fix:      fix,
			Severity: "P1",
		})
	}
}

func gapCLIPrefix(file string, number int, line, prefixValue string, net bool, index GapIndex, out *[]GapFinding) {
	pos := 0
	for {
		at, ok := rt.FindFrom(line, prefixValue, pos)
		if !ok {
			break
		}
		pos = at + len(prefixValue)
		if at > 0 {
			prev := line[at-1]
			if prev == 47 || prev == 46 || prev == 45 || rewardWord(prev) {
				continue
			}
		}
		rest := rt.Trim(line[pos:len(line)])
		if rest == "" || !gapLetter(rest[0]) {
			continue
		}
		end := 0
		for end < len(rest) && (gapKey(rest[end]) || rest[end] == 124) {
			end++
		}
		gapCLIParts(file, number, rest[:end], net, index, out)
	}
}

func gapScanCLILine(file string, number int, line string, index GapIndex, out *[]GapFinding) {
	for _, prefixValue := range []string{"dmb-gate ", "deepmodebot gate ", "dmb-net ", "dmb gate ", "dmb net "} {
		if prefixValue == "dmb gate " && !index.GoGate || prefixValue == "dmb net " && !index.GoNet {
			continue
		}
		net := prefixValue == "dmb-net " || prefixValue == "dmb net "
		if net && index.Net.Len() == 0 || !net && index.Gates.Len() == 0 {
			continue
		}
		gapCLIPrefix(file, number, line, prefixValue, net, index, out)
	}
}

func gapReplaces(file string, number int, line string, index GapIndex, out *[]GapFinding) {
	var start int
	v, v2 := rt.Find(line, "//")
	if result := rt.TryOK(v, v2, rt.NotFound{}); result.Err == nil {
		start = result.Value + 2
	} else {
		v3, ok := rt.Find(line, "#")
		if !ok {
			return
		}
		start = v3 + 1
	}
	comment := line[start:len(line)]
	at, ok2 := rt.Find(rt.AsciiLower(comment), "replaces ")
	if !ok2 {
		return
	}
	if at > 0 && rt.IsASCIIAlnum(comment[at-1]) {
		return
	}
	tail := rt.Trim(comment[at+9 : len(comment)])
	end := 0
	for end < len(tail) {
		b := tail[end]
		if !rewardWord(b) && b != 46 && b != 47 && b != 45 {
			break
		}
		end++
	}
	for end > 0 && tail[end-1] == 46 {
		end--
	}
	from := 0
	for from+2 <= end && tail[from] == 46 && tail[from+1] == 47 {
		from += 2
	}
	item := tail[from:end]
	var valid bool
	found := false
	for _, ext := range []string{"py", "rs", "go", "ts", "js", "mjs", "sh"} {
		if strings.HasSuffix(item, "."+ext) {
			valid = true
			found = true
			break
		}
	}
	if !found {
		valid = false
	}
	if !valid || !index.Live.Has(item) {
		return
	}
	*out = append(*out, GapFinding{
		File:     file,
		Line:     number,
		Rule:     "stale-replaces-claim",
		Message:  "Comment claims to replace `" + item + "`, which is still an active file in the repo.",
		Fix:      "Migrate callers and delete `" + item + "`, or clarify how this module complements `" + item + "`.",
		Severity: "P1",
	})
}

func gapAfterQuote(line string, start int, keep bool, out *[]byte) int {
	quote := line[start]
	i := start + 1
	for i < len(line) {
		b := line[i]
		i++
		if b == quote {
			*out = append(*out, b)
			break
		}
		var v byte
		if keep {
			v = b
		} else {
			v = 32
		}
		*out = append(*out, v)
		if b == 92 && i < len(line) {
			var v2 byte
			if keep {
				v2 = line[i]
			} else {
				v2 = 32
			}
			*out = append(*out, v2)
			i++
		}
	}
	return i
}

func gapScrub(line string, python, keepStrings bool) string {
	out := []byte(nil)
	i := 0
	for i < len(line) {
		b := line[i]
		i++
		if python && b == 35 {
			break
		}
		if !python && b == 47 && i < len(line) {
			if line[i] == 47 {
				break
			}
			if line[i] == 42 {
				v, ok := rt.FindFrom(line, "*/", i+1)
				if !ok {
					break
				}
				stop := v + 2
				gapBlankRange(&out, i, stop)
				i = stop
				continue
			}
		}
		out = append(out, b)
		if b == 39 || b == 34 || !python && b == 96 {
			i = gapAfterQuote(line, i-1, keepStrings, &out)
		}
	}
	return rt.Lossy(out)
}

func gapBlankRange(out *[]byte, i, stop int) {
	for i2 := i - 1; i2 < stop; i2++ {
		*out = append(*out, 32)
	}
}

func gapJsCatch(text string) bool {
	pos, ok := rt.Find(text, ".catch")
	if !ok {
		return false
	}
	for _, word := range []string{"finished", "unlink", "rm", "rmdir", "close", "abort", "cancel", "dispose"} {
		i := 0
		for {
			found, ok2 := rt.FindFrom(text, word, i)
			if !ok2 {
				break
			}
			i = found + len(word)
			if i > pos {
				break
			}
			if (found == 0 || !rewardWord(text[found-1])) && (i == pos || !rewardWord(text[i])) {
				return false
			}
		}
	}
	rest := rt.Trim(text[pos+6 : len(text)])
	if !strings.HasPrefix(rest, "(") {
		return false
	}
	brace, ok2 := rt.Find(rest, "{")
	if !ok2 {
		return false
	}
	between := rt.Trim(rest[1:brace])
	if !strings.Contains(between, "=>") && !strings.HasPrefix(between, "function") {
		return false
	}
	after := rt.Trim(rest[brace+1 : len(rest)])
	return strings.HasPrefix(after, "}") && strings.HasPrefix(rt.Trim(after[1:len(after)]), ")")
}

func gapJsThrow(line string) bool {
	low := rt.AsciiLower(gapScrub(line, false, true))
	marker := "throw new error"
	v, ok := rt.Find(low, marker)
	if !ok {
		return false
	}
	start := v + len(marker)
	after := rt.Trim(low[start:len(low)])
	if !strings.HasPrefix(after, "(") {
		return false
	}
	inner := rt.Trim(after[1:len(after)])
	if inner == "" || inner[0] != 34 && inner[0] != 39 {
		return false
	}
	msg := inner[1:len(inner)]
	return strings.HasPrefix(msg, "not implemented") || strings.HasPrefix(msg, "todo") || strings.HasPrefix(msg, "unimplemented")
}

type GapPyLine struct {
	Number int
	Indent int
	Text   string
}

func gapPyIndent(line string) int {
	width := 0
	for c := range rt.Chars(line) {
		if c == 32 {
			width++
		} else if c == 9 {
			width += 4
		} else {
			break
		}
	}
	return width
}

func gapPyAbc(header string) bool {
	v, ok := rt.Find(header, "(")
	if !ok {
		return false
	}
	start := v + 1
	end, ok2 := rt.FindLast(header, ")")
	if !ok2 {
		return false
	}
	if end <= start {
		return false
	}
	for _, part := range rt.Split(header[start:end], ",") {
		v2, _ := rt.At(rt.Split(part, "["), 0)
		components := rt.Split(rt.Trim(v2), ".")
		v3, _ := rt.Pop(&components)
		base := rt.Trim(v3)
		if base == "ABC" || base == "Protocol" {
			return true
		}
	}
	return false
}

func gapPySignature(lines []GapPyLine, at int) *rt.Tuple2[int, string] {
	var depth int64
	paren := false
	var quote byte
	end := len(lines)
	for i := at; i < end; i++ {
		text := lines[i].Text
		j := 0
		for j < len(text) {
			c := text[j]
			j++
			if quote != 0 {
				if c == 92 {
					j++
				} else if c == quote {
					quote = 0
				}
			} else if c == 34 || c == 39 {
				quote = c
			} else if c == 40 || c == 91 || c == 123 {
				if c == 40 {
					paren = true
				}
				depth++
			} else if c == 41 || c == 93 || c == 125 {
				depth--
			} else if c == 58 && paren && depth <= 0 {
				return new(rt.Tuple2[int, string]{A: i, B: rt.Trim(text[j:len(text)])})
			}
		}
	}
	return nil
}

func gapPyDoc(part string) bool {
	return len(part) >= 2 && (part[0] == 34 || part[0] == 39) && part[0] == part[len(part)-1]
}

func gapPyInline(text string, number, indent int) []GapPyLine {
	var parts []GapPyLine
	start := 0
	var quote byte
	first := true
	i := 0
	for i <= len(text) {
		var c byte
		if i == len(text) {
			c = 59
		} else {
			c = text[i]
		}
		if i < len(text) && quote != 0 {
			if c == 92 && i+1 < len(text) {
				i++
			} else if c == quote {
				quote = 0
			}
		} else if c == 34 || c == 39 {
			quote = c
		} else if c == 59 {
			part := rt.Trim(text[start:i])
			start = i + 1
			if !(part == "") {
				doc := first && gapPyDoc(part)
				if !doc {
					parts = append(parts, GapPyLine{Number: number, Indent: indent, Text: part})
				}
				first = false
			}
		}
		i++
	}
	return parts
}

func gapPyBody(raw []string, lines []GapPyLine, at, indent int, tail string, skipDoc bool) []GapPyLine {
	if !(tail == "") {
		return gapPyInline(tail, at+1, indent+4)
	}
	var body []GapPyLine
	i := at + 1
	for i < len(lines) {
		row := lines[i]
		i++
		if row.Text == "" {
			continue
		}
		if row.Indent <= indent {
			break
		}
		if skipDoc && len(body) == 0 && (strings.HasPrefix(row.Text, `"""`) || strings.HasPrefix(row.Text, "'''")) {
			delim := row.Text[:3]
			if !strings.Contains(row.Text[3:len(row.Text)], delim) {
				for i < len(raw) && !strings.Contains(raw[i], delim) {
					i++
				}
				i++
			}
			continue
		}
		body = append(body, row)
	}
	return body
}

func gapBroad(clause string) bool {
	if clause == "except:" {
		return true
	}
	if !(strings.HasPrefix(clause, "except ") || strings.HasPrefix(clause, "except(")) || !strings.HasSuffix(clause, ":") {
		return false
	}
	body := rt.Trim(clause[6 : len(clause)-1])
	if body == "" {
		return true
	}
	v, v2 := rt.FindLast(body, " as ")
	if result := rt.TryOK(v, v2, rt.NotFound{}); result.Err == nil {
		name := rt.Trim(body[result.Value+4 : len(body)])
		var valid bool
		found := false
		for j := range len(name) {
			if !rewardWord(name[j]) {
				valid = false
				found = true
				break
			}
		}
		if !found {
			valid = true
		}
		if !(name == "") && valid {
			body = rt.Trim(body[:result.Value])
		}
	}
	if strings.HasPrefix(body, "(") && strings.HasSuffix(body, ")") {
		body = body[1 : len(body)-1]
	}
	for _, item := range rt.Split(body, ",") {
		if rt.Trim(item) == "Exception" || rt.Trim(item) == "BaseException" {
			return true
		}
	}
	return false
}

func gapWrapped(body []GapPyLine) *int {
	if len(body) == 0 || body[0].Text != "try:" {
		return nil
	}
	base := body[0].Indent
	var first *int
	i := 1
	for i < len(body) && body[i].Indent != base {
		i++
	}
	for i < len(body) {
		if !gapBroad(body[i].Text) {
			return nil
		}
		if first == nil {
			first = new(body[i].Number)
		}
		i++
		if i >= len(body) || body[i].Indent <= base || !(body[i].Text == "pass" || body[i].Text == "...") {
			return nil
		}
		i++
		if i < len(body) && body[i].Indent != base {
			return nil
		}
	}
	return first
}

func gapPyFunction(file string, number int, name string, abstracted bool, body []GapPyLine, out *[]GapFinding) {
	exempt := strings.HasPrefix(name, "__") && strings.HasSuffix(name, "__") || name == "log_message" || name == "noop" || name == "_noop"
	if !abstracted && !exempt && len(body) == 1 {
		stmt := body[0].Text
		if stmt == "pass" || stmt == "..." {
			*out = append(*out, GapFinding{
				File:     file,
				Line:     number,
				Rule:     "hollow-stub-body",
				Message:  "Function `" + name + "` has a hollow no-op body (`pass`/`...`).",
				Fix:      "Implement real behavior, mark `@abstractmethod` on a Protocol/ABC, or delete dead scaffolding.",
				Severity: "P1",
			})
		} else if stmt == "raise NotImplementedError" || strings.HasPrefix(stmt, "raise NotImplementedError(") {
			*out = append(*out, GapFinding{
				File:     file,
				Line:     number,
				Rule:     "hollow-stub-body",
				Message:  "Function `" + name + "` raises `NotImplementedError` outside an ABC/Protocol.",
				Fix:      "Implement the function or move the interface contract onto an explicit `ABC`/`Protocol`.",
				Severity: "P1",
			})
		}
	}
	if found := gapWrapped(body); found != nil {
		*out = append(*out, GapFinding{
			File:     file,
			Line:     *found,
			Rule:     "swallowed-exception",
			Message:  "Function `" + name + "` wraps its entire body in broad `except Exception: pass`.",
			Fix:      "Catch narrow expected errors or surface/return structured failure state.",
			Severity: "P1",
		})
	}
}

func gapPyExcept(file string, raw []string, lines []GapPyLine, i int, row GapPyLine, out *[]GapFinding) {
	handler := gapPyBody(raw, lines, i, row.Indent, rt.Trim(row.Text[7:len(row.Text)]), false)
	if len(handler) == 1 && (handler[0].Text == "pass" || handler[0].Text == "...") {
		*out = append(*out, GapFinding{
			File:     file,
			Line:     i + 1,
			Rule:     "swallowed-exception",
			Message:  "Bare `except: pass` silently swallows all errors including KeyboardInterrupt/SystemExit.",
			Fix:      "Catch a narrow exception type and handle, log, or re-raise it.",
			Severity: "P1",
		})
	}
}

func gapPyDefinition(file string, raw []string, lines []GapPyLine, i int, abstracted bool, out *[]GapFinding) {
	row := lines[i]
	text := row.Text
	var start int
	if strings.HasPrefix(text, "def ") {
		start = 4
	} else {
		start = 10
	}
	end := start
	for end < len(text) && rewardWord(text[end]) {
		end++
	}
	found := gapPySignature(lines, i)
	if found == nil {
		return
	}
	body := gapPyBody(raw, lines, found.A, row.Indent, found.B, true)
	gapPyFunction(file, i+1, text[start:end], abstracted, body, out)
}

func gapPython(file string, raw []string, out *[]GapFinding) {
	var lines []GapPyLine
	for i := range len(raw) {
		lines = append(lines, GapPyLine{Number: i + 1, Indent: gapPyIndent(raw[i]), Text: rt.Trim(gapScrub(raw[i], true, true))})
	}
	var scopes []rt.Tuple2[int, bool]
	pending := false
	for i := range len(lines) {
		row := lines[i]
		text := row.Text
		if text == "" {
			continue
		}
		gapCloseScopes(&scopes, row)
		if strings.HasPrefix(text, "@") {
			if strings.Contains(text, "abstract") || strings.HasSuffix(text, "overload") {
				pending = true
			}
			continue
		}
		decorated := pending
		pending = false
		if strings.HasPrefix(text, "class ") {
			scopes = append(scopes, rt.Tuple2[int, bool]{A: row.Indent, B: gapPyAbc(text)})
			continue
		}
		if strings.HasPrefix(text, "except:") {
			gapPyExcept(file, raw, lines, i, row, out)
		}
		if !strings.HasPrefix(text, "def ") && !strings.HasPrefix(text, "async def ") {
			continue
		}
		abstracted := decorated || !(len(scopes) == 0) && scopes[len(scopes)-1].B
		scopes = append(scopes, rt.Tuple2[int, bool]{A: row.Indent, B: false})
		gapPyDefinition(file, raw, lines, i, abstracted, out)
	}
}

func gapCloseScopes(scopes *[]rt.Tuple2[int, bool], row GapPyLine) {
	for !(len(*scopes) == 0) && (*scopes)[len(*scopes)-1].A >= row.Indent {
		_, ok := rt.Pop(scopes)
		if !ok {
			break
		}
	}
}

func gapScanDocs(file GapFile, rel, text string, index GapIndex, out *[]GapFinding) {
	if strings.HasPrefix(rel, "docs/evidence/") || strings.HasPrefix(rel, "docs/research/") || strings.HasPrefix(rel, "evals/") || strings.HasPrefix(rel, "trending/") || strings.HasPrefix(rt.AsciiUpper(file.Name), "CHANGELOG") {
		return
	}
	number := 0
	for _, line := range rt.Lines(text) {
		number++
		gapScanFlags(rel, number, line, index, out)
		gapScanCLILine(rel, number, line, index, out)
	}
}

func gapScanJs(rel string, i int, line string, out *[]GapFinding) {
	code := gapScrub(line, false, false)
	if gapJsCatch(code) {
		*out = append(*out, GapFinding{
			File:     rel,
			Line:     i + 1,
			Rule:     "swallowed-exception",
			Message:  "Empty `.catch(() => {})` silently drops rejected Promises.",
			Fix:      "Log, propagate, or surface structured error state instead of swallowing rejections.",
			Severity: "P1",
		})
	}
	if strings.Contains(code, "throw new Error") && gapJsThrow(line) {
		*out = append(*out, GapFinding{
			File:     rel,
			Line:     i + 1,
			Rule:     "hollow-stub-body",
			Message:  "Production JS/TS code throws a `not implemented` / `TODO` placeholder error.",
			Fix:      "Implement the real handler or remove the dead entrypoint.",
			Severity: "P1",
		})
	}
}

func gapScanOne(file GapFile, index GapIndex) []GapFinding {
	var out []GapFinding
	if file.Text == nil {
		return out
	}
	rel := file.Rel
	ext := file.Ext
	if ext == "md" {
		gapScanDocs(file, rel, *file.Text, index, &out)
		return out
	}
	js := slices.Contains(gapWebExts, ext)
	if file.IsTest || !(ext == "py" || ext == "rs" || ext == "go" || js) {
		return out
	}
	lines := rt.Lines(*file.Text)
	rustProd := ext == "rs"
	for i := range len(lines) {
		line := lines[i]
		gapReplaces(rel, i+1, line, index, &out)
		if rustProd {
			if strings.HasPrefix(rt.Trim(line), "#[cfg(test)]") {
				rustProd = false
				continue
			}
			code := gapScrub(line, false, false)
			if strings.Contains(code, "todo!(") || strings.Contains(code, "unimplemented!(") {
				out = append(out, GapFinding{
					File:     rel,
					Line:     i + 1,
					Rule:     "hollow-stub-body",
					Message:  "Production Rust code leaves `todo!()` / `unimplemented!()` stub.",
					Fix:      "Implement the code path before shipping.",
					Severity: "P1",
				})
			}
		} else if js && !strings.HasPrefix(rel, "docs/assets/") {
			gapScanJs(rel, i, line, &out)
		}
	}
	if ext == "py" {
		gapPython(rel, lines, &out)
	}
	return out
}

func gapAddFile(file GapFile, index *GapIndex, assets *[]string) {
	if file.IsTest {
		return
	}
	// Suffixes let a replacement claim name a file relative to any parent.
	index.Live.Insert(file.Rel)
	for i := range len(file.Rel) {
		if file.Rel[i] == 47 {
			index.Live.Insert(file.Rel[i+1 : len(file.Rel)])
		}
	}
	if file.Ext != "py" {
		return
	}
	if file.Text == nil {
		return
	}
	parts := rt.Split(file.Rel, "/")
	if len(parts) >= 6 && parts[0] == "plugins" && parts[2] == "skills" && file.Name != "__init__.py" && (len(parts) == 6 && parts[4] == "scripts" || len(parts) == 7 && parts[4] == "assets") {
		*assets = append(*assets, file.Rel)
	}
	flags := gapArgparse(*file.Text)
	if flags.Len() == 0 {
		return
	}
	if index.Scripts.Has(file.Name) {
		index.Duplicates.Insert(file.Name)
		return
	}
	index.Scripts.Insert(file.Name, GapScript{Path: file.Rel, Flags: flags})
}

func gapReferenced(path string, files []GapFile) bool {
	name := structureLeaf(path)
	stem := name[:len(name)-3]
	dir := path[:len(path)-len(name)]
	for _, file := range files {
		if file.Rel == path {
			continue
		}
		local := strings.HasPrefix(file.Rel, dir)
		if local && file.IsTest {
			continue
		}
		if file.Text != nil && (strings.Contains(*file.Text, name) || local && strings.Contains(*file.Text, stem)) {
			return true
		}
	}
	return false
}

func gapFindingOrder(a, b GapFinding) int {
	if a.Severity < b.Severity {
		return -1
	}
	if a.Severity > b.Severity {
		return 1
	}
	if a.File < b.File {
		return -1
	}
	if a.File > b.File {
		return 1
	}
	if a.Line < b.Line {
		return -1
	}
	if a.Line > b.Line {
		return 1
	}
	if a.Rule < b.Rule {
		return -1
	}
	if a.Rule > b.Rule {
		return 1
	}
	return 0
}

func gapScan(h *Host, root string) (int, []GapFinding) {
	var plugins bool
	if result := rt.Try(h.Fs.Stat(nativeJoin(root, "plugins"))); result.Err == nil {
		plugins = result.Value.Kind == sys.KindDir
	} else {
		plugins = false
	}
	paths := gateWalkFiles(h, root, []string{})
	loaded := rt.ParMap(h.Tasks, paths, func(path string) *GapFile { return gapLoadFile(h, root, path, plugins) })
	var files []GapFile
	var assets []string
	index := GapIndex{}
	gapDiscover(h, root, &index)
	for _, item := range loaded {
		if item == nil {
			continue
		}
		gapAddFile(*item, &index, &assets)
		if item.Text != nil {
			files = append(files, *item)
		}
	}
	var findings []GapFinding
	groups := rt.ParMap(h.Tasks, files, func(file GapFile) []GapFinding { return gapScanOne(file, index) })
	for _, group := range groups {
		for _, finding := range group {
			findings = append(findings, finding)
		}
	}
	for _, asset := range assets {
		if gapReferenced(asset, files) {
			continue
		}
		findings = append(findings, GapFinding{
			Severity: "P2",
			File:     asset,
			Line:     1,
			Rule:     "unwired-script-asset",
			Message:  "Skill script `" + asset + "` is never referenced by any skill, command, CLI, or non-test module.",
			Fix:      "Wire the script into its owning SKILL.md / reference workflow or remove dead code.",
		})
	}
	slices.SortStableFunc(findings, gapFindingOrder)
	return len(files), findings
}

func gapCounts(findings []GapFinding) (int, int, int) {
	p0 := 0
	p1 := 0
	p2 := 0
	for _, item := range findings {
		if item.Severity == "P0" {
			p0++
		} else if item.Severity == "P1" {
			p1++
		} else if item.Severity == "P2" {
			p2++
		}
	}
	return p0, p1, p2
}

func gapScanCLI(h *Host, args []string) (byte, error) {
	root := "."
	advisory := false
	json := false
	i := 0
	for i < len(args) {
		arg := args[i]
		i++
		if arg == "scan" || arg == "--fail-on-p1" {
			continue
		}
		if arg == "--advisory" {
			advisory = true
		} else if arg == "--json" {
			json = true
		} else if arg == "--root" && i < len(args) {
			root = args[i]
			i++
		} else {
			h.Stdio.Eprintln("dmb-gate gap scan error: unknown argument `" + arg + "`")
			return 2, nil
		}
	}
	v, err := realPath(h, root)
	if err != nil {
		v = root
	}
	count, findings := gapScan(h, v)
	p0, p1, p2 := gapCounts(findings)
	ok := p0 == 0 && p1 == 0
	if json {
		if err := h.Stdio.Write([]byte("{\"ok\":" + strconv.FormatBool(ok) + `,"engine":"rust-parallel","files_checked":` + strconv.Itoa(count) + `,"counts":{"P0":` + strconv.Itoa(p0) + ",\"P1\":" + strconv.Itoa(p1) + ",\"P2\":" + strconv.Itoa(p2) + "},\"findings\":" + jsonx.Encode(findings) + "}\n")); err != nil {
			return 0, err
		}
	} else {
		var status string
		if ok {
			status = "OK"
		} else {
			status = "GAPS_FOUND"
		}
		if err := h.Stdio.Write([]byte("dmb-gate gap [" + status + "]: " + strconv.Itoa(count) + " file(s) — P0:" + strconv.Itoa(p0) + " P1:" + strconv.Itoa(p1) + " P2:" + strconv.Itoa(p2) + "\n")); err != nil {
			return 0, err
		}
		for _, f := range findings {
			if err := h.Stdio.Write([]byte("  " + f.File + ":" + strconv.Itoa(f.Line) + " [" + f.Severity + ":" + f.Rule + "] " + f.Message + " -> " + f.Fix + "\n")); err != nil {
				return 0, err
			}
		}
	}
	if advisory || ok {
		return 0, nil
	}
	return 1, nil
}
