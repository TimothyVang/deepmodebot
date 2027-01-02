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

func coverageGit(h *Host, root string, args []string) (bool, string, string) {
	cmd := sys.NewCommand("git")
	cmd.Args = []string{"-C", root, "--no-pager"}
	for _, arg := range args {
		cmd.Args = append(cmd.Args, arg)
	}
	output, err := h.Process.Run(cmd)
	if err != nil {
		switch failure := err.(type) {
		case sys.Nonzero:
			output = failure.Output
		case sys.IoError:
			return false, "", gateMapError(failure.Kind)
		}
	}
	return output.Status == sys.ExitCode(0), output.Stdout, output.Stderr
}

func coverageGitRoot(h *Host, dir string) (string, error) {
	ok, text, _ := coverageGit(h, dir, []string{"rev-parse", "--show-toplevel"})
	if !ok || rt.Trim(text) == "" {
		return "", DbError{Message: "not inside a git repository: " + dir}
	}
	return rt.Trim(text), nil
}

var diffLocks []string = []string{"package-lock.json", "yarn.lock", "pnpm-lock.yaml", "cargo.lock", "poetry.lock", "uv.lock", "gemfile.lock", "composer.lock", "go.sum"}

var diffGroups []string = []string{"auth_security", "backend_core", "ui", "config_ci", "docs", "tests"}

type DiffRules struct {
	Minified  Pattern
	Security  Pattern
	Config    Pattern
	Tests     Pattern
	Docs      Pattern
	UI        Pattern
	Generated Pattern
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *DiffRules) SetDefaults() {
	v.Minified = compileRule("(?i)\\.min\\.(?:js|css|mjs)$")
	v.Security = compileRule("(?i)(?:^|/)(?:\\.env|auth|login|password|secret|credential|token|permission|security|rbac|oauth|crypto|migration)")
	v.Config = compileRule(`(?i)(?:^|/)(?:\.github/|\.gitlab-ci\.yml|jenkinsfile|dockerfile|docker-compose|pyproject\.toml|package\.json|tsconfig\.json|cargo\.toml|go\.mod|hooks\.json|mcp_config\.json)`)
	v.Tests = compileRule(`(?i)(?:^|/)(?:tests?/|__tests__/|spec/|test_[^/]+|[^/]+(?:\.test|_test|\.spec)\.[^/]+$)`)
	v.Docs = compileRule("(?i)\\.(?:md|mdx|rst|txt|adoc)$")
	v.UI = compileRule("(?i)\\.(?:tsx|jsx|vue|svelte|css|scss|html|svg)$")
	v.Generated = compileRule(`(?i)(?:^|/)(?:__snapshots__/|generated/|gen/)|(?:\.snap|\.(?:pb\.go|g\.dart|generated\.[A-Za-z0-9]+))$`)
}

type DiffChange struct {
	Path    string
	Status  string
	Added   int
	Deleted int
	Binary  bool
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *DiffChange) SetDefaults() {
	v.Status = "M"
}

type DiffReview struct {
	Path           string `json:"path,required"`
	Status         string `json:"status,required"`
	Added          int    `json:"added,required"`
	Deleted        int    `json:"deleted,required"`
	Binary         bool   `json:"binary,required"`
	Index          int    `json:"index,required"`
	RuleGroup      string `json:"rule_group,required"`
	MeaningfulCode bool   `json:"meaningful_code,required"`
}

type DiffExcluded struct {
	Path    string `json:"path,required"`
	Status  string `json:"status,required"`
	Added   int    `json:"added,required"`
	Deleted int    `json:"deleted,required"`
	Binary  bool   `json:"binary,required"`
	Reason  string `json:"reason,required"`
}

type DiffLoc struct {
	MeaningfulAdded   int    `json:"meaningful_added,required"`
	MeaningfulDeleted int    `json:"meaningful_deleted,required"`
	MeaningfulLines   int    `json:"meaningful_lines,required"`
	TotalAdded        int    `json:"total_added,required"`
	TotalDeleted      int    `json:"total_deleted,required"`
	TotalLines        int    `json:"total_lines,required"`
	Badge             string `json:"badge,required"`
}

type DiffBatch struct {
	BatchID      int      `json:"batch_id,required"`
	RuleGroup    string   `json:"rule_group,required"`
	GuideTitle   string   `json:"guide_title,required"`
	Files        []string `json:"files,required"`
	Indices      []int    `json:"indices,required"`
	ChangedLines int      `json:"changed_lines,required"`
	GuideStep    string   `json:"guide_step,required"`
}

type DiffPlan struct {
	Repo            string         `json:"repo,required"`
	Base            *string        `json:"base"`
	Head            *string        `json:"head"`
	TotalChanged    int            `json:"total_changed,required"`
	ReviewableCount int            `json:"reviewable_count,required"`
	ExcludedCount   int            `json:"excluded_count,required"`
	LocSummary      DiffLoc        `json:"loc_summary,required"`
	Reviewable      []DiffReview   `json:"reviewable,required"`
	Excluded        []DiffExcluded `json:"excluded,required"`
	Batches         []DiffBatch    `json:"batches,required"`
}

type DiffVerification struct {
	OK             bool                   `json:"ok,required"`
	TotalFiles     int                    `json:"total_files,required"`
	ReviewedFiles  int                    `json:"reviewed_files,required"`
	SkippedFiles   int                    `json:"skipped_files,required"`
	ExcludedFiles  int                    `json:"excluded_files,required"`
	CoverageRate   float64                `json:"coverage_rate,required"`
	MissingFiles   []string               `json:"missing_files,required"`
	Skipped        rt.Map[string, string] `json:"skipped,required"`
	PositionErrors []string               `json:"position_errors,required"`
}

type DiffOptions struct {
	Repo      *string
	Diff      *string
	Base      *string
	Head      *string
	Untracked bool
	MaxFiles  int
	MaxLines  int
	MaxFile   int
	Out       *string
	JSON      bool
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *DiffOptions) SetDefaults() {
	v.MaxFiles = 10
	v.MaxLines = 400
	v.MaxFile = 1500
}

func diffTitle(group string) string {
	switch group {
	case "auth_security":
		return "Security, auth & trust boundaries"
	case "backend_core":
		return "Core domain & backend logic"
	case "ui":
		return "UI, interaction & styling"
	case "config_ci":
		return "Build, CI & configuration"
	case "docs":
		return "Documentation & specifications"
	case "tests":
		return "Verification & test suites"
	default:
		return "Other changes"
	}
}

func diffGroup(rules DiffRules, path string) string {
	if findRule(rules.Security, path, 0) != nil {
		return "auth_security"
	}
	if findRule(rules.Tests, path, 0) != nil {
		return "tests"
	}
	if findRule(rules.Config, path, 0) != nil {
		return "config_ci"
	}
	if findRule(rules.Docs, path, 0) != nil {
		return "docs"
	}
	if findRule(rules.UI, path, 0) != nil {
		return "ui"
	}
	return "backend_core"
}

// Oversized files still contribute to the meaningful line count.
func diffClassify(rules DiffRules, row DiffChange, limit int) (string, bool) {
	if strings.HasPrefix(row.Status, "D") {
		return "deleted", false
	}
	if row.Binary {
		return "binary", false
	}
	v, _ := rt.FileName(row.Path)
	name := rt.AsciiLower(v)
	if slices.Contains(diffLocks, name) {
		return "lockfile", false
	}
	if findRule(rules.Minified, row.Path, 0) != nil {
		return "minified", false
	}
	meaningful := findRule(rules.Generated, row.Path, 0) == nil && findRule(rules.Tests, row.Path, 0) == nil && findRule(rules.Docs, row.Path, 0) == nil
	count := row.Added + row.Deleted
	if limit > 0 && count > limit {
		return "oversized (" + strconv.Itoa(count) + " > " + strconv.Itoa(limit) + " changed lines)", meaningful
	}
	return "", meaningful
}

func diffBatch(group string, id int) DiffBatch {
	return DiffBatch{
		BatchID:      id,
		RuleGroup:    group,
		GuideTitle:   diffTitle(group),
		Files:        []string{},
		Indices:      []int{},
		ChangedLines: 0,
		GuideStep:    "",
	}
}

func diffBatches(files []DiffReview, opts DiffOptions) []DiffBatch {
	var batches []DiffBatch
	for _, group := range diffGroups {
		batch := diffBatch(group, len(batches)+1)
		for _, row := range files {
			if row.RuleGroup != group {
				continue
			}
			count := row.Added + row.Deleted
			full := len(batch.Files) >= opts.MaxFiles || opts.MaxLines > 0 && batch.ChangedLines+count > opts.MaxLines
			if !(len(batch.Files) == 0) && full {
				batches = append(batches, batch)
				batch = diffBatch(group, len(batches)+1)
			}
			batch.Files = append(batch.Files, row.Path)
			batch.Indices = append(batch.Indices, row.Index)
			batch.ChangedLines += count
		}
		if !(len(batch.Files) == 0) {
			batches = append(batches, batch)
		}
	}
	n := len(batches)
	for i := range n {
		batches[i].GuideStep = strconv.Itoa(i+1) + " of " + strconv.Itoa(n)
	}
	return batches
}

func diffPlan(root string, records rt.Map[string, DiffChange], opts DiffOptions) DiffPlan {
	rules := DiffRules{
		Minified:  compileRule("(?i)\\.min\\.(?:js|css|mjs)$"),
		Security:  compileRule("(?i)(?:^|/)(?:\\.env|auth|login|password|secret|credential|token|permission|security|rbac|oauth|crypto|migration)"),
		Config:    compileRule(`(?i)(?:^|/)(?:\.github/|\.gitlab-ci\.yml|jenkinsfile|dockerfile|docker-compose|pyproject\.toml|package\.json|tsconfig\.json|cargo\.toml|go\.mod|hooks\.json|mcp_config\.json)`),
		Tests:     compileRule(`(?i)(?:^|/)(?:tests?/|__tests__/|spec/|test_[^/]+|[^/]+(?:\.test|_test|\.spec)\.[^/]+$)`),
		Docs:      compileRule("(?i)\\.(?:md|mdx|rst|txt|adoc)$"),
		UI:        compileRule("(?i)\\.(?:tsx|jsx|vue|svelte|css|scss|html|svg)$"),
		Generated: compileRule(`(?i)(?:^|/)(?:__snapshots__/|generated/|gen/)|(?:\.snap|\.(?:pb\.go|g\.dart|generated\.[A-Za-z0-9]+))$`),
	}
	var reviewable []DiffReview
	var excluded []DiffExcluded
	added := 0
	deleted := 0
	ma := 0
	md := 0
	paths := slices.Clone(records.Keys())
	rt.Sort(paths)
	for _, path := range paths {
		found := records.Lookup(path)
		if found == nil {
			continue
		}
		row := *found
		reason, meaningful := diffClassify(rules, row, opts.MaxFile)
		if !row.Binary {
			added += row.Added
			deleted += row.Deleted
		}
		if meaningful {
			ma += row.Added
			md += row.Deleted
		}
		if !(reason == "") {
			excluded = append(excluded, DiffExcluded{Path: path, Status: row.Status, Added: row.Added, Deleted: row.Deleted, Binary: row.Binary, Reason: reason})
		} else {
			index := len(reviewable) + 1
			reviewable = append(reviewable, DiffReview{
				Path:           path,
				Status:         row.Status,
				Added:          row.Added,
				Deleted:        row.Deleted,
				Binary:         row.Binary,
				Index:          index,
				RuleGroup:      diffGroup(rules, path),
				MeaningfulCode: meaningful,
			})
		}
	}
	loc := DiffLoc{
		MeaningfulAdded:   ma,
		MeaningfulDeleted: md,
		MeaningfulLines:   ma + md,
		TotalAdded:        added,
		TotalDeleted:      deleted,
		TotalLines:        added + deleted,
		Badge:             "Meaningful code +" + strconv.Itoa(ma) + " -" + strconv.Itoa(md) + " · Total +" + strconv.Itoa(added) + " -" + strconv.Itoa(deleted),
	}
	batches := diffBatches(reviewable, opts)
	return DiffPlan{
		Repo:            root,
		Base:            opts.Base,
		Head:            opts.Head,
		TotalChanged:    len(paths),
		ReviewableCount: len(reviewable),
		ExcludedCount:   len(excluded),
		LocSummary:      loc,
		Reviewable:      reviewable,
		Excluded:        excluded,
		Batches:         batches,
	}
}

func diffPatch(text string) rt.Map[string, DiffChange] {
	var records rt.Map[string, DiffChange]
	current := DiffChange{Path: "", Status: "M"}
	active := false
	for _, line := range rt.Lines(text) {
		if strings.HasPrefix(line, "diff --git ") {
			if active {
				records.Insert(current.Path, current)
			}
			active = false
			rest := line[11:len(line)]
			split, ok := rt.Find(rest, " b/")
			if !ok {
				continue
			}
			path := rt.Trim(rest[split+3 : len(rest)])
			v, ok2 := records.Get(path)
			if !ok2 {
				v = DiffChange{Path: path, Status: "M"}
			}
			current = v
			active = true
		} else if active {
			if strings.HasPrefix(line, "Binary files ") {
				current.Binary = true
			} else if strings.HasPrefix(line, "new file mode") {
				current.Status = "A"
			} else if strings.HasPrefix(line, "deleted file mode") {
				current.Status = "D"
			} else if strings.HasPrefix(line, "+") && !strings.HasPrefix(line, "+++") {
				current.Added++
			} else if strings.HasPrefix(line, "-") && !strings.HasPrefix(line, "---") {
				current.Deleted++
			}
		}
	}
	if active {
		records.Insert(current.Path, current)
	}
	return records
}

func diffStatus(raw string) rt.Map[string, DiffChange] {
	var records rt.Map[string, DiffChange]
	var tokens []string
	for _, part := range rt.Split(raw, "\x00") {
		if !(part == "") {
			tokens = append(tokens, part)
		}
	}
	i := 0
	for i+1 < len(tokens) {
		status := firstChars(tokens[i], 1)
		i++
		if (status == "R" || status == "C") && i+1 < len(tokens) {
			i++
		}
		records.Insert(tokens[i], DiffChange{Path: tokens[i], Status: status})
		i++
	}
	return records
}

// With -z, renamed and copied paths follow an empty third field as two
// additional NUL-separated names. Tabs inside other filenames are literal.
func diffNumstat(records *rt.Map[string, DiffChange], raw string) {
	tokens := rt.Split(raw, "\x00")
	i := 0
	for i < len(tokens) {
		entry := tokens[i]
		i++
		first, ok := rt.Find(entry, "\t")
		if !ok {
			continue
		}
		rest := entry[first+1 : len(entry)]
		second, ok2 := rt.Find(rest, "\t")
		if !ok2 {
			continue
		}
		added := entry[:first]
		deleted := rest[:second]
		path := rest[second+1 : len(rest)]
		if path == "" && i+1 < len(tokens) {
			path = tokens[i+1]
			i += 2
		}
		row, ok3 := records.Get(path)
		if !ok3 {
			row = DiffChange{Path: path, Status: "M"}
		}
		if added == "-" || deleted == "-" {
			row.Binary = true
		} else {
			v, _ := rt.ParseCount(added)
			row.Added = v
			v2, _ := rt.ParseCount(deleted)
			row.Deleted = v2
		}
		records.Insert(path, row)
	}
}

func diffUntracked(h *Host, root, path string) DiffChange {
	row := DiffChange{Path: path, Status: "?"}
	file := nativeJoin(root, path)
	if !fileExists(h, file) {
		return row
	}
	raw, err := h.Fs.Read(file)
	if err != nil {
		return row
	}
	for i := range min(len(raw), 8192) {
		if raw[i] == 0 {
			row.Binary = true
			return row
		}
	}
	row.Added = len(rt.Lines(rt.Lossy(raw)))
	return row
}

func diffRange(h *Host, root string, opts DiffOptions) *string {
	if opts.Base != nil {
		if opts.Head != nil {
			return new(*opts.Base + "..." + *opts.Head)
		}
		return new(*opts.Base)
	}
	ok, _, _ := coverageGit(h, root, []string{"rev-parse", "--verify", "HEAD"})
	if ok {
		return new("HEAD")
	}
	return nil
}

func diffCollect(h *Host, root string, opts DiffOptions) (rt.Map[string, DiffChange], error) {
	var records rt.Map[string, DiffChange]
	if found := diffRange(h, root, opts); found != nil {
		ok, status, errValue := coverageGit(h, root, []string{"diff", "--no-ext-diff", "--no-textconv", "--no-color", "--name-status", "-z", *found})
		if !ok {
			return rt.Map[string, DiffChange]{}, DbError{Message: "git diff --name-status failed: " + rt.Trim(errValue)}
		}
		records = diffStatus(status)
		counted, stats, _ := coverageGit(h, root, []string{"diff", "--no-ext-diff", "--no-textconv", "--no-color", "--numstat", "-z", *found})
		if counted {
			diffNumstat(&records, stats)
		}
	}
	if opts.Untracked {
		ok, paths, _ := coverageGit(h, root, []string{"ls-files", "--others", "--exclude-standard", "-z"})
		if ok {
			for _, path := range rt.Split(paths, "\x00") {
				if !(path == "") && records.Lookup(path) == nil {
					records.Insert(path, diffUntracked(h, root, path))
				}
			}
		}
	}
	return records, nil
}

func diffPlanArgs(args []string) (DiffOptions, error) {
	opts := DiffOptions{MaxFiles: 10, MaxLines: 400, MaxFile: 1500}
	var pos *string
	i := 0
	for i < len(args) {
		key := args[i]
		i++
		if key == "--json" {
			opts.JSON = true
			continue
		}
		if key == "--include-untracked" {
			opts.Untracked = true
			continue
		}
		if !strings.HasPrefix(key, "-") && pos == nil {
			pos = new(key)
			continue
		}
		errValue := "diff-coverage plan: unknown argument " + jsonx.Encode(key)
		if i == len(args) {
			return DiffOptions{}, DbError{Message: errValue}
		}
		value := args[i]
		switch key {
		case "--repo":
			opts.Repo = new(value)
		case "--diff":
			opts.Diff = new(value)
		case "--base":
			opts.Base = new(value)
		case "--head":
			opts.Head = new(value)
		case "--out":
			opts.Out = new(value)
		case "--max-batch-files":
			v, err := rt.ParseCount(value)
			if err != nil {
				v = 10
			}
			opts.MaxFiles = v
		case "--max-batch-lines":
			v2, err := rt.ParseCount(value)
			if err != nil {
				v2 = 400
			}
			opts.MaxLines = v2
		case "--max-file-lines":
			v3, err := rt.ParseCount(value)
			if err != nil {
				v3 = 1500
			}
			opts.MaxFile = v3
		default:
			return DiffOptions{}, DbError{Message: errValue}
		}
		i++
	}
	if opts.Repo == nil {
		opts.Repo = pos
	}
	return opts, nil
}

func diffGenerate(h *Host, opts DiffOptions) (DiffPlan, error) {
	arg := rt.Or(opts.Repo, ".")
	root, err := realPath(h, arg)
	if err != nil {
		root = arg
	}
	if opts.Diff != nil {
		patch, err := h.Fs.ReadText(*opts.Diff)
		if err != nil {
			return DiffPlan{}, DbError{Message: "cannot read diff file " + *opts.Diff}
		}
		v, err := coverageGitRoot(h, root)
		if err != nil {
			v = root
		}
		return diffPlan(v, diffPatch(patch), opts), nil
	}
	repo, err := coverageGitRoot(h, root)
	if err != nil {
		return DiffPlan{}, err
	}
	v2, err := diffCollect(h, repo, opts)
	if err != nil {
		return DiffPlan{}, err
	}
	return diffPlan(repo, v2, opts), nil
}

func diffSave(h *Host, path, content string) error {
	if result := rt.Try(rt.ParentPathIn(rt.HostFlavor(), path)); result.Err == nil && !(result.Value == "") {
		if err := h.Fs.MakeDirAll(result.Value); err != nil {
			return err
		}
	}
	if err := h.Fs.WriteAtomic(path, []byte(content+"\n")); err != nil {
		return err
	}
	return nil
}

func diffPlanText(plan DiffPlan) string {
	var text strings.Builder
	text.WriteString("diff-plan: " + strconv.Itoa(plan.ReviewableCount) + " reviewable, " + strconv.Itoa(plan.ExcludedCount) + " excluded, " + strconv.Itoa(len(plan.Batches)) + " guide section(s) — " + plan.LocSummary.Badge)
	for _, b := range plan.Batches {
		text.WriteString("\n  guide " + b.GuideStep + " [" + b.RuleGroup + ": " + b.GuideTitle + "] (" + strconv.Itoa(len(b.Files)) + " files, " + strconv.Itoa(b.ChangedLines) + " lines): " + strings.Join(b.Files, ", "))
	}
	for _, ex := range plan.Excluded {
		text.WriteString("\n  excluded: " + ex.Path + " (" + ex.Reason + ")")
	}
	return text.String()
}

func coveragePlanCLI(h *Host, args []string) (byte, error) {
	opts, err := diffPlanArgs(args)
	if err != nil {
		failure := err.(DbError)
		h.Stdio.Eprintln(failure.Message)
		return 2, nil
	}
	plan, err := diffGenerate(h, opts)
	if err != nil {
		failure := err.(DbError)
		h.Stdio.Eprintln("diff-coverage plan: " + failure.Message)
		return 1, nil
	}
	rendered := prettyJSON(jsonx.Encode(plan))
	if opts.Out != nil {
		if err := diffSave(h, *opts.Out, rendered); err != nil {
			failure := err.(sys.IoError)
			h.Stdio.Eprintln("diff-coverage plan: failed writing " + *opts.Out + ": " + gateMapError(failure.Kind))
			return 1, nil
		}
	}
	var text string
	if opts.JSON {
		text = rendered
	} else {
		text = diffPlanText(plan)
	}
	if err := h.Stdio.Write([]byte(text + "\n")); err != nil {
		return 0, err
	}
	return 0, nil
}

type DiffVerifyOpts struct {
	Plan     string
	Repo     *string
	Reviewed rt.Set[string]
	Skipped  rt.Map[string, string]
	All      bool
	Findings *string
	JSON     bool
}

func diffSkip(opts *DiffVerifyOpts, entry string) error {
	i, ok := rt.Find(entry, "=")
	if !ok {
		return DbError{Message: "--skipped expects <path>=<reason>, got: " + entry}
	}
	path := entry[:i]
	reason := rt.Trim(entry[i+1 : len(entry)])
	if reason == "" {
		return DbError{Message: "--skipped requires a non-empty reason for " + path}
	}
	opts.Skipped.Insert(path, reason)
	return nil
}

func diffVerifyArgs(args []string) (DiffVerifyOpts, error) {
	opts := DiffVerifyOpts{Plan: ""}
	positional := false
	i := 0
	for i < len(args) {
		arg := args[i]
		i++
		if arg == "--json" {
			opts.JSON = true
		} else if arg == "--all-reviewed" {
			opts.All = true
		} else if arg == "--reviewed" || arg == "--skipped" {
			for i < len(args) && !strings.HasPrefix(args[i], "-") {
				if arg == "--reviewed" {
					opts.Reviewed.Insert(args[i])
				} else if err := diffSkip(&opts, args[i]); err != nil {
					return DiffVerifyOpts{}, err
				}
				i++
			}
		} else if arg == "--findings" && i < len(args) {
			opts.Findings = new(args[i])
			i++
		} else if arg == "--repo" && i < len(args) {
			opts.Repo = new(args[i])
			i++
		} else if !strings.HasPrefix(arg, "-") && !positional {
			opts.Plan = arg
			positional = true
		} else {
			return DiffVerifyOpts{}, DbError{Message: "diff-coverage verify: unknown argument " + jsonx.Encode(arg)}
		}
	}
	if !positional {
		return DiffVerifyOpts{}, DbError{Message: "diff-coverage verify: missing <plan.json>"}
	}
	return opts, nil
}

func diffOutside(rel string) bool {
	if strings.HasPrefix(rel, "/") || strings.HasPrefix(rel, "\\") || rt.IsAbsolute(rel) {
		return true
	}
	path := rel
	if sys.Target() == sys.Windows {
		if len(rel) >= 2 && rel[1] == 58 && rt.IsASCIIAlpha(rel[0]) {
			return true
		}
		path = rt.Replace(rel, "\\", "/")
	}
	for _, component := range rt.Split(path, "/") {
		if component == ".." {
			return true
		}
	}
	return false
}

func diffLineCount(h *Host, path string) *int {
	if !fileExists(h, path) {
		return nil
	}
	bytesValue, err := h.Fs.Read(path)
	if err != nil {
		return nil
	}
	return new(len(rt.Lines(rt.Lossy(bytesValue))))
}

func diffPosition(h *Host, root string, item jsonx.Value, idx int, cache *rt.Map[string, *int], errorsValue *[]string) {
	rel := rt.Trim(boardDisplay(item, "path", ""))
	if rel == "" {
		*errorsValue = append(*errorsValue, "finding #"+strconv.Itoa(idx)+": missing path")
		return
	}
	if diffOutside(rel) {
		*errorsValue = append(*errorsValue, "finding #"+strconv.Itoa(idx)+": path outside repo rejected: "+rel)
		return
	}
	target := nativeJoin(root, rel)
	v, _ := inside(h, target, root)
	if !v {
		*errorsValue = append(*errorsValue, "finding #"+strconv.Itoa(idx)+": path escapes repo: "+rel)
		return
	}
	if cache.Lookup(rel) == nil {
		cache.Insert(rel, diffLineCount(h, target))
	}
	v2, _ := cache.Get(rel)
	if v2 == nil {
		*errorsValue = append(*errorsValue, "finding #"+strconv.Itoa(idx)+": file does not exist in repo: "+rel)
		return
	}
	maxLine := *v2
	for _, key := range []string{"line", "start_line", "end_line"} {
		found := item.Lookup(key)
		if found == nil {
			continue
		}
		var value jsonx.Value = *found
		if value.IsNull() {
			continue
		}
		num := rt.Or(value.AsInt64(), -1)
		if num < 0 || int(num) > maxLine {
			*errorsValue = append(*errorsValue, "finding #"+strconv.Itoa(idx)+": "+rel+":"+jsonx.Encode(value)+" out of range (1.."+strconv.Itoa(maxLine)+")")
		}
	}
	start := boardRenderScore(item, "start_line")
	end := boardRenderScore(item, "end_line")
	if end > 0 && start > end {
		*errorsValue = append(*errorsValue, "finding #"+strconv.Itoa(idx)+": "+rel+":"+strconv.FormatInt(start, 10)+"-"+strconv.FormatInt(end, 10)+" has end_line < start_line")
	}
}

func diffPositions(h *Host, root, path string) ([]string, error) {
	raw, err := coverageRead(h, path, "findings ")
	if err != nil {
		failure := err.(DbError)
		return nil, DbError{Message: rt.Replace(failure.Message, "failed reading findings ", "failed to read findings ")}
	}
	data, err := jsonx.Parse(raw)
	if err != nil {
		bad := err.(jsonx.Bad)
		return nil, DbError{Message: "invalid findings JSON " + path + ": " + guardJSONError(raw, bad)}
	}
	var rows jsonx.Value
	if data.IsList() {
		rows = data
	} else {
		v, _ := data.Get("findings")
		rows = v
	}
	var errorsValue []string
	var cache rt.Map[string, *int]
	if rows.IsList() {
		items := rows.Items()
		for i := range len(items) {
			diffPosition(h, root, items[i], i+1, &cache, &errorsValue)
		}
	}
	return errorsValue, nil
}

func diffVerify(opts DiffVerifyOpts, plan DiffPlan, positions []string) DiffVerification {
	var missing []string
	reviewed := 0
	skipped := 0
	for _, row := range plan.Reviewable {
		if opts.Reviewed.Has(row.Path) {
			reviewed++
		} else if opts.Skipped.Lookup(row.Path) != nil {
			skipped++
		} else if opts.All {
			reviewed++
		} else {
			missing = append(missing, row.Path)
		}
	}
	total := len(plan.Reviewable)
	var rate float64
	if total == 0 {
		rate = 1.0
	} else {
		rate = gapRound4(float64(reviewed) / float64(total))
	}
	var reasons rt.Map[string, string]
	paths := slices.Clone(opts.Skipped.Keys())
	rt.Sort(paths)
	for _, path := range paths {
		v, _ := opts.Skipped.Get(path)
		reasons.Insert(path, v)
	}
	return DiffVerification{
		OK:             len(missing) == 0 && len(positions) == 0,
		TotalFiles:     total,
		ReviewedFiles:  reviewed,
		SkippedFiles:   skipped,
		ExcludedFiles:  plan.ExcludedCount,
		CoverageRate:   rate,
		MissingFiles:   missing,
		Skipped:        reasons,
		PositionErrors: slices.Clone(positions),
	}
}

func diffCheck(h *Host, opts DiffVerifyOpts) (DiffVerification, error) {
	raw, err := h.Fs.ReadText(opts.Plan)
	if err != nil {
		return DiffVerification{}, DbError{Message: "cannot read " + opts.Plan}
	}
	plan, err := jsonx.Decode[DiffPlan](raw)
	if err != nil {
		bad := err.(jsonx.Bad)
		return DiffVerification{}, DbError{Message: "invalid plan JSON: " + guardJSONError(raw, bad)}
	}
	var positions []string
	if opts.Findings != nil {
		var root string
		if opts.Repo != nil {
			v, err := realPath(h, *opts.Repo)
			if err != nil {
				v = *opts.Repo
			}
			root = v
		} else {
			root = plan.Repo
		}
		v, err := diffPositions(h, root, *opts.Findings)
		if err != nil {
			return DiffVerification{}, err
		}
		positions = v
	}
	return diffVerify(opts, plan, positions), nil
}

func diffVerifyText(report DiffVerification) string {
	pct := report.CoverageRate * 100.0
	whole := int(pct)
	var rounded int
	if pct-float64(whole) == 0.5 && whole%2 == 0 {
		rounded = whole
	} else {
		rounded = int(math.Round(pct))
	}
	var text strings.Builder
	text.WriteString("coverage: " + strconv.Itoa(report.ReviewedFiles) + "/" + strconv.Itoa(report.TotalFiles) + " reviewable files (" + strconv.Itoa(report.ExcludedFiles) + " excluded, " + strconv.Itoa(report.SkippedFiles) + " skipped, rate=" + strconv.Itoa(rounded) + "%)")
	for _, path := range report.MissingFiles {
		text.WriteString("\n  MISSING: " + path)
	}
	for _, errorValue := range report.PositionErrors {
		text.WriteString("\n  POSITION: " + errorValue)
	}
	return text.String()
}

func coverageVerifyCLI(h *Host, args []string) (byte, error) {
	opts, err := diffVerifyArgs(args)
	if err != nil {
		failure := err.(DbError)
		h.Stdio.Eprintln(failure.Message)
		return 2, nil
	}
	report, err := diffCheck(h, opts)
	if err != nil {
		failure := err.(DbError)
		h.Stdio.Eprintln("diff-coverage verify: " + failure.Message)
		return 1, nil
	}
	var text string
	if opts.JSON {
		text = prettyJSON(jsonx.Encode(report))
	} else {
		text = diffVerifyText(report)
	}
	if err := h.Stdio.Write([]byte(text + "\n")); err != nil {
		return 0, err
	}
	if report.OK {
		return 0, nil
	}
	return 1, nil
}
