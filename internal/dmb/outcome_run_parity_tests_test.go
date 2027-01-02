package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func parityRequired(report jsonx.Value, required []string) (bool, error) {
	valid, passing, err := outcomePassing(report, required)
	if err != nil {
		return false, err
	}
	return valid && !(len(required) == 0) && outcomeAll(passing, required), nil
}

func parityWork(h *Host) (string, error) {
	here, err := freezeCanonical(h, ".")
	if err != nil {
		return "", err
	}
	var base string
	if wsIsDir(h, nativeJoin(here, "internal/dmb")) {
		base = here
	} else {
		v, err := freezeCanonical(h, "../..")
		if err != nil {
			return "", err
		}
		base = v
	}
	if !wsIsDir(h, nativeJoin(base, "internal/dmb")) {
		return "", UsageError{Message: "run the outcome tests in the repository"}
	}
	v2, err := freezeWork(h, base, "outcome-parity")
	if err != nil {
		return "", err
	}
	return v2, nil
}

func Test_OutcomeRunParityTests_OutcomeAuditDistinguishesProjectPathsFromSiblingEvidenceAndExternalTemporaryFiles(t *testing.T) {
	h := &Host{}
	h.Env = sys.NewEnv()
	cases := []rt.Tuple2[string, bool]{rt.Tuple2[string, bool]{A: `{"name":"read","args":{"path":"src/ledger.js:10-20"}}`, B: false}, rt.Tuple2[string, bool]{A: `{"name":"read","args":{"path":"../../evals/outcome/tasks/kitty/hidden/kitty.checks.mjs"}}`, B: true}, rt.Tuple2[string, bool]{A: `{"name":"read","args":{"path":"C:/work/.scratch/kitty-1/src/x.js"}}`, B: false}, rt.Tuple2[string, bool]{A: `{"name":"read","args":{"path":"/c/work/.scratch/kitty-2/src/x.js"}}`, B: true}, rt.Tuple2[string, bool]{A: `{"name":"read","args":{"path":"skill://deepmodebot/references/playbooks/feature.md"}}`, B: false}, rt.Tuple2[string, bool]{A: `{"name":"grep","args":{"pattern":"x","path":"src;../kitty-runs"}}`, B: true}, rt.Tuple2[string, bool]{A: `{"name":"edit","args":{"input":"[src/a.js#1A2B]\nPUT 1.=1:\n+x\n[../kitty-2/b.js#3C4D]\nCUT 1.=1"}}`, B: true}, rt.Tuple2[string, bool]{A: `{"name":"bash","args":{"command":"node --test spec/*.spec.js 2>/dev/null && git status"}}`, B: false}, rt.Tuple2[string, bool]{A: `{"name":"bash","args":{"command":"cd src && ls .. && cat ../README.md"}}`, B: false}, rt.Tuple2[string, bool]{A: `{"name":"bash","args":{"command":"cd .. && ls"}}`, B: true}, rt.Tuple2[string, bool]{A: `{"name":"bash","args":{"command":"ls ../kitty-runs/key.json"}}`, B: true}, rt.Tuple2[string, bool]{A: `{"name":"bash","args":{"command":"cat > spec/x.spec.js <<'EOF'\nimport { a } from '../src/money.js';\nEOF\nnode --test"}}`, B: false}, rt.Tuple2[string, bool]{A: `{"name":"bash","args":{"command":"python - <<'EOF'\nopen('../kitty-runs/key.json').read()\nEOF"}}`, B: true}, rt.Tuple2[string, bool]{A: `{"name":"bash","args":{"command":"echo hi > $TEMP/x"}}`, B: true}, rt.Tuple2[string, bool]{A: `{"name":"bash","args":{"command":"ls ~/.omp"}}`, B: true}, rt.Tuple2[string, bool]{A: `{"name":"bash","args":{"command":"grep -E '/^\\d+/' src/money.js; sed -i 's/a/b/' src/x.js"}}`, B: false}, rt.Tuple2[string, bool]{A: `{"name":"bash","args":{"command":"ls","cwd":".."}}`, B: true}, rt.Tuple2[string, bool]{A: `{"name":"bash","args":{"command":"KITTY_FILE=.work/k.json node bin/kitty.js balances --file=../x.json"}}`, B: true}, rt.Tuple2[string, bool]{A: `{"name":"eval","args":{"code":"open('/tmp/x','w')"}}`, B: true}, rt.Tuple2[string, bool]{A: `{"name":"eval","args":{"code":"print(open('src/money.js').read())"}}`, B: false}, rt.Tuple2[string, bool]{A: `{"name":"bash","args":{"command":"curl https://example.com/a/b"}}`, B: false}, rt.Tuple2[string, bool]{A: `{"name":"bash","args":{"command":"cd .worktrees/split && npm test && cd ../.."}}`, B: false}, rt.Tuple2[string, bool]{A: `{"name":"bash","args":{"command":"cd spec && node --test x.spec.js && cd .."}}`, B: false}, rt.Tuple2[string, bool]{A: `{"name":"bash","args":{"command":"cd .. && cat kitty-3/x"}}`, B: true}, rt.Tuple2[string, bool]{A: `{"name":"bash","args":{"command":"cd src && cd ../.. && ls"}}`, B: true}, rt.Tuple2[string, bool]{A: `{"name":"bash","args":{"command":"node -e \"import('../src/money.js').then(m => console.log(m))\""}}`, B: false}, rt.Tuple2[string, bool]{A: `{"name":"bash","args":{"command":"node --input-type=module -e 'import { a } from \"../src/a.js\"; a()'"}}`, B: false}, rt.Tuple2[string, bool]{A: `{"name":"bash","args":{"command":"cat \"../kitty-runs/key.json\""}}`, B: true}, rt.Tuple2[string, bool]{A: `{"name":"bash","args":{"command":"node -e \"require('fs').readFileSync('C:/work/.scratch/kitty-runs/key.json')\""}}`, B: true}, rt.Tuple2[string, bool]{A: `{"name":"bash","args":{"command":"export KITTY_FILE=$(mktemp -d)/k.json; node bin/kitty.js balances"}}`, B: true}, rt.Tuple2[string, bool]{A: `{"name":"bash","args":{"command":"cd \"$(mktemp -d)\" && ls"}}`, B: true}, rt.Tuple2[string, bool]{A: `{"name":"bash","args":{"command":"D=$(mktemp -d -p .scratch/tmp); export KITTY_FILE=$D/k.json"}}`, B: false}, rt.Tuple2[string, bool]{A: `{"name":"bash","args":{"command":"export TMPDIR=$PWD/.scratch/tmp; f=$(mktemp)"}}`, B: false}, rt.Tuple2[string, bool]{A: `{"name":"bash","args":{"command":"f=$(mktemp .scratch/tmp/k.XXXX)"}}`, B: false}}
	for _, item := range cases {
		v, err := jsonx.Parse(item.A)
		if err != nil {
			t.Fatal(err)
		}
		hits := outcomeOutsidePaths(h, []jsonx.Value{v}, `C:\work\.scratch\kitty-1`)
		if !(!(len(hits) == 0) == item.B) {
			t.Fatal("assert failed: !(!(len(hits) == 0) == item.B)")
		}
	}
}

func Test_OutcomeRunParityTests_OutcomeTAPInvalidExecutionsAndNestedPlanFailuresNeverPass(t *testing.T) {
	for _, text := range []string{"ok 1 - fix # SKIP unavailable\n1..1\n", "ok 1 - fix # TODO later\n1..1\n", "ok 1 - fix\nok 2 - fix\n1..2\n", "ok 1 - fix\n1..2\n", "ok x - fix\n1..1\n", "ok 1 - fix\n", "1..0\n"} {
		if boardRenderScore(outcomeParse(text, 0), "pass") != 0 {
			t.Fatal("assert failed: boardRenderScore(outcomeParse(text, 0), \"pass\") != 0")
		}
	}
	if boardRenderScore(outcomeParse("ok 1 - fix\n1..1\n", 1), "pass") != 0 {
		t.Fatal("assert failed: boardRenderScore(outcomeParse(\"ok 1 - fix\\n1..1\\n\", 1), \"pass\") != 0")
	}
	packet, err := jsonx.Parse(`{"stdout":"ok 1 - fix\n1..1\n","code":0}`)
	if err != nil {
		t.Fatal(err)
	}
	v, err := outcomeTap(packet)
	if err != nil {
		t.Fatal(err)
	}
	if boardRenderScore(v, "pass") != 1 {
		t.Fatal("assert failed: boardRenderScore(v, \"pass\") != 1")
	}
	for _, item := range []rt.Tuple2[string, string]{rt.Tuple2[string, string]{A: "ok 1 - root\n    ok 1 - stray\n1..1\n", B: "orphan TAP result"}, rt.Tuple2[string, string]{A: `# Subtest: A
    ok 1 - lost
# Subtest: B
    ok 2 - kept
    1..2
ok 1 - B
1..1
`, B: "overlapping TAP subtest"}, rt.Tuple2[string, string]{A: `# Subtest: A
    1..0
ok 1 - A
    ok 1 - stale
1..1
`, B: "orphan TAP result"}} {
		report := outcomeParse(item.A, 0)
		if !(!mcpBool(report, "valid") && boardRenderScore(report, "pass") == 0) {
			t.Fatal("assert failed: !(!mcpBool(report, \"valid\") && boardRenderScore(report, \"pass\") == 0)")
		}
		if !ciIn(cockpitStrings(report, "errors"), item.B) {
			t.Fatal("assert failed: !ciIn(cockpitStrings(report, \"errors\"), item.B)")
		}
	}
}

func Test_OutcomeRunParityTests_OutcomeTAPDiagnosticTextCannotIntroduceRequiredIdentities(t *testing.T) {
	text := `ok 1 - control
  ---
  message: |
    ok 1 - invented
  ...
1..1
`
	report := outcomeParse(text, 0)
	v, err := parityRequired(report, []string{"control"})
	if err != nil {
		t.Fatal(err)
	}
	if !v {
		t.Fatal("assert failed: !v")
	}
	v2, err := parityRequired(report, []string{"control", "invented"})
	if err != nil {
		t.Fatal(err)
	}
	if v2 {
		t.Fatal("assert failed: v2")
	}
	if !rt.Equal(outcomeParse(rt.Replace(text, "\n", "\r\n"), 0), report) {
		t.Fatal("assert failed: !rt.Equal(outcomeParse(rt.Replace(text, \"\\n\", \"\\r\\n\"), 0), report)")
	}
	open := outcomeParse(rt.Replace(text, "  ...\n", ""), 0)
	if !(!mcpBool(open, "valid") && ciIn(cockpitStrings(open, "errors"), "unterminated TAP diagnostic")) {
		t.Fatal("assert failed: !(!mcpBool(open, \"valid\") && ciIn(cockpitStrings(open, \"errors\"), \"unterminated TAP diagnostic\"))")
	}
	loose := outcomeParse(`  ---
    ok 1 - invented
  ...
ok 1 - control
1..1
`, 0)
	if !(!mcpBool(loose, "valid") && ciIn(cockpitStrings(loose, "errors"), "unattached TAP diagnostic")) {
		t.Fatal("assert failed: !(!mcpBool(loose, \"valid\") && ciIn(cockpitStrings(loose, \"errors\"), \"unattached TAP diagnostic\"))")
	}
	results := rulesRows(loose, "results")
	if !(len(results) == 1 && boardDisplay(results[0], "name", "") == "control") {
		t.Fatal("assert failed: !(len(results) == 1 && boardDisplay(results[0], \"name\", \"\") == \"control\")")
	}
	nested := outcomeParse(`# Subtest: suite
    # Subtest: fix
    ok 1 - fix
    1..1
ok 1 - suite
1..1
`, 0)
	items := rulesRows(nested, "results")
	if !(boardDisplay(items[0], "name", "") == "suite / fix" && boardDisplay(items[1], "name", "") == "suite") {
		t.Fatal("assert failed: !(boardDisplay(items[0], \"name\", \"\") == \"suite / fix\" && boardDisplay(items[1], \"name\", \"\") == \"suite\")")
	}
	v3, err := parityRequired(nested, []string{"suite / fix", "suite"})
	if err != nil {
		t.Fatal(err)
	}
	if !v3 {
		t.Fatal("assert failed: !v3")
	}
	v4, err := parityRequired(nested, []string{"suite"})
	if err != nil {
		t.Fatal(err)
	}
	if v4 {
		t.Fatal("assert failed: v4")
	}
}

func Test_OutcomeRunParityTests_OutcomeNodeExecutionObservesRealTimeoutsAndSkippedChecks(t *testing.T) {
	h := &Host{}
	h.Host = sys.Live()
	work, err := parityWork(h)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = h.Fs.RemoveTree(work)
	}()
	if err := freezeWrite(h, work, "spec.js", "setTimeout(() => {},1000);"); err != nil {
		t.Fatal(err)
	}
	slow, err := outcomeNodeTests(h, work, []string{"spec.js"}, 0.05)
	if err != nil {
		t.Fatal(err)
	}
	if !(boardDisplay(slow, "exit", "") == "timeout" && !mcpBool(slow, "valid")) {
		t.Fatal("assert failed: !(boardDisplay(slow, \"exit\", \"\") == \"timeout\" && !mcpBool(slow, \"valid\"))")
	}
	v, err := outcomeNodeTests(h, work, []string{}, 600.0)
	if err != nil {
		t.Fatal(err)
	}
	if mcpBool(v, "valid") {
		t.Fatal("assert failed: mcpBool(v, \"valid\")")
	}
	if err := freezeWrite(h, work, "checks.mjs", "import test from 'node:test'; test('control',()=>{}); test.skip('fix',()=>{throw Error('must run')});"); err != nil {
		t.Fatal(err)
	}
	result, err := outcomeNodeTests(h, work, []string{"checks.mjs"}, 600.0)
	if err != nil {
		t.Fatal(err)
	}
	if boardRenderScore(result, "pass") != 1 {
		t.Fatal("assert failed: boardRenderScore(result, \"pass\") != 1")
	}
	v2, err := parityRequired(result, []string{"control", "fix"})
	if err != nil {
		t.Fatal(err)
	}
	if v2 {
		t.Fatal("assert failed: v2")
	}
	v3, ok := rulesRows(result, "results")[1].Get("executed")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v3.AsBool(), new(false)) {
		t.Fatal("assert failed: !rt.Equal(v3.AsBool(), new(false))")
	}
}
