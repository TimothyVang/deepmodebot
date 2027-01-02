package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type Summary struct {
	Selected []string
	Tail     []string
	Count    int
}

func prefix(text string) string {
	if len(text) <= 300 {
		return text
	}
	n := 0
	for i := range len(text) {
		if rt.CharBoundary(text, i) {
			if n == 300 {
				return text[:i]
			}
			n++
		}
	}
	return text
}

func important(text string) bool {
	lower := rt.AsciiLower(text)
	for _, term := range []string{"error", "fail", "panic", "blocked", "exception", "assertion", "warning:"} {
		if strings.Contains(lower, term) {
			return true
		}
	}
	return false
}

func recordLine(summary *Summary, line string) {
	text := prefix(rt.Trim(line))
	if text == "" {
		return
	}
	summary.Count++
	if len(summary.Selected) < 12 && important(text) && !slices.Contains(summary.Selected, text) {
		summary.Selected = append(summary.Selected, text)
	} else {
		n := len(summary.Tail)
		if n > 0 && summary.Tail[n-1] == text {
			return
		}
		if n == 6 {
			summary.Tail = slices.Clone(summary.Tail[1:6])
		}
		summary.Tail = append(summary.Tail, text)
	}
}

func render(summary Summary) string {
	lines := slices.Clone(summary.Selected)
	omitted := summary.Count - len(lines) - len(summary.Tail)
	if omitted > 0 {
		lines = append(lines, "... "+strconv.Itoa(omitted)+" lines omitted ...")
	}
	for _, line := range summary.Tail {
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
}

func compact(h *Host) (byte, error) {
	summary := Summary{Selected: []string{}, Tail: []string{}, Count: 0}
	chunk := []byte(nil)
	line := []byte(nil)
	for {
		chunk = chunk[:0]
		n, err := h.Stdio.Read(&chunk)
		if err != nil {
			return 0, err
		}
		data := chunk
		for i := range n {
			if data[i] == 10 {
				v, err := rt.Text(line)
				if err != nil {
					h.Stdio.Eprintln("Cannot read log: stream did not contain valid UTF-8")
					return 1, nil
				}
				recordLine(&summary, v)
				line = line[:0]
			} else {
				line = append(line, data[i])
			}
		}
		if n == 0 {
			break
		}
	}
	v, err := rt.Text(line)
	if err != nil {
		h.Stdio.Eprintln("Cannot read log: stream did not contain valid UTF-8")
		return 1, nil
	}
	recordLine(&summary, v)
	if err := h.Stdio.Write([]byte(render(summary) + "\n")); err != nil {
		return 0, err
	}
	return 0, nil
}
