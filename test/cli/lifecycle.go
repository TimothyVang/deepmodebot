package main

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type Lifecycle struct {
	Local   GitFixture
	Exe     string
	Reader  string
	Records []jsonx.Value
	Trees   []string
}

func lifecycleDB(local GitFixture, slug string) string {
	return join(local.Repo, ".scratch/spec-rubric/"+slug+".db")
}

func lifecycleSnapshot(h *Host, local GitFixture) (jsonx.Value, error) {
	dir := join(local.Repo, ".scratch/spec-rubric")
	v, err := h.Fs.Exists(dir)
	if err != nil {
		return jsonx.Value{}, err
	}
	if !v {
		v2, err := parse("{}")
		if err != nil {
			return jsonx.Value{}, err
		}
		return v2, nil
	}
	entries, err := h.Fs.List(dir)
	if err != nil {
		return jsonx.Value{}, err
	}
	var text strings.Builder
	text.WriteString("{")
	first := true
	for _, entry := range entries {
		name := entry.Name
		path := join(dir, name)
		var value jsonx.Value
		if strings.HasSuffix(name, ".db") {
			boards, err := snapshotQuery(path, "SELECT json_group_array(json_object('slug',slug,'session_id',session_id,'title',title,'size',size,'spec_lock_sha256',spec_lock_sha256,'baseline_tree_sha',baseline_tree_sha,'max_rounds',max_rounds,'paused',paused,'pause_reason',pause_reason,'paused_at',paused_at,'created_at',created_at,'updated_at',updated_at)) FROM (SELECT * FROM boards ORDER BY slug)")
			if err != nil {
				return jsonx.Value{}, err
			}
			specs, err := snapshotQuery(path, "SELECT json_group_array(json_object('id',id,'title',title,'proof_kind',proof_kind,'proof_cmd',proof_cmd,'subchecks_json',subchecks_json,'score',score,'status',status,'gap_to_100',gap_to_100,'next_action',next_action,'proof_receipt',proof_receipt,'receipt_sha256',receipt_sha256,'verified_tree_sha',verified_tree_sha,'rounds',rounds,'block_evidence',block_evidence,'block_unblock',block_unblock,'updated_at',updated_at)) FROM (SELECT * FROM specs ORDER BY id)")
			if err != nil {
				return jsonx.Value{}, err
			}
			notes, err := snapshotQuery(path, "SELECT json_group_array(json_object('id',id,'spec_id',spec_id,'kind',kind,'body',body,'created_at',created_at)) FROM (SELECT * FROM notes ORDER BY id)")
			if err != nil {
				return jsonx.Value{}, err
			}
			events, err := eventRows(path)
			if err != nil {
				return jsonx.Value{}, err
			}
			v3, err := parse("{\"boards\":" + boards.Encode() + ",\"specs\":" + specs.Encode() + ",\"notes\":" + notes.Encode() + ",\"events\":" + events.Encode() + "}")
			if err != nil {
				return jsonx.Value{}, err
			}
			value = v3
		} else if strings.HasSuffix(name, ".md") || name == "latest.json" {
			raw, err := h.Fs.ReadText(path)
			if err != nil {
				return jsonx.Value{}, Failure{Message: "missing snapshot " + path}
			}
			if name == "latest.json" {
				v3, err := parse(raw)
				if err != nil {
					return jsonx.Value{}, err
				}
				value = v3
			} else {
				v3, err := parse(jsonx.Encode(raw))
				if err != nil {
					return jsonx.Value{}, err
				}
				value = v3
			}
		} else {
			if name == "sessions" {
				nested, err := h.Fs.List(path)
				if err != nil {
					return jsonx.Value{}, err
				}
				for _, child := range nested {
					file := "sessions/" + child.Name
					raw, err := h.Fs.ReadText(join(dir, file))
					if err != nil {
						return jsonx.Value{}, Failure{Message: "missing session " + file}
					}
					if !first {
						text.WriteString(",")
					}
					first = false
					text.WriteString(jsonx.Encode(file) + ":" + raw)
				}
				continue
			}
			continue
		}
		if !first {
			text.WriteString(",")
		}
		first = false
		text.WriteString(jsonx.Encode(name) + ":" + value.Encode())
	}
	text.WriteString("}")
	v3, err := parse(text.String())
	if err != nil {
		return jsonx.Value{}, err
	}
	return v3, nil
}

func lifecycleRun(h *Host, hValue *Lifecycle, args []string, status byte, input string) (Ran, error) {
	r, err := inputRun(h, hValue.Local, hValue.Exe, args, input, 30000000000)
	if err != nil {
		return Ran{}, err
	}
	if err := require(r.Status == status, jsonx.Encode(args)+" expected "+strconv.Itoa(int(status))+", got "+strconv.Itoa(int(r.Status))+": "+r.Err+" "+r.Out); err != nil {
		return Ran{}, err
	}
	v, err := parse(jsonx.Encode(r.Err))
	if err != nil {
		return Ran{}, err
	}
	hValue.Records = append(hValue.Records, v)
	var v2 jsonx.Value
	if status == 0 && slices.Contains(args, "--json") {
		v3, err := boardJSON(r.Out)
		if err != nil {
			return Ran{}, err
		}
		v2 = v3
	} else {
		v3, err := parse(jsonx.Encode(r.Out))
		if err != nil {
			return Ran{}, err
		}
		v2 = v3
	}
	hValue.Records = append(hValue.Records, v2)
	return r, nil
}

func lifecycleReject(h *Host, hValue *Lifecycle, args []string, reason, input string) error {
	before, err := lifecycleSnapshot(h, hValue.Local)
	if err != nil {
		return err
	}
	r, err := lifecycleRun(h, hValue, extended([]string{"spec"}, args), 2, input)
	if err != nil {
		return err
	}
	if err := require(strings.Contains(r.Err, reason), "missing rejection text "+reason+": "+r.Err); err != nil {
		return err
	}
	v, err := lifecycleSnapshot(h, hValue.Local)
	if err != nil {
		return err
	}
	if err := require(equivalent(v, before), "rejected operation changed the board"); err != nil {
		return err
	}
	return nil
}

func lifecycleMutate(h *Host, hValue *Lifecycle, command string, args []string, plain bool, alias, input string) (jsonx.Value, error) {
	argv := []string{alias, command, "--root", hValue.Local.Repo}
	for _, arg := range args {
		argv = append(argv, arg)
	}
	if !plain {
		argv = append(argv, "--json")
	}
	r, err := lifecycleRun(h, hValue, argv, 0, input)
	if err != nil {
		return jsonx.Value{}, err
	}
	var state jsonx.Value
	if plain {
		v, err := parse("null")
		if err != nil {
			return jsonx.Value{}, err
		}
		state = v
	} else {
		v, err := boardJSON(r.Out)
		if err != nil {
			return jsonx.Value{}, err
		}
		state = v
	}
	files, err := lifecycleSnapshot(h, hValue.Local)
	if err != nil {
		return jsonx.Value{}, err
	}
	hValue.Records = append(hValue.Records, files)
	var pointerValue jsonx.Value
	v2, err := h.Fs.Exists(join(hValue.Local.Repo, ".scratch/spec-rubric/latest.json"))
	if err != nil {
		return jsonx.Value{}, err
	}
	if v2 {
		v3, err := field(files, "latest.json")
		if err != nil {
			return jsonx.Value{}, err
		}
		pointerValue = v3
	} else {
		v3, err := parse("{}")
		if err != nil {
			return jsonx.Value{}, err
		}
		pointerValue = v3
	}
	var slug string
	if plain {
		v4, err := field(pointerValue, "slug")
		if err != nil {
			return jsonx.Value{}, err
		}
		slug = rt.Or(v4.AsString(), "")
	} else {
		selected, ok := state.Get("board")
		if !ok {
			selected = state
		}
		v4, err := field(selected, "slug")
		if err != nil {
			return jsonx.Value{}, err
		}
		found := v4.AsString()
		if found == nil {
			v5, err := field(pointerValue, "slug")
			if err != nil {
				return jsonx.Value{}, err
			}
			found = new(rt.Or(v5.AsString(), ""))
		}
		slug = *found
	}
	stored, err := field(files, slug+".db")
	if err != nil {
		return jsonx.Value{}, err
	}
	board, err := firstBoard(stored, "boards")
	if err != nil {
		return jsonx.Value{}, err
	}
	v6, err := boardRun(h, hValue.Local, hValue.Reader, []string{"spec", "status", "--slug", slug, "--json"}, 0)
	if err != nil {
		return jsonx.Value{}, err
	}
	reference, err := boardJSON(v6.Out)
	if err != nil {
		return jsonx.Value{}, err
	}
	v7, err := field(reference, "lock_ok")
	if err != nil {
		return jsonx.Value{}, err
	}
	if err := require(rt.Equal(v7.AsBool(), new(true)), "board lock failed"); err != nil {
		return jsonx.Value{}, err
	}
	v8, err := field(reference, "current_tree_sha")
	if err != nil {
		return jsonx.Value{}, err
	}
	v9, err := field(board, "baseline_tree_sha")
	if err != nil {
		return jsonx.Value{}, err
	}
	if err := require(rt.Equal(v8, v9), "tree mismatch"); err != nil {
		return jsonx.Value{}, err
	}
	v10, err := field(reference, "current_tree_sha")
	if err != nil {
		return jsonx.Value{}, err
	}
	if err := require(digestText(rt.Or(v10.AsString(), "")), "invalid tree digest"); err != nil {
		return jsonx.Value{}, err
	}
	v11, err := field(reference, "current_tree_sha")
	if err != nil {
		return jsonx.Value{}, err
	}
	hValue.Trees = append(hValue.Trees, rt.Or(v11.AsString(), ""))
	v12, err := field(files, slug+".md")
	if err != nil {
		return jsonx.Value{}, err
	}
	markdown := rt.Or(v12.AsString(), "")
	v13, err := boardRun(h, hValue.Local, hValue.Reader, []string{"spec", "status", "--slug", slug}, 0)
	if err != nil {
		return jsonx.Value{}, err
	}
	if err := require(v13.Out == markdown+"\n", "markdown mismatch"); err != nil {
		return jsonx.Value{}, err
	}
	if plain && command != "resume" {
		if err := require(r.Out == markdown+"\n", "plain output mismatch"); err != nil {
			return jsonx.Value{}, err
		}
	}
	if !plain {
		selected2, ok2 := state.Get("board")
		if !ok2 {
			selected2 = state
		}
		if err := require(equivalent(selected2, reference), "state mismatch after "+command+": "+jsonDifference(selected2, reference, "$")); err != nil {
			return jsonx.Value{}, err
		}
	}
	if command == "init" || command == "attach" {
		v14, err := field(pointerValue, "slug")
		if err != nil {
			return jsonx.Value{}, err
		}
		if err := require(rt.Equal(v14.AsString(), new(slug)), "pointer slug mismatch"); err != nil {
			return jsonx.Value{}, err
		}
		v15, err := field(pointerValue, "session_id")
		if err != nil {
			return jsonx.Value{}, err
		}
		v16, err := field(reference, "session_id")
		if err != nil {
			return jsonx.Value{}, err
		}
		if err := require(rt.Equal(v15, v16), "pointer session mismatch"); err != nil {
			return jsonx.Value{}, err
		}
		v17, err := field(pointerValue, "session_id")
		if err != nil {
			return jsonx.Value{}, err
		}
		session := rt.Or(v17.AsString(), "")
		if !(session == "") {
			v18, err := field(files, "sessions/"+session+".json")
			if err != nil {
				return jsonx.Value{}, err
			}
			if err := require(equivalent(v18, pointerValue), "session pointer mismatch"); err != nil {
				return jsonx.Value{}, err
			}
		}
	}
	return reference, nil
}

func firstBoard(snapshot jsonx.Value, key string) (jsonx.Value, error) {
	v, err := field(snapshot, key)
	if err != nil {
		return jsonx.Value{}, err
	}
	if !v.IsList() {
		return jsonx.Value{}, Failure{Message: "missing board rows"}
	}
	items := v.Items()
	if err := require(len(items) > 0, "empty board rows"); err != nil {
		return jsonx.Value{}, err
	}
	return items[0], nil
}

func lifecycleEqual(a, b jsonx.Value, treesA, treesB []string, key string) bool {
	if key == "created_at" || key == "updated_at" || key == "paused_at" {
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
			if !lifecycleEqual(values[i], value, treesA, treesB, keys[i]) {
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
			if !lifecycleEqual(items[i], other2[i], treesA, treesB, "") {
				return false
			}
		}
		return true
	}
	if found := a.AsString(); found != nil {
		found2 := b.AsString()
		if found2 == nil {
			return false
		}
		right := *found2
		if *found == right {
			return true
		}
		for _, tree := range treesA {
			if *found == tree {
				for _, other3 := range treesB {
					if right == other3 {
						return true
					}
				}
			}
		}
		if !strings.Contains(*found, " | Tree: ") || !strings.Contains(right, " | Tree: ") {
			return false
		}
		l := *found
		r := right
		for _, tree2 := range treesA {
			l = rt.Replace(l, tree2[:12], "<short-tree>")
		}
		for _, tree3 := range treesB {
			r = rt.Replace(r, tree3[:12], "<short-tree>")
		}
		return l == r
	}
	return rt.Equal(a, b)
}

func lifecycleCase(h *Host, pair Pair, base, label string) (Lifecycle, Lifecycle, error) {
	v, err := boardFixture(h, base, label+"-reference")
	if err != nil {
		return Lifecycle{}, Lifecycle{}, err
	}
	v3 := Lifecycle{Local: v, Exe: pair.Reference, Reader: pair.Reference, Records: []jsonx.Value{}, Trees: []string{}}
	v2, err := boardFixture(h, base, label+"-candidate")
	if err != nil {
		return Lifecycle{}, Lifecycle{}, err
	}
	return v3, Lifecycle{Local: v2, Exe: pair.Candidate, Reader: pair.Reference, Records: []jsonx.Value{}, Trees: []string{}}, nil
}

func lifecycleFirst() []string {
	return []string{"--slug", "Local Board", "--title", "Local proof board", "--session", "session-one", "--spec", "S1|Inspect the tracked file|cmd:git grep -q fixture README.md"}
}

func lifecycleProgress() []string {
	return []string{"--gap", "Review remaining work | details", "--next", "Inspect the fixture"}
}

func lifecycleMutations(h *Host, hValue *Lifecycle) error {
	first := lifecycleFirst()
	progress := lifecycleProgress()
	board, err := lifecycleMutate(h, hValue, "init", extended(first, []string{"--size=l", "--max-rounds", "7", "--subcheck", "S1|tracked|Track README|cmd:git ls-files --error-unmatch README.md", "--subcheck=S1|read|Review file"}), false, "spec", "")
	if err != nil {
		return err
	}
	v, err := field(board, "slug")
	if err != nil {
		return err
	}
	ok := rt.Equal(v.AsString(), new("local-board"))
	if ok {
		v2, err := field(board, "size")
		if err != nil {
			return err
		}
		ok = rt.Equal(v2.AsString(), new("L"))
	}
	ok2 := ok
	if ok2 {
		v3, err := field(board, "max_rounds")
		if err != nil {
			return err
		}
		ok2 = rt.Equal(v3.AsFloat(), new(float64(7.0)))
	}
	if err := require(ok2, "wrong initial board"); err != nil {
		return err
	}
	addition := []string{"--session=session-one", "--spec", "S2|Review the report|artifact:README.md"}
	if _, err := lifecycleMutate(h, hValue, "add-spec", addition, true, "spec-rubric", ""); err != nil {
		return err
	}
	if err := lifecycleReject(h, hValue, extended([]string{"add-spec"}, addition), "already exists", ""); err != nil {
		return err
	}
	update := extended([]string{"--id", "S1"}, progress)
	if err := lifecycleReject(h, hValue, extended([]string{"update"}, extended(update, []string{"--score", "99"})), "forbidden", ""); err != nil {
		return err
	}
	if err := lifecycleReject(h, hValue, extended([]string{"update"}, extended(update, []string{"--score", "35"})), "anchored", ""); err != nil {
		return err
	}
	if err := lifecycleReject(h, hValue, extended([]string{"update"}, extended(update, []string{"--check", "bad=pass"})), "unknown subcheck", ""); err != nil {
		return err
	}
	if err := lifecycleReject(h, hValue, extended([]string{"update", "--id", "S2"}, extended(progress, []string{"--score", "50", "--artifact", "other.md"})), "artifact override", ""); err != nil {
		return err
	}
	partial, err := lifecycleMutate(h, hValue, "update", extended(update, []string{"--check", "tracked=pass", "--check=read=0"}), false, "spec", "")
	if err != nil {
		return err
	}
	v4, err := firstBoard(partial, "specs")
	if err != nil {
		return err
	}
	v5, err := field(v4, "score")
	if err != nil {
		return err
	}
	if err := require(rt.Equal(v5.AsFloat(), new(float64(40.0))), "partial score mismatch"); err != nil {
		return err
	}
	changed, err := lifecycleMutate(h, hValue, "update", extended(update, []string{"--score=75", "--check", "read=true"}), true, "spec", "")
	if err != nil {
		return err
	}
	v6, err := firstBoard(changed, "specs")
	if err != nil {
		return err
	}
	v7, err := field(v6, "score")
	if err != nil {
		return err
	}
	if err := require(rt.Equal(v7.AsFloat(), new(float64(75.0))), "changed score mismatch"); err != nil {
		return err
	}
	if err := lifecycleReject(h, hValue, []string{"block", "--id", "S2", "--evidence", "brief"}, "evidence", ""); err != nil {
		return err
	}
	blocked, err := lifecycleMutate(h, hValue, "block", []string{"--id", "S2", "--evidence", "Missing review", "--unblock", "Review the file"}, false, "spec", "")
	if err != nil {
		return err
	}
	v8, err := field(blocked, "blocked_ids")
	if err != nil {
		return err
	}
	v9, err := parse("[\"S2\"]")
	if err != nil {
		return err
	}
	if err := require(rt.Equal(v8, v9), "blocked IDs mismatch"); err != nil {
		return err
	}
	pause, err := lifecycleMutate(h, hValue, "pause", []string{"--session", "session-one", "--reason", "  Review tomorrow  "}, false, "spec", "")
	if err != nil {
		return err
	}
	v10, err := field(pause, "pause_reason")
	if err != nil {
		return err
	}
	if err := require(rt.Equal(v10.AsString(), new("Review tomorrow")), "pause reason mismatch"); err != nil {
		return err
	}
	v11, err := lifecycleMutate(h, hValue, "resume", []string{"--slug=local-board"}, false, "spec", "")
	if err != nil {
		return err
	}
	v12, err := field(v11, "paused")
	if err != nil {
		return err
	}
	if err := require(rt.Equal(v12.AsBool(), new(false)), "resume mismatch"); err != nil {
		return err
	}
	if err := lifecycleReject(h, hValue, []string{"attach", "--session", "!"}, "session", ""); err != nil {
		return err
	}
	attached, err := lifecycleMutate(h, hValue, "attach", []string{"--slug", "local-board", "--session", "session:two"}, false, "spec", "")
	if err != nil {
		return err
	}
	v13, err := field(attached, "session_id")
	if err != nil {
		return err
	}
	if err := require(rt.Equal(v13.AsString(), new("sessiontwo")), "attach session mismatch"); err != nil {
		return err
	}
	v14, err := lifecycleSnapshot(h, hValue.Local)
	if err != nil {
		return err
	}
	v15, err := field(v14, "sessions/session-one.json")
	if err != nil {
		return err
	}
	v16, err := field(v15, "slug")
	if err != nil {
		return err
	}
	if err := require(rt.Equal(v16.AsString(), new("local-board")), "old session mismatch"); err != nil {
		return err
	}
	if _, err := lifecycleMutate(h, hValue, "pause", []string{}, true, "spec", ""); err != nil {
		return err
	}
	if _, err := lifecycleMutate(h, hValue, "resume", []string{"--session=sessiontwo"}, true, "spec", ""); err != nil {
		return err
	}
	if err := lifecycleActions(*hValue, "local-board", []string{"init", "add-spec", "update", "update", "block", "pause", "resume", "attach", "pause", "resume"}); err != nil {
		return err
	}
	return nil
}

func lifecycleActions(hValue Lifecycle, slug string, expected []string) error {
	v, err := eventRows(lifecycleDB(hValue.Local, slug))
	if err != nil {
		return err
	}
	if !v.IsList() {
		return Failure{Message: "missing event rows"}
	}
	items := v.Items()
	if err := require(len(items) == len(expected), "event count mismatch"); err != nil {
		return err
	}
	for i := range len(items) {
		v2, err := field(items[i], "action")
		if err != nil {
			return err
		}
		if err := require(rt.Equal(v2.AsString(), new(expected[i])), "event "+strconv.Itoa(i)+" mismatch"); err != nil {
			return err
		}
	}
	return nil
}

func lifecycleInputs(h *Host, hValue *Lifecycle) error {
	base := []string{"--slug", "inputs", "--title", "Multiple sources"}
	spec := `{"id":"S1","title":"Read local file","proof":"git grep -q fixture README.md","gap_to_100":"Check fixture","next_action":"Review the text","subchecks":["Read file",{"id":"found","label":"Find the entry","proof_kind":"cmd","proof_cmd":"git ls-files README.md"}]}`
	if err := h.Fs.WriteText(join(hValue.Local.Repo, "cases.json"), "{\"specs\":["+spec+"]}"); err != nil {
		return err
	}
	init := extended([]string{"init"}, base)
	if err := lifecycleReject(h, hValue, extended(init, []string{"--stdin"}), "duplicate spec id", "["+spec+","+spec+"]"); err != nil {
		return err
	}
	if err := lifecycleReject(h, hValue, extended(init, []string{"--specs-json", "cases.json", "--subcheck", "S1|found|Duplicate"}), "duplicate subcheck", ""); err != nil {
		return err
	}
	input := `[{"id":"S2","title":"Review README","proof_kind":"artifact","proof_cmd":"README.md"}]`
	board, err := lifecycleMutate(h, hValue, "init", extended(base, []string{"--stdin", "--specs-json=cases.json", "--spec", "S3|Inspect index|cmd:git ls-files README.md"}), false, "spec", input)
	if err != nil {
		return err
	}
	v, err := field(board, "total")
	if err != nil {
		return err
	}
	if err := require(rt.Equal(v.AsFloat(), new(float64(3.0))), "wrong spec count"); err != nil {
		return err
	}
	v2, err := firstBoard(board, "specs")
	if err != nil {
		return err
	}
	v3, err := field(v2, "subchecks")
	if err != nil {
		return err
	}
	if !v3.IsList() {
		return Failure{Message: "missing subchecks"}
	}
	items := v3.Items()
	ok := len(items) == 2
	if ok {
		v4, err := field(items[0], "id")
		if err != nil {
			return err
		}
		ok = rt.Equal(v4.AsString(), new("c1"))
	}
	ok2 := ok
	if ok2 {
		v5, err := field(items[1], "id")
		if err != nil {
			return err
		}
		ok2 = rt.Equal(v5.AsString(), new("found"))
	}
	if err := require(ok2, "wrong subchecks"); err != nil {
		return err
	}
	update := extended([]string{"--id", "S1"}, lifecycleProgress())
	updated, err := lifecycleMutate(h, hValue, "update", extended(update, []string{"--check", "c1=pass", "--check", "found=1"}), false, "spec", "")
	if err != nil {
		return err
	}
	v6, err := firstBoard(updated, "specs")
	if err != nil {
		return err
	}
	v7, err := field(v6, "score")
	if err != nil {
		return err
	}
	if err := require(rt.Equal(v7.AsFloat(), new(float64(80.0))), "wrong input score"); err != nil {
		return err
	}
	return nil
}

func lifecycleRefusals(h *Host, hValue *Lifecycle) error {
	second := []string{"--slug", "other", "--session", "session-one", "--title", "Second board", "--spec", "S2|Inspect repository|cmd:git status --short"}
	if _, err := lifecycleMutate(h, hValue, "init", lifecycleFirst(), true, "spec", ""); err != nil {
		return err
	}
	init := extended([]string{"init"}, lifecycleFirst())
	if err := lifecycleReject(h, hValue, init, "already exists", ""); err != nil {
		return err
	}
	if err := lifecycleReject(h, hValue, extended(init, []string{"--force"}), "refusing", ""); err != nil {
		return err
	}
	if err := require(strings.Contains(rt.Or(hValue.Records[len(hValue.Records)-2].AsString(), ""), "--force"), "missing force refusal"); err != nil {
		return err
	}
	if err := lifecycleReject(h, hValue, extended([]string{"init"}, second), "refusing to rebind", ""); err != nil {
		return err
	}
	if _, err := lifecycleMutate(h, hValue, "pause", []string{"--reason", "Hand off session"}, false, "spec", ""); err != nil {
		return err
	}
	if _, err := lifecycleMutate(h, hValue, "init", second, false, "spec", ""); err != nil {
		return err
	}
	v, err := lifecycleSnapshot(h, hValue.Local)
	if err != nil {
		return err
	}
	v2, err := field(v, "sessions/session-one.json")
	if err != nil {
		return err
	}
	v3, err := field(v2, "slug")
	if err != nil {
		return err
	}
	if err := require(rt.Equal(v3.AsString(), new("other")), "wrong rebound session"); err != nil {
		return err
	}
	if _, err := lifecycleMutate(h, hValue, "init", extended(second, []string{"--force", "--confirm-reset"}), false, "spec", ""); err != nil {
		return err
	}
	if err := lifecycleActions(*hValue, "other", []string{"init"}); err != nil {
		return err
	}
	return nil
}

func lifecycleExercise(h *Host, hValue *Lifecycle, label string) error {
	if label == "inputs" {
		if err := lifecycleInputs(h, hValue); err != nil {
			return err
		}
	} else if label == "refusals" {
		if err := lifecycleRefusals(h, hValue); err != nil {
			return err
		}
	} else if err := lifecycleMutations(h, hValue); err != nil {
		return err
	}
	return nil
}

func lifecycleSuite(h *Host, pair Pair, base string) error {
	for _, label := range []string{"mutations", "inputs", "refusals"} {
		a, b, err := lifecycleCase(h, pair, base, label)
		if err != nil {
			return err
		}
		if err := lifecycleExercise(h, &a, label); err != nil {
			return err
		}
		if err := lifecycleExercise(h, &b, label); err != nil {
			return err
		}
		if err := require(!(len(a.Records) == 0) && len(a.Records) == len(b.Records), "lifecycle record count mismatch"); err != nil {
			return err
		}
		for i := range len(a.Records) {
			if err := require(lifecycleEqual(a.Records[i], b.Records[i], a.Trees, b.Trees, ""), "lifecycle "+label+" record "+strconv.Itoa(i)+" mismatch"); err != nil {
				return err
			}
		}
		if err := h.Stdio.Write([]byte("ok: lifecycle " + label + "\n")); err != nil {
			return err
		}
	}
	return nil
}
