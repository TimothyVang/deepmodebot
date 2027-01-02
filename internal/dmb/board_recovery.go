package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type GoalIdentity struct {
	FrontmatterSha256 string `json:"frontmatter_sha256"`
	Harness           string `json:"harness"`
	ActiveSprint      *int64 `json:"active_sprint"`
	IsImprove         bool   `json:"is_improve"`
}

type GoalProgress struct {
	Identity            GoalIdentity `json:"identity"`
	RunID               string       `json:"run_id"`
	Args                []string     `json:"args"`
	PID                 uint32       `json:"pid"`
	Phase               string       `json:"phase"`
	UpdatedAt           string       `json:"updated_at"`
	Iteration           int          `json:"iteration"`
	Limit               int          `json:"limit"`
	SpentUsd            float64      `json:"spent_usd"`
	GuardDigest         string       `json:"guard_digest"`
	Escalated           bool         `json:"escalated"`
	OnFallback          bool         `json:"on_fallback"`
	ConsecutiveFailures int          `json:"consecutive_failures"`
	HarnessFailures     int          `json:"harness_failures"`
	Unchanged           int          `json:"unchanged"`
	QuotaWaitedMinutes  float64      `json:"quota_waited_minutes"`
	UnpricedWorker      bool         `json:"unpriced_worker"`
	DeadlineMS          *int64       `json:"deadline_ms,omitempty"`
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *GoalProgress) SetDefaults() {
	v.Identity = GoalIdentity{}
}

func goalActive(h *Host, dir string) bool {
	fd, err := h.Fs.Open(nativeJoin(dir, "run.lock"), sys.OpenWriteOnlyNoFollow)
	if err != nil {
		return false
	}
	defer func() {
		_ = h.Fs.Close(fd)
	}()
	if err := h.Fs.Lock(fd, sys.TryLockExclusive); err != nil {
		failure := err.(sys.IoError)
		return failure.Kind == sys.WouldBlock
	}
	return false
}

func interruptedGoals(h *Host, root string) ([]GoalProgress, string) {
	var loops []GoalProgress
	var lines strings.Builder
	dir := nativeJoin(nativeJoin(root, ".scratch"), "loop")
	var names []string
	v, _ := h.Fs.List(dir)
	for _, entry := range v {
		if entry.Kind == sys.KindDir {
			names = append(names, entry.Name)
		}
	}
	rt.Sort(names)
	for _, name := range names {
		path := nativeJoin(dir, name)
		if goalActive(h, path) {
			continue
		}
		file, err := boardContained(h, root, nativeJoin(path, "run-state.json"))
		if err != nil {
			continue
		}
		raw, err := h.Fs.ReadText(file)
		if err != nil {
			continue
		}
		progress, err := jsonx.Decode[GoalProgress](raw)
		if err != nil {
			continue
		}
		lines.WriteString("Interrupted goal loop " + name + ": " + loopIterations(progress) + ". Continue it with `dmb loop resume`.\n")
		loops = append(loops, progress)
	}
	return loops, lines.String()
}

func recoverBoard(h *Host, command string, args []string) (string, error) {
	ok2 := slices.Contains(args, "--help")
	if !ok2 {
		v, _ := rt.At(args, 0)
		ok2 = v == "-h"
	}
	if ok2 {
		if command == "resume" {
			return "Usage: dmb resume [--root DIR] [--slug S] [--session ID] [--json]", nil
		}
		return "Usage: dmb checkpoint [--root DIR] [--slug S] [--session ID] [--pause] [--reason TEXT] [--base REF] [--staged] [--json]", nil
	}
	root, err := quotaRoot(h, rt.Or(boardOption(args, "--root"), "."))
	if err != nil {
		failure := err.(UsageError)
		return "", DbError{Message: failure.Message}
	}
	slug := boardOption(args, "--slug")
	chosen := boardOption(args, "--session")
	dir := nativeJoin(nativeJoin(root, ".scratch"), "spec-rubric")
	session := boardImplicitSession(h, dir, chosen)
	json := slices.Contains(args, "--json")
	if command == "checkpoint" {
		state, err := boardPause(h, root, slug, new(session), rt.Or(boardOption(args, "--reason"), ""))
		if err != nil {
			return "", err
		}
		if json {
			v2, err := boardJSON(state)
			if err != nil {
				return "", err
			}
			return prettyJSON("{\"board\":" + orderedJSON(v2) + `,"ok":true,"paused":true}`), nil
		}
		return "Paused Spec-to-100 board `" + state.Slug + "` (" + state.PauseReason + "). WIP commits and Stop are unblocked; run `dmb resume` to continue.", nil
	}
	if chosen != nil {
		if _, err := boardAttach(h, root, *chosen, slug); err != nil {
			return "", err
		}
	}
	loops, lines := interruptedGoals(h, root)
	if !json {
		if err := h.Stdio.Write([]byte(lines)); err != nil {
			return "", err
		}
	}
	v2, err := boardResume(h, root, slug, new(session))
	if err != nil {
		return "", err
	}
	result, err := boardJSON(v2)
	if err != nil {
		return "", err
	}
	banner := boardBanner(result)
	if !json {
		return banner, nil
	}
	return prettyJSON("{\"banner\":" + jsonx.Encode(banner) + ",\"board\":" + orderedJSON(result) + ",\"interrupted_loops\":" + jsonx.Encode(loops) + ",\"ok\":true}"), nil
}

func recoverCLI(h *Host, command string, args []string) (byte, error) {
	output, err := recoverBoard(h, command, args)
	if err != nil {
		switch failure := err.(type) {
		case DbError:
			h.Stdio.Eprintln("ERROR: " + failure.Message)
			return 2, nil
		default:
			return 0, err
		}
	}
	if err := h.Stdio.Write([]byte(output + "\n")); err != nil {
		return 0, err
	}
	return 0, nil
}
