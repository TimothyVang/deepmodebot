package dmb

import (
	"testing"
)

func Test_BoardNote_JournalKeepsTypedFlagsSeparateFromMetadataAndMapsRefutationsToBlockers(t *testing.T) {
	entry, err := parseBoardNote([]string{"--slug", "--pivot", "--probe", "old", "--refuted= failed ", "--spec-id=S2"})
	if err != nil {
		t.Fatal(err)
	}
	if !(entry.Kind == "blocker" && entry.Body == "[refuted] failed" && entry.SpecID == "S2") {
		t.Fatal("assert failed: !(entry.Kind == \"blocker\" && entry.Body == \"[refuted] failed\" && entry.SpecID == \"S2\")")
	}
	v, err := parseBoardNote([]string{"--kind", " Pivot ", "try", "again"})
	if err != nil {
		t.Fatal(err)
	}
	if v.Body != "[pivot] try again" {
		t.Fatal("assert failed: v.Body != \"[pivot] try again\"")
	}
}
