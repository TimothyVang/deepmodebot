package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

const defaultArxivAPI string = "https://export.arxiv.org/api/query"

const fpTimeout string = "arxiv fetch timed out after 20s"

const fpHelp string = "Usage: dmb-net fetch-papers [--ids 2106.06981,2301.05062] [--query \"reinforcement learning\"] [--sources openalex,arxiv,...] [--university \"MIT\"] [--peer-reviewed] [--since 2024] [--limit 10] [--json] [--api-base https://export.arxiv.org/api/query]\n"

func fpURL(base string, ids, query string, limit int) string {
	v, ok := rt.Find(base, "#")
	if !ok {
		v = len(base)
	}
	url := base[:v]
	if !strings.Contains(url, "?") {
		url += "?"
	} else if !strings.HasSuffix(url, "?") {
		url += "&"
	}
	if !(ids == "") {
		url += ("id_list=" + trendingForm(ids) + "&")
	}
	if !(query == "") {
		url += ("search_query=" + trendingForm(query) + "&")
	}
	url += ("max_results=" + strconv.Itoa(limit))
	return url
}

func fpUrls(base string, csv, query string, limit int) ([]string, error) {
	ids := trendingCsv(csv)
	var urls []string
	start := 0
	for start < len(ids) {
		end := min(start+10, len(ids))
		urls = append(urls, fpURL(base, strings.Join(slices.Clone(ids[start:end]), ","), "", limit))
		start = end
	}
	if !(rt.Trim(query) == "") {
		urls = append(urls, fpURL(base, "", rt.Trim(query), limit))
	}
	if len(urls) == 0 {
		return nil, UsageError{Message: "provide --ids or --query"}
	}
	return urls, nil
}

func fpRequest(h *Host, url string, timeoutMs int) ([]ArxivPaper, error) {
	status, text, err := netGet(h, url, 8388608, timeoutMs)
	if err != nil {
		failure := err.(UsageError)
		return nil, UsageError{Message: "arxiv request failed: " + failure.Message}
	}
	if status != 200 {
		return nil, UsageError{Message: "arxiv status " + strconv.Itoa(int(status))}
	}
	v, err := fpParse(text)
	if err != nil {
		return nil, err
	}
	return v, nil
}

func fpTimedRequest(h *Host, url string, deadline int) ([]ArxivPaper, error) {
	now := h.Clock.Now()
	if now >= deadline {
		return nil, UsageError{Message: fpTimeout}
	}
	budget := min(18000, (deadline-now+999999)/1000000)
	papers, err := fpRequest(h, url, budget)
	if err != nil {
		failure := err.(UsageError)
		if h.Clock.Now() >= deadline {
			return nil, UsageError{Message: fpTimeout}
		}
		return nil, UsageError{Message: failure.Message}
	}
	if h.Clock.Now() >= deadline {
		return nil, UsageError{Message: fpTimeout}
	}
	return papers, nil
}

func fpParallelRequest(h *Host, url string, deadline int, env sys.EnvMap) ([]ArxivPaper, error) {
	{
		h := h.Clone()
		h.Env = sys.EnvOf(env)
		v, err := fpTimedRequest(h, url, deadline)
		if err != nil {
			return nil, err
		}
		return v, nil
	}
}

func fpFetch(h *Host, urls []string) ([]ArxivPaper, error) {
	deadline := h.Clock.Now() + 20000000000
	if len(urls) == 1 {
		v, err := fpTimedRequest(h, urls[0], deadline)
		if err != nil {
			return nil, err
		}
		return v, nil
	}
	var seen rt.Set[string]
	var papers []ArxivPaper
	env := h.Env.Snapshot()
	start := 0
	for start < len(urls) {
		end := min(start+4, len(urls))
		jobs := slices.Clone(urls[start:end])
		pages := rt.ParMap(h.Tasks, jobs, func(url string) rt.Result[[]ArxivPaper, error] {
			return rt.Try(fpParallelRequest(h, url, deadline, env))
		})
		for _, page := range pages {
			var rows []ArxivPaper
			if page.Err == nil {
				rows = page.Value
			} else {
				errValue := page.Err.(UsageError)
				return nil, UsageError{Message: errValue.Message}
			}
			for _, paper := range rows {
				if seen.Insert(paper.ID) {
					papers = append(papers, rt.Clone(paper))
				}
			}
		}
		start = end
	}
	return papers, nil
}

func fpHit(p ArxivPaper) jsonx.Value {
	return rhHit(RhHit{
		Source:       "arxiv",
		ID:           "arxiv:" + p.ID,
		Title:        p.Title,
		Authors:      slices.Clone(p.Authors),
		Venue:        strings.Join(p.Categories, ", "),
		Year:         rhYearFromStr(p.Date),
		Published:    p.Date,
		URL:          "https://arxiv.org/abs/" + p.ID,
		PdfURL:       p.PdfURL,
		PeerReviewed: new(false),
		EvidenceHint: "preprint",
		Summary:      p.Summary,
		CodeUrls:     slices.Clone(p.CodeUrls),
	})
}

func rhArxiv(h *Host, url, query string, limit, timeoutMs int) ([]jsonx.Value, error) {
	base, err := netValidateEgressURL(h, url)
	if err != nil {
		return nil, err
	}
	urls, err := fpUrls(base, "", query, limit)
	if err != nil {
		return nil, err
	}
	var hits []jsonx.Value
	v, err := fpRequest(h, urls[0], timeoutMs)
	if err != nil {
		return nil, err
	}
	for _, paper := range v {
		hits = append(hits, fpHit(paper))
	}
	return hits, nil
}

func fpJSON(p ArxivPaper) jsonx.Value {
	fields := []rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "id", B: cockpitStr(p.ID)}, rt.Tuple2[string, jsonx.Value]{A: "date", B: cockpitStr(p.Date)}}
	if !(p.Published == "") {
		fields = append(fields, rt.Tuple2[string, jsonx.Value]{A: "published", B: cockpitStr(p.Published)})
	}
	fields = append(fields, rt.Tuple2[string, jsonx.Value]{A: "title", B: cockpitStr(p.Title)})
	fields = append(fields, rt.Tuple2[string, jsonx.Value]{A: "authors", B: modelList(p.Authors)})
	if !(len(p.Categories) == 0) {
		fields = append(fields, rt.Tuple2[string, jsonx.Value]{A: "categories", B: modelList(p.Categories)})
	}
	if !(p.PdfURL == "") {
		fields = append(fields, rt.Tuple2[string, jsonx.Value]{A: "pdf_url", B: cockpitStr(p.PdfURL)})
	}
	if !(len(p.CodeUrls) == 0) {
		fields = append(fields, rt.Tuple2[string, jsonx.Value]{A: "code_urls", B: modelList(p.CodeUrls)})
	}
	fields = append(fields, rt.Tuple2[string, jsonx.Value]{A: "summary", B: cockpitStr(p.Summary)})
	v, err := jsonx.Parse(outcomeJudgeObject(fields))
	if err != nil {
		v = jsonx.Value{}
	}
	return v
}

type ArxivOutput struct {
	Engine string        `json:"engine"`
	Count  int           `json:"count,required"`
	Papers []jsonx.Value `json:"papers,required"`
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *ArxivOutput) SetDefaults() {
	v.Engine = "blood"
}

func fpRender(papers []ArxivPaper, json bool) string {
	if json {
		var rows []jsonx.Value
		for _, p := range papers {
			rows = append(rows, fpJSON(p))
		}
		data := ArxivOutput{Count: len(papers), Papers: rows, Engine: runtimeName}
		return prettyJSON(jsonx.Encode(data)) + "\n"
	}
	var text strings.Builder
	text.WriteString("dmb-net fetch-papers: " + strconv.Itoa(len(papers)) + " paper(s)\n")
	for _, p := range papers {
		authors := strings.Join(p.Authors, ", ")
		text.WriteString("  [" + p.ID + "] (" + p.Date + ") " + p.Title + " — " + authors + "\n")
	}
	return text.String()
}

func fetchPapersCLI(h *Host, args []string) (string, error) {
	for _, arg := range args {
		if ciIn([]string{"--sources", "--preset", "--university", "--peer-reviewed", "--since"}, rt.Split(arg, "=")[0]) {
			v, err := researchExecute(h, args, false)
			if err != nil {
				return "", err
			}
			return v, nil
		}
	}
	opts, err := netFlags(args, []string{"ids", "query", "limit", "api-base"}, []string{"json"})
	if err != nil {
		return "", err
	}
	if optionValue(opts, "help") == "true" {
		return fpHelp, nil
	}
	ids := optionValue(opts, "ids")
	query := optionValue(opts, "query")
	raw, ok := opts.Get("limit")
	if !ok {
		raw = "10"
	}
	limit, err := rt.ParseCount(raw)
	if err != nil {
		return "", UsageError{Message: "invalid integer value " + simDebug(raw) + " for flag --limit"}
	}
	if limit == 0 {
		return "", UsageError{Message: "limit must be >= 1"}
	}
	if rt.Trim(ids) == "" && rt.Trim(query) == "" {
		return "", UsageError{Message: "provide --ids or --query"}
	}
	v, ok2 := opts.Get("api-base")
	if !ok2 {
		v = defaultArxivAPI
	}
	base, err := netValidateEgressURL(h, v)
	if err != nil {
		return "", err
	}
	v2, err := fpUrls(base, ids, query, limit)
	if err != nil {
		return "", err
	}
	v3, err := fpFetch(h, v2)
	if err != nil {
		return "", err
	}
	return fpRender(v3, optionValue(opts, "json") == "true"), nil
}
