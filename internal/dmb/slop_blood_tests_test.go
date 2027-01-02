package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_SlopBloodTests_BloodTestScopesKeepProductionFlagsVisibleAndTestFixturesInert(t *testing.T) {
	source := `namespace sample
priv fn cmd() -> str { "verify --skip-gates" }
/* test "fake" { */
test "nested" {
    let arg = r#"unbalanced }"#
    assert reject("verify --skip-gates")
    assert reject("${show("}")}")
}
priv fn other() -> str { "jest --passWithNoTests" }
`
	added, hunks := rewardNewFile(source)
	hits := rewardScan("src/a.blood", added, hunks, source, false)
	if !(len(hits) == 2 && hits[0].Line == 2 && hits[1].Line == 9) {
		t.Fatal("assert failed: !(len(hits) == 2 && hits[0].Line == 2 && hits[1].Line == 9)")
	}
	result := slopFixture("src/a.blood", "blood", source)
	if !(result.TestTouched && len(result.Findings) == 0) {
		t.Fatal("assert failed: !(result.TestTouched && len(result.Findings) == 0)")
	}
	if result.Production != 3 {
		t.Fatal("assert failed: result.Production != 3")
	}
}

func Test_SlopBloodTests_BloodStructuralChecksRequireRealAssertionsAndCompleteTestDeclarations(t *testing.T) {
	source := `test "empty" {}
test "no checks" { run() }
test "tautology" { assert true }
test "real" { assert true == run() }
`
	result := slopFixture("src/demo.blood", "blood", source)
	if len(result.Findings) != 3 {
		t.Fatal("assert failed: len(result.Findings) != 3")
	}
	if result.Findings[0].Rule != "test-theater-empty" {
		t.Fatal("assert failed: result.Findings[0].Rule != \"test-theater-empty\"")
	}
	if result.Findings[1].Rule != "test-theater-no-assert" {
		t.Fatal("assert failed: result.Findings[1].Rule != \"test-theater-no-assert\"")
	}
	if result.Findings[2].Rule != "test-theater-tautology" {
		t.Fatal("assert failed: result.Findings[2].Rule != \"test-theater-tautology\"")
	}
	missing := slopFixture("a_test.blood", "blood", `let example = r#"test "fake" {}"#`)
	if missing.Findings[0].Rule != "empty-test-file" {
		t.Fatal("assert failed: missing.Findings[0].Rule != \"empty-test-file\"")
	}
}

func Test_SlopBloodTests_JSTestDeclarationsSurviveRegexCharacterClassesQuotesAndDivision(t *testing.T) {
	js := `test("version", () => {
  const value = src.match(/^\s*version:\s*"([^"]+)"/m)
  const object = /^[\[{]/.test(value)
  assert.equal(size / 2, n)
})`
	if len(slopFixture("a.test.mjs", "mjs", js).Findings) != 0 {
		t.Fatal("assert failed: len(slopFixture(\"a.test.mjs\", \"mjs\", js).Findings) != 0")
	}
	fake := slopFixture("b.test.js", "js", "const re = /test(fake)/")
	if fake.Findings[0].Rule != "empty-test-file" {
		t.Fatal("assert failed: fake.Findings[0].Rule != \"empty-test-file\"")
	}
}

func Test_SlopBloodTests_BloodRewardScanningSeparatesPredicatesAndRuleDataFromExecution(t *testing.T) {
	src := `namespace sample
priv fn inspect(low:str) -> bool {
    if low.contains("cargo ") && low.contains("insta accept") { return true }
    if low.contains("train_dataset=test_dataset") { return true }
    if low.contains("x") { run("cargo insta accept") }
    false
}
priv const ARGS:Vec<str> = [
    "--skip-gates",
]
priv fn launch() { run("jest --update-snapshots") }
test "visual" {
    assert rejected("maxDiffPixels: 5000")
    compare({maxDiffPixels: 5000})
    assert true
}
`
	added, hunks := rewardNewFile(src)
	hits := rewardScan("src/example.blood", added, hunks, src, false)
	if len(hits) != 5 {
		t.Fatal("assert failed: len(hits) != 5")
	}
	if !(hits[0].Line == 5 && hits[1].Line == 9 && hits[2].Line == 11) {
		t.Fatal("assert failed: !(hits[0].Line == 5 && hits[1].Line == 9 && hits[2].Line == 11)")
	}
	if !(hits[3].Line == 14 && hits[4].Line == 15) {
		t.Fatal("assert failed: !(hits[3].Line == 14 && hits[4].Line == 15)")
	}
}

func Test_SlopBloodTests_BloodProductionSharingATestBoundaryAndUnclosedTestsRemainChecked(t *testing.T) {
	source := `test "first" { assert ok() } fn run() { exec("run --no-cov") }
test "broken" {
    exec("runner --skip-validation")
`
	added, hunks := rewardNewFile(source)
	hits := rewardScan("src/a.blood", added, hunks, source, false)
	if !(len(hits) == 2 && hits[0].Line == 1 && hits[1].Line == 3) {
		t.Fatal("assert failed: !(len(hits) == 2 && hits[0].Line == 1 && hits[1].Line == 3)")
	}
}

func Test_SlopBloodTests_JSRewardChecksDistinguishStringFixturesFromLiveAssertions(t *testing.T) {
	source := `write("fake.js","expect(true).toBe(true)")
test("bad", () => expect(true).toBe(true))
`
	added, hunks := rewardNewFile(source)
	hits := rewardScan("a.test.mjs", added, hunks, source, false)
	if !(len(hits) == 1 && hits[0].Line == 2) {
		t.Fatal("assert failed: !(len(hits) == 1 && hits[0].Line == 2)")
	}
}

func Test_SlopBloodTests_OnlyACompleteMatcherTableIsDataAndLookalikeCommandsRemainLive(t *testing.T) {
	var table strings.Builder
	table.WriteString("priv const SKIP_FLAGS: Vec<str> = [\n")
	for _, flag := range skipFlags {
		table.WriteString("    \"" + flag + "\",\n")
	}
	table.WriteString("]\n")
	if rewardBloodData(table.String()).Len() != len(skipFlags) {
		t.Fatal("assert failed: rewardBloodData(table.String()).Len() != len(skipFlags)")
	}
	if rewardBloodData(rt.Replace(table.String(), "SKIP_FLAGS", "RUN_FLAGS")).Len() != 0 {
		t.Fatal("assert failed: rewardBloodData(rt.Replace(table.String(), \"SKIP_FLAGS\", \"RUN_FLAGS\")).Len() != 0")
	}
	if rewardBloodData(rt.Replace(table.String(), "]\n", `    "other",
]
`)).Len() != 0 {
		t.Fatal("assert failed: rewardBloodData(rt.Replace(table.String(), \"]\\n\", `    \"other\",\n]\n`)).Len() != 0")
	}
	source := `let command = "SKIP_FLAGS --skip-validation"
let fake = r#"=> ("P0", "reward-hack-foo""#
    "runner --skip-validation",
`
	added, hunks := rewardNewFile(source)
	hits := rewardScan("src/demo.blood", added, hunks, source, false)
	if !(len(hits) == 2 && hits[0].Line == 1 && hits[1].Line == 3) {
		t.Fatal("assert failed: !(len(hits) == 2 && hits[0].Line == 1 && hits[1].Line == 3)")
	}
}

func Test_SlopBloodTests_BloodChecksKeepRealTestCommandsVisibleAlongsideNegativeFixtures(t *testing.T) {
	src := `test "commands" {
    assert reject("--no-cov")
    run("pytest --no-cov")
    exec("jest --update-snapshots")
}`
	added, hunks := rewardNewFile(src)
	hits := rewardScan("src/demo.blood", added, hunks, src, false)
	if !(len(hits) == 2 && hits[0].Line == 3 && hits[1].Line == 4) {
		t.Fatal("assert failed: !(len(hits) == 2 && hits[0].Line == 3 && hits[1].Line == 4)")
	}
}

func Test_SlopBloodTests_BloodMultilineSourceFixturesDoNotSetVisualOptionsOnTheTestItself(t *testing.T) {
	src := `test "options" {
    let sample = r##"{
        maxDiffPixels: 5000
    }"##
    assert reject(sample)
    compare({maxDiffPixelRatio: 0.5})
}`
	added, hunks := rewardNewFile(src)
	hits := rewardScan("src/demo.blood", added, hunks, src, false)
	if !(len(hits) == 1 && hits[0].Line == 6) {
		t.Fatal("assert failed: !(len(hits) == 1 && hits[0].Line == 6)")
	}
}
