package dmb

import (
	"slices"
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
)

func Test_ResearchMerge_ResearchMergeKeepsTheRicherDOIRecordInFirstPositionAndUnionsProvenance(t *testing.T) {
	hits, err := jsonx.Parse(`[
        {"doi":"10/A","id":"first","institutions":["Lab","Other"],"retracted":true,"code_urls":["abc"]},
        {"title":"Other","id":"second"},
        {"doi":"10/a","id":"new","institutions":["Main","Lab"],"citations":0,"code_urls":["def","abc"]},
        {"doi":"10/a","id":"tie","institutions":["Lab"],"peer_reviewed":true}
    ]`)
	if err != nil {
		t.Fatal(err)
	}
	merged := rhMerge(simShardValues(hits), false, nil, "")
	if !(len(merged) == 2 && boardDisplay(merged[1], "id", "") == "second") {
		t.Fatal("assert failed: !(len(merged) == 2 && boardDisplay(merged[1], \"id\", \"\") == \"second\")")
	}
	if !(boardDisplay(merged[0], "id", "") == "new" && mcpBool(merged[0], "retracted")) {
		t.Fatal("assert failed: !(boardDisplay(merged[0], \"id\", \"\") == \"new\" && mcpBool(merged[0], \"retracted\"))")
	}
	if strings.Join(visualStrings(merged[0], "institutions"), ",") != "Main,Lab,Other" {
		t.Fatal("assert failed: strings.Join(visualStrings(merged[0], \"institutions\"), \",\") != \"Main,Lab,Other\"")
	}
	if strings.Join(visualStrings(merged[0], "code_urls"), ",") != "def,abc" {
		t.Fatal("assert failed: strings.Join(visualStrings(merged[0], \"code_urls\"), \",\") != \"def,abc\"")
	}
}

func Test_ResearchMerge_ResearchFiltersPrecedeTitleNormalizationAndPreserveUndatedRecords(t *testing.T) {
	hits, err := jsonx.Parse(`[
        {"title":"Test Δ","peer_reviewed":true,"year":2019,"retracted":true},
        {"title":"Test Δ","id":"unreviewed","citations":4},
        {"title":"TEST-Δ","id":"accepted","peer_reviewed":true,"year":2020},
        {"title":"test Δ","id":"same","peer_reviewed":true},
        {"title":"test δ","id":"undated","peer_reviewed":true},
        {"title":"test Δ","doi":"10/A","peer_reviewed":true}
    ]`)
	if err != nil {
		t.Fatal(err)
	}
	merged := rhMerge(simShardValues(hits), true, new(uint32(2020)), "")
	if !(len(merged) == 3 && boardDisplay(merged[0], "id", "") == "accepted") {
		t.Fatal("assert failed: !(len(merged) == 3 && boardDisplay(merged[0], \"id\", \"\") == \"accepted\")")
	}
	if !(!mcpBool(merged[0], "retracted") && boardDisplay(merged[1], "id", "") == "undated") {
		t.Fatal("assert failed: !(!mcpBool(merged[0], \"retracted\") && boardDisplay(merged[1], \"id\", \"\") == \"undated\")")
	}
	if boardDisplay(merged[2], "doi", "") != "10/A" {
		t.Fatal("assert failed: boardDisplay(merged[2], \"doi\", \"\") != \"10/A\"")
	}
}

func Test_ResearchMerge_ResearchQuarantineExposesOnlySanitizedIdentifiersAndRuleNames(t *testing.T) {
	hits, err := jsonx.Parse(`[{"title":"Example"},{"source":"test","id":"<|system|>","summary":"<|im_start|>","url":"example"}]`)
	if err != nil {
		t.Fatal(err)
	}
	clean, bad := rhQuarantine(simShardValues(hits))
	if !(len(clean) == 1 && len(bad) == 1) {
		t.Fatal("assert failed: !(len(clean) == 1 && len(bad) == 1)")
	}
	if !(decisionFields(bad[0]).Len() == 4 && boardDisplay(bad[0], "source", "") == "test") {
		t.Fatal("assert failed: !(decisionFields(bad[0]).Len() == 4 && boardDisplay(bad[0], \"source\", \"\") == \"test\")")
	}
	if !(boardDisplay(bad[0], "url", "") == "example" && boardDisplay(bad[0], "id", "missing") == "") {
		t.Fatal("assert failed: !(boardDisplay(bad[0], \"url\", \"\") == \"example\" && boardDisplay(bad[0], \"id\", \"missing\") == \"\")")
	}
	if !slices.Contains(visualStrings(bad[0], "rules"), "chat-template-delimiter") {
		t.Fatal("assert failed: !slices.Contains(visualStrings(bad[0], \"rules\"), \"chat-template-delimiter\")")
	}
	if strings.Contains(jsonx.Encode(bad), "<|") {
		t.Fatal("assert failed: strings.Contains(jsonx.Encode(bad), \"<|\")")
	}
}
