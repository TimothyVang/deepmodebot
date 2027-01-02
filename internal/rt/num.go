package rt

import (
	"bytes"
	"cmp"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"math"
	"math/bits"
	"strconv"
	"strings"
)

// NotFound means that a lookup had no result.
type NotFound struct{}

func (NotFound) Error() string { return "not found" }

// Malformed means that text or bytes do not fit the expected form from byte At on.
type Malformed struct{ At int }

func (m Malformed) Error() string { return "malformed at " + strconv.Itoa(m.At) }

// Overflow means that a number does not fit its type.
type Overflow struct{}

func (Overflow) Error() string { return "overflow" }

// Integer is any integer type.
type Integer interface {
	~int | ~int8 | ~int16 | ~int32 | ~int64 | ~uint | ~uint8 | ~uint16 | ~uint32 | ~uint64
}

func parseInt(s string, signed bool, limit uint64) (negative bool, n uint64, err error) {
	i := 0
	if s != "" && (s[0] == '+' || signed && s[0] == '-') {
		negative = s[0] == '-'
		i = 1
	}
	if i == len(s) {
		return false, 0, Malformed{At: i}
	}
	if negative {
		limit++
	}
	over := false
	for ; i < len(s); i++ {
		d := uint64(s[i]) - '0'
		if d > 9 {
			return false, 0, Malformed{At: i}
		}
		if over || n > (limit-d)/10 {
			over = true
			continue
		}
		n = n*10 + d
	}
	if over {
		return false, 0, Overflow{}
	}
	return negative, n, nil
}

// ParseUint reads a decimal number with an optional plus sign. max is the largest value allowed.
func ParseUint[T Integer](s string, max T) (T, error) {
	_, n, err := parseInt(s, false, uint64(max))
	return T(n), err
}

// ParseCount reads a whole number of up to 64 bits that is not negative. One above math.MaxInt becomes
// math.MaxInt, so that the overflow checks of callers still see it.
func ParseCount(s string) (int, error) {
	n, err := ParseUint(s, uint64(math.MaxUint64))
	return int(min(n, math.MaxInt)), err
}

// ParseInt reads a decimal number with an optional sign. max is the largest value allowed.
func ParseInt[T Integer](s string, max T) (T, error) {
	negative, n, err := parseInt(s, true, uint64(max))
	if negative {
		return T(-int64(n)), err
	}
	return T(n), err
}

// ShowFloat writes x in the shortest form that reads back the same. It always shows a decimal
// point or an exponent, so that it cannot be taken for a whole number.
func ShowFloat(x float64) string { return showFloat(x, 64, "") }

// ShowFloat32 is ShowFloat for a 32-bit number.
func ShowFloat32(x float32) string { return showFloat(float64(x), 32, "") }

// JSONFloat is ShowFloat with the plus sign that JSON output gives a positive exponent.
func JSONFloat(x float64, size int) string { return showFloat(x, size, "+") }

func showFloat(x float64, size int, plus string) string {
	switch {
	case math.IsNaN(x):
		return "NaN"
	case math.IsInf(x, 1):
		return "inf"
	case math.IsInf(x, -1):
		return "-inf"
	}
	mantissa, power, _ := strings.Cut(strconv.FormatFloat(x, 'e', -1, size), "e")
	exp, _ := strconv.Atoi(power)
	if x != 0 && (exp >= 16 || exp < -5) {
		if exp < 0 {
			plus = ""
		}
		return mantissa + "e" + plus + strconv.Itoa(exp)
	}
	s := strconv.FormatFloat(x, 'f', -1, size)
	if !strings.Contains(s, ".") {
		s += ".0"
	}
	return s
}

// Fixed writes x with exactly decimals digits after the point, at most 18, rounding ties to even.
func Fixed(x float64, decimals int) string {
	switch {
	case math.IsNaN(x):
		return "NaN"
	case math.IsInf(x, 1):
		return "inf"
	case math.IsInf(x, -1):
		return "-inf"
	}
	return strconv.FormatFloat(x, 'f', min(decimals, 18), 64)
}

// IsFinite reports whether x is neither infinite nor NaN.
func IsFinite(x float64) bool { return !math.IsNaN(x) && !math.IsInf(x, 0) }

// Clamp limits x to the range from lo to hi.
func Clamp[T cmp.Ordered](x, lo, hi T) T { return min(max(x, lo), hi) }

// FloatInt is x as a whole number, kept inside 0 and the largest int. NaN gives 0.
func FloatInt(x float64) int {
	switch {
	case !(x > 0):
		return 0
	case x >= math.MaxInt64:
		return math.MaxInt64
	}
	return int(x)
}

// FloatInt64 is x as a whole number, kept inside the limits of an int64. NaN gives 0.
func FloatInt64(x float64) int64 {
	switch {
	case math.IsNaN(x):
		return 0
	case x >= math.MaxInt64:
		return math.MaxInt64
	case x <= math.MinInt64:
		return math.MinInt64
	}
	return int64(x)
}

// Wide is a product of two 64-bit numbers.
type Wide struct{ Lo, Hi int }

// MulWide multiplies a and b without losing the upper half.
func MulWide(a, b int) Wide {
	hi, lo := bits.Mul64(uint64(a), uint64(b))
	return Wide{Lo: int(lo), Hi: int(hi)}
}

// FindByte is the offset of b in data[from:to], or to when there is none.
func FindByte(data []byte, from, to int, b byte) int {
	for i := from; i < to; i++ {
		if data[i] == b {
			return i
		}
	}
	return to
}

// FindBytes is the offset of needle in data[from:to], or to when there is none.
func FindBytes(data []byte, from, to int, needle []byte) int {
	i := bytes.Index(data[from:to], needle)
	if i < 0 {
		return to
	}
	return from + i
}

// FindAny2 is the offset of the first byte that is a or b.
func FindAny2(data []byte, a, b byte) *int {
	for i, c := range data {
		if c == a || c == b {
			return &i
		}
	}
	return nil
}

// PutUint24 appends the lower three bytes of x, lowest first.
func PutUint24(b []byte, x uint32) []byte { return append(b, byte(x), byte(x>>8), byte(x>>16)) }

// PutUint32At overwrites four bytes of b at offset at.
func PutUint32At(b []byte, at int, x uint32) { binary.LittleEndian.PutUint32(b[at:], x) }

// HexNibble is the value of one hexadecimal digit.
func HexNibble(c byte) *byte {
	switch {
	case c >= '0' && c <= '9':
		c -= '0'
	case c|0x20 >= 'a' && c|0x20 <= 'f':
		c = c | 0x20 - 'a' + 10
	default:
		return nil
	}
	return &c
}

// HexDecode reads hexadecimal digits of either case.
func HexDecode(s string) ([]byte, error) {
	if len(s)%2 != 0 {
		return nil, Malformed{At: len(s)}
	}
	for i := 0; i < len(s); i++ {
		if !IsASCIIHexDigit(s[i]) {
			return nil, Malformed{At: i}
		}
	}
	return hex.DecodeString(s)
}

// Base64 names an alphabet and whether it pads.
type Base64 int

const (
	Base64Standard Base64 = iota
	Base64StandardNoPad
	Base64Url
	Base64UrlNoPad
)

func (k Base64) coding() *base64.Encoding {
	return [...]*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding}[k].Strict()
}

// Base64Encode writes data in the alphabet k.
func Base64Encode(data []byte, k Base64) string { return k.coding().EncodeToString(data) }

// Base64Decode reads text in the alphabet k and accepts no line breaks.
func Base64Decode(text []byte, k Base64) ([]byte, error) {
	if i := strings.IndexAny(string(text), "\r\n"); i >= 0 {
		return nil, Malformed{At: i}
	}
	out := make([]byte, k.coding().DecodedLen(len(text)))
	n, err := k.coding().Decode(out, text)
	if err != nil {
		at, _ := err.(base64.CorruptInputError)
		return nil, Malformed{At: int(at)}
	}
	return out[:n], nil
}
