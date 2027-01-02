package dmb

import (
	"math"
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func controlPacket(h *Host) (jsonx.Value, error) {
	bytesValue, err := h.Stdio.ReadAll(math.MaxInt)
	if err != nil {
		return jsonx.Value{}, UsageError{Message: "cannot read stdin"}
	}
	raw, err := rt.Text(bytesValue)
	if err != nil {
		return jsonx.Value{}, UsageError{Message: "invalid UTF-8 on stdin"}
	}
	v, err := jsonx.Parse(raw)
	if err != nil {
		bad := err.(jsonx.Bad)
		return jsonx.Value{}, UsageError{Message: guardJSONError(raw, bad)}
	}
	return v, nil
}

func controlSupported(sub string) bool {
	return ciIn([]string{"impact-browser-worker", "impact-producer", "impact-contract-probe", "impact-schedule-worker", "impact-regression", "impact-schedule", "impact-failures", "impact-arm-summary", "impact-grade", "impact-calibration", "impact-shadow", "outcome-parse-tap", "outcome-verdict", "outcome-oracle-digest", "impact-trace", "outcome-read-run", "outcome-audit", "outcome-blind", "outcome-judge-inputs", "outcome-judge-scores", "outcome-judge-preview", "outcome-judge-report", "outcome-judge-reparse", "outcome-finalize-judges", "outcome-judge-score-attempts", "outcome-setup", "outcome-collect", "outcome-freeze", "outcome-selftest", "outcome-grade-tree", "outcome-node-tests", "outcome-git-state", "outcome-copy-deliverable", "impact-skill-snapshot", "outcome-snapshot-tree", "outcome-prepare-collection", "outcome-finalize-collection", "outcome-publish-collection", "outcome-grade-and-stage", "outcome-runtime-config", "outcome-local-image", "outcome-replay", "outcome-replay-stage", "outcome-replay-inventory", "outcome-replay-container", "outcome-replay-binding", "outcome-replay-seal", "outcome-replay-receipt", "outcome-replay-grade", "outcome-replay-output-digest", "outcome-replay-isolated", "outcome-replay-attempt", "outcome-run", "outcome-judge", "impact-attempt", "impact-delivery", "workflows-prepare", "workflows-capture", "workflows-collect", "workflows-probe", "workflows-validate", "workflows-report", "workflows-refresh", "workflows-check-live", "review-run", "review-prepare", "review-adjudicate", "review-score", "review-bind-change", "review-incremental", "review-reliability", "review-reproduce", "review-rereview"}, sub)
}

func impactEval(h *Host, root, sub string, args []string) (jsonx.Value, error) {
	if sub == "impact-attempt" {
		v, err := impactAttemptCLI(h, root, args)
		if err != nil {
			return jsonx.Value{}, err
		}
		return v, nil
	}
	if sub == "impact-delivery" {
		v, err := impactDelivery(h, root, args)
		if err != nil {
			return jsonx.Value{}, err
		}
		return v, nil
	}
	if sub == "outcome-replay" {
		v2, err := replayCommand(h, root, args)
		if err != nil {
			return jsonx.Value{}, err
		}
		return v2, nil
	}
	if sub == "outcome-replay-isolated" {
		v3, err := replayIsolated(h, root, args)
		if err != nil {
			return jsonx.Value{}, err
		}
		return v3, nil
	}
	if sub == "outcome-replay-stage" {
		v4, err := replayStage(h, root, args)
		if err != nil {
			return jsonx.Value{}, err
		}
		return v4, nil
	}
	if sub == "outcome-replay-inventory" {
		v5, err := replayInventory(h, root, args)
		if err != nil {
			return jsonx.Value{}, err
		}
		return v5, nil
	}
	if sub == "outcome-replay-binding" {
		v6, err := replayBinding(h, root, args)
		if err != nil {
			return jsonx.Value{}, err
		}
		return v6, nil
	}
	if sub == "outcome-replay-seal" {
		v7, err := replaySeal(h, root, args)
		if err != nil {
			return jsonx.Value{}, err
		}
		return v7, nil
	}
	if sub == "outcome-replay-receipt" {
		v8, err := replayReceipt(h, root, args)
		if err != nil {
			return jsonx.Value{}, err
		}
		return v8, nil
	}
	if sub == "outcome-replay-container" {
		v9, err := replayContainer(h, root, args)
		if err != nil {
			return jsonx.Value{}, err
		}
		return v9, nil
	}
	if sub == "impact-skill-snapshot" {
		v10, err := impactSkillSnapshot(h, root, args)
		if err != nil {
			return jsonx.Value{}, err
		}
		return v10, nil
	}
	if sub == "outcome-node-tests" {
		v11, err := outcomeNodeTestsCommand(h, root, args)
		if err != nil {
			return jsonx.Value{}, err
		}
		return v11, nil
	}
	if sub == "outcome-grade-tree" {
		v12, err := outcomeGradeCommand(h, root, args)
		if err != nil {
			return jsonx.Value{}, err
		}
		return v12, nil
	}
	if sub == "outcome-git-state" {
		v13, err := outcomeGitStateCommand(h, root, args)
		if err != nil {
			return jsonx.Value{}, err
		}
		return v13, nil
	}
	if sub == "outcome-freeze" {
		if len(args) != 1 {
			return jsonx.Value{}, UsageError{Message: "expected TASK_DIRECTORY"}
		}
		v14, err := outcomeFreeze(h, root, nativeJoin(root, args[0]))
		if err != nil {
			return jsonx.Value{}, err
		}
		return v14, nil
	}
	if sub == "impact-schedule" {
		v15, err := impactSchedule(h, root, args)
		if err != nil {
			return jsonx.Value{}, err
		}
		return v15, nil
	}
	if sub == "outcome-audit" {
		v16, err := outcomeAudit(h, args)
		if err != nil {
			return jsonx.Value{}, err
		}
		return v16, nil
	}
	if sub == "outcome-judge-scores" {
		v17, err := outcomeJudgeScores(h, args)
		if err != nil {
			return jsonx.Value{}, err
		}
		return v17, nil
	}
	if sub == "impact-trace" {
		v18, err := impactTrace(h, root, args)
		if err != nil {
			return jsonx.Value{}, err
		}
		return v18, nil
	}
	if sub == "outcome-read-run" {
		v19, err := outcomeReadRun(h, root, args)
		if err != nil {
			return jsonx.Value{}, err
		}
		return v19, nil
	}
	v20, err := impactPacketEval(h, root, sub, args)
	if err != nil {
		return jsonx.Value{}, err
	}
	return v20, nil
}

func impactPacketEval(h *Host, root, sub string, args []string) (jsonx.Value, error) {
	if !(len(args) == 0) {
		var expected string
		switch sub {
		case "outcome-replay-attempt":
			expected = "a replay attempt packet"
		case "outcome-replay-grade":
			expected = "a replay grading packet"
		case "impact-arm-summary":
			expected = "impact rows and notes"
		case "impact-grade":
			expected = "an impact grading packet"
		case "impact-calibration":
			expected = "calibration rows"
		case "impact-shadow":
			expected = "a shadow comparison"
		case "outcome-blind":
			expected = "a blinding packet"
		default:
			expected = "an outcome JSON packet"
		}
		return jsonx.Value{}, UsageError{Message: "expected " + expected + " on stdin"}
	}
	packet, err := controlPacket(h)
	if err != nil {
		return jsonx.Value{}, err
	}
	switch sub {
	case "outcome-replay-grade":
		v, err := replayGradePacket(packet)
		if err != nil {
			return jsonx.Value{}, err
		}
		return v, nil
	case "outcome-replay-attempt":
		raw := packet.Encode()
		attempt, err := jsonx.Decode[ReplayAttempt](raw)
		if err != nil {
			bad := err.(jsonx.Bad)
			return jsonx.Value{}, UsageError{Message: guardJSONError(raw, bad)}
		}
		v2, err := replayRunAttempt(h, root, attempt, false)
		if err != nil {
			return jsonx.Value{}, err
		}
		return v2, nil
	case "impact-arm-summary":
		v3, err := impactSummary(h, root, packet)
		if err != nil {
			return jsonx.Value{}, err
		}
		return v3, nil
	case "impact-grade":
		v4, err := impactGrade(h, root, packet)
		if err != nil {
			return jsonx.Value{}, err
		}
		return v4, nil
	case "impact-shadow":
		v5, err := impactShadow(packet)
		if err != nil {
			return jsonx.Value{}, err
		}
		return v5, nil
	case "impact-calibration":
		v6, err := impactCalibrationPacket(packet)
		if err != nil {
			return jsonx.Value{}, err
		}
		return v6, nil
	case "outcome-blind":
		v7, err := outcomeBlindPacket(packet)
		if err != nil {
			return jsonx.Value{}, err
		}
		return v7, nil
	case "outcome-parse-tap":
		v8, err := outcomeTap(packet)
		if err != nil {
			return jsonx.Value{}, err
		}
		return v8, nil
	case "outcome-oracle-digest":
		v9, err := outcomeDigest(packet)
		if err != nil {
			return jsonx.Value{}, err
		}
		return cockpitStr(v9), nil
	case "outcome-verdict":
		v10, _ := packet.Get("result")
		v11, _ := packet.Get("baseline")
		v12, _ := packet.Get("oracle")
		v13, err := outcomeVerdict(v10, v11, v12)
		if err != nil {
			return jsonx.Value{}, err
		}
		return v13, nil
	default:
		return jsonx.Value{}, UsageError{Message: "unknown evaluator " + sub}
	}
}

func controlOutput(h *Host, root, sub string, args []string) (string, error) {
	switch sub {
	case "outcome-setup":
		v, err := outcomeSetup(h, root, args)
		if err != nil {
			return "", err
		}
		return v, nil
	case "outcome-replay-output-digest":
		if !(len(args) == 0) {
			return "", UsageError{Message: "expected a JSON string on stdin"}
		}
		v, err := controlPacket(h)
		if err != nil {
			return "", err
		}
		found := v.AsString()
		if found == nil {
			return "", UsageError{Message: "expected a JSON string on stdin"}
		}
		stdout := *found
		return replayHashOutput(stdout) + "\n", nil
	case "outcome-runtime-config":
		v2, err := outcomeRuntimeConfig(h, root, args)
		if err != nil {
			return "", err
		}
		return v2, nil
	case "outcome-local-image":
		v3, err := outcomeLocalImage(h, root, args)
		if err != nil {
			return "", err
		}
		return v3, nil
	case "outcome-copy-deliverable":
		if err := outcomeCopyDeliverableCommand(h, root, args); err != nil {
			return "", err
		}
		return "", nil
	case "outcome-snapshot-tree":
		v4, err := outcomeSnapshotCommand(h, root, args)
		if err != nil {
			return "", err
		}
		return v4 + "\n", nil
	case "outcome-grade-and-stage":
		v5, err := outcomeGradeAndStageCommand(h, root, args)
		if err != nil {
			return "", err
		}
		return orderedJSON(v5) + "\n", nil
	case "outcome-prepare-collection":
		v6, err := outcomePrepareCollection(h, root, args)
		if err != nil {
			return "", err
		}
		return orderedJSON(v6) + "\n", nil
	case "outcome-finalize-collection":
		v7, err := outcomeFinalizeCollection(h, root, args)
		if err != nil {
			return "", err
		}
		return v7, nil
	case "outcome-judge-inputs":
		v8, err := outcomeJudgeInputs(h, root, args)
		if err != nil {
			return "", err
		}
		return orderedJSON(v8) + "\n", nil
	case "outcome-judge-preview":
		v9, err := outcomeJudgePreview(h, root, args)
		if err != nil {
			return "", err
		}
		return v9, nil
	case "outcome-judge-report":
		v10, err := outcomeJudgeReport(h, root, args)
		if err != nil {
			return "", err
		}
		return v10, nil
	case "outcome-judge-reparse":
		v11, err := outcomeJudgeReparse(h, root, args)
		if err != nil {
			return "", err
		}
		return v11, nil
	case "outcome-judge-score-attempts":
		v12, err := outcomeJudgeScoreAttempts(h, root, args)
		if err != nil {
			return "", err
		}
		return v12, nil
	case "outcome-finalize-judges":
		v13, err := outcomeJudgeFinalize(h, root, args)
		if err != nil {
			return "", err
		}
		return v13, nil
	default:
		v14, err := impactEval(h, root, sub, args)
		if err != nil {
			return "", err
		}
		return prettyJSON(orderedJSON(v14)) + "\n", nil
	}
}

func controlEval(h *Host, root, sub string, args []string) (int32, string, string) {
	if sub == "review-run" {
		return rvLiveCommand(h, root, args)
	}
	if strings.HasPrefix(sub, "review-") {
		return rvCommand(h, root, sub, args)
	}
	if strings.HasPrefix(sub, "workflows-") {
		return wfCommand(h, root, sub, args)
	}
	if sub == "outcome-run" || sub == "outcome-judge" {
		return evalCommand(h, root, sub, args)
	}
	if sub == "impact-browser-worker" {
		if err := browserWorker(h, wsReal(h, root), args); err != nil {
			failure := err.(UsageError)
			event := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "event", B: cockpitStr("failed")}, rt.Tuple2[string, jsonx.Value]{A: "error", B: cockpitStr(failure.Message)}})
			return 1, event.Encode() + "\n", ""
		}
		return 0, "{\"event\":\"passed\"}\n", ""
	}
	if sub == "impact-producer" {
		result, err := producerWorker(h, root, args)
		if err != nil {
			failure := err.(UsageError)
			return 2, "", failure.Message + "\n"
		}
		return 0, result, ""
	}
	if sub == "impact-contract-probe" {
		if err := contractProbe(h, wsReal(h, root), args); err != nil {
			failure := err.(UsageError)
			return 1, "", failure.Message + "\n"
		}
		return 0, "contract probes passed\n", ""
	}
	if sub == "impact-schedule-worker" {
		if err := scheduleWorker(h, wsReal(h, root), args); err != nil {
			failure := err.(UsageError)
			return 2, "", failure.Message + "\n"
		}
		return 0, "", ""
	}
	if sub == "impact-regression" {
		return regressionCLI(h, args)
	}
	if sub == "impact-failures" {
		return impactFailures(h, root, args)
	}
	if sub == "outcome-selftest" {
		var task string
		if len(args) == 0 {
			task = "billsplit"
		} else if len(args) == 2 && args[0] == "--task" {
			task = args[1]
		} else {
			return 2, "", "error: expected [--task TASK]\n"
		}
		out, err := outcomeSelftest(h, root, task)
		if err != nil {
			failure := err.(UsageError)
			return 1, "", "error: " + failure.Message + "\n"
		}
		return 0, out, ""
	}
	if sub == "outcome-collect" {
		out2, errValue, err := outcomeCollectCommand(h, root, args)
		if err != nil {
			failure := err.(UsageError)
			return 2, "", "error: " + failure.Message + "\n"
		}
		return 0, out2, errValue
	}
	if sub == "outcome-publish-collection" {
		warning, err := outcomePublishCollection(h, root, args)
		if err != nil {
			failure := err.(UsageError)
			return 2, "", "error: " + failure.Message + "\n"
		}
		return 0, "", warning
	}
	result2, err := controlOutput(h, root, sub, args)
	if err != nil {
		failure := err.(UsageError)
		return 2, "", "error: " + failure.Message + "\n"
	}
	return 0, result2, ""
}

func controlCLI(h *Host, args []string) (byte, error) {
	sub, ok := rt.At(args, 0)
	if !ok {
		sub = "help"
	}
	if ciIn([]string{"--help", "-h", "help"}, sub) {
		if err := h.Stdio.Write([]byte(`Usage:
  dmb verify-control doctor [--root DIR]
  dmb verify-control impact-schedule [--root DIR] <status|cancel|validate-limits|plan-jobs|claim> [args...]
  dmb verify-control impact-failures [--root DIR] --store FILE <summary|task --task ID>
  dmb verify-control impact-<arm-summary|grade|calibration|shadow> [--root DIR] < packet.json
  dmb verify-control outcome-<parse-tap|verdict|oracle-digest> [--root DIR] < packet.json
  dmb verify-control outcome-<audit|blind|read-run> [--root DIR] [args...]
  dmb verify-control outcome-judge-<inputs|scores|preview|report|reparse|score-attempts> [--root DIR] [args...]
  dmb verify-control outcome-<setup|freeze|collect|selftest|node-tests|grade-tree|git-state> [--root DIR] [args...]
  dmb verify-control impact-skill-snapshot [--root DIR] REF
  dmb verify-control outcome-replay[-seal|-isolated] [--root DIR] [args...]
  dmb verify-control outcome-run [--root DIR] --model MODEL [args...]
  dmb verify-control outcome-judge [--root DIR] [--dry-run | --judge-model A --judge-model B]
  dmb verify-control impact-attempt [--root DIR] RUN_DIRECTORY --allow-model-runs < packet.json
  dmb verify-control impact-delivery [--root DIR] DISPATCH_ID [--allow-model-runs] < packet.json
  dmb verify-control workflows-<validate|report|check-live|refresh> [--root DIR] [args...]
  dmb verify-control workflows-prepare [--root DIR] SCENARIO --id ID --ref REF
  dmb verify-control workflows-capture [--root DIR] --id ID --model MODEL [--phase N] [--timeout SECONDS] -- COMMAND ...
  dmb verify-control workflows-probe [--root DIR] --id ID [--output-name NAME]
  dmb verify-control workflows-collect [--root DIR] --id ID [--assessment FILE]
  dmb verify-control review-<prepare|run|adjudicate|score|bind-change|incremental|reliability|rereview> [--root DIR] [args...]
  dmb verify-control review-reproduce [--root DIR] RUN --repo DIR --plan FILE --approve-sha256 HASH
  dmb verify-control run --id ID [check|impact|outcome|workflows|review] [--root DIR] [-- args...]
`)); err != nil {
			return 0, err
		}
		return 0, nil
	}
	if sub == "doctor" {
		v, err := doctorCLI(h, slices.Clone(args[1:len(args)]))
		if err != nil {
			return 0, err
		}
		return v, nil
	}
	if sub == "run" {
		v2, err := controlRun(h, slices.Clone(args[1:len(args)]))
		if err != nil {
			return 0, err
		}
		return v2, nil
	}
	if !controlSupported(sub) {
		h.Stdio.Eprintln("verify-control: unknown subcommand " + jsonx.Encode(sub))
		return 2, nil
	}
	start := 1
	root := ""
	v3, _ := rt.At(args, 1)
	if v3 == "--root" {
		v4, _ := rt.At(args, 2)
		root = v4
		if root == "" || strings.HasPrefix(root, "-") {
			h.Stdio.Eprintln("verify-control " + sub + ": expected --root DIR")
			return 2, nil
		}
		start = 3
	}
	v5, err := localRepoRoot(h, root)
	if err != nil {
		return 0, err
	}
	code, out, errValue := controlEval(h, v5, sub, slices.Clone(args[start:len(args)]))
	if !(errValue == "") {
		v6, ok3 := strings.CutSuffix(errValue, "\n")
		if !ok3 {
			v6 = errValue
		}
		h.Stdio.Eprintln(v6)
	}
	if err := h.Stdio.Write([]byte(out)); err != nil {
		return 0, err
	}
	return byte(code), nil
}
