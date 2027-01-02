package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_RouteReroute_RouteExtractionRespectsWrapperOrderFencedRepliesAndPrimaryModePreference(t *testing.T) {
	wrapped, err := routeExtract(`{"response":{"primary_mode":"feature"},"text":{"primary_mode":"other"}}`)
	if err != nil {
		t.Fatal(err)
	}
	if boardDisplay(wrapped, "primary_mode", "") != "feature" {
		t.Fatal("assert failed: boardDisplay(wrapped, \"primary_mode\", \"\") != \"feature\"")
	}
	nested, err := routeExtract(`{"result":"prefix {\"primary_mode\":\"review\"} trailing"}`)
	if err != nil {
		t.Fatal(err)
	}
	if boardDisplay(nested, "primary_mode", "") != "review" {
		t.Fatal("assert failed: boardDisplay(nested, \"primary_mode\", \"\") != \"review\"")
	}
	fenced, err := routeExtract("```json\n{\n \"msg\":\"closed } brace\"}\n```\n{\"primary_mode\":\"ignored\"}")
	if err != nil {
		t.Fatal(err)
	}
	if boardDisplay(fenced, "msg", "") != "closed } brace" {
		t.Fatal("assert failed: boardDisplay(fenced, \"msg\", \"\") != \"closed } brace\"")
	}
	prose, err := routeExtract(`before {"long":"first object is larger"} then {"primary_mode":null} after`)
	if err != nil {
		t.Fatal(err)
	}
	if prose.Lookup("primary_mode") == nil {
		t.Fatal("assert failed: prose.Lookup(\"primary_mode\") == nil")
	}
	largest, err := routeExtract(`before {oops} {"a":1} {"b":"escaped \"} and {"} end`)
	if err != nil {
		t.Fatal(err)
	}
	if boardDisplay(largest, "b", "") != "escaped \"} and {" {
		t.Fatal("assert failed: boardDisplay(largest, \"b\", \"\") != \"escaped \\\"} and {\"")
	}
	result := rt.Try(routeExtract("  "))
	if result.Err == nil {
		t.Fatal("assert failed: result.Err == nil")
	}
	failure, ok := result.Err.(DbError)
	if !(ok && failure.Message == "empty LLM response") {
		t.Fatal("assert failed: !(ok && failure.Message == \"empty LLM response\")")
	}
}

func Test_RouteReroute_RerouteAccumulatesAllTriggersWhileDeduplicatingTechniques(t *testing.T) {
	opts, err := rerouteParse([]string{"--root", ".", "--current-mode", "feature", "--current-size", "none", "--failed-attempts", "2", "--competing-shapes", "3", "--json"})
	if err != nil {
		t.Fatal(err)
	}
	facts, err := jsonx.Parse(`{"diff_size":"S","diff_files":4,"diff_sensitive_paths":["a","b","c","d"],"diff_added_comments":2,"diff_workaround_smells":1}`)
	if err != nil {
		t.Fatal(err)
	}
	report := rerouteEvaluate(opts, facts)
	if !(opts.JSON && report.RerouteNeeded && len(report.Triggers) == 6) {
		t.Fatal("assert failed: !(opts.JSON && report.RerouteNeeded && len(report.Triggers) == 6)")
	}
	if report.Triggers[0] != "diff grew from none to S (4 files)" {
		t.Fatal("assert failed: report.Triggers[0] != \"diff grew from none to S (4 files)\"")
	}
	if report.Triggers[1] != `diff touched sensitive path(s): ["a", "b", "c"]` {
		t.Fatal("assert failed: report.Triggers[1] != `diff touched sensitive path(s): [\"a\", \"b\", \"c\"]`")
	}
	if !rt.Equal(report.AddTechniques, []string{"arena", "no-comments", "security-audit", "self-grill"}) {
		t.Fatal("assert failed: !rt.Equal(report.AddTechniques, []string{\"arena\", \"no-comments\", \"security-audit\", \"self-grill\"})")
	}
	if !rt.Equal(report.AddPrinciples, []string{"attack-the-premise"}) {
		t.Fatal("assert failed: !rt.Equal(report.AddPrinciples, []string{\"attack-the-premise\"})")
	}
	if !(report.RecommendedMode == "investigation" && report.RecommendedSize == "M") {
		t.Fatal("assert failed: !(report.RecommendedMode == \"investigation\" && report.RecommendedSize == \"M\")")
	}
}

func Test_RouteReroute_ReroutePreservesLargerSizesAndAStableRouteWithNoTriggers(t *testing.T) {
	opts, err := rerouteParse([]string{"--root", ".", "--current-mode", "review", "--current-size", "L"})
	if err != nil {
		t.Fatal(err)
	}
	facts, err := jsonx.Parse(`{"diff_size":"S"}`)
	if err != nil {
		t.Fatal(err)
	}
	stable := rerouteEvaluate(opts, facts)
	if !(!stable.RerouteNeeded && stable.RecommendedSize == "L") {
		t.Fatal("assert failed: !(!stable.RerouteNeeded && stable.RecommendedSize == \"L\")")
	}
	opts.Shapes = 2
	if !rt.Equal(rerouteEvaluate(opts, facts).AddTechniques, []string{"architect"}) {
		t.Fatal("assert failed: !rt.Equal(rerouteEvaluate(opts, facts).AddTechniques, []string{\"architect\"})")
	}
	result := rt.Try(rerouteParse([]string{"--failed-attempts", "-1"}))
	if result.Err == nil {
		t.Fatal("assert failed: result.Err == nil")
	}
	failure, ok := result.Err.(DbError)
	if !(ok && failure.Message == "invalid --failed-attempts") {
		t.Fatal("assert failed: !(ok && failure.Message == \"invalid --failed-attempts\")")
	}
	result2 := rt.Try(rerouteParse([]string{"--current-mode"}))
	if result2.Err == nil {
		t.Fatal("assert failed: result2.Err == nil")
	}
	failure2, ok2 := result2.Err.(DbError)
	if !(ok2 && failure2.Message == "missing value for --current-mode") {
		t.Fatal("assert failed: !(ok2 && failure2.Message == \"missing value for --current-mode\")")
	}
}
