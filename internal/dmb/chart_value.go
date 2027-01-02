package dmb

import (
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func chartSpace(c uint32) bool {
	return c == 65279 || c != 133 && rt.IsSpace(uint32(c))
}

func chartUnreadable(text string, pos int) UsageError {
	sample := firstChars(text[pos:len(text)], 20)
	return UsageError{Message: "cannot read TLA+ value at \"" + sample + "\""}
}

func chartQuotedEnd(text string, start int) *int {
	i := start + 1
	for i < len(text) {
		b := text[i]
		i++
		if b == 34 {
			return new(i)
		}
		if b != 92 {
			continue
		}
		if i == len(text) {
			return nil
		}
		next := rt.DecodeChar(text, i)
		if next.C == 10 || next.C == 13 || next.C == 8232 || next.C == 8233 {
			return nil
		}
		i += next.Len
	}
	return nil
}

func chartDigit(b byte) bool {
	return b >= 48 && b <= 57
}

func chartTokenEnd(text string, pos int) *int {
	if pos >= len(text) {
		return nil
	}
	b := text[pos]
	if b == 34 {
		return chartQuotedEnd(text, pos)
	}
	var punct string
	switch b {
	case 60:
		punct = "<<"
	case 62:
		punct = ">>"
	case 124:
		punct = "|->"
	case 58:
		punct = ":>"
	case 64:
		punct = "@@"
	case 46:
		punct = ".."
	default:
		punct = ""
	}
	if !(punct == "") {
		if strings.HasPrefix(text[pos:len(text)], punct) {
			return new(pos + len(punct))
		}
		return nil
	}
	end := pos + 1
	if b == 45 || chartDigit(b) {
		for end < len(text) && chartDigit(text[end]) {
			end++
		}
		if b == 45 && end == pos+1 {
			return nil
		}
	} else if rewardWord(b) {
		for end < len(text) && rewardWord(text[end]) {
			end++
		}
	} else {
		switch b {
		case 40, 41, 44, 91, 93, 123, 125:
		default:
			return nil
		}
	}
	return new(end)
}

type ChartValueParser struct {
	Source  string
	Tokens  []string
	Offsets []int
	Index   int
}

func chartValueError(p ChartValueParser) UsageError {
	var pos int
	if p.Index >= len(p.Offsets) {
		pos = len(p.Source)
	} else if p.Index == 0 {
		pos = p.Offsets[0]
	} else {
		pos = p.Offsets[p.Index-1]
	}
	return chartUnreadable(p.Source, pos)
}

func chartTakeValue(p *ChartValueParser) (string, error) {
	if p.Index == len(p.Tokens) {
		return "", chartValueError(*p)
	}
	p.Index++
	return p.Tokens[p.Index-1], nil
}

func chartValueName(token string) bool {
	alpha := false
	for i := range len(token) {
		if !rewardWord(token[i]) {
			return false
		}
		if hookAlpha(token[i]) {
			alpha = true
		}
	}
	return alpha
}

func chartCompositeKey(p *ChartValueParser, style string, index int) (jsonx.Value, error) {
	if style == "tuple" {
		return cockpitNum(index + 1), nil
	}
	if style == "record" {
		name, err := chartTakeValue(p)
		if err != nil {
			return jsonx.Value{}, err
		}
		if !chartValueName(name) {
			return jsonx.Value{}, chartValueError(*p)
		}
		v, err := chartTakeValue(p)
		if err != nil {
			return jsonx.Value{}, err
		}
		if v != "|->" {
			return jsonx.Value{}, chartValueError(*p)
		}
		return cockpitStr(name), nil
	}
	key, err := chartValueItem(p)
	if err != nil {
		return jsonx.Value{}, err
	}
	v2, err := chartTakeValue(p)
	if err != nil {
		return jsonx.Value{}, err
	}
	if v2 != ":>" {
		return jsonx.Value{}, chartValueError(*p)
	}
	return key, nil
}

func chartComposite(p *ChartValueParser, open string) (jsonx.Value, error) {
	var closeValue string
	var style string
	switch open {
	case "{":
		closeValue, style = "}", "set"
	case "<<":
		closeValue, style = ">>", "tuple"
	case "[":
		closeValue, style = "]", "record"
	default:
		closeValue, style = ")", "pairs"
	}
	var keys []jsonx.Value
	var values []jsonx.Value
	if style != "pairs" && p.Index < len(p.Tokens) && p.Tokens[p.Index] == closeValue {
		p.Index++
	} else {
		for {
			if style != "set" {
				v, err := chartCompositeKey(p, style, len(values))
				if err != nil {
					return jsonx.Value{}, err
				}
				keys = append(keys, v)
			}
			v2, err := chartValueItem(p)
			if err != nil {
				return jsonx.Value{}, err
			}
			values = append(values, v2)
			delimiter, err := chartTakeValue(p)
			if err != nil {
				return jsonx.Value{}, err
			}
			if delimiter == closeValue {
				break
			}
			var expected string
			if style == "pairs" {
				expected = "@@"
			} else {
				expected = ","
			}
			if delimiter != expected {
				return jsonx.Value{}, chartValueError(*p)
			}
		}
	}
	if style == "set" {
		return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "kind", B: cockpitStr("set")}, rt.Tuple2[string, jsonx.Value]{A: "members", B: tourRows(values)}}), nil
	}
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "kind", B: cockpitStr("function")}, rt.Tuple2[string, jsonx.Value]{A: "printedAs", B: cockpitStr(style)}, rt.Tuple2[string, jsonx.Value]{A: "keys", B: tourRows(keys)}, rt.Tuple2[string, jsonx.Value]{A: "values", B: tourRows(values)}}), nil
}

func chartValueString(token string, p ChartValueParser) (string, error) {
	var out strings.Builder
	i := 1
	for i+1 < len(token) {
		ch := rt.DecodeChar(token, i)
		i += ch.Len
		if ch.C != 92 {
			out.WriteRune(rune(ch.C))
			continue
		}
		subject := token[i]
		switch subject {
		case 34:
			out.WriteString("\"")
		case 92:
			out.WriteString("\\")
		case 110:
			out.WriteString("\n")
		case 116:
			out.WriteString("\t")
		case 114:
			out.WriteString("\r")
		case 102:
			out.WriteString("\f")
		default:
			return "", chartValueError(p)
		}
		i++
	}
	return out.String(), nil
}

func chartValueNumber(token string) *jsonx.Value {
	negative := strings.HasPrefix(token, "-")
	var i int
	if negative {
		i = 1
	} else {
		i = 0
	}
	if i >= len(token) || !chartDigit(token[i]) {
		return nil
	}
	for i+1 < len(token) && token[i] == 48 {
		i++
	}
	digits := token[i:len(token)]
	var number string
	if negative {
		number = "-" + digits
	} else {
		number = digits
	}
	v, err := jsonx.Parse(number)
	if err != nil {
		return nil
	}
	return new(v)
}

func chartValueItem(p *ChartValueParser) (jsonx.Value, error) {
	tValue, err := chartTakeValue(p)
	if err != nil {
		return jsonx.Value{}, err
	}
	switch tValue {
	case "TRUE":
		v, err := jsonx.Parse("true")
		if err != nil {
			v = jsonx.Value{}
		}
		return v, nil
	case "FALSE":
		v2, err := jsonx.Parse("false")
		if err != nil {
			v2 = jsonx.Value{}
		}
		return v2, nil
	case "{", "<<", "[", "(":
		v3, err := chartComposite(p, tValue)
		if err != nil {
			return jsonx.Value{}, err
		}
		return v3, nil
	default:
	}
	if strings.HasPrefix(tValue, "\"") {
		v4, err := chartValueString(tValue, *p)
		if err != nil {
			return jsonx.Value{}, err
		}
		return cockpitStr(v4), nil
	}
	if found := chartValueNumber(tValue); found != nil {
		if p.Index >= len(p.Tokens) || p.Tokens[p.Index] != ".." {
			return *found, nil
		}
		p.Index++
		v5, err := chartTakeValue(p)
		if err != nil {
			return jsonx.Value{}, err
		}
		found2 := chartValueNumber(v5)
		if found2 == nil {
			return jsonx.Value{}, chartValueError(*p)
		}
		var hi jsonx.Value = *found2
		return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "kind", B: cockpitStr("interval")}, rt.Tuple2[string, jsonx.Value]{A: "lo", B: *found}, rt.Tuple2[string, jsonx.Value]{A: "hi", B: hi}}), nil
	}
	if !chartValueName(tValue) {
		return jsonx.Value{}, chartValueError(*p)
	}
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "kind", B: cockpitStr("model")}, rt.Tuple2[string, jsonx.Value]{A: "name", B: cockpitStr(tValue)}}), nil
}

func chartParseValue(text string) (jsonx.Value, error) {
	p := ChartValueParser{Source: text}
	pos := 0
	for pos < len(text) {
		ch := rt.DecodeChar(text, pos)
		if chartSpace(ch.C) {
			pos += ch.Len
			continue
		}
		found := chartTokenEnd(text, pos)
		if found == nil {
			return jsonx.Value{}, chartUnreadable(text, pos)
		}
		end := *found
		p.Tokens = append(p.Tokens, text[pos:end])
		p.Offsets = append(p.Offsets, pos)
		pos = end
	}
	value, err := chartValueItem(&p)
	if err != nil {
		return jsonx.Value{}, err
	}
	if p.Index < len(p.Tokens) {
		p.Index++
		return jsonx.Value{}, chartValueError(p)
	}
	return value, nil
}
