// Package jsonx reads and writes JSON without losing what the input said: objects keep the order
// of their members, duplicates included, and numbers keep their exact text.
package jsonx

import (
	"math"
	"slices"
	"strconv"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type kind uint8

const (
	kindNull kind = iota
	kindBool
	kindNumber
	kindString
	kindList
	kindObject
)

// Value is any JSON value. The zero value is null. Values are never changed in place, so copies
// may share their parts.
type Value struct {
	kind kind
	yes  bool
	text string
	node *node
}

type node struct {
	keys  []string
	items []Value
}

// Null is the JSON null.
var Null Value

// Bool makes a JSON boolean.
func Bool(b bool) Value { return Value{kind: kindBool, yes: b} }

// Number makes a number from its JSON text.
func Number(text string) Value { return Value{kind: kindNumber, text: text} }

// String makes a JSON string.
func String(s string) Value { return Value{kind: kindString, text: s} }

// List makes an array.
func List(items []Value) Value { return Value{kind: kindList, node: &node{items: items}} }

// Object makes an object with keys[i] naming values[i].
func Object(keys []string, values []Value) Value {
	return Value{kind: kindObject, node: &node{keys: keys, items: values}}
}

func (v Value) IsNull() bool   { return v.kind == kindNull }
func (v Value) IsBool() bool   { return v.kind == kindBool }
func (v Value) IsNumber() bool { return v.kind == kindNumber }
func (v Value) IsString() bool { return v.kind == kindString }
func (v Value) IsList() bool   { return v.kind == kindList }
func (v Value) IsObject() bool { return v.kind == kindObject }

// Text is the content of a string, or the digits of a number as they were written.
func (v Value) Text() string { return v.text }

// Truth is the content of a boolean.
func (v Value) Truth() bool { return v.yes }

// Items gives the elements of a list, or the member values of an object.
func (v Value) Items() []Value {
	if v.node == nil {
		return nil
	}
	return v.node.items
}

// Keys gives the member names of an object.
func (v Value) Keys() []string {
	if v.node == nil {
		return nil
	}
	return v.node.keys
}

// Len is the number of elements or members.
func (v Value) Len() int { return len(v.Items()) }

// Get gives the member called key, the last one if there are several.
func (v Value) Get(key string) (Value, bool) {
	if p := v.Lookup(key); p != nil {
		return *p, true
	}
	return Value{}, false
}

// Lookup gives the member called key, the last one if there are several, or nil.
func (v Value) Lookup(key string) *Value {
	for i, k := range slices.Backward(v.Keys()) {
		if k == key {
			return &v.node.items[i]
		}
	}
	return nil
}

// At gives element i of a list.
func (v Value) At(i int) (Value, bool) {
	if p := v.LookupAt(i); p != nil {
		return *p, true
	}
	return Value{}, false
}

// LookupAt gives element i of a list, or nil.
func (v Value) LookupAt(i int) *Value {
	if v.kind != kindList || i < 0 || i >= len(v.node.items) {
		return nil
	}
	return &v.node.items[i]
}

// AsBool gives the content of a boolean, or nil.
func (v Value) AsBool() *bool {
	if v.kind != kindBool {
		return nil
	}
	return &v.yes
}

// AsString gives the content of a string, or nil.
func (v Value) AsString() *string {
	if v.kind != kindString {
		return nil
	}
	return &v.text
}

// AsInt gives a whole number of up to 64 bits that is not negative, or nil. One above math.MaxInt becomes
// math.MaxInt.
func (v Value) AsInt() *int {
	if v.kind != kindNumber {
		return nil
	}
	n, err := strconv.ParseUint(v.text, 10, 64)
	if err != nil {
		return nil
	}
	return new(int(min(n, math.MaxInt)))
}

// AsInt64 gives a whole number, or nil.
func (v Value) AsInt64() *int64 {
	if v.kind != kindNumber {
		return nil
	}
	n, err := strconv.ParseInt(v.text, 10, 64)
	if err != nil {
		return nil
	}
	return &n
}

// AsFloat gives a number, or nil.
func (v Value) AsFloat() *float64 {
	if v.kind != kindNumber {
		return nil
	}
	x, err := strconv.ParseFloat(v.text, 64)
	if err != nil {
		return nil
	}
	return &x
}

// Encode writes v without spaces.
func (v Value) Encode() string { return string(v.append(nil)) }

// String is the compact JSON text.
func (v Value) String() string { return v.Encode() }

func (v Value) append(b []byte) []byte {
	switch v.kind {
	case kindBool:
		return strconv.AppendBool(b, v.yes)
	case kindNumber:
		return append(b, v.text...)
	case kindString:
		return appendString(b, v.text)
	case kindList:
		b = append(b, '[')
		for i, item := range v.node.items {
			if i > 0 {
				b = append(b, ',')
			}
			b = item.append(b)
		}
		return append(b, ']')
	case kindObject:
		b = append(b, '{')
		for i, item := range v.node.items {
			if i > 0 {
				b = append(b, ',')
			}
			b = append(appendString(b, v.node.keys[i]), ':')
			b = item.append(b)
		}
		return append(b, '}')
	}
	return append(b, "null"...)
}

// CloneAny shares the parts, because a value never changes.
func (v Value) CloneAny() any { return v }

// EqualAny compares member order and the text of numbers too.
func (v Value) EqualAny(other any) bool {
	o := other.(Value)
	if v.kind != o.kind || v.yes != o.yes || v.text != o.text || !slices.Equal(v.Keys(), o.Keys()) {
		return false
	}
	return slices.EqualFunc(v.Items(), o.Items(), func(a, b Value) bool { return a.EqualAny(b) })
}

// Pretty formats JSON text with two spaces for each level.
func Pretty(text string) (string, error) {
	v, err := Parse(text)
	if err != nil {
		return "", err
	}
	return string(v.pretty(nil, 0)), nil
}

func (v Value) pretty(b []byte, depth int) []byte {
	if v.Len() == 0 {
		return v.append(b)
	}
	line := func(b []byte, depth int) []byte {
		b = append(b, '\n')
		for range depth {
			b = append(b, "  "...)
		}
		return b
	}
	brackets := "[]"
	if v.kind == kindObject {
		brackets = "{}"
	}
	b = append(b, brackets[0])
	for i, item := range v.node.items {
		if i > 0 {
			b = append(b, ',')
		}
		b = line(b, depth+1)
		if v.kind == kindObject {
			b = append(appendString(b, v.node.keys[i]), ": "...)
		}
		b = item.pretty(b, depth+1)
	}
	return append(line(b, depth), brackets[1])
}

func appendString(b []byte, s string) []byte {
	const hex = "0123456789abcdef"
	b = append(b, '"')
	from := 0
	for i := range len(s) {
		c := s[i]
		if c >= 0x20 && c != '"' && c != '\\' {
			continue
		}
		b = append(b, s[from:i]...)
		from = i + 1
		switch c {
		case '"', '\\':
			b = append(b, '\\', c)
		case '\n':
			b = append(b, `\n`...)
		case '\r':
			b = append(b, `\r`...)
		case '\t':
			b = append(b, `\t`...)
		case '\b':
			b = append(b, `\b`...)
		case '\f':
			b = append(b, `\f`...)
		default:
			b = append(b, '\\', 'u', '0', '0', hex[c>>4], hex[c&15])
		}
	}
	return append(append(b, s[from:]...), '"')
}

func appendFloat(b []byte, x float64, size int) []byte {
	if !rt.IsFinite(x) {
		return append(b, "null"...)
	}
	return append(b, rt.JSONFloat(x, size)...)
}
