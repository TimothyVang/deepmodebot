package dmb

import (
	"math"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

// text holds the message's own lines for verdicts and traces. rendered also
// includes nested diagnostics, whose prefixes must stay in their original order.
type ChartMessage struct {
	Code     int
	Level    int
	Text     string
	Rendered string
	Plain    bool
	HasBody  bool
}

type ChartFrame struct {
	Code   int
	Level  int
	Before string
	Lines  []string
	Body   []string
}

func chartTwo(n int) string {
	if n < 10 {
		return "0" + strconv.Itoa(n)
	}
	return strconv.Itoa(n)
}

// TLC formats times longer than a day as a UTC day of year, starting in 1970.
func chartRuntime(ms int) string {
	hh := chartTwo(ms / 3600000 % 24)
	mm := chartTwo(ms / 60000 % 60)
	ss := chartTwo(ms / 1000 % 60)
	if ms > 86400000 {
		days := (ms/86400000 - 1) % 146097
		year := 1970
		for {
			leap := year%4 == 0 && (year%100 != 0 || year%400 == 0)
			var span int
			if leap {
				span = 366
			} else {
				span = 365
			}
			if days < span {
				break
			}
			days -= span
			year++
		}
		return strconv.Itoa(days+1) + "d " + hh + "h"
	}
	if ms > 3600000 {
		return hh + "h " + mm + "min"
	}
	if ms > 60000 {
		return mm + "min " + ss + "s"
	}
	return ss + "s"
}

func chartRender(frame ChartFrame) string {
	body := strings.Join(frame.Body, "\n")
	if frame.Code == 2122 {
		if found := findRule(compileRule("^(\\d+): Back to state: "), body, 0); found != nil {
			return frame.Before + "Back to state " + found.Groups[1] + ": " + body[found.End:len(body)]
		}
		return frame.Before + body
	}
	if frame.Code == 2186 {
		if found := findRule(compileRule("^Finished in (\\d+)ms"), body, 0); found != nil {
			ms, err := rt.ParseCount(found.Groups[1])
			if err != nil {
				ms = math.MaxInt
			}
			var timeValue string
			if ms > 8640000086400000 {
				timeValue = "NaNd NaNh"
			} else {
				timeValue = chartRuntime(ms)
			}
			return frame.Before + "Finished in " + timeValue + body[found.End:len(body)]
		}
		return frame.Before + body
	}
	var prefixValue string
	switch frame.Level {
	case 1:
		prefixValue = "Error: "
	case 2:
		prefixValue = "TLC Bug: "
	case 3:
		prefixValue = "Warning: "
	case 4:
		prefixValue = "State "
	default:
		prefixValue = ""
	}
	return frame.Before + prefixValue + body
}

func chartCloseMessage(stack *[]ChartFrame, out *[]ChartMessage, cut bool) {
	frame, ok := rt.Pop(stack)
	if !ok {
		return
	}
	if cut && len(frame.Body) == 0 {
		return
	}
	rendered := chartRender(frame)
	depth := len(*stack)
	if depth > 0 {
		(*stack)[depth-1].Body = append((*stack)[depth-1].Body, rendered)
		return
	}
	*out = append(*out, ChartMessage{
		Code:     frame.Code,
		Level:    frame.Level,
		Text:     strings.Join(frame.Lines, "\n"),
		Rendered: rendered,
		HasBody:  !(len(frame.Body) == 0),
	})
}

func chartMessages(raw string) []ChartMessage {
	start := compileRule("@!@!@STARTMSG (\\d+):(\\d+) @!@!@$")
	end := compileRule("^@!@!@ENDMSG \\d+ @!@!@$")
	var stack []ChartFrame
	var out []ChartMessage
	lines := rt.Split(raw, "\n")
	for i := range len(lines) {
		line := lines[i]
		if strings.HasSuffix(line, "\r") {
			line = line[:len(line)-1]
		}
		if i+1 == len(lines) && (line == "" || strings.HasPrefix(line, "@!@!@")) {
			break
		}
		if strings.HasSuffix(line, " @!@!@") {
			if found := findRule(start, line, 0); found != nil {
				chartPushFrame(&stack, line, found)
				continue
			}
			if findRule(end, line, 0) != nil {
				chartCloseMessage(&stack, &out, false)
				continue
			}
		}
		depth := len(stack)
		if depth == 0 {
			out = append(out, ChartMessage{Plain: true, Text: line, Rendered: line, HasBody: true})
		} else {
			if depth == 1 {
				stack[0].Lines = append(stack[0].Lines, line)
			}
			stack[depth-1].Body = append(stack[depth-1].Body, line)
		}
	}
	for !(len(stack) == 0) {
		chartCloseMessage(&stack, &out, true)
	}
	return out
}

func chartPushFrame(stack *[]ChartFrame, line string, found *Hit) {
	v, err := rt.ParseCount(found.Groups[1])
	if err != nil {
		v = math.MaxInt
	}
	v2, err := rt.ParseCount(found.Groups[2])
	if err != nil {
		v2 = math.MaxInt
	}
	*stack = append(*stack, ChartFrame{Code: v, Level: v2, Before: line[:found.Start]})
}

func chartActionOf(m ChartMessage) *string {
	found := findRule(compileRule("^\\d+: (?:Back to state: )?<([^\\s>]+)"), m.Text, 0)
	if found == nil {
		return nil
	}
	return new(found.Groups[1])
}

func chartStateBody(m ChartMessage) string {
	lines := rt.Split(m.Text, "\n")
	var body []string
	end := len(lines)
	for i := 1; i < end; i++ {
		if rt.Trim(lines[i]) == "" {
			break
		}
		body = append(body, lines[i])
	}
	return strings.Join(body, "\n")
}

func chartPlainText(messages []ChartMessage) string {
	warned := false
	var text strings.Builder
	for i := range len(messages) {
		m := messages[i]
		if m.Code == 2220 || m.Code == 2219 {
			continue
		}
		progress := m.Code == 2200
		if m.HasBody && !progress {
			text.WriteString(m.Rendered)
			text.WriteString("\n")
		}
		if m.Level == 3 && !warned {
			text.WriteString("(Use the -nowarning option to disable this warning.)\n")
			warned = true
		}
		if progress && m.HasBody && (i+1 == len(messages) || messages[i+1].Code != 2199) {
			text.WriteString(m.Rendered)
			text.WriteString("\n")
		}
	}
	return text.String()
}
