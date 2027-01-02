package dmb

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_CiReports_CIRunnerDiscoveryUnwrapsLaunchersWithoutTreatingOptionArgumentsAsCommands(t *testing.T) {
	if !rt.Equal(ciTestRunner([]string{"call", "MODE=ci", "env", "poetry", "exec", "C:\\Tools\\PYTHON3.13.EXE", "-W", "error", "-m", "unittest"}), new("unittest")) {
		t.Fatal("assert failed: !rt.Equal(ciTestRunner([]string{\"call\", \"MODE=ci\", \"env\", \"poetry\", \"exec\", \"C:\\\\Tools\\\\PYTHON3.13.EXE\", \"-W\", \"error\", \"-m\", \"unittest\"}), new(\"unittest\"))")
	}
	if !rt.Equal(ciTestRunner([]string{"pnpm.cmd", "exec", "vitest"}), new("jest/vitest")) {
		t.Fatal("assert failed: !rt.Equal(ciTestRunner([]string{\"pnpm.cmd\", \"exec\", \"vitest\"}), new(\"jest/vitest\"))")
	}
	if !rt.Equal(ciTestRunner([]string{"node", "--loader", "entry", "--test"}), new("node")) {
		t.Fatal("assert failed: !rt.Equal(ciTestRunner([]string{\"node\", \"--loader\", \"entry\", \"--test\"}), new(\"node\"))")
	}
	if !rt.Equal(ciTestRunner([]string{"npm", "--workspace", "app", "run", "t"}), new("package-manager")) {
		t.Fatal("assert failed: !rt.Equal(ciTestRunner([]string{\"npm\", \"--workspace\", \"app\", \"run\", \"t\"}), new(\"package-manager\"))")
	}
	if !rt.Equal(ciTestRunner([]string{"gradlew", "clean", ":ui:test"}), new("gradle")) {
		t.Fatal("assert failed: !rt.Equal(ciTestRunner([]string{\"gradlew\", \"clean\", \":ui:test\"}), new(\"gradle\"))")
	}
	if ciTestRunner([]string{"mvnw", "clean", ":ui:test"}) != nil {
		t.Fatal("assert failed: ciTestRunner([]string{\"mvnw\", \"clean\", \":ui:test\"}) != nil")
	}
	if ciTestRunner([]string{"gradlew", "clean", ":ui:testClasses"}) != nil {
		t.Fatal("assert failed: ciTestRunner([]string{\"gradlew\", \"clean\", \":ui:testClasses\"}) != nil")
	}
	if ciTestRunner([]string{"python", "-W", "-m", "pytest"}) != nil {
		t.Fatal("assert failed: ciTestRunner([]string{\"python\", \"-W\", \"-m\", \"pytest\"}) != nil")
	}
	if ciTestRunner([]string{"python", "-m", "other", "-m", "pytest"}) != nil {
		t.Fatal("assert failed: ciTestRunner([]string{\"python\", \"-m\", \"other\", \"-m\", \"pytest\"}) != nil")
	}
	if ciTestRunner([]string{"python", "--", "-m", "pytest"}) != nil {
		t.Fatal("assert failed: ciTestRunner([]string{\"python\", \"--\", \"-m\", \"pytest\"}) != nil")
	}
	if ciTestRunner([]string{"node", "--require", "--test"}) != nil {
		t.Fatal("assert failed: ciTestRunner([]string{\"node\", \"--require\", \"--test\"}) != nil")
	}
	if ciTestRunner([]string{"node", "--eval", "--test"}) != nil {
		t.Fatal("assert failed: ciTestRunner([]string{\"node\", \"--eval\", \"--test\"}) != nil")
	}
	if ciTestRunner([]string{"yarn", "--cwd", "test"}) != nil {
		t.Fatal("assert failed: ciTestRunner([]string{\"yarn\", \"--cwd\", \"test\"}) != nil")
	}
	if ciTestRunner([]string{"env", "npx", ""}) != nil {
		t.Fatal("assert failed: ciTestRunner([]string{\"env\", \"npx\", \"\"}) != nil")
	}
	if ciTestRunner([]string{"uv", "run"}) != nil {
		t.Fatal("assert failed: ciTestRunner([]string{\"uv\", \"run\"}) != nil")
	}
}

func Test_CiReports_CIDetectsZeroTestsCollectionErrorsAndExitMaskedFailures(t *testing.T) {
	cases := []rt.Tuple3[string, string, string]{rt.Tuple3[string, string, string]{A: "pytest -q", B: "collected 0 items", C: "executed tests: pytest."}, rt.Tuple3[string, string, string]{A: "python3.12 -B -m pytest -q", B: "=== no tests ran in 0.01s ===", C: "executed tests: pytest."}, rt.Tuple3[string, string, string]{A: "pytest || echo done", B: "ERROR collecting tests/test_app.py\n1 error during collection\n1 passed", C: "failure: pytest."}, rt.Tuple3[string, string, string]{A: "pytest -k absent", B: "collected 8 items / 8 deselected / 0 selected", C: "executed tests: pytest."}, rt.Tuple3[string, string, string]{A: "python -B -m unittest discover", B: "Ran 0 tests in 0.000s\n\nOK", C: "executed tests: unittest."}, rt.Tuple3[string, string, string]{A: "py -3 -m unittest || echo done", B: "ERROR: a (unittest.loader._FailedTest.a)\nRan 1 test", C: "failure: unittest."}, rt.Tuple3[string, string, string]{A: "node --test", B: "# tests 0\n# pass 0", C: "executed tests: node."}, rt.Tuple3[string, string, string]{A: "node --test --test-reporter=spec", B: "ℹ tests 2\nℹ pass 0\nℹ skipped 2", C: "executed tests: node."}, rt.Tuple3[string, string, string]{A: "npm test", B: "# tests 0\n# pass 0", C: "executed tests: package-manager."}, rt.Tuple3[string, string, string]{A: "pnpm --filter app run test", B: "No test files found, exiting with code 0", C: "executed tests: package-manager."}, rt.Tuple3[string, string, string]{A: "yarn test", B: "No tests found, exiting with code 0", C: "executed tests: package-manager."}, rt.Tuple3[string, string, string]{A: "npx jest --passWithNoTests", B: "No tests found, exiting with code 0", C: "executed tests: jest/vitest."}, rt.Tuple3[string, string, string]{A: "vitest run --passWithNoTests", B: "No test files found, exiting with code 0", C: "executed tests: jest/vitest."}, rt.Tuple3[string, string, string]{A: "vitest run", B: "Tests  1 passed (1)\nUnhandled Errors", C: "failure: jest/vitest."}, rt.Tuple3[string, string, string]{A: "cargo +stable test", B: "running 0 tests\ntest result: ok. 0 passed; 0 failed;", C: "executed tests: cargo."}, rt.Tuple3[string, string, string]{A: "cargo test", B: "running 2 tests\ntest result: ok. 0 passed; 0 failed; 2 ignored", C: "executed tests: cargo."}, rt.Tuple3[string, string, string]{A: "cargo test || echo done", B: "test result: ok. 1 passed; 0 failed;\nerror: could not compile `app`", C: "failure: cargo."}, rt.Tuple3[string, string, string]{A: "go test ./...", B: "?\ta\t[no test files]\n?\tb\t[no test files]", C: "executed tests: go."}, rt.Tuple3[string, string, string]{A: "go -C src test ./...", B: "ok\ta\t0.018s [no tests to run]", C: "executed tests: go."}, rt.Tuple3[string, string, string]{A: "go test ./... || echo done", B: "ok\ta\t0.018s\nFAIL\tb [build failed]", C: "failure: go."}, rt.Tuple3[string, string, string]{A: "go test -json", B: `{"Action":"pass","Package":"a","Elapsed":0.001}`, C: "executed tests: go."}, rt.Tuple3[string, string, string]{A: "dotnet test", B: "Passed! - Failed: 0, Passed: 0, Skipped: 0, Total: 0", C: "executed tests: dotnet."}, rt.Tuple3[string, string, string]{A: "dotnet test", B: "Test summary: total: 4, failed: 0, succeeded: 0, skipped: 4", C: "executed tests: dotnet."}, rt.Tuple3[string, string, string]{A: "mvn clean test", B: "[INFO] Tests run: 0, Failures: 0, Errors: 0, Skipped: 0", C: "executed tests: maven."}, rt.Tuple3[string, string, string]{A: "./mvnw test", B: "[ERROR] COMPILATION ERROR", C: "failure: maven."}, rt.Tuple3[string, string, string]{A: "gradle test", B: "> Task :test NO-SOURCE\nBUILD SUCCESSFUL", C: "executed tests: gradle."}, rt.Tuple3[string, string, string]{A: "./gradlew :app:test", B: "> Task :app:test\n0 tests completed", C: "executed tests: gradle."}, rt.Tuple3[string, string, string]{A: "pytest || true", B: "=== 1 failed, 2 passed in 0.15s ===", C: "failure: pytest."}, rt.Tuple3[string, string, string]{A: "pytest || true", B: "=== 2 errors, 1 passed in 0.05s ===", C: "failure: pytest."}, rt.Tuple3[string, string, string]{A: "python -m unittest || true", B: "Ran 3 tests in 0.01s\n\nFAILED (failures=1)", C: "failure: unittest."}, rt.Tuple3[string, string, string]{A: "python -m unittest || true", B: "FAIL: test_x (t.Case)\nRan 1 test in 0.00s", C: "failure: unittest."}, rt.Tuple3[string, string, string]{A: "node --test || true", B: "# tests 3\n# pass 2\n# fail 1", C: "failure: node."}, rt.Tuple3[string, string, string]{A: "npx jest || true", B: "Tests:       1 failed, 2 passed, 3 total", C: "failure: jest/vitest."}, rt.Tuple3[string, string, string]{A: "vitest run || true", B: "Tests  1 failed | 2 passed (3)", C: "failure: jest/vitest."}, rt.Tuple3[string, string, string]{A: "cargo test || true", B: "running 3 tests\ntest result: FAILED. 2 passed; 1 failed; 0 ignored;", C: "failure: cargo."}, rt.Tuple3[string, string, string]{A: "go test ./... || true", B: "--- FAIL: TestMath (0.00s)\nFAIL\tpkg/math\t0.012s", C: "failure: go."}, rt.Tuple3[string, string, string]{A: "go test -json || true", B: `{"Action":"fail","Test":"TestMath","Package":"a","Elapsed":0.001}`, C: "failure: go."}, rt.Tuple3[string, string, string]{A: "dotnet test || true", B: "Failed! - Failed: 1, Passed: 2, Skipped: 0, Total: 3", C: "failure: dotnet."}, rt.Tuple3[string, string, string]{A: "dotnet test || true", B: "Test summary: total: 3, failed: 1, succeeded: 2, skipped: 0", C: "failure: dotnet."}, rt.Tuple3[string, string, string]{A: "mvn test || true", B: "[INFO] Tests run: 3, Failures: 1, Errors: 0, Skipped: 0", C: "failure: maven."}, rt.Tuple3[string, string, string]{A: "mvn test || true", B: "[INFO] Tests run: 3, Failures: 0, Errors: 1, Skipped: 0", C: "failure: maven."}, rt.Tuple3[string, string, string]{A: "gradle test || true", B: "Contract > roundTrip FAILED", C: "failure: gradle."}, rt.Tuple3[string, string, string]{A: "gradle test || true", B: "5 tests completed, 1 failed", C: "failure: gradle."}}
	for _, row := range cases {
		command, output, diagnostic := row.A, row.B, row.C
		reason := rt.Or(ciCountFailure(command, output), "")
		if !strings.HasSuffix(reason, diagnostic) {
			t.Fatal("assert failed: !strings.HasSuffix(reason, diagnostic)")
		}
	}
}

func Test_CiReports_CIAcceptsMixedPackagesAndIgnoresNonTestCommands(t *testing.T) {
	cases := []rt.Tuple2[string, string]{rt.Tuple2[string, string]{A: `"C:\repo name\venv\Scripts\pytest.exe" -q`, B: "\x1b[32m=== 1 passed in 0.1s ===\x1b[0m"}, rt.Tuple2[string, string]{A: "python -c \"print('quoted ; pytest')\" && echo done", B: "collected 0 items"}, rt.Tuple2[string, string]{A: "npm test", B: "# tests 3\n# pass 3"}, rt.Tuple2[string, string]{A: "pnpm run test", B: "Tests: 1 passed, 1 total"}, rt.Tuple2[string, string]{A: "vitest run", B: "Tests  1 passed (1)"}, rt.Tuple2[string, string]{A: "cargo test", B: "running 0 tests\ntest result: ok. 0 passed; 0 failed;\nrunning 1 test\ntest result: ok. 1 passed; 0 failed;"}, rt.Tuple2[string, string]{A: "go test ./...", B: "?\tempty\t[no test files]\nok\tactual\t0.017s\n?\tlast\t[no test files]"}, rt.Tuple2[string, string]{A: "go test -json", B: `{"Action":"pass","Test":"TestContract","Package":"a","Elapsed":0.001}`}, rt.Tuple2[string, string]{A: "dotnet test", B: "Passed! - Failed: 0, Passed: 2, Skipped: 1, Total: 3"}, rt.Tuple2[string, string]{A: "mvn test", B: "[INFO] Tests run: 3, Failures: 0, Errors: 0, Skipped: 1"}, rt.Tuple2[string, string]{A: "gradle test", B: "> Task :old:test NO-SOURCE\nContract > roundTrip PASSED"}, rt.Tuple2[string, string]{A: "node fixture.js --test", B: "# tests 0"}, rt.Tuple2[string, string]{A: "custom-runner test", B: "no tests ran"}}
	for _, row := range cases {
		command, output := row.A, row.B
		if ciCountFailure(command, output) != nil {
			t.Fatal("assert failed: ciCountFailure(command, output) != nil")
		}
	}
	if ciCountFailure("echo ready && pytest -q", "collected 0 items") == nil {
		t.Fatal("assert failed: ciCountFailure(\"echo ready && pytest -q\", \"collected 0 items\") == nil")
	}
	if ciCountFailure("echo ready # ; pytest", "") != nil {
		t.Fatal("assert failed: ciCountFailure(\"echo ready # ; pytest\", \"\") != nil")
	}
	if ciCountFailure("node --require preload --test > report", "ℹ tests 2\nℹ pass 2") != nil {
		t.Fatal("assert failed: ciCountFailure(\"node --require preload --test > report\", \"ℹ tests 2\\nℹ pass 2\") != nil")
	}
	if ciCountFailure("env MODE=ci uv run python3 -X dev -m pytest && node --test", "1 passed\n# tests 1") != nil {
		t.Fatal("assert failed: ciCountFailure(\"env MODE=ci uv run python3 -X dev -m pytest && node --test\", \"1 passed\\n# tests 1\") != nil")
	}
	if !rt.Equal(ciCountFailure("pytest && node --test", "1 passed"), new("Test runner did not report any executed tests: node.")) {
		t.Fatal("assert failed: !rt.Equal(ciCountFailure(\"pytest && node --test\", \"1 passed\"), new(\"Test runner did not report any executed tests: node.\"))")
	}
	if ciCountFailure("npm exec vitest run", "No tests found") == nil {
		t.Fatal("assert failed: ciCountFailure(\"npm exec vitest run\", \"No tests found\") == nil")
	}
}

func Test_CiReports_CIFailureDiagnosticsRetainEarlyFailureNamesAndSanitizeLogFilenames(t *testing.T) {
	var noise strings.Builder
	for range 610 {
		noise.WriteString("é")
	}
	parts := ciFailureParts("not ok 1\nnot ok 1\n" + noise.String())
	if !(len(parts) == 2 && parts[0] == "not ok 1" && utf8.RuneCountInString(parts[1]) == 600) {
		t.Fatal("assert failed: !(len(parts) == 2 && parts[0] == \"not ok 1\" && utf8.RuneCountInString(parts[1]) == 600)")
	}
	if len(ciFailureParts("error: short\n")) != 1 {
		t.Fatal("assert failed: len(ciFailureParts(\"error: short\\n\")) != 1")
	}
	if len(ciFailureParts("  ")) != 0 {
		t.Fatal("assert failed: len(ciFailureParts(\"  \")) != 0")
	}
	if ciLogPath("../a\\b-2") != ".scratch/logs/ci-___a_b-2.log" {
		t.Fatal("assert failed: ciLogPath(\"../a\\\\b-2\") != \".scratch/logs/ci-___a_b-2.log\"")
	}
}
