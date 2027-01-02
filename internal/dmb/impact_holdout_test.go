package dmb

import (
	"testing"
)

func Test_ImpactHoldout_HoldoutSimilarityUsesMatchingSubsequencesIncludingRepeatedCharacters(t *testing.T) {
	if !leaseNear("123456789x", "123456789y") {
		t.Fatal("assert failed: !leaseNear(\"123456789x\", \"123456789y\")")
	}
	if leaseNear("12345678xx", "12345678yy") {
		t.Fatal("assert failed: leaseNear(\"12345678xx\", \"12345678yy\")")
	}
	if leaseNear("abcde", "edcba") {
		t.Fatal("assert failed: leaseNear(\"abcde\", \"edcba\")")
	}
	if !leaseNear("one two three four five six", "one two three four five six ok") {
		t.Fatal("assert failed: !leaseNear(\"one two three four five six\", \"one two three four five six ok\")")
	}
}
