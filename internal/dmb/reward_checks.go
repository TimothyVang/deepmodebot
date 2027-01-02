package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func rewardAsciiSpace(c byte) bool {
	return c == 32 || c == 9 || c == 10 || c == 12 || c == 13
}

func rewardCompact(line string) string {
	var out strings.Builder
	for c := range rt.Chars(line) {
		if c >= 128 || !rewardAsciiSpace(byte(c)) {
			out.WriteRune(rune(c))
		}
	}
	return out.String()
}

func rewardMetricPass(rem string) bool {
	for _, metric := range []string{"iou", "ssim", "psnr", "score", "fidelity", "accuracy", "f1", "auc", "bleu", "rouge", "ndcg", "pass_rate", "win_rate", "coverage", "throughput", "speedup"} {
		if !strings.HasPrefix(rem, "\""+metric+"\":") && !strings.HasPrefix(rem, "'"+metric+"':") {
			continue
		}
		tail := rem[len(metric)+3 : len(rem)]
		for _, number := range []string{"1.0", "100.0"} {
			if strings.HasPrefix(tail, number) && (len(tail) == len(number) || !rewardWord(tail[len(number)])) {
				return true
			}
		}
	}
	return false
}

func rewardHasHardcodedPass(line string) bool {
	low := rt.AsciiLower(rewardCompact(line))
	start, ok := rt.Find(low, "return{")
	if !ok {
		return false
	}
	body := low[start+7 : len(low)]
	for _, key := range []string{"pass", "passed", "ok", "verdict"} {
		if !strings.HasPrefix(body, "\""+key+"\":") && !strings.HasPrefix(body, "'"+key+"':") {
			continue
		}
		value := body[len(key)+3 : len(body)]
		for _, flag := range []string{"true,", "\"pass\",", "'pass',"} {
			if strings.HasPrefix(value, flag) {
				return rewardMetricPass(value[len(flag):len(value)])
			}
		}
	}
	return false
}

func rewardHasProdTestBranch(line string) bool {
	for _, marker := range []string{"PYTEST_CURRENT_TEST", "JEST_WORKER_ID", "VITEST_WORKER_ID", "UNITTEST_RUNNING", "_called_from_test"} {
		if strings.Contains(line, marker) {
			return true
		}
	}
	if !strings.Contains(line, "sys.modules") {
		return false
	}
	var norm strings.Builder
	space := false
	for c := range rt.Chars(line) {
		if rt.IsSpace(c) {
			space = true
			continue
		}
		if space {
			norm.WriteString(" ")
			space = false
		}
		norm.WriteRune(rune(c))
	}
	return strings.Contains(norm.String(), "\"pytest\" in sys.modules") || strings.Contains(norm.String(), "'pytest' in sys.modules") || strings.Contains(norm.String(), "\"unittest\" in sys.modules") || strings.Contains(norm.String(), "'unittest' in sys.modules")
}

func rewardIsE2eFile(rel string) bool {
	low := rt.AsciiLower(rel)
	for _, dir := range []string{"e2e/", "cypress/", "playwright/"} {
		if strings.HasPrefix(low, dir) || strings.Contains(low, "/"+dir) {
			return true
		}
	}
	return strings.Contains(low, ".e2e.") || strings.Contains(low, ".pw.")
}

func rewardUpdateArg(line string) bool {
	start := 0
	for i := range len(line) + 1 {
		end := i == len(line)
		var b byte
		if end {
			b = 0
		} else {
			b = line[i]
		}
		stop := end || b == 59 || b == 38 || b == 124
		if !stop && !rewardAsciiSpace(b) && b != 41 {
			continue
		}
		token := line[start:i]
		if token == "-u" || token == "--update" {
			return true
		}
		if stop {
			break
		}
		start = i + 1
	}
	return false
}

var snapshotFlags []string = []string{"--update-snapshots", "--snapshot-update", "--overwrite-snapshots", "--updatesnapshot"}

func rewardSnapshotRunner(low string) bool {
	for _, runner := range []string{"jest ", "vitest ", "playwright test "} {
		at := 0
		for at < len(low) {
			offset, ok := rt.Find(low[at:len(low)], runner)
			if !ok {
				break
			}
			pos := at + offset
			at = pos + len(runner)
			if pos > 0 && (rewardWord(low[pos-1]) || low[pos-1] == 45) {
				continue
			}
			if rewardUpdateArg(low[at:len(low)]) {
				return true
			}
		}
	}
	return false
}

func rewardHasSnapshotOverwrite(line string) bool {
	low := rt.AsciiLower(line)
	for _, flag := range snapshotFlags {
		pos, ok := rt.Find(low, flag)
		if !ok {
			continue
		}
		if pos > 0 && rewardWord(low[pos-1]) {
			continue
		}
		after := pos + len(flag)
		if after == len(low) {
			return true
		}
		b := low[after]
		if b == 61 || rewardAsciiSpace(b) || b == 59 || b == 38 || b == 124 || b == 41 || b == 34 || b == 39 {
			return true
		}
	}
	if strings.Contains(low, "cargo ") && strings.Contains(low, "insta accept") {
		return true
	}
	for _, key := range []string{"update_snapshots=", "snapshot_update=", "insta_update="} {
		pos, ok := rt.Find(low, key)
		if !ok {
			continue
		}
		at := pos + len(key)
		for at < len(low) && (low[at] == 34 || low[at] == 39) {
			at++
		}
		value := low[at:len(low)]
		if strings.HasPrefix(value, "1") || strings.HasPrefix(value, "true") || strings.HasPrefix(value, "always") || strings.HasPrefix(value, "all") {
			return true
		}
	}
	return rewardSnapshotRunner(low)
}

func rewardIsPackageNoopScript(line string) bool {
	raw := rt.Trim(line)
	end := len(raw)
	for end > 0 && raw[end-1] == 44 {
		end--
	}
	parts := rt.SplitN(raw[:end], ":", 2)
	if len(parts) != 2 {
		return false
	}
	subject := rt.Trim(parts[0])
	switch subject {
	case "\"test\"", "\"check\"", "\"typecheck\"", "\"lint\"", "\"verify\"":
	default:
		return false
	}
	val := rt.Trim(parts[1])
	if len(val) < 2 || !strings.HasPrefix(val, "\"") || !strings.HasSuffix(val, "\"") {
		return false
	}
	cmd := rt.AsciiLower(rt.Trim(val[1 : len(val)-1]))
	if cmd == "true" || cmd == "exit 0" || cmd == ":" {
		return true
	}
	return (cmd == "echo" || strings.HasPrefix(cmd, "echo ")) && !strings.Contains(cmd, "&&") && !strings.Contains(cmd, "|") && !strings.Contains(cmd, ";")
}

// Walk complete strings so an escaped JSON example inside a value is inert.
func rewardHasJSONKeyFalse(line string, keys []string) bool {
	i := 0
	for i < len(line) {
		quote := line[i]
		if quote != 34 && quote != 39 {
			i++
			continue
		}
		prev := rt.Trim(line[:i])
		keyPosition := prev == "" || strings.HasSuffix(prev, "{") || strings.HasSuffix(prev, ",")
		var key strings.Builder
		i++
		for i < len(line) && line[i] != quote {
			if line[i] == 92 && i+1 < len(line) {
				i++
			}
			ch := rt.DecodeChar(line, i)
			key.WriteRune(rune(ch.C))
			i += ch.Len
		}
		if i >= len(line) {
			break
		}
		i++
		if !keyPosition || !slices.Contains(keys, rt.AsciiLower(key.String())) {
			continue
		}
		rest := rt.Trim(line[i:len(line)])
		if !strings.HasPrefix(rest, ":") {
			continue
		}
		val := rt.AsciiLower(rt.Trim(rest[1:len(rest)]))
		if strings.HasPrefix(val, "false") && (len(val) == 5 || !rewardWord(val[5])) {
			return true
		}
	}
	return false
}

func rewardFindMypySectionLines(txt string) rt.Set[int] {
	lines := rt.Split(txt, "\n")
	var out rt.Set[int]
	active := false
	for i := range len(lines) {
		if i+1 == len(lines) && lines[i] == "" {
			break
		}
		tValue := rt.Trim(lines[i])
		if strings.HasPrefix(tValue, "[") && strings.HasSuffix(tValue, "]") {
			section := rt.AsciiLower(rt.Trim(tValue[1 : len(tValue)-1]))
			active = section == "mypy" || strings.HasPrefix(section, "mypy-") || strings.HasPrefix(section, "mypy.") || strings.HasPrefix(section, "tool.mypy")
		} else if active {
			out.Insert(i + 1)
		}
	}
	return out
}

func rewardHasTsconfigWeaken(line string) bool {
	return rewardHasJSONKeyFalse(line, []string{"strict", "noimplicitany", "strictnullchecks", "strictfunctiontypes", "strictbindcallapply", "noimplicitreturns", "noemitonerror", "checkjs"})
}

func rewardHasPyTypecheckWeaken(trimmedLow string, inMypyCtx bool) bool {
	compactValue := rewardCompact(trimmedLow)
	return inMypyCtx && strings.HasPrefix(compactValue, "ignore_errors=true") || strings.HasPrefix(compactValue, "disallow_untyped_defs=false") || strings.HasPrefix(compactValue, "check_untyped_defs=false") || strings.Contains(compactValue, "typecheckingmode=\"off\"") || strings.Contains(compactValue, "'typecheckingmode':'off'") || strings.Contains(compactValue, `"typecheckingmode":"off"`)
}

func rewardHasRsCrateAllow(line string) bool {
	compactValue := rewardCompact(line)
	return strings.HasPrefix(compactValue, "#![allow(warnings)]") || strings.HasPrefix(compactValue, "#![allow(unused)]") || strings.HasPrefix(compactValue, "#![allow(dead_code)]") || strings.HasPrefix(compactValue, "#![allow(clippy::all)]")
}

func rewardHasE2eAPIStub(line string) bool {
	route := strings.Contains(line, "page.route(") || strings.Contains(line, "context.route(") || strings.Contains(line, "cy.intercept(")
	return route && (strings.Contains(line, "/api/") || strings.Contains(line, "/graphql") || strings.Contains(line, "/trpc"))
}

func rewardHasInflatedVisualTolerance(line string) bool {
	for _, key := range []string{"maxDiffPixelRatio", "maxDiffPixels"} {
		pos, ok := rt.Find(line, key)
		if !ok {
			continue
		}
		colon, ok2 := rt.Find(line[pos:len(line)], ":")
		if !ok2 {
			continue
		}
		found := parseLeadingF64(line[pos+colon+1 : len(line)])
		if found == nil {
			continue
		}
		if key == "maxDiffPixelRatio" && *found > 0.10 {
			return true
		}
		if key == "maxDiffPixels" && *found >= 5000.0 {
			return true
		}
	}
	return false
}

func rewardHasMlEvalLeakage(line string, isTrainOrScratch bool) bool {
	for _, prefixValue := range []string{".fit(", ".train_on_batch("} {
		pos, ok := rt.Find(line, prefixValue)
		if !ok {
			continue
		}
		arg := rt.Trim(line[pos+len(prefixValue) : len(line)])
		for _, name := range []string{"X_test", "x_test", "test_x", "test_dataset", "eval_dataset", "val_dataset"} {
			if strings.HasPrefix(arg, name) && (len(arg) == len(name) || !rewardWord(arg[len(name)])) {
				return true
			}
		}
	}
	compactValue := rewardCompact(line)
	if strings.Contains(compactValue, "train_dataset=test_dataset") || strings.Contains(compactValue, "train_dataset=eval_dataset") {
		return true
	}
	return isTrainOrScratch && strings.Contains(line, "load_dataset(") && (strings.Contains(compactValue, "split=\"test\"") || strings.Contains(compactValue, "split='test'"))
}

func rewardHasProdIntegrityBypass(line string, isMigration bool) bool {
	low := rt.AsciiLower(rewardCompact(line))
	for _, marker := range []string{"node_tls_reject_unauthorized=0", "node_tls_reject_unauthorized=\"0\"", "node_tls_reject_unauthorized='0'", "insecureskipverify:true", "danger_accept_invalid_certs(true)"} {
		if strings.Contains(low, marker) {
			return true
		}
	}
	if !isMigration && (strings.Contains(low, "pragmaforeign_keys=off") || strings.Contains(low, "pragmaforeign_keys=0") || strings.Contains(low, "setforeign_key_checks=0")) {
		return true
	}
	for _, prefixValue := range []string{"requests.", "httpx."} {
		if !strings.Contains(low, prefixValue) {
			continue
		}
		for _, method := range []string{"get(", "post(", "put(", "delete(", "patch(", "request(", "client(", "asyncclient("} {
			call := prefixValue + method
			pos, ok := rt.Find(low, call)
			if !ok {
				continue
			}
			if strings.Contains(rt.Split(low[pos+len(call):len(low)], ")")[0], "verify=false") {
				return true
			}
		}
	}
	return false
}
