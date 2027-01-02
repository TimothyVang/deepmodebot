package dmb

import (
	"strconv"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func ptRepo(text string) bool {
	return findRule(compileRule("^[\\w.-]+/[\\w.-]+$"), text, 0) != nil
}

func ptURL(text string) *rt.Tuple3[string, int, string] {
	pattern := compileRule(`^https://github\.com/([\w.-]+/[\w.-]+)/(pull|issues)/([0-9]+)(?:[/?#].*)?$`)
	found := findRule(pattern, rt.Trim(text), 0)
	if found == nil {
		return nil
	}
	hit := *found
	number, err := rt.ParseCount(hit.Groups[3])
	if err != nil {
		return nil
	}
	var kind string
	if hit.Groups[2] == "pull" {
		kind = "pr"
	} else {
		kind = "issue"
	}
	return new(rt.Tuple3[string, int, string]{A: hit.Groups[1], B: number, C: kind})
}

func ptGhParse(text, label string) (jsonx.Value, error) {
	v, err := jsonx.Parse(text)
	if err != nil {
		bad := err.(jsonx.Bad)
		return jsonx.Value{}, UsageError{Message: "failed to parse gh json" + label + ": " + guardJSONError(text, bad)}
	}
	return v, nil
}

func ptGh(h *Host, path string, paginate bool) (jsonx.Value, error) {
	args := []string{"api"}
	if paginate {
		args = append(args, "--paginate")
		args = append(args, "--jq")
		args = append(args, ".[]")
	}
	args = append(args, path)
	res := installCommand(h, "gh", args)
	if !res.OK {
		errorValue := rt.Trim(res.Stderr)
		start := len(errorValue)
		for range 400 {
			if start == 0 {
				break
			}
			start--
			for start > 0 && errorValue[start]&192 == 128 {
				start--
			}
		}
		return jsonx.Value{}, UsageError{Message: "gh api " + path + " failed: " + errorValue[start:]}
	}
	if !paginate {
		v, err := ptGhParse(res.Stdout, "")
		if err != nil {
			return jsonx.Value{}, err
		}
		return v, nil
	}
	var rows []jsonx.Value
	for _, line := range rt.Lines(res.Stdout) {
		if !(rt.Trim(line) == "") {
			v2, err := ptGhParse(rt.Trim(line), " line")
			if err != nil {
				return jsonx.Value{}, err
			}
			rows = append(rows, v2)
		}
	}
	return tourRows(rows), nil
}

func ptMeta(repo string, issue jsonx.Value) jsonx.Value {
	v, v2 := issue.Get("pull_request")
	pull := rt.TryOK(v, v2, rt.NotFound{}).Err == nil
	v3, _ := issue.Get("pull_request")
	v4, _ := v3.Get("merged_at")
	merged := !v4.IsNull()
	var state string
	if merged {
		state = "merged"
	} else {
		state = boardDisplay(issue, "state", "open")
	}
	v6 := rt.Tuple2[string, jsonx.Value]{A: "url", B: cockpitStr(boardDisplay(issue, "html_url", ""))}
	v7 := rt.Tuple2[string, jsonx.Value]{A: "repo", B: cockpitStr(repo)}
	v8 := rt.Tuple2[string, jsonx.Value]{A: "number", B: cockpitNum(cqAckNumber(issue, "number"))}
	var v5 string
	if pull {
		v5 = "pr"
	} else {
		v5 = "issue"
	}
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{v6, v7, v8, rt.Tuple2[string, jsonx.Value]{A: "kind", B: cockpitStr(v5)}, rt.Tuple2[string, jsonx.Value]{A: "title", B: cockpitStr(boardDisplay(issue, "title", ""))}, rt.Tuple2[string, jsonx.Value]{A: "state", B: cockpitStr(state)}})
}

func ptLoad(h *Host, repo string, number int, limit *int) ([]jsonx.Value, error) {
	data, err := ptGh(h, "repos/"+repo+"/issues/"+strconv.Itoa(number)+"/comments", true)
	if err != nil {
		return nil, err
	}
	var voices []jsonx.Value
	if data.IsList() {
		items := data.Items()
		for i := range len(items) {
			if found := ptVoice(items[i], limit); found != nil {
				voices = append(voices, *found)
			}
		}
	}
	return voices, nil
}

func ptGather(h *Host, urls []string, repo string, limit int) ([]jsonx.Value, []string) {
	var errorsValue []string
	var jobs []jsonx.Value
	var threads []jsonx.Value
	if !(repo == "") {
		list, err := ptGh(h, "repos/"+repo+"/issues?state=all&sort=updated&direction=desc&per_page="+strconv.Itoa(limit), false)
		if err != nil {
			failure := err.(UsageError)
			errorsValue = append(errorsValue, failure.Message)
			return threads, errorsValue
		}
		if list.IsList() {
			items := list.Items()
			for i := range len(items) {
				if cqAckNumber(items[i], "comments") > 0 {
					jobs = append(jobs, ptMeta(repo, items[i]))
				}
			}
		}
	} else {
		for _, url := range urls {
			found := ptURL(url)
			if found == nil {
				continue
			}
			name, number, _ := (*found).A, (*found).B, (*found).C
			issue, err := ptGh(h, "repos/"+name+"/issues/"+strconv.Itoa(number), false)
			if err != nil {
				failure := err.(UsageError)
				errorsValue = append(errorsValue, url+": "+failure.Message)
				continue
			}
			jobs = append(jobs, ptMeta(name, issue))
		}
	}
	for _, meta := range jobs {
		found, err := ptLoad(h, boardDisplay(meta, "repo", ""), cqAckNumber(meta, "number"), nil)
		if err != nil {
			failure := err.(UsageError)
			errorsValue = append(errorsValue, boardDisplay(meta, "url", "")+": "+failure.Message)
			continue
		}
		if !(len(found) == 0) || repo == "" {
			threads = append(threads, ptBattle(meta, found))
		}
	}
	return threads, errorsValue
}

func ptPayload(h *Host, threads []jsonx.Value, errorsValue []string, live bool) jsonx.Value {
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "generated", B: cockpitStr(cqIso(h))}, rt.Tuple2[string, jsonx.Value]{A: "live", B: jsonx.Bool(live)}, rt.Tuple2[string, jsonx.Value]{A: "threads", B: tourRows(threads)}, rt.Tuple2[string, jsonx.Value]{A: "errors", B: modelList(errorsValue)}, rt.Tuple2[string, jsonx.Value]{A: "sprites", B: ptSprites()}})
}

func ptHTML(h *Host, data jsonx.Value) (string, error) {
	template, err := packageAsset(h, "native/data/arena.html")
	if err != nil {
		failure := err.(DbError)
		return "", UsageError{Message: failure.Message}
	}
	font, err := packageAsset(h, "native/data/font8x8_basic.hex")
	if err != nil {
		failure := err.(DbError)
		return "", UsageError{Message: failure.Message}
	}
	return rt.Replace(rt.Replace(template, "__FONT_HEX__", rt.Trim(font)), "__ARENA_DATA__", rt.Replace(orderedJSON(data), "<", "\\u003c")), nil
}
