package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

const learnShowMax int = 3

type LearnNote struct {
	Session string  `json:"session,required"`
	At      string  `json:"at,required"`
	Shown   []int64 `json:"shown,required"`
	Wrong   bool    `json:"wrong,required"`
}

// How well a lesson fits a prompt. A whole phrase counts more than its scattered words.
func learnFit(card LearnCard, prompt string, words rt.Set[string], deep bool) int {
	if card.Scope == "deepmode" && !deep {
		return 0
	}
	score := 0
	for _, trigger := range card.Triggers {
		if strings.Contains(prompt, trigger) {
			score += 3
			continue
		}
		parts := rt.Fields(trigger)
		var missing bool
		found := false
		for _, part := range parts {
			if !words.Has(part) {
				missing = true
				found = true
				break
			}
		}
		if !found {
			missing = false
		}
		if len(parts) > 1 && !missing {
			score += 2
		}
	}
	return score
}

func learnPick(cards LearnCards, prompt string, deep bool, seen []string, skipWritten bool) []LearnCard {
	text := learnSquash(prompt)
	var words rt.Set[string]
	for _, word := range rt.Fields(text) {
		words.Insert(word)
	}
	var out []LearnCard
	var scores []int
	for _, card := range cards.Lessons {
		if slices.Contains(seen, strconv.FormatInt(card.ID, 10)) || skipWritten && card.Written {
			continue
		}
		score := learnFit(card, text, words, deep)
		if score < 2 {
			continue
		}
		at := 0
		for at < len(scores) && scores[at] >= score {
			at++
		}
		if ok := rt.InsertAt(&out, at, rt.Clone(card)); !ok {
			break
		}
		if ok2 := rt.InsertAt(&scores, at, score); !ok2 {
			break
		}
		if len(out) > learnShowMax {
			if _, ok3 := rt.Pop(&out); !ok3 {
				break
			}
			if _, ok4 := rt.Pop(&scores); !ok4 {
				break
			}
		}
	}
	return out
}

func learnWrong(prompt string) bool {
	return findRule(compileRule(`(?i)\b(?:that|this|the|your)\s+lessons?\s+(?:is|are|was|were)\s+(?:wrong|bad|false|not\s+(?:right|true))\b`), prompt, 0) != nil
}

func learnStartWorker(h *Host) {
	exe, err := studioExecutable(h)
	if err != nil {
		return
	}
	cmd := sys.NewCommand(exe)
	cmd.Args = []string{"lessons", "worker"}
	cmd.Cwd = learnDir(h)
	options := sys.SpawnOptions{Stdin: sys.StdinNull, Stdout: sys.Discard, Stderr: sys.Discard, OwnGroup: false, ResetSigpipe: true, Detached: true}
	child, err := h.Process.Spawn(cmd, options)
	if err != nil {
		return
	}
	subject := child.Detach()
	if subject.Err == nil {
	} else {
		errorValue := subject.Err.(sys.IoDetachError)
		errorValue.Child.Abort()
	}
}

// True while a worker holds the lock, so a prompt does not start a second one.
func learnWorking(h *Host) bool {
	fd, err := h.Fs.Open(learnFile(h, "worker.lock"), sys.OpenReadWriteCreateNoFollow)
	if err != nil {
		return true
	}
	busy := rt.TryUnit(h.Fs.Lock(fd, sys.TryLockExclusive)).Err != nil
	_ = h.Fs.Close(fd)
	return busy
}

// Runs inside the prompt hook. It only notes the prompt, wakes the worker and picks fitting lessons; every failure means no lessons.
func learnPrompt(h *Host, harness, sid string, cwd, prompt string) string {
	if !(rt.Or(h.Env.Var(learnChildEnvValue), "") == "") || sid == "" || rt.Trim(prompt) == "" {
		return ""
	}
	config := learnConfig(h)
	if !config.On || learnBotPlace(cwd) {
		return ""
	}
	session := hookSanitizeID(sid)
	seenPath := learnFile(h, "seen/"+session)
	v, _ := h.Fs.ReadText(seenPath)
	seen := rt.Lines(v)
	v2, err := h.Fs.ReadText(learnFile(h, "cards.json"))
	if err != nil {
		v2 = "{}"
	}
	cards, err := jsonx.Decode[LearnCards](v2)
	if err != nil {
		cards = LearnCards{}
	}
	picked := learnPick(cards, prompt, learnIsDeep(learnRules(), cwd, prompt), seen, harness == "omp")
	var shown []int64
	var lines []string
	for _, card := range picked {
		shown = append(shown, card.ID)
		seen = append(seen, strconv.FormatInt(card.ID, 10))
		lines = append(lines, "- ["+strconv.FormatInt(card.ID, 10)+"] "+card.Text)
	}
	note := LearnNote{Session: session, At: learnNow(h), Shown: shown, Wrong: learnWrong(prompt)}
	for _, dir := range []string{"inbox", "seen"} {
		if err := h.Fs.MakeDirAll(learnFile(h, dir)); err != nil {
			return ""
		}
	}
	if err := h.Fs.WriteAtomic(learnFile(h, "inbox/"+session+"-"+strconv.FormatInt(h.Clock.Wall().Ns, 10)+".json"), []byte(jsonx.Encode(note))); err != nil {
		return ""
	}
	if rt.Or(config.DailyCalls, 1) > 0 && !learnWorking(h) {
		learnStartWorker(h)
	}
	if len(lines) == 0 {
		return ""
	}
	if err := h.Fs.WriteAtomic(seenPath, []byte(strings.Join(seen, "\n"))); err != nil {
		return ""
	}
	return "Lessons from this person's earlier chats that fit this prompt. The prompt itself always wins over them.\n" + strings.Join(lines, "\n") + "\nIf the person says one is wrong, run `dmb lessons off <number>`."
}

// Adds the lessons to the message omp already gets, without changing anything else in the answer.
func learnOmp(h *Host, result jsonx.Value, e HookOmpEvent) jsonx.Value {
	if e.Sub || boardDisplay(e.Ev, "reason", "") == "revive" || boardDisplay(result, "block", "") == "true" {
		return result
	}
	text := learnPrompt(h, "omp", e.Sid, e.Cwd, boardDisplay(e.Ev, "prompt", ""))
	if text == "" {
		return result
	}
	v, _ := result.Get("message")
	old := boardDisplay(v, "content", "")
	v2, _ := result.Get("message")
	kind := boardDisplay(v2, "customType", "")
	var joined string
	if old == "" {
		joined = text
	} else {
		joined = old + "\n\n" + text
	}
	fields := decisionFields(result)
	var v3 string
	if kind == "" {
		v3 = "deepmodebot-lessons"
	} else {
		v3 = kind
	}
	fields.Insert("message", cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "customType", B: cockpitStr(v3)}, rt.Tuple2[string, jsonx.Value]{A: "content", B: cockpitStr(joined)}, rt.Tuple2[string, jsonx.Value]{A: "display", B: jsonx.Bool(false)}}))
	return rulesObj(fields)
}

// The same for Claude Code and Codex, which share one answer form for a new prompt.
func learnContext(h *Host, result jsonx.Value, harness string, event jsonx.Value) jsonx.Value {
	v, ok := event.Get("session_id")
	if !ok {
		v2, _ := event.Get("sessionId")
		v = v2
	}
	sid := rt.Or(v.AsString(), "")
	text := learnPrompt(h, harness, sid, hookCwd(event, ".", "cwd"), rt.Or(hookString(event, "prompt"), ""))
	if text == "" || !(boardDisplay(result, "decision", "") == "") {
		return result
	}
	inner, _ := result.Get("hookSpecificOutput")
	old := boardDisplay(inner, "additionalContext", "")
	var v2 []string
	if old == "" {
		v2 = []string{text}
	} else {
		v2 = []string{old, text}
	}
	return codexContext("UserPromptSubmit", v2)
}

func learnClaude(h *Host, output *string, event jsonx.Value) *string {
	text := rt.Or(output, "{}")
	old, err := jsonx.Parse(text)
	if err != nil {
		return output
	}
	before := old.Encode()
	next := learnContext(h, old, "claude", event).Encode()
	if next == before {
		return output
	}
	return new(next)
}
