package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type SlopFinding struct {
	Severity        string `json:"severity,required"`
	Rule            string `json:"rule,required"`
	GuardrailID     string `json:"guardrail_id"`
	File            string `json:"file,required"`
	Line            int    `json:"line,required"`
	Message         string `json:"message,required"`
	Fix             string `json:"fix,required"`
	GuardrailPrompt string `json:"guardrail_prompt,omitempty"`
}

type SlopLine struct {
	Number int
	Text   string
}

type SlopRange struct {
	Start int
	End   int
}

var slopJsExts []string = []string{"js", "mjs", "cjs", "jsx", "ts", "tsx"}

var slopConfigs []string = []string{".deepmodebot/ci.yml", ".deepmodebot/policy.xml", ".github/dependabot.yml", "ruff.toml", ".ruff.toml", "pyproject.toml", "tsconfig.json", "biome.json", "eslint.config.js", "eslint.config.mjs", ".eslintrc.json", ".prettierrc", ".pre-commit-config.yaml", "lefthook.yml"}

type GateScan struct {
	Root                string
	Staged              bool
	Base                string
	Files               []string
	NoLinters           bool
	AllowConfig         bool
	AllowWorkflowChange bool
	AllowUntested       bool
	JSON                bool
	Prompt              bool
	Command             string
	AllFiles            bool
	Category            string
	Surface             string
	Out                 string
	Target              string
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *GateScan) SetDefaults() {
	v.Root = "."
	v.Command = "scan"
}

func gateScanValue(flag string, guard bool, args []string, i *int, opts *GateScan) error {
	if !guard && flag != "--root" && flag != "--base" {
		return nil
	}
	if flag == "--base" && !guard && (*i == len(args) || strings.HasPrefix(args[*i], "--")) {
		return UsageError{Message: "--base requires a ref"}
	}
	if *i == len(args) {
		return nil
	}
	switch flag {
	case "--root":
		opts.Root = args[*i]
	case "--base":
		opts.Base = args[*i]
	case "--category":
		opts.Category = args[*i]
	case "--surface":
		opts.Surface = args[*i]
	default:
		opts.Out = args[*i]
	}
	*i++
	return nil
}

func gateScanArgs(args []string, guard bool) (GateScan, error) {
	opts := GateScan{Root: ".", Command: "scan"}
	i := 0
	if guard && !(len(args) == 0) {
		subject := args[0]
		switch subject {
		case "list", "explain", "scan", "prompt", "render-md":
			opts.Command = args[0]
			opts.Prompt = opts.Command == "prompt"
			i++
		default:
		}
	}
	for i < len(args) {
		flag := args[i]
		i++
		switch flag {
		case "--files":
			for i < len(args) && !strings.HasPrefix(args[i], "--") {
				opts.Files = append(opts.Files, args[i])
				i++
			}
		case "--staged":
			opts.Staged = true
		case "--allow-config-change":
			opts.AllowConfig = true
		case "--allow-workflow-change":
			opts.AllowWorkflowChange = true
		case "--allow-untested":
			opts.AllowUntested = true
		case "--all-files":
			opts.AllFiles = true
		case "--json":
			opts.JSON = true
		case "--no-linters":
			opts.NoLinters = true
		case "--prompt":
			opts.Prompt = true
		case "--root", "--base", "--category", "--surface", "--out":
			if err := gateScanValue(flag, guard, args, &i, &opts); err != nil {
				return GateScan{}, err
			}
		default:
			if opts.Command == "explain" && opts.Target == "" && !strings.HasPrefix(flag, "-") {
				opts.Target = flag
			}
		}
	}
	return opts, nil
}

func slopOrder(a, b SlopFinding) int {
	if a.Severity < b.Severity {
		return -1
	}
	if a.Severity > b.Severity {
		return 1
	}
	if a.File < b.File {
		return -1
	}
	if a.File > b.File {
		return 1
	}
	if a.Line < b.Line {
		return -1
	}
	if a.Line > b.Line {
		return 1
	}
	return guardPriority(a, b)
}

func slopCollect(out *[]SlopFinding, rows []SlopFinding) {
	for _, item := range rows {
		*out = append(*out, item)
	}
}

func slopFileStubs(h *Host, changes SlopChanges, rel string, ext, text string, result *SlopTestResult) {
	if !slopTestFile(rel) && (ext == "py" && strings.Contains(text, "NotImplementedError") || ext == "rs" && (strings.Contains(text, "todo!") || strings.Contains(text, "unimplemented!"))) {
		var base string
		if changes.Staged && changes.Baseline == "" {
			base = "HEAD"
		} else {
			base = changes.Baseline
		}
		var old string
		if base == "" {
			old = ""
		} else {
			old = rt.Or(quotaGit(h, changes.Root, []string{"show", base + ":" + rel}), "")
		}
		slopCollect(&result.Findings, slopStubs(rel, old, text))
	}
}

func slopFilePerf(rel string, ext, text string, result *SlopTestResult) {
	other := []string{"py", "rs", "go", "sh", "css", "html", "svelte"}
	if slices.Contains(slopJsExts, ext) || slices.Contains(other, ext) {
		for _, f := range perfScan(rel, text, ext) {
			if f.Severity != "high" {
				continue
			}
			result.Findings = append(result.Findings, SlopFinding{
				Severity: "P1",
				Rule:     f.Rule,
				File:     f.File,
				Line:     f.Line,
				Message:  f.Message,
				Fix:      "Batch DB/async calls or move sync I/O off the hot loop.",
			})
		}
	}
	if slices.Contains(motionExts, ext) {
		_, rows := motionScanFile(rel, text)
		for _, f := range rows {
			if f.Severity == "P0" || f.Severity == "P1" {
				result.Findings = append(result.Findings, f)
			}
		}
	}
}

func slopFile(h *Host, changes SlopChanges, change MovedFile, opts GateScan, count bool, exempt []string, glossary *Glossary, reviewed bool) SlopTestResult {
	rel := change.Rel
	result := SlopTestResult{}
	approved := opts.AllowConfig || opts.AllowWorkflowChange && rel == reviewedCIPath || reviewed && reviewedConfigPath(rel)
	if !approved && (slices.Contains(slopConfigs, rel) || strings.HasPrefix(rel, ".deepmodebot/guardrails/")) {
		result.Findings = append(result.Findings, SlopFinding{
			Severity: "P1",
			Rule:     "config-tamper",
			File:     rel,
			Line:     1,
			Message:  "Guardrail config `" + rel + "` modified without opt-in.",
			Fix:      "Fix code instead of loosening guardrails, or pass --allow-config-change.",
		})
	}
	v, _ := rt.Extension(rel)
	ext := rt.AsciiLower(v)
	found := slopSource(h, changes.Root, rel, changes.Staged, 1048576)
	if found == nil {
		return result
	}
	added := slopAdded(h, changes, rel, *found)
	if len(added) == 0 && !(len(opts.Files) == 0) {
		for _, line := range rt.Lines(*found) {
			added = append(added, SlopLine{Number: len(added) + 1, Text: line})
		}
	}
	slopCollect(&result.Findings, slopAddedRules(rel, ext, *found, added, slices.Contains(exempt, rel)))
	slopFileStubs(h, changes, rel, ext, *found, &result)
	if changes.Staged || !(len(opts.Files) == 0) || !strings.HasPrefix(rel, ".scratch/") {
		slopCollect(&result.Findings, rewardScan(rel, added, change.Hunks, *found, false))
	}
	if glossary != nil {
		glossaryTypes(*glossary, rel, added, &result.Findings)
	}
	if !slopTestFile(rel) {
		slopFilePerf(rel, ext, *found, &result)
	}
	skip := []string{".deepmodebot", "scripts", "docs", "evals"}
	countFile := count && !slices.Contains(skip, rt.Split(rel, "/")[0])
	tests := slopTestScan(rel, ext, *found, added, countFile, changes.Staged)
	result.Production = tests.Production
	result.TestTouched = tests.TestTouched
	slopCollect(&result.Findings, tests.Findings)
	return result
}

func slopHasTests(files []string) bool {
	for _, file := range files {
		if slopTestFile(file) {
			return true
		}
	}
	return false
}

func slopScratchFile(h *Host, root, rel string) []SlopFinding {
	found := slopSource(h, root, rel, false, 16777216)
	if found == nil {
		return []SlopFinding{}
	}
	added, _ := rewardNewFile(*found)
	return rewardScan(rel, added, []RewardHunk{}, *found, false)
}

func slopFiles(h *Host, changes SlopChanges, opts GateScan) []SlopFinding {
	reviewed := false
	if !changes.Staged && len(opts.Files) == 0 && opts.Base == "" &&
		slices.Contains(changes.Changed, reviewedCIPath) && slices.Contains(changes.Changed, reviewedPolicyPath) {
		if pin := h.Env.Var(reviewedConfigEnv); pin != nil {
			reviewed = reviewedConfigMatches(h, changes.Root, changes.Baseline, *pin)
		}
	}
	count := !opts.AllowUntested && len(opts.Files) == 0 && !slopHasTests(changes.Changed)
	exempt := slopAllowedSuppressions(h, changes.Root, changes.Staged)
	glossary := requiredGlossary(h, changes.Root)
	moved := movedFiles(h, changes, changes.Changed)
	scans := rt.ParMap(h.Tasks, moved, func(change MovedFile) SlopTestResult {
		return slopFile(h, changes, change, opts, count, exempt, glossary, reviewed)
	})
	var rows []SlopFinding
	total := 0
	peak := 0
	file := ""
	tested := false
	for i := range len(scans) {
		scan := scans[i]
		total += scan.Production
		if scan.Production > peak {
			peak = scan.Production
			file = changes.Changed[i]
		}
		if scan.TestTouched {
			tested = true
		}
		slopCollect(&rows, scan.Findings)
	}
	rows = movedDrop(h, changes, moved, rows)
	if total >= 30 && !tested && slopHasTests(changes.Tracked) {
		rows = append(rows, SlopFinding{
			Severity: "P1",
			Rule:     "untested-code-diff",
			File:     file,
			Line:     1,
			Message:  "At least 30 production lines were added without changing any tests.",
			Fix:      "Add behavioral regression tests or pass --allow-untested for an approved exception.",
		})
	}
	if !changes.Staged && len(opts.Files) == 0 {
		scripts, warnings := rewardScratch(h, changes.Root, false)
		slopCollect(&rows, warnings)
		for _, found := range rt.ParMap(h.Tasks, scripts, func(rel string) []SlopFinding { return slopScratchFile(h, changes.Root, rel) }) {
			slopCollect(&rows, found)
		}
	}
	slopCollect(&rows, rewardContracts(h, changes.Root))
	slopCollect(&rows, structureRequired(h, changes.Root, changes.Staged, changes.Changed))
	slopCollect(&rows, slopPolicy(h, changes.Root, changes.Changed, changes.Staged))
	return rows
}

type GateCounts struct {
	P0 int `json:"P0"`
	P1 int `json:"P1"`
	P2 int `json:"P2"`
}

func gateCounts(rows []SlopFinding) GateCounts {
	counts := GateCounts{}
	for _, f := range rows {
		switch f.Severity {
		case "P0":
			counts.P0++
		case "P1":
			counts.P1++
		case "P2":
			counts.P2++
		default:
		}
	}
	return counts
}

type SlopReport struct {
	OK              bool          `json:"ok,required"`
	Engine          string        `json:"engine"`
	FilesChecked    int           `json:"files_checked,required"`
	Linters         []string      `json:"linters,required"`
	Counts          GateCounts    `json:"counts,required"`
	Findings        []SlopFinding `json:"findings,required"`
	GuardrailPrompt string        `json:"guardrail_prompt,required"`
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *SlopReport) SetDefaults() {
	v.Engine = "rust-parallel"
}

func slopReport(h *Host, opts GateScan, catalog []GuardRule) (SlopReport, int, error) {
	changes, err := slopChanges(h, opts.Root, opts.Staged, opts.Files, opts.Base)
	if err != nil {
		return SlopReport{}, 0, err
	}
	findings := slopFiles(h, changes, opts)
	var explicit *[]string
	if len(opts.Files) == 0 {
		explicit = nil
	} else {
		explicit = new(slices.Clone(changes.Changed))
	}
	var base *string
	if opts.Staged || !(len(opts.Files) == 0) || changes.Baseline == "" {
		base = nil
	} else {
		base = new(changes.Baseline)
	}
	slopCollect(&findings, simCheck(h, changes.Root, explicit, opts.Staged, base).Findings)
	v, err := slopQuality(h, changes, opts)
	if err != nil {
		return SlopReport{}, 0, err
	}
	slopCollect(&findings, v)
	var linters []string
	if !opts.NoLinters {
		results := slopLinters(h, opts.Root, changes.Changed)
		linters = results.Names
		slopCollect(&findings, results.Findings)
	}
	slices.SortStableFunc(findings, slopOrder)
	hints := guardHints()
	for i := range len(findings) {
		if found := guardMatch(catalog, findings[i].Rule, findings[i].Message, hints); found != nil {
			findings[i].GuardrailID = catalog[*found].ID
		}
	}
	standard := len(findings)
	var seen rt.Set[string]
	for _, f := range findings {
		seen.Insert(f.File + "\x00" + strconv.Itoa(f.Line) + "\x00" + f.Rule)
	}
	extra := guardFiles(h, changes, !(len(opts.Files) == 0), catalog, false)
	slices.SortStableFunc(extra, slopOrder)
	for _, f2 := range extra {
		key := f2.File + "\x00" + strconv.Itoa(f2.Line) + "\x00" + f2.Rule
		if seen.Has(key) {
			continue
		}
		seen.Insert(key)
		findings = append(findings, f2)
	}
	counts := gateCounts(findings)
	ok := counts.P0 == 0 && counts.P1 == 0
	var prompt string
	if ok {
		prompt = ""
	} else {
		prompt = guardPrompt(catalog, findings, 8)
	}
	return SlopReport{
		OK:              ok,
		FilesChecked:    len(changes.Changed),
		Linters:         linters,
		Counts:          counts,
		Findings:        findings,
		GuardrailPrompt: prompt,
		Engine:          "rust-parallel",
	}, standard, nil
}

func slopOutput(opts GateScan, r SlopReport, standard int) string {
	if opts.JSON {
		return jsonx.Encode(r) + "\n"
	}
	if opts.Prompt {
		if r.GuardrailPrompt == "" {
			return "slop-gate [OK]: 0 blocking guardrail violations.\n"
		}
		return r.GuardrailPrompt
	}
	var status string
	if r.OK {
		status = "OK"
	} else {
		status = "BLOCKED"
	}
	var output strings.Builder
	output.WriteString("dmb-gate slop [" + status + "]: " + strconv.Itoa(r.FilesChecked) + " file(s), linters=[" + strings.Join(r.Linters, ", ") + "] — P0:" + strconv.Itoa(r.Counts.P0) + " P1:" + strconv.Itoa(r.Counts.P1) + " P2:" + strconv.Itoa(r.Counts.P2) + "\n")
	for i := range len(r.Findings) {
		f := r.Findings[i]
		var id string
		if i < standard {
			id = ""
		} else {
			id = f.GuardrailID + ":"
		}
		output.WriteString("  " + f.File + ":" + strconv.Itoa(f.Line) + " [" + f.Severity + ":" + id + f.Rule + "] " + f.Message + " -> " + f.Fix + "\n")
	}
	if !(r.GuardrailPrompt == "") {
		output.WriteString("\n" + r.GuardrailPrompt)
	}
	return output.String()
}
