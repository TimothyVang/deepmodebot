package dmb

import (
	"slices"
	"strconv"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

// Match the seeded MT19937 shuffle and 53-bit unit draws used by the
// original trial schedules. Wider intermediates keep each word modulo 2^32.
type ImpactRandom struct {
	Words []int
	Next  int
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *ImpactRandom) SetDefaults() {
	v.Next = 624
}

func impactWord(rng *ImpactRandom) int {
	if rng.Next == 624 {
		for i := range 624 {
			bits := rng.Words[i]&0x80000000 | rng.Words[(i+1)%624]&0x7fffffff
			var twist int
			if bits&1 == 0 {
				twist = 0
			} else {
				twist = 0x9908b0df
			}
			rng.Words[i] = rng.Words[(i+397)%624] ^ bits>>1 ^ twist
		}
		rng.Next = 0
	}
	x := rng.Words[rng.Next]
	rng.Next++
	x = x ^ x>>11
	x = x ^ x<<7&0x9d2c5680
	x = x ^ x<<15&0xefc60000
	return x ^ x>>18
}

func impactBelow(rng *ImpactRandom, upper int) int {
	shift := 32
	n := upper
	for n > 0 {
		shift--
		n = n >> 1
	}
	for {
		value := impactWord(rng) >> shift
		if value < upper {
			return value
		}
	}
}

func impactIndex(rng *ImpactRandom, lenValue int) int {
	high := impactWord(rng) >> 5
	low := impactWord(rng) >> 6
	unit := float64(high<<26|low) / 9007199254740992.0
	return int(unit * float64(lenValue))
}

func impactAssignments(tasks []jsonx.Value, seed jsonx.Value) (jsonx.Value, error) {
	rng, err := impactRandom(seed)
	if err != nil {
		return jsonx.Value{}, err
	}
	var names []string
	for _, task := range tasks {
		found := task.AsString()
		if found == nil {
			return jsonx.Value{}, UsageError{Message: "expected task ID"}
		}
		names = append(names, *found)
	}
	if len(names) > 4294967295/3 {
		return jsonx.Value{}, UsageError{Message: "too many impact trial pairs"}
	}
	rt.Sort(names)
	var pairs []rt.Tuple2[string, int]
	for trial := 1; trial < 4; trial++ {
		for _, name := range names {
			pairs = append(pairs, rt.Tuple2[string, int]{A: name, B: trial})
		}
	}
	n := len(pairs)
	for n > 1 {
		j := impactBelow(&rng, n)
		n--
		pairs[n], pairs[j] = pairs[j], pairs[n]
	}
	arms := []string{"baseline", "candidate"}
	var rows []jsonx.Value
	for _, item := range pairs {
		first := impactBelow(&rng, 2)
		impactBelow(&rng, 1)
		for _, side := range []int{first, 1 - first} {
			number := len(rows) + 1
			var id string
			if number < 10 {
				id = "a00" + strconv.Itoa(number)
			} else if number < 100 {
				id = "a0" + strconv.Itoa(number)
			} else {
				id = "a" + strconv.Itoa(number)
			}
			rows = append(rows, cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "arm", B: cockpitStr(arms[side])}, rt.Tuple2[string, jsonx.Value]{A: "attempt", B: cockpitStr(id)}, rt.Tuple2[string, jsonx.Value]{A: "task", B: cockpitStr(item.A)}, rt.Tuple2[string, jsonx.Value]{A: "trial", B: cockpitNum(item.B)}}))
		}
	}
	return tourRows(rows), nil
}

// The Rust fixed-point sum is thirds*floor(2^54/3) + whole.
// Keep these coefficients separate so a large sample never overflows i64.
type ImpactTotal struct {
	Thirds int64
	Whole  int64
}

func impactAccumulate(total *ImpactTotal, delta int64) {
	total.Thirds += delta
	if delta == 3 {
		total.Whole++
	} else if delta == -3 {
		total.Whole--
	}
}

func impactMean(sum ImpactTotal, count int) float64 {
	if sum.Thirds == 0 && sum.Whole == 0 {
		return 0.0
	}
	negative := sum.Thirds < 0 || sum.Thirds == 0 && sum.Whole < 0
	var sign int64
	if negative {
		sign = -1
	} else {
		sign = 1
	}
	// One unit is 2^54. Compute (thirds + (3*whole-thirds)/unit) / (3*count).
	var unit int64 = 18014398509481984
	head := sum.Thirds * sign
	tail := (3*sum.Whole - sum.Thirds) * sign
	if tail < 0 {
		head--
		tail += unit
	}
	denominator := 3 * int64(count)
	scale := 1.0
	bits := 0
	mantissa := 0
	for bits < 53 {
		mantissa = mantissa << 1
		if head >= denominator {
			mantissa++
			head -= denominator
		}
		if mantissa != 0 {
			bits++
		}
		head = head*2 + tail>>53
		tail = tail * 2 & (unit - 1)
		if bits < 53 {
			scale = scale * 0.5
		}
	}
	// head:tail is twice the remainder. Round a halfway value to even.
	if head > denominator || head == denominator && (tail != 0 || mantissa&1 != 0) {
		mantissa++
	}
	magnitude := float64(mantissa) * scale
	if negative {
		return -magnitude
	}
	return magnitude
}

func impactPairedDelta(differences []int64, seed jsonx.Value) (jsonx.Value, error) {
	rng, err := impactRandom(seed)
	if err != nil {
		return jsonx.Value{}, err
	}
	n := len(differences)
	if n == 0 {
		return jsonx.Value{}, UsageError{Message: "impact bootstrap requires at least one task"}
	}
	total := ImpactTotal{}
	for _, delta := range differences {
		if delta < -3 || delta > 3 {
			return jsonx.Value{}, UsageError{Message: "impact bootstrap requires three trials per task and arm"}
		}
		impactAccumulate(&total, delta)
	}
	var samples []ImpactTotal
	for range 2000 {
		sample := ImpactTotal{}
		for range n {
			index := impactIndex(&rng, n)
			impactAccumulate(&sample, differences[index])
		}
		samples = append(samples, sample)
	}
	slices.SortStableFunc(samples, func(a ImpactTotal, b ImpactTotal) int {
		if a.Thirds != b.Thirds {
			if a.Thirds < b.Thirds {
				return -1
			}
			return 1
		}
		if a.Whole < b.Whole {
			return -1
		}
		if a.Whole > b.Whole {
			return 1
		}
		return 0
	})
	interval := tourRows([]jsonx.Value{dlReal(impactMean(samples[49], n)), dlReal(impactMean(samples[1949], n))})
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "pass_rate_delta", B: dlReal(impactMean(total, n))}, rt.Tuple2[string, jsonx.Value]{A: "task_bootstrap_95", B: interval}}), nil
}
