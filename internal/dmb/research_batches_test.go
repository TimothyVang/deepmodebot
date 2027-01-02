package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_ResearchBatches_ResearchBatchesPreserveSourceOrderAndDistinguishEmptySuccessesFromErrors(t *testing.T) {
	var rows rt.Map[int, RhBatch]
	rows.Insert(3, RhBatch{Hits: []jsonx.Value{cockpitStr("b")}})
	rows.Insert(2, RhBatch{Error: new("offline")})
	rows.Insert(1, RhBatch{})
	rows.Insert(0, RhBatch{Hits: []jsonx.Value{cockpitStr("a")}})
	out := RhBatches{}
	rhCollectBatches([]string{"one", "empty", "bad", "two"}, rows, &out)
	if strings.Join(out.Succeeded, ",") != "one,empty,two" {
		t.Fatal("assert failed: strings.Join(out.Succeeded, \",\") != \"one,empty,two\"")
	}
	if tourRows(out.Hits).Encode() != `["a","b"]` {
		t.Fatal("assert failed: tourRows(out.Hits).Encode() != `[\"a\",\"b\"]`")
	}
	if len(out.Errors) != 1 {
		t.Fatal("assert failed: len(out.Errors) != 1")
	}
	if boardDisplay(out.Errors[0], "source", "") != "bad" {
		t.Fatal("assert failed: boardDisplay(out.Errors[0], \"source\", \"\") != \"bad\"")
	}
}

func Test_ResearchBatches_ResearchBatchesNormalizeInstitutionKeysAndRejectMalformedCacheRows(t *testing.T) {
	ctx := RhContext{Query: "topic", Limit: 3, UniversityQuery: " Uni ", APIBase: "base", InstitutionIds: []string{"x"}}
	if rhSourceKey(ctx, "src") != netCacheKey("base:uni:src", "topic", 3, false, nil, []string{"x"}) {
		t.Fatal("assert failed: rhSourceKey(ctx, \"src\") != netCacheKey(\"base:uni:src\", \"topic\", 3, false, nil, []string{\"x\"})")
	}
	if rt.Try(rhCachedHits(tourRows([]jsonx.Value{jsonx.Value{}}))).Err == nil {
		t.Fatal("assert failed: rt.Try(rhCachedHits(tourRows([]jsonx.Value{jsonx.Value{}}))).Err == nil")
	}
	value := rhHit(RhHit{Source: "src", ID: "1", Title: "Paper"})
	v, err := rhCachedHits(tourRows([]jsonx.Value{value}))
	if err != nil {
		t.Fatal(err)
	}
	if len(v) != 1 {
		t.Fatal("assert failed: len(v) != 1")
	}
	uni := rhUniversityJSON(RhUniversity{Query: "U", OpenalexID: "I1", Name: "Uni"})
	if uni.Lookup("ror") != nil {
		t.Fatal("assert failed: uni.Lookup(\"ror\") != nil")
	}
}
