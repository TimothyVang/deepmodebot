package dmb

import (
	"encoding/hex"
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_SimStore_SIMStoreFoldsSortedDiskShardsWithAliasAndNormalizedCauseMatching(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Process = sys.SystemProcess()
	if err := h.Fs.MakeDirAll("/repo/.deepmodebot/sim/shards"); err != nil {
		t.Fatal(err)
	}
	if !simPresent(h, "/repo") {
		t.Fatal("assert failed: !simPresent(h, \"/repo\")")
	}
	v, err := simLoad(h, "/repo", SimSourceDisk{})
	if err != nil {
		t.Fatal(err)
	}
	if v != nil {
		t.Fatal("assert failed: v != nil")
	}
	base := "{\"aliases\":{\"old\":\"middle\",\"middle\":\"p1\"},\"problems\":[{\"id\":\"p1\",\"name\":\"A choice\",\"attempts\":[{}]}]}\r\n"
	a := `{"schema_version":1,"proposal_id":"a","problem_id":"old","name":"different","attempt":{"sequence":1}}`
	b := `{"schema_version":1,"proposal_id":"b","problem_id":"other","name":" a   CHOICE ","attempt":{"sequence":2}}`
	if err := h.Fs.WriteText("/repo/.deepmodebot/sim.json", base); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/.deepmodebot/sim/shards/b.json", b); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/.deepmodebot/sim/shards/.gitkeep", ""); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/.deepmodebot/sim/shards/a.json", a); err != nil {
		t.Fatal(err)
	}
	v2, err := simLoad(h, "/repo", SimSourceDisk{})
	if err != nil {
		t.Fatal(err)
	}
	if v2 == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	problems, ok := v2.Value.Get("problems")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if problems.Len() != 1 {
		t.Fatal("assert failed: problems.Len() != 1")
	}
	v3, ok2 := problems.At(0)
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	attemptsValue, ok3 := v3.Get("attempts")
	if !ok3 {
		t.Fatal(rt.NotFound{})
	}
	if attemptsValue.Len() != 3 {
		t.Fatal("assert failed: attemptsValue.Len() != 3")
	}
	v4, ok4 := attemptsValue.At(1)
	if !ok4 {
		t.Fatal(rt.NotFound{})
	}
	v5, ok5 := v4.Get("sequence")
	if !ok5 {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v5.AsInt(), new(1)) {
		t.Fatal("assert failed: !rt.Equal(v5.AsInt(), new(1))")
	}
	v6, ok6 := attemptsValue.At(2)
	if !ok6 {
		t.Fatal(rt.NotFound{})
	}
	v7, ok7 := v6.Get("sequence")
	if !ok7 {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v7.AsInt(), new(2)) {
		t.Fatal("assert failed: !rt.Equal(v7.AsInt(), new(2))")
	}
	sha := hex.EncodeToString(rt.SHA256([]byte(base)))
	first := hex.EncodeToString(rt.SHA256([]byte(a)))
	last := hex.EncodeToString(rt.SHA256([]byte(b)))
	if v2.Sha != hex.EncodeToString(rt.SHA256([]byte(sha+"\na.json:"+first+"\nb.json:"+last))) {
		t.Fatal("assert failed: v2.Sha != hex.EncodeToString(rt.SHA256([]byte(sha + \"\\na.json:\" + first + \"\\nb.json:\" + last)))")
	}
}

func Test_SimStore_SIMStoreHandlesShardOnlyStoresAndRefusesMismatchedOrNestedShards(t *testing.T) {
	doc := `{"schema_version":1,"proposal_id":"x","problem_id":"p","name":" A   choice ","opened_round":7,"attempt":{}}`
	v, err := simFoldRaw(SimRaw{Shards: []rt.Tuple2[string, []byte]{rt.Tuple2[string, []byte]{A: "x.json", B: rulesBytes(doc)}}})
	if err != nil {
		t.Fatal(err)
	}
	if v == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	v2, ok := v.Value.Get("problems")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	problem, ok2 := v2.At(0)
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	v3, ok3 := problem.Get("name")
	if !ok3 {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v3.AsString(), new("A choice")) {
		t.Fatal("assert failed: !rt.Equal(v3.AsString(), new(\"A choice\"))")
	}
	v4, ok4 := problem.Get("opened_round")
	if !ok4 {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v4.AsInt(), new(7)) {
		t.Fatal("assert failed: !rt.Equal(v4.AsInt(), new(7))")
	}
	result := rt.Try(simFoldRaw(SimRaw{Shards: []rt.Tuple2[string, []byte]{rt.Tuple2[string, []byte]{A: "y.json", B: rulesBytes(doc)}}}))
	if result.Err == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	mismatch := result.Err.(SimError)
	if !(strings.Contains(mismatch.Message, "must match shard filename") && mismatch.Fix == simRestore) {
		t.Fatal("assert failed: !(strings.Contains(mismatch.Message, \"must match shard filename\") && mismatch.Fix == simRestore)")
	}
	if rt.Try(simGitPaths([]string{simShards + "/dir/x.json"})).Err == nil {
		t.Fatal("assert failed: rt.Try(simGitPaths([]string{simShards + \"/dir/x.json\"})).Err == nil")
	}
	v5, err := simGitPaths([]string{simShards + "/desktop.ini", simShards + "/b.json", simShards + "/a.json"})
	if err != nil {
		t.Fatal(err)
	}
	if !rt.Equal(v5, []string{simShards + "/a.json", simShards + "/b.json"}) {
		t.Fatal("assert failed: !rt.Equal(v5, []string{simShards + \"/a.json\", simShards + \"/b.json\"})")
	}
}

func Test_SimStore_SIMStoreRejectsSymbolicLinksBeforeReadingAShardOrMainFile(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Process = sys.SystemProcess()
	if err := h.Fs.MakeDirAll("/repo/.deepmodebot/sim/shards"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.Symlink("/outside", "/repo/.deepmodebot/sim/shards/x.json"); err != nil {
		t.Fatal(err)
	}
	result := rt.Try(simLoad(h, "/repo", SimSourceDisk{}))
	if result.Err == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	bad := result.Err.(SimError)
	if bad.Message != "SIM shard x.json must not be a symlink." {
		t.Fatal("assert failed: bad.Message != \"SIM shard x.json must not be a symlink.\"")
	}
	if err := h.Fs.Symlink("/outside", "/repo/.deepmodebot/sim.json"); err != nil {
		t.Fatal(err)
	}
	result2 := rt.Try(simLoad(h, "/repo", SimSourceDisk{}))
	if result2.Err == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	link := result2.Err.(SimError)
	if !strings.Contains(link.Message, "SIM store or") {
		t.Fatal("assert failed: !strings.Contains(link.Message, \"SIM store or\")")
	}
}
