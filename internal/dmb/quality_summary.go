package dmb

import (
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func cqTestPath(rel string) bool {
	parts := rt.Split(rt.AsciiLower(rt.Replace(rel, "\\", "/")), "/")
	name, _ := rt.Pop(&parts)
	if strings.HasSuffix(name, ".blood") && setupTestStem(name) {
		return true
	}
	for _, dir := range parts {
		switch dir {
		case "test", "tests", "spec", "specs", "__tests__", "fixture", "fixtures":
			return true
		default:
		}
	}
	end := len(name)
	for i := 1; i < end; i++ {
		if name[i] != 46 || i+1 == len(name) {
			continue
		}
		stem := name[:i]
		if len(stem) > 5 && (strings.HasPrefix(stem, "test_") || strings.HasSuffix(stem, "_test") || strings.HasSuffix(stem, ".test") || strings.HasSuffix(stem, ".spec")) {
			return true
		}
	}
	return false
}

func cqFileSummary(rel string, isTest bool, lines int, functions []CqFunction) CqFileSummary {
	row := CqFileSummary{
		File:            rel,
		IsTest:          isTest,
		Lines:           lines,
		Functions:       len(functions),
		CognitiveTotal:  0,
		CognitiveMax:    0,
		CyclomaticTotal: 0,
		CyclomaticMax:   0,
		NestingMax:      0,
		NpathMax:        0,
		ExitsTotal:      0,
		TrivialWrappers: 0,
	}
	for _, f := range functions {
		row.CognitiveTotal += f.Cognitive
		row.CognitiveMax = max(f.Cognitive, row.CognitiveMax)
		row.CyclomaticTotal += f.Cyclomatic
		row.CyclomaticMax = max(f.Cyclomatic, row.CyclomaticMax)
		row.NestingMax = max(f.Nesting, row.NestingMax)
		row.NpathMax = max(f.Npath, row.NpathMax)
		row.ExitsTotal += f.Exits
		if f.TrivialWrapper {
			row.TrivialWrappers++
		}
	}
	return row
}

func cqPct(part, total float64) float64 {
	if total > 0.0 {
		return math.Round(part/total*100.0*10.0) / 10.0
	}
	return 0.0
}

func cqErosion(functions []CqFunction) CqErosionMetrics {
	var total float64
	var high float64
	tiny := 0
	count := 0
	var wrappers []string
	var positive []int
	sum := 0
	for _, f := range functions {
		mass := float64(f.Cyclomatic) * math.Sqrt(float64(max(1, f.Lines)))
		total += mass
		if f.Cyclomatic > 10 {
			high += mass
		}
		if f.Lines <= 3 {
			tiny++
		}
		if f.Cognitive > 0 {
			positive = append(positive, f.Cognitive)
			sum += f.Cognitive
		}
		if f.TrivialWrapper {
			count++
			if count <= 10 {
				wrappers = append(wrappers, f.Name+" ("+f.File+":"+strconv.Itoa(f.Line)+")")
			}
		}
	}
	top := 0
	if len(positive) > 1 {
		rt.Sort(positive)
		n := (len(positive) + 4) / 5
		for i := range n {
			top += positive[len(positive)-1-i]
		}
	}
	return CqErosionMetrics{
		MassCc:                 math.Round(total*100.0) / 100.0,
		HighCcMassPct:          cqPct(high, total),
		Top20CognitiveSharePct: cqPct(float64(top), float64(sum)),
		TrivialWrappersCount:   count,
		TrivialWrappers:        wrappers,
		TinyFunctionsPct:       cqPct(float64(tiny), float64(len(functions))),
	}
}

func cqWorstTie(a, b CqFunction) bool {
	if a.Cognitive != b.Cognitive {
		return a.Cognitive > b.Cognitive
	}
	if a.Lines != b.Lines {
		return a.Lines > b.Lines
	}
	return gatePathOrder(a.File+"::"+a.Name, b.File+"::"+b.Name) != -1
}

func cqSummarize(functions []CqFunction, keys []string) rt.Map[string, CqMetricSummary] {
	var result rt.Map[string, CqMetricSummary]
	for _, m := range keys {
		peak := 0
		worst := 0
		// Accumulate NPath in base 10^18 so a series of saturated functions cannot overflow.
		carry := 0
		sum := 0
		for i := range len(functions) {
			value := cqMetric(functions[i], m)
			sum += value
			if sum >= cqCap {
				carry++
				sum -= cqCap
			}
			if value > peak || value == peak && cqWorstTie(functions[i], functions[worst]) {
				worst = i
				peak = value
			}
		}
		var avg float64
		var location *CqWorstLocation
		if !(len(functions) == 0) {
			f := functions[worst]
			location = new(CqWorstLocation{Name: f.Name, File: f.File, Line: f.Line})
			avg = (float64(carry)*float64(cqCap) + float64(sum)) / float64(len(functions))
			if avg < 1000000000000000.0 {
				avg = math.Round(avg*10.0) / 10.0
			}
		}
		var v *int
		if m == "nesting" || m == "npath" {
			v = nil
		} else {
			v = new(sum)
		}
		result.Insert(m, CqMetricSummary{Total: v, Avg: avg, Max: peak, Worst: location})
	}
	return result
}

func cqDefaults() []string {
	return []string{"cognitive", "cyclomatic", "nesting", "npath", "exits", "lines"}
}

func cqSummary(root string, files []CqFileSummary, functions []CqFunction) CqScanReport {
	lines := 0
	for _, file := range files {
		lines += file.Lines
	}
	overview := CqOverviewSummary{Functions: len(functions), Files: len(files), Lines: lines, TestFiles: 0, TestLines: 0}
	return CqScanReport{
		Root:       rt.Replace(root, "\\", "/"),
		Overview:   overview,
		Complexity: cqSummarize(functions, cqDefaults()),
		Erosion:    cqErosion(functions),
		Files:      slices.Clone(files),
		Functions:  slices.Clone(functions),
	}
}
