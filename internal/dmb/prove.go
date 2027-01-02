package dmb

import (
	"slices"
	"strconv"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type QualitySnapshot struct {
	FilesCompared      int        `json:"files_compared,required"`
	HasFunctionDelta   bool       `json:"has_function_delta,required"`
	BlockingWorse      int        `json:"blocking_worse,required"`
	BlockingOutliers   int        `json:"blocking_outliers,required"`
	NewTrivialWrappers int        `json:"new_trivial_wrappers,required"`
	ReceiptRecorded    bool       `json:"receipt_recorded"`
	Receipt            *CqReceipt `json:"receipt"`
	ReceiptError       *string    `json:"receipt_error"`
	Summary            string     `json:"summary,required"`
}

func qualitySnapshot(h *Host, root string, args []string, write bool) QualitySnapshot {
	staged := slices.Contains(args, "--staged")
	diff := cqDiff(h, root, boardOption(args, "--base"), staged, []string{}, false)
	acks, _ := cqAcks(h, root)
	result := QualitySnapshot{
		FilesCompared:      len(diff.FilesCompared),
		HasFunctionDelta:   diff.HasFunctionDelta,
		BlockingWorse:      len(diff.BlockingWorse),
		BlockingOutliers:   len(diff.BlockingOutliers),
		NewTrivialWrappers: len(diff.NewTrivialWrappers),
		Summary:            cqBrief(diff, acks, false),
	}
	if write {
		v, err := cqRecord(h, root, diff, "diff", staged)
		if err != nil {
			switch failure := err.(type) {
			case DbError:
				result.ReceiptError = new(failure.Message)
				v = nil
			}
		}
		result.Receipt = v
		result.ReceiptRecorded = result.Receipt != nil
	}
	return result
}

func checkpointCLI(h *Host, args []string) (byte, error) {
	found := boardOption(args, "--root")
	if found == nil {
		v, err := realPath(h, ".")
		if err != nil {
			return 0, err
		}
		found = new(v)
	}
	root := *found
	dir := nativeJoin(nativeJoin(root, ".scratch"), "spec-rubric")
	session := boardImplicitSession(h, dir, boardOption(args, "--session"))
	selected := boardResolve(h, root, boardOption(args, "--slug"), new(session))
	var slug *string
	if selected != nil {
		slug = selected
	} else {
		slug = boardResolve(h, root, nil, nil)
	}
	board := "null"
	banner := "No active Spec-to-100 board."
	paused := false
	if slug != nil {
		state, err := func() (*BoardState, error) {
			v2, err := boardEvaluate(h, root, *slug, false)
			if err != nil {
				return nil, err
			}
			return new(v2), nil
		}()
		if err != nil {
			switch err.(type) {
			case DbError:
				state = nil
			}
		}
		if state != nil {
			value, err := boardJSON(*state)
			if err != nil {
				h.Stdio.Eprintln("invalid spec board JSON")
				return 1, nil
			}
			board = orderedJSON(value)
			banner = boardBanner(value)
			paused = state.Paused
		}
	}
	snapshotValue := qualitySnapshot(h, root, args, false)
	if slices.Contains(args, "--json") {
		raw := `{"ok":true,"paused":` + strconv.FormatBool(paused) + ",\"slug\":" + jsonx.Encode(slug) + ",\"banner\":" + jsonx.Encode(banner) + ",\"board\":" + board + ",\"code_quality\":" + jsonx.Encode(snapshotValue) + "}"
		if err := h.Stdio.Write([]byte(prettyJSON(raw) + "\n")); err != nil {
			return 0, err
		}
	} else {
		if err := h.Stdio.Write([]byte(banner + "\n")); err != nil {
			return 0, err
		}
		if paused {
			if err := h.Stdio.Write([]byte("Board state: PAUSED\n")); err != nil {
				return 0, err
			}
		}
		if err := h.Stdio.Write([]byte("Code quality: " + snapshotValue.Summary + "\n")); err != nil {
			return 0, err
		}
	}
	return 0, nil
}

func proveArgs(h *Host, root string, args []string) []string {
	var out []string
	if found := boardOption(args, "--id"); found != nil {
		out = append(out, "verify")
		out = append(out, "--id")
		out = append(out, *found)
	} else {
		out = append(out, "reverify-all")
		out = append(out, "--include-pending")
		if !slices.Contains(args, "--rerun") {
			out = append(out, "--stale-only")
		}
	}
	out = append(out, "--root")
	out = append(out, root)
	if found2 := boardOption(args, "--slug"); found2 != nil {
		out = append(out, "--slug")
		out = append(out, *found2)
	} else {
		dir := nativeJoin(nativeJoin(root, ".scratch"), "spec-rubric")
		explicit := boardOption(args, "--session")
		sid := boardImplicitSession(h, dir, explicit)
		if explicit != nil || sid != "" && boardResolve(h, root, nil, new(sid)) != nil {
			out = append(out, "--session")
			out = append(out, rt.Or(explicit, sid))
		}
	}
	if found3 := boardOption(args, "--timeout"); found3 != nil {
		out = append(out, "--timeout")
		out = append(out, *found3)
	}
	if slices.Contains(args, "--json") {
		out = append(out, "--json")
	}
	return out
}

func proveCLI(h *Host, args []string) (byte, error) {
	ok2 := slices.Contains(args, "--help")
	if !ok2 {
		v, _ := rt.At(args, 0)
		ok2 = v == "-h"
	}
	if ok2 {
		if err := h.Stdio.Write([]byte("Usage: dmb prove [--root DIR] [--slug S] [--session ID] [--id S1] [--rerun] [--timeout N] [--base REF] [--staged] [--json]\n")); err != nil {
			return 0, err
		}
		return 0, nil
	}
	found := boardOption(args, "--root")
	if found == nil {
		v2, err := realPath(h, ".")
		if err != nil {
			return 0, err
		}
		found = new(v2)
	}
	root := *found
	json := slices.Contains(args, "--json")
	code, text, err := specQuery(h, proveArgs(h, root, args))
	if err != nil {
		switch failure := err.(type) {
		case DbError:
			code, text = 2, "ERROR: "+failure.Message
		}
	}
	if !json {
		if code == 2 {
			h.Stdio.Eprintln(text)
		} else if err := h.Stdio.Write([]byte(text + "\n")); err != nil {
			return 0, err
		}
	}
	snapshotValue := qualitySnapshot(h, root, args, true)
	if json {
		var spec string
		if rt.Try(jsonx.Parse(text)).Err == nil {
			spec = text
		} else {
			spec = "null"
		}
		var errorValue string
		if code != 0 && !(rt.Trim(text) == "") {
			errorValue = jsonx.Encode(rt.Trim(text))
		} else {
			errorValue = "null"
		}
		raw := "{\"ok\":" + strconv.FormatBool(code == 0) + ",\"spec_exit\":" + strconv.Itoa(int(code)) + ",\"spec\":" + spec + ",\"spec_error\":" + errorValue + ",\"code_quality\":" + jsonx.Encode(snapshotValue) + "}"
		if err := h.Stdio.Write([]byte(prettyJSON(raw) + "\n")); err != nil {
			return 0, err
		}
		return code, nil
	}
	var status string
	if snapshotValue.ReceiptRecorded {
		status = "receipt refreshed"
	} else {
		status = "no code diff"
	}
	if err := h.Stdio.Write([]byte("Code quality (" + status + "): " + snapshotValue.Summary + "\n")); err != nil {
		return 0, err
	}
	if code == 0 {
		return 0, nil
	}
	return 1, nil
}
