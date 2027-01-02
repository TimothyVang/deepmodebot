package dmb

import (
	"encoding/hex"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

// Runner summaries have strict precedence. A failed Rust suite cannot be
// rescued by TAP or unittest output later in the same log.
func boardRustResult(line string, rust Pattern, seenRust, passedRust *bool) bool {
	if strings.HasPrefix(line, "test result: ") {
		if found := findRule(rust, line, 0); found != nil {
			*seenRust = true
			if found.Groups[1] != "ok" || found.Groups[3] != "0" || found.Groups[4] != "0" {
				return false
			}
			v, _ := rt.ParseCount(found.Groups[2])
			if v > 0 {
				*passedRust = true
			}
		}
	}
	return true
}

func boardTapResult(counts rt.Map[string, int], repeated bool) bool {
	total, _ := counts.Get("tests")
	ok3 := repeated || total == 0
	if !ok3 {
		v, _ := counts.Get("pass")
		ok3 = v != total
	}
	if ok3 {
		return false
	}
	for _, key := range []string{"fail", "skipped", "cancelled", "todo"} {
		v2, ok4 := counts.Get(key)
		if !ok4 {
			v2 = 1
		}
		if v2 != 0 {
			return false
		}
	}
	return true
}

func boardTestOutputPassed(output string) bool {
	rust := compileRule(`^test result: (ok|FAILED)\. (\d+) passed; (\d+) failed; (\d+) ignored;`)
	tap := compileRule("^# (tests|pass|fail|skipped|cancelled|todo) (\\d+)\\s*$")
	python := compileRule(`^Ran (\d+) tests? in [^\r\n]+\r?$`)
	seenRust := false
	passedRust := false
	var counts rt.Map[string, int]
	repeated := false
	runs := 0
	executed := false
	ok := false
	for _, line := range rt.Lines(output) {
		if !boardRustResult(line, rust, &seenRust, &passedRust) {
			return false
		}
		if seenRust {
			continue
		}
		if strings.HasPrefix(line, "# ") {
			if found := findRule(tap, line, 0); found != nil {
				if counts.Has(found.Groups[1]) {
					repeated = true
				}
				v2 := found.Groups[1]
				v, _ := rt.ParseCount(found.Groups[2])
				counts.Insert(v2, v)
			}
		}
		if strings.HasPrefix(line, "Ran ") {
			if found := findRule(python, line, 0); found != nil {
				runs++
				v, _ := rt.ParseCount(found.Groups[1])
				executed = v > 0
			}
		}
		if rt.Trim(line) == "OK" {
			ok = true
		}
	}
	if seenRust {
		return passedRust
	}
	if !(counts.Len() == 0) {
		return boardTapResult(counts, repeated)
	}
	return runs == 1 && executed && ok && !strings.Contains(output, "skipped=") && !strings.Contains(output, "FAILED")
}

func boardEvidence(h *Host, root string, kind, command string, timeout int, cache BoardCache) (int32, string) {
	if kind != "cmd" && kind != "test" || rt.Try(boardValidateCmd(command)).Err != nil {
		return 1, "missing or invalid independent subcheck proof"
	}
	var code int32
	var output string
	if cache.Cached {
		pair, ok := cache.Results.Get(command)
		v, v2 := pair.A, pair.B
		if !ok {
			return 1, "proof absent from bounded execution plan"
		}
		code, output = v, v2
	} else {
		code, output = boardProcess(h, root, command, timeout)
	}
	if code == 0 && kind == "test" && !boardTestOutputPassed(output) {
		return 1, "test proof has missing, skipped, failed, or zero executed tests\n" + output
	}
	return code, output
}

type BoardEvidence struct {
	Cmd          string `json:"cmd,required"`
	ID           string `json:"id,required"`
	Kind         string `json:"kind,required"`
	OutputSha256 string `json:"output_sha256,required"`
}

func boardSubchecks(h *Host, root string, row BoardSpec, checks *[]BoardCheck, timeout int, cache BoardCache) (string, error) {
	for i := range len(*checks) {
		(*checks)[i].Passed = false
	}
	var commands rt.Set[string]
	commands.Insert(row.ProofCmd)
	var evidence []BoardEvidence
	for i := range len(*checks) {
		if commands.Has((*checks)[i].ProofCmd) {
			return "", DbError{Message: "duplicate proof for subcheck " + (*checks)[i].ID}
		}
		commands.Insert((*checks)[i].ProofCmd)
		code, output := boardEvidence(h, root, (*checks)[i].ProofKind, (*checks)[i].ProofCmd, timeout, cache)
		if code != 0 {
			return "", DbError{Message: "subcheck " + (*checks)[i].ID + " failed: " + output}
		}
		(*checks)[i].Passed = true
		evidence = append(evidence, BoardEvidence{
			Cmd:          (*checks)[i].ProofCmd,
			ID:           (*checks)[i].ID,
			Kind:         (*checks)[i].ProofKind,
			OutputSha256: hex.EncodeToString(rt.SHA256([]byte(output))),
		})
	}
	return jsonx.Encode(evidence), nil
}
