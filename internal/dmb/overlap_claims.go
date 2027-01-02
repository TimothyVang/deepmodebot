package dmb

import (
	"math"
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

const overlapClaimMarker string = "<!-- deepmodebot:claim -->"

const overlapUnclaimMarker string = "<!-- deepmodebot:unclaim -->"

const overlapMarker string = "<!-- deepmodebot:overlap -->"

type ActiveClaim struct {
	Author  string   `json:"author,required"`
	Plan    string   `json:"plan,required"`
	Files   []string `json:"files,required"`
	Expires string   `json:"expires,required"`
}

func overlapQuote(c byte) bool {
	return c == 34 || c == 39 || c == 96
}

func overlapPath(raw string) *string {
	trimmed := rt.Trim(raw)
	first := 0
	last := len(trimmed)
	for first < last && overlapQuote(trimmed[first]) {
		first++
	}
	for last > first && overlapQuote(trimmed[last-1]) {
		last--
	}
	path := rt.Replace(rt.Trim(trimmed[first:last]), "\\", "/")
	i := 0
	for i+1 < len(path) && path[i] == 46 && path[i+1] == 47 {
		i += 2
	}
	var parts []string
	for _, part := range rt.Split(path[i:len(path)], "/") {
		if !(part == "") {
			parts = append(parts, part)
		}
	}
	name := strings.Join(parts, "/")
	if name == "." || name == "" && strings.HasSuffix(path, "/") {
		return new("")
	}
	if name == "" {
		return nil
	}
	if strings.HasSuffix(path, "/") {
		return new(name + "/")
	}
	return new(name)
}

func overlapPaths(csv string) []string {
	var paths []string
	for _, raw := range rt.Split(rt.Replace(csv, "\n", ","), ",") {
		found := overlapPath(raw)
		if found == nil {
			continue
		}
		path := *found
		if !slices.Contains(paths, path) {
			paths = append(paths, path)
		}
	}
	return paths
}

func overlapMatch(a, b string) bool {
	return a == b || a == "" || b == "" || strings.HasSuffix(a, "/") && (strings.HasPrefix(b, a) || b+"/" == a) || strings.HasSuffix(b, "/") && (strings.HasPrefix(a, b) || a+"/" == b)
}

func overlapShared(mine, theirs []string) []string {
	var shared []string
	for _, other := range theirs {
		for _, path := range mine {
			if overlapMatch(path, other) {
				shared = append(shared, other)
				break
			}
		}
	}
	return shared
}

func overlapFields(body string) rt.Map[string, string] {
	var fields rt.Map[string, string]
	for _, line := range rt.Lines(rt.Replace(body, "\r", "\n")) {
		pos, ok := rt.Find(line, ":")
		if !ok {
			continue
		}
		key := rt.AsciiLower(rt.Trim(line[:pos]))
		if ciIn([]string{"plan", "files", "expires"}, key) && !fields.Has(key) {
			fields.Insert(key, rt.Trim(line[pos+1:len(line)]))
		}
	}
	return fields
}

func overlapDate(raw, today string) *string {
	found := findRule(compileRule("^([0-9]{4})-([0-9]{1,2})-([0-9]{1,2})"), rt.Trim(raw), 0)
	if found == nil {
		return nil
	}
	hit := *found
	month := hit.Groups[2]
	day := hit.Groups[3]
	var m string
	if len(month) == 1 {
		m = "0" + month
	} else {
		m = month
	}
	var d string
	if len(day) == 1 {
		d = "0" + day
	} else {
		d = day
	}
	date := hit.Groups[1] + "-" + m + "-" + d
	if !repoValidDate(date) || gatePathOrder(date, today) == -1 {
		return nil
	}
	return new(date)
}

type OverlapComment struct {
	Index   int
	ID      int
	Created string
	Author  string
	Key     string
	Body    string
}

func overlapClaims(comments []jsonx.Value, today string) []ActiveClaim {
	var ordered []OverlapComment
	for i := range len(comments) {
		var value jsonx.Value = comments[i]
		body := rt.Or(hookString(value, "body"), "")
		if !strings.Contains(body, overlapClaimMarker) && !strings.Contains(body, overlapUnclaimMarker) {
			continue
		}
		v, _ := value.Get("user")
		author := rt.Trim(rt.Or(hookString(v, "login"), ""))
		v2, _ := value.Get("id")
		ordered = append(ordered, OverlapComment{
			Index:   i,
			ID:      rt.Or(v2.AsInt(), 0),
			Created: rt.Or(hookString(value, "created_at"), ""),
			Author:  author,
			Key:     rt.AsciiLower(author),
			Body:    body,
		})
	}
	slices.SortStableFunc(ordered, func(a OverlapComment, b OverlapComment) int {
		if a.Created != b.Created {
			return gatePathOrder(a.Created, b.Created)
		}
		if a.ID != b.ID {
			if a.ID < b.ID {
				return -1
			}
			return 1
		}
		if a.Index < b.Index {
			return -1
		}
		if a.Index > b.Index {
			return 1
		}
		return 0
	})
	var newest rt.Map[string, int]
	for _, entry := range ordered {
		newest.Insert(entry.Key, entry.Index)
	}
	var active []ActiveClaim
	for _, entry2 := range ordered {
		v, ok := newest.Get(entry2.Key)
		if !ok {
			v = math.MaxInt
		}
		if v != entry2.Index || !strings.Contains(entry2.Body, overlapClaimMarker) {
			continue
		}
		fields := overlapFields(entry2.Body)
		v2, _ := fields.Get("expires")
		found := overlapDate(v2, today)
		if found == nil {
			continue
		}
		expires := *found
		v3, _ := fields.Get("plan")
		v4, _ := fields.Get("files")
		active = append(active, ActiveClaim{Author: entry2.Author, Plan: v3, Files: overlapPaths(v4), Expires: expires})
	}
	return active
}
