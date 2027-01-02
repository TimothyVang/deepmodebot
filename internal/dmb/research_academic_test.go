package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_ResearchAcademic_ResearchHitsPreserveZeroCitationsAndAnExplicitNegativePeerReviewSignal(t *testing.T) {
	hit := rhHit(RhHit{Source: "catalog", ID: "", Title: "Study", Citations: new(0), PeerReviewed: new(false)})
	if decisionFields(hit).Len() != 5 {
		t.Fatal("assert failed: decisionFields(hit).Len() != 5")
	}
	v, ok := hit.Get("peer_reviewed")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v.AsBool(), new(false)) {
		t.Fatal("assert failed: !rt.Equal(v.AsBool(), new(false))")
	}
	v2, ok2 := hit.Get("citations")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v2.AsInt(), new(0)) {
		t.Fatal("assert failed: !rt.Equal(v2.AsInt(), new(0))")
	}
}

func Test_ResearchAcademic_ResearchTermsAcceptAtMostOneMissInFiveAndNormalizeDOIMarkupAndDates(t *testing.T) {
	if !rhMatchesTerms("four TWO three one", "(one) TWO three, four five") {
		t.Fatal("assert failed: !rhMatchesTerms(\"four TWO three one\", \"(one) TWO three, four five\")")
	}
	if rhMatchesTerms("two three one", "one two three four") {
		t.Fatal("assert failed: rhMatchesTerms(\"two three one\", \"one two three four\")")
	}
	if !rhMatchesTerms("", "... a") {
		t.Fatal("assert failed: !rhMatchesTerms(\"\", \"... a\")")
	}
	if !(rt.Equal(rhYearFromStr(" 2026 Feb "), new(2026)) && rhYearFromStr("20x0") == nil) {
		t.Fatal("assert failed: !(rt.Equal(rhYearFromStr(\" 2026 Feb \"), new(2026)) && rhYearFromStr(\"20x0\") == nil)")
	}
	if rhNormalizeDoi(" DOI: 10.20/X ") != "10.20/X" {
		t.Fatal("assert failed: rhNormalizeDoi(\" DOI: 10.20/X \") != \"10.20/X\"")
	}
	if rhStripHTMLTags(" <b>Some</b>text<br/>") != "Some text" {
		t.Fatal("assert failed: rhStripHTMLTags(\" <b>Some</b>text<br/>\") != \"Some text\"")
	}
	if !rt.Equal(rhDedup([]string{" A B ", "a   b", "C", "D"}, 2), []string{"A B", "C"}) {
		t.Fatal("assert failed: !rt.Equal(rhDedup([]string{\" A B \", \"a   b\", \"C\", \"D\"}, 2), []string{\"A B\", \"C\"})")
	}
}
