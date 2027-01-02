package dmb

import (
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func guardList(opts GateScan, catalog []GuardRule) string {
	var selected []GuardRule
	for _, r := range catalog {
		if !(opts.Category == "") && opts.Category != r.Category {
			continue
		}
		if !(opts.Surface == "") && opts.Surface != r.Surface {
			continue
		}
		selected = append(selected, rt.Clone(r))
	}
	if opts.JSON {
		raw := "{\"rules\":" + jsonx.Encode(selected) + ",\"total\":" + strconv.Itoa(len(selected)) + "}"
		doc, err := jsonx.Parse(raw)
		if err != nil {
			return prettyJSON(raw)
		}
		return prettyJSON(orderedJSON(doc))
	}
	lines := []string{"guardrails catalog: " + strconv.Itoa(len(selected)) + " rule(s)"}
	for _, r2 := range selected {
		lines = append(lines, "  "+r2.ID+" ["+r2.Severity+":"+r2.Category+"] "+r2.Slug+" — "+r2.Wrong)
	}
	return strings.Join(lines, "\n")
}

func guardRender(h *Host, opts GateScan, catalog []GuardRule) (byte, error) {
	md := guardMarkdown(catalog)
	if opts.Out == "" {
		if err := h.Stdio.Write([]byte(md)); err != nil {
			return 0, err
		}
		return 0, nil
	}
	if result := rt.Try(h.Fs.Stat(opts.Out)); result.Err == nil && result.Value.Kind == sys.KindDir {
		h.Stdio.Eprintln("guardrails render-md error: " + gateMapError(sys.IsDir))
		return 1, nil
	}
	if err := func() error {
		if result2 := rt.Try(rt.ParentPathIn(rt.HostFlavor(), opts.Out)); result2.Err == nil && !(result2.Value == "") {
			if err := h.Fs.MakeDirAll(result2.Value); err != nil {
				return err
			}
		}
		if err := h.Fs.WriteText(opts.Out, md); err != nil {
			return err
		}
		return nil
	}(); err != nil {
		failure := err.(sys.IoError)
		h.Stdio.Eprintln("guardrails render-md error: " + gateMapError(failure.Kind))
		return 1, nil
	}
	if err := h.Stdio.Write([]byte("wrote " + opts.Out + "\n")); err != nil {
		return 0, err
	}
	return 0, nil
}

func guardExplain(h *Host, opts GateScan, catalog []GuardRule) (byte, error) {
	if opts.Target == "" {
		h.Stdio.Eprintln("guardrails explain requires a rule ID, slug, or linter code")
		return 2, nil
	}
	found := guardMatch(catalog, opts.Target, "", guardHints())
	if found == nil {
		h.Stdio.Eprintln("no guardrail matched " + jsonx.Encode(opts.Target))
		return 1, nil
	}
	rule := catalog[*found]
	prompt := guardDirective(rule)
	if opts.JSON {
		raw := "{\"prompt\":" + jsonx.Encode(prompt) + ",\"rule\":" + jsonx.Encode(rule) + "}"
		doc, err := jsonx.Parse(raw)
		if err != nil {
			doc = jsonx.Value{}
		}
		if err := h.Stdio.Write([]byte(prettyJSON(orderedJSON(doc)) + "\n")); err != nil {
			return 0, err
		}
	} else if err := h.Stdio.Write([]byte(prompt + "\n")); err != nil {
		return 0, err
	}
	return 0, nil
}

func guardScope(h *Host, opts GateScan) SlopChanges {
	root := opts.Root
	if opts.AllFiles || !(len(opts.Files) == 0) {
		var files []string
		if !(len(opts.Files) == 0) {
			files = slopExplicit(opts.Files)
		} else {
			files = gateWalkFiles(h, root, []string{})
		}
		return SlopChanges{
			Root:     root,
			Staged:   opts.Staged,
			Changed:  files,
			Baseline: "",
			Tracked:  []string{},
			HasHead:  false,
			InBase:   rt.Set[string]{},
			Diffs:    nil,
		}
	}
	var paths rt.Set[string]
	if opts.Staged {
		for _, file := range slopGitPaths(h, root, []string{"diff", "--cached", "--name-only", "--diff-filter=ACMR", "-z"}) {
			paths.Insert(file)
		}
		return slopSnapshot(h, root, true, slopUnique(paths), "HEAD", true)
	}
	var base string
	if opts.Base == "" {
		base = rt.Trim(rt.Or(quotaGit(h, root, []string{"rev-parse", "--verify", "HEAD"}), ""))
	} else {
		base = rt.Or(slopMergeBase(h, root, opts.Base), "")
	}
	if !(base == "") {
		for _, file := range slopGitPaths(h, root, []string{"diff", "--name-only", "--diff-filter=ACMR", "-z", base}) {
			paths.Insert(file)
		}
	}
	for _, file := range slopGitPaths(h, root, []string{"ls-files", "--others", "--exclude-standard", "-z"}) {
		paths.Insert(file)
	}
	if paths.Len() == 0 && !(base == "") {
		prev := rt.Trim(rt.Or(quotaGit(h, root, []string{"rev-parse", "--verify", "HEAD~1"}), ""))
		if !(prev == "") {
			base = prev
			for _, file2 := range slopGitPaths(h, root, []string{"diff", "--name-only", "--diff-filter=ACMR", "-z", prev, "HEAD"}) {
				paths.Insert(file2)
			}
		}
	}
	return slopSnapshot(h, root, false, slopUnique(paths), base, !(base == ""))
}

func guardChanged(changes SlopChanges, rel string, full bool) *rt.Set[int] {
	if full || !changes.Staged && !changes.InBase.Has(rel) {
		return nil
	}
	found := slopDiff(changes, rel)
	if found == nil {
		return nil
	}
	var lines rt.Set[int]
	for _, row := range slopPatchLines(*found) {
		lines.Insert(row.Number)
	}
	return new(lines)
}

func gateScanCLI(h *Host, args []string, guard bool) (byte, error) {
	opts, err := gateScanArgs(args, guard)
	if err != nil {
		failure := err.(UsageError)
		h.Stdio.Eprintln("dmb-gate slop: " + failure.Message)
		return 2, nil
	}
	v, err := realPath(h, opts.Root)
	if err != nil {
		return 0, err
	}
	opts.Root = v
	var v2 string
	if opts.Command == "render-md" {
		v2 = ""
	} else {
		v2 = opts.Root
	}
	catalog, err := guardCatalog(h, v2)
	if err != nil {
		failure := err.(UsageError)
		h.Stdio.Eprintln("dmb-gate: " + failure.Message)
		return 2, nil
	}
	if !guard {
		report, standard, err := slopReport(h, opts, catalog)
		if err != nil {
			failure := err.(UsageError)
			h.Stdio.Eprintln("dmb-gate slop: " + failure.Message)
			return 2, nil
		}
		if err := h.Stdio.Write([]byte(slopOutput(opts, report, standard))); err != nil {
			return 0, err
		}
		if report.OK {
			return 0, nil
		}
		return 1, nil
	}
	switch opts.Command {
	case "list":
		if err := h.Stdio.Write([]byte(guardList(opts, catalog) + "\n")); err != nil {
			return 0, err
		}
		return 0, nil
	case "explain":
		v3, err := guardExplain(h, opts, catalog)
		if err != nil {
			return 0, err
		}
		return v3, nil
	case "render-md":
		v4, err := guardRender(h, opts, catalog)
		if err != nil {
			return 0, err
		}
		return v4, nil
	default:
		v5, err := guardScan(h, opts, catalog)
		if err != nil {
			return 0, err
		}
		return v5, nil
	}
}
