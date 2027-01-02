package rt

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
)

// Flow tells the code after a block with its own cleanup how that block ended.
type Flow int

const (
	// Go carries on after the block.
	Go Flow = iota
	// Out returns from the function around the block.
	Out
	// Stop breaks the loop around the block.
	Stop
	// Skip continues the loop around the block.
	Skip
)

// Result holds a value, or the error that took its place.
type Result[T any, E any] struct {
	Value T
	Err   E
}

// Option is the value, or nil after a failure.
func (r Result[T, E]) Option() *T {
	if any(r.Err) != nil {
		return nil
	}
	return &r.Value
}

// Try keeps the outcome of a call that can fail.
func Try[T any](value T, err error) Result[T, error] { return Result[T, error]{value, err} }

// Try2 keeps the outcome of a call with two results.
func Try2[A, B any](a A, b B, err error) Result[Tuple2[A, B], error] {
	return Result[Tuple2[A, B], error]{Tuple2[A, B]{a, b}, err}
}

// Try3 keeps the outcome of a call with three results.
func Try3[A, B, C any](a A, b B, c C, err error) Result[Tuple3[A, B, C], error] {
	return Result[Tuple3[A, B, C], error]{Tuple3[A, B, C]{a, b, c}, err}
}

// Try4 keeps the outcome of a call with four results.
func Try4[A, B, C, D any](a A, b B, c C, d D, err error) Result[Tuple4[A, B, C, D], error] {
	return Result[Tuple4[A, B, C, D], error]{Tuple4[A, B, C, D]{a, b, c, d}, err}
}

// TryUnit keeps the outcome of a call that only reports failure.
func TryUnit(err error) Result[struct{}, error] { return Result[struct{}, error]{Err: err} }

// TryOK keeps the outcome of a lookup, with err standing in for a miss.
func TryOK[T any](value T, ok bool, err error) Result[T, error] {
	if ok {
		err = nil
	}
	return Result[T, error]{value, err}
}

// Or returns what p points to, or fallback when it is nil.
func Or[T any](p *T, fallback T) T {
	if p == nil {
		return fallback
	}
	return *p
}

// OK turns a lookup into an optional value.
func OK[T any](value T, ok bool) *T {
	if !ok {
		return nil
	}
	return &value
}

// Is reports whether x holds a T.
func Is[T any](x any) bool {
	_, ok := x.(T)
	return ok
}

// As finds a T in the chain of err.
func As[T error](err error) bool {
	_, ok := errors.AsType[T](err)
	return ok
}

// Show writes x for a reader.
func Show(x any) string {
	switch x := x.(type) {
	case string:
		return x
	case float64:
		return ShowFloat(x)
	case float32:
		return ShowFloat32(x)
	case fmt.Stringer:
		return x.String()
	}
	return fmt.Sprint(x)
}

// Failure describes an error value by its type name and its fields.
func Failure(name string, e any) string {
	v := reflect.ValueOf(e)
	if v.Kind() != reflect.Struct || v.NumField() == 0 {
		return name
	}
	var fields []string
	for i := range v.NumField() {
		if f := v.Type().Field(i); f.IsExported() {
			fields = append(fields, strings.ToLower(f.Name)+": "+Show(v.Field(i).Interface()))
		}
	}
	return name + " { " + strings.Join(fields, ", ") + " }"
}
