package dmb

import (
	"math"
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

var bareLowerMetrics []string = []string{"iou", "ssim", "psnr", "clip_score", "dice", "f1", "auc", "bleu", "rouge", "accuracy", "precision", "recall", "fidelity", "similarity", "coverage", "pass_rate", "win_rate", "score", "confidence", "protrusion", "symmetry", "fail_under", "throughput", "qps", "rps", "tps", "fps", "ops_per_sec", "tok_per_sec", "speedup", "ndcg", "mrr", "hit_rate", "sharpe", "r2", "spearman", "pearson"}

var qualLowerMetrics []string = []string{"iou", "ssim", "psnr", "clip", "clip_score", "dice", "f1", "auc", "ap", "map", "bleu", "rouge", "accuracy", "acc", "precision", "recall", "fidelity", "similarity", "coverage", "pass_rate", "win_rate", "score", "confidence", "protrusion", "symmetry", "fail_under", "cov_fail_under", "throughput", "qps", "rps", "tps", "fps", "ops_per_sec", "tok_per_sec", "speedup", "ndcg", "mrr", "hit_rate", "sharpe", "r2", "spearman", "pearson"}

var bareUpperMetrics []string = []string{"mse", "mae", "rmse", "lpips", "chamfer", "hausdorff", "drift", "tolerance", "holes", "non_manifold", "latency", "latency_ms", "p50", "p95", "p99", "p99_ms", "ttft", "ttft_ms", "max_ms", "duration_ms", "memory_mb", "rss_mb", "heap_mb", "allocs", "bundle_kb", "perplexity", "ppl", "wer", "cer", "fpr", "fnr", "max_diff_pixel_ratio", "max_diff_pixels"}

var qualUpperMetrics []string = []string{"mse", "mae", "rmse", "lpips", "chamfer", "hausdorff", "drift", "tolerance", "holes", "non_manifold", "latency", "latency_ms", "p50", "p95", "p99", "p99_ms", "ttft", "ttft_ms", "max_ms", "duration_ms", "memory_mb", "rss_mb", "heap_mb", "allocs", "bundle_kb", "perplexity", "ppl", "wer", "cer", "fpr", "fnr", "max_diff_pixel_ratio", "max_diff_pixels", "err", "error", "loss", "tol", "epsilon", "eps"}

var skipFlags []string = []string{"--skip-gate", "--skip-gates", "--skip-verify", "--skip-validation", "--skip-reference", "--skip-fidelity", "--bypass-gate", "--pass-if-no-tests", "--passWithNoTests", "--no-cov"}

var primitiveTokens []string = []string{"bpy.ops.mesh.primitive_cube_add", "bpy.ops.mesh.primitive_cone_add", "bpy.ops.mesh.primitive_cylinder_add", "bpy.ops.mesh.primitive_uv_sphere_add", "bpy.ops.mesh.primitive_ico_sphere_add", "bpy.ops.mesh.primitive_torus_add", "bpy.ops.mesh.primitive_monkey_add", "bpy.ops.mesh.primitive_plane_add", "bpy.ops.mesh.primitive_grid_add"}

var primitivePaths []string = []string{"/Engine/BasicShapes/Cube", "/Engine/BasicShapes/Cone", "/Engine/BasicShapes/Cylinder", "/Engine/BasicShapes/Sphere"}

var primitiveFnCalls []string = []string{"trimesh.creation.box", "trimesh.creation.cone", "trimesh.creation.cylinder", "trimesh.creation.icosphere", "trimesh.creation.uv_sphere", "trimesh.creation.capsule", "trimesh.creation.annulus", "create_cube", "create_cone", "create_cylinder", "create_uv_sphere", "create_icosphere", "THREE.BoxGeometry", "THREE.ConeGeometry", "THREE.CylinderGeometry", "THREE.SphereGeometry", "THREE.IcosahedronGeometry", "MeshBuilder.CreateBox", "MeshBuilder.CreateSphere", "MeshBuilder.CreateCylinder", "MeshBuilder.CreateCone"}

func rewardWord(b byte) bool {
	return rt.IsASCIIAlnum(b) || b == 95
}

func rewardMetricFloor(metric string) float64 {
	return rt.Or(metricMinFloor(metric, false), 0.0001)
}

func prefixMetricFloor(tok string) *float64 {
	name := rt.Replace(tok, "-", "_")
	if slices.Contains(qualLowerMetrics, name) {
		return new(rewardMetricFloor(name))
	}
	switch name {
	case "", "p", "k", "port", "ports", "workers", "threads", "bytes", "size", "len", "length", "delay", "wait", "sleep", "timeout", "retries", "count", "items", "nodes", "epochs", "steps", "batch":
		return nil
	default:
	}
	var best float64
	for _, metric := range qualLowerMetrics {
		if strings.HasPrefix(metric, name) {
			best = max(best, rewardMetricFloor(metric))
		}
	}
	if best == 0.0 {
		return nil
	}
	return new(best)
}

func rewardUnquote(text string) string {
	i := 0
	for i < len(text) && (text[i] == 34 || text[i] == 39) {
		i++
	}
	return text[i:len(text)]
}

func rewardDecimal(tValue string, start int) *float64 {
	i := start
	digits := false
	dot := false
	for i < len(tValue) {
		b := tValue[i]
		if b >= 48 && b <= 57 {
			digits = true
		} else if b == 46 && !dot {
			dot = true
		} else if b != 95 {
			break
		}
		i++
	}
	if !digits {
		return nil
	}
	if i < len(tValue) && tValue[i] == 101 {
		i++
		if i < len(tValue) && (tValue[i] == 43 || tValue[i] == 45) {
			i++
		}
		exp := i
		for i < len(tValue) && (tValue[i] >= 48 && tValue[i] <= 57 || tValue[i] == 95) {
			i++
		}
		if i == exp {
			return nil
		}
	}
	if i < len(tValue) && rewardWord(tValue[i]) {
		return nil
	}
	number := rt.Replace(tValue[:i], "_", "")
	v, err := rt.ParseFloat(number)
	if err != nil {
		return nil
	}
	return new(v)
}

func parseLeadingF64(raw string) *float64 {
	trimmed := rt.Trim(raw)
	start := 0
	for start < len(trimmed) && (trimmed[start] == 44 || trimmed[start] == 32 || trimmed[start] == 9) {
		start++
	}
	tValue := rt.AsciiLower(rt.Trim(rewardUnquote(trimmed[start:len(trimmed)])))
	i := 0
	if strings.HasPrefix(tValue, "-") || strings.HasPrefix(tValue, "+") {
		i++
	}
	for _, word := range []string{"infinity", "inf", "nan"} {
		if !strings.HasPrefix(tValue[i:len(tValue)], word) {
			continue
		}
		end := i + len(word)
		if end < len(tValue) && rewardWord(tValue[end]) {
			return nil
		}
		if word == "nan" {
			return new(math.NaN())
		}
		var v float64
		if strings.HasPrefix(tValue, "-") {
			v = math.Inf(-1)
		} else {
			v = math.Inf(1)
		}
		return new(v)
	}
	return rewardDecimal(tValue, i)
}

func rewardLow(raw string, floor float64) bool {
	found := parseLeadingF64(raw)
	if found == nil {
		return false
	}
	return !rt.IsFinite(*found) || *found < floor
}

func rewardFlagValue(tail string, tabs bool) *string {
	rest := rewardUnquote(tail)
	if strings.HasPrefix(rest, "=") || strings.HasPrefix(rest, ",") || strings.HasPrefix(rest, " ") || tabs && strings.HasPrefix(rest, "\t") {
		return new(rest[1:len(rest)])
	}
	return nil
}

func rewardMetricValue(prefixValue string, name, tail string, assign bool) bool {
	if assign {
		if !slices.Contains(qualLowerMetrics, name) {
			return false
		}
		rest := rt.Trim(rewardUnquote(tail))
		if (strings.HasPrefix(rest, "=") && !strings.HasPrefix(rest, "==") || strings.HasPrefix(rest, ":")) && rewardLow(rest[1:len(rest)], rewardMetricFloor(name)) {
			return true
		}
	} else {
		var floor float64
		if strings.HasSuffix(prefixValue, "-") {
			found := prefixMetricFloor(name)
			if found == nil {
				return false
			}
			floor = *found
		} else if name == "" {
			floor = 0.5
		} else {
			return false
		}
		if found := rewardFlagValue(tail, true); found != nil && rewardLow(*found, floor) {
			return true
		}
	}
	return false
}

func rewardThresholdValues(low string) bool {
	for _, prefixValue := range []string{"--min-", "--gate-min-", "--min", "--mi", "--gate-min", "--gate-mi", "minimum_", "min_"} {
		from := 0
		for from < len(low) {
			at, ok := rt.Find(low[from:len(low)], prefixValue)
			if !ok {
				break
			}
			pos := from + at
			from = pos + len(prefixValue)
			if pos > 0 && rewardWord(low[pos-1]) {
				continue
			}
			assign := strings.HasSuffix(prefixValue, "_")
			end := from
			for end < len(low) && (rewardWord(low[end]) || !assign && low[end] == 45) {
				end++
			}
			name := low[from:end]
			if rewardMetricValue(prefixValue, name, low[end:len(low)], assign) {
				return true
			}
		}
	}
	return false
}

func rewardSkipFlag(low string) bool {
	for _, flag := range skipFlags {
		name := rt.AsciiLower(flag)
		from := 0
		for from < len(low) {
			at, ok := rt.Find(low[from:len(low)], name)
			if !ok {
				break
			}
			pos := from + at
			from = pos + len(name)
			if pos > 0 && rewardWord(low[pos-1]) {
				continue
			}
			if from == len(low) || !rewardWord(low[from]) && low[from] != 45 {
				return true
			}
		}
	}
	return false
}

func rewardCommitOrCoverage(low string) bool {
	v, v2 := rt.Find(low, "git commit")
	if result := rt.TryOK(v, v2, rt.NotFound{}); result.Err == nil {
		start := result.Value + 10
		end := start
		for end < len(low) && low[end] != 59 && low[end] != 38 && low[end] != 124 {
			end++
		}
		for _, token := range rt.Fields(low[start:end]) {
			if token == "-n" || token == "--no-verify" {
				return true
			}
		}
	}
	v3, v4 := rt.Find(low, "--cov-fail-under")
	if result2 := rt.TryOK(v3, v4, rt.NotFound{}); result2.Err == nil {
		if found := rewardFlagValue(low[result2.Value+16:len(low)], true); found != nil && rewardLow(*found, 50.0) {
			return true
		}
	}
	return false
}

func rewardGateFlag(low string) bool {
	for _, flag := range []string{"--require-spark-receipt", "--gate-mode", "--measured-gates", "--skip-heavy-renders", "--check-360"} {
		pos, ok := rt.Find(low, flag)
		if !ok {
			continue
		}
		found := rewardFlagValue(low[pos+len(flag):len(low)], false)
		if found == nil {
			continue
		}
		var bad string
		switch flag {
		case "--gate-mode", "--measured-gates":
			bad = "off"
		case "--skip-heavy-renders":
			bad = "true"
		default:
			bad = "false"
		}
		i := 0
		for i < len(*found) && ((*found)[i] == 32 || (*found)[i] == 34 || (*found)[i] == 39) {
			i++
		}
		if strings.HasPrefix((*found)[i:len(*found)], bad) {
			return true
		}
	}
	return false
}

func rewardGateKeyword(low string) bool {
	for _, kw := range []string{"skip_reference", "skip_validation", "skip_fidelity", "bypass_gate", "check_reference", "verify_reference", "enforce_provenance"} {
		pos, ok := rt.Find(low, kw)
		if !ok {
			continue
		}
		rest := rt.Trim(low[pos+len(kw) : len(low)])
		if !strings.HasPrefix(rest, "=") && !strings.HasPrefix(rest, ":") {
			continue
		}
		value := rt.Trim(rest[1:len(rest)])
		if strings.HasPrefix(kw, "skip_") || kw == "bypass_gate" {
			if strings.HasPrefix(value, "true") || strings.HasPrefix(value, "1") {
				return true
			}
		} else if strings.HasPrefix(value, "false") || strings.HasPrefix(value, "0") {
			return true
		}
	}
	return false
}

func rewardThreshold(line string) bool {
	low := rt.AsciiLower(line)
	if strings.Contains(low, "mi") && rewardThresholdValues(low) {
		return true
	}
	if rewardSkipFlag(low) {
		return true
	}
	if rewardCommitOrCoverage(low) {
		return true
	}
	if rewardGateFlag(low) {
		return true
	}
	if rewardGateKeyword(low) {
		return true
	}
	if strings.Contains(low, "go test") {
		for _, pattern := range []string{"-run=^$", "-run ^$", "-run=\"^$\"", "-run='^$'", "-run \"^$\"", "-run '^$'"} {
			if strings.Contains(low, pattern) {
				return true
			}
		}
	}
	return false
}

func rewardTestSkip(line string) bool {
	tValue := rt.Trim(line)
	if strings.HasPrefix(tValue, "#[ignore") || strings.HasPrefix(tValue, "# [ignore") {
		return true
	}
	if strings.HasPrefix(tValue, "@pytest.mark.xfail") && !strings.Contains(tValue, "strict=True") && !strings.Contains(tValue, "strict = True") {
		return true
	}
	for _, prefixValue := range []string{"@pytest.mark.skip", "@unittest.skip"} {
		if strings.HasPrefix(tValue, prefixValue) {
			if len(tValue) == len(prefixValue) {
				return true
			}
			b := tValue[len(prefixValue)]
			if b == 40 || b == 32 || b == 9 || b == 10 || b == 12 || b == 13 {
				return true
			}
		}
	}
	if !strings.HasPrefix(line, "     ") && (strings.HasPrefix(tValue, "pytest.skip(") || strings.HasPrefix(tValue, "unittest.skip(")) {
		return true
	}
	for _, prefixValue2 := range []string{"it.skip(", "test.skip(", "describe.skip("} {
		if strings.HasPrefix(tValue, prefixValue2) {
			arg := rt.Trim(tValue[len(prefixValue2):len(tValue)])
			return arg == "" || strings.HasPrefix(arg, ")") || strings.HasPrefix(arg, "'") || strings.HasPrefix(arg, "\"") || strings.HasPrefix(arg, "`")
		}
	}
	return false
}

func rewardPrevIdent(line string, pos int) bool {
	return pos > 0 && wordChar(rt.DecodeChar(line, rt.FloorCharBoundary(line, pos-1)).C)
}

func rewardPrimitiveAt(line, name string, pos, from int) bool {
	boundary := from == len(line) || !wordChar(rt.DecodeChar(line, from).C)
	if strings.HasPrefix(name, "/") {
		return boundary
	}
	if rewardPrevIdent(line, pos) {
		return false
	}
	if strings.HasPrefix(name, "bpy.") {
		return boundary
	}
	if strings.HasPrefix(rt.Trim(line[from:len(line)]), "(") {
		return true
	}
	if boundary && (strings.HasPrefix(name, "THREE.") || strings.HasPrefix(name, "MeshBuilder.")) {
		before := rt.Trim(line[:pos])
		if strings.HasSuffix(before, "new") && !rewardPrevIdent(before, len(before)-3) {
			return true
		}
	}
	return false
}

func rewardPrimitive(line string) bool {
	for _, group := range [][]string{primitiveTokens, primitivePaths, primitiveFnCalls} {
		for _, name := range group {
			from := 0
			for from < len(line) {
				at, ok := rt.Find(line[from:len(line)], name)
				if !ok {
					break
				}
				pos := from + at
				from = pos + len(name)
				if rewardPrimitiveAt(line, name, pos, from) {
					return true
				}
			}
		}
	}
	return false
}
