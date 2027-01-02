package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

// Read exactly one object at the assignment, skipping braces in JSON strings.
func ytInitial(html string, player bool) jsonx.Value {
	var pattern string
	if player {
		pattern = `(?:var |window\[")ytInitialPlayerResponse(?:"\])?\s*=\s*`
	} else {
		pattern = `(?:var |window\[")ytInitialData(?:"\])?\s*=\s*`
	}
	found := findRule(compileRule(pattern), html, 0)
	if found == nil {
		return jsonx.Value{}
	}
	if found.End >= len(html) || html[found.End] != 123 {
		return jsonx.Value{}
	}
	depth := 0
	quoted := false
	escaped := false
	end := len(html)
	for i := found.End; i < end; i++ {
		b := html[i]
		if escaped {
			escaped = false
		} else if quoted && b == 92 {
			escaped = true
		} else if b == 34 {
			quoted = !quoted
		} else if !quoted && b == 123 {
			depth++
		} else if !quoted && b == 125 {
			depth--
			if depth == 0 {
				v, err := jsonx.Parse(html[found.End : i+1])
				if err != nil {
					v = jsonx.Value{}
				}
				return v
			}
		}
	}
	return jsonx.Value{}
}

func ytText(node jsonx.Value) *string {
	if node.IsString() {
		s := node.Text()
		return new(s)
	}
	if found := hookString(node, "simpleText"); found != nil {
		return new(*found)
	}
	var joined strings.Builder
	for _, run := range rulesRows(node, "runs") {
		joined.WriteString(boardDisplay(run, "text", ""))
	}
	if joined.String() == "" {
		return nil
	}
	return new(joined.String())
}

func ytValue(text *string) jsonx.Value {
	if text != nil {
		return cockpitStr(*text)
	}
	return jsonx.Value{}
}

func ytOptionalNumber(n *int) jsonx.Value {
	if n != nil {
		return cockpitNum(*n)
	}
	return jsonx.Value{}
}

func ytPath(node jsonx.Value, path string) jsonx.Value {
	var current jsonx.Value = node
	for _, key := range rt.Split(path, "/") {
		v, ok := current.Get(key)
		if !ok {
			return jsonx.Value{}
		}
		current = v
	}
	return current
}

func ytWalk(node jsonx.Value, key string, hits *[]jsonx.Value) {
	if node.IsList() {
		items := node.Items()

		for i := range len(items) {
			ytWalk(items[i], key, hits)
		}
	} else if node.IsObject() {
		keys := node.Keys()
		values := node.Items()
		// Rust visits object members in lexicographic order, arrays in source order.
		var order rt.Map[string, int]
		for i := range len(keys) {
			order.Insert(keys[i], i)
		}
		names := slices.Clone(order.Keys())
		rt.Sort(names)
		for _, name := range names {
			i, ok := order.Get(name)
			if !ok {
				continue
			}
			if name == key {
				*hits = append(*hits, values[i])
			}
			ytWalk(values[i], key, hits)
		}
	}
}

func ytHits(node jsonx.Value, key string) []jsonx.Value {
	var hits []jsonx.Value
	ytWalk(node, key, &hits)
	return hits
}

func ytWatchURL(id string) string {
	return "https://www.youtube.com/watch?v=" + id
}

func ytAtom(h *Host, xml string) jsonx.Value {
	var rules rt.Map[string, Pattern]
	rules.Insert("entry", compileRule("<entry>([\\s\\S]*?)</entry>"))
	rules.Insert("tag", compileRule(`<(?:[a-z0-9_]+:)?([a-zA-Z0-9_]+)(?:\s[^>]*)?>([\s\S]*?)</(?:[a-z0-9_]+:)?[a-zA-Z0-9_]+>`))
	var entries []jsonx.Value
	for _, block := range captures(rules, "entry", xml) {
		var fields rt.Map[string, jsonx.Value]
		for _, tag := range captures(rules, "tag", block.Groups[1]) {
			name := tag.Groups[1]
			if !fields.Has(name) {
				fields.Insert(name, cockpitStr(ptUnescapeHTML(rt.Trim(tag.Groups[2]))))
			}
		}
		vid, ok := fields.Get("videoId")
		if !ok {
			continue
		}
		url := ytWatchURL(rt.Or(vid.AsString(), ""))
		v2 := rt.Tuple2[string, jsonx.Value]{A: "id", B: vid}
		v, _ := fields.Get("title")
		v4 := rt.Tuple2[string, jsonx.Value]{A: "title", B: v}
		v3, _ := fields.Get("published")
		v6 := rt.Tuple2[string, jsonx.Value]{A: "published", B: v3}
		v5, _ := fields.Get("updated")
		v8 := rt.Tuple2[string, jsonx.Value]{A: "updated", B: v5}
		v7, _ := fields.Get("description")
		entries = append(entries, cockpitObject([]rt.Tuple2[string, jsonx.Value]{v2, v4, v6, v8, rt.Tuple2[string, jsonx.Value]{A: "description", B: v7}, rt.Tuple2[string, jsonx.Value]{A: "url", B: cockpitStr(url)}}))
	}
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "state", B: cockpitStr("ok")}, rt.Tuple2[string, jsonx.Value]{A: "source_tier", B: cockpitStr("tier0_atom_feed")}, rt.Tuple2[string, jsonx.Value]{A: "count", B: cockpitNum(len(entries))}, rt.Tuple2[string, jsonx.Value]{A: "items", B: tourRows(entries)}, rt.Tuple2[string, jsonx.Value]{A: "observed_utc", B: cockpitStr(cqIso(h))}})
}
