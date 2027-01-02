package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type BoardHookResult struct {
	Block         bool    `json:"block"`
	Reason        string  `json:"reason"`
	Status        string  `json:"status"`
	VerifiedFresh *int    `json:"verified_fresh,omitempty"`
	Total         *int    `json:"total,omitempty"`
	Slug          *string `json:"slug,omitempty"`
}

const boardFenceReason string = "Repository edits are fenced while proof verification is active or its lock is unavailable; wait for verification to finish or cancel its owning process. Scratch work remains allowed."

// Probe the same OS lock held by board_lock. The file normally persists between verifications.
func boardVerificationWriteFence(h *Host, root, target string) *string {
	scratch := nativeJoin(root, ".scratch")
	if result := rt.Try(realPath(h, target)); result.Err == nil {
		if result2 := rt.Try(realPath(h, scratch)); result2.Err == nil && (strings.HasPrefix(result.Value, result2.Value+"/") || sys.Target() == sys.Windows && strings.HasPrefix(result.Value, result2.Value+"\\")) {
			return nil
		}
	}
	path := nativeJoin(scratch, "spec-rubric/verification.lock")
	meta, err := h.Fs.Lstat(path)
	if err != nil {
		if failure, ok := err.(sys.IoError); ok && failure.Kind == sys.NotFound {
			return nil
		}
		if _, ok := err.(sys.IoError); ok {
			return new(boardFenceReason)
		}
	}
	canonical, err := boardContained(h, root, path)
	if err != nil {
		return new(boardFenceReason)
	}
	if meta.Kind != sys.KindFile || canonical != path {
		return new(boardFenceReason)
	}
	fd, err := h.Fs.Open(path, sys.OpenReadWriteNoFollow)
	if err != nil {
		return new(boardFenceReason)
	}
	defer func() {
		_ = h.Fs.Close(fd)
	}()
	if err := h.Fs.Lock(fd, sys.TryLockExclusive); err != nil {
		return new(boardFenceReason)
	}
	return nil
}

type BoardWritePath int

const (
	BoardWritePathRubric BoardWritePath = iota
	BoardWritePathScratch
	BoardWritePathOther
)

var boardWritePathNames = [...]string{"Rubric", "Scratch", "Other"}

func (v BoardWritePath) String() string      { return "BoardWritePath." + boardWritePathNames[v] }
func (v BoardWritePath) EnumNames() []string { return boardWritePathNames[:] }

func boardWritePath(h *Host, root, target string) BoardWritePath {
	low := rt.AsciiLower(rt.Replace(rt.Trim(target), "\\", "/"))
	if strings.Contains(low, "/.scratch/spec-rubric/") || strings.HasPrefix(low, ".scratch/spec-rubric/") || low == ".scratch/spec-rubric" || strings.HasSuffix(low, "/.scratch/spec-rubric") {
		return BoardWritePathRubric
	}
	candidate := nativeJoin(root, target)
	resolved, err := realPath(h, candidate)
	if err != nil {
		resolved = candidate
	}
	if found := fenceRelative(root, resolved); found != nil {
		rel := rt.AsciiLower(*found)
		if rel == ".scratch/spec-rubric" || strings.HasPrefix(rel, ".scratch/spec-rubric/") {
			return BoardWritePathRubric
		}
		if rel == ".scratch" || strings.HasPrefix(rel, ".scratch/") {
			return BoardWritePathScratch
		}
	} else if strings.Contains(low, "/.gemini/") && strings.Contains(low, "/brain/") || strings.Contains(low, "/.scratch/") || strings.HasPrefix(low, ".scratch/") {
		return BoardWritePathScratch
	}
	return BoardWritePathOther
}

func boardHookWrite(h *Host, root string, slug *string, session, target string, required bool) BoardHookResult {
	kind := boardWritePath(h, root, target)
	if kind == BoardWritePathRubric {
		return BoardHookResult{
			Block:  true,
			Reason: "deepmodebot spec-rubric anti-tamper blocked direct edits to .scratch/spec-rubric/: use dmb spec init/update/verify/reverify-all instead.",
		}
	}
	if found := boardVerificationWriteFence(h, root, nativeJoin(root, target)); found != nil {
		return BoardHookResult{Block: true, Reason: *found, Status: "verifying"}
	}
	if kind == BoardWritePathScratch {
		return BoardHookResult{}
	}
	if slug != nil {
		// Keep the per-write path independent of proof evaluation and git.
		path, err := boardPath(h, root, *slug)
		if err != nil {
			return BoardHookResult{}
		}
		if fileExists(h, path) {
			return BoardHookResult{Slug: new(*slug)}
		}
	} else if required {
		var flag string
		if session == "" {
			flag = ""
		} else {
			flag = " --session " + session
		}
		var hint string
		if session == "" {
			hint = "task"
		} else {
			hint = "s-" + firstChars(session, 12)
		}
		return BoardHookResult{
			Block:  true,
			Reason: "deepmodebot spec-rubric gate: initialize Spec-to-100 specs BEFORE editing repository files. Run: dmb spec init --root . --slug " + hint + flag + ` --title "<goal>" --spec "S1|<deliverable>|cmd:<verification command>"`,
		}
	}
	return BoardHookResult{}
}

func boardHookFinish(h *Host, root string, slug *string, session string, stop, required bool) (BoardHookResult, error) {
	if slug == nil {
		if !required {
			return BoardHookResult{}, nil
		}
		if !stop {
			return BoardHookResult{
				Block:  true,
				Reason: "deepmodebot spec-rubric gate blocked commit/PR: repository has edits with no Spec-to-100 board. Initialize and verify all specs to 100 via `dmb spec`.",
			}, nil
		}
		var flag string
		if session == "" {
			flag = ""
		} else {
			flag = " --session " + session
		}
		return BoardHookResult{
			Block:  true,
			Reason: "deepmodebot spec-rubric stop gate: repository files were edited without a Spec-to-100 board. Initialize specs and prove every item to 100 via: dmb spec init --root . --slug task" + flag + ` --title "<goal>" --spec "S1|<spec>|cmd:<proof>"`,
		}, nil
	}
	var prefixValue string
	if stop {
		prefixValue = "deepmodebot spec-rubric stop gate"
	} else {
		prefixValue = "deepmodebot spec-rubric gate"
	}
	state, err := boardEvaluate(h, root, *slug, stop)
	if err != nil {
		return BoardHookResult{Block: true, Reason: prefixValue + ": unable to evaluate board `" + *slug + "`"}, nil
	}
	v, err := boardHookVerdict(state, stop, prefixValue)
	if err != nil {
		return BoardHookResult{}, err
	}
	return v, nil
}

func boardHookVerdict(state BoardState, stop bool, prefixValue string) (BoardHookResult, error) {
	progress := strconv.Itoa(state.VerifiedFresh) + "/" + strconv.Itoa(state.Total) + " @100%"
	result := BoardHookResult{VerifiedFresh: new(state.VerifiedFresh), Total: new(state.Total), Slug: new(state.Slug)}
	if state.Paused {
		result.Status = "paused (" + progress + "): " + state.PauseReason
		return result, nil
	}
	if state.Passed || stop {
		result.Status = "specs " + progress
	}
	if !state.Passed {
		var action string
		if stop {
			action = "completion"
		} else {
			action = "commit/PR"
		}
		result.Block = true
		v, err := boardJSON(state)
		if err != nil {
			return BoardHookResult{}, err
		}
		result.Reason = prefixValue + " blocked " + action + ":\n" + boardGap(v)
	}
	return result, nil
}

func boardHook(h *Host, args []string) (string, error) {
	found := boardOption(args, "--event")
	if found == nil {
		return "", DbError{Message: "--event is required"}
	}
	event := *found
	root, err := quotaRoot(h, rt.Or(boardOption(args, "--root"), "."))
	if err != nil {
		return jsonx.Encode(BoardHookResult{}), nil
	}
	session := boardSession(rt.Or(boardOption(args, "--session"), ""))
	slug := boardResolve(h, root, boardOption(args, "--slug"), new(session))
	if slug == nil && !slices.Contains(args, "--strict-session") {
		slug = boardGlobal(h, root)
	}
	required := slices.Contains(args, "--require-board")
	var result BoardHookResult
	switch event {
	case "pre-write":
		result = boardHookWrite(h, root, slug, session, rt.Or(boardOption(args, "--target"), ""), required)
	case "pre-ship", "stop":
		v, err := boardHookFinish(h, root, slug, session, event == "stop", required && slices.Contains(args, "--dirty"))
		if err != nil {
			return "", err
		}
		result = v
	default:
		result = BoardHookResult{Block: true, Reason: "unknown hook event: " + jsonx.Encode(event)}
	}
	return jsonx.Encode(result), nil
}
