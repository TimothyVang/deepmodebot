package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_OverlapClaims_ClaimPathsKeepDirectoryBoundariesAndMatchRootClaims(t *testing.T) {
	if !rt.Equal(overlapPaths(" './src//a',`src\\a`,\nsrc//lib/,./"), []string{"src/a", "src/lib/", ""}) {
		t.Fatal("assert failed: !rt.Equal(overlapPaths(\" './src//a',`src\\\\a`,\\nsrc//lib/,./\"), []string{\"src/a\", \"src/lib/\", \"\"})")
	}
	if !(overlapMatch("dir/", "dir") && overlapMatch("dir/a", "dir/")) {
		t.Fatal("assert failed: !(overlapMatch(\"dir/\", \"dir\") && overlapMatch(\"dir/a\", \"dir/\"))")
	}
	if !(!overlapMatch("dir/", "directory/file") && !overlapMatch("dir", "dir/file")) {
		t.Fatal("assert failed: !(!overlapMatch(\"dir/\", \"directory/file\") && !overlapMatch(\"dir\", \"dir/file\"))")
	}
	if !rt.Equal(overlapShared([]string{""}, []string{"lib", "src/a"}), []string{"lib", "src/a"}) {
		t.Fatal("assert failed: !rt.Equal(overlapShared([]string{\"\"}, []string{\"lib\", \"src/a\"}), []string{\"lib\", \"src/a\"})")
	}
}

func Test_OverlapClaims_ClaimChronologyHandlesUnclaimsTiesDatesAndFirstMatchingFields(t *testing.T) {
	v, err := jsonx.Parse(`{"created_at":"b","id":2,"user":{"login":" A "},"body":"<!-- deepmodebot:unclaim -->"}`)
	if err != nil {
		t.Fatal(err)
	}
	v2, err := jsonx.Parse(`{"created_at":"b","id":1,"user":{"login":"a"},"body":"<!-- deepmodebot:claim -->\nexpires: 2030-12-12"}`)
	if err != nil {
		t.Fatal(err)
	}
	v3, err := jsonx.Parse(`{"created_at":"a","id":3,"user":{"login":"B"},"body":"<!-- deepmodebot:claim -->\rPlan: one\rplan: two\rFiles: src/\rExpires: 2028-2-29 UTC"}`)
	if err != nil {
		t.Fatal(err)
	}
	v4, err := jsonx.Parse(`{"created_at":"a","user":{"login":"c"},"body":"<!-- deepmodebot:claim -->\nexpires: 2029-2-29"}`)
	if err != nil {
		t.Fatal(err)
	}
	comments := []jsonx.Value{v, v2, v3, v4}
	claims := overlapClaims(comments, "2028-02-29")
	if !(len(claims) == 1 && claims[0].Plan == "one" && claims[0].Author == "B") {
		t.Fatal("assert failed: !(len(claims) == 1 && claims[0].Plan == \"one\" && claims[0].Author == \"B\")")
	}
	if !(claims[0].Expires == "2028-02-29" && rt.Equal(claims[0].Files, []string{"src/"})) {
		t.Fatal("assert failed: !(claims[0].Expires == \"2028-02-29\" && rt.Equal(claims[0].Files, []string{\"src/\"}))")
	}
	if len(overlapClaims(comments, "2028-03-01")) != 0 {
		t.Fatal("assert failed: len(overlapClaims(comments, \"2028-03-01\")) != 0")
	}
}
