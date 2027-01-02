package dmb

import (
	"math"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type RatchetMetrics struct {
	SchemaVersion   uint32  `json:"schema_version,required"`
	CodeLines       int     `json:"code_lines,required"`
	TestLines       int     `json:"test_lines,required"`
	Functions       int     `json:"functions,required"`
	HighCcMassPct   float64 `json:"high_cc_mass_pct,required"`
	MassCc          float64 `json:"mass_cc,required"`
	TrivialWrappers int     `json:"trivial_wrappers,required"`
	SkillMdBytes    int     `json:"skill_md_bytes,required"`
}

func loopRound2(x float64) float64 {
	return math.Round(x*100.0) / 100.0
}

func loopSkillBytes(h *Host, root string) int {
	var dirs []string
	for _, part := range []string{"plugins", ".omp", ".agents"} {
		path := nativeJoin(root, part)
		if !cqSymlink(h, path) && wsIsDir(h, path) {
			dirs = append(dirs, path)
		}
	}
	total := 0
	for !(len(dirs) == 0) {
		dir, ok := rt.Pop(&dirs)
		if !ok {
			break
		}
		v, _ := h.Fs.List(dir)
		for _, entry := range v {
			file := nativeJoin(dir, entry.Name)
			if entry.Kind == sys.KindDir {
				dirs = append(dirs, file)
			} else if entry.Kind == sys.KindFile && strings.HasSuffix(entry.Name, ".md") {
				info, err := h.Fs.Lstat(file)
				if err != nil {
					continue
				}
				total += info.Len
			}
		}
	}
	return total
}

func loopMeasure(h *Host, root string) RatchetMetrics {
	report := cqScan(h, root, []string{}, false)
	return RatchetMetrics{
		SchemaVersion:   1,
		CodeLines:       report.Overview.Lines,
		TestLines:       report.Overview.TestLines,
		Functions:       report.Overview.Functions,
		HighCcMassPct:   loopRound2(report.Erosion.HighCcMassPct),
		MassCc:          loopRound2(report.Erosion.MassCc),
		TrivialWrappers: report.Erosion.TrivialWrappersCount,
		SkillMdBytes:    loopSkillBytes(h, root),
	}
}

func loopFloorPath(h *Host, root string) (string, error) {
	dir := nativeJoin(root, ".deepmodebot")
	file := nativeJoin(dir, "ratchet.json")
	if cqSymlink(h, file) {
		return "", DbError{Message: "refusing symlinked ratchet file: " + file}
	}
	if cqSymlink(h, dir) {
		return "", DbError{Message: "refusing symlinked .deepmodebot directory: " + dir}
	}
	return file, nil
}

func loopLoadFloor(h *Host, root string) (*RatchetMetrics, error) {
	file, err := loopFloorPath(h, root)
	if err != nil {
		return nil, err
	}
	v, _ := h.Fs.Exists(file)
	if !v {
		return nil, nil
	}
	raw, err := devRead(h, file)
	if err != nil {
		return nil, err
	}
	metrics, err := jsonx.Decode[RatchetMetrics](raw)
	if err != nil {
		bad := err.(jsonx.Bad)
		return nil, DbError{Message: "invalid .deepmodebot/ratchet.json: " + guardJSONError(raw, bad)}
	}
	return new(metrics), nil
}

func loopTighter(prev, next RatchetMetrics) RatchetMetrics {
	var tests int
	if next.MassCc <= prev.MassCc+15.0 {
		tests = max(prev.TestLines, next.TestLines)
	} else {
		tests = prev.TestLines
	}
	v2 := min(prev.CodeLines, next.CodeLines)
	var v float64
	if prev.HighCcMassPct < next.HighCcMassPct {
		v = prev.HighCcMassPct
	} else {
		v = next.HighCcMassPct
	}
	v4 := loopRound2(v)
	var v3 float64
	if prev.MassCc < next.MassCc {
		v3 = prev.MassCc
	} else {
		v3 = next.MassCc
	}
	return RatchetMetrics{
		SchemaVersion:   1,
		CodeLines:       v2,
		TestLines:       tests,
		Functions:       next.Functions,
		HighCcMassPct:   v4,
		MassCc:          loopRound2(v3),
		TrivialWrappers: min(prev.TrivialWrappers, next.TrivialWrappers),
		SkillMdBytes:    min(prev.SkillMdBytes, next.SkillMdBytes),
	}
}

func loopStoreFloor(h *Host, root string, candidate RatchetMetrics, reset bool) error {
	next := candidate
	if !reset {
		v, err := loopLoadFloor(h, root)
		if err != nil {
			return err
		}
		if v != nil {
			next = loopTighter(*v, candidate)
		}
	}
	v, err := loopFloorPath(h, wsReal(h, root))
	if err != nil {
		return err
	}
	if err := setupWrite(h, v, prettyJSON(jsonx.Encode(next))+"\n"); err != nil {
		return err
	}
	return nil
}

func loopApplyAuditRatchetFlags(h *Host, root string, init, reset bool) error {
	if init || reset {
		if err := loopStoreFloor(h, root, loopMeasure(h, root), reset); err != nil {
			return err
		}
	}
	return nil
}
