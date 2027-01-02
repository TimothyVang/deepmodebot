package dmb

import (
	"testing"
)

func Test_Start_StartDerivesABoundedASCIIBoardSlug(t *testing.T) {
	if startSlug("  One_two 123 !!") != "one-two-123" {
		t.Fatal("assert failed: startSlug(\"  One_two 123 !!\") != \"one-two-123\"")
	}
	if startSlug("...") != "deepwork" {
		t.Fatal("assert failed: startSlug(\"...\") != \"deepwork\"")
	}
	if len(startSlug("12345678901234567890123456789012345678901234567--abc")) != 47 {
		t.Fatal("assert failed: len(startSlug(\"12345678901234567890123456789012345678901234567--abc\")) != 47")
	}
}
