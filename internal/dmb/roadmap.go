package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

const roadmapHeader string = "Generated from GitHub Issues by dmb sync-roadmap. Edit issues, not this file."

type RoadmapRow struct {
	Number    int
	URL       string
	Title     string
	Labels    []string
	Claimants []string
	Files     []string
	Prs       []rt.Tuple3[int, string, string]
	Section   string
}

func roadmapClosing(body string, re Pattern) []int {
	var seen rt.Set[int]
	var numbers []int
	pos := 0
	for pos < len(body) {
		found := findRule(re, body, pos)
		if found == nil {
			break
		}
		pos = found.End
		number, err := rt.ParseCount(found.Groups[1])
		if err != nil {
			continue
		}
		if seen.Insert(number) {
			numbers = append(numbers, number)
		}
	}
	rt.Sort(numbers)
	return numbers
}

func roadmapNumber(item jsonx.Value) int {
	v, _ := item.Get("number")
	return rt.Or(v.AsInt(), 0)
}

func roadmapReviews(pulls []jsonx.Value) rt.Map[int, []rt.Tuple3[int, string, string]] {
	re := compileRule(`(?i)\b(?:close[sd]?|fix(?:e[sd])?|resolve[sd]?)\s+(?:[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+)?#(\d+)\b`)
	var reviews rt.Map[int, []rt.Tuple3[int, string, string]]
	for _, pr := range pulls {
		for _, issue := range roadmapClosing(boardDisplay(pr, "body", ""), re) {
			found := reviews.Remove(issue)
			if found == nil {
				found = new([]rt.Tuple3[int, string, string]{})
			}
			row := *found
			v2 := roadmapNumber(pr)
			v3 := boardDisplay(pr, "html_url", "")
			v, _ := pr.Get("user")
			row = append(row, rt.Tuple3[int, string, string]{A: v2, B: v3, C: boardDisplay(v, "login", "")})
			reviews.Insert(issue, row)
		}
	}
	return reviews
}

func roadmapPeople(issue jsonx.Value, comments []jsonx.Value, today string) ([]string, []string) {
	var commenters rt.Set[string]
	for _, comment := range comments {
		if strings.Contains(boardDisplay(comment, "body", ""), overlapClaimMarker) {
			v, _ := comment.Get("user")
			login := boardDisplay(v, "login", "")
			commenters.Insert(rt.AsciiLower(rt.Trim(login)))
		}
	}
	var names rt.Set[string]
	var files rt.Set[string]
	for _, claim := range overlapClaims(comments, today) {
		names.Insert(claim.Author)
		for _, file := range claim.Files {
			files.Insert(file)
		}
	}
	for _, user := range rulesRows(issue, "assignees") {
		name := boardDisplay(user, "login", "")
		if !(name == "") && !commenters.Has(rt.AsciiLower(name)) {
			names.Insert(name)
		}
	}
	return slopUnique(names), slopUnique(files)
}

func roadmapRows(repo string, issues []jsonx.Value, comments rt.Map[int, []jsonx.Value], pulls []jsonx.Value, today string) []RoadmapRow {
	reviews := roadmapReviews(pulls)
	var rows []RoadmapRow
	for _, issue := range issues {
		v, v2 := issue.Get("pull_request")
		if rt.TryOK(v, v2, rt.NotFound{}).Err == nil {
			continue
		}
		number := roadmapNumber(issue)
		v3, _ := comments.GetClone(number)
		claimants, files := roadmapPeople(issue, v3, today)
		prs, _ := reviews.GetClone(number)
		slices.SortStableFunc(prs, func(a rt.Tuple3[int, string, string], b rt.Tuple3[int, string, string]) int {
			if a.A < b.A {
				return -1
			}
			if a.A > b.A {
				return 1
			}
			return 0
		})
		var section string
		if !(len(prs) == 0) {
			section = "review"
		} else if !(len(claimants) == 0) {
			section = "claimed"
		} else {
			section = "open"
		}
		var labels rt.Set[string]
		for _, tag := range rulesRows(issue, "labels") {
			name := boardDisplay(tag, "name", "")
			if !(name == "") {
				labels.Insert(name)
			}
		}
		rows = append(rows, RoadmapRow{
			Number:    number,
			URL:       boardDisplay(issue, "html_url", "https://github.com/"+repo+"/issues/"+strconv.Itoa(number)),
			Title:     boardDisplay(issue, "title", ""),
			Labels:    slopUnique(labels),
			Claimants: claimants,
			Files:     files,
			Prs:       prs,
			Section:   section,
		})
	}
	slices.SortStableFunc(rows, func(a RoadmapRow, b RoadmapRow) int {
		if a.Number < b.Number {
			return -1
		}
		if a.Number > b.Number {
			return 1
		}
		return 0
	})
	return rows
}

func roadmapCode(values []string, files bool) string {
	if len(values) == 0 {
		return "-"
	}
	var parts []string
	for _, value := range values {
		var name string
		if files {
			name = rt.Replace(rt.Replace(value, "`", ""), "|", "\\|")
		} else {
			name = value
		}
		parts = append(parts, "`"+name+"`")
	}
	return strings.Join(parts, ", ")
}

func roadmapWho(row RoadmapRow) string {
	var parts []string
	for _, pr := range row.Prs {
		link := "[#" + strconv.Itoa(pr.A) + "](" + pr.B + ")"
		if !(pr.C == "") {
			link += (" by @" + pr.C)
		}
		parts = append(parts, link)
	}
	if len(parts) == 0 {
		for _, name := range row.Claimants {
			parts = append(parts, "@"+name)
		}
	}
	if len(parts) == 0 {
		return "-"
	}
	return strings.Join(parts, ", ")
}

func roadmapRender(repo string, rows []RoadmapRow) string {
	var out strings.Builder
	out.WriteString("# Roadmap\n\n<!-- " + roadmapHeader + " -->\n_" + roadmapHeader + "_\n\n")
	out.WriteString("Tasks are open issues in `" + repo + "` labeled `help wanted`. Claim one with `/deepmodebot:contribute` (`/contribute` in Antigravity, ")
	out.WriteString("`$deepmodebot:contribute` in Codex) or by commenting on the issue.")
	out.WriteString("\n\nThis file is a snapshot from the maintainer's last sync, so a task may have been claimed since. The live list: [open `help wanted` issues](https://github.com/" + repo + "/issues?q=is%3Aissue+is%3Aopen+label%3A%22help+wanted%22).\n")
	for _, item := range []rt.Tuple3[string, string, string]{rt.Tuple3[string, string, string]{A: "open", B: "Open to claim", C: "Claimed by"}, rt.Tuple3[string, string, string]{A: "claimed", B: "Claimed", C: "Claimed by"}, rt.Tuple3[string, string, string]{A: "review", B: "In review", C: "Pull request"}} {
		out.WriteString("\n## " + item.B + "\n\n")
		header := false
		for _, row := range rows {
			if row.Section != item.A {
				continue
			}
			if !header {
				out.WriteString("| Issue | Title | Labels | " + item.C + " | Files |\n| --- | --- | --- | --- | --- |\n")
				header = true
			}
			cell := rt.Replace(simWs(row.Title), "|", "\\|")
			out.WriteString("| [#" + strconv.Itoa(row.Number) + "](" + row.URL + ") | " + cell + " | " + roadmapCode(row.Labels, false) + " | " + roadmapWho(row) + " | " + roadmapCode(row.Files, true) + " |\n")
		}
		if !header {
			out.WriteString("_None._\n")
		}
	}
	return out.String()
}

type RoadmapOpts struct {
	Repo  string
	Path  string
	Today string
	Check bool
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *RoadmapOpts) SetDefaults() {
	v.Path = "ROADMAP.md"
}

func roadmapOptions(h *Host, args []string) (RoadmapOpts, error) {
	opts := RoadmapOpts{Today: repoToday(h), Path: "ROADMAP.md"}
	i := 0
	for i < len(args) {
		key := args[i]
		i++
		if key == "--check" {
			opts.Check = true
			continue
		}
		if i == len(args) || !ciIn([]string{"--repo", "--out", "--today"}, key) {
			return RoadmapOpts{}, UsageError{Message: "unknown argument " + simDebug(key)}
		}
		switch key {
		case "--repo":
			opts.Repo = args[i]
		case "--out":
			opts.Path = args[i]
		default:
			opts.Today = args[i]
		}
		i++
	}
	if !repoValidName(opts.Repo) {
		return RoadmapOpts{}, UsageError{Message: "--repo must be owner/name, got " + simDebug(opts.Repo)}
	}
	if !repoValidDate(opts.Today) {
		return RoadmapOpts{}, UsageError{Message: "--today must be YYYY-MM-DD"}
	}
	return opts, nil
}

func roadmapFetch(h *Host, opts RoadmapOpts) ([]RoadmapRow, error) {
	repo := opts.Repo
	issues, err := repoGhPages(h, "repos/"+repo+"/issues?state=open&labels=help%20wanted&per_page=100")
	if err != nil {
		return nil, err
	}
	pulls, err := repoGhPages(h, "repos/"+repo+"/pulls?state=open&per_page=100")
	if err != nil {
		return nil, err
	}
	var comments rt.Map[int, []jsonx.Value]
	for _, issue := range issues {
		v, v2 := issue.Get("pull_request")
		ok2 := rt.TryOK(v, v2, rt.NotFound{}).Err == nil
		if !ok2 {
			v3, _ := issue.Get("comments")
			ok2 = rt.Or(v3.AsInt(), 0) == 0
		}
		if ok2 {
			continue
		}
		n := roadmapNumber(issue)
		items, err := repoGhPages(h, "repos/"+repo+"/issues/"+strconv.Itoa(n)+"/comments?per_page=100")
		if err != nil {
			continue
		}
		comments.Insert(n, items)
	}
	return roadmapRows(opts.Repo, issues, comments, pulls, opts.Today), nil
}

func roadmapSave(h *Host, path, body string) error {
	if result := rt.Try(rt.ParentPathIn(rt.HostFlavor(), path)); result.Err == nil && !(result.Value == "") {
		if err := h.Fs.MakeDirAll(result.Value); err != nil {
			return err
		}
	}
	if err := h.Fs.WriteAtomic(path, []byte(body)); err != nil {
		return err
	}
	return nil
}

func roadmapCLI(h *Host, args []string) (byte, error) {
	if len(args) == 0 || ciIn([]string{"-h", "--help", "help"}, args[0]) {
		if err := h.Stdio.Write([]byte("Usage: dmb sync-roadmap --repo OWNER/NAME [--out ROADMAP.md] [--check] [--today YYYY-MM-DD]\n")); err != nil {
			return 0, err
		}
		return 0, nil
	}
	opts, err := roadmapOptions(h, args)
	if err != nil {
		failure := err.(UsageError)
		h.Stdio.Eprintln("sync-roadmap: " + failure.Message)
		return 2, nil
	}
	rows, err := roadmapFetch(h, opts)
	if err != nil {
		failure := err.(UsageError)
		h.Stdio.Eprintln("sync-roadmap: " + failure.Message)
		return 2, nil
	}
	body := roadmapRender(opts.Repo, rows)
	if opts.Check {
		v, _ := h.Fs.ReadText(opts.Path)
		if v != body {
			h.Stdio.Eprintln("sync-roadmap: " + opts.Path + " is out of date")
			return 1, nil
		}
		if err := h.Stdio.Write([]byte("sync-roadmap: " + opts.Path + " is up to date\n")); err != nil {
			return 0, err
		}
		return 0, nil
	}
	if err := roadmapSave(h, opts.Path, body); err != nil {
		failure := err.(sys.IoError)
		h.Stdio.Eprintln("sync-roadmap: failed writing " + opts.Path + ": " + gateMapError(failure.Kind))
		return 2, nil
	}
	if err := h.Stdio.Write([]byte("sync-roadmap: wrote " + opts.Path + " (" + strconv.Itoa(len(rows)) + " issue(s))\n")); err != nil {
		return 0, err
	}
	return 0, nil
}
