package main

import (
	"encoding/hex"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type Journal struct {
	Pair      Pair
	Reference GitFixture
	Candidate GitFixture
}

func journalCase(h *Host, pair Pair, base, label string) (Journal, error) {
	v, err := boardFixture(h, base, label+"-reference")
	if err != nil {
		return Journal{}, err
	}
	v2, err := boardFixture(h, base, label+"-candidate")
	if err != nil {
		return Journal{}, err
	}
	return Journal{Pair: pair, Reference: v, Candidate: v2}, nil
}

func journalInit(h *Host, j Journal, slug, session string) error {
	for _, local := range []GitFixture{rt.Clone(j.Reference), rt.Clone(j.Candidate)} {
		args := []string{"spec", "init", "--root", local.Repo, "--slug", slug, "--title", "Local note fixture", "--spec", "S1|Read the fixture|cmd:git status --short"}
		if !(session == "") {
			args = append(args, "--session")
			args = append(args, session)
		}
		if _, err := boardRun(h, local, j.Pair.Reference, args, 0); err != nil {
			return err
		}
	}
	return nil
}

func journalCmd(h *Host, local GitFixture, exe string, args []string, status byte, env []string) (Ran, error) {
	ctx := rt.Clone(local)
	ctx.Env = extended(local.Env, env)
	var argv []string
	for _, arg := range args {
		var v string
		if arg == "<repo>" {
			v = local.Repo
		} else {
			v = arg
		}
		argv = append(argv, v)
	}
	v, err := boardRun(h, ctx, exe, argv, status)
	if err != nil {
		return Ran{}, err
	}
	return v, nil
}

func journalText(h *Host, j Journal, args []string, status byte) (Ran, error) {
	expected, err := journalCmd(h, j.Reference, j.Pair.Reference, args, status, []string{})
	if err != nil {
		return Ran{}, err
	}
	v2 := jsonx.Encode(args)
	v, err := journalCmd(h, j.Candidate, j.Pair.Candidate, args, status, []string{})
	if err != nil {
		return Ran{}, err
	}
	if err := same(v2, v, expected); err != nil {
		return Ran{}, err
	}
	return expected, nil
}

func noteMatches(actual, expected jsonx.Value) error {
	if !expected.IsObject() {
		return Failure{Message: "missing reference note"}
	}
	keys := expected.Keys()
	if !actual.IsObject() {
		return Failure{Message: "missing candidate note"}
	}
	other := actual.Keys()
	if err := require(len(keys) == len(other), "different note field counts"); err != nil {
		return err
	}
	for _, doc := range []jsonx.Value{expected, actual} {
		v, err := field(doc, "created_at")
		if err != nil {
			return err
		}
		if err := require(rt.Or(v.AsFloat(), 0.0) > 0.0, "invalid note creation time"); err != nil {
			return err
		}
	}
	for i := range len(keys) {
		key := keys[i]
		if key != "created_at" {
			v, err := field(actual, key)
			if err != nil {
				return err
			}
			v2, err := field(expected, key)
			if err != nil {
				return err
			}
			if err := require(equivalent(v, v2), "different note field: "+key); err != nil {
				return err
			}
		}
	}
	return nil
}

func journalDB(local GitFixture, slug string) string {
	return join(local.Repo, ".scratch/spec-rubric/"+slug+".db")
}

func sqlText(text string) string {
	return "CAST(X'" + hex.EncodeToString([]byte(text)) + "' AS TEXT)"
}

func storedNote(j Journal, slug string, index int64, kind string, body, spec string) error {
	row := "kind=" + sqlText(kind) + " AND body=" + sqlText(body) + " AND spec_id=" + sqlText(spec)
	for _, local := range []GitFixture{rt.Clone(j.Reference), rt.Clone(j.Candidate)} {
		if err := seed(journalDB(local, slug), "CREATE TEMP TABLE valid(n INTEGER NOT NULL CHECK(n=1)); INSERT INTO valid SELECT (SELECT count(*) FROM notes)="+strconv.FormatInt(index, 10)+" AND (SELECT "+row+" FROM notes ORDER BY id DESC LIMIT 1);"); err != nil {
			return err
		}
	}
	return nil
}

func addNote(h *Host, j Journal, slug string, index int64, args, env []string, alias bool) (jsonx.Value, error) {
	var v []string
	if alias {
		v = []string{"spec", "note"}
	} else {
		v = []string{"note"}
	}
	argv := extended(v, args)
	argv = append(argv, "--json")
	expected, err := journalCmd(h, j.Reference, j.Pair.Reference, argv, 0, env)
	if err != nil {
		return jsonx.Value{}, err
	}
	actual, err := journalCmd(h, j.Candidate, j.Pair.Candidate, argv, 0, env)
	if err != nil {
		return jsonx.Value{}, err
	}
	if err := require(expected.Err == actual.Err && (alias || actual.Err == ""), "unexpected note stderr"); err != nil {
		return jsonx.Value{}, err
	}
	note, err := parse(actual.Out)
	if err != nil {
		return jsonx.Value{}, err
	}
	v2, err := parse(expected.Out)
	if err != nil {
		return jsonx.Value{}, err
	}
	if err := noteMatches(note, v2); err != nil {
		return jsonx.Value{}, err
	}
	v3, err := field(note, "slug")
	if err != nil {
		return jsonx.Value{}, err
	}
	if err := require(rt.Equal(v3.AsString(), new(slug)), "wrong note target: "+actual.Out); err != nil {
		return jsonx.Value{}, err
	}
	if err := count(note, "notes_count", index); err != nil {
		return jsonx.Value{}, err
	}
	v4, err := field(note, "kind")
	if err != nil {
		return jsonx.Value{}, err
	}
	found := v4.AsString()
	if found == nil {
		return jsonx.Value{}, Failure{Message: "missing kind"}
	}
	kind := *found
	v5, err := field(note, "body")
	if err != nil {
		return jsonx.Value{}, err
	}
	found2 := v5.AsString()
	if found2 == nil {
		return jsonx.Value{}, Failure{Message: "missing body"}
	}
	body := *found2
	v6, err := field(note, "spec_id")
	if err != nil {
		return jsonx.Value{}, err
	}
	found3 := v6.AsString()
	if found3 == nil {
		return jsonx.Value{}, Failure{Message: "missing spec id"}
	}
	spec := *found3
	if err := storedNote(j, slug, index, kind, body, spec); err != nil {
		return jsonx.Value{}, err
	}
	return note, nil
}

// Compare every persisted column except wall times, then check the time relationships
// inside each board. SQLite substr counts Unicode code points, not UTF-8 bytes.
func journalRows(j Journal, slug string, total int64) error {
	db := journalDB(j.Candidate, slug)
	reference := sqlText(journalDB(j.Reference, slug))
	var sql strings.Builder
	sql.WriteString("ATTACH DATABASE " + reference + " AS ref; CREATE TEMP TABLE valid(n INTEGER NOT NULL CHECK(n=1));")
	for _, src := range []string{"main", "ref"} {
		sql.WriteString("INSERT INTO valid SELECT count(*)=" + strconv.FormatInt(total, 10) + " FROM " + src + ".notes;")
		sql.WriteString("INSERT INTO valid SELECT count(*)=" + strconv.FormatInt(total, 10) + " FROM " + src + ".events WHERE action='note';")
		sql.WriteString("WITH n AS (SELECT *, row_number() OVER(ORDER BY id) AS pos FROM " + src + ".notes), e AS (SELECT *, row_number() OVER(ORDER BY id) AS pos FROM " + src + ".events WHERE action='note') INSERT INTO valid SELECT count(*)=" + strconv.FormatInt(total, 10) + " FROM n JOIN e USING(pos) WHERE n.created_at>0 AND n.created_at=e.created_at AND n.spec_id=e.spec_id AND e.score=0 AND e.detail=substr(n.body,1,200);")
		if total > 0 {
			sql.WriteString("INSERT INTO valid SELECT (SELECT updated_at FROM " + src + ".boards ORDER BY slug LIMIT 1)=(SELECT created_at FROM " + src + ".notes ORDER BY id DESC LIMIT 1);")
		}
	}
	for _, query := range []string{"SELECT id,spec_id,kind,body FROM SCHEMA.notes", "SELECT id,spec_id,action,score,detail FROM SCHEMA.events WHERE action='note'"} {
		actual := rt.Replace(query, "SCHEMA", "main")
		expected := rt.Replace(query, "SCHEMA", "ref")
		sql.WriteString("INSERT INTO valid SELECT NOT EXISTS(" + actual + " EXCEPT " + expected + ");")
	}
	if err := seed(db, sql.String()); err != nil {
		return err
	}
	return nil
}

func journalAliases(h *Host, j Journal) error {
	if err := journalInit(h, j, "alias", "session"); err != nil {
		return err
	}
	var index int64
	for _, key := range []string{"--body", "--note", "--text", "--message"} {
		index++
		note, err := addNote(h, j, "alias", index, []string{key, "  Local proof  ", "--id=S1", "--kind=Decision"}, []string{}, true)
		if err != nil {
			return err
		}
		v, err := field(note, "kind")
		if err != nil {
			return err
		}
		ok := rt.Equal(v.AsString(), new("decision"))
		if ok {
			v2, err := field(note, "body")
			if err != nil {
				return err
			}
			ok = rt.Equal(v2.AsString(), new("Local proof"))
		}
		ok2 := ok
		if ok2 {
			v3, err := field(note, "spec_id")
			if err != nil {
				return err
			}
			ok2 = rt.Equal(v3.AsString(), new("S1"))
		}
		if err := require(ok2, "alias mismatch: "+key); err != nil {
			return err
		}
	}
	if _, err := journalText(h, j, []string{"spec-rubric", "note", "--text", "last entry"}, 0); err != nil {
		return err
	}
	if err := storedNote(j, "alias", 5, "note", "last entry", ""); err != nil {
		return err
	}
	if _, err := journalText(h, j, []string{"spec", "note", "--text", "unknown", "--kind=none"}, 2); err != nil {
		return err
	}
	if _, err := journalText(h, j, []string{"spec", "note"}, 2); err != nil {
		return err
	}
	if err := journalRows(j, "alias", 5); err != nil {
		return err
	}
	return nil
}

func journalErrors(h *Host, j Journal) error {
	for _, flag := range []string{"--help", "-h"} {
		v, err := journalText(h, j, []string{"note", flag}, 0)
		if err != nil {
			return err
		}
		if err := require(strings.Contains(v.Out, "Usage: dmb note"), "missing usage"); err != nil {
			return err
		}
	}
	v, err := journalText(h, j, []string{"note", "--probe", "No board yet"}, 2)
	if err != nil {
		return err
	}
	if err := require(strings.Contains(v.Err, "spec board not found"), "missing board error"); err != nil {
		return err
	}
	if err := journalInit(h, j, "errors", "error-session"); err != nil {
		return err
	}
	cases := []rt.Tuple2[[]string, string]{rt.Tuple2[[]string, string]{A: []string{"note"}, B: "usage: dmb note"}, rt.Tuple2[[]string, string]{A: []string{"note", "--probe", "--json"}, B: "requires non-empty text"}, rt.Tuple2[[]string, string]{A: []string{"note", "--hypothesis=  "}, B: "requires non-empty text"}, rt.Tuple2[[]string, string]{A: []string{"note", "--text", "ab"}, B: "at least 3 characters"}, rt.Tuple2[[]string, string]{A: []string{"note", "--kind", "mystery", "--text", "Test note"}, B: "unsupported note kind"}, rt.Tuple2[[]string, string]{A: []string{"note", "--spec-id", "missing", "--pivot", "Try again", "--json"}, B: "unknown spec id"}}
	for _, item := range cases {
		v2, err := journalText(h, j, item.A, 2)
		if err != nil {
			return err
		}
		if err := require(strings.Contains(v2.Err, item.B), "missing note error: "+item.B); err != nil {
			return err
		}
	}
	if err := journalRows(j, "errors", 0); err != nil {
		return err
	}
	return nil
}

func journalKinds(h *Host, j Journal) error {
	if err := journalInit(h, j, "journal", "journal-session"); err != nil {
		return err
	}
	var index int64
	for _, item := range []rt.Tuple3[string, string, bool]{rt.Tuple3[string, string, bool]{A: "hypothesis", B: "hypothesis", C: false}, rt.Tuple3[string, string, bool]{A: "probe", B: "note", C: true}, rt.Tuple3[string, string, bool]{A: "refuted", B: "blocker", C: true}, rt.Tuple3[string, string, bool]{A: "pivot", B: "decision", C: true}, rt.Tuple3[string, string, bool]{A: "decision", B: "decision", C: false}, rt.Tuple3[string, string, bool]{A: "blocker", B: "blocker", C: false}, rt.Tuple3[string, string, bool]{A: "checkpoint", B: "checkpoint", C: false}, rt.Tuple3[string, string, bool]{A: "note", B: "note", C: false}} {
		index++
		note, err := addNote(h, j, "journal", index, []string{"--root", "<repo>", "--slug", "journal", "--spec-id", "S1", "--" + item.A, "  Local observation  "}, []string{}, false)
		if err != nil {
			return err
		}
		var body string
		if item.C {
			body = "[" + item.A + "] Local observation"
		} else {
			body = "Local observation"
		}
		v, err := field(note, "spec_id")
		if err != nil {
			return err
		}
		ok := rt.Equal(v.AsString(), new("S1"))
		if ok {
			v2, err := field(note, "journal_kind")
			if err != nil {
				return err
			}
			ok = rt.Equal(v2.AsString(), new(item.A))
		}
		ok2 := ok
		if ok2 {
			v3, err := field(note, "kind")
			if err != nil {
				return err
			}
			ok2 = rt.Equal(v3.AsString(), new(item.B))
		}
		ok3 := ok2
		if ok3 {
			v4, err := field(note, "body")
			if err != nil {
				return err
			}
			ok3 = rt.Equal(v4.AsString(), new(body))
		}
		if err := require(ok3, "wrong note: "+item.A); err != nil {
			return err
		}
	}
	if _, err := addNote(h, j, "journal", 9, []string{"--kind=PrObE", "--text=Mixed case"}, []string{}, false); err != nil {
		return err
	}
	if _, err := addNote(h, j, "journal", 10, []string{"--probe", "--text", "Fallback text"}, []string{}, false); err != nil {
		return err
	}
	if _, err := addNote(h, j, "journal", 11, []string{"--hypothesis", "first", "--pivot=Final choice"}, []string{}, false); err != nil {
		return err
	}
	if _, err := addNote(h, j, "journal", 12, []string{"--note", "--spec-id=S1", "joined", "positional", "text"}, []string{}, false); err != nil {
		return err
	}
	if _, err := addNote(h, j, "journal", 13, []string{"--note", "O'Brien\n" + strings.Repeat("é", 189) + strings.Repeat("🔎", 12) + "tail"}, []string{}, false); err != nil {
		return err
	}
	v, err := journalText(h, j, []string{"note", "--decision", "Plain output"}, 0)
	if err != nil {
		return err
	}
	plain := v.Out
	parts := rt.Split(plain, "Logged [decision] note on ")
	if err := require(len(parts) == 2 && strings.Contains(parts[1], "journal") && strings.HasSuffix(parts[1], "Plain output\n"), "wrong plain output"); err != nil {
		return err
	}
	if err := storedNote(j, "journal", 14, "decision", "Plain output", ""); err != nil {
		return err
	}
	if err := journalRows(j, "journal", 14); err != nil {
		return err
	}
	return nil
}

func journalSelection(h *Host, j Journal) error {
	if err := journalInit(h, j, "alpha-board", "session-a"); err != nil {
		return err
	}
	if err := journalInit(h, j, "beta", ""); err != nil {
		return err
	}
	if _, err := addNote(h, j, "alpha-board", 1, []string{"Single bound session"}, []string{}, false); err != nil {
		return err
	}
	if _, err := addNote(h, j, "beta", 1, []string{"--session", "not-bound", "Fallback to latest"}, []string{}, false); err != nil {
		return err
	}
	if err := journalInit(h, j, "gamma", "session-c"); err != nil {
		return err
	}
	if _, err := addNote(h, j, "gamma", 1, []string{"Multiple sessions use latest"}, []string{}, false); err != nil {
		return err
	}
	if _, err := addNote(h, j, "alpha-board", 2, []string{"--session=session-a", "Explicit session"}, []string{}, false); err != nil {
		return err
	}
	if _, err := addNote(h, j, "alpha-board", 3, []string{"Environment session"}, []string{"CODEX_THREAD_ID=session-a"}, false); err != nil {
		return err
	}
	if _, err := addNote(h, j, "alpha-board", 4, []string{"Session priority"}, []string{"OMP_SESSION_ID=session-a", "CLAUDE_SESSION_ID=session-c"}, false); err != nil {
		return err
	}
	if _, err := addNote(h, j, "gamma", 2, []string{"--session", "session-c", "Explicit beats environment"}, []string{"CODEX_THREAD_ID=session-a"}, false); err != nil {
		return err
	}
	if _, err := addNote(h, j, "alpha-board", 5, []string{"--slug=Alpha Board", "--session=session-c", "Slug takes priority"}, []string{}, false); err != nil {
		return err
	}
	if _, err := addNote(h, j, "gamma", 3, []string{"--slug=missing", "Missing slug falls back to latest"}, []string{}, false); err != nil {
		return err
	}
	if err := journalRows(j, "alpha-board", 5); err != nil {
		return err
	}
	if err := journalRows(j, "beta", 1); err != nil {
		return err
	}
	if err := journalRows(j, "gamma", 3); err != nil {
		return err
	}
	return nil
}

func journalSuite(h *Host, pair Pair, base string) error {
	v, err := journalCase(h, pair, base, "alias")
	if err != nil {
		return err
	}
	if err := journalAliases(h, v); err != nil {
		return err
	}
	if err := h.Stdio.Write([]byte("ok: note aliases and journal records\n")); err != nil {
		return err
	}
	v2, err := journalCase(h, pair, base, "errors")
	if err != nil {
		return err
	}
	if err := journalErrors(h, v2); err != nil {
		return err
	}
	if err := h.Stdio.Write([]byte("ok: note usage and rejected inputs\n")); err != nil {
		return err
	}
	v3, err := journalCase(h, pair, base, "kinds")
	if err != nil {
		return err
	}
	if err := journalKinds(h, v3); err != nil {
		return err
	}
	if err := h.Stdio.Write([]byte("ok: journal kinds and SQLite event details\n")); err != nil {
		return err
	}
	v4, err := journalCase(h, pair, base, "selection")
	if err != nil {
		return err
	}
	if err := journalSelection(h, v4); err != nil {
		return err
	}
	if err := h.Stdio.Write([]byte("ok: implicit sessions and explicit board selectors\n")); err != nil {
		return err
	}
	return nil
}
