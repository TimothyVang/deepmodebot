package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_ResearchDispatch_PubMedForwardsOnlyNonemptyDecimalIdentifiersToTheSummaryEndpoint(t *testing.T) {
	if strings.Join(rhPubmedIds([]string{"12", "", "0", "4,5", "23a", "007"}), ",") != "12,0,007" {
		t.Fatal("assert failed: strings.Join(rhPubmedIds([]string{\"12\", \"\", \"0\", \"4,5\", \"23a\", \"007\"}), \",\") != \"12,0,007\"")
	}
}

func Test_ResearchDispatch_ResearchEncodesFormQueriesAndPackageSegmentsSeparately(t *testing.T) {
	if trendingForm("a b+~*") != "a+b%2B%7E*" {
		t.Fatalf("%s", "assert failed: trendingForm(\"a b+~*\") != \"a+b%2B%7E*\"")
	}
	sysValue, pkg := rhPackage(" npm:@group/module:2 later", "other")
	if sysValue != "npm" {
		t.Fatal("assert failed: sysValue != \"npm\"")
	}
	v, _ := rhPathSegment(pkg)
	if v != "%40group%2Fmodule%3A2" {
		t.Fatalf("%s", "assert failed: v != \"%40group%2Fmodule%3A2\"")
	}
	v2, _ := rhPathSegment("~* +")
	if v2 != "~%2A%20%2B" {
		t.Fatalf("%s", "assert failed: v2 != \"~%2A%20%2B\"")
	}
	if rt.Try(rhPathSegment("..")).Err == nil {
		t.Fatal("assert failed: rt.Try(rhPathSegment(\"..\")).Err == nil")
	}
}

func Test_ResearchDispatch_ResearchBuildsOrderedOpenAlexFiltersAndRespectsAPIOverrides(t *testing.T) {
	ctx := RhContext{
		Query:          "a b",
		Limit:          4,
		APIBase:        "http://localhost:1234///",
		Since:          new(uint32(2020)),
		InstitutionIds: []string{"I1", "I2"},
		PeerReviewed:   true,
	}
	filters := "authorships.institutions.lineage:I1|I2,primary_location.source.type:journal|conference,is_retracted:false,from_publication_date:2020-01-01"
	if rhEndpoint(ctx, "https://api.openalex.org", rhOpenalexPath(ctx)) != "http://localhost:1234/works?search=a+b&per-page=4&filter="+trendingForm(filters) {
		t.Fatal("assert failed: rhEndpoint(ctx, \"https://api.openalex.org\", rhOpenalexPath(ctx)) != \"http://localhost:1234/works?search=a+b&per-page=4&filter=\" + trendingForm(filters)")
	}
}
