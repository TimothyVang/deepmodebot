package rt

import (
	"encoding/hex"
	"errors"
	"hash"
	"strconv"
	"strings"
)

// Hash is a checksum being computed.
type Hash = hash.Hash

// ParseFloat reads a decimal number, "inf", "infinity" or "nan". A number too large for a float64
// becomes an infinity.
func ParseFloat(s string) (float64, error) {
	// strconv also takes hexadecimal floats and digit separators.
	if i := strings.IndexAny(s, "xXpP_"); i >= 0 {
		return 0, Malformed{At: i}
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil && !errors.Is(err, strconv.ErrRange) {
		return 0, Malformed{}
	}
	return f, nil
}

// AppendHex decodes s onto out and returns how many bytes that added. On failure out stays as it was.
func AppendHex(out *[]byte, s string) (int, error) {
	if len(s)%2 != 0 {
		return 0, Malformed{At: len(s)}
	}
	raw, err := hex.DecodeString(s)
	if err != nil {
		at := strings.IndexFunc(s, func(r rune) bool { return !strings.ContainsRune("0123456789abcdefABCDEF", r) })
		return 0, Malformed{At: at}
	}
	*out = append(*out, raw...)
	return len(raw), nil
}
