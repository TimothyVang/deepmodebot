package rt

import (
	"iter"
	"strings"
	"unicode"
	"unicode/utf8"
)

// asciiSpace leaves out the vertical tab, as Blood does.
const asciiSpace = " \t\n\f\r"

// Decoded is one character of a string and its length in bytes.
type Decoded struct {
	C   uint32
	Len int
}

// Trim removes ASCII whitespace from both ends.
func Trim(s string) string { return strings.Trim(s, asciiSpace) }

// TrimStart removes leading ASCII whitespace.
func TrimStart(s string) string { return strings.TrimLeft(s, asciiSpace) }

// TrimEnd removes trailing ASCII whitespace.
func TrimEnd(s string) string { return strings.TrimRight(s, asciiSpace) }

// Lines splits at each newline, drops one carriage return before a line's end and gives no empty
// line after a final newline.
func Lines(s string) []string {
	if s == "" {
		return nil
	}
	parts := strings.Split(strings.TrimSuffix(s, "\n"), "\n")
	for i, p := range parts {
		parts[i] = strings.TrimSuffix(p, "\r")
	}
	return parts
}

// Split gives the parts of s between each sep. An empty sep gives s alone.
func Split(s, sep string) []string {
	if sep == "" {
		return []string{s}
	}
	return strings.Split(s, sep)
}

// SplitN cuts s into at most n parts, the last holding the rest. An empty sep gives s alone.
func SplitN(s, sep string, n int) []string {
	switch {
	case n <= 0:
		return nil
	case sep == "":
		return []string{s}
	}
	return strings.SplitN(s, sep, n)
}

// Fields gives the words of s between runs of ASCII whitespace.
func Fields(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool { return strings.ContainsRune(asciiSpace, r) })
}

// Replace replaces every from with to. An empty from changes nothing.
func Replace(s, from, to string) string {
	if from == "" {
		return s
	}
	return strings.ReplaceAll(s, from, to)
}

// Find gives the byte offset of the first needle.
func Find(s, needle string) (int, bool) {
	i := strings.Index(s, needle)
	return max(i, 0), i >= 0
}

// FindFrom gives the byte offset of the first needle at or after from.
func FindFrom(s, needle string, from int) (int, bool) {
	if from > len(s) {
		return 0, false
	}
	i := strings.Index(s[from:], needle)
	if i < 0 {
		return 0, false
	}
	return from + i, true
}

// FindLast gives the byte offset of the last needle.
func FindLast(s, needle string) (int, bool) {
	i := strings.LastIndex(s, needle)
	return max(i, 0), i >= 0
}

// AsciiLower lowers A to Z and leaves every other character alone.
func AsciiLower(s string) string {
	for i := 0; i < len(s); i++ {
		if s[i] >= 'A' && s[i] <= 'Z' {
			b := []byte(s)
			for ; i < len(b); i++ {
				if b[i] >= 'A' && b[i] <= 'Z' {
					b[i] += 'a' - 'A'
				}
			}
			return string(b)
		}
	}
	return s
}

// AsciiUpper raises a to z and leaves every other character alone.
func AsciiUpper(s string) string {
	for i := 0; i < len(s); i++ {
		if s[i] >= 'a' && s[i] <= 'z' {
			b := []byte(s)
			for ; i < len(b); i++ {
				if b[i] >= 'a' && b[i] <= 'z' {
					b[i] -= 'a' - 'A'
				}
			}
			return string(b)
		}
	}
	return s
}

// Lower lowers each character on its own, so one character stays one character.
func Lower(s string) string { return strings.Map(unicode.ToLower, s) }

// LowerChar is the one-character lowercase of c.
func LowerChar(c uint32) uint32 { return uint32(unicode.ToLower(rune(c))) }

// UpperChar is the one-character uppercase of c.
func UpperChar(c uint32) uint32 { return uint32(unicode.ToUpper(rune(c))) }

// IsSpace reports whether c has the Unicode White_Space property.
func IsSpace(c uint32) bool { return unicode.IsSpace(rune(c)) }

// IsAlphanumeric reports whether c is alphabetic or a number in Unicode.
func IsAlphanumeric(c uint32) bool {
	r := rune(c)
	return unicode.IsLetter(r) || unicode.IsNumber(r) ||
		unicode.In(r, unicode.Other_Alphabetic, unicode.Other_Lowercase, unicode.Other_Uppercase)
}

// IsASCIIAlpha reports whether b is an ASCII letter.
func IsASCIIAlpha(b byte) bool { return b|0x20 >= 'a' && b|0x20 <= 'z' }

// IsASCIIDigit reports whether b is an ASCII digit.
func IsASCIIDigit(b byte) bool { return b >= '0' && b <= '9' }

// IsASCIIAlnum reports whether b is an ASCII letter or digit.
func IsASCIIAlnum(b byte) bool { return IsASCIIAlpha(b) || IsASCIIDigit(b) }

// IsASCIIHexDigit reports whether b is a hexadecimal digit.
func IsASCIIHexDigit(b byte) bool { return IsASCIIDigit(b) || b|0x20 >= 'a' && b|0x20 <= 'f' }

// CharBoundary reports whether a character starts at byte at, or s ends there.
func CharBoundary(s string, at int) bool {
	return at == 0 || at == len(s) || at > 0 && at < len(s) && utf8.RuneStart(s[at])
}

// FloorCharBoundary is the largest offset at or before at where a character starts.
func FloorCharBoundary(s string, at int) int {
	at = min(at, len(s))
	for at > 0 && !CharBoundary(s, at) {
		at--
	}
	return at
}

// DecodeChar reads the character at byte at, which must be inside s.
func DecodeChar(s string, at int) Decoded {
	_ = s[at]
	return DecodeCharBounded(s, at, len(s))
}

// DecodeCharBounded reads the character at byte at without looking at or past limit. Its length is
// 0 when at is not before limit.
func DecodeCharBounded(s string, at, limit int) Decoded {
	limit = min(limit, len(s))
	if at >= limit {
		return Decoded{C: utf8.RuneError}
	}
	r, n := utf8.DecodeRuneInString(s[at:limit])
	if r == utf8.RuneError && n == 1 {
		n = illFormed([]byte(s[at:min(at+utf8.UTFMax, limit)]))
	}
	return Decoded{C: uint32(r), Len: n}
}

// illFormed is the length of the ill-formed sequence at the start of b that one U+FFFD replaces:
// the longest start of a character, or one byte (Unicode 3.9, table 3-7).
func illFormed(b []byte) int {
	lo, hi, more := byte(0x80), byte(0xbf), 0
	switch c := b[0]; {
	case c >= 0xc2 && c <= 0xdf:
		more = 1
	case c >= 0xe0 && c <= 0xef:
		more = 2
		if c == 0xe0 {
			lo = 0xa0
		} else if c == 0xed {
			hi = 0x9f
		}
	case c >= 0xf0 && c <= 0xf4:
		more = 3
		if c == 0xf0 {
			lo = 0x90
		} else if c == 0xf4 {
			hi = 0x8f
		}
	}
	n := 1
	for n <= more && n < len(b) && b[n] >= lo && b[n] <= hi {
		lo, hi = 0x80, 0xbf
		n++
	}
	return n
}

// Lossy decodes UTF-8 and replaces each ill-formed sequence with U+FFFD.
func Lossy(b []byte) string {
	if utf8.Valid(b) {
		return string(b)
	}
	var out strings.Builder
	for len(b) > 0 {
		r, n := utf8.DecodeRune(b)
		if r == utf8.RuneError && n == 1 {
			n = illFormed(b)
			out.WriteRune(utf8.RuneError)
		} else {
			out.Write(b[:n])
		}
		b = b[n:]
	}
	return out.String()
}

// Text decodes UTF-8 and fails at the first ill-formed byte.
func Text(b []byte) (string, error) {
	if utf8.Valid(b) {
		return string(b), nil
	}
	at := 0
	for {
		n, err := UTF8Step(b, at)
		if err != nil {
			return "", err
		}
		at += n
	}
}

// UTF8Step is the length of the character at byte i.
func UTF8Step(b []byte, i int) (int, error) {
	r, n := utf8.DecodeRune(b[i:])
	if r == utf8.RuneError && n <= 1 {
		return 0, Malformed{At: i}
	}
	return n, nil
}

// AppendChar appends one character to b.
func AppendChar(b []byte, c uint32) []byte { return utf8.AppendRune(b, rune(c)) }

// Chars walks the characters of s.
func Chars(s string) iter.Seq[uint32] {
	return func(yield func(uint32) bool) {
		for _, c := range s {
			if !yield(uint32(c)) {
				return
			}
		}
	}
}
