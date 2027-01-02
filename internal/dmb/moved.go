package dmb

import (
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

// One changed file with its new lines and its hunks. Assertions that only
// moved to a test that runs are already taken out of the hunks.
type MovedFile struct {
	Rel   string
	Added []SlopLine
	Hunks []RewardHunk
}

type MovedLine struct {
	At   int
	Text string
}

const movedLongest int = 200

var movedRules []string = []string{"suppression-comment", "rust-prod-unwrap", "ts-unsafe-cast", "go-ignored-err"}

func movedFiles(h *Host, changes SlopChanges, files []string) []MovedFile {
	all := rt.ParMap(h.Tasks, files, func(rel string) MovedFile {
		added, hunks := rewardHunks(h, changes, rel)
		return MovedFile{Rel: rel, Added: added, Hunks: hunks}
	})
	movedCredit(h, changes, &all)
	return all
}

func movedLanguage(rel string) string {
	ext, _ := rt.Extension(rel)
	if slices.Contains(slopJsExts, ext) {
		return "js"
	}
	return ext
}

func movedRust(rel string) bool {
	return strings.HasSuffix(rt.AsciiLower(rel), ".rs")
}

// How many of the lines belong to the statement they start with. An unclosed
// bracket takes them all.
func statementLength(lines []string, ext string) int {
	total := len(lines)
	tokens := slopTokens(strings.Join(lines, "\n"), ext)
	length := 1
	for at := range len(tokens) {
		for length <= total && strings.HasSuffix(lines[length-1], "\\") || length < total && strings.HasPrefix(lines[length], ".") {
			length++
		}
		if tokens[at].Line > length {
			break
		}
		value := tokens[at].Value
		if value == "(" || value == "[" || value == "{" {
			pair := rt.Or(tokens[at].Pair, at)
			var v int
			if pair > at {
				v = tokens[pair].Line
			} else {
				v = total
			}
			length = max(length, v)
		}
	}
	return min(length, total)
}

// The whole statement that starts at a line, or none when it is too long to
// compare. The short window gives the same answer and saves reading 200 lines.
func movedStatement(rel string, lines []string, start int) *string {
	v, _ := rt.Extension(rel)
	ext := rt.AsciiLower(v)
	for _, wide := range []bool{false, true} {
		var window int
		if wide {
			window = movedLongest
		} else {
			window = 16
		}
		var part []string
		end := min(start+window, len(lines))
		for i := start; i < end; i++ {
			part = append(part, rt.Trim(lines[i]))
		}
		length := statementLength(part, ext)
		if length < window {
			part = part[:min(length, len(part))]
			return new(strings.Join(part, "\n"))
		}
	}
	return nil
}

func movedRemoved(rel string, removed []string) []MovedLine {
	rust := movedRust(rel)
	var out []MovedLine
	for at := range len(removed) {
		if !rewardRealAssert(removed[at], rust) {
			continue
		}
		if found := movedStatement(rel, removed, at); found != nil {
			out = append(out, MovedLine{At: at, Text: *found})
		}
	}
	return out
}

func movedAsserts(rows []SlopLine, rust bool) bool {
	for _, row := range rows {
		if rewardRealAssert(row.Text, rust) {
			return true
		}
	}
	return false
}

func movedLive(h *Host, changes SlopChanges, file MovedFile) []string {
	rust := movedRust(file.Rel)
	var out []string
	if !movedAsserts(file.Added, rust) {
		return out
	}
	found := slopSource(h, changes.Root, file.Rel, changes.Staged, 16777216)
	if found == nil {
		return out
	}
	live := liveTestLines(file.Rel, *found)
	for _, hunk := range file.Hunks {
		var lines []string
		for _, row := range hunk.Added {
			lines = append(lines, row.Text)
		}
		for at := range len(lines) {
			if !live.Has(hunk.Added[at].Number) || !rewardRealAssert(lines[at], rust) {
				continue
			}
			if found2 := movedStatement(file.Rel, lines, at); found2 != nil {
				out = append(out, *found2)
			}
		}
	}
	return out
}

func movedAdd(counts *rt.Map[string, int], key string, n int) {
	old, _ := counts.Get(key)
	counts.Insert(key, old+n)
}

func movedTake(counts *rt.Map[string, int], key string) bool {
	left, _ := counts.Get(key)
	if left == 0 {
		return false
	}
	counts.Insert(key, left-1)
	return true
}

func movedDeletedWhole(rel string, hunk RewardHunk) bool {
	rust := movedRust(rel)
	if movedAsserts(hunk.Added, rust) {
		return false
	}
	for _, line := range hunk.Removed {
		if rewardRealAssert(line, rust) {
			return true
		}
	}
	return false
}

func movedAnyDeleted(all []MovedFile) bool {
	for _, file := range all {
		for _, hunk := range file.Hunks {
			if movedDeletedWhole(file.Rel, hunk) {
				return true
			}
		}
	}
	return false
}

func movedArrivals(h *Host, changes SlopChanges, all []MovedFile) rt.Map[string, int] {
	var arrived rt.Map[string, int]
	for _, file := range all {
		var here rt.Map[string, int]
		for _, text := range movedLive(h, changes, file) {
			movedAdd(&here, text, 1)
		}
		for _, hunk := range file.Hunks {
			for _, old := range movedRemoved(file.Rel, hunk.Removed) {
				movedTake(&here, old.Text)
			}
		}
		for _, key := range slices.Clone(here.Keys()) {
			v, _ := here.Get(key)
			movedAdd(&arrived, key, v)
		}
	}
	return arrived
}

func movedKept(rel string, removed []string, arrived *rt.Map[string, int]) []string {
	var gone rt.Set[int]
	for _, old := range movedRemoved(rel, removed) {
		if movedTake(arrived, old.Text) {
			gone.Insert(old.At)
		}
	}
	var kept []string
	for at := range len(removed) {
		if !gone.Has(at) {
			kept = append(kept, removed[at])
		}
	}
	return kept
}

// Takes deleted assertions out of the hunks when the same assertion arrived in
// a test that runs. One arrival explains one deletion.
func movedCredit(h *Host, changes SlopChanges, all *[]MovedFile) {
	if !movedAnyDeleted(*all) {
		return
	}
	arrived := movedArrivals(h, changes, *all)
	for f := range len(*all) {
		for hValue := range len((*all)[f].Hunks) {
			if !movedDeletedWhole((*all)[f].Rel, (*all)[f].Hunks[hValue]) {
				continue
			}
			(*all)[f].Hunks[hValue].Removed = movedKept((*all)[f].Rel, (*all)[f].Hunks[hValue].Removed, &arrived)
		}
	}
}

type MovedEdit struct {
	Removed bool
	Number  int
	Text    string
}

func movedEdits(diff string) []MovedEdit {
	var out []MovedEdit
	number := 0
	active := false
	for _, line := range rt.Lines(diff) {
		if strings.HasPrefix(line, "@") {
			active = strings.HasPrefix(line, "@@ -")
			if !active {
				continue
			}
			end := 4
			for end < len(line) && line[end] >= 48 && line[end] <= 57 {
				end++
			}
			v, _ := rt.ParseCount(line[4:end])
			number = v
		} else if strings.HasPrefix(line, "d") {
			active = false
		} else if active && strings.HasPrefix(line, "-") {
			out = append(out, MovedEdit{Removed: true, Number: number, Text: rt.Trim(line[1:len(line)])})
			number++
		} else if active && strings.HasPrefix(line, "+") {
			out = append(out, MovedEdit{Removed: false, Number: 0, Text: rt.Trim(line[1:len(line)])})
		}
	}
	return out
}

// Line ranges of the old file that held tests. When the old text is not
// available the whole file counts as a test, so nothing is excused by it.
func movedOldTests(h *Host, changes SlopChanges, rel string) []SlopRange {
	v, _ := rt.Extension(rel)
	ext := rt.AsciiLower(v)
	if ext != "rs" && ext != "blood" {
		return []SlopRange{}
	}
	var base string
	if changes.Staged || changes.Baseline == "" {
		base = "HEAD"
	} else {
		base = changes.Baseline
	}
	found := quotaGit(h, changes.Root, []string{"show", base + ":" + rel})
	if found == nil {
		return []SlopRange{SlopRange{Start: 0, End: math.MaxInt}}
	}
	return slopInlineRanges(ext, *found)
}

func movedInside(tests []SlopRange, number int) bool {
	for _, rangeValue := range tests {
		if number >= rangeValue.Start && number <= rangeValue.End {
			return true
		}
	}
	return false
}

func movedGone(h *Host, changes SlopChanges, rel string, edits []MovedEdit, wanted rt.Set[string]) rt.Map[string, int] {
	var gone rt.Map[string, int]
	var useful bool
	found := false
	for _, edit := range edits {
		if edit.Removed && wanted.Has(edit.Text) {
			useful = true
			found = true
			break
		}
	}
	if !found {
		useful = false
	}
	if !useful {
		return gone
	}
	tests := movedOldTests(h, changes, rel)
	for _, edit2 := range edits {
		if !edit2.Removed || !wanted.Has(edit2.Text) {
			continue
		}
		if !movedInside(tests, edit2.Number) {
			movedAdd(&gone, edit2.Text, 1)
		}
	}
	for _, edit3 := range edits {
		if !edit3.Removed {
			movedTake(&gone, edit3.Text)
		}
	}
	return gone
}

// Wanted lines that the change took out of product code, per language.
func movedOut(h *Host, changes SlopChanges, wanted rt.Set[string]) rt.Map[string, int] {
	var out rt.Map[string, int]
	if changes.Diffs == nil {
		return out
	}
	for _, rel := range slices.Clone(changes.Diffs.Keys()) {
		if slopTestFile(rel) {
			continue
		}
		v, _ := changes.Diffs.Get(rel)
		gone := movedGone(h, changes, rel, movedEdits(v), wanted)
		language := movedLanguage(rel)
		for _, line := range slices.Clone(gone.Keys()) {
			v2, _ := gone.Get(line)
			movedAdd(&out, language+"\x00"+line, v2)
		}
	}
	return out
}

// Drops findings about a line that the change only moved here from other
// product code in the same language.
func movedDrop(h *Host, changes SlopChanges, files []MovedFile, findings []SlopFinding) []SlopFinding {
	var places rt.Set[string]
	var touched rt.Set[string]
	for _, f := range findings {
		if !slices.Contains(movedRules, f.Rule) {
			continue
		}
		places.Insert(f.File + "\x00" + strconv.Itoa(f.Line))
		touched.Insert(f.File)
	}
	if places.Len() == 0 {
		return slices.Clone(findings)
	}
	var lines rt.Map[string, string]
	var wanted rt.Set[string]
	for _, file := range files {
		if !touched.Has(file.Rel) {
			continue
		}
		for _, row := range file.Added {
			place := file.Rel + "\x00" + strconv.Itoa(row.Number)
			if !places.Has(place) {
				continue
			}
			lines.Insert(place, rt.Trim(row.Text))
			wanted.Insert(rt.Trim(row.Text))
		}
	}
	removed := movedOut(h, changes, wanted)
	return movedKeepNew(findings, lines, removed)
}

func movedKeepNew(findings []SlopFinding, lines rt.Map[string, string], removed rt.Map[string, int]) []SlopFinding {
	var gone rt.Set[string]
	var kept []SlopFinding
	for _, f2 := range findings {
		place := f2.File + "\x00" + strconv.Itoa(f2.Line)
		if slices.Contains(movedRules, f2.Rule) {
			if gone.Has(place) {
				continue
			}
			if lines.Has(place) {
				v2 := movedLanguage(f2.File)
				v, _ := lines.Get(place)
				if movedTake(&removed, v2+"\x00"+v) {
					gone.Insert(place)
					continue
				}
			}
		}
		kept = append(kept, f2)
	}
	return kept
}
