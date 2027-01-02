package main

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_TrendingNet_SearchQueryDecodingAcceptsFormAndPercentEncoding(t *testing.T) {
	v, err := queryText("topic%3Anotes+stars%3a%3E100")
	if err != nil {
		t.Fatal(err)
	}
	if v != topic {
		t.Fatal("assert failed: v != topic")
	}
	v2, err := queryText("%2B%20")
	if err != nil {
		t.Fatal(err)
	}
	if v2 != "+ " {
		t.Fatal("assert failed: v2 != \"+ \"")
	}
	if rt.Try(queryText("%2")).Err == nil {
		t.Fatalf("%s", "assert failed: rt.Try(queryText(\"%2\")).Err == nil")
	}
}
