package sys

import (
	"slices"
	"strings"
)

// childEnv keeps the last entry of each variable, whatever the case of its name, and sorts by name
// as CreateProcess asks.
func childEnv(entries []string) []string {
	at := map[string]int{}
	var out []string
	for _, entry := range entries {
		key := envKey(entry)
		if i, ok := at[key]; ok {
			out[i] = entry
			continue
		}
		at[key] = len(out)
		out = append(out, entry)
	}
	slices.SortStableFunc(out, func(a, b string) int { return strings.Compare(envKey(a), envKey(b)) })
	return out
}

// envKey is the name in upper case. Windows names may start with "=", as in "=C:=C:\dir".
func envKey(entry string) string {
	name := entry
	if i := strings.IndexByte(entry[min(1, len(entry)):], '='); i >= 0 {
		name = entry[:i+1]
	}
	return strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' {
			return r - 'a' + 'A'
		}
		return r
	}, name)
}
