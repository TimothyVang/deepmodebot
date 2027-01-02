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

type PrWorkflow struct {
	Repo     string
	Number   int
	Command  string
	Question *string
	Diff     *string
	Model    *string
	DryRun   bool
	JSON     bool
}

func prParseURL(raw string) *rt.Tuple2[string, int] {
	re := compileRule(`^https://github\.com/([\w.-]+/[\w.-]+)/pull/(\d+)(?:[/?#].*)?$`)
	found := findRule(re, rt.Trim(raw), 0)
	if found == nil {
		return nil
	}
	hit := *found
	number, err := rt.ParseCount(hit.Groups[2])
	if err != nil {
		return nil
	}
	return new(rt.Tuple2[string, int]{A: hit.Groups[1], B: number})
}

func prWorkflowArgs(args []string) (PrWorkflow, error) {
	var positional []string
	var seen rt.Set[string]
	var diff *string
	var model *string
	dryRunValue := false
	json := false
	i := 0
	for i < len(args) {
		arg := args[i]
		i++
		if !strings.HasPrefix(arg, "-") {
			positional = append(positional, arg)
			continue
		}
		if !seen.Insert(arg) {
			return PrWorkflow{}, UsageError{Message: "duplicate pr-agent flag"}
		}
		if (arg == "--diff" || arg == "--model") && i < len(args) {
			if arg == "--diff" {
				diff = new(args[i])
			} else {
				model = new(args[i])
			}
			i++
		} else if arg == "--json" {
			json = true
		} else if arg == "--dry-run" {
			dryRunValue = true
		} else {
			return PrWorkflow{}, UsageError{Message: "unknown pr-agent flag or missing flag value"}
		}
	}
	found, err := prWorkflowTarget(positional)
	if err != nil {
		return PrWorkflow{}, err
	}
	repo, number := (*found).A, (*found).B
	command, ok := rt.At(positional, 1)
	if !ok {
		command = "review"
	}
	var question *string
	if len(positional) > 2 {
		question = new(strings.Join(slices.Clone(positional[2:len(positional)]), " "))
	}
	if !ciIn([]string{"review", "describe", "improve", "ask"}, command) || command != "ask" && question != nil || command == "ask" && rt.Trim(rt.Or(question, "")) == "" || strings.HasPrefix(rt.Or(diff, ""), "-") || strings.HasPrefix(rt.Or(model, ""), "-") || rt.Equal(model, new("")) {
		return PrWorkflow{}, UsageError{Message: "expected review, describe, improve, or ask QUESTION and valid flag values"}
	}
	return PrWorkflow{
		Repo:     repo,
		Number:   number,
		Command:  command,
		Question: question,
		Diff:     diff,
		Model:    model,
		DryRun:   dryRunValue,
		JSON:     json,
	}, nil
}

func prWorkflowTarget(positional []string) (*rt.Tuple2[string, int], error) {
	if len(positional) == 0 {
		return nil, UsageError{Message: "pr-agent: missing <pr-url>"}
	}
	found := prParseURL(positional[0])
	if found == nil {
		return nil, UsageError{Message: "pr-agent: invalid GitHub PR URL"}
	}
	return found, nil
}

func prWorkflowImprovements(plan DiffPlan) string {
	var out strings.Builder
	out.WriteString(plan.LocSummary.Badge + "\n\n")
	sensitive := false
	tests := false
	for _, file := range plan.Reviewable {
		if file.RuleGroup == "auth_security" {
			sensitive = true
		}
		if file.RuleGroup == "tests" {
			tests = true
		}
	}
	if sensitive {
		out.WriteString("- **Security boundary touched:** verify auth/permission checks and negative tests for every modified security file.\n")
	}
	if !tests && plan.LocSummary.MeaningfulLines > 0 {
		out.WriteString("- **Missing tests:** meaningful code changed without accompanying test file edits.\n")
	}
	for _, file2 := range plan.Reviewable {
		if file2.Added+file2.Deleted > 300 {
			out.WriteString("- **Large diff in `" + file2.Path + "`** (+" + strconv.Itoa(file2.Added) + " -" + strconv.Itoa(file2.Deleted) + "): consider splitting cohesive helpers to simplify review.\n")
		}
	}
	if !sensitive && (tests || plan.LocSummary.MeaningfulLines == 0) {
		out.WriteString("- Diff is well-scoped across thematic batches; no structural improvement warnings.\n")
	}
	return out.String()
}

func prWorkflowMarkdown(opts PrWorkflow, title string, plan DiffPlan) string {
	var heading string
	switch opts.Command {
	case "describe":
		heading = "Description"
	case "improve":
		heading = "Improvement Suggestions"
	case "ask":
		heading = "Q&A"
	default:
		heading = "Reviewer Guide"
	}
	var out strings.Builder
	out.WriteString("## PR " + heading + " — `" + opts.Repo + "#" + strconv.Itoa(opts.Number) + "`\n\n")
	badge := plan.LocSummary.Badge
	switch opts.Command {
	case "describe":
		if !(title == "") {
			out.WriteString("**Title:** " + title + "\n\n")
		}
		out.WriteString("**Scope:** " + badge + `

### Thematic Breakdown

`)
		for _, b := range plan.Batches {
			out.WriteString("- **" + b.GuideTitle + "** (" + strconv.Itoa(len(b.Files)) + " file(s), " + strconv.Itoa(b.ChangedLines) + " lines): " + strings.Join(b.Files, ", ") + "\n")
		}
		if !(len(plan.Excluded) == 0) {
			out.WriteString("\n### Excluded Files\n\n")
			for _, ex := range plan.Excluded {
				out.WriteString("- `" + ex.Path + "` (" + ex.Reason + ")\n")
			}
		}
	case "improve":
		out.WriteString(prWorkflowImprovements(plan))
	case "ask":
		if opts.Question != nil {
			out.WriteString("**Question:** " + *opts.Question + "\n\n")
		}
		out.WriteString("Analyzed " + strconv.Itoa(plan.TotalChanged) + " changed file(s) (" + strconv.Itoa(plan.ReviewableCount) + " reviewable, " + strconv.Itoa(plan.ExcludedCount) + " excluded). " + badge + "\n")
	default:
		if !(title == "") {
			out.WriteString("**PR:** " + title + "\n\n")
		}
		out.WriteString("- **Diff summary:** " + strconv.Itoa(plan.ReviewableCount) + " reviewable, " + strconv.Itoa(plan.ExcludedCount) + " excluded — " + badge + `

### Recommended focus areas

`)
		for _, b := range plan.Batches {
			out.WriteString("- **" + b.GuideTitle + "** (guide " + b.GuideStep + ", " + strconv.Itoa(b.ChangedLines) + " lines): " + strings.Join(b.Files, ", ") + "\n")
		}
	}
	return out.String()
}

func prWorkflowGh(h *Host, exe string, opts PrWorkflow, action, body string) (string, error) {
	argv := []string{"pr", action, strconv.Itoa(opts.Number), "-R", opts.Repo}
	if action == "view" {
		argv = append(argv, "--json")
		argv = append(argv, "title,headRefOid,baseRefName")
	}
	if action == "comment" {
		argv = append(argv, "--body-file")
		argv = append(argv, "-")
	}
	cmd, err := ompCommand(h, exe, argv)
	if err != nil {
		return "", err
	}
	var env []string
	clean := prScrubbedEnv(h, true)
	for _, key := range slices.Clone(clean.Keys()) {
		v, _ := clean.Get(key)
		env = append(env, key+"="+v)
	}
	cmd.Env = new(env)
	settings := sys.SpawnOptions{Stdin: sys.StdinPipe, Stdout: sys.Capture, Stderr: sys.Capture, OwnGroup: true, ResetSigpipe: true}
	child, err := h.Process.Spawn(cmd, settings)
	if err != nil {
		failure := err.(sys.IoError)
		return "", UsageError{Message: gateMapError(failure.Kind)}
	}
	output := []byte(nil)
	errorsValue := []byte(nil)
	if err := routePump(h, child, body, h.Clock.Now()+120000000000, &output, &errorsValue, false, math.MaxInt); err != nil {
		failure := err.(sys.IoError)
		child.Abort()
		return "", UsageError{Message: gateMapError(failure.Kind)}
	}
	status, err := child.CloseExit()
	if err != nil {
		return "", UsageError{Message: "cannot wait for gh"}
	}
	if status != sys.ExitCode(0) && action != "view" {
		return "", UsageError{Message: rt.Trim(rt.Lossy(errorsValue))}
	}
	return rt.Lossy(output), nil
}

func prWorkflowOutput(opts PrWorkflow, plan DiffPlan, markdown string) string {
	v2 := rt.Tuple2[string, jsonx.Value]{A: "repo", B: cockpitStr(opts.Repo)}
	v3 := rt.Tuple2[string, jsonx.Value]{A: "pr", B: cockpitNum(opts.Number)}
	v4 := rt.Tuple2[string, jsonx.Value]{A: "command", B: cockpitStr(opts.Command)}
	v, err := jsonx.Parse(jsonx.Encode(opts.Model))
	if err != nil {
		v = jsonx.Value{}
	}
	v6 := rt.Tuple2[string, jsonx.Value]{A: "model", B: v}
	v7 := rt.Tuple2[string, jsonx.Value]{A: "dry_run", B: jsonx.Bool(opts.DryRun)}
	v5, err := jsonx.Parse(jsonx.Encode(plan))
	if err != nil {
		v5 = jsonx.Value{}
	}
	result := cockpitObject([]rt.Tuple2[string, jsonx.Value]{v2, v3, v4, v6, v7, rt.Tuple2[string, jsonx.Value]{A: "plan", B: v5}, rt.Tuple2[string, jsonx.Value]{A: "markdown", B: cockpitStr(markdown)}})
	return prettyJSON(orderedJSON(result))
}

func prWorkflow(h *Host, args []string) (byte, error) {
	opts, err := prWorkflowArgs(args)
	if err != nil {
		failure := err.(UsageError)
		if err := h.Stdio.Write([]byte("{\"error\":" + jsonx.Encode(failure.Message) + ",\"ok\":false}\n")); err != nil {
			return 0, err
		}
		return 2, nil
	}
	title := "PR #" + strconv.Itoa(opts.Number)
	exe := ""
	var text string
	if opts.Diff != nil {
		v, err := h.Fs.ReadText(*opts.Diff)
		if err != nil {
			h.Stdio.Eprintln("pr-agent: cannot read diff " + *opts.Diff)
			return 1, nil
		}
		text = v
	} else {
		found := doctorTool(h, "gh")
		if found == nil {
			h.Stdio.Eprintln("pr-agent: `gh` is not on PATH (or pass --diff FILE for offline analysis)")
			return 1, nil
		}
		exe = *found
		meta, _ := prWorkflowGh(h, exe, opts, "view", "")
		v, err := jsonx.Parse(meta)
		if err != nil {
			v = jsonx.Value{}
		}
		title = boardDisplay(v, "title", title)
		v2, err := prWorkflowGh(h, exe, opts, "diff", "")
		if err != nil {
			failure := err.(UsageError)
			h.Stdio.Eprintln("pr-agent: gh pr diff failed: " + failure.Message)
			return 1, nil
		}
		text = v2
	}
	plan := diffPlan(opts.Repo, diffPatch(text), DiffOptions{MaxFiles: 10, MaxLines: 400, MaxFile: 1500})
	markdown := prWorkflowMarkdown(opts, title, plan)
	if opts.JSON {
		if err := h.Stdio.Write([]byte(prWorkflowOutput(opts, plan, markdown) + "\n")); err != nil {
			return 0, err
		}
		return 0, nil
	}
	if opts.DryRun || opts.Diff != nil {
		if err := h.Stdio.Write([]byte(markdown)); err != nil {
			return 0, err
		}
		return 0, nil
	}
	if _, err := prWorkflowGh(h, exe, opts, "comment", markdown); err != nil {
		failure := err.(UsageError)
		h.Stdio.Eprintln("pr-agent: gh pr comment failed: " + failure.Message)
		return 1, nil
	}
	if err := h.Stdio.Write([]byte("pr-agent: posted " + opts.Command + " comment to " + opts.Repo + "#" + strconv.Itoa(opts.Number) + "\n")); err != nil {
		return 0, err
	}
	return 0, nil
}
