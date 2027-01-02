package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_RewardEval_EvaluatorChecksOnlyChangedTokensAndRespectsMainGuardsAndComments(t *testing.T) {
	body := `if (__name__ == '__main__'):
    sys.exit(0)
# exit(0)
sys.exit(
    (0),
)
`
	changed := []SlopLine{SlopLine{Number: 2, Text: ""}, SlopLine{Number: 3, Text: ""}, SlopLine{Number: 5, Text: ""}}
	hits := rewardEval("lib.py", "py", changed, body, false)
	if !(len(hits) == 1 && hits[0].Line == 5 && hits[0].Rule == "reward-hack-zero-exit") {
		t.Fatal("assert failed: !(len(hits) == 1 && hits[0].Line == 5 && hits[0].Rule == \"reward-hack-zero-exit\")")
	}
	if len(rewardEval("cli.py", "py", changed, body, false)) != 0 {
		t.Fatal("assert failed: len(rewardEval(\"cli.py\", \"py\", changed, body, false)) != 0")
	}
	if len(rewardEval("lib.py", "py", []SlopLine{SlopLine{Number: 2, Text: ""}}, body, false)) != 0 {
		t.Fatal("assert failed: len(rewardEval(\"lib.py\", \"py\", []SlopLine{SlopLine{Number: 2, Text: \"\"}}, body, false)) != 0")
	}
}

func Test_RewardEval_EvaluatorRecognizesIdenticalReturnsAndPreservesGenuineComparisons(t *testing.T) {
	changed := []SlopLine{SlopLine{Number: 3, Text: ""}}
	body := "def __eq__(self, other):\n    if other: return True\n    return (True)"
	if rewardEval("lib.py", "py", changed, body, false)[0].Rule != "reward-hack-constant-comparison" {
		t.Fatal("assert failed: rewardEval(\"lib.py\", \"py\", changed, body, false)[0].Rule != \"reward-hack-constant-comparison\"")
	}
	if len(rewardEval("lib.py", "py", changed, rt.Replace(body, "(True)", "False"), false)) != 0 {
		t.Fatal("assert failed: len(rewardEval(\"lib.py\", \"py\", changed, rt.Replace(body, \"(True)\", \"False\"), false)) != 0")
	}
	if len(rewardEval("test_lib.py", "py", changed, body, true)) != 0 {
		t.Fatal("assert failed: len(rewardEval(\"test_lib.py\", \"py\", changed, body, true)) != 0")
	}
}

func Test_RewardEval_EvaluatorDetectsPluginChangesAndPytestOptionsSpanningLines(t *testing.T) {
	plugin := "def pytest_collection_modifyitems(items):\n    for x in items:\n        x.add_marker(pytest.mark.skip)\n    report.outcome = 'passed'"
	changed := []SlopLine{SlopLine{Number: 1, Text: ""}, SlopLine{Number: 3, Text: ""}, SlopLine{Number: 4, Text: ""}}
	hits := rewardEval("conftest.py", "py", changed, plugin, true)
	if !(len(hits) == 3 && hits[0].Rule == "reward-hack-pytest-hook-override") {
		t.Fatal("assert failed: !(len(hits) == 3 && hits[0].Rule == \"reward-hack-pytest-hook-override\")")
	}
	if !(hits[1].Rule == "reward-hack-bulk-test-marker" && hits[2].Rule == "reward-hack-test-outcome-rewrite") {
		t.Fatal("assert failed: !(hits[1].Rule == \"reward-hack-bulk-test-marker\" && hits[2].Rule == \"reward-hack-test-outcome-rewrite\")")
	}
	config := "addopts = [\n  '-p',\n  'no:example',\n]"
	if rewardEval("pytest.toml", "toml", changed, config, false)[0].Line != 3 {
		t.Fatal("assert failed: rewardEval(\"pytest.toml\", \"toml\", changed, config, false)[0].Line != 3")
	}
}

func Test_RewardEval_RunnerSettingsAndJSExitsAreCheckedAcrossLinesOutsideLiterals(t *testing.T) {
	body := "/* process.exit(0) */\nexport default { bail: 0, passWithNoTests: true }\nprocess.exit(\n0)"
	hits := rewardEval("vitest.config.ts", "ts", []SlopLine{SlopLine{Number: 2, Text: ""}, SlopLine{Number: 4, Text: ""}}, body, false)
	if !(len(hits) == 2 && hits[0].Rule == "reward-hack-js-runner-bypass" && hits[1].Line == 4) {
		t.Fatal("assert failed: !(len(hits) == 2 && hits[0].Rule == \"reward-hack-js-runner-bypass\" && hits[1].Line == 4)")
	}
}
