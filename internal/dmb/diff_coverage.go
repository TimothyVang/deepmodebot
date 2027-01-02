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

type CoverageHunk struct {
	StartLine int `json:"start_line,required"`
	EndLine   int `json:"end_line,required"`
}

type CoverageFile struct {
	Path              string         `json:"path,required"`
	ChangedLines      int            `json:"changed_lines"`
	InstrumentedLines int            `json:"instrumented_lines"`
	CoveredLines      int            `json:"covered_lines"`
	UncoveredLines    int            `json:"uncovered_lines"`
	CoveragePercent   float64        `json:"coverage_percent"`
	UncoveredHunks    []CoverageHunk `json:"uncovered_hunks"`
}

type DiffCoverageReport struct {
	Format                   string         `json:"format,required"`
	TotalChangedLines        int            `json:"total_changed_lines"`
	InstrumentedChangedLines int            `json:"instrumented_changed_lines"`
	CoveredChangedLines      int            `json:"covered_changed_lines"`
	UncoveredChangedLines    int            `json:"uncovered_changed_lines"`
	CoveragePercent          float64        `json:"coverage_percent"`
	Files                    []CoverageFile `json:"files"`
}

func coveragePath(raw string) string {
	s := rt.Replace(rt.Trim(raw), "\\", "/")
	i := 0
	for i+1 < len(s) && s[i] == 46 && s[i+1] == 47 {
		i += 2
	}
	for i < len(s) && s[i] == 47 {
		i++
	}
	return s[i:len(s)]
}

func coverageUnquote(raw string) string {
	text := rt.Trim(raw)
	if !strings.HasPrefix(text, "\"") {
		return rt.Trim(rt.Split(text, "\t")[0])
	}
	out := []byte(nil)
	i := 1
	for i < len(text) {
		b := text[i]
		i++
		if b == 34 {
			break
		}
		if b != 92 || i == len(text) {
			out = append(out, b)
			continue
		}
		esc := text[i]
		if esc >= 48 && esc <= 55 {
			var value uint32
			stop := min(len(text), i+3)
			for i < stop && text[i] >= 48 && text[i] <= 55 {
				value = value*8 + uint32(text[i]) - 48
				i++
			}
			out = append(out, byte(value%256))
		} else {
			i++
			var decoded byte
			switch esc {
			case 97:
				decoded = 7
			case 98:
				decoded = 8
			case 116:
				decoded = 9
			case 110:
				decoded = 10
			case 118:
				decoded = 11
			case 102:
				decoded = 12
			case 114:
				decoded = 13
			default:
				decoded = esc
			}
			out = append(out, decoded)
		}
	}
	return rt.Lossy(out)
}

type CoverageCursor struct {
	Old       int
	Remaining int
	Number    int
}

func coverageAdvance(cursor *CoverageCursor) {
	if cursor.Number < math.MaxInt {
		cursor.Number++
	}
	cursor.Remaining--
}

// Consume payload before inspecting filenames: an addition may start with "+++".
func coveragePayload(cursor *CoverageCursor, line string, tracked bool, numbers *[]int) bool {
	if cursor.Old == 0 && cursor.Remaining == 0 {
		return false
	}
	if strings.HasPrefix(line, "+") && cursor.Remaining > 0 {
		if tracked {
			*numbers = append(*numbers, cursor.Number)
		}
		coverageAdvance(cursor)
		return true
	}
	if strings.HasPrefix(line, "-") && cursor.Old > 0 {
		cursor.Old--
		return true
	}
	if (strings.HasPrefix(line, " ") || line == "") && cursor.Old > 0 && cursor.Remaining > 0 {
		cursor.Old--
		coverageAdvance(cursor)
		return true
	}
	if strings.HasPrefix(line, "\\") {
		return true
	}
	cursor.Old = 0
	cursor.Remaining = 0
	return false
}

func coverageDiffPath(line string) *string {
	if strings.HasPrefix(line, "+++ ") {
		name := coverageUnquote(line[4:len(line)])
		if name == "/dev/null" {
			return nil
		}
		var v string
		if strings.HasPrefix(name, "b/") {
			v = name[2:len(name)]
		} else {
			v = name
		}
		return new(coveragePath(v))
	}
	v, v2 := rt.Find(line[11:len(line)], " b/")
	if result := rt.TryOK(v, v2, rt.NotFound{}); result.Err == nil {
		return new(coveragePath(line[result.Value+14 : len(line)]))
	}
	return nil
}

func coverageAdded(diff string) rt.Map[string, []int] {
	var out rt.Map[string, []int]
	var file *string
	var numbers []int
	cursor := CoverageCursor{}
	hunk := compileRule(`^@@ -\d+(?:,(\d+))? \+(\d+)(?:,(\d+))? @@`)
	for _, line := range rt.Lines(diff) {
		if coveragePayload(&cursor, line, file != nil, &numbers) {
			continue
		}
		if strings.HasPrefix(line, "diff --git ") || strings.HasPrefix(line, "+++ ") {
			if file != nil && !(len(numbers) == 0) {
				out.Insert(*file, numbers)
			}
			file = coverageDiffPath(line)
			if file != nil {
				found := out.Remove(*file)
				if found == nil {
					found = new([]int{})
				}
				numbers = *found
			} else {
				numbers = []int{}
			}
		} else if strings.HasPrefix(line, "@@ ") {
			found := findRule(hunk, line, 0)
			if found == nil {
				continue
			}
			coverageMoveCursor(&cursor, found)
		}
	}
	if file != nil && !(len(numbers) == 0) {
		out.Insert(*file, numbers)
	}
	return out
}

func coverageMoveCursor(cursor *CoverageCursor, found *Hit) {
	hit := *found
	v, err := rt.ParseCount(hit.Groups[1])
	if err != nil {
		v = 1
	}
	cursor.Old = v
	v2, err := rt.ParseCount(hit.Groups[2])
	if err != nil {
		v2 = 1
	}
	cursor.Number = v2
	v3, err := rt.ParseCount(hit.Groups[3])
	if err != nil {
		v3 = 1
	}
	cursor.Remaining = v3
}

// Only the distinction between zero and positive counts affects the report.
// Retain ranges so even very wide Go statements cost one record per statement.
type CoverageRange struct {
	First   int
	Last    int
	Covered bool
}

type CoverageData struct {
	Paths  rt.Map[string, int]
	Ranges [][]CoverageRange
}

func coverageRecord(data *CoverageData, path string, first int, last, count int) {
	id, ok := data.Paths.Get(path)
	if !ok {
		index := len(data.Ranges)
		data.Paths.Insert(path, index)
		data.Ranges = append(data.Ranges, []CoverageRange{})
		id = index
	}
	data.Ranges[id] = append(data.Ranges[id], CoverageRange{First: first, Last: last, Covered: count > 0})
}

func coverageLcov(text string, data *CoverageData) {
	var file *string
	for _, raw := range rt.Lines(text) {
		line := rt.Trim(raw)
		if strings.HasPrefix(line, "SF:") {
			file = new(coveragePath(line[3:len(line)]))
		} else if line == "end_of_record" {
			file = nil
		} else if strings.HasPrefix(line, "DA:") {
			if file == nil {
				continue
			}
			parts := rt.Split(line[3:len(line)], ",")
			if len(parts) < 2 {
				continue
			}
			n, err := rt.ParseCount(rt.Trim(parts[0]))
			if err != nil {
				continue
			}
			hits, err := rt.ParseCount(rt.Trim(parts[1]))
			if err != nil {
				continue
			}
			coverageRecord(data, *file, n, n, hits)
		}
	}
}

func coverageCobertura(xml string, data *CoverageData) {
	classTag := compileRule(`<class\b[^>]*\bfilename="([^"]+)"`)
	lineTag := compileRule(`<line\b[^>]*\bnumber="(\d+)"[^>]*\bhits="(\d+)"|<line\b[^>]*\bhits="(\d+)"[^>]*\bnumber="(\d+)"`)
	var file *string
	for _, part := range rt.Split(xml, "<") {
		if strings.HasPrefix(part, "/class>") {
			file = nil
			continue
		}
		if !strings.HasPrefix(part, "class") && !strings.HasPrefix(part, "line") {
			continue
		}
		tag := "<" + part
		if strings.HasPrefix(part, "class") {
			if found := findRule(classTag, tag, 0); found != nil {
				file = new(coveragePath(found.Groups[1]))
			}
		} else if file != nil {
			found := findRule(lineTag, tag, 0)
			if found == nil {
				continue
			}
			hit := *found
			reverse := hit.Groups[1] == ""
			var v int
			if reverse {
				v = 4
			} else {
				v = 1
			}
			n, err := rt.ParseCount(hit.Groups[v])
			if err != nil {
				continue
			}
			var v2 int
			if reverse {
				v2 = 3
			} else {
				v2 = 2
			}
			hits, err := rt.ParseCount(hit.Groups[v2])
			if err != nil {
				continue
			}
			coverageRecord(data, *file, n, n, hits)
		}
	}
}

func coverageParse(text, hint string) (string, CoverageData, error) {
	data := CoverageData{Paths: rt.Map[string, int]{}}
	fmtValue := hint
	fmtValue = coverageDetectFormat(text, fmtValue)
	if fmtValue == "lcov" {
		coverageLcov(text, &data)
	} else if fmtValue == "cobertura" {
		coverageCobertura(text, &data)
	} else {
		pattern := compileRule(`^(.+):(\d+)\.\d+,(\d+)\.\d+\s+\d+\s+(\d+)\s*$`)
		for _, raw := range rt.Lines(text) {
			line := rt.Trim(raw)
			if line == "" || strings.HasPrefix(line, "mode:") {
				continue
			}
			found := findRule(pattern, line, 0)
			if found == nil {
				continue
			}
			hit := *found
			fmtValue = "gocover"
			first, _ := rt.ParseCount(hit.Groups[2])
			last, _ := rt.ParseCount(hit.Groups[3])
			if first == 0 || last < first {
				continue
			}
			v2 := coveragePath(hit.Groups[1])
			v, _ := rt.ParseCount(hit.Groups[4])
			coverageRecord(&data, v2, first, last, v)
		}
		if fmtValue == "" {
			return "", CoverageData{}, DbError{Message: "unable to detect coverage report format (expected LCOV, Cobertura XML, or Go coverprofile)"}
		}
		fmtValue = "gocover"
	}
	return fmtValue, data, nil
}

func coverageDetectFormat(text, fmtValue string) string {
	if !ciIn([]string{"go", "gocover", "lcov", "cobertura"}, fmtValue) {
		trimmed := rt.Trim(text)
		if strings.HasPrefix(trimmed, "mode:") {
			fmtValue = "gocover"
		} else if strings.HasPrefix(trimmed, "<") || strings.Contains(text, "<coverage") || strings.Contains(text, "<class ") {
			fmtValue = "cobertura"
		} else if strings.Contains(text, "SF:") && strings.Contains(text, "DA:") {
			fmtValue = "lcov"
		} else {
			fmtValue = ""
		}
	}
	return fmtValue
}

func coveragePercent(changed int, measured, covered int) float64 {
	if measured == 0 {
		if changed == 0 {
			return 100.0
		}
		return 0.0
	}
	return math.Round(float64(covered)*10000.0/float64(measured)) / 100.0
}

func coverageMatch(path string, paths rt.Map[string, int], keys []string) *int {
	v, v2 := paths.Get(path)
	if result := rt.TryOK(v, v2, rt.NotFound{}); result.Err == nil {
		return new(result.Value)
	}
	suffix := "/" + path
	for _, key := range keys {
		if strings.HasSuffix(key, suffix) || strings.HasSuffix(path, "/"+key) {
			v3, ok := paths.Get(key)
			if !ok {
				return nil
			}
			return new(v3)
		}
	}
	return nil
}

func coverageFile(path string, lines *[]int, ranges []CoverageRange) CoverageFile {
	row := CoverageFile{Path: path}
	rt.Sort(*lines)
	next := 0
	var measured *int
	var positive *int
	for i := range len(*lines) {
		n := (*lines)[i]
		if i > 0 && n == (*lines)[i-1] {
			continue
		}
		row.ChangedLines++
		for next < len(ranges) && ranges[next].First <= n {
			span := ranges[next]
			measured = new(max(rt.Or(measured, 0), span.Last))
			if span.Covered {
				positive = new(max(rt.Or(positive, 0), span.Last))
			}
			next++
		}
		if measured == nil || rt.Or(measured, 0) < n {
			continue
		}
		row.InstrumentedLines++
		if positive != nil && rt.Or(positive, 0) >= n {
			row.CoveredLines++
			continue
		}
		row.UncoveredLines++
		lenValue := len(row.UncoveredHunks)
		if lenValue > 0 && n > 0 && row.UncoveredHunks[lenValue-1].EndLine == n-1 {
			row.UncoveredHunks[lenValue-1].EndLine = n
		} else {
			row.UncoveredHunks = append(row.UncoveredHunks, CoverageHunk{StartLine: n, EndLine: n})
		}
	}
	row.CoveragePercent = coveragePercent(row.ChangedLines, row.InstrumentedLines, row.CoveredLines)
	return row
}

func coverageReport(fmtValue, diff string, data *CoverageData) DiffCoverageReport {
	report := DiffCoverageReport{Format: fmtValue}
	added := coverageAdded(diff)
	files := slices.Clone(added.Keys())
	rt.Sort(files)
	keys := slices.Clone(data.Paths.Keys())
	rt.Sort(keys)
	for i := range len(data.Ranges) {
		slices.SortStableFunc(data.Ranges[i], func(a CoverageRange, b CoverageRange) int {
			if a.First < b.First {
				return -1
			}
			if a.First > b.First {
				return 1
			}
			return 0
		})
	}
	for _, path := range files {
		found := added.Remove(path)
		if found == nil {
			continue
		}
		lines := *found
		var row CoverageFile
		if found2 := coverageMatch(path, data.Paths, keys); found2 != nil {
			row = coverageFile(path, &lines, data.Ranges[*found2])
		} else {
			row = coverageFile(path, &lines, []CoverageRange{})
		}
		report.TotalChangedLines += row.ChangedLines
		report.InstrumentedChangedLines += row.InstrumentedLines
		report.CoveredChangedLines += row.CoveredLines
		report.UncoveredChangedLines += row.UncoveredLines
		report.Files = append(report.Files, row)
	}
	report.CoveragePercent = coveragePercent(report.TotalChangedLines, report.InstrumentedChangedLines, report.CoveredChangedLines)
	return report
}

func coverageDecimal(n float64, two bool) string {
	var scale int
	if two {
		scale = 100
	} else {
		scale = 10
	}
	scaled := n * float64(scale)
	rounded := math.RoundToEven(scaled)
	if math.Abs(rounded-scaled) == 0.5 {
		var residual float64
		if two {
			residual = 64.0*n - scaled + 32.0*n + 4.0*n
		} else {
			residual = 8.0*n - scaled + 2.0*n
		}
		if residual < 0.0 {
			rounded = scaled - 0.5
		}
		if residual > 0.0 {
			rounded = scaled + 0.5
		}
	}
	v := int(rounded)
	tail := strconv.Itoa(scale + v%scale)
	return strconv.Itoa(v/scale) + "." + tail[1:len(tail)]
}

func coverageText(report DiffCoverageReport) string {
	var out strings.Builder
	out.WriteString("diff-coverage (" + report.Format + "): " + coverageDecimal(report.CoveragePercent, true) + "% (" + strconv.Itoa(report.CoveredChangedLines) + "/" + strconv.Itoa(report.InstrumentedChangedLines) + " instrumented changed lines covered, " + strconv.Itoa(report.TotalChangedLines) + " total changed)\n")
	for _, file := range report.Files {
		if len(file.UncoveredHunks) == 0 {
			continue
		}
		var ranges []string
		for _, hValue := range file.UncoveredHunks {
			var v string
			if hValue.StartLine == hValue.EndLine {
				v = strconv.Itoa(hValue.StartLine)
			} else {
				v = strconv.Itoa(hValue.StartLine) + "-" + strconv.Itoa(hValue.EndLine)
			}
			ranges = append(ranges, v)
		}
		out.WriteString("  " + file.Path + " (" + coverageDecimal(file.CoveragePercent, false) + "%): uncovered lines " + strings.Join(ranges, ", ") + "\n")
	}
	return out.String()
}

type CoverageOptions struct {
	Repo    string
	Diff    *string
	Base    *string
	Head    *string
	File    *string
	Hint    string
	Minimum *float64
	JSON    bool
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *CoverageOptions) SetDefaults() {
	v.Repo = "."
}

func coverageOptions(args []string) (CoverageOptions, error) {
	opts := CoverageOptions{Repo: "."}
	i := 0
	for i < len(args) {
		arg := args[i]
		i++
		if arg == "--json" {
			opts.JSON = true
			continue
		}
		if arg == "--min-pct" && i == len(args) {
			return CoverageOptions{}, UsageError{Message: "--min-pct requires a finite number in 0..=100"}
		}
		unexpected := "unknown argument " + simDebug(arg)
		if i == len(args) {
			return CoverageOptions{}, UsageError{Message: unexpected}
		}
		value := args[i]
		i++
		switch arg {
		case "--diff":
			opts.Diff = new(value)
		case "--repo":
			opts.Repo = value
		case "--base":
			opts.Base = new(value)
		case "--head":
			opts.Head = new(value)
		case "--coverage", "--lcov", "--cobertura", "--gocover":
			opts.File = new(value)
			if arg == "--coverage" {
				opts.Hint = ""
			} else {
				opts.Hint = arg[2:len(arg)]
			}
		case "--min-pct":
			n, err := rt.ParseFloat(rt.Trim(value))
			if err != nil {
				n = -1.0
			}
			if !rt.IsFinite(n) || n < 0.0 || n > 100.0 {
				return CoverageOptions{}, UsageError{Message: "invalid --min-pct " + simDebug(value) + " (expected finite number in 0..=100)"}
			}
			opts.Minimum = new(n)
		default:
			return CoverageOptions{}, UsageError{Message: unexpected}
		}
	}
	if opts.File == nil {
		return CoverageOptions{}, UsageError{Message: "pass --coverage, --lcov, --cobertura, or --gocover"}
	}
	return opts, nil
}

func coverageRead(h *Host, path, label string) (string, error) {
	data, err := h.Fs.Read(path)
	if err != nil {
		failure := err.(sys.IoError)
		detail := gateMapError(failure.Kind)
		if failure.Kind == sys.NotFound {
			if sys.Target() == sys.Windows {
				detail = "The system cannot find the file specified. (os error 2)"
			} else {
				detail = "No such file or directory (os error 2)"
			}
		}
		return "", DbError{Message: "failed reading " + label + path + ": " + detail}
	}
	v, err := rt.Text(data)
	if err != nil {
		return "", DbError{Message: "failed reading " + label + path + ": stream did not contain valid UTF-8"}
	}
	return v, nil
}

func coverageCollect(h *Host, opts CoverageOptions) (DiffCoverageReport, error) {
	text, err := coverageRead(h, rt.Or(opts.File, ""), "")
	if err != nil {
		return DiffCoverageReport{}, err
	}
	fmtValue, data, err := coverageParse(text, opts.Hint)
	if err != nil {
		return DiffCoverageReport{}, err
	}
	var diff string
	if opts.Diff != nil {
		v, err := coverageRead(h, *opts.Diff, "diff ")
		if err != nil {
			return DiffCoverageReport{}, err
		}
		diff = v
	} else {
		root, err := coverageGitRoot(h, opts.Repo)
		if err != nil {
			return DiffCoverageReport{}, err
		}
		var rangeValue string
		if opts.Base != nil {
			if opts.Head != nil {
				rangeValue = *opts.Base + "..." + *opts.Head
			} else {
				rangeValue = *opts.Base
			}
		} else {
			rangeValue = "HEAD"
		}
		ok, stdout, stderr := coverageGit(h, root, []string{"-c", "core.quotepath=false", "diff", "--no-color", "-U0", "--end-of-options", rangeValue})
		if !ok {
			return DiffCoverageReport{}, DbError{Message: "git diff failed: " + rt.Trim(stderr)}
		}
		diff = stdout
	}
	return coverageReport(fmtValue, diff, &data), nil
}

func coverageReportCLI(h *Host, args []string) (byte, error) {
	opts, err := coverageOptions(args)
	if err != nil {
		failure := err.(UsageError)
		h.Stdio.Eprintln("diff-coverage report: " + failure.Message)
		return 2, nil
	}
	report, err := coverageCollect(h, opts)
	if err != nil {
		failure := err.(DbError)
		h.Stdio.Eprintln("diff-coverage report: " + failure.Message)
		return 1, nil
	}
	if opts.JSON {
		if err := h.Stdio.Write([]byte(prettyJSON(jsonx.Encode(report)) + "\n")); err != nil {
			return 0, err
		}
	} else if err := h.Stdio.Write([]byte(coverageText(report))); err != nil {
		return 0, err
	}
	if opts.Minimum != nil && report.CoveragePercent+2.220446049250313e-16 < *opts.Minimum {
		h.Stdio.Eprintln("diff-coverage: " + coverageDecimal(report.CoveragePercent, true) + "% is below required minimum " + coverageDecimal(*opts.Minimum, true) + "%")
		return 1, nil
	}
	return 0, nil
}
