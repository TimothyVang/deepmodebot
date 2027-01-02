package jsonx

import (
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"sync"
)

// enum is a type whose values are written as their names.
type enum interface{ EnumNames() []string }

// object is a map that keeps its order.
type object interface {
	Entries() (keys []string, values reflect.Value)
}

// objectReader is the map that decoding fills. read stores one value in the place it is given.
type objectReader interface {
	ReadEntry(key string, read func(reflect.Value) error) error
}

type field struct {
	name     string
	index    int
	required bool
	// omit leaves the field out when it is nil or empty. A pointer to an empty value is written.
	omit bool
}

func (f field) skips(v reflect.Value) bool {
	if !f.omit {
		return false
	}
	if m, ok := v.Interface().(object); ok {
		keys, _ := m.Entries()
		return len(keys) == 0
	}
	switch v.Kind() {
	case reflect.Pointer:
		return v.IsNil()
	case reflect.String, reflect.Slice:
		return v.Len() == 0
	}
	return false
}

type structInfo struct {
	fields []field
	byName map[string]int
	// tuple is set for a struct without field names, which is written as a list.
	tuple bool
}

var (
	structs    sync.Map
	valueType  = reflect.TypeFor[Value]()
	enumType   = reflect.TypeFor[enum]()
	objectType = reflect.TypeFor[object]()
)

func infoOf(t reflect.Type) *structInfo {
	if info, ok := structs.Load(t); ok {
		return info.(*structInfo)
	}
	info := &structInfo{byName: map[string]int{}, tuple: true}
	for i := range t.NumField() {
		tag, ok := t.Field(i).Tag.Lookup("json")
		info.tuple = info.tuple && !ok
		name, rest, _ := strings.Cut(tag, ",")
		info.byName[name] = len(info.fields)
		info.fields = append(info.fields, field{name: name, index: i, required: rest == "required", omit: rest == "omitempty"})
	}
	actual, _ := structs.LoadOrStore(t, info)
	return actual.(*structInfo)
}

// Encode writes v without spaces. A struct needs json tags on its fields.
func Encode(v any) string {
	if v, ok := v.(Value); ok {
		return v.Encode()
	}
	return string(appendAny(nil, reflect.ValueOf(v)))
}

func appendAny(b []byte, v reflect.Value) []byte {
	t := v.Type()
	switch {
	case t == valueType:
		return v.Interface().(Value).append(b)
	case t.Implements(enumType):
		return appendString(b, v.Interface().(enum).EnumNames()[v.Int()])
	case t.Implements(objectType):
		keys, values := v.Interface().(object).Entries()
		b = append(b, '{')
		for i, key := range keys {
			if i > 0 {
				b = append(b, ',')
			}
			b = append(appendString(b, key), ':')
			b = appendAny(b, values.Index(i))
		}
		return append(b, '}')
	}
	switch t.Kind() {
	case reflect.Bool:
		return strconv.AppendBool(b, v.Bool())
	case reflect.String:
		return appendString(b, v.String())
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return strconv.AppendInt(b, v.Int(), 10)
	case reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return strconv.AppendUint(b, v.Uint(), 10)
	case reflect.Float32, reflect.Float64:
		return appendFloat(b, v.Float(), t.Bits())
	case reflect.Pointer:
		if v.IsNil() {
			return append(b, "null"...)
		}
		return appendAny(b, v.Elem())
	case reflect.Slice, reflect.Array:
		b = append(b, '[')
		for i := range v.Len() {
			if i > 0 {
				b = append(b, ',')
			}
			b = appendAny(b, v.Index(i))
		}
		return append(b, ']')
	case reflect.Struct:
		return appendStruct(b, v, infoOf(t))
	}
	panic(fmt.Sprintf("jsonx: cannot write a %s", t))
}

func appendStruct(b []byte, v reflect.Value, info *structInfo) []byte {
	brackets := "{}"
	if info.tuple {
		brackets = "[]"
	}
	b = append(b, brackets[0])
	start := len(b)
	for _, f := range info.fields {
		value := v.Field(f.index)
		if f.skips(value) {
			continue
		}
		if len(b) > start {
			b = append(b, ',')
		}
		if !info.tuple {
			b = append(appendString(b, f.name), ':')
		}
		b = appendAny(b, value)
	}
	return append(b, brackets[1])
}

// Decode reads one T. Unknown fields are ignored. A field without a default must be present, no
// field may come twice, and only an optional one may be null.
func Decode[T any](src string) (T, error) {
	var out, none T
	r := reader{src: src}
	err := r.read(reflect.ValueOf(&out).Elem(), 0)
	if err == nil {
		err = r.finish()
	}
	if err != nil {
		return none, err
	}
	return out, nil
}

func (r *reader) read(v reflect.Value, depth int) error {
	r.space()
	start := r.at
	t := v.Type()
	if t == valueType {
		item, err := r.value(depth)
		v.Set(reflect.ValueOf(item))
		return err
	}
	if t.Implements(enumType) {
		if r.peek() != '"' {
			return r.bad(start, t.Name())
		}
		name, err := r.text(t.Name())
		if err != nil {
			return err
		}
		for i, known := range reflect.Zero(t).Interface().(enum).EnumNames() {
			if known == name {
				v.SetInt(int64(i))
				return nil
			}
		}
		return r.bad(start, t.Name())
	}
	if m, ok := v.Addr().Interface().(objectReader); ok {
		if r.peek() != '{' {
			return r.bad(start, "`{`")
		}
		return r.object(depth, func(key string, _ int) error {
			return m.ReadEntry(key, func(v reflect.Value) error { return r.read(v, depth+1) })
		})
	}
	switch t.Kind() {
	case reflect.Pointer:
		if r.lex(start) == NullToken {
			r.at += len("null")
			v.SetZero()
			return nil
		}
		v.Set(reflect.New(t.Elem()))
		return r.read(v.Elem(), depth)
	case reflect.Bool:
		found := r.lex(start)
		if found != True && found != False {
			return r.bad(start, "bool")
		}
		item, err := r.value(depth)
		v.SetBool(item.yes)
		return err
	case reflect.String:
		if r.peek() != '"' {
			return r.bad(start, "str")
		}
		s, err := r.text("str")
		v.SetString(s)
		return err
	case reflect.Slice:
		if r.peek() != '[' {
			return r.bad(start, "`[`")
		}
		v.Set(reflect.MakeSlice(t, 0, 0))
		return r.list(depth, func() error {
			v.Grow(1)
			v.SetLen(v.Len() + 1)
			return r.read(v.Index(v.Len()-1), depth+1)
		})
	case reflect.Array:
		return r.fixed(t.String(), t.Len(), depth, v.Index)
	case reflect.Struct:
		info := infoOf(t)
		if info.tuple {
			return r.fixed("a list of "+strconv.Itoa(len(info.fields)), len(info.fields), depth, v.Field)
		}
		return r.fields(v, info, depth)
	}
	return r.number(v)
}

func (r *reader) number(v reflect.Value) error {
	start := r.at
	expected := v.Kind().String()
	if r.lex(start) != NumberToken {
		return r.bad(start, expected)
	}
	end, _ := scanNumber(r.src, start)
	text := r.src[start:end]
	var err error
	switch {
	case v.CanFloat():
		var x float64
		x, err = strconv.ParseFloat(text, v.Type().Bits())
		v.SetFloat(x)
	case v.CanUint():
		var n uint64
		n, err = strconv.ParseUint(text, 10, v.Type().Bits())
		v.SetUint(n)
	case v.CanInt():
		var n int64
		n, err = strconv.ParseInt(text, 10, v.Type().Bits())
		v.SetInt(n)
		// A plain int counts things, so it cannot be negative.
		if v.Kind() == reflect.Int && text[0] == '-' {
			err = strconv.ErrRange
		}
	default:
		panic(fmt.Sprintf("jsonx: cannot read a %s", v.Type()))
	}
	if err != nil {
		return r.bad(start, expected)
	}
	r.at = end
	return nil
}

// fixed reads a list of exactly n elements.
func (r *reader) fixed(expected string, n, depth int, place func(int) reflect.Value) error {
	start, i := r.at, 0
	if r.peek() != '[' {
		return r.bad(start, expected)
	}
	err := r.list(depth, func() error {
		if i == n {
			return r.bad(r.at, "`]`")
		}
		i++
		return r.read(place(i-1), depth+1)
	})
	if err == nil && i < n {
		return Bad{At: r.at - 1, Expected: expected, Found: Missing}
	}
	return err
}

func (r *reader) fields(v reflect.Value, info *structInfo, depth int) error {
	if r.peek() != '{' {
		return r.bad(r.at, "`{`")
	}
	v.SetZero()
	if d, ok := v.Addr().Interface().(interface{ SetDefaults() }); ok {
		d.SetDefaults()
	}
	seen := make([]bool, len(info.fields))
	err := r.object(depth, func(key string, at int) error {
		i, known := info.byName[key]
		if !known {
			_, err := r.value(depth + 1)
			return err
		}
		if seen[i] {
			return Bad{At: at, Field: &key, Expected: "each field once", Found: StringToken}
		}
		seen[i] = true
		err := r.read(v.Field(info.fields[i].index), depth+1)
		if bad, ok := err.(Bad); ok && bad.Field == nil {
			bad.Field = &key
			return bad
		}
		return err
	})
	if err != nil {
		return err
	}
	for i, f := range info.fields {
		if f.required && !seen[i] {
			return Bad{At: r.at - 1, Field: &f.name, Expected: v.Field(f.index).Type().String(), Found: Missing}
		}
	}
	return nil
}
