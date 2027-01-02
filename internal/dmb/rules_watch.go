package dmb

import (
	"encoding/hex"
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type WatchChange struct {
	Kind string `json:"kind,required"`
	Item string `json:"item,required"`
	Sha  string `json:"sha"`
}

type WatchEntry struct {
	Scope       string        `json:"scope,required"`
	Root        string        `json:"root,required"`
	Label       string        `json:"label,required"`
	Changes     []WatchChange `json:"changes"`
	Problem     string        `json:"problem"`
	Initialized bool          `json:"initialized"`
	Files       int           `json:"files"`
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *WatchEntry) SetDefaults() {
	v.Initialized = true
}

type WatchNotice struct {
	Entries     []WatchEntry `json:"entries"`
	Pending     int          `json:"pending"`
	Message     string       `json:"message"`
	AgentNote   string       `json:"agent_note"`
	Status      string       `json:"status"`
	Fingerprint string       `json:"fingerprint"`
	Toasted     *bool        `json:"toasted,omitempty"`
	Orca        *[]string    `json:"orca,omitempty"`
}

func rulesWatchChanges(e WatchEntry, user bool, fingerprint, lines *[]string, result *WatchNotice) {
	for _, c := range e.Changes {
		*fingerprint = append(*fingerprint, e.Root+"|"+c.Kind+"|"+c.Item+"|"+c.Sha)
		if result.Pending < 6 {
			var shown string
			if user {
				shown = "~/" + c.Item
			} else {
				shown = e.Label + ": " + c.Item
			}
			*lines = append(*lines, "  "+padField(c.Kind, 8)+" "+shown)
		}
		result.Pending++
	}
}

func rulesWatchSummary(entries []WatchEntry) WatchNotice {
	result := WatchNotice{Entries: rt.Clone(entries)}
	var lines []string
	var review []string
	var fingerprint []string
	var todo rt.Set[string]
	var missing *int
	for _, e := range entries {
		user := e.Scope == "user"
		if user && !e.Initialized && missing == nil {
			missing = new(e.Files)
		}
		if len(e.Changes) == 0 {
			continue
		}
		var action string
		if user {
			action = "deepmodebot rules review --user"
		} else {
			action = "deepmodebot rules review --root \"" + e.Root + "\""
		}
		if todo.Insert(action) {
			review = append(review, action)
		}
		rulesWatchChanges(e, user, &fingerprint, &lines, &result)
	}
	count := result.Pending
	if count > 0 {
		_ = rt.InsertAt(&lines, 0, strconv.Itoa(count)+" agent rule change(s) you have not approved:")
		if count > 6 {
			lines = append(lines, "  ... and "+strconv.Itoa(count-6)+" more")
		}
		result.Status = "⚠ " + strconv.Itoa(count) + " unapproved agent rule change(s)"
	}
	rt.Sort(fingerprint)
	for _, e2 := range entries {
		if e2.Problem == "" {
			continue
		}
		lines = append(lines, "Rule ledger problem in "+e2.Label+": "+e2.Problem)
		fingerprint = append(fingerprint, "problem|"+e2.Root+"|"+e2.Problem)
		if count == 0 {
			result.Status = "⚠ agent rule ledger problem"
		}
	}
	if missing != nil {
		files := *missing
		lines = append(lines, "Your "+strconv.Itoa(files)+" user-level agent rules (~/.omp, ~/.claude, ~/.codex, ~/.gemini, ~/.agents) are not under review yet, so changes to them go unnoticed.")
		review = append(review, "deepmodebot rules init --user")
		fingerprint = append(fingerprint, "uninitialized")
		if result.Status == "" {
			result.Status = "⚠ user agent rules not reviewed"
		}
	}
	if len(lines) == 0 {
		return result
	}
	if !(len(review) == 0) {
		lines = append(lines, "In your own terminal: "+strings.Join(review, " ; "))
	}
	result.Message = "deepmodebot: " + strings.Join(lines, "\n")
	result.AgentNote = result.Message + "\nAgents never change agent rule files themselves. Tell the user about this notice, and propose rule changes with `dmb rules propose` instead of writing them."
	result.Fingerprint = hex.EncodeToString(rt.SHA256([]byte(strings.Join(fingerprint, "\n"))))
	return result
}

func rulesWatchRender(n WatchNotice, fmtValue string) string {
	if fmtValue == "json" {
		data := jsonx.Encode(n)
		v, err := jsonx.Parse(data)
		if err != nil {
			return prettyJSON(data)
		}
		return prettyJSON(orderedJSON(v))
	}
	if n.Message == "" {
		switch fmtValue {
		case "claude", "agy":
			return ""
		case "omp":
			return "{}"
		default:
			return "deepmodebot rules: nothing pending."
		}
	}
	msg := jsonx.Encode(n.Message)
	note := jsonx.Encode(n.AgentNote)
	switch fmtValue {
	case "claude":
		return `{"hookSpecificOutput":{"additionalContext":` + note + `,"hookEventName":"SessionStart"},"systemMessage":` + msg + "}"
	case "omp":
		return "{\"message\":" + msg + ",\"status\":" + jsonx.Encode(n.Status) + "}"
	case "agy":
		return "{\"systemMessage\":" + note + "}"
	default:
		return n.Message
	}
}

func rulesWatchArgs(args []string, cwd string) []string {
	first, _ := rt.At(args, 0)
	if first == "help" || first == "--help" || first == "-h" {
		return slices.Clone(args)
	}
	for _, arg := range args {
		if arg == "--cwd" || strings.HasPrefix(arg, "--cwd=") {
			return slices.Clone(args)
		}
	}
	out := slices.Clone(args)
	out = append(out, "--cwd")
	out = append(out, cwd)
	return out
}

func rulesWatch(h *Host, args []string) (byte, error) {
	v, err := h.Fs.Resolve(".")
	if err != nil {
		v = "."
	}
	forwarded := rulesWatchArgs(args, v)
	cmd, ok := rt.At(forwarded, 0)
	if !ok {
		cmd = "--cwd"
	}
	if cmd != "check" && cmd != "blocked" && !strings.HasPrefix(cmd, "-") {
		return 0, UsageError{Message: "unknown watch subcommand: " + cmd}
	}
	cwd := rt.Or(boardOption(forwarded, "--cwd"), "")
	if cmd == "blocked" {
		found := boardOption(forwarded, "--reason")
		if found == nil {
			return 0, UsageError{Message: "blocked requires --reason"}
		}
		reason := *found
		rulesNotifyBlocked(h, reason, cwd)
		return 0, nil
	}
	fmtValue := rt.Or(boardOption(forwarded, "--format"), "text")
	switch fmtValue {
	case "text", "json", "claude", "omp", "agy":
	default:
		return 0, UsageError{Message: "unknown format: " + fmtValue}
	}
	var channels []string
	for _, raw := range rt.Split(rt.Or(boardOption(forwarded, "--notify"), ""), ",") {
		ch := rt.Trim(raw)
		if ch == "" || slices.Contains(channels, ch) {
			continue
		}
		if ch != "toast" && ch != "orca" {
			return 0, UsageError{Message: "unknown channel(s): " + ch}
		}
		channels = append(channels, ch)
	}
	rt.Sort(channels)
	out := rulesWatchRender(rulesWatchCheck(h, cwd, channels), fmtValue)
	if !(out == "") {
		_ = h.Stdio.Write([]byte(out + "\n"))
	}
	return 0, nil
}

func rulesWatchNotice(h *Host, cwd, fmtValue string) *string {
	notice := rulesWatchCheck(h, cwd, []string{})
	if notice.Message == "" {
		return nil
	}
	return new(rulesWatchRender(notice, fmtValue))
}
