package dmb

import (
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

// models.yml accepts block and flow collections. Convert just this data
// subset to values. An invalid document must never register partial entries.
type ProviderLine struct {
	Indent int
	Text   string
}

func providerFieldEnd(text string, delimiter byte) (int, error) {
	var quote byte
	depth := 0
	i := 0
	for i < len(text) {
		c := text[i]
		if quote != 0 {
			if quote == 34 && c == 92 {
				i += 2
				continue
			}
			if c == quote {
				quote = 0
			}
		} else {
			if c == delimiter && depth == 0 {
				return i, nil
			}
			if err := providerFieldTrack(&quote, &depth, c); err != nil {
				return 0, err
			}
		}
		i++
	}
	if quote != 0 || depth != 0 {
		return 0, DbError{Message: "unterminated value in models.yml"}
	}
	return len(text), nil
}

func providerFieldTrack(quote *byte, depth *int, c byte) error {
	if c == 34 || c == 39 {
		*quote = c
	} else if c == 123 || c == 91 {
		*depth++
	} else if c == 125 || c == 93 {
		if *depth == 0 {
			return DbError{Message: "unexpected closing bracket in models.yml"}
		}
		*depth--
	}
	return nil
}

func providerUnquote(text string) (string, error) {
	if strings.HasPrefix(text, "\"") {
		v, err := jsonx.Decode[string](text)
		if err != nil {
			return "", DbError{Message: "invalid quoted provider value"}
		}
		return v, nil
	}
	if strings.HasPrefix(text, "'") {
		if len(text) < 2 || !strings.HasSuffix(text, "'") {
			return "", DbError{Message: "invalid quoted provider value"}
		}
		return rt.Replace(text[1:len(text)-1], "''", "'"), nil
	}
	if strings.HasPrefix(text, "&") || strings.HasPrefix(text, "*") || strings.HasPrefix(text, "!") {
		return "", DbError{Message: "unsupported YAML tag or alias"}
	}
	return text, nil
}

func providerPair(text string) (string, string, error) {
	i, err := providerFieldEnd(text, 58)
	if err != nil {
		return "", "", err
	}
	if i == 0 || i == len(text) {
		return "", "", DbError{Message: "invalid provider mapping"}
	}
	v, err := providerUnquote(rt.Trim(text[:i]))
	if err != nil {
		return "", "", err
	}
	return v, rt.Trim(text[i+1 : len(text)]), nil
}

func providerInline(text string, depth int) (jsonx.Value, error) {
	if depth > 32 {
		return jsonx.Value{}, DbError{Message: "models.yml is too deeply nested"}
	}
	mapValue := strings.HasPrefix(text, "{")
	if !mapValue && !strings.HasPrefix(text, "[") {
		switch text {
		case "", "null", "~":
			return jsonx.Value{}, nil
		case "true", "True", "TRUE":
			return jsonx.Bool(true), nil
		case "false", "False", "FALSE":
			return jsonx.Bool(false), nil
		default:
			v, err := providerUnquote(text)
			if err != nil {
				return jsonx.Value{}, err
			}
			return cockpitStr(v), nil
		}
	}
	if mapValue && !strings.HasSuffix(text, "}") || !mapValue && !strings.HasSuffix(text, "]") {
		return jsonx.Value{}, DbError{Message: "unclosed provider collection"}
	}
	var fields rt.Map[string, jsonx.Value]
	var items []jsonx.Value
	rest := rt.Trim(text[1 : len(text)-1])
	for !(rest == "") {
		end, err := providerFieldEnd(rest, 44)
		if err != nil {
			return jsonx.Value{}, err
		}
		part := rt.Trim(rest[:end])
		if mapValue {
			key, raw, err := providerPair(part)
			if err != nil {
				return jsonx.Value{}, err
			}
			if fields.Has(key) {
				return jsonx.Value{}, DbError{Message: "duplicate provider mapping"}
			}
			v, err := providerInline(raw, depth+1)
			if err != nil {
				return jsonx.Value{}, err
			}
			fields.Insert(key, v)
		} else {
			v, err := providerInline(part, depth+1)
			if err != nil {
				return jsonx.Value{}, err
			}
			items = append(items, v)
		}
		if end == len(rest) {
			break
		}
		rest = rt.Trim(rest[end+1 : len(rest)])
	}
	if mapValue {
		return rulesObj(fields), nil
	}
	return tourRows(items), nil
}

func providerNestedValue(lines []ProviderLine, index *int, indent, depth int, list bool, raw string) (jsonx.Value, error) {
	if !(raw == "") {
		v, err := providerInline(raw, depth+1)
		if err != nil {
			return jsonx.Value{}, err
		}
		return v, nil
	}
	if *index < len(lines) && (lines[*index].Indent > indent || !list && lines[*index].Indent == indent && lines[*index].Text == "-") {
		v, err := providerBlock(lines, index, depth+1)
		if err != nil {
			return jsonx.Value{}, err
		}
		return v, nil
	}
	return jsonx.Value{}, nil
}

func providerBlock(lines []ProviderLine, index *int, depth int) (jsonx.Value, error) {
	if depth > 32 {
		return jsonx.Value{}, DbError{Message: "models.yml is too deeply nested"}
	}
	indent := lines[*index].Indent
	if strings.HasPrefix(lines[*index].Text, "{") || strings.HasPrefix(lines[*index].Text, "[") || lines[*index].Text != "-" && !strings.Contains(lines[*index].Text, ":") {
		text := lines[*index].Text
		*index++
		v, err := providerInline(text, depth)
		if err != nil {
			return jsonx.Value{}, err
		}
		return v, nil
	}
	list := lines[*index].Text == "-"
	var fields rt.Map[string, jsonx.Value]
	var items []jsonx.Value
	for *index < len(lines) && lines[*index].Indent == indent {
		text2 := lines[*index].Text
		if text2 == "-" != list {
			break
		}
		*index++
		var key string
		var raw string
		if list {
			key, raw = "", ""
		} else {
			v2, v3, err := providerPair(text2)
			if err != nil {
				return jsonx.Value{}, err
			}
			key, raw = v2, v3
		}
		value, err := providerNestedValue(lines, index, indent, depth, list, raw)
		if err != nil {
			return jsonx.Value{}, err
		}
		if list {
			items = append(items, value)
		} else {
			if fields.Has(key) {
				return jsonx.Value{}, DbError{Message: "duplicate provider mapping"}
			}
			fields.Insert(key, value)
		}
	}
	if list {
		return tourRows(items), nil
	}
	return rulesObj(fields), nil
}

func providerYaml(text string) (jsonx.Value, error) {
	if result := rt.Try(jsonx.Parse(text)); result.Err == nil {
		return result.Value, nil
	}
	var lines []ProviderLine
	for _, line := range rt.Lines(text) {
		clean := ciNoComment(line)
		indent := ciIndent(clean)
		value := rt.Trim(clean)
		if value == "" || value == "---" || value == "..." {
			continue
		}
		if strings.HasPrefix(value, "- ") {
			lines = append(lines, ProviderLine{Indent: indent, Text: "-"})
			body := rt.Trim(value[1:len(value)])
			indent += len(value) - len(body)
			value = body
		}
		lines = append(lines, ProviderLine{Indent: indent, Text: value})
	}
	if len(lines) == 0 {
		return jsonx.Value{}, nil
	}
	i := 0
	value, err := providerBlock(lines, &i, 0)
	if err != nil {
		return jsonx.Value{}, err
	}
	if i != len(lines) {
		return jsonx.Value{}, DbError{Message: "invalid indentation in models.yml"}
	}
	return value, nil
}
