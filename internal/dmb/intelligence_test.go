package dmb

import (
	"strings"
	"testing"
)

func Test_Intelligence_IntelligenceRecognizesBloodTestModulesWithoutMarkingProductionFilesAsTests(t *testing.T) {
	for _, name := range []string{"foo_test.blood", "foo_tests.blood", "test_foo.blood", "foo.spec.blood", "tests.blood"} {
		if !intelTestFile("native/blood/" + name) {
			t.Fatal("assert failed: !intelTestFile(\"native/blood/\" + name)")
		}
	}
	if intelTestFile("native/blood/latest.blood") {
		t.Fatal("assert failed: intelTestFile(\"native/blood/latest.blood\")")
	}
}

func Test_Intelligence_TaskMatchingKeepsPathsIntactAndIdentifiesTestDirectories(t *testing.T) {
	if strings.Join(intelWords("Edit ./src/Lib.rs, in test_tools"), ",") != "edit,./src/lib.rs,test_tools" {
		t.Fatal("assert failed: strings.Join(intelWords(\"Edit ./src/Lib.rs, in test_tools\"), \",\") != \"edit,./src/lib.rs,test_tools\"")
	}
	if !intelTestFile("src/__tests__/a.ts") {
		t.Fatal("assert failed: !intelTestFile(\"src/__tests__/a.ts\")")
	}
	if intelTestFile("src/latest/data.rs") {
		t.Fatal("assert failed: intelTestFile(\"src/latest/data.rs\")")
	}
}
