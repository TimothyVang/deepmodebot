package main

import (
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

// Only read disposable fixture databases. Copy the single JSON result before
// finalizing the statement because the column buffer is owned by SQLite.
func snapshotQuery(path, sql string) (jsonx.Value, error) {
	db := rt.Filled[int](1, 0)
	stmt := rt.Filled[int](1, 0)
	name, err := sys.CString(path)
	if err != nil {
		return jsonx.Value{}, Failure{Message: "invalid SQLite path"}
	}
	query, err := sys.CString(sql)
	if err != nil {
		return jsonx.Value{}, Failure{Message: "invalid snapshot query"}
	}
	rc := FixtureDbOpen(name, &db, 2, 0)
	defer func() {
		FixtureDbClose(db[0])
	}()
	if err := require(rc == 0, "cannot open snapshot "+path); err != nil {
		return jsonx.Value{}, err
	}
	prepared := FixtureDbPrepare(db[0], query, -1, &stmt, 0)
	if err := require(prepared == 0 && stmt[0] != 0, "cannot prepare ("+strconv.Itoa(int(prepared))+") "+sql); err != nil {
		return jsonx.Value{}, err
	}
	defer func() {
		FixtureDbFinalize(stmt[0])
	}()
	if err := require(FixtureDbStep(stmt[0]) == 100, "no snapshot result: "+sql); err != nil {
		return jsonx.Value{}, err
	}
	address := FixtureDbText(stmt[0], 0)
	n := FixtureDbSize(stmt[0], 0)
	if err := require(address != 0 && n > 0, "empty snapshot: "+sql); err != nil {
		return jsonx.Value{}, err
	}
	bytesValue := []byte(nil)
	ptr := sys.Ptr[byte]{Address: address}
	for i := range int(n) {
		bytesValue = append(bytesValue, ptr.At(i))
	}
	text, err := rt.Text(bytesValue)
	if err != nil {
		return jsonx.Value{}, Failure{Message: "invalid snapshot encoding"}
	}
	v, err := parse(text)
	if err != nil {
		return jsonx.Value{}, err
	}
	return v, nil
}

func eventRows(path string) (jsonx.Value, error) {
	v, err := snapshotQuery(path, "SELECT json_group_array(json_object('id',id,'spec_id',spec_id,'action',action,'score',score,'detail',detail,'created_at',created_at)) FROM (SELECT * FROM events ORDER BY id)")
	if err != nil {
		return jsonx.Value{}, err
	}
	return v, nil
}

func boardRow(path string) (jsonx.Value, error) {
	v, err := snapshotQuery(path, "SELECT json_object('slug',slug,'session_id',session_id,'title',title,'size',size,'spec_lock_sha256',spec_lock_sha256,'baseline_tree_sha',baseline_tree_sha,'max_rounds',max_rounds,'paused',paused,'pause_reason',pause_reason,'paused_at',paused_at,'created_at',created_at,'updated_at',updated_at) FROM boards ORDER BY slug LIMIT 1")
	if err != nil {
		return jsonx.Value{}, err
	}
	return v, nil
}

// macOS links its own SQLite, which lays out the same rows in a different number of pages.
func withoutMapSize(text string) string {
	v, ok := rt.Find(text, " | db:")
	if !ok {
		return text
	}
	start := v + 6
	n, ok2 := rt.Find(text[start:len(text)], "KB\n")
	if !ok2 {
		return text
	}
	size, err := rt.ParseFloat(text[start : start+n])
	if err != nil {
		return text
	}
	if size <= 0.0 {
		return text
	}
	return text[:start] + "<size>" + text[start+n:len(text)]
}

// Timestamps differ across runs. Zero is a state marker and must match exactly.
// Recovery uses independent Git roots, while startup shares a checkout.
func snapshotEqual(a, b jsonx.Value, separate bool, key string) bool {
	if separate && (key == "baseline_tree_sha" || key == "current_tree_sha") {
		return digestText(rt.Or(a.AsString(), "")) && digestText(rt.Or(b.AsString(), ""))
	}
	if key == "created_at" || key == "updated_at" || key == "paused_at" {
		if separate && a.AsString() != nil {
			return rt.Equal(a, b)
		}
		x := rt.Or(a.AsFloat(), -1.0)
		y := rt.Or(b.AsFloat(), -1.0)
		return x == 0.0 && y == 0.0 || x > 0.0 && y > 0.0
	}
	if a.IsObject() {
		keys := a.Keys()
		values := a.Items()
		if !b.IsObject() {
			return false
		}
		other := b.Keys()
		if len(keys) != len(other) {
			return false
		}
		for i := range len(keys) {
			value, ok := b.Get(keys[i])
			if !ok {
				return false
			}
			if !snapshotEqual(values[i], value, separate, keys[i]) {
				return false
			}
		}
		return true
	}
	if a.IsList() {
		items := a.Items()
		if !b.IsList() {
			return false
		}
		other2 := b.Items()
		if len(items) != len(other2) {
			return false
		}
		for i := range len(items) {
			if !snapshotEqual(items[i], other2[i], separate, "") {
				return false
			}
		}
		return true
	}
	if sys.Target() == sys.MacOS && a.AsString() != nil && b.AsString() != nil {
		return withoutMapSize(rt.Or(a.AsString(), "")) == withoutMapSize(rt.Or(b.AsString(), ""))
	}
	return rt.Equal(a, b)
}

// The reference CLI predates current_proof_sha. Check its shape, then compare every shared field.
func sharedBoard(doc jsonx.Value) (jsonx.Value, error) {
	if doc.IsList() {
		items := doc.Items()
		var rows []string
		for i := range len(items) {
			v, err := sharedBoard(items[i])
			if err != nil {
				return jsonx.Value{}, err
			}
			rows = append(rows, v.Encode())
		}
		v, err := parse("[" + strings.Join(rows, ",") + "]")
		if err != nil {
			return jsonx.Value{}, err
		}
		return v, nil
	}
	if !doc.IsObject() {
		return doc, nil
	}
	keys := doc.Keys()
	values := doc.Items()
	var fields []string
	for i := range len(keys) {
		if keys[i] == "current_proof_sha" {
			if err := require(digestText(rt.Or(values[i].AsString(), "")), "invalid proof fingerprint: "+values[i].Encode()); err != nil {
				return jsonx.Value{}, err
			}
			continue
		}
		v2 := jsonx.Encode(keys[i])
		v, err := sharedBoard(values[i])
		if err != nil {
			return jsonx.Value{}, err
		}
		fields = append(fields, v2+":"+v.Encode())
	}
	v, err := parse("{" + strings.Join(fields, ",") + "}")
	if err != nil {
		return jsonx.Value{}, err
	}
	return v, nil
}

func boardJSON(raw string) (jsonx.Value, error) {
	v, err := parse(raw)
	if err != nil {
		return jsonx.Value{}, err
	}
	v2, err := sharedBoard(v)
	if err != nil {
		return jsonx.Value{}, err
	}
	return v2, nil
}

type History struct {
	Local     GitFixture
	Exe       string
	Reference string
	Records   []jsonx.Value
}

func compareHistory(label string, actual, expected History, separate bool) error {
	if err := require(len(actual.Records) == len(expected.Records), label+" record count mismatch"); err != nil {
		return err
	}
	for i := range len(actual.Records) {
		var left jsonx.Value = actual.Records[i]
		var right jsonx.Value = expected.Records[i]
		if err := require(snapshotEqual(left, right, separate, ""), label+" record "+strconv.Itoa(i)+": "+left.Encode()+" vs "+right.Encode()); err != nil {
			return err
		}
	}
	return nil
}

func readSnapshot(h *Host, path string) (jsonx.Value, error) {
	v, err := h.Fs.ReadText(path)
	if err != nil {
		return jsonx.Value{}, Failure{Message: "missing " + path}
	}
	v2, err := parse(v)
	if err != nil {
		return jsonx.Value{}, err
	}
	return v2, nil
}

func pointer(h *Host, hValue *History, file string) (jsonx.Value, error) {
	doc, err := readSnapshot(h, join(hValue.Local.Repo, ".scratch/spec-rubric/"+file))
	if err != nil {
		return jsonx.Value{}, err
	}
	hValue.Records = append(hValue.Records, doc)
	return doc, nil
}

func recorded(h *Host, hValue *History, args []string, status byte, env []string) (Ran, error) {
	r, err := journalCmd(h, hValue.Local, hValue.Exe, args, status, env)
	if err != nil {
		return Ran{}, err
	}
	v, err := parse(jsonx.Encode(r.Err))
	if err != nil {
		return Ran{}, err
	}
	hValue.Records = append(hValue.Records, v)
	ok2 := status == 0
	if ok2 {
		v2, _ := rt.At(args, len(args)-1)
		ok2 = v2 == "--json"
	}
	json := ok2
	var v3 jsonx.Value
	if json {
		v4, err := boardJSON(r.Out)
		if err != nil {
			return Ran{}, err
		}
		v3 = v4
	} else {
		v4, err := parse(jsonx.Encode(r.Out))
		if err != nil {
			return Ran{}, err
		}
		v3 = v4
	}
	hValue.Records = append(hValue.Records, v3)
	return r, nil
}

func readback(h *Host, hValue History, board jsonx.Value) (string, error) {
	v, err := field(board, "slug")
	if err != nil {
		return "", err
	}
	found := v.AsString()
	if found == nil {
		return "", Failure{Message: "missing board slug"}
	}
	slug := *found
	persisted, err := boardRun(h, hValue.Local, hValue.Reference, []string{"spec", "status", "--slug", slug, "--json"}, 0)
	if err != nil {
		return "", err
	}
	v2, err := sharedBoard(board)
	if err != nil {
		return "", err
	}
	v3, err := boardJSON(persisted.Out)
	if err != nil {
		return "", err
	}
	difference := jsonDifference(v2, v3, "$")
	if err := require(difference == "", "persisted board differs for "+slug+": "+difference); err != nil {
		return "", err
	}
	return slug, nil
}
