package dmb

import (
	"math"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

// Compare decimal reservations without rounding a product through binary floating point.
// Inputs are canonical, finite and nonnegative. Keep fractional zeros for the receipt.
func scheduleDecimal(raw string, factor int) (string, string) {
	parts := rt.SplitN(raw, "e", 2)
	var exp int64
	if len(parts) == 2 {
		v, _ := rt.ParseInt(rt.Replace(parts[1], "+", ""), int64(math.MaxInt64))
		exp = v
	} else {
		exp = 0
	}
	digits := rt.Replace(parts[0], ".", "")
	v2 := int64(len(digits))
	v, ok := rt.Find(parts[0], ".")
	if !ok {
		v = len(parts[0])
	}
	scale := v2 - int64(v) - exp
	carry := 0
	product := ""
	for i := range len(digits) {
		n := int(digits[len(digits)-i-1]-48)*factor + carry
		product = strconv.Itoa(n%10) + product
		carry = n / 10
	}
	if carry > 0 {
		product = strconv.Itoa(carry) + product
	}
	if scale < 0 {
		product += strings.Repeat("0", int(-scale))
	}
	if scale >= int64(len(product)) {
		product = strings.Repeat("0", int(scale)+1-len(product)) + product
	}
	var point int
	if scale <= 0 {
		point = len(product)
	} else {
		point = len(product) - int(scale)
	}
	start := 0
	for start+1 < point && product[start] == 48 {
		start++
	}
	return product[start:point], product[point:]
}

func scheduleCost(price jsonx.Value, attemptsValue int, budget float64) (string, error) {
	capValue := rt.Or(price.AsFloat(), 0.0)
	if !rt.IsFinite(capValue) || capValue <= 0.0 {
		return "", UsageError{Message: "positive finite per-attempt accounting cap required"}
	}
	units, fraction := scheduleDecimal(impactCanonical(price, false, false), attemptsValue)
	var v string
	if budget == 0.0 {
		v = "0"
	} else {
		v = pythonJSONFloat(budget)
	}
	limit, rest := scheduleDecimal(v, 1)
	left := fraction + strings.Repeat("0", len(rest))
	right := rest + strings.Repeat("0", len(fraction))
	if len(units) > len(limit) || len(units) == len(limit) && units > limit || units == limit && left > right {
		return "", UsageError{Message: "total reserved cost or attempts exceed authorized limits"}
	}
	if fraction == "" {
		return units, nil
	}
	return units + "." + fraction, nil
}
