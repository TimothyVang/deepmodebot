package dmb

import (
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type ChartMarkBuffer struct {
	Text  string
	Depth int64
	Top   []int
	Inner []int
}

// Only separators at the first two tuple levels split the mark. Commas in
// strings, nested functions and sets stay in the original value.
func chartMarkLine(mark *ChartMarkBuffer, line string) error {
	base := len(mark.Text)
	mark.Text += line
	mark.Text += "\n"
	i := 0
	last := 0
	for i < len(line) {
		current := rt.DecodeChar(line, i)
		if chartSpace(current.C) {
			i += current.Len
			continue
		}
		found := chartTokenEnd(line, i)
		if found == nil {
			return chartUnreadable(line+"\n", last)
		}
		end := *found
		switch current.C {
		case 44:
			if mark.Depth == 1 {
				mark.Top = append(mark.Top, base+i)
			}
			if mark.Depth == 2 {
				mark.Inner = append(mark.Inner, base+i)
			}
		case 60, 123, 91, 40:
			mark.Depth++
		case 62, 125, 93, 41:
			mark.Depth--
		default:
		}
		i = end
		last = end
	}
	return nil
}

func chartBadMark(text string) UsageError {
	sample := firstChars(text, 2000)
	return UsageError{Message: "TLC printed a mark that the command cannot read:\n" + sample}
}

func chartMarkResult(mark ChartMarkBuffer) (jsonx.Value, error) {
	text := rt.TrimEnd(mark.Text)
	if len(mark.Top) != 2 || !strings.HasSuffix(text, ">>") {
		return jsonx.Value{}, chartBadMark(mark.Text)
	}
	a := mark.Top[0]
	b := mark.Top[1]
	tuple := rt.Trim(text[a+1 : b])
	if len(tuple) < 4 || !strings.HasPrefix(tuple, "<<") || !strings.HasSuffix(tuple, ">>") {
		return jsonx.Value{}, chartBadMark(mark.Text)
	}
	var values []jsonx.Value
	start := b - len(rt.TrimStart(text[a+1:b])) + 2
	closeValue := start + len(tuple) - 4
	for _, offset := range mark.Inner {
		if offset < start || offset >= closeValue {
			continue
		}
		v, err := chartParseValue(text[start:offset])
		if err != nil {
			return jsonx.Value{}, err
		}
		values = append(values, v)
		start = offset + 1
	}
	v, err := chartParseValue(text[start:closeValue])
	if err != nil {
		return jsonx.Value{}, err
	}
	values = append(values, v)
	names, err := chartParseValue(text[b+1 : len(text)-2])
	if err != nil {
		return jsonx.Value{}, err
	}
	if boardDisplay(names, "kind", "") != "set" {
		return jsonx.Value{}, chartBadMark(mark.Text)
	}
	broken := rulesRows(names, "members")
	for _, name := range broken {
		if name.AsString() == nil {
			return jsonx.Value{}, chartBadMark(mark.Text)
		}
	}
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "values", B: tourRows(values)}, rt.Tuple2[string, jsonx.Value]{A: "broken", B: tourRows(broken)}}), nil
}

func chartReadMarks(messages []ChartMessage, tag string) (jsonx.Value, error) {
	prefixValue := "\"" + tag + "\","
	mark := ChartMarkBuffer{}
	var results []jsonx.Value
	for _, message := range messages {
		if !message.Plain {
			continue
		}
		line := message.Text
		if mark.Text == "" && (!strings.HasPrefix(line, "<<") || !strings.HasPrefix(rt.TrimStart(line[2:len(line)]), prefixValue)) {
			continue
		}
		if err := chartMarkLine(&mark, line); err != nil {
			return jsonx.Value{}, err
		}
		if mark.Depth > 0 {
			continue
		}
		v, err := chartMarkResult(mark)
		if err != nil {
			return jsonx.Value{}, err
		}
		results = append(results, v)
		mark = ChartMarkBuffer{}
	}
	if !(mark.Text == "") {
		sample := firstChars(mark.Text, 2000)
		return jsonx.Value{}, UsageError{Message: "TLC's output ends inside a marked state, so the command cannot tell which rules it breaks:\n" + sample}
	}
	return tourRows(results), nil
}
