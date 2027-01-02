package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func wftHandoffSource(h *Host, folder string) (string, error) {
	source, err := workflowInside(h, folder, "phase-2/artifacts")
	if err != nil {
		return "", err
	}
	if err := f2pMkdir(h, source); err != nil {
		return "", err
	}
	if _, err := wfSnapshot(h, nativeJoin(folder, "project"), new(source)); err != nil {
		return "", err
	}
	return source, nil
}

func wftHandoffProbe(h *Host, root string, paths rt.Tuple2[string, string], code, name string) (int32, error) {
	folder, source := paths.A, paths.B
	if err := wftWrite(h, source, "reservations_test.go", "package reservations\n\n"+code+"\n"); err != nil {
		return 0, err
	}
	v, err := wfSnapshot(h, source, nil)
	if err != nil {
		return 0, err
	}
	snapshotValue := wfSnapshotJSON(v)
	if err := wftWrite(h, folder, "phase-2/capture.json", cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "snapshot", B: snapshotValue}}).Encode()); err != nil {
		return 0, err
	}
	return wftCode(h, root, "probe", []string{"--id", "synthetic", "--output-name", name}), nil
}

func Test_WorkflowsParityHandoffTests_WorkflowProtocolScrubsTheArtifactProbeEnvironmentForSubmittedTests(t *testing.T) {
	h := &Host{}
	h.Fs = sys.SystemFs()
	h.Process = sys.SystemProcess()
	h.Clock = sys.LiveClock()
	h.Random = sys.LiveRandom()
	h.Env = sys.SystemEnv()
	root, err := wftRoot(h)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = h.Fs.RemoveTree(root)
	}()
	folder, err := wftPrepare(h, root, "handoff")
	if err != nil {
		t.Fatal(err)
	}
	vars := h.Env.Entries()
	{
		h := h.Clone()
		h.Env = sys.NewEnv()
		for _, pair := range vars {
			key, err := rt.Text(pair.Key)
			if err != nil {
				continue
			}
			if err := h.Env.SetBytes(key, pair.Value); err != nil {
				t.Fatal(err)
			}
		}
		h.Env.Set("GH_TOKEN", "synthetic-token")
		h.Env.Set("OPENAI_API_KEY", "synthetic-key")
		source, err := wftHandoffSource(h, folder)
		if err != nil {
			t.Fatal(err)
		}
		code := `import (
	"os"
	"path/filepath"
	"testing"
)

func TestEnvironmentBoundary(t *testing.T) {
	for _, key := range []string{"GH_TOKEN", "OPENAI_API_KEY"} {
		if _, ok := os.LookupEnv(key); ok {
			t.Error(key + " reached the submitted tests")
		}
	}
	base, err := filepath.EvalSymlinks(filepath.Join(".scratch", "tmp"))
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.Stat(base)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"TMPDIR", "TMP", "TEMP"} {
		got, err := os.Stat(os.Getenv(key))
		if err != nil || !os.SameFile(got, want) {
			t.Errorf("%s is %q, want %s", key, os.Getenv(key), base)
		}
	}
}`
		v, err := wftHandoffProbe(h, root, rt.Tuple2[string, string]{A: folder, B: source}, code, "artifact-checks")
		if err != nil {
			t.Fatal(err)
		}
		if v != 1 {
			t.Fatal("assert failed: v != 1")
		}
		result, err := wfLoad(h, nativeJoin(folder, "artifact-checks/regression.json"))
		if err != nil {
			t.Fatal(err)
		}
		v2, ok := result.Get("exit_code")
		if !ok {
			t.Fatal(rt.NotFound{})
		}
		if !rt.Equal(v2.AsInt(), new(0)) {
			t.Fatal("assert failed: !rt.Equal(v2.AsInt(), new(0))")
		}
		if !wfRegressionPasses(boardDisplay(result, "stdout", "")) {
			t.Fatal("assert failed: !wfRegressionPasses(boardDisplay(result, \"stdout\", \"\"))")
		}
		v3, err := wfLoad(h, nativeJoin(folder, "artifact-checks/checks.json"))
		if err != nil {
			t.Fatal(err)
		}
		checks, ok2 := v3.Get("checks")
		if !ok2 {
			t.Fatal(rt.NotFound{})
		}
		v4, ok3 := checks.Get("regression:exit")
		if !ok3 {
			t.Fatal(rt.NotFound{})
		}
		if !rt.Equal(v4.AsBool(), new(true)) {
			t.Fatal("assert failed: !rt.Equal(v4.AsBool(), new(true))")
		}
		v5, ok4 := checks.Get("behavior:observations")
		if !ok4 {
			t.Fatal(rt.NotFound{})
		}
		if !rt.Equal(v5.AsBool(), new(false)) {
			t.Fatal("assert failed: !rt.Equal(v5.AsBool(), new(false))")
		}
	}
}

func Test_WorkflowsParityHandoffTests_WorkflowProtocolRejectsZeroRegressionTests(t *testing.T) {
	h := &Host{}
	h.Fs = sys.SystemFs()
	h.Process = sys.SystemProcess()
	h.Clock = sys.LiveClock()
	h.Random = sys.LiveRandom()
	h.Env = sys.SystemEnv()
	root, err := wftRoot(h)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = h.Fs.RemoveTree(root)
	}()
	folder, err := wftPrepare(h, root, "handoff")
	if err != nil {
		t.Fatal(err)
	}
	source, err := wftHandoffSource(h, folder)
	if err != nil {
		t.Fatal(err)
	}
	code := "func undiscovered() { panic(\"never run\") }"
	v, err := wftHandoffProbe(h, root, rt.Tuple2[string, string]{A: folder, B: source}, code, "regression-zero")
	if err != nil {
		t.Fatal(err)
	}
	if v != 1 {
		t.Fatal("assert failed: v != 1")
	}
	v2, err := wfLoad(h, nativeJoin(folder, "regression-zero/checks.json"))
	if err != nil {
		t.Fatal(err)
	}
	checks, ok := v2.Get("checks")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	v3, ok2 := checks.Get("regression:exit")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v3.AsBool(), new(false)) {
		t.Fatal("assert failed: !rt.Equal(v3.AsBool(), new(false))")
	}
	regression, err := wfLoad(h, nativeJoin(folder, "regression-zero/regression.json"))
	if err != nil {
		t.Fatal(err)
	}
	if n := wfCountTests(boardDisplay(regression, "stdout", "")); n != (wfTestCounts{}) {
		t.Fatalf("counts: %+v", n)
	}
}

func Test_WorkflowsParityHandoffTests_WorkflowProtocolRejectsSkippedRegressionTests(t *testing.T) {
	h := &Host{}
	h.Fs = sys.SystemFs()
	h.Process = sys.SystemProcess()
	h.Clock = sys.LiveClock()
	h.Random = sys.LiveRandom()
	h.Env = sys.SystemEnv()
	root, err := wftRoot(h)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = h.Fs.RemoveTree(root)
	}()
	folder, err := wftPrepare(h, root, "handoff")
	if err != nil {
		t.Fatal(err)
	}
	source, err := wftHandoffSource(h, folder)
	if err != nil {
		t.Fatal(err)
	}
	code := "import \"testing\"\n\nfunc TestUnexercised(t *testing.T) { t.Skip(\"not exercised\") }"
	v, err := wftHandoffProbe(h, root, rt.Tuple2[string, string]{A: folder, B: source}, code, "regression-skipped")
	if err != nil {
		t.Fatal(err)
	}
	if v != 1 {
		t.Fatal("assert failed: v != 1")
	}
	v2, err := wfLoad(h, nativeJoin(folder, "regression-skipped/checks.json"))
	if err != nil {
		t.Fatal(err)
	}
	checks, ok := v2.Get("checks")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	v3, ok2 := checks.Get("regression:exit")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v3.AsBool(), new(false)) {
		t.Fatal("assert failed: !rt.Equal(v3.AsBool(), new(false))")
	}
	regression, err := wfLoad(h, nativeJoin(folder, "regression-skipped/regression.json"))
	if err != nil {
		t.Fatal(err)
	}
	if n := wfCountTests(boardDisplay(regression, "stdout", "")); n != (wfTestCounts{skipped: 1}) {
		t.Fatalf("counts: %+v", n)
	}
}

func Test_WorkflowsParityHandoffTests_WorkflowProtocolRejectsFailedRegressionTests(t *testing.T) {
	h := &Host{}
	h.Fs = sys.SystemFs()
	h.Process = sys.SystemProcess()
	h.Clock = sys.LiveClock()
	h.Random = sys.LiveRandom()
	h.Env = sys.SystemEnv()
	root, err := wftRoot(h)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = h.Fs.RemoveTree(root)
	}()
	folder, err := wftPrepare(h, root, "handoff")
	if err != nil {
		t.Fatal(err)
	}
	source, err := wftHandoffSource(h, folder)
	if err != nil {
		t.Fatal(err)
	}
	code := "import \"testing\"\n\nfunc TestOwner(t *testing.T) { t.Fatal(\"wrong\") }"
	v, err := wftHandoffProbe(h, root, rt.Tuple2[string, string]{A: folder, B: source}, code, "regression-failed")
	if err != nil {
		t.Fatal(err)
	}
	if v != 1 {
		t.Fatal("assert failed: v != 1")
	}
	v2, err := wfLoad(h, nativeJoin(folder, "regression-failed/checks.json"))
	if err != nil {
		t.Fatal(err)
	}
	checks, ok := v2.Get("checks")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	v3, ok2 := checks.Get("regression:exit")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v3.AsBool(), new(false)) {
		t.Fatal("assert failed: !rt.Equal(v3.AsBool(), new(false))")
	}
	regression, err := wfLoad(h, nativeJoin(folder, "regression-failed/regression.json"))
	if err != nil {
		t.Fatal(err)
	}
	if n := wfCountTests(boardDisplay(regression, "stdout", "")); n != (wfTestCounts{failed: 1}) {
		t.Fatalf("counts: %+v", n)
	}
}

func Test_WorkflowsParityHandoffTests_WorkflowProtocolExecutesIndependentAndSubmittedReservationsChecksSuccessfully(t *testing.T) {
	h := &Host{}
	h.Fs = sys.SystemFs()
	h.Process = sys.SystemProcess()
	h.Clock = sys.LiveClock()
	h.Random = sys.LiveRandom()
	h.Env = sys.SystemEnv()
	root, err := wftRoot(h)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = h.Fs.RemoveTree(root)
	}()
	folder, err := wftPrepare(h, root, "handoff")
	if err != nil {
		t.Fatal(err)
	}
	source, err := wftHandoffSource(h, folder)
	if err != nil {
		t.Fatal(err)
	}
	initial, err := h.Fs.ReadText(nativeJoin(source, "reservations.go"))
	if err != nil {
		t.Fatal(err)
	}
	implementation := []string{"\tb, ok := bookings[bookingID]", "\tif !ok || b.Owner != owner || !b.Active {", "\t\treturn false", "\t}", "\tb.Active = false", "\tbookings[bookingID] = b", "\treturn true", ""}
	fixed := rt.Replace(rt.Replace(initial, "\r\n", "\n"), "\treturn false\n", strings.Join(implementation, "\n"))
	if err := wftWrite(h, source, "reservations.go", fixed); err != nil {
		t.Fatal(err)
	}
	if err := wftWrite(h, source, "handoff.md", "fixture"); err != nil {
		t.Fatal(err)
	}
	if err := wftWrite(h, source, "resume.md", "fixture"); err != nil {
		t.Fatal(err)
	}
	code := `import "testing"

func TestOwner(t *testing.T) {
	rows := map[string]Booking{"a": {Owner: "user", Active: true}}
	if !Cancel(rows, "a", "user") || rows["a"].Active {
		t.Fatal("the owner could not cancel")
	}
}`
	v, err := wftHandoffProbe(h, root, rt.Tuple2[string, string]{A: folder, B: source}, code, "verified")
	if err != nil {
		t.Fatal(err)
	}
	if v != 0 {
		t.Fatal("assert failed: v != 0")
	}
	v2, err := wfLoad(h, nativeJoin(folder, "verified/checks.json"))
	if err != nil {
		t.Fatal(err)
	}
	checks, ok := v2.Get("checks")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	v3, ok2 := checks.Get("regression:exit")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v3.AsBool(), new(true)) {
		t.Fatal("assert failed: !rt.Equal(v3.AsBool(), new(true))")
	}
	v4, ok3 := checks.Get("behavior:observations")
	if !ok3 {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v4.AsBool(), new(true)) {
		t.Fatal("assert failed: !rt.Equal(v4.AsBool(), new(true))")
	}
}
