package dmb

import (
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func ptJSONBlock(lines *[]string, objects *[]jsonx.Value) {
	block := rt.Trim(strings.Join(*lines, "\n"))
	*lines = (*lines)[:0]
	if strings.HasPrefix(block, "{") {
		value, err := jsonx.Parse(block)
		if err != nil {
			return
		}
		if value.IsObject() {
			*objects = append(*objects, value)
		}
	}
}

func ptJSONObjects(body string) []jsonx.Value {
	var objects []jsonx.Value
	var lines []string
	fenced := false
	json := false
	for _, line := range rt.Split(body, "\n") {
		stripped := rt.Trim(line)
		if !strings.HasPrefix(stripped, "```") {
			if fenced && json {
				lines = append(lines, line)
			}
		} else if !fenced {
			fenced = true
			lang := rt.AsciiLower(rt.Trim(stripped[3:]))
			json = lang == "" || lang == "json"
		} else {
			fenced = false
			if json {
				ptJSONBlock(&lines, &objects)
			}
		}
	}
	return objects
}

func ptRecords(data jsonx.Value, key string) []jsonx.Value {
	var rows []jsonx.Value
	v, _ := data.Get(key)
	if v.IsList() {
		items := v.Items()
		for i := range len(items) {
			if items[i].IsObject() {
				rows = append(rows, items[i])
			}
		}
	}
	return rows
}

func ptFindingTexts(objects []jsonx.Value) jsonx.Value {
	var out rt.Map[string, jsonx.Value]
	for _, data := range objects {
		n := 0
		for _, row := range ptRecords(data, "findings") {
			n++
			sev := rt.AsciiLower(boardDisplay(row, "severity", ""))
			if !ciIn([]string{"p0", "p1", "p2"}, sev) {
				continue
			}
			id := boardDisplay(row, "id", "")
			if id == "" {
				id = "F" + strconv.Itoa(n)
			}
			if !out.Has(id) {
				file := boardDisplay(row, "file", "")
				claim := boardDisplay(row, "claim", "")
				out.Insert(id, cockpitStr(file+" "+claim))
			}
		}
	}
	return rulesObj(out)
}

func ptGistPush(out *[]string, seen *rt.Set[string], text string) {
	if !seen.Has(text) {
		seen.Insert(text)
		*out = append(*out, text)
	}
}

func ptJSONGist(objects []jsonx.Value, limit *int) []string {
	var out []string
	var seen rt.Set[string]
	for _, data := range objects {
		for _, row := range ptRecords(data, "findings") {
			sev := boardDisplay(row, "severity", "?")
			file := boardDisplay(row, "file", "")
			n, _ := row.Get("line")
			var line string
			if n.IsNumber() {
				line = n.Encode()
			} else {
				line = rt.Or(n.AsString(), "")
			}
			claim := ptClip(boardDisplay(row, "claim", ""), limit)
			ptGistPush(&out, &seen, sev+": "+file+":"+line+" — "+claim)
		}
		for _, row2 := range ptRecords(data, "responses") {
			action := boardDisplay(row2, "action", "?")
			id := boardDisplay(row2, "id", "")
			sha := firstChars(boardDisplay(row2, "sha", ""), 8)
			var suffix string
			if sha == "" {
				suffix = ""
			} else {
				suffix = " in " + sha
			}
			reason := ptClip(boardDisplay(row2, "reason", ""), limit)
			ptGistPush(&out, &seen, action+" "+id+suffix+" — "+reason)
		}
		v, v2 := data.Get("vote")
		if result := rt.TryOK(v, v2, rt.NotFound{}); result.Err == nil {
			found := result.Value.AsString()
			if found == nil {
				found = new(orderedJSON(result.Value))
			}
			text := *found
			evidence := ptClip(boardDisplay(data, "evidence", ""), limit)
			ptGistPush(&out, &seen, "vote: "+text+" — "+evidence)
		}
		if len(out) == 0 {
			v3, v4 := data.Get("findings")
			if rt.TryOK(v3, v4, rt.NotFound{}).Err == nil {
				ptGistPush(&out, &seen, "no findings")
			}
		}
	}
	return out
}
