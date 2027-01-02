package dmb

import (
	"testing"
)

func Test_Route_RouteTermsMatchPluralsHyphenatedPhrasesAndNumberedStandardsAtWordBoundaries(t *testing.T) {
	if !routeHit("library", "libraries") {
		t.Fatal("assert failed: !routeHit(\"library\", \"libraries\")")
	}
	if !routeHit("open source", "Open-Source") {
		t.Fatal("assert failed: !routeHit(\"open source\", \"Open-Source\")")
	}
	if !routeHit("rfc", "RFC-9110") {
		t.Fatal("assert failed: !routeHit(\"rfc\", \"RFC-9110\")")
	}
	if routeHit("rust", "trust") {
		t.Fatal("assert failed: routeHit(\"rust\", \"trust\")")
	}
}
