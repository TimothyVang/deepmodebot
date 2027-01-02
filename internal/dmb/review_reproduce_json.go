package dmb

import (
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

// Decode JSON with the same BOM and leading zero rules as the reference
// evaluator. Reject unpaired surrogates and out-of-range scalar values.
func rvJSONUnit(raw []byte, at, width int, le bool) uint32 {
	var c uint32
	for j := range width {
		var index int
		if le {
			index = at + width - j - 1
		} else {
			index = at + j
		}
		c = c<<8 | uint32(raw[index])
	}
	return c
}

func rvJSONUtf32(raw []byte) bool {
	return len(raw) >= 4 && (raw[0] == 255 && raw[1] == 254 && raw[2] == 0 && raw[3] == 0 || raw[0] == 0 && raw[1] == 0 && raw[2] == 254 && raw[3] == 255 || raw[0] == 0 && raw[1] == 0 && raw[2] == 0 || raw[1] == 0 && raw[2] == 0 && raw[3] == 0)
}

func rvJSONEncoding(raw []byte) (int, bool, int) {
	width := 1
	le := false
	at := 0
	if rvJSONUtf32(raw) {
		width = 4
		le = raw[0] != 0
		if le && raw[0] == 255 && raw[1] == 254 || !le && raw[2] == 254 && raw[3] == 255 {
			at = 4
		}
	} else if len(raw) >= 2 {
		if raw[0] == 255 && raw[1] == 254 || raw[0] == 254 && raw[1] == 255 {
			width = 2
			le = raw[0] == 255
			at = 2
		} else if raw[0] == 0 || raw[1] == 0 {
			width = 2
			le = raw[0] != 0
		}
	}
	return width, le, at
}

func rvJSONText(raw []byte) *string {
	width, le, at := rvJSONEncoding(raw)
	if width == 1 {
		if len(raw) >= 3 && raw[0] == 239 && raw[1] == 187 && raw[2] == 191 {
			at = 3
		}
		v, err := rt.Text(raw[at:])
		if err != nil {
			return nil
		}
		return new(v)
	}
	if len(raw)%width != 0 {
		return nil
	}
	var out strings.Builder
	var high uint32
	for at < len(raw) {
		c := rvJSONUnit(raw, at, width, le)
		at += width
		if high != 0 {
			if c < 0xdc00 || c > 0xdfff {
				return nil
			}
			c = 65536 + (high-0xd800)*1024 + (c - 0xdc00)
			high = 0
		} else if width == 2 && c >= 0xd800 && c <= 0xdbff {
			high = c
			continue
		}
		if c > 0x10ffff || c >= 0xd800 && c <= 0xdfff {
			return nil
		}
		out.WriteRune(rune(uint32(c)))
	}
	if high != 0 {
		return nil
	}
	return new(out.String())
}

func rvPointer(data jsonx.Value, pointer string) *jsonx.Value {
	if !rvCanonicalPointer(pointer) {
		return nil
	}
	var current jsonx.Value = data
	if pointer == "" {
		return new(current)
	}
	parts := rt.Split(pointer, "/")
	end := len(parts)
	for i := 1; i < end; i++ {
		name := rt.Replace(rt.Replace(parts[i], "~1", "/"), "~0", "~")
		if current.IsList() {
			items := current.Items()

			if !gapDigits(name) || len(name) > 1 && strings.HasPrefix(name, "0") {
				return nil
			}
			index, err := rt.ParseCount(name)
			if err != nil {
				return nil
			}
			if index >= len(items) {
				return nil
			}
			current = items[index]
		} else {
			v, ok := current.Get(name)
			if !ok {
				return nil
			}
			current = v
		}
	}
	return new(current)
}

func rvJSONEquals(raw []byte, command jsonx.Value) bool {
	found := rvJSONText(raw)
	if found == nil {
		return false
	}
	text := *found
	data, err := rvParseIncremental([]byte(text))
	if err != nil {
		return false
	}
	found2 := rvPointer(data, boardDisplay(command, "pointer", ""))
	if found2 == nil {
		return false
	}
	var found3 jsonx.Value = *found2
	v2 := reviewScoreDigest(found3)
	v, _ := command.Get("expected")
	return v2 == reviewScoreDigest(v)
}

func rvConsumerResult(raw []byte, id string) (bool, error) {
	errorValue := UsageError{Message: "consumer verifier must return one JSON result"}
	found := rvJSONText(raw)
	if found == nil {
		return false, errorValue
	}
	text := *found
	result, err := jsonx.Parse(text)
	if err != nil {
		return false, errorValue
	}
	invalid := UsageError{Message: "consumer verifier returned an invalid result contract"}
	schema, _ := result.Get("schema")
	if !e2eFields(result, []string{"schema", "test_id", "passed"}) || !rt.Equal(schema.AsFloat(), new(float64(1.0))) && !rt.Equal(schema.AsBool(), new(true)) || !rt.Equal(hookString(result, "test_id"), new(id)) {
		return false, invalid
	}
	v, _ := result.Get("passed")
	found2 := v.AsBool()
	if found2 == nil {
		return false, invalid
	}
	return *found2, nil
}
