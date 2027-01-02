package dmb

import (
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func cqCommas(n int) string {
	digits := strconv.Itoa(n)
	var out strings.Builder
	for i := range len(digits) {
		if i > 0 && (len(digits)-i)%3 == 0 {
			out.WriteString(",")
		}
		out.WriteString(digits[i : i+1])
	}
	return out.String()
}

func cqFmtInt(n int) string {
	if n >= cqCap {
		return ">1e18"
	}
	return cqCommas(n)
}

// All report metrics are nonnegative. Recover the rounding error of 10*n
// at half steps so values such as 1.15 format like Rust's fixed precision.
func cqOne(n float64) string {
	scaled := n * 10.0
	rounded := math.RoundToEven(scaled)
	if math.Abs(rounded-scaled) == 0.5 {
		residual := n*8.0 - scaled + n*2.0
		if residual < 0.0 {
			rounded = scaled - 0.5
		}
		if residual > 0.0 {
			rounded = scaled + 0.5
		}
	}
	value := int(rounded)
	return strconv.Itoa(value/10) + "." + strconv.Itoa(value%10)
}

func cqFmtAvg(n float64) string {
	if !rt.IsFinite(n) {
		return ">1e308"
	}
	if n < 1000000.0 {
		return cqOne(n)
	}
	exponent := 6
	power := 1000000.0
	for power*10.0 <= n {
		power *= 10.0
		exponent++
	}
	var suffix string
	if exponent < 10 {
		suffix = "0" + strconv.Itoa(exponent)
	} else {
		suffix = strconv.Itoa(exponent)
	}
	return cqOne(n/power) + "e+" + suffix
}

func cqRight(text string, width int) string {
	var pad strings.Builder
	for len(pad.String())+len(text) < width {
		pad.WriteString(" ")
	}
	return pad.String() + text
}

func cqName(text string) string {
	width := 0
	for range rt.Chars(text) {
		width++
	}
	var result strings.Builder
	result.WriteString(text)
	for width < 32 {
		result.WriteString(" ")
		width++
	}
	return result.String()
}

func cqFormatOverview(report CqScanReport, metrics []string) string {
	ov := report.Overview
	er := report.Erosion
	lines := []string{"Overview", "  functions   " + cqCommas(ov.Functions), "  files       " + cqCommas(ov.Files), "  lines       " + cqCommas(ov.Lines), "  test files  " + cqCommas(ov.TestFiles), "  test lines  " + cqCommas(ov.TestLines), "", "Complexity", "  metric          total        avg        max  worst"}
	for _, metric := range metrics {
		if found := report.Complexity.Lookup(metric); found != nil {
			var total string
			if found.Total != nil {
				total = cqFmtInt(*found.Total)
			} else {
				total = "-"
			}
			var loc string
			if found.Worst != nil {
				loc = found.Worst.Name + "  " + found.Worst.File + ":" + strconv.Itoa(found.Worst.Line)
			} else {
				loc = "-"
			}
			avg := cqRight(cqFmtAvg(found.Avg), 10)
			maxValue := cqRight(cqFmtInt(found.Max), 10)
			lines = append(lines, "  "+padField(metric, 12)+" "+cqRight(total, 8)+" "+avg+" "+maxValue+"  "+loc)
		}
	}
	lines = append(lines, "")
	lines = append(lines, "Erosion & Anti-Gaming (directional; do not hill-climb)")
	lines = append(lines, "  high-CC mass (CC>10)  "+cqOne(er.HighCcMassPct)+"% (mass="+cqOne(er.MassCc)+")")
	lines = append(lines, "  top-20% cognitive    "+cqOne(er.Top20CognitiveSharePct)+"%")
	lines = append(lines, "  trivial wrappers     "+strconv.Itoa(er.TrivialWrappersCount)+" (tiny <=3L fns: "+cqOne(er.TinyFunctionsPct)+"%)")
	lines = append(lines, "")
	lines = append(lines, "More detail: --files, --functions [PATHS...], or `diff --base <ref>`")
	return strings.Join(lines, "\n")
}

// Rank indices instead of copying the function and file records.
type CqRank struct {
	Index     int
	Primary   int
	Secondary int
	Lines     int
	Key       string
}

func cqOrder(a, b CqRank) int {
	if a.Primary != b.Primary {
		if a.Primary > b.Primary {
			return -1
		}
		return 1
	}
	if a.Secondary != b.Secondary {
		if a.Secondary > b.Secondary {
			return -1
		}
		return 1
	}
	if a.Lines != b.Lines {
		if a.Lines > b.Lines {
			return -1
		}
		return 1
	}
	if a.Key != b.Key {
		if a.Key < b.Key {
			return -1
		}
		return 1
	}
	if a.Index < b.Index {
		return -1
	}
	if a.Index > b.Index {
		return 1
	}
	return 0
}

func cqFormatFunctions(report CqScanReport, metrics []string, all bool, top int) string {
	var primary string
	if len(metrics) == 0 {
		primary = "cognitive"
	} else {
		primary = metrics[0]
	}
	var ranks []CqRank
	total := len(report.Functions)
	for i := range total {
		f := report.Functions[i]
		ranks = append(ranks, CqRank{Index: i, Primary: cqMetric(f, primary), Secondary: f.Cognitive, Lines: f.Lines, Key: f.File + "::" + f.Name})
	}
	slices.SortStableFunc(ranks, cqOrder)
	var shown int
	if all {
		shown = total
	} else {
		shown = min(total, top)
	}
	header := "Functions, worst " + primary + " first (" + strconv.Itoa(shown) + " of " + strconv.Itoa(total) + ")"
	var cols []string
	for _, metric := range metrics {
		cols = append(cols, cqRight(metric, 10))
	}
	title := cqName("function")
	headings := strings.Join(cols, "  ")
	lines := []string{header, "  " + headings + "  " + title + "  location"}
	for i := range shown {
		f := report.Functions[ranks[i].Index]
		cols = cols[:0]
		for _, metric2 := range metrics {
			cols = append(cols, cqRight(cqFmtInt(cqMetric(f, metric2)), 10))
		}
		var flag string
		if f.TrivialWrapper {
			flag = " [wrapper]"
		} else {
			flag = ""
		}
		values := strings.Join(cols, "  ")
		lines = append(lines, "  "+values+"  "+cqName(f.Name)+"  "+f.File+":"+strconv.Itoa(f.Line)+flag)
	}
	if shown == 0 {
		lines = append(lines, "  (no functions found)")
	}
	return strings.Join(lines, "\n")
}

func cqFormatFiles(report CqScanReport, all bool, top int) string {
	var ranks []CqRank
	total := len(report.Files)
	for i := range total {
		f := report.Files[i]
		ranks = append(ranks, CqRank{Index: i, Primary: f.CognitiveMax, Secondary: f.CognitiveTotal, Lines: 0, Key: f.File})
	}
	slices.SortStableFunc(ranks, cqOrder)
	var shown int
	if all {
		shown = total
	} else {
		shown = min(total, top)
	}
	lines := []string{"Files, worst max-cognitive first (" + strconv.Itoa(shown) + " of " + strconv.Itoa(total) + ")", "  max_cog  tot_cog  max_cyc  nest   fns   lines  wrap  file"}
	for i := range shown {
		f := report.Files[ranks[i].Index]
		cols := []string{cqRight(strconv.Itoa(f.CognitiveMax), 7), cqRight(strconv.Itoa(f.CognitiveTotal), 7), cqRight(strconv.Itoa(f.CyclomaticMax), 7), cqRight(strconv.Itoa(f.NestingMax), 4), cqRight(strconv.Itoa(f.Functions), 4), cqRight(strconv.Itoa(f.Lines), 6), cqRight(strconv.Itoa(f.TrivialWrappers), 4), f.File}
		values := strings.Join(cols, "  ")
		lines = append(lines, "  "+values)
	}
	if shown == 0 {
		lines = append(lines, "  (no files found)")
	}
	return strings.Join(lines, "\n")
}
