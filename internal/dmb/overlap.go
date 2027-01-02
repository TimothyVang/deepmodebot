package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

const overlapHelp string = `Usage:
dmb pr-overlap --repo OWNER/NAME [--json] [--api-base URL]
dmb pr-overlap check --repo OWNER/NAME --files a,b,dir/ [--exclude-pr N] [--exclude-issue N] [--json]
dmb pr-overlap claims --repo OWNER/NAME [--json]
dmb pr-overlap comment --repo OWNER/NAME --pr N
`

type OverlapOptions struct {
	Repo         string
	Files        []string
	ExcludePr    *int
	ExcludeIssue *int
	Pr           *int
	JSON         bool
}

type OverlapIssue struct {
	Author  string   `json:"author,required"`
	Expires string   `json:"expires,required"`
	Files   []string `json:"files,required"`
	Issue   int      `json:"issue,required"`
	Kind    string   `json:"kind"`
	Plan    string   `json:"plan,required"`
	Title   string   `json:"title,required"`
	URL     string   `json:"url,required"`
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *OverlapIssue) SetDefaults() {
	v.Kind = "comment"
}

type OverlapHit struct {
	Kind        string   `json:"kind,required"`
	Number      int      `json:"number,required"`
	Title       string   `json:"title,required"`
	Author      string   `json:"author,required"`
	URL         string   `json:"url,required"`
	Overlapping []string `json:"overlapping,required"`
}

func overlapOptions(args []string) OverlapOptions {
	opts := OverlapOptions{}
	i := 1
	for i < len(args) {
		key := args[i]
		i++
		if key == "--json" {
			opts.JSON = true
			continue
		}
		if !ciIn([]string{"--repo", "--files", "--exclude-pr", "--exclude-issue", "--pr"}, key) || i == len(args) {
			continue
		}
		value := args[i]
		i++
		if key == "--repo" {
			opts.Repo = value
			continue
		}
		if key == "--files" {
			opts.Files = overlapPaths(value)
			continue
		}
		n := 0
		for n < len(value) && value[n] == 35 {
			n++
		}
		number := rt.Try(rt.ParseCount(value[n:len(value)])).Option()
		if key == "--exclude-pr" {
			opts.ExcludePr = number
		} else if key == "--exclude-issue" {
			opts.ExcludeIssue = number
		} else {
			opts.Pr = number
		}
	}
	return opts
}

func overlapFetchClaims(h *Host, repo, today string) ([]OverlapIssue, error) {
	issues, err := repoGhPages(h, "repos/"+repo+"/issues?state=open&labels=help%20wanted&per_page=100")
	if err != nil {
		return nil, err
	}
	var out []OverlapIssue
	for _, item := range issues {
		v, v2 := item.Get("pull_request")
		if rt.TryOK(v, v2, rt.NotFound{}).Err == nil {
			continue
		}
		v3, _ := item.Get("number")
		issue := rt.Or(v3.AsInt(), 0)
		comments, err := repoGhPages(h, "repos/"+repo+"/issues/"+strconv.Itoa(issue)+"/comments?per_page=100")
		if err != nil {
			continue
		}
		for _, claim := range overlapClaims(comments, today) {
			out = append(out, OverlapIssue{
				Issue:   issue,
				Title:   rt.Or(hookString(item, "title"), ""),
				URL:     rt.Or(hookString(item, "html_url"), ""),
				Author:  claim.Author,
				Expires: claim.Expires,
				Plan:    claim.Plan,
				Files:   slices.Clone(claim.Files),
				Kind:    "comment",
			})
		}
	}
	return out, nil
}

func overlapHits(opts OverlapOptions, prs []OverlapPr, claims []OverlapIssue, current *int) []OverlapHit {
	files := slices.Clone(opts.Files)
	if current != nil {
		files = []string{}
		for _, pr := range prs {
			if pr.Number == *current {
				files = slices.Clone(pr.Files)
				break
			}
		}
	}
	var hits []OverlapHit
	for _, pr := range prs {
		if rt.Equal(current, new(pr.Number)) || rt.Equal(opts.ExcludePr, new(pr.Number)) {
			continue
		}
		overlapping := overlapShared(files, pr.Files)
		if !(len(overlapping) == 0) {
			hits = append(hits, OverlapHit{
				Kind:        "pr",
				Number:      pr.Number,
				Title:       pr.Title,
				Author:      pr.Author,
				URL:         "https://github.com/" + opts.Repo + "/pull/" + strconv.Itoa(pr.Number),
				Overlapping: overlapping,
			})
		}
	}
	for _, claim := range claims {
		if rt.Equal(opts.ExcludeIssue, new(claim.Issue)) {
			continue
		}
		overlapping := overlapShared(files, claim.Files)
		if !(len(overlapping) == 0) {
			hits = append(hits, OverlapHit{Kind: "issue", Number: claim.Issue, Title: claim.Title, Author: claim.Author, URL: claim.URL, Overlapping: overlapping})
		}
	}
	return hits
}

func overlapEscape(text string) string {
	return rt.Replace(rt.Replace(rt.Replace(simWs(text), "|", "\\|"), "<", "&lt;"), ">", "&gt;")
}

func overlapComment(num int, hits []OverlapHit) string {
	var text strings.Builder
	text.WriteString(overlapMarker + "\n### Overlap check for #" + strconv.Itoa(num) + "\n\n")
	if len(hits) == 0 {
		text.WriteString("No overlap now: no other open PR or active claim touches these files.\n")
	} else {
		text.WriteString("This PR touches files that other open work also touches. Coordinate with the people below before going further.\n\n")
		text.WriteString("| Kind | # | Title | Author | Overlapping paths |\n| --- | --- | --- | --- | --- |\n")
		for _, hit := range hits {
			var kind string
			if hit.Kind == "pr" {
				kind = "PR"
			} else {
				kind = "Claim"
			}
			var shown []string
			for _, path := range hit.Overlapping {
				if len(shown) == 20 {
					break
				}
				name := overlapEscape(rt.Replace(path, "`", ""))
				shown = append(shown, "`"+name+"`")
			}
			paths := strings.Join(shown, ", ")
			if len(hit.Overlapping) > 20 {
				paths += (" (+" + strconv.Itoa(len(hit.Overlapping)-20) + " more)")
			}
			text.WriteString("| " + kind + " | [#" + strconv.Itoa(hit.Number) + "](" + hit.URL + ") | " + overlapEscape(hit.Title) + " | @" + hit.Author + " | " + paths + " |\n")
		}
	}
	text.WriteString("\n<sub>Updated by dmb pr-overlap.</sub>\n")
	return text.String()
}

func overlapExisting(comments []jsonx.Value) *int {
	for _, item := range comments {
		if strings.Contains(rt.Or(hookString(item, "body"), ""), overlapMarker) {
			v, _ := item.Get("id")
			found := v.AsInt()
			if found == nil {
				continue
			}
			id := *found
			return new(id)
		}
	}
	return nil
}

func overlapPost(h *Host, repo string, num int, hits []OverlapHit) (string, error) {
	endpoint := "repos/" + repo + "/issues/" + strconv.Itoa(num) + "/comments"
	v, _ := repoGhPages(h, endpoint+"?per_page=100")
	existing := overlapExisting(v)
	if existing == nil && len(hits) == 0 {
		return "No overlap for #" + strconv.Itoa(num) + "; nothing posted.\n", nil
	}
	method := "POST"
	action := "Posted overlap comment"
	if existing != nil {
		method = "PATCH"
		endpoint = "repos/" + repo + "/issues/comments/" + strconv.Itoa(*existing)
		action = "Updated overlap comment " + strconv.Itoa(*existing)
	}
	payload := "{\"body\":" + jsonx.Encode(overlapComment(num, hits)) + "}"
	if _, err := overlapGh(h, []string{"api", "--method", method, endpoint, "--input", "-"}, payload, "pr-overlap comment"); err != nil {
		return "", err
	}
	return action + " on #" + strconv.Itoa(num) + " (" + strconv.Itoa(len(hits)) + " overlap(s)).\n", nil
}

func overlapRun(h *Host, mode string, opts OverlapOptions) (string, byte, error) {
	repo := opts.Repo
	today := repoToday(h)
	if mode == "claims" {
		claims, err := overlapFetchClaims(h, repo, today)
		if err != nil {
			return "", 0, err
		}
		if opts.JSON {
			return prettyJSON(jsonx.Encode(claims)) + "\n", 0, nil
		}
		if len(claims) == 0 {
			return "No active claims.\n", 0, nil
		}
		var text strings.Builder
		for _, claim := range claims {
			text.WriteString("#" + strconv.Itoa(claim.Issue) + " @" + claim.Author + " (expires " + claim.Expires + ") — " + claim.Title + "\n")
		}
		return text.String(), 0, nil
	}
	var current *int
	if mode == "comment" {
		if opts.Pr == nil {
			return "", 0, UsageError{Message: "--pr N is required"}
		}
		current = opts.Pr
	} else if len(opts.Files) == 0 {
		return "", 0, UsageError{Message: "--files is empty"}
	}
	prs, err := overlapPrs(h, repo)
	if err != nil {
		return "", 0, err
	}
	claims, _ := overlapFetchClaims(h, repo, today)
	hits := overlapHits(opts, prs, claims, current)
	if current != nil {
		num := *current
		v, err := overlapPost(h, repo, num, hits)
		if err != nil {
			return "", 0, err
		}
		return v, 0, nil
	}
	var code byte
	if len(hits) == 0 {
		code = 0
	} else {
		code = 3
	}
	if opts.JSON {
		return prettyJSON(jsonx.Encode(hits)) + "\n", code, nil
	}
	if len(hits) == 0 {
		return "No overlap: no open PR or active claim touches " + strings.Join(opts.Files, ", ") + "\n", 0, nil
	}
	var text strings.Builder
	for _, hit := range hits {
		text.WriteString(hit.Kind + " #" + strconv.Itoa(hit.Number) + " @" + hit.Author + " — " + strings.Join(hit.Overlapping, ", ") + " (" + hit.URL + ")\n")
	}
	return text.String(), code, nil
}

func overlapCLI(h *Host, args []string) (byte, error) {
	mode, ok := rt.At(args, 0)
	if !ok {
		mode = "help"
	}
	if ciIn([]string{"-h", "--help", "help"}, mode) {
		if err := h.Stdio.Write([]byte(overlapHelp)); err != nil {
			return 0, err
		}
		return 0, nil
	}
	if !ciIn([]string{"check", "comment", "claims"}, mode) {
		v, err := overlapNetCLI(h, args)
		if err != nil {
			return 0, err
		}
		return v, nil
	}
	opts := overlapOptions(args)
	if !repoValidName(opts.Repo) {
		h.Stdio.Eprintln("pr-overlap: --repo must be owner/name, got " + jsonx.Encode(opts.Repo))
		return 2, nil
	}
	text, code, err := overlapRun(h, mode, opts)
	if err != nil {
		failure := err.(UsageError)
		if strings.HasPrefix(failure.Message, "pr-overlap comment failed:") {
			h.Stdio.Eprintln(failure.Message)
		} else {
			h.Stdio.Eprintln("pr-overlap " + mode + ": " + failure.Message)
		}
		return 2, nil
	}
	if err := h.Stdio.Write([]byte(text)); err != nil {
		return 0, err
	}
	return code, nil
}
