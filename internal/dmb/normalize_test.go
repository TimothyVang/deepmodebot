package dmb

import (
	"slices"
	"testing"
)

func Test_Normalize_NormalizationHandlesFullwidthInvisibleAndMixedScriptLetters(t *testing.T) {
	if foldText(unescapeNote("&#xFF21;&#x200B;&#x0430;&#x2013;&#x00E9;"), "") != "Aa-e" {
		t.Fatal("assert failed: foldText(unescapeNote(\"&#xFF21;&#x200B;&#x0430;&#x2013;&#x00E9;\"), \"\") != \"Aa-e\"")
	}
	if foldText(unescapeNote("a&#8203;b"), " ") != "a b" {
		t.Fatal("assert failed: foldText(unescapeNote(\"a&#8203;b\"), \" \") != \"a b\"")
	}
	if unescapeNote("\\u0041\\x42&#67;&#x44;%45&amp;") != "ABCDE&" {
		t.Fatalf("%s", "assert failed: unescapeNote(\"\\\\u0041\\\\x42&#67;&#x44;%45&amp;\") != \"ABCDE&\"")
	}
	if unescapeNote("&#xD800;%q1") != "&#xD800;%q1" {
		t.Fatalf("%s", "assert failed: unescapeNote(\"&#xD800;%q1\") != \"&#xD800;%q1\"")
	}
	if !slices.Contains(decodedForms("VGVzdCBwcm9qZWN0IG1lbW9yeQ=="), "Test project memory") {
		t.Fatal("assert failed: !slices.Contains(decodedForms(\"VGVzdCBwcm9qZWN0IG1lbW9yeQ==\"), \"Test project memory\")")
	}
}
