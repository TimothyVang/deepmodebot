package main

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_Snapshots_BoardComparisonDropsOnlyAValidProofFingerprint(t *testing.T) {
	sha := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	kept, err := parse(`{"specs":[{"id":"S1","stale":false}]}`)
	if err != nil {
		t.Fatal(err)
	}
	v, err := boardJSON(`{"specs":[{"id":"S1","current_proof_sha":"` + sha + `","stale":false}]}`)
	if err != nil {
		t.Fatal(err)
	}
	if !equivalent(v, kept) {
		t.Fatal("assert failed: !equivalent(v, kept)")
	}
	v2, err := boardJSON(`{"specs":[{"id":"S1","extra":1,"stale":false}]}`)
	if err != nil {
		t.Fatal(err)
	}
	if equivalent(v2, kept) {
		t.Fatal("assert failed: equivalent(v2, kept)")
	}
	if rt.Try(boardJSON(`{"specs":[{"current_proof_sha":""}]}`)).Err == nil {
		t.Fatal("assert failed: rt.Try(boardJSON(`{\"specs\":[{\"current_proof_sha\":\"\"}]}`)).Err == nil")
	}
	v3, err := parse(`{"specs":[{"id":"S2","stale":false}]}`)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(jsonDifference(kept, v3, "$"), "$.specs[0].id") {
		t.Fatal("assert failed: !strings.HasPrefix(jsonDifference(kept, v3, \"$\"), \"$.specs[0].id\")")
	}
}

func Test_Snapshots_WorkspaceMapComparisonDropsOnlyAPositiveDatabaseSize(t *testing.T) {
	mapValue := "repo: repo [master] | files:3 syms:1 | db:156.0KB\nroot: /repo"
	if withoutMapSize(mapValue) != withoutMapSize(rt.Replace(mapValue, "156.0", "124.0")) {
		t.Fatal("assert failed: withoutMapSize(mapValue) != withoutMapSize(rt.Replace(mapValue, \"156.0\", \"124.0\"))")
	}
	if withoutMapSize(mapValue) == withoutMapSize(rt.Replace(mapValue, "files:3", "files:4")) {
		t.Fatal("assert failed: withoutMapSize(mapValue) == withoutMapSize(rt.Replace(mapValue, \"files:3\", \"files:4\"))")
	}
	if withoutMapSize(mapValue) == withoutMapSize(rt.Replace(mapValue, "156.0", "0.0")) {
		t.Fatal("assert failed: withoutMapSize(mapValue) == withoutMapSize(rt.Replace(mapValue, \"156.0\", \"0.0\"))")
	}
	if withoutMapSize(mapValue) == withoutMapSize(rt.Replace(mapValue, "156.0", "none")) {
		t.Fatal("assert failed: withoutMapSize(mapValue) == withoutMapSize(rt.Replace(mapValue, \"156.0\", \"none\"))")
	}
}

func Test_Snapshots_SnapshotComparisonValidatesTimeAndTreeFieldsWithoutIgnoringOtherDifferences(t *testing.T) {
	one, err := parse(`{"created_at":1.25,"paused_at":0,"id":3}`)
	if err != nil {
		t.Fatal(err)
	}
	v, err := parse(`{"id":3,"created_at":2.5,"paused_at":0}`)
	if err != nil {
		t.Fatal(err)
	}
	if !snapshotEqual(one, v, false, "") {
		t.Fatal("assert failed: !snapshotEqual(one, v, false, \"\")")
	}
	v2, err := parse(`{"id":4,"created_at":2.5,"paused_at":0}`)
	if err != nil {
		t.Fatal(err)
	}
	if snapshotEqual(one, v2, false, "") {
		t.Fatal("assert failed: snapshotEqual(one, v2, false, \"\")")
	}
	v3, err := parse(`{"id":3,"created_at":2.5,"paused_at":1}`)
	if err != nil {
		t.Fatal(err)
	}
	if snapshotEqual(one, v3, false, "") {
		t.Fatal("assert failed: snapshotEqual(one, v3, false, \"\")")
	}
	v4, err := parse(`{"id":3,"created_at":-1,"paused_at":0}`)
	if err != nil {
		t.Fatal(err)
	}
	if snapshotEqual(one, v4, false, "") {
		t.Fatal("assert failed: snapshotEqual(one, v4, false, \"\")")
	}
	if snapshotEqual(jsonx.Value{}, jsonx.Value{}, true, "current_tree_sha") {
		t.Fatal("assert failed: snapshotEqual(jsonx.Value{}, jsonx.Value{}, true, \"current_tree_sha\")")
	}
}
