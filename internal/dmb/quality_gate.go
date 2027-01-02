package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type CqGateVerdict struct {
	Passed             bool               `json:"passed"`
	Block              bool               `json:"block"`
	Verdict            string             `json:"verdict"`
	Status             string             `json:"status"`
	Reason             string             `json:"reason"`
	StagedChecked      bool               `json:"staged_checked"`
	CodeTreeSha        string             `json:"code_tree_sha"`
	ReceiptFresh       bool               `json:"receipt_fresh"`
	AcksTampered       bool               `json:"acks_tampered"`
	NewTrivialWrappers []CqFunction       `json:"new_trivial_wrappers"`
	UnackedRegressions []CqFunctionChange `json:"unacked_regressions"`
	UnackedOutliers    []CqFunction       `json:"unacked_outliers"`
	// The Rust wire format stores either a function change or a new function without a tag.
	StaleAcks []jsonx.Value `json:"stale_acks"`
	Acked     []CqAckEntry  `json:"acked"`
	Diff      *CqDiffReport `json:"diff,omitempty"`
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *CqGateVerdict) SetDefaults() {
	v.Passed = true
	v.ReceiptFresh = true
}

type CqHookCheckResult struct {
	Block   bool   `json:"block,required"`
	Reason  string `json:"reason,required"`
	Status  string `json:"status,required"`
	Verdict string `json:"verdict,required"`
}

func cqAckCovers(saved, current CqDiffMetricValues) bool {
	return current.Cognitive <= saved.Cognitive && current.Cyclomatic <= saved.Cyclomatic && current.Nesting <= saved.Nesting && current.Npath <= saved.Npath && current.Exits <= saved.Exits
}

func cqReceiptIssue(h *Host, root, sha string, staged bool) string {
	receipt, tampered := cqLoadReceipt(h, root)
	if tampered {
		return "Anti-tamper: `.scratch/code-quality/receipt.json` failed integrity verification."
	}
	if receipt == nil {
		return "Missing fresh code-quality receipt for changed production functions."
	}
	if receipt.CodeTreeSha != sha {
		var kind string
		if staged {
			kind = "staged index"
		} else {
			kind = "working tree"
		}
		return "Stale code-quality receipt: production code in " + kind + " changed after the last `dmb gate quality` run."
	}
	return ""
}

func cqGateReason(v CqGateVerdict, issue string) string {
	lines := []string{"deepmodebot code-quality gate blocked:"}
	var flag string
	if v.StagedChecked {
		flag = " --staged"
	} else {
		flag = ""
	}
	if v.AcksTampered {
		lines = append(lines, "- Anti-tamper: `.scratch/code-quality/acks.json` failed integrity verification. Re-record justifications via `dmb gate quality ack`.")
	}
	for i := range min(5, len(v.NewTrivialWrappers)) {
		f := v.NewTrivialWrappers[i]
		lines = append(lines, "- Hard block (anti-gaming trivial wrapper): `"+cqKey(f)+"` ("+f.File+":"+strconv.Itoa(f.Line)+") is a pass-through forwarding wrapper. Inline it or replace with cohesive logic (cannot be acknowledged).")
	}
	sample := ""
	for i := range min(5, len(v.UnackedRegressions)) {
		item := v.UnackedRegressions[i]
		if sample == "" {
			sample = item.Key
		}
		var parts []string
		for _, c := range item.Changes {
			parts = append(parts, c.Metric+" "+cqFmtInt(c.Before)+"->"+cqFmtInt(c.After))
		}
		deltas := strings.Join(parts, ", ")
		lines = append(lines, "- Unacked regression: `"+item.Key+"` ("+item.File+":"+strconv.Itoa(item.Line)+"): "+deltas)
	}
	for i := range min(5, len(v.UnackedOutliers)) {
		f := v.UnackedOutliers[i]
		key := cqKey(f)
		if sample == "" {
			sample = key
		}
		lines = append(lines, "- Unacked severe outlier: `"+key+"` ("+f.File+":"+strconv.Itoa(f.Line)+"): cognitive="+strconv.Itoa(f.Cognitive)+", cyclomatic="+strconv.Itoa(f.Cyclomatic)+", nesting="+strconv.Itoa(f.Nesting)+", lines="+strconv.Itoa(f.Lines))
	}
	for i := range min(5, len(v.StaleAcks)) {
		var item jsonx.Value = v.StaleAcks[i]
		v2, _ := item.Get("file")
		file := rt.Or(v2.AsString(), "")
		v3, _ := item.Get("name")
		name := rt.Or(v3.AsString(), "")
		v4, _ := item.Get("line")
		line := rt.Or(v4.AsInt(), 0)
		v5, _ := item.Get("key")
		key := rt.Or(v5.AsString(), file+"::"+name)
		if sample == "" {
			sample = key
		}
		lines = append(lines, "- Stale ack (function worsened after acknowledgement): `"+key+"` ("+file+":"+strconv.Itoa(line)+")")
	}
	if !(issue == "") {
		lines = append(lines, "- "+issue)
	}
	if !(sample == "") {
		lines = append(lines, "Fix: Simplify the hotspot(s) and re-run `dmb gate quality diff --root ."+flag+"`, OR justify an irreducible tradeoff via `dmb gate quality ack --root ."+flag+" --fn \""+sample+"\" --reason \"<concrete tradeoff>\"`.")
	} else if !(issue == "") {
		lines = append(lines, "Fix: Run `dmb gate quality diff --root ."+flag+"` and inspect the complexity delta before continuing.")
	}
	return strings.Join(lines, "\n")
}

func cqGateDecide(v *CqGateVerdict, diff CqDiffReport, acks rt.Map[string, CqAckEntry], issue string) error {
	for _, item := range diff.BlockingWorse {
		v2, v3 := acks.Get(item.Key)
		if result := rt.TryOK(v2, v3, rt.NotFound{}); result.Err == nil {
			if cqAckCovers(result.Value.Metrics, item.Metrics) {
				v.Acked = append(v.Acked, result.Value)
			} else {
				v4, err := jsonx.Parse(jsonx.Encode(item))
				if err != nil {
					return DbError{Message: "invalid regression JSON"}
				}
				v.StaleAcks = append(v.StaleAcks, v4)
			}
		} else {
			v.UnackedRegressions = append(v.UnackedRegressions, rt.Clone(item))
		}
	}
	for _, f := range diff.BlockingOutliers {
		v2, v3 := acks.Get(cqKey(f))
		if result := rt.TryOK(v2, v3, rt.NotFound{}); result.Err == nil {
			if cqAckCovers(result.Value.Metrics, cqDiffMetrics(f)) {
				v.Acked = append(v.Acked, result.Value)
			} else {
				v4, err := jsonx.Parse(jsonx.Encode(f))
				if err != nil {
					return DbError{Message: "invalid outlier JSON"}
				}
				v.StaleAcks = append(v.StaleAcks, v4)
			}
		} else {
			v.UnackedOutliers = append(v.UnackedOutliers, f)
		}
	}
	v.NewTrivialWrappers = slices.Clone(diff.NewTrivialWrappers)
	v.ReceiptFresh = issue == ""
	complexity := !(len(v.UnackedRegressions) == 0) || !(len(v.UnackedOutliers) == 0) || !(len(v.StaleAcks) == 0)
	v.Block = v.AcksTampered || !(len(v.NewTrivialWrappers) == 0) || complexity || !v.ReceiptFresh
	v.Passed = !v.Block
	if v.Block {
		if !(len(v.NewTrivialWrappers) == 0) {
			v.Verdict = "TRIVIAL_WRAPPER_BLOCKED"
		} else if complexity {
			v.Verdict = "UNACKED_COMPLEXITY"
		} else {
			v.Verdict = "RECEIPT_REQUIRED"
		}
		v.Status = "cq blocked (" + rt.AsciiLower(v.Verdict) + ")"
		v.Reason = cqGateReason(*v, issue)
	} else {
		v.Verdict = "CODE_QUALITY_PASSED"
		v.Status = "cq ok"
	}
	return nil
}

func cqGateVerdict(h *Host, opts CqOptions) (CqGateVerdict, error) {
	hook := opts.Cmd == "hook-check"
	if hook && !cqEnabled(h, opts.Root) {
		return CqGateVerdict{Verdict: "CODE_QUALITY_DISABLED", Passed: true, ReceiptFresh: true}, nil
	}
	if len(opts.Explicit) == 0 && !cqIsGit(h, opts.Root) {
		return CqGateVerdict{Verdict: "NOT_GIT_REPO", Passed: true, ReceiptFresh: true}, nil
	}
	staged := opts.Staged || hook && opts.Event == "pre-ship" && len(opts.Explicit) == 0 && cqStagedDiffers(h, opts.Root, opts.IncludeTests)
	diff := cqDiff(h, opts.Root, opts.Base, staged, opts.Explicit, opts.IncludeTests)
	result := CqGateVerdict{StagedChecked: staged, Passed: true, ReceiptFresh: true}
	if len(diff.FilesCompared) == 0 {
		result.Verdict = "NO_CODE_CHANGES"
	} else if !diff.HasFunctionDelta {
		result.Verdict = "NO_FUNCTION_CHANGES"
	} else {
		result.CodeTreeSha = cqTreeSha(h, opts.Root, diff.Base, diff.FilesCompared, staged)
		acks, tampered := cqAcks(h, opts.Root)
		result.AcksTampered = tampered
		var issue string
		if opts.RequireReceipt {
			issue = cqReceiptIssue(h, opts.Root, result.CodeTreeSha, staged)
		} else {
			issue = ""
		}
		if err := cqGateDecide(&result, diff, acks, issue); err != nil {
			return CqGateVerdict{}, err
		}
	}
	result.Diff = new(diff)
	return result, nil
}

func cqGateCLI(h *Host, opts CqOptions) (byte, error) {
	result, err := cqGateVerdict(h, opts)
	if err != nil {
		return 0, err
	}
	v, err := cqGateEmit(h, result, opts.Cmd == "hook-check", opts.JSON)
	if err != nil {
		return 0, err
	}
	return v, nil
}

func cqGateEmit(h *Host, result CqGateVerdict, hook, json bool) (byte, error) {
	if hook {
		payload := CqHookCheckResult{Block: result.Block, Reason: result.Reason, Status: result.Status, Verdict: result.Verdict}
		if err := h.Stdio.Write([]byte(jsonx.Encode(payload) + "\n")); err != nil {
			return 0, err
		}
		return 0, nil
	}
	if json {
		if err := h.Stdio.Write([]byte(prettyJSON(jsonx.Encode(result)) + "\n")); err != nil {
			return 0, err
		}
	} else if result.Block {
		if err := h.Stdio.Write([]byte(result.Reason + "\n")); err != nil {
			return 0, err
		}
	} else {
		var status string
		if result.Status == "" {
			status = "clean"
		} else {
			status = result.Status
		}
		if err := h.Stdio.Write([]byte(result.Verdict + ": " + status + "\n")); err != nil {
			return 0, err
		}
	}
	if result.Passed {
		return 0, nil
	}
	return 1, nil
}
