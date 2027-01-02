package main

import (
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

const startProof string = "S1|Answer returns 42|cmd:git grep -q 42 -- app.ts"

func startText(h *Host, hValue *History, args []string, status byte) (string, error) {
	argv := extended([]string{"start"}, args)
	if status != 0 {
		argv = append(argv, "--json")
	}
	r, err := recorded(h, hValue, argv, status, []string{})
	if err != nil {
		return "", err
	}
	if status != 0 {
		return r.Err, nil
	}
	if err := require(r.Err == "", "start stderr: "+r.Err); err != nil {
		return "", err
	}
	return r.Out, nil
}

func startJSON(h *Host, hValue *History, args, env []string) (jsonx.Value, error) {
	argv := extended([]string{"start"}, args)
	argv = append(argv, "--json")
	r, err := recorded(h, hValue, argv, 0, env)
	if err != nil {
		return jsonx.Value{}, err
	}
	if err := require(r.Err == "", "start stderr: "+r.Err); err != nil {
		return jsonx.Value{}, err
	}
	doc, err := parse(r.Out)
	if err != nil {
		return jsonx.Value{}, err
	}
	v, err := field(doc, "ok")
	if err != nil {
		return jsonx.Value{}, err
	}
	ok := rt.Equal(v.AsBool(), new(true))
	if ok {
		v2, err := field(doc, "root")
		if err != nil {
			return jsonx.Value{}, err
		}
		ok = rt.Equal(v2.AsString(), new(hValue.Local.Repo))
	}
	if err := require(ok, "wrong start root or status"); err != nil {
		return jsonx.Value{}, err
	}
	board, err := field(doc, "board")
	if err != nil {
		return jsonx.Value{}, err
	}
	if !rt.Equal(board, jsonx.Value{}) {
		slug, err := readback(h, *hValue, board)
		if err != nil {
			return jsonx.Value{}, err
		}
		v3, err := field(board, "lock_ok")
		if err != nil {
			return jsonx.Value{}, err
		}
		if err := require(rt.Equal(v3.AsBool(), new(true)), "start lock missing"); err != nil {
			return jsonx.Value{}, err
		}
		events, err := eventRows(journalDB(hValue.Local, slug))
		if err != nil {
			return jsonx.Value{}, err
		}
		hValue.Records = append(hValue.Records, events)
		if _, err := pointer(h, hValue, "latest.json"); err != nil {
			return jsonx.Value{}, err
		}
	}
	return doc, nil
}

func startIdle(h *Host, hValue *History) error {
	v, err := startText(h, hValue, []string{"-h"}, 0)
	if err != nil {
		return err
	}
	if err := require(strings.Contains(v, "Usage: dmb start"), "start help"); err != nil {
		return err
	}
	v2, err := startText(h, hValue, []string{}, 0)
	if err != nil {
		return err
	}
	if err := require(strings.Contains(v2, "no active spec board"), "idle output"); err != nil {
		return err
	}
	idle, err := startJSON(h, hValue, []string{}, []string{})
	if err != nil {
		return err
	}
	v3, err := field(idle, "mode")
	if err != nil {
		return err
	}
	if err := require(rt.Equal(v3.AsString(), new("idle")), "wrong idle mode"); err != nil {
		return err
	}
	for _, key := range []string{"board", "workspace_intelligence", "workspace_map"} {
		v4, err := field(idle, key)
		if err != nil {
			return err
		}
		if err := require(rt.Equal(v4, jsonx.Value{}), "unexpected idle "+key); err != nil {
			return err
		}
	}
	fact := "The answer lives in app.ts."
	if _, err := boardRun(h, hValue.Local, hValue.Reference, []string{"memory", "put", "--root", hValue.Local.Repo, "--key", "answer", "--kind", "fact", "--priority", "0", "--content", fact}, 0); err != nil {
		return err
	}
	args := []string{"--map", "--title", "Inspect answer in app.ts"}
	context, err := startJSON(h, hValue, args, []string{})
	if err != nil {
		return err
	}
	mapValue, err := field(context, "workspace_map")
	if err != nil {
		return err
	}
	ok := strings.Contains(rt.Or(mapValue.AsString(), ""), "README.md")
	if ok {
		v4, err := startJSON(h, hValue, []string{}, []string{})
		if err != nil {
			return err
		}
		v5, err := field(v4, "workspace_map")
		if err != nil {
			return err
		}
		ok = rt.Equal(v5, mapValue)
	}
	if err := require(ok, "missing cached workspace map"); err != nil {
		return err
	}
	v6, err := field(context, "memory")
	if err != nil {
		return err
	}
	item, err := firstOf(v6, "items")
	if err != nil {
		return err
	}
	v7, err := field(item, "key")
	if err != nil {
		return err
	}
	ok2 := rt.Equal(v7.AsString(), new("answer"))
	if ok2 {
		v8, err := field(context, "workspace_intelligence")
		if err != nil {
			return err
		}
		ok2 = !rt.Equal(v8, jsonx.Value{})
	}
	if err := require(ok2, "missing workspace context"); err != nil {
		return err
	}
	v9, err := startText(h, hValue, args, 0)
	if err != nil {
		return err
	}
	if err := require(strings.Contains(v9, fact), "missing memory in text output"); err != nil {
		return err
	}
	return nil
}

func startExplicit(h *Host, hValue *History) error {
	args := []string{"--root", hValue.Local.Repo, "--slug", "dw-test", "--title", "Return 42", "--session", "sess-1", "--spec", startProof}
	init, err := startJSON(h, hValue, args, []string{})
	if err != nil {
		return err
	}
	board, err := field(init, "board")
	if err != nil {
		return err
	}
	v, err := field(init, "mode")
	if err != nil {
		return err
	}
	ok := rt.Equal(v.AsString(), new("init"))
	if ok {
		v2, err := field(board, "slug")
		if err != nil {
			return err
		}
		ok = rt.Equal(v2.AsString(), new("dw-test"))
	}
	ok2 := ok
	if ok2 {
		v3, err := field(board, "session_id")
		if err != nil {
			return err
		}
		ok2 = rt.Equal(v3.AsString(), new("sess-1"))
	}
	if err := require(ok2, "explicit start failed"); err != nil {
		return err
	}
	errorValue, err := startText(h, hValue, args, 2)
	if err != nil {
		return err
	}
	if err := require(strings.Contains(errorValue, "exists") || strings.Contains(errorValue, "reset") || strings.Contains(errorValue, "already"), "missing board conflict"); err != nil {
		return err
	}
	if _, err := boardRun(h, hValue.Local, hValue.Reference, []string{"spec", "pause", "--slug", "dw-test", "--reason", "Await review"}, 0); err != nil {
		return err
	}
	resumed, err := startJSON(h, hValue, []string{"--session=sess-2", "--slug=dw-test"}, []string{})
	if err != nil {
		return err
	}
	v4, err := field(resumed, "mode")
	if err != nil {
		return err
	}
	ok3 := rt.Equal(v4.AsString(), new("resumed"))
	if ok3 {
		v5, err := field(resumed, "board")
		if err != nil {
			return err
		}
		v6, err := field(v5, "session_id")
		if err != nil {
			return err
		}
		ok3 = rt.Equal(v6.AsString(), new("sess-2"))
	}
	if err := require(ok3, "session transfer failed"); err != nil {
		return err
	}
	v7, err := field(resumed, "banner")
	if err != nil {
		return err
	}
	ok4 := !(rt.Or(v7.AsString(), "") == "")
	if ok4 {
		v8, err := startText(h, hValue, []string{}, 0)
		if err != nil {
			return err
		}
		ok4 = strings.Contains(v8, "dw-test")
	}
	if err := require(ok4, "missing resume banner"); err != nil {
		return err
	}
	return nil
}

func startCase(h *Host, hValue *History, label string) error {
	switch label {
	case "idle":
		if err := startIdle(h, hValue); err != nil {
			return err
		}
	case "explicit":
		if err := startExplicit(h, hValue); err != nil {
			return err
		}
	case "derived":
		if err := h.Fs.WriteText(join(hValue.Local.Repo, "cases.json"), `{"specs":[{"id":"S0","title":"Read file","proof":"git ls-files app.ts","subchecks":["Find answer"]}]}`); err != nil {
			return err
		}
		env := []string{"CODEX_THREAD_ID=fixture-session"}
		doc, err := startJSON(h, hValue, []string{"--title=  Return... 42!!", "--size=M", "--specs-json=cases.json", "--spec=" + startProof, "--spec", "S2|Inspect docs|cmd:git ls-files README.md"}, env)
		if err != nil {
			return err
		}
		board, err := field(doc, "board")
		if err != nil {
			return err
		}
		if err := count(board, "total", 3); err != nil {
			return err
		}
		v, err := field(board, "slug")
		if err != nil {
			return err
		}
		ok := rt.Equal(v.AsString(), new("return-42"))
		if ok {
			v2, err := field(board, "session_id")
			if err != nil {
				return err
			}
			ok = rt.Equal(v2.AsString(), new("fixture-session"))
		}
		if err := require(ok, "derived slug or implicit session"); err != nil {
			return err
		}
		v3, err := startJSON(h, hValue, []string{}, env)
		if err != nil {
			return err
		}
		v4, err := field(v3, "mode")
		if err != nil {
			return err
		}
		if err := require(rt.Equal(v4.AsString(), new("resumed")), "implicit resume failed"); err != nil {
			return err
		}
	case "invalid":
		v2, err := startText(h, hValue, []string{"--spec", startProof, "--spec", startProof}, 2)
		if err != nil {
			return err
		}
		if err := require(strings.Contains(v2, "duplicate spec id"), "missing duplicate spec error"); err != nil {
			return err
		}
		v5, err := h.Fs.Exists(journalDB(hValue.Local, "deepwork"))
		if err != nil {
			return err
		}
		if err := require(!v5, "invalid start created database"); err != nil {
			return err
		}
		v6, err := startJSON(h, hValue, []string{"--spec", startProof}, []string{})
		if err != nil {
			return err
		}
		board2, err := field(v6, "board")
		if err != nil {
			return err
		}
		v7, err := field(board2, "slug")
		if err != nil {
			return err
		}
		ok2 := rt.Equal(v7.AsString(), new("deepwork"))
		if ok2 {
			v8, err := field(board2, "title")
			if err != nil {
				return err
			}
			ok2 = rt.Equal(v8.AsString(), new("deepwork"))
		}
		if err := require(ok2, "default board name"); err != nil {
			return err
		}
	default:
		return Failure{Message: "unknown start case " + label}
	}
	return nil
}

func startupSuite(h *Host, pair Pair, base string) error {
	for _, label := range []string{"idle", "explicit", "derived", "invalid"} {
		local, err := boardFixture(h, base, label)
		if err != nil {
			return err
		}
		if err := h.Fs.WriteText(join(local.Repo, ".gitignore"), "/.scratch/\n"); err != nil {
			return err
		}
		if err := h.Fs.WriteText(join(local.Repo, "app.ts"), "export function answer() { return 42; }\n"); err != nil {
			return err
		}
		if _, err := commitFixture(h, local, "Track the answer"); err != nil {
			return err
		}
		expected := History{Local: rt.Clone(local), Exe: pair.Reference, Reference: pair.Reference, Records: []jsonx.Value{}}
		if err := startCase(h, &expected, label); err != nil {
			return err
		}
		scratch := join(local.Repo, ".scratch")
		v, err := h.Fs.Exists(scratch)
		if err != nil {
			return err
		}
		if v {
			if err := h.Fs.Rename(scratch, join(local.Home, "reference-scratch")); err != nil {
				return err
			}
		}
		exe := join(local.Home, "dmb"+sys.ExeSuffix)
		if _, err := h.Fs.CopyFile(pair.Candidate, exe); err != nil {
			return err
		}
		if sys.Target() != sys.Windows {
			v2, err := run(h, "/bin/chmod", []string{"700", exe})
			if err != nil {
				return err
			}
			if _, err := success(v2); err != nil {
				return err
			}
		}
		actual := History{Local: rt.Clone(local), Exe: exe, Reference: pair.Reference, Records: []jsonx.Value{}}
		if err := startCase(h, &actual, label); err != nil {
			return err
		}
		if err := compareHistory(label, actual, expected, false); err != nil {
			return err
		}
		if err := h.Stdio.Write([]byte("ok: start " + label + " board scenario\n")); err != nil {
			return err
		}
	}
	return nil
}
