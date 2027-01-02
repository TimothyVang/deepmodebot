package dmb

import (
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type OverlapPr struct {
	Number int
	Title  string
	Author string
	Files  []string
}

type OverlapPair struct {
	PrA      int      `json:"pr_a,required"`
	PrB      int      `json:"pr_b,required"`
	Files    []string `json:"files,required"`
	Severity string   `json:"severity,required"`
}

type OverlapSeverity struct {
	High   int `json:"high"`
	Medium int `json:"medium"`
	Low    int `json:"low"`
}

type OverlapOutput struct {
	Engine         string          `json:"engine"`
	OpenPrs        int             `json:"open_prs,required"`
	Overlaps       []OverlapPair   `json:"overlaps"`
	SeverityMatrix OverlapSeverity `json:"severity_matrix"`
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *OverlapOutput) SetDefaults() {
	v.Engine = "blood"
	v.SeverityMatrix = OverlapSeverity{}
}

func overlapLevel(files []string) string {
	if len(files) >= 5 {
		return "high"
	}
	for _, path := range files {
		parts := rt.Split(rt.AsciiLower(path), "/")
		if ciIn([]string{"cargo.toml", "cargo.lock", "package.json", "package-lock.json", "bun.lock", "go.mod", "go.sum", "pyproject.toml"}, parts[len(parts)-1]) {
			if len(files) >= 2 {
				return "high"
			}
			return "medium"
		}
	}
	if len(files) >= 2 {
		return "medium"
	}
	return "low"
}

func overlapPair(mine rt.Set[string], left, right OverlapPr, out *OverlapOutput) {
	var seen rt.Set[string]
	var files []string
	for _, file := range right.Files {
		if mine.Has(file) && seen.Insert(file) {
			files = append(files, file)
		}
	}
	if len(files) == 0 {
		return
	}
	rt.Sort(files)
	severity := overlapLevel(files)
	switch severity {
	case "high":
		out.SeverityMatrix.High++
	case "medium":
		out.SeverityMatrix.Medium++
	default:
		out.SeverityMatrix.Low++
	}
	a := left.Number
	b := right.Number
	out.Overlaps = append(out.Overlaps, OverlapPair{PrA: min(a, b), PrB: max(a, b), Files: files, Severity: severity})
}

func overlapCompute(prs []OverlapPr) OverlapOutput {
	out := OverlapOutput{OpenPrs: len(prs), Engine: runtimeName, SeverityMatrix: OverlapSeverity{}}
	for i := range len(prs) {
		var mine rt.Set[string]
		for _, file := range prs[i].Files {
			mine.Insert(file)
		}
		end := len(prs)
		for j := i + 1; j < end; j++ {
			overlapPair(mine, prs[i], prs[j], &out)
		}
	}
	slices.SortStableFunc(out.Overlaps, func(a OverlapPair, b OverlapPair) int {
		if a.PrA != b.PrA {
			if a.PrA < b.PrA {
				return -1
			}
			return 1
		}
		if a.PrB < b.PrB {
			return -1
		}
		if a.PrB > b.PrB {
			return 1
		}
		return 0
	})
	return out
}

func overlapPairsText(out OverlapOutput) string {
	var text strings.Builder
	text.WriteString("dmb-net pr-overlap: " + strconv.Itoa(out.OpenPrs) + " open PR(s), " + strconv.Itoa(len(out.Overlaps)) + " overlap pair(s)\n")
	for _, pair := range out.Overlaps {
		text.WriteString("  PR #" + strconv.Itoa(pair.PrA) + " <-> PR #" + strconv.Itoa(pair.PrB) + " [" + pair.Severity + "]: " + strings.Join(pair.Files, ", ") + "\n")
	}
	return text.String()
}

func overlapRepo(raw string) (string, error) {
	text := rt.Trim(raw)
	i := 0
	end := len(text)
	for i < end && text[i] == 47 {
		i++
	}
	for end > i && text[end-1] == 47 {
		end--
	}
	repo := text[i:end]
	if !strings.Contains(repo, "/") {
		return "", UsageError{Message: "provide --repo owner/name (invalid repo slug)"}
	}
	if !repoValidName(repo) {
		return "", UsageError{Message: "invalid repo slug " + jsonx.Encode(raw)}
	}
	for _, part := range rt.Split(repo, "/") {
		if part == "." || part == ".." || strings.HasPrefix(part, "-") {
			return "", UsageError{Message: "invalid repo slug " + jsonx.Encode(raw)}
		}
	}
	return repo, nil
}

func overlapGh(h *Host, args []string, input, label string) (string, error) {
	found := doctorTool(h, "gh")
	if found == nil {
		return "", UsageError{Message: "GitHub CLI `gh` not found on PATH"}
	}
	exe := *found
	cmd, err := ompCommand(h, exe, args)
	if err != nil {
		return "", err
	}
	opts := sys.SpawnOptions{Stdin: sys.StdinPipe, Stdout: sys.Capture, Stderr: sys.Capture, OwnGroup: true, ResetSigpipe: true}
	child, err := h.Process.Spawn(cmd, opts)
	if err != nil {
		failure := err.(sys.IoError)
		return "", UsageError{Message: label + " failed: " + gateMapError(failure.Kind)}
	}
	out := []byte(nil)
	errValue := []byte(nil)
	if err := routePump(h, child, input, h.Clock.Now()+25000000000, &out, &errValue, false, math.MaxInt); err != nil {
		failure := err.(sys.IoError)
		child.Abort()
		if failure.Kind == sys.TimedOut {
			return "", UsageError{Message: label + " failed: timed out after 25s"}
		}
		return "", UsageError{Message: label + " failed: " + gateMapError(failure.Kind)}
	}
	status, err := child.CloseExit()
	if err != nil {
		return "", UsageError{Message: label + " failed: cannot wait"}
	}
	if status != sys.ExitCode(0) {
		detail := rt.Trim(rt.Lossy(errValue))
		if detail == "" && status.Exited() {
			detail = "exit status " + strconv.Itoa(int(status.Number))
		}
		return "", UsageError{Message: label + " failed: " + detail}
	}
	return rt.Lossy(out), nil
}

func overlapReadPrs(data jsonx.Value, api bool) ([]OverlapPr, error) {
	var label string
	if api {
		label = "failed to decode pulls JSON"
	} else {
		label = "failed to parse gh pr list JSON"
	}
	if !data.IsList() {
		return nil, UsageError{Message: label + ": expected array"}
	}
	items := data.Items()
	var prs []OverlapPr
	for i := range len(items) {
		var item jsonx.Value = items[i]
		v, _ := item.Get("number")
		found := v.AsInt()
		if found == nil {
			return nil, UsageError{Message: label + ": expected number"}
		}
		number := *found
		var v2 string
		if api {
			v2 = "user"
		} else {
			v2 = "author"
		}
		user, _ := item.Get(v2)
		pr := OverlapPr{Number: number, Title: rt.Or(hookString(item, "title"), ""), Author: rt.Or(hookString(user, "login"), "")}
		if !api {
			v3, v4 := item.Get("files")
			if result := rt.TryOK(v3, v4, rt.NotFound{}); result.Err == nil {
				if !result.Value.IsList() {
					return nil, UsageError{Message: label + ": expected files array"}
				}
				paths := result.Value.Items()
				for j := range len(paths) {
					pr.Files = append(pr.Files, rt.Or(hookString(paths[j], "path"), ""))
				}
			}
		}
		prs = append(prs, pr)
	}
	return prs, nil
}

func overlapPrs(h *Host, repo string) ([]OverlapPr, error) {
	args := []string{"pr", "list", "--state", "open", "--limit", "50", "--json", "number,title,author,files"}
	if !(repo == "") {
		args = append(args, "--repo")
		v, err := overlapRepo(repo)
		if err != nil {
			return nil, err
		}
		args = append(args, v)
	}
	raw, err := overlapGh(h, args, "", "gh pr list")
	if err != nil {
		return nil, err
	}
	data, err := jsonx.Parse(raw)
	if err != nil {
		bad := err.(jsonx.Bad)
		return nil, UsageError{Message: "failed to parse gh pr list JSON: " + guardJSONError(raw, bad)}
	}
	v, err := overlapReadPrs(data, false)
	if err != nil {
		return nil, err
	}
	return v, nil
}

func overlapAPI(h *Host, base, raw string) ([]OverlapPr, error) {
	repo, err := overlapRepo(raw)
	if err != nil {
		return nil, err
	}
	path := "/repos/" + repo + "/pulls"
	v, err := repoGetJSON(h, base, path+"?state=open&per_page=50")
	if err != nil {
		return nil, err
	}
	prs, err := overlapReadPrs(v, true)
	if err != nil {
		return nil, err
	}
	deadline := h.Clock.Now() + 30000000000
	i := 0
	for i < len(prs) {
		var requests []RepoRequest
		end := min(i+4, len(prs))
		for idx := i; idx < end; idx++ {
			v2, err := repoGetPrepare(h, base, path+"/"+strconv.Itoa(prs[idx].Number)+"/files?per_page=100")
			if err != nil {
				return nil, err
			}
			requests = append(requests, v2)
		}
		batch := rt.ParMap(h.Tasks, requests, func(req RepoRequest) rt.Result[jsonx.Value, error] { return rt.Try(repoGetExecute(h, req)) })
		if h.Clock.Now() >= deadline {
			return nil, UsageError{Message: "PR files fetch timed out after 30s"}
		}
		for _, response := range batch {
			number := prs[i].Number
			var data jsonx.Value
			if response.Err == nil {
				data = response.Value
			} else {
				errValue := response.Err.(UsageError)
				return nil, errValue
			}
			if !data.IsList() {
				return nil, UsageError{Message: "failed to decode PR #" + strconv.Itoa(number) + " files JSON: expected array"}
			}
			items := data.Items()
			for j := range len(items) {
				file := rt.Or(hookString(items[j], "filename"), "")
				if !(file == "") {
					prs[i].Files = append(prs[i].Files, file)
				}
			}
			i++
		}
	}
	return prs, nil
}

func overlapNet(h *Host, args []string) (string, error) {
	opts, err := netFlags(args, []string{"repo", "api-base"}, []string{"json"})
	if err != nil {
		return "", err
	}
	if opts.Has("help") {
		return "Usage: dmb-net pr-overlap [--repo owner/name] [--json] [--api-base URL]\n", nil
	}
	repo, _ := opts.Get("repo")
	base, _ := opts.Get("api-base")
	var prs []OverlapPr
	if !(base == "") {
		v, err := overlapAPI(h, base, repo)
		if err != nil {
			return "", err
		}
		prs = v
	} else if doctorTool(h, "gh") != nil {
		v, err := overlapPrs(h, repo)
		if err != nil {
			return "", err
		}
		prs = v
	} else if !(repo == "") {
		v, err := overlapAPI(h, "https://api.github.com", repo)
		if err != nil {
			return "", err
		}
		prs = v
	} else {
		return "", UsageError{Message: "gh CLI not found; install gh or pass --repo owner/name"}
	}
	out := overlapCompute(prs)
	v, _ := opts.Get("json")
	if v == "true" {
		return prettyJSON(jsonx.Encode(out)) + "\n", nil
	}
	return overlapPairsText(out), nil
}

func overlapNetCLI(h *Host, args []string) (byte, error) {
	text, err := overlapNet(h, args)
	if err != nil {
		failure := err.(UsageError)
		h.Stdio.Eprintln("dmb-net pr-overlap: " + failure.Message)
		return 1, nil
	}
	if err := h.Stdio.Write([]byte(text)); err != nil {
		return 0, err
	}
	return 0, nil
}
