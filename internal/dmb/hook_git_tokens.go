package dmb

import (
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type HookGitPosition struct {
	Command bool
	Path    bool
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *HookGitPosition) SetDefaults() {
	v.Command = true
}

func hookGitDelim(c byte) bool {
	return c == 59 || c == 38 || c == 124 || c == 40 || c == 41
}

// Quote, escape and delimiter bytes are ASCII. Copy all other bytes intact.
func hookGitUnquoteSlice(raw string, preserve bool) (string, bool) {
	out := []byte(nil)
	var quote byte
	changed := false
	i := 0
	for i < len(raw) {
		c := raw[i]
		i++
		if quote == 39 {
			if c == 39 {
				quote = 0
			} else {
				out = append(out, c)
			}
		} else if c == 96 || quote == 0 && c == 92 && !preserve {
			changed = true
			if i < len(raw) && (c != 96 || !rewardAsciiSpace(raw[i])) {
				out = append(out, raw[i])
				i++
			}
		} else if quote == 34 && c == 34 {
			quote = 0
		} else if quote == 0 && (c == 39 || c == 34) {
			quote = c
			changed = true
		} else {
			out = append(out, c)
		}
	}
	return rt.Lossy(out), changed
}

func hookGitUnquoteToken(raw string, preserve bool) (string, bool) {
	if preserve || hookIsWindowsPathValue(raw) {
		return hookGitUnquoteSlice(raw, true)
	}
	v, v2 := rt.Find(raw, "=")
	if result := rt.TryOK(v, v2, rt.NotFound{}); result.Err == nil {
		rhs := raw[result.Value+1 : len(raw)]
		if hookIsWindowsPathValue(rhs) {
			key, k := hookGitUnquoteSlice(raw[:result.Value], false)
			value, v3 := hookGitUnquoteSlice(rhs, true)
			return key + "=" + value, k || v3
		}
	}
	return hookGitUnquoteSlice(raw, false)
}

func hookGitAssignment(token string) bool {
	end, ok := rt.Find(token, "=")
	if !ok {
		return false
	}
	if end == 0 || rt.IsASCIIDigit(token[0]) {
		return false
	}
	for i := range end {
		c := token[i]
		if !rt.IsASCIIAlnum(c) && c != 95 {
			return false
		}
	}
	return true
}

func hookGitSimpleWord(word string) bool {
	for _, c := range []byte(word) {
		if rewardAsciiSpace(c) || hookGitDelim(c) {
			return false
		}
	}
	return !(word == "")
}

func hookGitToken(raw string, position *HookGitPosition) string {
	preserve := position.Path
	position.Path = false
	word, changed := hookGitUnquoteToken(raw, preserve)
	if position.Command {
		if !hookGitAssignment(word) {
			base := hookWordBase(word)
			if ciIn([]string{"sudo", "time", "command", "env", "nohup", "exec", "builtin", "nice"}, base) {
				return base
			}
			position.Command = false
			if base == "cd" {
				position.Path = true
				return "cd"
			}
			if base == "git" {
				return "git"
			}
		}
	} else if ciIn([]string{"-C", "--git-dir", "--work-tree"}, word) || preserve && (word == "-L" || word == "-P") {
		position.Path = true
	}
	if changed && hookGitSimpleWord(word) {
		return word
	}
	return raw
}

func hookGitTokenEnd(line string, start int, path bool) int {
	var quote byte
	i := start
	for i < len(line) {
		c := line[i]
		if quote != 0 {
			if quote == 34 && c == 92 && i+1 < len(line) {
				i++
			} else if c == quote {
				quote = 0
			}
		} else {
			if rewardAsciiSpace(c) || hookGitDelim(c) {
				break
			}
			if c == 92 && !path && !hookIsWindowsPathToken(line[start:i]) {
				if i+1 < len(line) && !rewardAsciiSpace(line[i+1]) && !hookGitDelim(line[i+1]) {
					i++
				}
			} else if c == 39 || c == 34 {
				quote = c
			}
		}
		i++
	}
	return i
}

func hookNormalizeGitGuardLine(line string) string {
	position := HookGitPosition{Command: true}
	var out strings.Builder
	i := 0
	for i < len(line) {
		end := hookGitTokenEnd(line, i, position.Path)
		if end > i {
			out.WriteString(hookGitToken(line[i:end], &position))
		}
		if end == len(line) {
			break
		}
		if hookGitDelim(line[end]) {
			position = HookGitPosition{Command: true}
		}
		out.WriteString(line[end : end+1])
		i = end + 1
	}
	return out.String()
}

// Keep literal text for threshold checks, but omit text arguments from Git rules.
func hookGuardLines(command string) ([]string, []string, error) {
	normalized := rt.Replace(rt.Replace(rt.Replace(rt.Replace(rt.Replace(command, "\\\r\n", " "), "\\\n", " "), "`\r\n", " "), "`\n", " "), "\t", " ")
	benign := compileRule("^ *(grep|rg|echo|printf) +[^;&|<>()`$]*$")
	var lines []string
	var git []string
	for _, raw := range rt.Lines(normalized) {
		end := len(raw)
		for end > 0 && raw[end-1] == 13 {
			end--
		}
		clean := hookScrubCommitMessages(raw[:end])
		if findRule(benign, clean, 0) != nil {
			continue
		}
		line := hookNormalizeGitGuardLine(clean)
		if found := hookFindSubFloorMinFlag(line); found != nil {
			return nil, nil, DbError{Message: "Blocked by anti-reward-hacking guard: \"" + *found + "\" sets a quality threshold below its metric floor."}
		}
		lines = append(lines, line)
		git = append(git, hookNormalizeGitGuardLine(hookBlankQuotedTextArgs(clean)))
	}
	return lines, git, nil
}
