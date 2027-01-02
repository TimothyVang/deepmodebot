package main

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_Research_ResearchComparisonsVerifyEngineAndPackageMetadataBeforeNormalization(t *testing.T) {
	doc, err := parse(`{"engine":"go","hits":[{"source":"pypi","extra":"license="}],"elapsed_ms":1}`)
	if err != nil {
		t.Fatal(err)
	}
	v, err := researchOutput(doc, false)
	if err != nil {
		t.Fatal(err)
	}
	v2, err := parse(`{"hits":[{"source":"pypi"}]}`)
	if err != nil {
		t.Fatal(err)
	}
	if !rt.Equal(v, v2) {
		t.Fatal("assert failed: !rt.Equal(v, v2)")
	}
	if rt.Try(researchOutput(doc, true)).Err == nil {
		t.Fatal("assert failed: rt.Try(researchOutput(doc, true)).Err == nil")
	}
	v3, err := parse(`{"engine":"go","elapsed_ms":-1}`)
	if err != nil {
		t.Fatal(err)
	}
	if rt.Try(researchOutput(v3, false)).Err == nil {
		t.Fatal("assert failed: rt.Try(researchOutput(v3, false)).Err == nil")
	}
}
