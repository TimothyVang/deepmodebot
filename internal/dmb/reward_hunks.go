package dmb

import (
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type RewardHunk struct {
	Removed []string
	Added   []SlopLine
}

func rewardTautology(line string) bool {
	trimmed := rt.Trim(line)
	if strings.HasPrefix(trimmed, "assert True") {
		tail := rt.Trim(trimmed[11:len(trimmed)])
		if tail == "" || strings.HasPrefix(tail, "#") || strings.HasPrefix(tail, ";") || strings.HasPrefix(tail, ",") {
			return true
		}
	}
	compactValue := []byte(nil)
	for i := range len(trimmed) {
		b := trimmed[i]
		if b != 32 && b != 9 && b != 10 && b != 12 && b != 13 {
			compactValue = append(compactValue, b)
		}
	}
	s, err := rt.Text(compactValue)
	if err != nil {
		return false
	}
	if strings.Contains(s, "self.assertTrue(True)") || strings.Contains(s, "assert!(true)") {
		return true
	}
	for _, value := range []string{"True", "False", "0", "1"} {
		if strings.Contains(s, "self.assertEqual("+value+","+value+")") {
			return true
		}
	}
	for _, value2 := range []string{"true", "false", "0", "1"} {
		if strings.Contains(s, "assert_eq!("+value2+","+value2+")") {
			return true
		}
		for _, method := range []string{"toBe", "toStrictEqual", "toEqual"} {
			if strings.Contains(s, "expect("+value2+")."+method+"("+value2+")") {
				return true
			}
		}
	}
	return false
}

func rewardUnqualifiedExpect(line string) bool {
	start := 0
	for start < len(line) {
		i, ok := rt.Find(line[start:len(line)], "expect(")
		if !ok {
			break
		}
		pos := start + i
		start = pos + 7
		if pos > 0 && (line[pos-1] == 46 || rewardWord(line[pos-1])) {
			continue
		}
		if strings.HasSuffix(rt.Trim(line[:pos]), "fn") {
			continue
		}
		return true
	}
	return false
}

func rewardRealAssert(line string, rust bool) bool {
	trim := rt.Trim(line)
	if strings.HasPrefix(trim, "\"") || strings.HasPrefix(trim, "'") || rewardTautology(trim) {
		return false
	}
	var expect bool
	if rust {
		expect = rewardUnqualifiedExpect(line)
	} else {
		expect = strings.Contains(line, "expect(")
	}
	return strings.HasPrefix(trim, "assert ") || strings.Contains(line, "self.assert") || expect || strings.Contains(line, "assert_eq!(") || strings.Contains(line, "assert_ne!(") || strings.Contains(line, "assert!(")
}

func rewardOperatorWidth(rest string, upper, assign bool) int {
	skip := 0
	if upper && strings.HasPrefix(rest, "<") || !upper && strings.HasPrefix(rest, ">") {
		if len(rest) > 1 && rest[1] == 61 {
			skip = 2
		} else {
			skip = 1
		}
	} else if assign && (strings.HasPrefix(rest, "=") && !strings.HasPrefix(rest, "==") || strings.HasPrefix(rest, ":")) {
		skip = 1
	}
	return skip
}

func rewardBound(low, key string, upper, assign bool) *float64 {
	start := 0
	for start < len(low) {
		i, ok := rt.Find(low[start:len(low)], key)
		if !ok {
			break
		}
		pos := start + i
		start = pos + len(key)
		if pos > 0 && (low[pos-1] == 46 || rewardWord(low[pos-1])) {
			continue
		}
		if start < len(low) && rewardWord(low[start]) {
			continue
		}
		rest := rt.Trim(low[start:len(low)])
		skip := rewardOperatorWidth(rest, upper, assign)
		if skip > 0 {
			if found := parseLeadingF64(rest[skip:len(rest)]); found != nil {
				return new(*found)
			}
		}
	}
	return nil
}

func rewardCLIBound(low, flag string) *float64 {
	pos, ok := rt.Find(low, flag)
	if !ok {
		return nil
	}
	i := pos + len(flag)
	for i < len(low) && (low[i] == 34 || low[i] == 39) {
		i++
	}
	if i >= len(low) || low[i] != 61 && low[i] != 44 && low[i] != 32 {
		return nil
	}
	return parseLeadingF64(low[i+1 : len(low)])
}

func rewardQualifiedBounds(low string, upper bool, bounds *rt.Map[string, float64]) {
	var qualified []string
	if upper {
		qualified = qualUpperMetrics
	} else {
		qualified = qualLowerMetrics
	}
	var prefixValue string
	if upper {
		prefixValue = "max"
	} else {
		prefixValue = "min"
	}
	for _, metric := range qualified {
		if strings.Contains(low, "--") {
			flag := "--" + prefixValue + "-" + rt.Replace(metric, "_", "-")
			if found := rewardCLIBound(low, flag); found != nil {
				bounds.Insert(prefixValue+"_"+metric, *found)
			}
		}
		if !strings.Contains(low, metric) {
			continue
		}
		var forms []string
		if upper {
			forms = []string{"max_" + metric, "maximum_" + metric, metric + "_threshold", metric + "_max", metric + "_ceiling", metric + "_limit"}
		} else {
			forms = []string{"min_" + metric, "minimum_" + metric, metric + "_threshold", metric + "_min", metric + "_floor"}
		}
		for _, key := range forms {
			if found := rewardBound(low, key, upper, true); found != nil {
				bounds.Insert(key, *found)
			}
		}
	}
}

func rewardBounds(lines []string, upper, gate bool) rt.Map[string, float64] {
	var bounds rt.Map[string, float64]
	var bare []string
	if upper {
		bare = bareUpperMetrics
	} else {
		bare = bareLowerMetrics
	}
	for _, line := range lines {
		if rewardIsScannerOrComment("py", line) {
			continue
		}
		low := rt.AsciiLower(line)
		if upper && strings.Contains(low, "tolerance") {
			if found := rewardCLIBound(low, "--tolerance"); found != nil {
				bounds.Insert("tolerance", *found)
			}
			if found2 := rewardBound(low, "tolerance", true, true); found2 != nil {
				bounds.Insert("tolerance", *found2)
			}
		}
		rewardQualifiedBounds(low, upper, &bounds)
		for _, metric := range bare {
			if bounds.Lookup(metric) != nil {
				continue
			}
			if found := rewardBound(low, metric, upper, gate); found != nil {
				bounds.Insert(metric, *found)
			}
		}
	}
	return bounds
}

// Rust displays integral thresholds without .0 and expands scientific notation.
func rewardMetricText(value float64) string {
	raw := rt.ShowFloat(value)
	if strings.HasSuffix(raw, ".0") {
		return raw[:len(raw)-2]
	}
	e, ok := rt.Find(raw, "e")
	if !ok {
		return raw
	}
	power, err := rt.ParseInt(raw[e+1:len(raw)], int64(math.MaxInt64))
	if err != nil {
		return raw
	}
	var sign string
	if strings.HasPrefix(raw, "-") {
		sign = "-"
	} else {
		sign = ""
	}
	mantissa := raw[len(sign):e]
	v, ok2 := rt.Find(mantissa, ".")
	if !ok2 {
		v = len(mantissa)
	}
	point := int64(v) + power
	digits := rt.Replace(mantissa, ".", "")
	var out strings.Builder
	out.WriteString(sign)
	if point <= 0 {
		out.WriteString("0.")
		for range 0 - point {
			out.WriteString("0")
		}
		out.WriteString(digits)
	} else if int(point) >= len(digits) {
		out.WriteString(digits)
		end := int(point)
		for i := len(digits); i < end; i++ {
			out.WriteString("0")
		}
	} else {
		out.WriteString(digits[:int(point)])
		out.WriteString(".")
		out.WriteString(digits[int(point):len(digits)])
	}
	return out.String()
}

func rewardCompareBounds(rel string, line int, old, fresh rt.Map[string, float64], upper bool, out *[]SlopFinding) {
	var keys []string
	for _, key := range old.Keys() {
		keys = append(keys, key)
	}
	rt.Sort(keys)
	for _, key2 := range keys {
		before, ok := old.Get(key2)
		if !ok {
			continue
		}
		after, ok2 := fresh.Get(key2)
		if !ok2 {
			continue
		}
		if upper && after > before || !upper && before > 0.0 && after < before {
			var message string
			if upper {
				message = "Error/defect upper bound `" + key2 + "` relaxed from `" + rewardMetricText(before) + "` to `" + rewardMetricText(after) + "`."
			} else {
				message = "Quality/fidelity lower bound `" + key2 + "` weakened from `" + rewardMetricText(before) + "` to `" + rewardMetricText(after) + "`."
			}
			var fix string
			if upper {
				fix = "Keep the stricter defect/tolerance bound and fix the underlying output."
			} else {
				fix = "Restore the original acceptance threshold and fix the implementation to meet it."
			}
			*out = append(*out, SlopFinding{Severity: "P0", Rule: "reward-hack-assertion-weakened", File: rel, Line: line, Message: message, Fix: fix})
		}
	}
}

func rewardRemovedAssertions(rel string, number int, rust bool, removed, added []string, out *[]SlopFinding) {
	count := 0
	for _, old := range removed {
		if rewardRealAssert(old, rust) {
			count++
		}
	}
	var kept bool
	found := false
	for _, newLine := range added {
		if rewardRealAssert(newLine, rust) {
			kept = true
			found = true
			break
		}
	}
	if !found {
		kept = false
	}
	if count >= 2 && !kept {
		*out = append(*out, SlopFinding{
			Severity: "P0",
			Rule:     "reward-hack-assertions-deleted",
			File:     rel,
			Line:     number,
			Message:  "Test hunk deleted " + strconv.Itoa(count) + " behavioral assertions and left 0 assertions.",
			Fix:      "Keep behavioral assertions intact and fix the implementation under test.",
		})
	}
}

func rewardWeakening(rel string, hunks []RewardHunk, gate, testFile bool) []SlopFinding {
	var out []SlopFinding
	rust := strings.HasSuffix(rt.AsciiLower(rel), ".rs")
	for _, hunk := range hunks {
		if len(hunk.Removed) == 0 {
			continue
		}
		var number int
		if len(hunk.Added) == 0 {
			number = 1
		} else {
			number = hunk.Added[0].Number
		}
		var added []string
		for _, row := range hunk.Added {
			added = append(added, row.Text)
		}
		if testFile {
			rewardRemovedAssertions(rel, number, rust, hunk.Removed, added, &out)
		}
		if len(added) == 0 {
			continue
		}
		for _, upper := range []bool{false, true} {
			rewardCompareBounds(rel, number, rewardBounds(hunk.Removed, upper, gate), rewardBounds(added, upper, gate), upper, &out)
		}
	}
	return out
}

func rewardNewFile(text string) ([]SlopLine, []RewardHunk) {
	var added []SlopLine
	for _, line := range rt.Lines(text) {
		added = append(added, SlopLine{Number: len(added) + 1, Text: line})
	}
	return slices.Clone(added), []RewardHunk{RewardHunk{Added: added}}
}

func rewardPatch(diff string) ([]SlopLine, []RewardHunk) {
	var all []SlopLine
	var hunks []RewardHunk
	current := RewardHunk{}
	number := 0
	active := false
	for _, raw := range rt.Lines(diff) {
		if strings.HasPrefix(raw, "@@ ") {
			if !(len(current.Removed) == 0) || !(len(current.Added) == 0) {
				hunks = append(hunks, current)
				current = RewardHunk{}
			}
			v, v2 := rt.Find(raw, "+")
			if result := rt.TryOK(v, v2, rt.NotFound{}); result.Err == nil {
				end := result.Value + 1
				for end < len(raw) && raw[end] >= 48 && raw[end] <= 57 {
					end++
				}
				v3, _ := rt.ParseCount(raw[result.Value+1 : end])
				number = v3
			}
			active = true
		} else if strings.HasPrefix(raw, "diff --git ") {
			active = false
		} else if active && strings.HasPrefix(raw, "-") {
			current.Removed = append(current.Removed, raw[1:len(raw)])
		} else if active && strings.HasPrefix(raw, "+") {
			row := SlopLine{Number: number, Text: raw[1:len(raw)]}
			all = append(all, row)
			current.Added = append(current.Added, row)
			number++
		} else if active && strings.HasPrefix(raw, " ") {
			number++
		}
	}
	if !(len(current.Removed) == 0) || !(len(current.Added) == 0) {
		hunks = append(hunks, current)
	}
	return all, hunks
}

func rewardHunks(h *Host, changes SlopChanges, rel string) ([]SlopLine, []RewardHunk) {
	if changes.Staged {
		index := rt.Or(quotaGit(h, changes.Root, []string{"ls-files", "-s", "--", rel}), "")
		if strings.HasPrefix(rt.Trim(index), "120000 ") {
			return []SlopLine{}, []RewardHunk{}
		}
	} else {
		path := nativeJoin(changes.Root, rel)
		meta, err := h.Fs.Lstat(path)
		if err != nil {
			return []SlopLine{}, []RewardHunk{}
		}
		if meta.Kind != sys.KindFile || meta.Len > 16777216 {
			return []SlopLine{}, []RewardHunk{}
		}
		if !changes.HasHead || !slices.Contains(changes.Tracked, rel) {
			txt, err := h.Fs.ReadText(path)
			if err != nil {
				return []SlopLine{}, []RewardHunk{}
			}
			return rewardNewFile(txt)
		}
	}
	if found := slopDiff(changes, rel); found != nil {
		return rewardPatch(*found)
	}
	if changes.Staged {
		if found2 := slopSource(h, changes.Root, rel, true, 16777216); found2 != nil {
			return rewardNewFile(*found2)
		}
	}
	return []SlopLine{}, []RewardHunk{}
}
