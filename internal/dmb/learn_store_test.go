package dmb

import (
	"testing"
)

func Test_LearnStore_ClippedTextKeepsWholeCharactersAndTheWantedEnd(t *testing.T) {
	if learnClip("caféé", 4) != "caf [...]" {
		t.Fatal("assert failed: learnClip(\"caféé\", 4) != \"caf [...]\"")
	}
	if learnTail("one two", 3) != "[...] two" {
		t.Fatal("assert failed: learnTail(\"one two\", 3) != \"[...] two\"")
	}
	if learnSquash("  One\n TWO ") != "one two" {
		t.Fatal("assert failed: learnSquash(\"  One\\n TWO \") != \"one two\"")
	}
}
