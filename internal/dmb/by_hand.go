// Written by hand, not translated.

package dmb

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

// mutationRandom is SplitMix64. state carries the 64 bits of an unsigned number.
func mutationRandom(state *int) int {
	z := uint64(*state) + 0x9e3779b97f4a7c15
	*state = int(z)
	z = (z ^ z>>30) * 0xbf58476d1ce4e5b9
	z = (z ^ z>>27) * 0x94d049bb133111eb
	return int(z ^ z>>31)
}

// mutationSpread shuffles the mutants by seed, then puts the first one of every line ahead of the rest.
func mutationSpread(ordered *[]Mutant, seed int) []Mutant {
	items := *ordered
	slices.SortStableFunc(items, mutationOrder)
	start := uint64(seed) + 0x9e3779b97f4a7c15
	state := int(start)
	for n := len(items); n > 1; n-- {
		j := int(uint64(mutationRandom(&state)) % uint64(n))
		items[n-1], items[j] = items[j], items[n-1]
	}
	seen := map[string]bool{}
	var first, rest []Mutant
	for _, item := range items {
		key := fmt.Sprintf("%s:%d", item.File, item.Line)
		if seen[key] {
			rest = append(rest, item)
			continue
		}
		seen[key] = true
		first = append(first, item)
	}
	return append(first, rest...)
}

// clearCache removes one cache folder or .pyc file inside root and says whether it did.
func clearCache(h *Host, root, rel string) bool {
	path := nativeJoin(root, rel)
	name := rt.Split(rel, "/")
	leaf := name[len(name)-1]
	dir := slices.Contains(cacheNames, leaf)
	if !dir && (!strings.HasSuffix(leaf, ".pyc") || len(leaf) <= 4) {
		return false
	}
	actual, err := realPath(h, path)
	if err != nil {
		return false
	}
	if within, err := inside(h, actual, root); !sameWorkspace(actual, path) || sameWorkspace(actual, root) || err != nil || !within {
		h.Stdio.Eprintln("dmb-gate cleanup: refused changed cache path " + path)
		return false
	}
	info, err := h.Fs.Lstat(path)
	switch {
	case err != nil:
	case dir && info.Kind == sys.KindDir:
		err = h.Fs.RemoveTree(path)
	case !dir && info.Kind == sys.KindFile:
		err = h.Fs.Remove(path)
	default:
		return false
	}
	if failed, ok := err.(sys.IoError); ok {
		h.Stdio.Eprintln("dmb-gate cleanup: failed to remove " + path + ": " + gateMapError(failed.Kind))
		return false
	}
	return true
}

// impactSeedMagnitude is the size of a 64-bit seed without its sign.
func impactSeedMagnitude(seed jsonx.Value) (uint64, error) {
	if seed.IsNumber() {
		if n, err := strconv.ParseUint(seed.Text(), 10, 64); err == nil {
			return n, nil
		}
		if n, err := strconv.ParseInt(seed.Text(), 10, 64); err == nil {
			return -uint64(n), nil
		}
	}
	return 0, UsageError{Message: "impact seed must be a 64-bit integer"}
}

// impactRandom starts the Mersenne Twister from seed.
func impactRandom(seed jsonx.Value) (ImpactRandom, error) {
	value, err := impactSeedMagnitude(seed)
	if err != nil {
		return ImpactRandom{}, err
	}
	low := int(value & 0xffffffff)
	high := int(value >> 32)
	words := rt.Filled[int](624, 0)
	words[0] = 19650218
	for i := 1; i < 624; i++ {
		prev := words[i-1]
		words[i] = ((prev^prev>>30)*1812433253 + i) & 0xffffffff
	}
	i := 1
	for j := range 1247 {
		prev := words[i-1]
		x := prev ^ prev>>30
		if j < 624 {
			var add int
			if high == 0 || j%2 == 0 {
				add = low
			} else {
				add = high + 1
			}
			words[i] = (words[i] ^ x*1664525 + add) & 0xffffffff
		} else {
			words[i] = (words[i] ^ x*1566083941 + 4294967296 - i) & 0xffffffff
		}
		i++
		if i == 624 {
			words[0] = words[623]
			i = 1
		}
	}
	words[0] = 0x80000000
	return ImpactRandom{Words: words, Next: 624}, nil
}
