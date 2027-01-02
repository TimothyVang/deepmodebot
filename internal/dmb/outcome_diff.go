package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type OutcomeDelta struct {
	Patch        string
	FilesChanged []string
	Specs        []string
	OverlaySpecs []string
	DiffLines    int
}

func outcomeLines(text string) []string {
	var lines []string
	start := 0
	at := 0
	for at < len(text) {
		ch := rt.DecodeCharBounded(text, at, len(text))
		at += ch.Len
		switch ch.C {
		case 10, 11, 12, 13, 28, 29, 30, 133, 8232, 8233:
			if ch.C == 13 && at < len(text) && text[at] == 10 {
				at++
			}
			lines = append(lines, text[start:at])
			start = at
		default:
		}
	}
	if start < len(text) {
		lines = append(lines, text[start:])
	}
	return lines
}

type DiffSpan struct {
	A int
	B int
	X int
	Y int
}

func outcomeExtend(old, fresh []string, span DiffSpan, x0 int, y0, size int) DiffSpan {
	x := x0
	y := y0
	length := size
	for x > span.A && y > span.B && old[x-1] == fresh[y-1] {
		x--
		y--
		length++
	}
	for x+length < span.X && y+length < span.Y && old[x+length] == fresh[y+length] {
		length++
	}
	return DiffSpan{A: x, B: y, X: x + length, Y: y + length}
}

func outcomeLongest(old, fresh []string, positions rt.Map[string, []int], span DiffSpan) DiffSpan {
	x := span.A
	y := span.B
	length := 0
	var previous rt.Map[int, int]
	end := span.X
	for i := span.A; i < end; i++ {
		var current rt.Map[int, int]
		if found := positions.Lookup(old[i]); found != nil {
			for _, j := range *found {
				if j < span.B {
					continue
				}
				if j >= span.Y {
					break
				}
				var n int
				if j == 0 {
					n = 1
				} else {
					v, _ := previous.Get(j - 1)
					n = 1 + v
				}
				current.Insert(j, n)
				if n > length {
					x = i + 1 - n
					y = j + 1 - n
					length = n
				}
			}
		}
		previous = current
	}
	return outcomeExtend(old, fresh, span, x, y, length)
}

// Match the reference's SequenceMatcher tie breaking and frequent-line cutoff.
func outcomeChanges(old, fresh []string, autojunk bool) []DiffSpan {
	var positions rt.Map[string, []int]
	var common rt.Set[string]
	for i := range len(fresh) {
		line := fresh[i]
		if common.Has(line) {
			continue
		}
		found := positions.Remove(line)
		if found == nil {
			found = new([]int{})
		}
		indices := *found
		indices = append(indices, i)
		if autojunk && len(fresh) >= 200 && len(indices) > len(fresh)/100+1 {
			common.Insert(line)
		} else {
			positions.Insert(line, indices)
		}
	}
	pending := []DiffSpan{DiffSpan{A: 0, B: 0, X: len(old), Y: len(fresh)}}
	var blocks []DiffSpan
	for !(len(pending) == 0) {
		s, ok := rt.Pop(&pending)
		if !ok {
			break
		}
		m := outcomeLongest(old, fresh, positions, s)
		if m.A == m.X {
			continue
		}
		blocks = append(blocks, m)
		if s.A < m.A && s.B < m.B {
			pending = append(pending, DiffSpan{A: s.A, B: s.B, X: m.A, Y: m.B})
		}
		if m.X < s.X && m.Y < s.Y {
			pending = append(pending, DiffSpan{A: m.X, B: m.Y, X: s.X, Y: s.Y})
		}
	}
	outcomeSortSpans(blocks)
	blocks = append(blocks, DiffSpan{A: len(old), B: len(fresh), X: len(old), Y: len(fresh)})
	a := 0
	b := 0
	var changes []DiffSpan
	for _, m := range blocks {
		if a != m.A || b != m.B {
			changes = append(changes, DiffSpan{A: a, B: b, X: m.A, Y: m.B})
		}
		a = m.X
		b = m.Y
	}
	return changes
}

func outcomeSortSpans(blocks []DiffSpan) {
	slices.SortStableFunc(blocks, func(l DiffSpan, r DiffSpan) int {
		if l.A < r.A {
			return -1
		}
		if l.A > r.A {
			return 1
		}
		return 0
	})
}

func outcomeRange(start, end int) string {
	count := end - start
	if count == 0 {
		return strconv.Itoa(start) + ",0"
	}
	if count == 1 {
		return strconv.Itoa(start + 1)
	}
	return strconv.Itoa(start+1) + "," + strconv.Itoa(count)
}

func outcomeDiffLines(out *string, prefixValue string, lines []string, start, end int) {
	for i := start; i < end; i++ {
		*out += prefixValue
		*out += lines[i]
		if !strings.HasSuffix(lines[i], "\n") {
			*out += "\n"
		}
	}
}

func outcomeDiffFile(out *string, name string, old, fresh []string) {
	changes := outcomeChanges(old, fresh, true)
	if len(changes) == 0 {
		return
	}
	*out += ("--- a/" + name + "\n+++ b/" + name + "\n")
	i := 0
	for i < len(changes) {
		j := i + 1
		for j < len(changes) && changes[j].A <= changes[j-1].X+6 {
			j++
		}
		first := changes[i]
		last := changes[j-1]
		var a int
		if first.A > 3 {
			a = first.A - 3
		} else {
			a = 0
		}
		var b int
		if first.B > 3 {
			b = first.B - 3
		} else {
			b = 0
		}
		x := min(last.X+3, len(old))
		y := min(last.Y+3, len(fresh))
		*out += ("@@ -" + outcomeRange(a, x) + " +" + outcomeRange(b, y) + " @@\n")
		prev := a
		end := j
		for k := i; k < end; k++ {
			change := changes[k]
			outcomeDiffLines(out, " ", old, prev, change.A)
			outcomeDiffLines(out, "-", old, change.A, change.X)
			outcomeDiffLines(out, "+", fresh, change.B, change.Y)
			prev = change.X
		}
		outcomeDiffLines(out, " ", old, prev, x)
		i = j
	}
}

func outcomeCompare(before, after rt.Map[string, string]) OutcomeDelta {
	result := OutcomeDelta{FilesChanged: loopChangedKeys(before, after)}
	for _, name := range result.FilesChanged {
		if ciIn([]string{"spec", "test", "tests"}, rt.Split(name, "/")[0]) || strings.Contains(name, ".spec.") || strings.Contains(name, ".test.") {
			result.Specs = append(result.Specs, name)
			if after.Lookup(name) != nil {
				result.OverlaySpecs = append(result.OverlaySpecs, name)
			}
		}
		old, _ := before.Get(name)
		fresh, _ := after.Get(name)
		if old != fresh {
			outcomeDiffFile(&result.Patch, name, outcomeLines(old), outcomeLines(fresh))
		}
	}
	for _, line := range outcomeLines(result.Patch) {
		if (strings.HasPrefix(line, "+") || strings.HasPrefix(line, "-")) && !strings.HasPrefix(line, "+++") && !strings.HasPrefix(line, "---") {
			result.DiffLines++
		}
	}
	return result
}
