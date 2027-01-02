package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

const noteUsage string = "dmb note [--root DIR] [--slug S] [--session ID] [--spec-id ID] (--hypothesis|--probe|--refuted|--pivot) <TEXT> [--json]"

func boardOption(args []string, flag string) *string {
	for i := range len(args) {
		if args[i] == flag {
			if i+1 < len(args) {
				return new(args[i+1])
			}
			return nil
		}
		if strings.HasPrefix(args[i], flag+"=") {
			return new(args[i][len(flag)+1 : len(args[i])])
		}
	}
	return nil
}

type BoardNote struct {
	Body        string  `json:"body,required"`
	CreatedAt   float64 `json:"created_at"`
	JournalKind string  `json:"journal_kind,required"`
	Kind        string  `json:"kind,required"`
	NotesCount  int64   `json:"notes_count"`
	Slug        string  `json:"slug"`
	SpecID      string  `json:"spec_id"`
}

func parseBoardNote(args []string) (BoardNote, error) {
	meta := []string{"--root", "--slug", "--session", "--spec-id", "--kind", "--text"}
	typed := []string{"--hypothesis", "--probe", "--refuted", "--pivot", "--decision", "--blocker", "--checkpoint", "--note"}
	var words []string
	kind := ""
	var inlineText *string
	i := 0
	for i < len(args) {
		arg := args[i]
		i++
		if slices.Contains(meta, arg) {
			i++
			continue
		}
		parts := rt.SplitN(arg, "=", 2)
		if slices.Contains(typed, parts[0]) {
			kind = parts[0][2:len(parts[0])]
			if len(parts) > 1 {
				inlineText = new(parts[1])
			} else {
				inlineText = nil
			}
			if len(parts) == 1 && i < len(args) && !strings.HasPrefix(args[i], "--") {
				inlineText = new(args[i])
				i++
			}
		} else if !strings.HasPrefix(arg, "-") {
			words = append(words, arg)
		}
	}
	return boardNoteFromOptions(args, words, kind, inlineText)
}

func boardNoteFromOptions(args, words []string, kind string, inlineText *string) (BoardNote, error) {
	fallback := boardOption(args, "--text")
	if kind == "" {
		if fallback == nil && len(words) == 0 {
			return BoardNote{}, DbError{Message: "usage: " + noteUsage}
		}
		kind = rt.AsciiLower(rt.Trim(rt.Or(boardOption(args, "--kind"), "note")))
		if kind == "" {
			kind = "note"
		}
	}
	var dbKind string
	switch kind {
	case "probe":
		dbKind = "note"
	case "pivot":
		dbKind = "decision"
	case "refuted":
		dbKind = "blocker"
	case "hypothesis", "decision", "blocker", "checkpoint", "note":
		dbKind = kind
	default:
		return BoardNote{}, DbError{Message: "unsupported note kind " + jsonx.Encode(kind) + "; use --hypothesis|--probe|--refuted|--pivot"}
	}
	found2 := inlineText
	if found2 == nil {
		found := fallback
		if found == nil {
			found = new(strings.Join(words, " "))
		}
		found2 = new(*found)
	}
	raw := rt.Trim(*found2)
	if raw == "" {
		return BoardNote{}, DbError{Message: "--" + kind + " requires non-empty text"}
	}
	var body string
	if kind == dbKind {
		body = raw
	} else {
		body = "[" + kind + "] " + raw
	}
	return BoardNote{JournalKind: kind, Kind: dbKind, Body: body, SpecID: rt.Trim(rt.Or(boardOption(args, "--spec-id"), ""))}, nil
}

func appendBoardNote(db int, note BoardNote) (int64, error) {
	if !(note.SpecID == "") {
		err := func() (err error) {
			stmt, err := prepareBound(db, "SELECT 1 FROM specs WHERE id=?1", []Param{ParamText{note.SpecID}})
			if err != nil {
				return err
			}
			defer func() {
				SqliteFinalize(stmt)
			}()
			v, err := nextRow(db, stmt)
			if err != nil {
				return err
			}
			if !v {
				return DbError{Message: "unknown spec id " + jsonx.Encode(note.SpecID) + " in board " + jsonx.Encode(note.Slug)}
			}
			return nil
		}()
		if err != nil {
			return 0, err
		}
	}
	// Closing the connection rolls back both writes if any step fails.
	if err := execute(db, "BEGIN IMMEDIATE"); err != nil {
		return 0, err
	}
	if err := executeBound(db, "INSERT INTO notes (spec_id,kind,body,created_at) VALUES (?1,?2,?3,?4)", []Param{ParamText{note.SpecID}, ParamText{note.Kind}, ParamText{note.Body}, ParamReal{note.CreatedAt}}); err != nil {
		return 0, err
	}
	if err := executeBound(db, "INSERT INTO events (spec_id,action,score,detail,created_at) VALUES (?1,'note',0,?2,?3)", []Param{ParamText{note.SpecID}, ParamText{firstChars(note.Body, 200)}, ParamReal{note.CreatedAt}}); err != nil {
		return 0, err
	}
	if err := executeBound(db, "UPDATE boards SET updated_at=?1 WHERE slug=?2", []Param{ParamReal{note.CreatedAt}, ParamText{note.Slug}}); err != nil {
		return 0, err
	}
	count, err := scalar(db, "SELECT COUNT(*) FROM notes")
	if err != nil {
		return 0, err
	}
	if err := execute(db, "COMMIT"); err != nil {
		return 0, err
	}
	return count, nil
}

func parseSpecNote(args []string) (BoardNote, error) {
	found4 := boardOption(args, "--text")
	if found4 == nil {
		found3 := boardOption(args, "--body")
		if found3 == nil {
			found2 := boardOption(args, "--note")
			if found2 == nil {
				found := boardOption(args, "--message")
				if found == nil {
					return BoardNote{}, DbError{Message: "--text (or --body/--note) is required"}
				}
				found2 = new(*found)
			}
			found3 = new(*found2)
		}
		found4 = new(*found3)
	}
	text := *found4
	kind := rt.AsciiLower(rt.Trim(rt.Or(boardOption(args, "--kind"), "note")))
	v2 := rt.Trim(text)
	v3 := rt.Trim(rt.Or(boardOption(args, "--id"), ""))
	var v string
	if kind == "" {
		v = "note"
	} else {
		v = kind
	}
	return BoardNote{Body: v2, SpecID: v3, JournalKind: "", Kind: v}, nil
}

func saveBoardNote(h *Host, args []string, spec bool) (BoardNote, error) {
	var note BoardNote
	if spec {
		v, err := parseSpecNote(args)
		if err != nil {
			return BoardNote{}, err
		}
		note = v
	} else {
		v, err := parseBoardNote(args)
		if err != nil {
			return BoardNote{}, err
		}
		note = v
	}
	root, err := quotaRoot(h, rt.Or(boardOption(args, "--root"), "."))
	if err != nil {
		failure := err.(UsageError)
		return BoardNote{}, DbError{Message: failure.Message}
	}
	session := boardOption(args, "--session")
	if spec && session == nil {
		session = new("")
	}
	found2 := boardResolve(h, root, boardOption(args, "--slug"), session)
	if found2 == nil {
		var v2 string
		{
			found := boardGlobal(h, root)
			if found == nil {
				return BoardNote{}, DbError{Message: "spec board not found; pass --slug or run `dmb spec init` first"}
			}
			v2 = *found
		}
		found2 = new(v2)
	}
	note.Slug = *found2
	if len(note.Body) < 3 {
		return BoardNote{}, DbError{Message: "note text must be at least 3 characters"}
	}
	valid := []string{"note", "hypothesis", "decision", "blocker", "checkpoint"}
	if !slices.Contains(valid, note.Kind) {
		return BoardNote{}, DbError{Message: "invalid note kind " + jsonx.Encode(note.Kind) + "; expected note|hypothesis|decision|blocker|checkpoint"}
	}
	note.CreatedAt = float64(h.Clock.Wall().Ns) / 1000000000.0
	db, err := boardOpen(h, root, note.Slug)
	if err != nil {
		return BoardNote{}, err
	}
	defer func() {
		SqliteClose(db)
	}()
	v3, err := appendBoardNote(db, note)
	if err != nil {
		return BoardNote{}, err
	}
	note.NotesCount = v3
	return note, nil
}

func boardNoteCLI(h *Host, args []string) (byte, error) {
	ok2 := slices.Contains(args, "--help")
	if !ok2 {
		v, _ := rt.At(args, 0)
		ok2 = v == "-h"
	}
	if ok2 {
		if err := h.Stdio.Write([]byte("Usage: " + noteUsage + "\n")); err != nil {
			return 0, err
		}
		return 0, nil
	}
	note, err := saveBoardNote(h, args, false)
	if err != nil {
		failure := err.(DbError)
		h.Stdio.Eprintln("ERROR: " + failure.Message)
		return 2, nil
	}
	if slices.Contains(args, "--json") {
		if err := h.Stdio.Write([]byte(prettyJSON(jsonx.Encode(note)) + "\n")); err != nil {
			return 0, err
		}
	} else if err := h.Stdio.Write([]byte("Logged [" + note.JournalKind + "] note on `" + note.Slug + "` (" + strconv.FormatInt(note.NotesCount, 10) + " total): " + note.Body + "\n")); err != nil {
		return 0, err
	}
	return 0, nil
}
