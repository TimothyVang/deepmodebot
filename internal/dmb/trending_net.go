package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

const trendingAPI string = "https://api.github.com"

const trendingDefault string = "deep-learning,reinforcement-learning,rust"

type TrendingResponse struct {
	Engine string        `json:"engine"`
	Count  int           `json:"count"`
	Errors []string      `json:"errors"`
	Repos  []jsonx.Value `json:"repos"`
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *TrendingResponse) SetDefaults() {
	v.Engine = "blood"
}

type TrendingQuery struct{ Label, Query string }

type TrendingRequest struct {
	Base    string
	Topics  []string
	Orgs    []string
	Queries []TrendingQuery
	Limit   int
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *TrendingRequest) SetDefaults() {
	v.Base = trendingAPI
	v.Limit = 5
}

func trendingCsv(raw string) []string {
	var out []string
	for _, part := range rt.Split(raw, ",") {
		term := rt.Trim(part)
		if !(term == "") {
			out = append(out, term)
		}
	}
	return out
}

func trendingOrg(raw string) string {
	name := rt.Trim(raw)
	for _, prefixValue := range []string{"https://github.com/orgs/", "https://github.com/", "orgs/"} {
		v, v2 := strings.CutPrefix(name, prefixValue)
		if result := rt.TryOK(v, v2, rt.NotFound{}); result.Err == nil {
			name = result.Value
		}
	}
	return rt.Trim(rt.Split(name, "/")[0])
}

func trendingForm(query string) string {
	hexValue := "0123456789ABCDEF"
	bytesValue := []byte(nil)
	for _, b := range []byte(query) {
		if rt.IsASCIIAlpha(b) || b >= 48 && b <= 57 || b == 42 || b == 45 || b == 46 || b == 95 {
			bytesValue = append(bytesValue, b)
		} else if b == 32 {
			bytesValue = append(bytesValue, 43)
		} else {
			bytesValue = append(bytesValue, 37)
			bytesValue = append(bytesValue, hexValue[int(b)/16])
			bytesValue = append(bytesValue, hexValue[int(b)%16])
		}
	}
	return rt.Lossy(bytesValue)
}

func trendingStars(row jsonx.Value) int64 {
	v, _ := row.Get("stargazers_count")
	return rt.Or(v.AsInt64(), 0)
}

func trendingNetItem(row jsonx.Value, topic, foundBy string) (jsonx.Value, error) {
	found := hookString(row, "full_name")
	if found == nil {
		return jsonx.Value{}, UsageError{Message: "missing full_name"}
	}
	name := *found
	var obj rt.Map[string, jsonx.Value]
	obj.Insert("full_name", cockpitStr(name))
	v, v2 := row.Get("id")
	if result := rt.TryOK(v, v2, rt.NotFound{}); result.Err == nil && result.Value.AsInt64() != nil {
		obj.Insert("id", result.Value)
	}
	v3, err := jsonx.Parse(strconv.FormatInt(trendingStars(row), 10))
	if err != nil {
		v3 = jsonx.Value{}
	}
	obj.Insert("stargazers_count", v3)
	for _, field := range []string{"language", "description", "html_url", "created_at", "pushed_at"} {
		value := rt.Or(hookString(row, field), "")
		if (field == "created_at" || field == "pushed_at") && value == "" {
			continue
		}
		obj.Insert(field, cockpitStr(value))
	}
	if !(topic == "") {
		obj.Insert("topic", cockpitStr(topic))
	}
	if foundBy != "" {
		obj.Insert("found_by", cockpitStr(foundBy))
		obj.Insert("topics", modelList(visualStrings(row, "topics")))
	}
	return rulesObj(obj), nil
}

func trendingItemOrder(a, b jsonx.Value) int {
	x := trendingStars(a)
	y := trendingStars(b)
	if x != y {
		if x > y {
			return -1
		}
		return 1
	}
	left := boardDisplay(a, "full_name", "")
	right := boardDisplay(b, "full_name", "")
	if left == right {
		return 0
	}
	if left < right {
		return -1
	}
	return 1
}

type TrendingJob struct {
	Request RepoRequest
	Tag     string
	Label   string
	FoundBy string
}

func trendingPrepare(h *Host, req TrendingRequest, term string, org bool) (TrendingJob, error) {
	var name string
	if org {
		name = trendingOrg(term)
	} else {
		name = term
	}
	if org && name == "" {
		return TrendingJob{}, UsageError{Message: "empty org name"}
	}
	var tag string
	if org {
		tag = "org:" + name
	} else {
		tag = name
	}
	var label string
	if org {
		label = "org " + name
	} else {
		label = "topic " + name
	}
	var v string
	if org {
		v = tag + " stars:>10 archived:false"
	} else {
		v = "topic:" + tag + " stars:>100"
	}
	query := trendingForm(v)
	path := "/search/repositories?q=" + query + "&sort=stars&order=desc&per_page=" + strconv.Itoa(req.Limit)
	v2, err := repoGetPrepare(h, req.Base, path)
	if err != nil {
		return TrendingJob{}, err
	}
	return TrendingJob{Request: v2, Tag: tag, Label: label}, nil
}

func trendingPrepareAt(h *Host, req TrendingRequest, i int) (TrendingJob, error) {
	topics := len(req.Topics)
	named := topics + len(req.Orgs)
	switch {
	case i < topics:
		return trendingPrepare(h, req, req.Topics[i], false)
	case i < named:
		return trendingPrepare(h, req, req.Orgs[i-topics], true)
	default:
		query := req.Queries[i-named]
		path := "/search/repositories?q=" + trendingForm(query.Query) + "&sort=stars&order=desc&per_page=30"
		request, err := repoGetPrepare(h, req.Base, path)
		return TrendingJob{Request: request, Label: query.Label, FoundBy: query.Label}, err
	}
}

func trendingFetchOne(h *Host, job TrendingJob) ([]jsonx.Value, error) {
	label := job.Label
	data, err := repoGetExecute(h, job.Request)
	if err != nil {
		failure := err.(UsageError)
		return nil, UsageError{Message: failure.Message + " for " + label}
	}
	var items []jsonx.Value
	for _, row := range rulesRows(data, "items") {
		private, _ := row.Get("private")
		if rt.Or(private.AsBool(), false) {
			continue
		}
		v, err := trendingNetItem(row, job.Tag, job.FoundBy)
		if err != nil {
			return nil, err
		}
		items = append(items, v)
	}
	return items, nil
}

func trendingFetch(h *Host, req TrendingRequest) TrendingResponse {
	output := TrendingResponse{Engine: "blood"}
	var seen rt.Set[string]
	deadline := h.Clock.Now() + 20000000000
	total := len(req.Topics) + len(req.Orgs) + len(req.Queries)
	start := 0
	for start < total {
		if h.Clock.Now() >= deadline {
			output.Errors = append(output.Errors, "trending request timed out after 20s")
			break
		}
		var jobs []TrendingJob
		end := min(start+4, total)
		for i := start; i < end; i++ {
			job, err := trendingPrepareAt(h, req, i)
			if err != nil {
				failure := err.(UsageError)
				output.Errors = append(output.Errors, failure.Message)
				continue
			}
			jobs = append(jobs, job)
		}
		start = end
		pages := rt.ParMap(h.Tasks, jobs, func(job TrendingJob) rt.Result[[]jsonx.Value, error] { return rt.Try(trendingFetchOne(h, job)) })
		for _, page := range pages {
			var rows []jsonx.Value
			if page.Err == nil {
				rows = page.Value
			} else {
				errValue := page.Err.(UsageError)
				output.Errors = append(output.Errors, errValue.Message)
				continue
			}
			for _, row := range rows {
				key := boardDisplay(row, "full_name", "")
				if seen.Has(key) {
					continue
				}
				seen.Insert(key)
				output.Repos = append(output.Repos, row)
			}
		}
	}
	slices.SortStableFunc(output.Repos, trendingItemOrder)
	output.Count = len(output.Repos)
	rt.Sort(output.Errors)
	return output
}

func trendingShow(output TrendingResponse, count int, json bool) string {
	if json {
		return prettyJSON(jsonx.Encode(output))
	}
	lines := []string{"dmb-net trending: " + strconv.Itoa(output.Count) + " repo(s) across " + strconv.Itoa(count) + " topic(s)"}
	for _, row := range output.Repos {
		stars := strconv.FormatInt(trendingStars(row), 10)
		for len(stars) < 6 {
			stars = " " + stars
		}
		lang := padField(boardDisplay(row, "language", ""), 12)
		desc := boardDisplay(row, "description", "")
		short := firstChars(desc, 68)
		if short != desc {
			short += "..."
		}
		lines = append(lines, "  "+stars+"* | "+lang+" | "+boardDisplay(row, "full_name", "")+" — "+short)
	}
	return strings.Join(lines, "\n")
}

func trendingNetOutput(h *Host, args []string) (string, error) {
	opts, err := netFlags(args, []string{"topics", "orgs", "limit", "api-base"}, []string{"json"})
	if err != nil {
		return "", err
	}
	if optionValue(opts, "help") == "true" {
		return "Usage: dmb-net trending [--topics deep-learning,reinforcement-learning,rust] [--orgs cloudflare,vercel] [--limit 5] [--json] [--api-base https://api.github.com]", nil
	}
	raw, ok := opts.Get("limit")
	if !ok {
		raw = "5"
	}
	limit, err := rt.ParseCount(raw)
	if err != nil {
		return "", UsageError{Message: "invalid integer value " + jsonx.Encode(raw) + " for flag --limit"}
	}
	if limit == 0 {
		return "", UsageError{Message: "limit must be >= 1"}
	}
	v, _ := opts.Get("orgs")
	orgs := trendingCsv(v)
	v2, ok3 := opts.Get("topics")
	if !ok3 {
		if len(orgs) == 0 {
			v2 = trendingDefault
		} else {
			v2 = ""
		}
	}
	topics := trendingCsv(v2)
	base, ok4 := opts.Get("api-base")
	if !ok4 {
		base = trendingAPI
	}
	local := rt.AsciiLower(rt.Trim(rt.Or(h.Env.Var("DMB_ALLOW_LOCAL_API_BASE"), "")))
	if !repoBaseAllowed(base, local == "1" || local == "true") {
		return "", UsageError{Message: "unsupported GitHub API URL"}
	}
	req := TrendingRequest{Base: base, Topics: topics, Orgs: orgs, Limit: limit}
	v4 := trendingFetch(h, req)
	v5 := len(req.Topics)
	v3, _ := opts.Get("json")
	return trendingShow(v4, v5, v3 == "true"), nil
}

func trendingNetCLI(h *Host, args []string) byte {
	output, err := trendingNetOutput(h, args)
	if err != nil {
		failure := err.(UsageError)
		h.Stdio.Eprintln("dmb-net trending: " + failure.Message)
		return 1
	}
	rulesPrint(h, output)
	return 0
}
