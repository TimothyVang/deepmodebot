package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

const secUsage string = "[PATH] [--root DIR] [--strict] [--advisory] [--json]"

type SecReport struct {
	OK           bool         `json:"ok,required"`
	FilesScanned int          `json:"files_scanned,required"`
	Errors       int          `json:"errors,required"`
	Warnings     int          `json:"warnings,required"`
	Findings     []SecFinding `json:"findings,required"`
}

type SecUnit struct {
	Scanned  bool
	Findings []SecFinding
}

func secTestFile(name string) bool {
	if strings.HasPrefix(name, "test_") {
		return true
	}
	for _, suffix := range []string{"_test.py", "_test.go", ".test.ts", ".test.js", ".test.mjs", ".test.tsx"} {
		if strings.HasSuffix(name, suffix) {
			return true
		}
	}
	return false
}

func secWorkflowPath(rel string) bool {
	low := rt.AsciiLower(rel)
	return strings.HasPrefix(rel, ".github/workflows/") && len(rt.Split(rel, "/")) == 3 && (strings.HasSuffix(low, ".yml") || strings.HasSuffix(low, ".yaml"))
}

func secKind(rel string) string {
	if secWorkflowPath(rel) {
		return "workflow"
	}
	v, _ := rt.FileName(rel)
	name := rt.AsciiLower(v)
	if secTestFile(name) {
		return ""
	}
	if name == "wrangler.toml" || name == "wrangler.json" || name == "wrangler.jsonc" {
		return "wrangler"
	}
	if strings.HasPrefix(name, ".env") {
		return "env"
	}
	v2, _ := rt.Extension(name)
	if slices.Contains(secExts, rt.AsciiLower(v2)) {
		return "code"
	}
	return ""
}

func secFile(h *Host, rules SecRules, root, rel string) SecUnit {
	none := SecUnit{Scanned: false, Findings: []SecFinding{}}
	path := nativeJoin(root, rel)
	kind := secKind(rel)
	info, err := h.Fs.Stat(path)
	if err != nil {
		return none
	}
	if kind == "code" && info.Len > 2000000 {
		return none
	}
	bytesValue, err := h.Fs.Read(path)
	if err != nil {
		return none
	}
	text, err := rt.Text(bytesValue)
	if err != nil {
		return none
	}
	var findings []SecFinding
	switch kind {
	case "workflow":
		findings = secScanWorkflow(rules, rel, text)
	case "wrangler":
		findings = secScanWrangler(rules, rel, text)
	case "env":
		findings = secScanEnv(rules, rel, text)
	default:
		v, _ := rt.Extension(rel)
		findings = secScanCode(rules, rel, rt.AsciiLower(v), text)
	}
	return SecUnit{Scanned: true, Findings: findings}
}

func secOrder(a, b SecFinding) int {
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
	if a.Rule < b.Rule {
		return -1
	}
	if a.Rule > b.Rule {
		return 1
	}
	return 0
}

func secScan(h *Host, root string, strict bool) SecReport {
	rules := secRules()
	var paths []string
	for _, rel := range gateWalkFiles(h, root, []string{}) {
		if strings.HasPrefix(rel, "vendor/") || strings.Contains(rel, "/vendor/") || secKind(rel) == "" {
			continue
		}
		paths = append(paths, rel)
	}
	units := rt.ParMap(h.Tasks, paths, func(rel2 string) SecUnit { return secFile(h, rules, root, rel2) })
	report := SecReport{OK: true, FilesScanned: 0, Errors: 0, Warnings: 0, Findings: []SecFinding{}}
	for _, unit := range units {
		if unit.Scanned {
			report.FilesScanned++
		}
		for _, row := range unit.Findings {
			if row.Severity == "error" {
				report.Errors++
			} else {
				report.Warnings++
			}
			report.Findings = append(report.Findings, row)
		}
	}
	slices.SortStableFunc(report.Findings, secOrder)
	report.OK = report.Errors == 0 && (!strict || report.Warnings == 0)
	return report
}

func secRoot(args []string) string {
	root := "."
	i := 0
	for i < len(args) {
		if args[i] == "--root" {
			i++
			root = args[i]
		} else if !strings.HasPrefix(args[i], "-") {
			root = args[i]
		}
		i++
	}
	return root
}

func secCLI(h *Host, args []string) (byte, error) {
	v, err := gateUsage(h, "sec", args, secUsage, []string{"--strict", "--advisory", "--json"}, []string{"--root"})
	if err != nil {
		return 0, err
	}
	if v != nil {
		return *v, nil
	}
	v2, err := realPath(h, secRoot(args))
	if err != nil {
		return 0, err
	}
	report := secScan(h, v2, slices.Contains(args, "--strict"))
	if slices.Contains(args, "--json") {
		if err := h.Stdio.Write([]byte(prettyJSON(jsonx.Encode(report)) + "\n")); err != nil {
			return 0, err
		}
	} else {
		var status string
		if report.OK {
			status = "OK"
		} else {
			status = "FAIL"
		}
		if err := h.Stdio.Write([]byte("dmb-gate sec [" + status + "]: " + strconv.Itoa(report.FilesScanned) + " file(s), " + strconv.Itoa(report.Errors) + " error(s), " + strconv.Itoa(report.Warnings) + " warning(s)\n")); err != nil {
			return 0, err
		}
		for _, f := range report.Findings {
			if err := h.Stdio.Write([]byte("  [" + rt.AsciiUpper(f.Severity) + "] " + f.File + ":" + strconv.Itoa(f.Line) + " (" + f.Rule + " / " + f.Cwe + "): " + f.Message + "\n")); err != nil {
				return 0, err
			}
		}
	}
	if report.OK || slices.Contains(args, "--advisory") {
		return 0, nil
	}
	return 1, nil
}
