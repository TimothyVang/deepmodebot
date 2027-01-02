package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

var ptAgents []string = []string{"omp", "claude", "codex", "gemini", "cursor", "copilot", "opencode", "qwen", "kimi", "droid", "kiro", "pi", "iflow", "auggie", "goose", "amp", "bot.py"}

func ptIdentity(voice, head string) jsonx.Value {
	parts := rt.Split(voice, "·")
	role := rt.Trim(parts[0])
	words := rt.Fields(role)
	var kind string
	if role == "trunk check" {
		kind = "verifier"
	} else {
		v, _ := rt.At(words, 0)
		kind = v
	}
	var number jsonx.Value = jsonx.Value{}
	if kind == "verifier" && role != "trunk check" {
		v2, _ := rt.At(words, 1)
		n, err := rt.ParseCount(v2)
		if err != nil {
			n = 256
		}
		if n < 256 {
			number = cockpitNum(n)
		}
	}
	var lens jsonx.Value = jsonx.Value{}
	var agent jsonx.Value = jsonx.Value{}
	var model jsonx.Value = jsonx.Value{}
	modeled := compileRule(`^(\S+) \((.+)\)$`)
	end := len(parts)
	for i := 1; i < end; i++ {
		label := rt.Trim(parts[i])
		if label == "" {
			continue
		}
		if found := findRule(modeled, label, 0); found != nil {
			agent = cockpitStr(found.Groups[1])
			model = cockpitStr(found.Groups[2])
		} else if slices.Contains(ptAgents, label) {
			agent = cockpitStr(label)
		} else {
			lens = cockpitStr(label)
		}
	}
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "role", B: cockpitStr(role)}, rt.Tuple2[string, jsonx.Value]{A: "voice", B: cockpitStr(voice)}, rt.Tuple2[string, jsonx.Value]{A: "kind", B: cockpitStr(kind)}, rt.Tuple2[string, jsonx.Value]{A: "number", B: number}, rt.Tuple2[string, jsonx.Value]{A: "lens", B: lens}, rt.Tuple2[string, jsonx.Value]{A: "agent", B: agent}, rt.Tuple2[string, jsonx.Value]{A: "model", B: model}, rt.Tuple2[string, jsonx.Value]{A: "head", B: cockpitStr(head)}})
}

func ptSignature(line string) *jsonx.Value {
	rule := compileRule(`^\*\*\S+ ((?:author|reviewer|verifier \d|panel|coordinator|trunk check)\b[^*]*)\*\*\s*·\s*(.*)$`)
	found := findRule(rule, rt.Trim(line), 0)
	if found == nil {
		return nil
	}
	head := rt.Replace(rt.Replace(found.Groups[2], "head", ""), "`", "")
	return new(ptIdentity(rt.Trim(found.Groups[1]), rt.Trim(head)))
}

func ptIsPrAgent(body string) bool {
	return strings.Contains(body, "PR Reviewer Guide") || strings.Contains(body, "PR Code Suggestions")
}

func ptMaySpeak(comment jsonx.Value) bool {
	v, _ := comment.Get("user")
	return boardDisplay(v, "type", "") == "Bot" || ciIn([]string{"OWNER", "MEMBER", "COLLABORATOR"}, boardDisplay(comment, "author_association", ""))
}

func ptVoice(comment jsonx.Value, limit *int) *jsonx.Value {
	if !ptMaySpeak(comment) {
		return nil
	}
	body := boardDisplay(comment, "body", "")
	trimmed := rt.Trim(body)
	first, ok := rt.Find(trimmed, "\n")
	if !ok {
		first = len(trimmed)
	}
	found := ptSignature(trimmed[:first])
	if found == nil {
		var v jsonx.Value
		{
			if !ptIsPrAgent(body) {
				return nil
			}
			v = ptIdentity("pr-agent", "")
		}
		found = new(v)
	}
	var who jsonx.Value = *found
	objects := ptJSONObjects(body)
	gist := ptGist(body, boardDisplay(who, "kind", ""), limit, objects)
	fields := decisionFields(who)
	v2, _ := comment.Get("id")
	fields.Insert("id", cockpitNum(rt.Or(v2.AsInt(), 0)))
	fields.Insert("html_url", cockpitStr(boardDisplay(comment, "html_url", "")))
	fields.Insert("time", cockpitStr(boardDisplay(comment, "created_at", "")))
	v3, err := jsonx.Parse(jsonx.Encode(gist))
	if err != nil {
		v3 = jsonx.Value{}
	}
	fields.Insert("gist", v3)
	fields.Insert("findings", ptFindingTexts(objects))
	fields.Insert("body", cockpitStr(body))
	return new(rulesObj(fields))
}

func ptPrintable(text string) string {
	var out strings.Builder
	for c := range rt.Chars(text) {
		if c <= 8 || c >= 11 && c <= 31 || c >= 127 && c <= 159 {
			continue
		}
		out.WriteRune(rune(c))
	}
	return out.String()
}

func ptHhmm(timeValue string) string {
	at := 0
	var value strings.Builder
	for c := range rt.Chars(timeValue) {
		if at >= 11 {
			value.WriteRune(rune(c))
		}
		at++
		if at == 16 {
			return value.String()
		}
	}
	return ""
}

func ptDigest(found []jsonx.Value, full bool) []string {
	var out []string
	for _, v := range found {
		hhmm := ptHhmm(boardDisplay(v, "time", ""))
		head := boardDisplay(v, "head", "")
		var suffix string
		if head == "" {
			suffix = ""
		} else {
			suffix = "  @ " + head
		}
		v2, _ := v.Get("id")
		id := rt.Or(v2.AsInt(), 0)
		out = append(out, ptPrintable("\n"+hhmm+"  "+boardDisplay(v, "voice", "")+suffix+"  (#"+strconv.Itoa(id)+")"))
		if !full {
			for _, line := range cockpitStrings(v, "gist") {
				out = append(out, ptPrintable("    "+line))
			}
		} else {
			skip := boardDisplay(v, "kind", "") != "pr-agent"
			body := boardDisplay(v, "body", "")
			for _, line := range rt.Lines(rt.Trim(body)) {
				if skip {
					skip = false
					continue
				}
				out = append(out, ptPrintable("    "+line))
			}
		}
	}
	return out
}
