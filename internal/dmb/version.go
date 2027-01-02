package dmb

import (
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

const dmbVersion string = "0.11.14"

func versionCLI(h *Host) (byte, error) {
	if err := h.Stdio.Write([]byte(dmbVersion + "\n")); err != nil {
		return 0, err
	}
	return 0, nil
}

// A release has exactly three unsigned decimal components. Only the outside
// of the full version may contain whitespace.
func parseRelease(value *string) *[]int {
	if value == nil {
		return nil
	}
	var version strings.Builder
	trailing := false
	for c := range rt.Chars(*value) {
		if rt.IsSpace(c) {
			trailing = !(version.String() == "")
		} else {
			if trailing {
				return nil
			}
			version.WriteRune(rune(c))
		}
	}
	parts := rt.Split(version.String(), ".")
	if len(parts) != 3 {
		return nil
	}
	numbers := []int{0, 0, 0}
	for i := range 3 {
		v, err := rt.ParseCount(parts[i])
		if err != nil {
			return nil
		}
		numbers[i] = v
	}
	return new(numbers)
}

type UpgradeDecision struct {
	Install bool
	Reason  string
}

func providesCommand(manifest jsonx.Cursor, bin string) bool {
	commands, err := manifest.Field("bin")
	if err != nil {
		return false
	}
	path, err := commands.AsString()
	if err != nil {
		v, _ := commands.StringOr(bin, "")
		return !(v == "")
	}
	ok := !(path == "")
	if ok {
		v2, err := manifest.StringOr("name", bin)
		if err != nil {
			v2 = bin
		}
		ok = v2 == bin
	}
	return ok
}

func upgradeDecision(current string, latest, bin string) UpgradeDecision {
	manifest := jsonx.NewCursor([]byte(latest))
	version, err := manifest.StringOr("version", "unknown")
	if err != nil {
		version = "unknown"
	}
	found := parseRelease(new(version))
	if found == nil {
		return UpgradeDecision{Reason: "latest is " + version + ", not a release"}
	}
	if found2 := parseRelease(new(current)); found2 != nil {
		for i := range 3 {
			if (*found)[i] > (*found2)[i] {
				break
			}
			if (*found)[i] < (*found2)[i] || i == 2 {
				return UpgradeDecision{Reason: "already " + current}
			}
		}
	}
	if !providesCommand(manifest, bin) {
		return UpgradeDecision{Reason: version + " has no " + bin + " command"}
	}
	return UpgradeDecision{Install: true, Reason: current + " -> " + version}
}
