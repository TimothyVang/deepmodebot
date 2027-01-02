package dmb

import (
	"encoding/hex"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func pythonJSONFloat(number float64) string {
	raw := rt.ShowFloat(number)
	var sign string
	if int(math.Float64bits(number))>>63 != 0 {
		sign = "-"
	} else {
		sign = ""
	}
	if number == 0.0 {
		return sign + "0.0"
	}
	e, ok := rt.Find(raw, "e")
	if !ok {
		e = len(raw)
	}
	var exponent int64
	if e < len(raw) {
		v, _ := rt.ParseInt(raw[e+1:len(raw)], int64(math.MaxInt64))
		exponent = v
	} else {
		exponent = 0
	}
	mantissa := raw[len(sign):e]
	digits := rt.Replace(mantissa, ".", "")
	start := 0
	end := len(digits)
	for start < end && digits[start] == 48 {
		start++
	}
	for end > start && digits[end-1] == 48 {
		end--
	}
	if start == end {
		return sign + "0.0"
	}
	v, ok2 := rt.Find(mantissa, ".")
	if !ok2 {
		v = len(mantissa)
	}
	power := exponent + int64(v) - int64(start) - 1
	if power < -4 || power >= 16 {
		head := sign + digits[start:start+1]
		if end > start+1 {
			head += ("." + digits[start+1:end])
		}
		return pythonExponent(power, head)
	}
	fixed := rewardMetricText(number)
	if strings.Contains(fixed, ".") {
		return fixed
	}
	return fixed + ".0"
}

func pythonExponent(power int64, head string) string {
	var suffix string
	if power < 0 {
		suffix = "e-"
	} else {
		suffix = "e+"
	}
	var magnitude int64
	if power < 0 {
		magnitude = -power
	} else {
		magnitude = power
	}
	if magnitude < 10 {
		suffix += "0"
	}
	return head + suffix + strconv.FormatInt(magnitude, 10)
}

func impactCanonical(value jsonx.Value, spaced, ascii bool) string {
	var parts []string
	var comma string
	if spaced {
		comma = ", "
	} else {
		comma = ","
	}
	if value.IsObject() {
		fields := decisionFields(value)
		keys := slices.Clone(fields.Keys())
		rt.Sort(keys)
		var colon string
		if spaced {
			colon = ": "
		} else {
			colon = ":"
		}
		for _, key := range keys {
			var quoted string
			if spaced || ascii {
				quoted = rt.Replace(cqJSONAscii(key), "\x7f", "\\u007f")
			} else {
				quoted = jsonx.Encode(key)
			}
			item, _ := fields.Get(key)
			parts = append(parts, quoted+colon+impactCanonical(item, spaced, ascii))
		}
		return "{" + strings.Join(parts, comma) + "}"
	}
	if value.IsList() {
		items := value.Items()
		for i := range len(items) {
			parts = append(parts, impactCanonical(items[i], spaced, ascii))
		}
		return "[" + strings.Join(parts, comma) + "]"
	}
	if value.IsNumber() && !evalInteger(value) {
		if found := value.AsFloat(); found != nil {
			return pythonJSONFloat(*found)
		}
	}
	if (spaced || ascii) && value.IsString() {
		s := value.Text()
		return rt.Replace(cqJSONAscii(s), "\x7f", "\\u007f")
	}
	return value.Encode()
}

func reviewScoreDigest(value jsonx.Value) string {
	return hex.EncodeToString(rt.SHA256([]byte(impactCanonical(value, false, false))))
}

func impactSummaryArray(value jsonx.Value, message string) ([]jsonx.Value, error) {
	if !value.IsList() {
		return nil, UsageError{Message: message}
	}
	items := value.Items()
	var out []jsonx.Value
	for i := range len(items) {
		out = append(out, items[i])
	}
	return out, nil
}
