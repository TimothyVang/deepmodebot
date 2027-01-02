package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func cqTableChange(change CqFunctionChange, label string) string {
	var details []string
	for _, c := range change.Changes {
		details = append(details, cqChangeLabel(c))
	}
	text := strings.Join(details, ", ")
	return "| `" + change.Name + "` | `" + change.File + ":" + strconv.Itoa(change.Line) + "` | **" + label + "**: " + text + " |"
}

func cqMarkdown(diff CqDiffReport, limit int) string {
	lines := []string{"### Code Quality Delta", "", diff.Headline, ""}
	if !(len(diff.SignificantWorse) == 0) || !(len(diff.SignificantBetter) == 0) || !(len(diff.AddedOutliers) == 0) {
		lines = append(lines, "| Function | Location | Change |")
		lines = append(lines, "| --- | --- | --- |")
		for i := range min(limit, len(diff.SignificantWorse)) {
			lines = append(lines, cqTableChange(diff.SignificantWorse[i], "Worse"))
		}
		for i := range min(limit, len(diff.AddedOutliers)) {
			f := diff.AddedOutliers[i]
			lines = append(lines, "| `"+f.Name+"` | `"+f.File+":"+strconv.Itoa(f.Line)+"` | **New outlier**: cognitive "+strconv.Itoa(f.Cognitive)+", cyclomatic "+strconv.Itoa(f.Cyclomatic)+", nesting "+strconv.Itoa(f.Nesting)+", lines "+strconv.Itoa(f.Lines)+" |")
		}
		for i := range min(limit, len(diff.SignificantBetter)) {
			lines = append(lines, cqTableChange(diff.SignificantBetter[i], "Better"))
		}
		lines = append(lines, "")
	}
	before := diff.ErosionBefore
	after := diff.ErosionAfter
	lines = append(lines, "- High-CC mass (CC>10): `"+cqOne(before.HighCcMassPct)+"%` -> `"+cqOne(after.HighCcMassPct)+"%` | Trivial wrappers: `"+strconv.Itoa(before.TrivialWrappersCount)+"` -> `"+strconv.Itoa(after.TrivialWrappersCount)+"`")
	lines = append(lines, "- Guidance: metrics point at code worth a second look; do not hill-climb numbers or fragment functions into trivial wrappers.")
	return strings.Join(lines, "\n")
}

func cqBrief(diff CqDiffReport, acks rt.Map[string, CqAckEntry], activeOnly bool) string {
	if len(diff.FilesCompared) == 0 {
		return ""
	}
	var brief string
	if len(diff.SignificantWorse) == 0 && len(diff.AddedOutliers) == 0 && len(diff.NewTrivialWrappers) == 0 && len(diff.SignificantBetter) == 0 {
		brief = "Code Quality Delta: " + diff.Headline + " (no significant complexity regressions; high-CC mass " + cqOne(diff.ErosionAfter.HighCcMassPct) + "%)."
	} else {
		brief = cqMarkdown(diff, 8)
	}
	var keys []string
	for _, key := range acks.Keys() {
		keys = append(keys, key)
	}
	rt.Sort(keys)
	lines := []string{brief}
	for _, key2 := range keys {
		item, ok := acks.Get(key2)
		if !ok {
			continue
		}
		if activeOnly && !slices.Contains(diff.FilesCompared, item.File) {
			continue
		}
		if len(lines) == 1 {
			lines = append(lines, "\n### Acknowledged Complexity Tradeoffs (Prosecutor audit required)")
		}
		lines = append(lines, "- `"+item.FnKey+"` (cognitive="+strconv.Itoa(item.Metrics.Cognitive)+", cyclomatic="+strconv.Itoa(item.Metrics.Cyclomatic)+", nesting="+strconv.Itoa(item.Metrics.Nesting)+"): "+item.Reason)
	}
	return strings.Join(lines, "\n")
}

func cqDiffText(h *Host, opts CqOptions) (string, error) {
	diff := cqDiff(h, opts.Root, opts.Base, opts.Staged, opts.Explicit, opts.IncludeTests)
	if !opts.NoReceipt && len(opts.Explicit) == 0 {
		if _, err := cqRecord(h, opts.Root, diff, "diff", opts.Staged); err != nil {
			return "", err
		}
	}
	if opts.JSON {
		return prettyJSON(jsonx.Encode(diff)), nil
	}
	if opts.Brief {
		acks, _ := cqAcks(h, opts.Root)
		return cqBrief(diff, acks, true), nil
	}
	return cqMarkdown(diff, 12), nil
}
