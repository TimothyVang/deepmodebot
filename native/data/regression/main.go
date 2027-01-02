// Command main checks a fresh artifact against the rules in oracle.json of the current folder.
//
// It uses only the standard library and needs no go.mod: go run main.go <fresh-artifact.json>
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

const maxBytes = 1 << 20

type member struct {
	key   string
	value any
}

// object keeps every member in the order written, so a repeated key is not lost.
type object []member

// get returns the last member called key, as most JSON readers do.
func (o object) get(key string) (any, bool) {
	for _, m := range slices.Backward(o) {
		if m.key == key {
			return m.value, true
		}
	}
	return nil, false
}

func load(path string) (any, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > maxBytes {
		return nil, errors.New("not a small regular file")
	}
	text, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if len(text) > maxBytes || !utf8.Valid(text) || !json.Valid(text) {
		return nil, errors.New("not valid JSON")
	}
	d := json.NewDecoder(bytes.NewReader(text))
	d.UseNumber()
	value, err := read(d)
	if err != nil {
		return nil, err
	}
	if _, err := d.Token(); err != io.EOF {
		return nil, errors.New("text after the JSON value")
	}
	return value, nil
}

// read takes the next value: nil, bool, string, json.Number, []any or object.
func read(d *json.Decoder) (any, error) {
	token, err := d.Token()
	if err != nil {
		return nil, err
	}
	switch token {
	case json.Delim('['):
		list := []any{}
		for d.More() {
			item, err := read(d)
			if err != nil {
				return nil, err
			}
			list = append(list, item)
		}
		_, err := d.Token()
		return list, err
	case json.Delim('{'):
		members := object{}
		for d.More() {
			key, err := d.Token()
			if err != nil {
				return nil, err
			}
			value, err := read(d)
			if err != nil {
				return nil, err
			}
			members = append(members, member{key.(string), value})
		}
		_, err := d.Token()
		return members, err
	}
	return token, nil
}

func at(value any, pointer string) (any, bool) {
	if pointer == "" {
		return value, true
	}
	for _, part := range strings.Split(pointer, "/")[1:] {
		name := strings.ReplaceAll(strings.ReplaceAll(part, "~1", "/"), "~0", "~")
		switch v := value.(type) {
		case []any:
			if name == "" || len(name) > 1 && name[0] == '0' || strings.Trim(name, "0123456789") != "" {
				return nil, false
			}
			index, err := strconv.Atoi(name)
			if err != nil || index >= len(v) {
				return nil, false
			}
			value = v[index]
		case object:
			next, ok := v.get(name)
			if !ok {
				return nil, false
			}
			value = next
		default:
			return nil, false
		}
	}
	return value, true
}

func isInteger(n json.Number) bool {
	_, signed := strconv.ParseInt(string(n), 10, 64)
	_, unsigned := strconv.ParseUint(string(n), 10, 64)
	return signed == nil || unsigned == nil
}

func equal(a, b any) bool {
	switch a := a.(type) {
	case object:
		b, ok := b.(object)
		if !ok || len(a) != len(b) {
			return false
		}
		for _, m := range a {
			if other, ok := b.get(m.key); !ok || !equal(m.value, other) {
				return false
			}
		}
		return true
	case []any:
		b, ok := b.([]any)
		if !ok || len(a) != len(b) {
			return false
		}
		for i := range a {
			if !equal(a[i], b[i]) {
				return false
			}
		}
		return true
	case json.Number:
		b, ok := b.(json.Number)
		return ok && equalNumber(a, b)
	}
	switch b.(type) {
	case object, []any:
		return false
	}
	return a == b
}

func equalNumber(a, b json.Number) bool {
	integer := isInteger(a)
	if integer != isInteger(b) {
		return false
	}
	if integer {
		return a == b
	}
	x, errX := a.Float64()
	y, errY := b.Float64()
	return errX == nil && errY == nil && math.Float64bits(x) == math.Float64bits(y)
}

func check(artifact, rule any) (bool, error) {
	invalid := errors.New("invalid rule")
	fields, ok := rule.(object)
	if !ok {
		return false, invalid
	}
	value, _ := fields.get("pointer")
	pointer, ok := value.(string)
	if !ok || pointer != "" && pointer[0] != '/' {
		return false, invalid
	}
	op, _ := fields.get("op")
	actual, found := at(artifact, pointer)
	switch op {
	case "absent":
		return !found, nil
	case "equals":
		expected, ok := fields.get("expected")
		if !ok {
			return false, invalid
		}
		return found && equal(actual, expected), nil
	}
	return false, invalid
}

func run(args []string) int {
	if len(args) != 1 {
		fmt.Fprintln(os.Stderr, "Usage: go run main.go <fresh-artifact.json>")
		return 2
	}
	artifact, err := load(args[0])
	if err != nil {
		fmt.Fprintln(os.Stderr, "Invalid or oversized artifact")
		return 2
	}
	oracle, err := load("oracle.json")
	rules, ok := oracle.([]any)
	if err != nil || !ok {
		fmt.Fprintln(os.Stderr, "Invalid oracle.json")
		return 2
	}
	if len(rules) == 0 || len(rules) > 64 {
		return 2
	}
	report := struct {
		Tests  int      `json:"tests"`
		Failed []string `json:"failed"`
		Errors []string `json:"errors"`
	}{len(rules), []string{}, []string{}}
	for i, rule := range rules {
		name := fmt.Sprintf("test_%03d", i)
		switch passed, err := check(artifact, rule); {
		case err != nil:
			report.Errors = append(report.Errors, name)
		case !passed:
			report.Failed = append(report.Failed, name)
		}
	}
	if err := json.NewEncoder(os.Stdout).Encode(report); err != nil {
		return 1
	}
	if len(report.Failed)+len(report.Errors) > 0 {
		return 1
	}
	return 0
}

func main() { os.Exit(run(os.Args[1:])) }
