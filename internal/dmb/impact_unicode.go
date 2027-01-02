package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

// The lease database stores NFKC followed by full case folding. The packaged
// Unicode 15.1 tables contain non-identity NFKD and casefold rows, nonzero
// combining classes and canonical composition pairs (excluding exclusions).
type LeaseTables struct {
	Version   string     `json:"version,required"`
	Decomp    [][]uint32 `json:"decomp,required"`
	Fold      [][]uint32 `json:"fold,required"`
	Combining [][]uint32 `json:"combining,required"`
	Pairs     [][]uint32 `json:"pairs,required"`
	Alnum     [][]uint32 `json:"alnum,required"`
}

type LeaseUnicode struct {
	Alnum   [][]uint32
	Decomp  rt.Map[uint32, []uint32]
	Fold    rt.Map[uint32, []uint32]
	Classes rt.Map[uint32, uint32]
	Pairs   rt.Map[int, uint32]
}

func leaseUnicode(h *Host) (LeaseUnicode, error) {
	data, err := packageAsset(h, "native/data/impact-unicode.json")
	if err != nil {
		failure := err.(DbError)
		return LeaseUnicode{}, UsageError{Message: failure.Message}
	}
	invalid := UsageError{Message: "invalid holdout Unicode table"}
	tables, err := jsonx.Decode[LeaseTables](data)
	if err != nil {
		return LeaseUnicode{}, invalid
	}
	if tables.Version != "15.1.0" {
		return LeaseUnicode{}, invalid
	}
	index := LeaseUnicode{Alnum: tables.Alnum}
	for _, row := range tables.Decomp {
		if len(row) < 2 {
			return LeaseUnicode{}, invalid
		}
		index.Decomp.Insert(row[0], slices.Clone(row[1:len(row)]))
	}
	for _, row2 := range tables.Fold {
		if len(row2) < 2 {
			return LeaseUnicode{}, invalid
		}
		index.Fold.Insert(row2[0], slices.Clone(row2[1:len(row2)]))
	}
	for _, row3 := range tables.Combining {
		if len(row3) != 2 {
			return LeaseUnicode{}, invalid
		}
		index.Classes.Insert(row3[0], row3[1])
	}
	for _, row4 := range tables.Pairs {
		if len(row4) != 3 {
			return LeaseUnicode{}, invalid
		}
		index.Pairs.Insert(int(row4[0])*0x110000+int(row4[1]), row4[2])
	}
	return index, nil
}

func leaseDecompose(c uint32, index LeaseUnicode) []uint32 {
	if c >= 0xac00 && c <= 0xd7a3 {
		s := c - 0xac00
		parts := []uint32{0x1100 + s/588, 0x1161 + s%588/28}
		if s%28 != 0 {
			parts = append(parts, 0x11a7+s%28)
		}
		return parts
	}
	v, ok := index.Decomp.GetClone(c)
	if !ok {
		v = []uint32{c}
	}
	return v
}

func leasePair(a, b uint32, index LeaseUnicode) *uint32 {
	if a >= 0x1100 && a < 0x1113 && b >= 0x1161 && b < 0x1176 {
		return new(uint32(0xac00 + ((a-0x1100)*21+(b-0x1161))*28))
	}
	if a >= 0xac00 && a <= 0xd7a3 && (a-0xac00)%28 == 0 && b > 0x11a7 && b < 0x11c3 {
		return new(a + (b - 0x11a7))
	}
	v, v2 := index.Pairs.Get(int(a)*0x110000 + int(b))
	if result := rt.TryOK(v, v2, rt.NotFound{}); result.Err == nil {
		return new(result.Value)
	}
	return nil
}

func leaseNfkc(text string, index LeaseUnicode) []uint32 {
	var ordered []uint32
	for c := range rt.Chars(text) {
		ordered = leaseAppendOrdered(index, ordered, c)
	}
	var result []uint32
	start := 0
	var last uint32
	for _, c := range ordered {
		cls, _ := index.Classes.Get(c)
		if !(len(result) == 0) && (last == 0 || last < cls) {
			if found := leasePair(result[start], c, index); found != nil {
				result[start] = *found
				continue
			}
		}
		if cls == 0 {
			start = len(result)
		}
		result = append(result, c)
		last = cls
	}
	return result
}

func leaseAppendOrdered(index LeaseUnicode, ordered []uint32, c uint32) []uint32 {
	for _, part := range leaseDecompose(c, index) {
		cls, _ := index.Classes.Get(part)
		i := len(ordered)
		ordered = append(ordered, part)
		for {
			if !(cls != 0 && i > 0) {
				break
			}
			v, _ := index.Classes.Get(ordered[i-1])
			if !(v > cls) {
				break
			}
			ordered[i], ordered[i-1] = ordered[i-1], ordered[i]
			i--
		}
	}
	return ordered
}

// The Unicode Alphabetic property includes marks which Python's word
// matcher treats as separators. Search the original alphanumeric ranges.
func leaseWord(c uint32, index LeaseUnicode) bool {
	if c < 128 {
		return rewardWord(byte(c))
	}
	start := 0
	end := len(index.Alnum)
	for start < end {
		mid := (start + end) / 2
		row := index.Alnum[mid]
		if c < row[0] {
			end = mid
		} else if c > row[1] {
			start = mid + 1
		} else {
			return true
		}
	}
	return false
}

func leaseNormalize(text string, index LeaseUnicode, words bool) string {
	var folded strings.Builder
	var ascii bool
	found := false
	for _, b := range []byte(text) {
		if b >= 128 {
			ascii = false
			found = true
			break
		}
	}
	if !found {
		ascii = true
	}
	if ascii {
		folded.Reset()
		folded.WriteString(rt.AsciiLower(text))
	} else {
		for _, c := range leaseNfkc(text, index) {
			if c < 128 {
				folded.WriteRune(rune(rt.LowerChar(uint32(c))))
				continue
			}
			v, ok := index.Fold.GetClone(c)
			if !ok {
				v = []uint32{c}
			}
			for _, v2 := range v {
				folded.WriteRune(rune(uint32(v2)))
			}
		}
	}
	if !words {
		return folded.String()
	}
	var result strings.Builder
	space := false
	for c2 := range rt.Chars(folded.String()) {
		if !leaseWord(c2, index) {
			space = !(result.String() == "")
			continue
		}
		if space {
			result.WriteString(" ")
			space = false
		}
		result.WriteRune(rune(c2))
	}
	return result.String()
}
