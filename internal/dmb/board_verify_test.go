package dmb

import (
	"strings"
	"testing"
)

func Test_BoardVerify_ProofTailsUseTheLastSixHundredUnicodeCharacters(t *testing.T) {
	var suffix strings.Builder
	for range 600 {
		suffix.WriteString("é")
	}
	if proofTail("old"+suffix.String()) != suffix.String() {
		t.Fatal("assert failed: proofTail(\"old\" + suffix.String()) != suffix.String()")
	}
	if proofTail("") != "(no output)" {
		t.Fatal("assert failed: proofTail(\"\") != \"(no output)\"")
	}
}
