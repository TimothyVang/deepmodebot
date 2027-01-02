package rt

import (
	"cmp"
	"reflect"
	"slices"
)

// Map keeps its entries in insertion order. The zero value is an empty map.
type Map[K comparable, V any] struct {
	keys   []K
	values []V
	index  map[K]int
}

// Len is the number of entries.
func (m Map[K, V]) Len() int { return len(m.keys) }

// Keys gives the keys in order. The caller must not change them.
func (m Map[K, V]) Keys() []K { return m.keys }

// Values gives the values in the order of the keys. The caller must not change them.
func (m Map[K, V]) Values() []V { return m.values }

// Has reports whether key has an entry.
func (m Map[K, V]) Has(key K) bool {
	_, ok := m.index[key]
	return ok
}

// Get gives the value of key.
func (m Map[K, V]) Get(key K) (value V, ok bool) {
	i, ok := m.index[key]
	if ok {
		value = m.values[i]
	}
	return value, ok
}

// GetClone gives a deep copy of the value of key.
func (m Map[K, V]) GetClone(key K) (value V, ok bool) {
	if value, ok = m.Get(key); ok {
		value = Clone(value)
	}
	return value, ok
}

// Lookup gives a pointer to a copy of the value of key, or nil.
func (m Map[K, V]) Lookup(key K) *V {
	value, ok := m.Get(key)
	if !ok {
		return nil
	}
	return &value
}

// Insert sets the value of key. An entry that exists keeps its place.
func (m *Map[K, V]) Insert(key K, value V) {
	if i, ok := m.index[key]; ok {
		m.values[i] = value
		return
	}
	if m.index == nil {
		m.index = map[K]int{}
	}
	m.index[key] = len(m.keys)
	m.keys = append(m.keys, key)
	m.values = append(m.values, value)
}

// Remove deletes the entry of key and gives its value. The last entry moves into its place.
func (m *Map[K, V]) Remove(key K) *V {
	i, ok := m.index[key]
	if !ok {
		return nil
	}
	value, last := m.values[i], len(m.keys)-1
	m.keys[i], m.values[i] = m.keys[last], m.values[last]
	m.index[m.keys[i]] = i
	delete(m.index, key)
	var noKey K
	var noValue V
	m.keys[last], m.values[last] = noKey, noValue
	m.keys, m.values = m.keys[:last], m.values[:last]
	return &value
}

// Entries gives the entries of a map with string keys, for writing JSON.
func (m Map[K, V]) Entries() (keys []string, values reflect.Value) {
	return any(m.keys).([]string), reflect.ValueOf(m.values)
}

// ReadEntry inserts the value that read stores, for reading JSON into a map with string keys.
func (m *Map[K, V]) ReadEntry(key string, read func(reflect.Value) error) error {
	var value V
	if err := read(reflect.ValueOf(&value).Elem()); err != nil {
		return err
	}
	m.Insert(any(key).(K), value)
	return nil
}

// CloneAny is a deep copy.
func (m Map[K, V]) CloneAny() any {
	var out Map[K, V]
	for i, key := range m.keys {
		out.Insert(key, Clone(m.values[i]))
	}
	return out
}

// EqualAny compares the entries, whatever their order.
func (m Map[K, V]) EqualAny(other any) bool {
	o := other.(Map[K, V])
	if len(m.keys) != len(o.keys) {
		return false
	}
	for i, key := range m.keys {
		if value, ok := o.Get(key); !ok || !Equal(m.values[i], value) {
			return false
		}
	}
	return true
}

// Set keeps its items in insertion order. The zero value is an empty set.
type Set[T comparable] struct{ m Map[T, struct{}] }

// Len is the number of items.
func (s Set[T]) Len() int { return s.m.Len() }

// Items gives the items in order. The caller must not change them.
func (s Set[T]) Items() []T { return s.m.keys }

// Has reports whether item is in the set.
func (s Set[T]) Has(item T) bool { return s.m.Has(item) }

// Insert adds item and reports whether it is new.
func (s *Set[T]) Insert(item T) bool {
	if s.m.Has(item) {
		return false
	}
	s.m.Insert(item, struct{}{})
	return true
}

// Remove deletes item and reports whether it was there. The last item moves into its place.
func (s *Set[T]) Remove(item T) bool { return s.m.Remove(item) != nil }

// CloneAny is a copy.
func (s Set[T]) CloneAny() any { return Set[T]{s.m.CloneAny().(Map[T, struct{}])} }

// EqualAny compares the items, whatever their order.
func (s Set[T]) EqualAny(other any) bool { return s.m.EqualAny(other.(Set[T]).m) }

// Tuple2 holds two values.
type Tuple2[A, B any] struct {
	A A
	B B
}

// Tuple3 holds three values.
type Tuple3[A, B, C any] struct {
	A A
	B B
	C C
}

// Tuple4 holds four values.
type Tuple4[A, B, C, D any] struct {
	A A
	B B
	C C
	D D
}

// Tuple6 holds six values.
type Tuple6[A, B, C, D, E, F any] struct {
	A A
	B B
	C C
	D D
	E E
	F F
}

// Compare orders numbers, strings, tuples and slices, field by field.
func Compare[T any](a, b T) int {
	return compare(reflect.ValueOf(&a).Elem(), reflect.ValueOf(&b).Elem())
}

func compare(a, b reflect.Value) int {
	switch {
	case a.CanInt():
		return cmp.Compare(a.Int(), b.Int())
	case a.CanUint():
		return cmp.Compare(a.Uint(), b.Uint())
	case a.CanFloat():
		return cmp.Compare(a.Float(), b.Float())
	}
	switch a.Kind() {
	case reflect.String:
		return cmp.Compare(a.String(), b.String())
	case reflect.Struct:
		for i := range a.NumField() {
			if c := compare(a.Field(i), b.Field(i)); c != 0 {
				return c
			}
		}
		return 0
	case reflect.Slice:
		for i := range min(a.Len(), b.Len()) {
			if c := compare(a.Index(i), b.Index(i)); c != 0 {
				return c
			}
		}
		return cmp.Compare(a.Len(), b.Len())
	}
	panic("rt.Compare: no order for " + a.Type().String())
}

// Sort orders items in place and keeps equal items in their order.
func Sort[T any](items []T) { slices.SortStableFunc(items, Compare[T]) }

// SortTry orders items in place. It stops changing the order after the first failure and returns it.
func SortTry[T any](items []T, order func(a, b T) (int, error)) error {
	var failed error
	slices.SortStableFunc(items, func(a, b T) int {
		if failed != nil {
			return 0
		}
		var c int
		c, failed = order(a, b)
		return c
	})
	return failed
}

// Filled is a slice of n deep copies of item.
func Filled[T any](n int, item T) []T {
	out := make([]T, n)
	for i := range out {
		out[i] = Clone(item)
	}
	return out
}

// At gives item i of items, or ok false when i is past the end.
func At[T any](items []T, i int) (item T, ok bool) {
	if i < 0 || i >= len(items) {
		return item, false
	}
	return items[i], true
}

// AtClone gives a deep copy of item i, or ok false when i is past the end.
func AtClone[T any](items []T, i int) (item T, ok bool) {
	if item, ok = At(items, i); ok {
		item = Clone(item)
	}
	return item, ok
}

// Pop takes the last item.
func Pop[T any](items *[]T) (item T, ok bool) {
	last := len(*items) - 1
	if last < 0 {
		return item, false
	}
	item = (*items)[last]
	*items = (*items)[:last]
	return item, true
}

// RemoveAt takes item i and keeps the order of the others.
func RemoveAt[T any](items *[]T, i int) (item T, ok bool) {
	if item, ok = At(*items, i); ok {
		*items = slices.Delete(*items, i, i+1)
	}
	return item, ok
}

// SwapRemove takes item i and moves the last item into its place.
func SwapRemove[T any](items *[]T, i int) (item T, ok bool) {
	if item, ok = At(*items, i); ok {
		last := len(*items) - 1
		(*items)[i] = (*items)[last]
		*items = (*items)[:last]
	}
	return item, ok
}

// InsertAt puts item at offset i, which may be the end.
func InsertAt[T any](items *[]T, i int, item T) bool {
	if i < 0 || i > len(*items) {
		return false
	}
	*items = slices.Insert(*items, i, item)
	return true
}

// Contains reports whether items holds item, comparing by value.
func Contains[T any](items []T, item T) bool {
	return slices.ContainsFunc(items, func(x T) bool { return Equal(x, item) })
}

// Take gives *p and leaves the zero value behind.
func Take[T any](p *T) T {
	var zero T
	out := *p
	*p = zero
	return out
}

type cloner interface{ CloneAny() any }

// Clone is a deep copy of x.
func Clone[T any](x T) T {
	clone(reflect.ValueOf(&x).Elem())
	return x
}

// clone replaces everything that v shares with its original by a copy.
func clone(v reflect.Value) {
	switch v.Kind() {
	case reflect.Slice:
		if v.IsNil() {
			return
		}
		out := reflect.MakeSlice(v.Type(), v.Len(), v.Len())
		reflect.Copy(out, v)
		if !plain(v.Type().Elem()) {
			for i := range out.Len() {
				clone(out.Index(i))
			}
		}
		v.Set(out)
	case reflect.Pointer:
		if v.IsNil() {
			return
		}
		out := reflect.New(v.Type().Elem())
		out.Elem().Set(v.Elem())
		clone(out.Elem())
		v.Set(out)
	case reflect.Interface:
		if v.IsNil() {
			return
		}
		out := reflect.New(v.Elem().Type()).Elem()
		out.Set(v.Elem())
		clone(out)
		v.Set(out)
	case reflect.Struct:
		if c, ok := v.Interface().(cloner); ok {
			v.Set(reflect.ValueOf(c.CloneAny()))
			return
		}
		for i := range v.NumField() {
			if f := v.Field(i); f.CanSet() {
				clone(f)
			}
		}
	case reflect.Array:
		if !plain(v.Type().Elem()) {
			for i := range v.Len() {
				clone(v.Index(i))
			}
		}
	}
}

func plain(t reflect.Type) bool { return t.Kind() <= reflect.Complex128 || t.Kind() == reflect.String }

type equaler interface{ EqualAny(other any) bool }

// Equal compares by value: pointers by what they point to, and a nil slice equals an empty one.
func Equal[T any](a, b T) bool { return equal(reflect.ValueOf(&a).Elem(), reflect.ValueOf(&b).Elem()) }

func equal(a, b reflect.Value) bool {
	switch a.Kind() {
	case reflect.Slice, reflect.Array:
		if a.Len() != b.Len() {
			return false
		}
		for i := range a.Len() {
			if !equal(a.Index(i), b.Index(i)) {
				return false
			}
		}
		return true
	case reflect.Pointer, reflect.Interface:
		if a.IsNil() || b.IsNil() {
			return a.IsNil() && b.IsNil()
		}
		return a.Elem().Type() == b.Elem().Type() && equal(a.Elem(), b.Elem())
	case reflect.Struct:
		if a.CanInterface() {
			if x, ok := a.Interface().(equaler); ok {
				return x.EqualAny(b.Interface())
			}
		}
		for i := range a.NumField() {
			if !equal(a.Field(i), b.Field(i)) {
				return false
			}
		}
		return true
	}
	return a.Equal(b)
}

// Tuple5 holds five values.
type Tuple5[A, B, C, D, E any] struct {
	A A
	B B
	C C
	D D
	E E
}

// Swap stores v in p and gives what was there.
func Swap[T any](p *T, v T) T {
	out := *p
	*p = v
	return out
}

// Pairs lists the entries of m as they are now, so m may change while the list is read.
func Pairs[K comparable, V any](m Map[K, V]) []Tuple2[K, V] {
	out := make([]Tuple2[K, V], len(m.keys))
	for i, k := range m.keys {
		out[i] = Tuple2[K, V]{A: k, B: m.values[i]}
	}
	return out
}
