package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func cqKey(f CqFunction) string {
	return f.File + "::" + f.Name
}

func cqMetricChange(metric string, before, after int) CqMetricChange {
	b := min(before, cqCap)
	a := min(after, cqCap)
	low := min(a, b)
	high := max(a, b)
	step := high - low
	var significant bool
	switch metric {
	case "npath":
		significant = high >= low*2 && step >= 4
	case "nesting", "exits":
		significant = step >= 2
	default:
		significant = step >= 3
	}
	return CqMetricChange{Metric: metric, Before: b, After: a, Significant: significant}
}

func cqBlockingChange(c CqMetricChange) bool {
	if c.After <= c.Before {
		return false
	}
	step := c.After - c.Before
	switch c.Metric {
	case "cognitive":
		return step >= 4 || c.After >= 15 && step >= 3
	case "cyclomatic":
		return step >= 4
	case "nesting":
		return step >= 2 && c.After >= 3
	case "exits":
		return step >= 3 && c.After >= 5
	case "npath":
		return c.After >= 256 && c.After >= max(c.Before, 1)*4
	default:
		return false
	}
}

func cqChangeLabel(c CqMetricChange) string {
	return c.Metric + " " + cqFmtInt(c.Before) + " -> " + cqFmtInt(c.After)
}

func cqChangeSummary(change CqFunctionChange) string {
	var prefixValue string
	if change.Worse {
		prefixValue = "Worse"
	} else {
		prefixValue = "Better"
	}
	var parts []string
	for _, c := range change.Changes {
		parts = append(parts, cqChangeLabel(c))
	}
	detail := strings.Join(parts, ", ")
	return prefixValue + ": " + detail
}

func cqFunctionChange(before, after CqFunction) *CqFunctionChange {
	var changes []CqMetricChange
	worse := false
	significant := false
	blocking := false
	for _, metric := range []string{"cognitive", "cyclomatic", "nesting", "npath", "exits"} {
		b := cqMetric(before, metric)
		a := cqMetric(after, metric)
		if b == a {
			continue
		}
		change := cqMetricChange(metric, b, a)
		if change.After > change.Before {
			worse = true
		}
		if change.Significant {
			significant = true
		}
		if cqBlockingChange(change) {
			blocking = true
		}
		changes = append(changes, change)
	}
	if len(changes) == 0 {
		return nil
	}
	return new(CqFunctionChange{
		Key:         cqKey(after),
		Name:        after.Name,
		File:        after.File,
		Line:        after.Line,
		Worse:       worse,
		Significant: significant,
		Blocking:    blocking,
		Metrics:     cqDiffMetrics(after),
		Changes:     changes,
	})
}

// NPath ratios can differ by a single path near 10^18. Cross-multiply
// using both halves of each product to preserve exact ties and ordering.
func cqRatioCmp(a, b rt.Tuple2[int, int]) int {
	x := rt.MulWide(a.A, b.B)
	y := rt.MulWide(b.A, a.B)
	if x.Hi < y.Hi || x.Hi == y.Hi && x.Lo < y.Lo {
		return -1
	}
	if x.Hi > y.Hi || x.Hi == y.Hi && x.Lo > y.Lo {
		return 1
	}
	return 0
}

func cqLargestMove(change CqFunctionChange) (int, int) {
	best := rt.Tuple2[int, int]{A: 0, B: 1}
	for _, c := range change.Changes {
		var ratio rt.Tuple2[int, int]
		if change.Worse {
			ratio = rt.Tuple2[int, int]{A: c.After, B: max(c.Before, 1)}
		} else {
			ratio = rt.Tuple2[int, int]{A: c.Before, B: max(c.After, 1)}
		}
		if cqRatioCmp(ratio, best) == 1 {
			best = ratio
		}
	}
	return best.A, best.B
}

func cqChangeOrder(a, b CqFunctionChange) int {
	v, v2 := cqLargestMove(b)
	v5 := rt.Tuple2[int, int]{A: v, B: v2}
	v3, v4 := cqLargestMove(a)
	moveOrder := cqRatioCmp(v5, rt.Tuple2[int, int]{A: v3, B: v4})
	if moveOrder == 0 {
		if a.Key < b.Key {
			return -1
		}
		if a.Key > b.Key {
			return 1
		}
	}
	return moveOrder
}

func cqAddedOrder(a, b CqFunction) int {
	if a.Cognitive > b.Cognitive {
		return -1
	}
	if a.Cognitive < b.Cognitive {
		return 1
	}
	if a.Lines > b.Lines {
		return -1
	}
	if a.Lines < b.Lines {
		return 1
	}
	left := cqKey(a)
	right := cqKey(b)
	if left < right {
		return -1
	}
	if left > right {
		return 1
	}
	return 0
}

func cqDiffHeadline(report CqDiffReport) string {
	worse := len(report.Worse)
	better := len(report.Better)
	added := len(report.Added)
	removed := len(report.Removed)
	if worse == 0 && better == 0 && added == 0 && removed == 0 {
		return "No function changed complexity."
	}
	var text string
	switch worse {
	case 0:
		text = "No function got worse"
	case 1:
		text = "1 function got worse"
	default:
		text = strconv.Itoa(worse) + " functions got worse"
	}
	if better > 0 {
		text += (", " + strconv.Itoa(better) + " got better")
	}
	text += "."
	var arrivals []string
	if added > 0 {
		arrivals = append(arrivals, strconv.Itoa(added)+" new")
	}
	if removed > 0 {
		arrivals = append(arrivals, strconv.Itoa(removed)+" removed")
	}
	if !(len(arrivals) == 0) {
		detail := strings.Join(arrivals, ", ")
		text += (" " + detail + ".")
	}
	if report.BaseLines != report.HeadLines {
		text += (" Function lines " + cqCommas(report.BaseLines) + " -> " + cqCommas(report.HeadLines) + ".")
	}
	return text
}

func cqGroupChanges(report *CqDiffReport) {
	rt.Sort(report.Removed)
	slices.SortStableFunc(report.Added, cqAddedOrder)
	slices.SortStableFunc(report.Worse, cqChangeOrder)
	slices.SortStableFunc(report.Better, cqChangeOrder)
	for _, f := range report.Added {
		if f.Cognitive >= 15 || f.Nesting >= 4 {
			report.AddedOutliers = append(report.AddedOutliers, f)
		}
		if f.Cognitive >= 25 || f.Nesting >= 5 {
			report.BlockingOutliers = append(report.BlockingOutliers, f)
		}
	}
	for _, change := range report.Worse {
		if change.Significant {
			report.SignificantWorse = append(report.SignificantWorse, rt.Clone(change))
		}
		if change.Blocking {
			report.BlockingWorse = append(report.BlockingWorse, rt.Clone(change))
		}
	}
	for _, change2 := range report.Better {
		if change2.Significant {
			report.SignificantBetter = append(report.SignificantBetter, rt.Clone(change2))
		}
	}
}

func cqCompare(before, after []CqFunction) CqDiffReport {
	report := CqDiffReport{
		Root:               "",
		Base:               nil,
		FilesCompared:      []string{},
		Headline:           "",
		BaseLines:          0,
		HeadLines:          0,
		HasFunctionDelta:   false,
		Worse:              []CqFunctionChange{},
		SignificantWorse:   []CqFunctionChange{},
		BlockingWorse:      []CqFunctionChange{},
		Better:             []CqFunctionChange{},
		SignificantBetter:  []CqFunctionChange{},
		Added:              []CqFunction{},
		AddedOutliers:      []CqFunction{},
		BlockingOutliers:   []CqFunction{},
		NewTrivialWrappers: []CqFunction{},
		Removed:            []string{},
		ErosionBefore:      cqErosion(before),
		ErosionAfter:       cqErosion(after),
	}
	// Duplicate keys resolve to the last definition for comparisons, while
	// totals and wrapper discovery include every original declaration.
	var base rt.Map[string, int]
	var head rt.Map[string, int]
	var wrappers rt.Set[string]
	for i := range len(before) {
		f := before[i]
		base.Insert(cqKey(f), i)
		report.BaseLines += f.Lines
		if f.TrivialWrapper {
			wrappers.Insert(cqKey(f))
		}
	}
	for i := range len(after) {
		f := after[i]
		key := cqKey(f)
		report.HeadLines += f.Lines
		if f.TrivialWrapper && !wrappers.Has(key) {
			report.NewTrivialWrappers = append(report.NewTrivialWrappers, f)
		}
		head.Insert(key, i)
	}
	for i := range len(before) {
		key := cqKey(before[i])
		if head.Has(key) {
			continue
		}
		v, ok := base.Get(key)
		if !ok {
			v = len(before)
		}
		if v == i {
			report.Removed = append(report.Removed, key)
		}

	}
	for i := range len(after) {
		f := after[i]
		key := cqKey(f)
		v, ok := head.Get(key)
		if !ok {
			v = len(after)
		}
		if v != i {
			continue
		}
		previous, ok2 := base.Get(key)
		if !ok2 {
			report.Added = append(report.Added, f)
			continue
		}
		found := cqFunctionChange(before[previous], f)
		cqCountChange(&report, found)
	}
	cqGroupChanges(&report)
	report.HasFunctionDelta = !(len(report.Worse) == 0) || !(len(report.Better) == 0) || !(len(report.Added) == 0) || !(len(report.Removed) == 0) || !(len(report.NewTrivialWrappers) == 0)
	report.Headline = cqDiffHeadline(report)
	return report
}

func cqCountChange(report *CqDiffReport, found *CqFunctionChange) {
	if found == nil {
		return
	}
	change := *found
	if change.Worse {
		report.Worse = append(report.Worse, change)
	} else {
		report.Better = append(report.Better, change)
	}
}
