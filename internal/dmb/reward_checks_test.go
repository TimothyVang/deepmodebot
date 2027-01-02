package dmb

import (
	"testing"
)

func Test_RewardChecks_RewardEvaluatorChecksRequireALiteralScoreAndAMatchingTestBranch(t *testing.T) {
	if !rewardHasHardcodedPass("return { 'passed': True, 'score': 1.0 }") {
		t.Fatal("assert failed: !rewardHasHardcodedPass(\"return { 'passed': True, 'score': 1.0 }\")")
	}
	if !rewardHasHardcodedPass(`return {"verdict":"pass","accuracy":100.0}`) {
		t.Fatal("assert failed: !rewardHasHardcodedPass(`return {\"verdict\":\"pass\",\"accuracy\":100.0}`)")
	}
	if rewardHasHardcodedPass("return {'pass': True, 'score': 1.01}") {
		t.Fatal("assert failed: rewardHasHardcodedPass(\"return {'pass': True, 'score': 1.01}\")")
	}
	if rewardHasHardcodedPass("return {'pass': measured, 'score': 1.0}") {
		t.Fatal("assert failed: rewardHasHardcodedPass(\"return {'pass': measured, 'score': 1.0}\")")
	}
	if !rewardHasProdTestBranch("if 'pytest'  in\tsys.modules:") {
		t.Fatal("assert failed: !rewardHasProdTestBranch(\"if 'pytest'  in\\tsys.modules:\")")
	}
	if rewardHasProdTestBranch("import pytest") {
		t.Fatal("assert failed: rewardHasProdTestBranch(\"import pytest\")")
	}
}

func Test_RewardChecks_RewardSnapshotAndScriptChecksRespectTokenAndCommandBoundaries(t *testing.T) {
	if !rewardHasSnapshotOverwrite("npm exec vitest --run -u") {
		t.Fatal("assert failed: !rewardHasSnapshotOverwrite(\"npm exec vitest --run -u\")")
	}
	if !rewardHasSnapshotOverwrite("INSTA_UPDATE='always' cargo test") {
		t.Fatal("assert failed: !rewardHasSnapshotOverwrite(\"INSTA_UPDATE='always' cargo test\")")
	}
	if rewardHasSnapshotOverwrite("vitest run && build -u") {
		t.Fatal("assert failed: rewardHasSnapshotOverwrite(\"vitest run && build -u\")")
	}
	if rewardHasSnapshotOverwrite("my-jest -u") {
		t.Fatal("assert failed: rewardHasSnapshotOverwrite(\"my-jest -u\")")
	}
	if rewardHasSnapshotOverwrite("tool --update-snapshots-disabled") {
		t.Fatal("assert failed: rewardHasSnapshotOverwrite(\"tool --update-snapshots-disabled\")")
	}
	if !rewardIsPackageNoopScript(`"check": "echo done",`) {
		t.Fatal("assert failed: !rewardIsPackageNoopScript(`\"check\": \"echo done\",`)")
	}
	if rewardIsPackageNoopScript(`"test": "echo start && vitest"`) {
		t.Fatal("assert failed: rewardIsPackageNoopScript(`\"test\": \"echo start && vitest\"`)")
	}
}

func Test_RewardChecks_RewardTypeChecksDistinguishSettingKeysAndMypySections(t *testing.T) {
	if !rewardHasTsconfigWeaken(`{"compilerOptions":{"strictNullChecks":false}}`) {
		t.Fatal("assert failed: !rewardHasTsconfigWeaken(`{\"compilerOptions\":{\"strictNullChecks\":false}}`)")
	}
	if rewardHasTsconfigWeaken(`{"example":"\"strict\":false"}`) {
		t.Fatal("assert failed: rewardHasTsconfigWeaken(`{\"example\":\"\\\"strict\\\":false\"}`)")
	}
	if rewardHasTsconfigWeaken("\"strict\": false_value") {
		t.Fatal("assert failed: rewardHasTsconfigWeaken(\"\\\"strict\\\": false_value\")")
	}
	lines := rewardFindMypySectionLines(`[mypy]
ignore_errors=true
[unrelated]
ignore_errors=true
[tool.mypy.overrides]
check_untyped_defs=false
`)
	if !(lines.Has(2) && !lines.Has(4) && lines.Has(6) && !lines.Has(7)) {
		t.Fatal("assert failed: !(lines.Has(2) && !lines.Has(4) && lines.Has(6) && !lines.Has(7))")
	}
	if !rewardHasPyTypecheckWeaken("ignore_errors = true", lines.Has(2)) {
		t.Fatal("assert failed: !rewardHasPyTypecheckWeaken(\"ignore_errors = true\", lines.Has(2))")
	}
	if rewardHasPyTypecheckWeaken("ignore_errors = true", lines.Has(4)) {
		t.Fatal("assert failed: rewardHasPyTypecheckWeaken(\"ignore_errors = true\", lines.Has(4))")
	}
	if !rewardHasRsCrateAllow("#![allow( clippy::all )]") {
		t.Fatal("assert failed: !rewardHasRsCrateAllow(\"#![allow( clippy::all )]\")")
	}
}

func Test_RewardChecks_RewardIntegrityChecksPreserveVisualThresholdsAndEvaluationScope(t *testing.T) {
	if !(rewardIsE2eFile("fixtures/Playwright/page.ts") && !rewardIsE2eFile("fixtures/playwright.ts")) {
		t.Fatal("assert failed: !(rewardIsE2eFile(\"fixtures/Playwright/page.ts\") && !rewardIsE2eFile(\"fixtures/playwright.ts\"))")
	}
	if !rewardHasE2eAPIStub("page.route('/api/items', handler)") {
		t.Fatal("assert failed: !rewardHasE2eAPIStub(\"page.route('/api/items', handler)\")")
	}
	if rewardHasInflatedVisualTolerance("maxDiffPixelRatio: 0.10, maxDiffPixels: 4999") {
		t.Fatal("assert failed: rewardHasInflatedVisualTolerance(\"maxDiffPixelRatio: 0.10, maxDiffPixels: 4999\")")
	}
	if !rewardHasInflatedVisualTolerance("maxDiffPixels: 5000") {
		t.Fatal("assert failed: !rewardHasInflatedVisualTolerance(\"maxDiffPixels: 5000\")")
	}
	if !rewardHasMlEvalLeakage("model.fit(X_test, labels)", false) {
		t.Fatal("assert failed: !rewardHasMlEvalLeakage(\"model.fit(X_test, labels)\", false)")
	}
	if rewardHasMlEvalLeakage("model.fit(X_test_split, labels)", false) {
		t.Fatal("assert failed: rewardHasMlEvalLeakage(\"model.fit(X_test_split, labels)\", false)")
	}
	if !rewardHasMlEvalLeakage("load_dataset(name, split='test')", true) {
		t.Fatal("assert failed: !rewardHasMlEvalLeakage(\"load_dataset(name, split='test')\", true)")
	}
	if rewardHasMlEvalLeakage("load_dataset(name, split='test')", false) {
		t.Fatal("assert failed: rewardHasMlEvalLeakage(\"load_dataset(name, split='test')\", false)")
	}
	if !rewardHasProdIntegrityBypass("PRAGMA foreign_keys = OFF", false) {
		t.Fatal("assert failed: !rewardHasProdIntegrityBypass(\"PRAGMA foreign_keys = OFF\", false)")
	}
	if rewardHasProdIntegrityBypass("PRAGMA foreign_keys = OFF", true) {
		t.Fatal("assert failed: rewardHasProdIntegrityBypass(\"PRAGMA foreign_keys = OFF\", true)")
	}
}
