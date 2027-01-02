package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func guardScanFile(h *Host, changes SlopChanges, rel string, full bool, catalog []GuardRule, standalone bool) []SlopFinding {
	if standalone {
		for _, part := range rt.Split(rel, "/") {
			if slices.Contains(gateSkipDirs, part) {
				return []SlopFinding{}
			}
		}
	}
	found := slopSource(h, changes.Root, rel, changes.Staged, 2000000)
	if found == nil {
		return []SlopFinding{}
	}
	added := guardChanged(changes, rel, full)
	v, _ := rt.Extension(rel)
	ext := rt.AsciiLower(v)
	var raw []SlopFinding
	if ext == "md" {
		raw = guardDocs(h, changes.Root, rel, *found, catalog)
	} else {
		raw = guardConfig(h, changes.Root, rel, *found, catalog)
	}
	var rows []SlopFinding
	for _, finding := range raw {
		if added != nil {
			if finding.GuardrailID == "AI083" {
				continue
			}
			always := finding.GuardrailID == "AI076" && strings.HasPrefix(rel, ".deepmodebot/guardrails/")
			config := finding.GuardrailID == "AI085" || finding.GuardrailID == "AI084"
			if !always && !config && !added.Has(finding.Line) {
				continue
			}
		}
		rows = append(rows, finding)
	}
	if ext == "py" {
		slopCollect(&rows, guardPython(rel, *found, catalog, added))
	}
	slopCollect(&rows, guardCustom(rel, *found, catalog, added))
	return rows
}

func guardFiles(h *Host, changes SlopChanges, full bool, catalog []GuardRule, standalone bool) []SlopFinding {
	groups := rt.ParMap(h.Tasks, changes.Changed, func(rel string) []SlopFinding { return guardScanFile(h, changes, rel, full, catalog, standalone) })
	var rows []SlopFinding
	for _, group := range groups {
		slopCollect(&rows, group)
	}
	return rows
}

func guardGdlint(h *Host, scope SlopChanges, catalog []GuardRule, rows *[]SlopFinding) []string {
	var paths []string
	for _, file := range scope.Changed {
		if !strings.HasSuffix(file, ".gd") {
			continue
		}
		meta, err := h.Fs.Stat(nativeJoin(scope.Root, file))
		if err != nil {
			continue
		}
		if meta.Kind == sys.KindFile {
			paths = append(paths, file)
		}
	}
	if len(paths) == 0 {
		return []string{}
	}
	plan := lintPlan(h, scope.Root)
	found := lintTool(h, plan, "gdlint", false)
	if found == nil {
		return []string{}
	}
	job := LintJob{Name: "gdlint", Rule: "gdlint", Files: slices.Clone(paths), Tool: *found, Args: []string{}, WithFiles: true}
	var env *[]string
	if plan.Trusted {
		env = nil
	} else {
		env = new(lintEnv(h, plan.Dirs))
	}
	found2 := lintCommand(h, scope.Root, job, env)
	if found2 == nil {
		return []string{}
	}
	command := *found2
	command.TimeoutNs = 30000000000
	errorValue, err := h.Process.Run(command)
	if err != nil {
		switch failure := err.(type) {
		case sys.Nonzero:
			errorValue = failure.Output
		case sys.IoError:
			*rows = append(*rows, guardFinding(catalog, "AI095", paths[0], 1, "gdlint failed"))
			return []string{"gdlint"}
		}
	}
	if !(errorValue.Status.Exited() && errorValue.Status.Number == 0) {
		msg := rt.Trim(errorValue.Stdout + errorValue.Stderr)
		if msg == "" {
			msg = "gdlint failed"
		}
		msg = guardClipMessage(msg)
		*rows = append(*rows, guardFinding(catalog, "AI095", paths[0], 1, msg))
	}
	return []string{"gdlint"}
}

func guardClipMessage(msg string) string {
	if len(msg) > 800 {
		i := len(msg)
		count := 0
		for i > 0 && count < 800 {
			i--
			if msg[i] < 128 || msg[i] >= 192 {
				count++
			}
		}
		msg = msg[i:len(msg)]
	}
	return msg
}

type GuardReport struct {
	OK              bool          `json:"ok,required"`
	Root            string        `json:"root,required"`
	FilesChecked    int           `json:"files_checked,required"`
	LintersRan      []string      `json:"linters_ran,required"`
	Counts          GateCounts    `json:"counts,required"`
	Findings        []SlopFinding `json:"findings,required"`
	GuardrailPrompt string        `json:"guardrail_prompt,required"`
}

func guardAttachPrompts(catalog []GuardRule, rows *[]SlopFinding) {
	for i := range len(*rows) {
		if found := guardFind(catalog, (*rows)[i].GuardrailID); found != nil {
			(*rows)[i].GuardrailPrompt = guardDirective(catalog[*found])
		}
	}
}

func guardScan(h *Host, opts GateScan, catalog []GuardRule) (byte, error) {
	scope := guardScope(h, opts)
	rows := guardFiles(h, scope, opts.AllFiles || !(len(opts.Files) == 0), catalog, true)
	var linters []string
	if opts.NoLinters {
		linters = []string{}
	} else {
		linters = guardGdlint(h, scope, catalog, &rows)
	}
	counts := gateCounts(rows)
	ok := counts.P0 == 0 && counts.P1 == 0
	var prompt string
	if len(rows) == 0 {
		prompt = ""
	} else {
		prompt = guardPrompt(catalog, rows, 8)
	}
	if opts.JSON {
		guardAttachPrompts(catalog, &rows)
		report := GuardReport{
			OK:              ok,
			Root:            opts.Root,
			FilesChecked:    len(scope.Changed),
			LintersRan:      linters,
			Counts:          counts,
			Findings:        rows,
			GuardrailPrompt: prompt,
		}
		if err := h.Stdio.Write([]byte(prettyJSON(jsonx.Encode(report)) + "\n")); err != nil {
			return 0, err
		}
	} else if opts.Prompt {
		if prompt == "" {
			if err := h.Stdio.Write([]byte("guardrails [OK]: 0 violations.\n")); err != nil {
				return 0, err
			}
		} else if err := h.Stdio.Write([]byte(prompt)); err != nil {
			return 0, err
		}
	} else {
		var status string
		if ok {
			status = "OK"
		} else {
			status = "BLOCKED"
		}
		if err := h.Stdio.Write([]byte("guardrails [" + status + "]: " + strconv.Itoa(len(scope.Changed)) + " file(s) — P0:" + strconv.Itoa(counts.P0) + " P1:" + strconv.Itoa(counts.P1) + " P2:" + strconv.Itoa(counts.P2) + "\n")); err != nil {
			return 0, err
		}
		for _, f := range rows {
			if err := h.Stdio.Write([]byte("  " + f.File + ":" + strconv.Itoa(f.Line) + " [" + f.Severity + ":" + f.GuardrailID + ":" + f.Rule + "] " + f.Message + " -> " + f.Fix + "\n")); err != nil {
				return 0, err
			}
		}
		if !ok && !(prompt == "") {
			if err := h.Stdio.Write([]byte("\n" + prompt)); err != nil {
				return 0, err
			}
		}
	}
	if ok {
		return 0, nil
	}
	return 1, nil
}
