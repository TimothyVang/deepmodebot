package dmb

import (
	"encoding/hex"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

const routingPromptValue string = "You are routing a request with the deepmodebot skill below. Do not do the work.\nAnswer which route the skill picks and what size it gives the work.\n\n<skill file=\"SKILL.md\">\n{skill}\n</skill>\n\nRepo context: {context}\n\nRequest: /deep {request}\n\nReply with one JSON line and nothing else: {\"route\": \"<name>\", \"size\": \"<S|M|L|none>\"}\n- route: the name the first matching row of the Routes table names first.\n  For a playbook, its file name without `.md` (for example `bug-fix`).\n  For a technique, its name (for example `pr-review`). For a sibling skill, its name (for example `contribute`).\n  When the Routes table sends you to the Playbooks table, the matching playbook's file name.\n- size: S, M or L from the Size table, or none for read-only and discovery work (a review, an investigation, a question, a tournament, or grill).\n"

type RoutingAnswer struct {
	Route string `json:"route,required"`
	Size  string `json:"size,required"`
}

type RoutingExpected struct {
	Route jsonx.Value `json:"route,required"`
	Size  jsonx.Value `json:"size,required"`
}

type RoutingPrompt struct {
	Expected RoutingExpected `json:"expected,required"`
	ID       jsonx.Value     `json:"id,required"`
	Prompt   string          `json:"prompt,required"`
}

type RoutingPreview struct {
	Cases       int             `json:"cases,required"`
	Prompts     []RoutingPrompt `json:"prompts,required"`
	SkillSha256 string          `json:"skill_sha256,required"`
}

type RoutingResult struct {
	Answer   *RoutingAnswer `json:"answer"`
	Expected RoutingAnswer  `json:"expected,required"`
	ID       string         `json:"id,required"`
	RouteOK  bool           `json:"route_ok,required"`
	SizeOK   bool           `json:"size_ok,required"`
}

type RoutingScores struct {
	Both  int `json:"both"`
	Cases int `json:"cases,required"`
	Route int `json:"route"`
	Size  int `json:"size"`
}

type RoutingReport struct {
	Date        string          `json:"date,required"`
	Results     []RoutingResult `json:"results"`
	Scores      RoutingScores   `json:"scores,required"`
	SkillSha256 string          `json:"skill_sha256,required"`
}

func routingRoute(value string) string {
	route := rt.AsciiLower(mdTrim(rt.Trim(value), "`*"))
	if strings.HasPrefix(route, "skill://") {
		route = route[8:]
	}
	v, v2 := rt.FindLast(route, "/")
	if result := rt.TryOK(v, v2, rt.NotFound{}); result.Err == nil {
		route = route[result.Value+1:]
	}
	if strings.HasSuffix(route, ".md") {
		route = route[:len(route)-3]
	}
	return rt.Replace(route, " ", "-")
}

func routingSize(value string) string {
	size := mdTrim(rt.Trim(value), "`*")
	upper := rt.AsciiUpper(size)
	if upper == "S" || upper == "M" || upper == "L" {
		return upper
	}
	return rt.AsciiLower(size)
}

func routingObject(obj jsonx.Value) *RoutingAnswer {
	v, _ := obj.Get("route")
	found := v.AsString()
	if found == nil {
		return nil
	}
	route := *found
	return new(RoutingAnswer{Route: routingRoute(route), Size: routingSize(boardDisplay(obj, "size", "none"))})
}

// The evaluator accepts the last parseable flat object that names a route.
func routingAnswer(text string) *RoutingAnswer {
	start := len(text)
	var last *RoutingAnswer
	for i := range len(text) {
		if text[i] == 123 {
			start = i
			continue
		}
		if text[i] != 125 || start == len(text) {
			continue
		}
		blob := text[start : i+1]
		start = len(text)
		obj, err := jsonx.Parse(blob)
		if err != nil {
			continue
		}
		if found := routingObject(obj); found != nil {
			last = new(*found)
		}
	}
	return last
}

func routingOmpEvents(stdout string) (string, *string, float64) {
	var text strings.Builder
	var model *string
	var cost float64
	for _, line := range rt.Lines(stdout) {
		event, err := jsonx.Parse(line)
		if err != nil {
			continue
		}
		if boardDisplay(event, "type", "") != "message_end" {
			continue
		}
		msg, ok := event.Get("message")
		if !ok {
			continue
		}
		if boardDisplay(msg, "role", "") != "assistant" {
			continue
		}
		v, _ := msg.Get("provider")
		if found := v.AsString(); found != nil {
			v2, _ := msg.Get("model")
			if found2 := v2.AsString(); found2 != nil {
				model = new(*found + "/" + *found2)
			}
		}
		usage, _ := msg.Get("usage")
		v3, _ := usage.Get("cost")
		cost += rt.Or(visualNumber(v3, "total"), 0.0)
		v4, _ := msg.Get("content")
		if v4.IsList() {
			text.Reset()
			for _, part := range rulesRows(msg, "content") {
				if boardDisplay(part, "type", "") == "text" {
					text.WriteString(boardDisplay(part, "text", ""))
				}
			}
		}
	}
	return text.String(), model, math.Round(cost*1000000.0) / 1000000.0
}

func routingPrompt(skill, context string, item jsonx.Value) string {
	ctx := boardDisplay(item, "context", context)
	return rt.Replace(rt.Replace(rt.Replace(routingPromptValue, "{skill}", rt.Trim(skill)), "{context}", ctx), "{request}", boardDisplay(item, "request", ""))
}

func routingID(item jsonx.Value) string {
	id, ok := item.Get("id")
	if !ok {
		return "None"
	}
	if found := id.AsString(); found != nil {
		return "Some(String(" + simDebug(*found) + "))"
	}
	if id.IsNull() {
		return "Some(Null)"
	}
	if found2 := id.AsBool(); found2 != nil {
		return "Some(Bool(" + strconv.FormatBool(*found2) + "))"
	}
	if id.IsNumber() {
		return "Some(Number(" + id.Encode() + "))"
	}
	return "Some(" + id.Encode() + ")"
}

func routingCases(spec jsonx.Value, only []string) ([]jsonx.Value, error) {
	var cases []jsonx.Value
	for _, item := range rulesRows(spec, "cases") {
		if !(len(only) == 0) {
			v, _ := item.Get("id")
			found := v.AsString()
			if found == nil {
				continue
			}
			id := *found
			if !slices.Contains(only, id) {
				continue
			}
		}
		size := boardDisplay(item, "size", "")
		if size != "S" && size != "M" && size != "L" && size != "none" {
			return nil, DbError{Message: "case " + routingID(item) + " has invalid size " + simDebug(size)}
		}
		cases = append(cases, item)
	}
	return cases, nil
}

func routingPreview(cases []jsonx.Value, skill string, digest, context string, json bool) string {
	var prompts []RoutingPrompt
	var text strings.Builder
	for _, item := range cases {
		prompt := routingPrompt(skill, context, item)
		if json {
			v, _ := item.Get("route")
			v2, _ := item.Get("size")
			expected := RoutingExpected{Route: v, Size: v2}
			v3, _ := item.Get("id")
			prompts = append(prompts, RoutingPrompt{Expected: expected, ID: v3, Prompt: prompt})
		} else {
			text.WriteString("===== " + boardDisplay(item, "id", "") + " (expect " + boardDisplay(item, "route", "") + " " + boardDisplay(item, "size", "") + ") =====\n" + prompt + "\n")
		}
	}
	if !json {
		return text.String()
	}
	report := RoutingPreview{Cases: len(cases), Prompts: prompts, SkillSha256: digest}
	return prettyJSON(jsonx.Encode(report)) + "\n"
}

func routingScore(h *Host, cases []jsonx.Value, preds jsonx.Value, digest string) RoutingReport {
	date := rt.FormatTime(h.Clock.Wall())
	report := RoutingReport{Date: date[:10], SkillSha256: digest, Scores: RoutingScores{Cases: len(cases)}}
	for _, item := range cases {
		id := boardDisplay(item, "id", "")
		expected := RoutingAnswer{Route: boardDisplay(item, "route", ""), Size: boardDisplay(item, "size", "")}
		prediction, _ := preds.Get(id)
		var answer *RoutingAnswer
		if found := prediction.AsString(); found != nil {
			answer = routingAnswer(*found)
		} else {
			answer = routingObject(prediction)
		}
		routeOK := false
		sizeOK := false
		if answer != nil {
			routeOK = answer.Route == expected.Route
			sizeOK = answer.Size == expected.Size
			if routeOK {
				report.Scores.Route++
			}
			if sizeOK {
				report.Scores.Size++
			}
			if routeOK && sizeOK {
				report.Scores.Both++
			}
		}
		report.Results = append(report.Results, RoutingResult{Answer: answer, Expected: expected, ID: id, RouteOK: routeOK, SizeOK: sizeOK})
	}
	return report
}

type RoutingOptions struct {
	Skill       string
	Cases       string
	Only        []string
	Dry         bool
	Predictions *string
	Out         *string
	JSON        bool
}

func routingOptions(args []string, root string) *RoutingOptions {
	opts := RoutingOptions{
		Skill: devJoin(root, "plugins/deepmodebot/skills/deepmodebot/SKILL.md"),
		Cases: devJoin(root, "evals/routing/cases.json"),
	}
	i := 0
	for i < len(args) {
		arg := args[i]
		i++
		switch arg {
		case "-h", "--help":
			return nil
		case "--dry-run":
			opts.Dry = true
		case "--json":
			opts.JSON = true
		case "--cases", "--only", "--predictions", "--out":
			value, ok := rt.At(args, i)
			if !ok {
				continue
			}
			i++
			switch arg {
			case "--cases":
				opts.Cases = value
			case "--only":
				opts.Only = append(opts.Only, value)
			case "--predictions":
				opts.Predictions = new(value)
			default:
				opts.Out = new(value)
			}
		default:
			if !strings.HasPrefix(arg, "-") {
				opts.Skill = arg
			}
		}
	}
	return new(opts)
}

func routingJSON(h *Host, path string, predictions bool) (jsonx.Value, error) {
	text, err := devRead(h, path)
	if err != nil {
		failure := err.(DbError)
		var reason string
		if strings.HasPrefix(failure.Message, path+": ") {
			reason = failure.Message[len(path)+2:]
		} else {
			reason = failure.Message
		}
		return jsonx.Value{}, DbError{Message: reason}
	}
	result, err := jsonx.Parse(text)
	if err != nil {
		bad := err.(jsonx.Bad)
		return jsonx.Value{}, DbError{Message: guardJSONError(text, bad)}
	}
	if predictions && !result.IsObject() {
		var kind string
		if result.IsList() {
			kind = "sequence"
		} else if result.IsNull() {
			kind = "unit value"
		} else if result.AsString() != nil {
			kind = "string " + result.Encode()
		} else if result.AsBool() != nil {
			kind = "boolean `" + result.Encode() + "`"
		} else if evalInteger(result) {
			kind = "integer `" + result.Encode() + "`"
		} else {
			kind = "floating point `" + result.Encode() + "`"
		}
		var at int
		if result.IsList() {
			at = 1
		} else {
			at = len(result.Encode())
		}
		line := 1
		col := at
		for _, c := range []byte(text) {
			if c == 10 {
				line++
				col = at
			} else if c == 13 || c == 32 || c == 9 {
				col++
			} else {
				break
			}
		}
		return jsonx.Value{}, DbError{Message: "invalid type: " + kind + ", expected a map at line " + strconv.Itoa(line) + " column " + strconv.Itoa(col)}
	}
	return result, nil
}

func routingRun(h *Host, opts RoutingOptions) (string, error) {
	bytesValue, err := devBytes(h, opts.Skill)
	if err != nil {
		failure := err.(DbError)
		return "", DbError{Message: "cannot read " + failure.Message}
	}
	spec, err := routingJSON(h, opts.Cases, false)
	if err != nil {
		failure := err.(DbError)
		return "", DbError{Message: "cannot read cases " + opts.Cases + ": " + failure.Message}
	}
	cases, err := routingCases(spec, opts.Only)
	if err != nil {
		return "", err
	}
	digest := hex.EncodeToString(rt.SHA256(bytesValue))
	if opts.Dry || opts.Predictions == nil {
		text := rt.Lossy(bytesValue)
		return routingPreview(cases, text, digest, boardDisplay(spec, "context", ""), opts.JSON), nil
	}
	preds, err := routingJSON(h, rt.Or(opts.Predictions, ""), true)
	if err != nil {
		failure := err.(DbError)
		return "", DbError{Message: "invalid predictions JSON: " + failure.Message}
	}
	report := routingScore(h, cases, preds, digest)
	body := prettyJSON(jsonx.Encode(report)) + "\n"
	if opts.Out != nil {
		if err := setupWrite(h, *opts.Out, body); err != nil {
			return "", err
		}
	}
	if opts.JSON {
		return body, nil
	}
	s := report.Scores
	return "route " + strconv.Itoa(s.Route) + "/" + strconv.Itoa(s.Cases) + "  size " + strconv.Itoa(s.Size) + "/" + strconv.Itoa(s.Cases) + "  both " + strconv.Itoa(s.Both) + "/" + strconv.Itoa(s.Cases) + "\n", nil
}

func evalRoutingCLI(h *Host, args []string) (byte, error) {
	found := routingOptions(args, devRoot(h, nil))
	if found == nil {
		if err := h.Stdio.Write([]byte("Usage: dmb eval-routing [SKILL.md] [--cases evals/routing/cases.json] [--only ID ...] [--dry-run] [--predictions FILE] [--out FILE] [--json]\n")); err != nil {
			return 0, err
		}
		return 0, nil
	}
	opts := *found
	body, err := routingRun(h, opts)
	if err != nil {
		failure := err.(DbError)
		h.Stdio.Eprintln("eval-routing: " + failure.Message)
		return 1, nil
	}
	if err := h.Stdio.Write([]byte(body)); err != nil {
		return 0, err
	}
	return 0, nil
}
