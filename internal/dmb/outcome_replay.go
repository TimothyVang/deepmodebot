package dmb

import (
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type ReplayAttempt struct {
	Candidate       string       `json:"candidate,required"`
	Oracle          string       `json:"oracle,required"`
	Image           string       `json:"image,required"`
	Timeout         int          `json:"timeout,required"`
	Frozen          *jsonx.Value `json:"frozen"`
	CandidateDigest *string      `json:"candidate_digest"`
	OracleDigest    *string      `json:"oracle_digest"`
}

func replayBaseline(request ReplayRequest, oracle jsonx.Value) (ReplayRequest, error) {
	v, err := outcomeDigest(oracle)
	if err != nil {
		return ReplayRequest{}, err
	}
	if v != boardDisplay(oracle, "digest", "") {
		return ReplayRequest{}, UsageError{Message: "frozen oracle digest mismatch"}
	}
	v2, _ := oracle.Get("specs")
	found := ledgerStrMap(v2.Encode())
	if found == nil {
		return ReplayRequest{}, UsageError{Message: "frozen specs: expected text files"}
	}
	specs := *found
	var tests []string
	for _, name := range specs.Keys() {
		tests = append(tests, name)
	}
	if len(tests) == 0 {
		return ReplayRequest{}, UsageError{Message: "explicit baseline test files are required"}
	}
	rt.Sort(tests)
	return ReplayRequest{
		Project: request.Project,
		Oracle:  request.Oracle,
		Image:   request.Image,
		Timeout: request.Timeout,
		Tests:   tests,
		Specs:   specs,
	}, nil
}

func replayCompleted(result jsonx.Value) (OutcomeTap, error) {
	v, _ := result.Get("exit")
	found := v.AsInt64()
	if found == nil {
		return OutcomeTap{}, UsageError{Message: "missing replay exit code"}
	}
	code := *found
	v2, _ := result.Get("stdout")
	found2 := v2.AsString()
	if found2 == nil {
		return OutcomeTap{}, UsageError{Message: "missing replay output"}
	}
	stdout := *found2
	return OutcomeTap{Code: code, Stdout: stdout}, nil
}

func replayRunStaged(h *Host, root string, request ReplayRequest, frozen *jsonx.Value, isolated bool) (jsonx.Value, error) {
	var baseline *ReplayRequest
	if frozen != nil {
		v, err := replayBaseline(request, *frozen)
		if err != nil {
			return jsonx.Value{}, err
		}
		baseline = new(v)
	}
	if _, err := outcomeLocalImage(h, root, []string{request.Image}); err != nil {
		return jsonx.Value{}, err
	}
	run, err := replayExecute(h, root, request)
	if err != nil {
		return jsonx.Value{}, err
	}
	if isolated {
		return run, nil
	}
	timeout := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "timed_out", B: jsonx.Bool(true)}})
	if mcpBool(run, "timed_out") {
		return timeout, nil
	}
	tap, err := replayCompleted(run)
	if err != nil {
		return jsonx.Value{}, err
	}
	result := outcomeParse(tap.Stdout, tap.Code)
	if baseline != nil && frozen != nil {
		original, err := replayExecute(h, root, *baseline)
		if err != nil {
			return jsonx.Value{}, err
		}
		if mcpBool(original, "timed_out") {
			return timeout, nil
		}
		old, err := replayCompleted(original)
		if err != nil {
			return jsonx.Value{}, err
		}
		verdict, err := replayGrade(result, new(rt.Tuple2[jsonx.Value, jsonx.Value]{A: outcomeParse(old.Stdout, old.Code), B: *frozen}))
		if err != nil {
			return jsonx.Value{}, err
		}
		return tourRows([]jsonx.Value{verdict, cockpitStr(tap.Stdout + "\n# replay baseline output\n" + old.Stdout)}), nil
	}
	v, err := replayGrade(result, nil)
	if err != nil {
		return jsonx.Value{}, err
	}
	return tourRows([]jsonx.Value{v, cockpitStr(tap.Stdout)}), nil
}

func replayPrepare(h *Host, root string, attempt ReplayAttempt, isolated bool, owned *[]string) (jsonx.Value, error) {
	if !outcomeImageID(attempt.Image) || attempt.Timeout < 1 || attempt.Timeout > 600 {
		return jsonx.Value{}, UsageError{Message: "a full local image ID and timeout between 1 and 600 are required"}
	}
	v, err := workflowInside(h, root, ".scratch/tmp")
	if err != nil {
		return jsonx.Value{}, err
	}
	if err := f2pMkdir(h, v); err != nil {
		return jsonx.Value{}, err
	}
	nonce, err := installNonce(h)
	if err != nil {
		return jsonx.Value{}, err
	}
	var tests []string
	prefixValue := ".scratch/tmp/replay-" + nonce
	inputs := []rt.Tuple3[string, string, *string]{rt.Tuple3[string, string, *string]{A: "project", B: attempt.Candidate, C: attempt.CandidateDigest}, rt.Tuple3[string, string, *string]{A: "oracle", B: attempt.Oracle, C: attempt.OracleDigest}}
	for _, item := range inputs {
		project := item.A == "project"
		source, err := workflowInside(h, root, item.B)
		if err != nil {
			return jsonx.Value{}, err
		}
		directory := prefixValue + "_" + item.A
		stage, err := replayStagedDirectory(h, root, directory+"/candidate")
		if err != nil {
			return jsonx.Value{}, err
		}
		parent, err := workflowInside(h, root, directory)
		if err != nil {
			return jsonx.Value{}, err
		}
		if err := freezeNewDir(h, parent); err != nil {
			return jsonx.Value{}, err
		}
		*owned = append(*owned, parent)
		files, err := replayStageSnapshot(h, source, stage, project, item.C)
		if err != nil {
			return jsonx.Value{}, err
		}
		if !project {
			for _, name := range files.Keys() {
				if strings.HasSuffix(name, ".mjs") {
					tests = append(tests, ".acceptance/"+name)
				}
			}
		}
	}
	if len(tests) == 0 {
		return jsonx.Value{}, UsageError{Message: "oracle has no .mjs checks"}
	}
	rt.Sort(tests)
	request := ReplayRequest{
		Project: prefixValue + "_project/candidate",
		Oracle:  prefixValue + "_oracle/candidate",
		Image:   attempt.Image,
		Timeout: attempt.Timeout,
		Tests:   tests,
	}
	v2, err := replayRunStaged(h, root, request, attempt.Frozen, isolated)
	if err != nil {
		return jsonx.Value{}, err
	}
	return v2, nil
}

func replayRunAttempt(h *Host, root string, attempt ReplayAttempt, isolated bool) (jsonx.Value, error) {
	var owned []string
	result := rt.Try(replayPrepare(h, root, attempt, isolated, &owned))
	var errorsValue []string
	if result.Err != nil {
		errValue := result.Err.(UsageError)
		errorsValue = append(errorsValue, errValue.Message)
	}
	for !(len(owned) == 0) {
		path, ok := rt.Pop(&owned)
		if !ok {
			break
		}
		if err := h.Fs.RemoveTree(path); err != nil {
			if failure, ok2 := err.(sys.IoError); ok2 && failure.Kind == sys.NotFound {
				continue
			}
			if failure2, ok3 := err.(sys.IoError); ok3 {
				if len(errorsValue) == 0 && result.Err == nil && mcpBool(result.Value, "timed_out") {
					errorsValue = append(errorsValue, "isolated execution timed out")
				}
				errorsValue = append(errorsValue, "could not remove replay stage "+path+": "+gateMapError(failure2.Kind))
			}
		}
	}
	if !(len(errorsValue) == 0) {
		return jsonx.Value{}, UsageError{Message: strings.Join(errorsValue, "; ")}
	}
	if result.Err == nil {
		return result.Value, nil
	}
	errValue2 := result.Err.(UsageError)
	return jsonx.Value{}, errValue2
}

func replayIsolated(h *Host, root string, args []string) (jsonx.Value, error) {
	if len(args) != 4 {
		return jsonx.Value{}, UsageError{Message: "expected CANDIDATE ORACLE IMAGE TIMEOUT"}
	}
	seconds, err := rt.ParseCount(args[3])
	if err != nil {
		return jsonx.Value{}, UsageError{Message: "invalid replay timeout"}
	}
	v, err := replayRunAttempt(h, root, ReplayAttempt{Candidate: args[0], Oracle: args[1], Image: args[2], Timeout: seconds}, true)
	if err != nil {
		return jsonx.Value{}, err
	}
	return v, nil
}
