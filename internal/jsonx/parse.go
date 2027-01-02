package jsonx

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// Token is one piece of JSON text, as an error reports it.
type Token int

const (
	Open Token = iota
	Close
	OpenList
	CloseList
	Comma
	Colon
	StringToken
	NumberToken
	True
	False
	NullToken
	End
	Missing
	Other
)

var tokenNames = [...]string{"Open", "Close", "OpenList", "CloseList", "Comma", "Colon", "Str", "Number",
	"True", "False", "Null", "End", "Missing", "Other"}

func (t Token) String() string { return "Token." + tokenNames[t] }

// Bad says why reading stopped: at byte At it wanted Expected and found Found. Field is the
// innermost field being read, if any.
type Bad struct {
	At       int
	Field    *string
	Expected string
	Found    Token
}

func (b Bad) Error() string {
	field := ""
	if b.Field != nil {
		field = " in field " + *b.Field
	}
	return fmt.Sprintf("bad JSON at byte %d%s: expected %s, found %s", b.At, field, b.Expected, tokenNames[b.Found])
}

const (
	maxDepth  = 128
	wantValue = "a JSON value"
)

type reader struct {
	src string
	at  int
}

// Parse reads exactly one JSON value.
func Parse(src string) (Value, error) {
	r := reader{src: src}
	v, err := r.value(0)
	if err != nil {
		return Value{}, err
	}
	return v, r.finish()
}

func (r *reader) finish() error {
	r.space()
	if r.at < len(r.src) {
		return r.bad(r.at, "the end of the input")
	}
	return nil
}

func (r *reader) bad(at int, expected string) error {
	return Bad{At: at, Expected: expected, Found: r.lex(at)}
}

func (r *reader) space() {
	for r.at < len(r.src) && isSpace(r.src[r.at]) {
		r.at++
	}
}

func isSpace(c byte) bool { return c == ' ' || c == '\n' || c == '\r' || c == '\t' }

func (r *reader) peek() byte {
	if r.at < len(r.src) {
		return r.src[r.at]
	}
	return 0
}

// take skips spaces and then c, if c is next.
func (r *reader) take(c byte) bool {
	r.space()
	if r.at < len(r.src) && r.src[r.at] == c {
		r.at++
		return true
	}
	return false
}

func (r *reader) value(depth int) (Value, error) {
	r.space()
	start := r.at
	switch c := r.peek(); {
	case c == '"':
		s, err := r.text(wantValue)
		return String(s), err
	case c == '-' || c >= '0' && c <= '9':
		end, state := scanNumber(r.src, start)
		if state != complete || !r.scalarEnd(end) {
			return Value{}, r.bad(start, wantValue)
		}
		r.at = end
		return Number(r.src[start:end]), nil
	case c == '{':
		var keys []string
		var items []Value
		err := r.object(depth, func(key string, _ int) error {
			item, err := r.value(depth + 1)
			keys, items = append(keys, key), append(items, item)
			return err
		})
		return Object(keys, items), err
	case c == '[':
		var items []Value
		err := r.list(depth, func() error {
			item, err := r.value(depth + 1)
			items = append(items, item)
			return err
		})
		return List(items), err
	}
	switch r.lex(start) {
	case True:
		r.at += len("true")
		return Bool(true), nil
	case False:
		r.at += len("false")
		return Bool(false), nil
	case NullToken:
		r.at += len("null")
		return Null, nil
	}
	return Value{}, r.bad(start, wantValue)
}

// object reads the members of the object that starts here. each reads the value of one member.
func (r *reader) object(depth int, each func(key string, at int) error) error {
	if depth >= maxDepth {
		return Bad{At: r.at, Expected: tooDeep, Found: Open}
	}
	r.at++
	if r.take('}') {
		return nil
	}
	for {
		r.space()
		at := r.at
		if r.peek() != '"' {
			return r.bad(at, "str")
		}
		key, err := r.text("str")
		if err != nil {
			return err
		}
		if !r.take(':') {
			return r.bad(r.at, "`:`")
		}
		r.space()
		if err := each(key, at); err != nil {
			return err
		}
		if r.take('}') {
			return nil
		}
		if !r.take(',') {
			return r.bad(r.at, "`,` or `}`")
		}
	}
}

var tooDeep = "at most " + strconv.Itoa(maxDepth) + " levels of nesting"

// list reads the elements of the list that starts here. each reads one of them.
func (r *reader) list(depth int, each func() error) error {
	if depth >= maxDepth {
		return Bad{At: r.at, Expected: tooDeep, Found: OpenList}
	}
	r.at++
	if r.take(']') {
		return nil
	}
	for {
		r.space()
		if err := each(); err != nil {
			return err
		}
		if r.take(']') {
			return nil
		}
		if !r.take(',') {
			return r.bad(r.at, "`,` or `]`")
		}
	}
}

// text reads the string that starts here.
func (r *reader) text(expected string) (string, error) {
	end, state := scanString(r.src, r.at)
	if state != complete {
		return "", r.bad(r.at, expected)
	}
	raw := r.src[r.at+1 : end-1]
	r.at = end
	if strings.IndexByte(raw, '\\') < 0 {
		return raw, nil
	}
	return unescape(raw), nil
}

// lex names the token at a position. Text that ends inside a token is End.
func (r *reader) lex(at int) Token {
	if at >= len(r.src) {
		return End
	}
	scalar := func(t Token, end int, state scanState) Token {
		switch {
		case state == incomplete:
			return End
		case state == invalid || t != StringToken && !r.scalarEnd(end):
			return Other
		}
		return t
	}
	switch c := r.src[at]; c {
	case '{':
		return Open
	case '}':
		return Close
	case '[':
		return OpenList
	case ']':
		return CloseList
	case ',':
		return Comma
	case ':':
		return Colon
	case '"':
		end, state := scanString(r.src, at)
		return scalar(StringToken, end, state)
	case 't':
		return r.word(at, "true", True)
	case 'f':
		return r.word(at, "false", False)
	case 'n':
		return r.word(at, "null", NullToken)
	default:
		if c == '-' || c >= '0' && c <= '9' {
			end, state := scanNumber(r.src, at)
			return scalar(NumberToken, end, state)
		}
	}
	return Other
}

func (r *reader) word(at int, word string, t Token) Token {
	rest := r.src[at:]
	switch {
	case strings.HasPrefix(rest, word) && r.scalarEnd(at+len(word)):
		return t
	case len(rest) < len(word) && strings.HasPrefix(word, rest):
		return End
	}
	return Other
}

func (r *reader) scalarEnd(at int) bool {
	return at >= len(r.src) || isSpace(r.src[at]) || strings.IndexByte(",]}", r.src[at]) >= 0
}

type scanState int

const (
	complete scanState = iota
	incomplete
	invalid
)

// scanString finds the end of the string whose opening quote is at i.
func scanString(s string, i int) (int, scanState) {
	for i++; i < len(s); i++ {
		switch c := s[i]; {
		case c == '"':
			return i + 1, complete
		case c < 0x20:
			return i, invalid
		case c == '\\':
			i++
			if i == len(s) {
				return i, incomplete
			}
			if s[i] != 'u' {
				if strings.IndexByte(`"\/bfnrt`, s[i]) < 0 {
					return i, invalid
				}
				continue
			}
			for range 4 {
				i++
				if i == len(s) {
					return i, incomplete
				}
				if strings.IndexByte("0123456789abcdefABCDEF", s[i]) < 0 {
					return i, invalid
				}
			}
		}
	}
	return i, incomplete
}

// scanNumber finds the end of the number that starts at i.
func scanNumber(s string, i int) (int, scanState) {
	digits := func() scanState {
		if i == len(s) {
			return incomplete
		}
		from := i
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
		}
		if i == from {
			return invalid
		}
		return complete
	}
	if s[i] == '-' {
		i++
	}
	if i < len(s) && s[i] == '0' {
		i++
	} else if state := digits(); state != complete {
		return i, state
	}
	if i < len(s) && s[i] == '.' {
		i++
		if state := digits(); state != complete {
			return i, state
		}
	}
	if i < len(s) && s[i]|0x20 == 'e' {
		i++
		if i < len(s) && (s[i] == '+' || s[i] == '-') {
			i++
		}
		if state := digits(); state != complete {
			return i, state
		}
	}
	return i, complete
}

// unescape decodes the inside of a valid string. Half of a surrogate pair becomes U+FFFD.
func unescape(s string) string {
	b := make([]byte, 0, len(s))
	unit := func(at int) rune {
		n, _ := strconv.ParseUint(s[at+2:at+6], 16, 32)
		return rune(n)
	}
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' {
			b = append(b, s[i])
			continue
		}
		if k := strings.IndexByte("bfnrt", s[i+1]); k >= 0 {
			b = append(b, "\b\f\n\r\t"[k])
			i++
			continue
		}
		if s[i+1] != 'u' {
			b = append(b, s[i+1])
			i++
			continue
		}
		c := unit(i)
		i += 5
		if utf16.IsSurrogate(c) {
			pair := utf8.RuneError
			if strings.HasPrefix(s[i+1:], `\u`) {
				pair = utf16.DecodeRune(c, unit(i+1))
			}
			if pair != utf8.RuneError {
				i += 6
			}
			c = pair
		}
		b = utf8.AppendRune(b, c)
	}
	return string(b)
}
