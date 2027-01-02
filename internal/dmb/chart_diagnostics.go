package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func chartFirstLines(text string) string {
	lines := rt.Split(rt.Trim(text), "\n")
	if len(lines) <= 40 {
		return rt.Trim(text)
	}
	head := strings.Join(slices.Clone(lines[0:40]), "\n")
	return head + "\n... " + strconv.Itoa(len(lines)-40) + " more lines"
}

func chartSanyDiagnostic(lines []string) jsonx.Value {
	for i := range len(lines) {
		line := lines[i]
		if !strings.HasPrefix(line, "***") {
			continue
		}
		tail := line[3:len(line)]
		if strings.HasPrefix(tail, " ") {
			tail = tail[1:len(tail)]
		}
		if strings.HasPrefix(tail, "Errors") || strings.HasPrefix(tail, "Abort messages") || strings.HasPrefix(tail, "Parse Error") {
			return cockpitStr(chartFirstLines(strings.Join(slices.Clone(lines[i:len(lines)]), "\n")))
		}
	}
	return jsonx.Value{}
}

func chartDiagnostic(op, raw string) jsonx.Value {
	messages := chartMessages(raw)
	if op == "stop" {
		var errorsValue []ChartMessage
		for _, m := range messages {
			if m.Level == 1 || m.Level == 2 || m.Level == 4 && !(len(errorsValue) == 0) {
				errorsValue = append(errorsValue, m)
			}
		}
		if !(len(errorsValue) == 0) {
			return cockpitStr(chartFirstLines(chartPlainText(errorsValue)))
		}
	}
	lines := rt.Split(rt.Trim(chartPlainText(messages)), "\n")
	if op == "sany-errors" {
		return chartSanyDiagnostic(lines)
	}
	var start int
	if len(lines) > 30 {
		start = len(lines) - 30
	} else {
		start = 0
	}
	return cockpitStr(strings.Join(slices.Clone(lines[start:len(lines)]), "\n"))
}
