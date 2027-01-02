package dmb

import (
	"testing"
)

func Test_HTTPBoxes_SandboxNamesAreSafeSingleComponentsWithASCIIAlphanumericPrefixes(t *testing.T) {
	for _, name := range []string{"", "_name", "-name", ".git", "x..y", "x/y", "x\\y", "a:b", "a b"} {
		if boxValidName(name) {
			t.Fatal("assert failed: boxValidName(name)")
		}
	}
	if !boxValidName("demo_1.v2-test") {
		t.Fatal("assert failed: !boxValidName(\"demo_1.v2-test\")")
	}
}
