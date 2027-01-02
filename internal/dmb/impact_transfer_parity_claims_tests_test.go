package dmb

import (
	"slices"
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_ImpactTransferParityClaimsTests_ImpactTransferLifecycleKeepsSourceAndRecipientAuthorizationSeparate(t *testing.T) {
	h := &Host{}
	h.Fs = sys.SystemFs()
	h.Process = sys.SystemProcess()
	h.Clock = sys.LiveClock()
	h.Random = sys.LiveRandom()
	h.Env = sys.SystemEnv()
	root, err := trTestRoot(h)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = h.Fs.RemoveTree(root)
	}()
	cfg, err := trTestReady(h, root, "boundary-validation", "backend", false)
	if err != nil {
		t.Fatal(err)
	}
	intake := []string{"--project", "private-source", "--task", cfg.Task, "--lesson", cfg.Lesson, "--lane", cfg.Lane, "--failure-store", "failures.db", "--candidate", "candidate.json"}
	result := rt.Try(transferConfig(root, "issuer.db", "intake", intake))
	if result.Err == nil {
		t.Fatal("assert failed: result.Err == nil")
	}
	failure, ok := result.Err.(UsageError)
	if !(ok && failure.Message == "PermissionError") {
		t.Fatal("assert failed: !(ok && failure.Message == \"PermissionError\")")
	}
	if fileExists(h, cfg.Store) {
		t.Fatal("assert failed: fileExists(h, cfg.Store)")
	}
	v, err := transferExecute(h, cfg)
	if err != nil {
		t.Fatal(err)
	}
	dest, err := trTestImport(h, root, v)
	if err != nil {
		t.Fatal(err)
	}
	for _, flag := range []string{"--authorize", "--authorize-source"} {
		args := []string{flag, "--project", "target", "--source-store", "issuer.db", "--source-project", "private-source", "--failure-store", "failures.db", "--candidate", "candidate.json", "--bundle", "bundle.json"}
		result2 := rt.Try(transferConfig(root, "receiver.db", "import", args))
		if result2.Err == nil {
			t.Fatal("assert failed: result2.Err == nil")
		}
		failure2, ok2 := result2.Err.(UsageError)
		if !(ok2 && failure2.Message == "PermissionError") {
			t.Fatal("assert failed: !(ok2 && failure2.Message == \"PermissionError\")")
		}
	}
	if fileExists(h, dest.Store) {
		t.Fatal("assert failed: fileExists(h, dest.Store)")
	}
	dest.Project = cfg.Project
	result2 := rt.Try(transferExecute(h, dest))
	if result2.Err == nil {
		t.Fatal("assert failed: result2.Err == nil")
	}
	failure2, ok2 := result2.Err.(UsageError)
	if !(ok2 && failure2.Message == "ValueError") {
		t.Fatal("assert failed: !(ok2 && failure2.Message == \"ValueError\")")
	}
	dest.Project = nativeJoin(root, "target")
	dest.SourceProject = dest.Project
	result3 := rt.Try(transferExecute(h, dest))
	if result3.Err == nil {
		t.Fatal("assert failed: result3.Err == nil")
	}
	failure3, ok3 := result3.Err.(UsageError)
	if !(ok3 && failure3.Message == "ValueError") {
		t.Fatal("assert failed: !(ok3 && failure3.Message == \"ValueError\")")
	}
}

func Test_ImpactTransferParityClaimsTests_ImpactTransferLifecycleRequiresAConfirmedGreenReceipt(t *testing.T) {
	h := &Host{}
	h.Fs = sys.SystemFs()
	h.Process = sys.SystemProcess()
	h.Clock = sys.LiveClock()
	h.Random = sys.LiveRandom()
	h.Env = sys.SystemEnv()
	root, err := trTestRoot(h)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = h.Fs.RemoveTree(root)
	}()
	cfg, err := trTestReady(h, root, "boundary-validation", "backend", false)
	if err != nil {
		t.Fatal(err)
	}
	if err := trTestUpdate(cfg.Failures, "UPDATE tasks SET green=NULL"); err != nil {
		t.Fatal(err)
	}
	result := rt.Try(transferExecute(h, cfg))
	if result.Err == nil {
		t.Fatal("assert failed: result.Err == nil")
	}
	failure, ok := result.Err.(UsageError)
	if !(ok && failure.Message == "ValueError") {
		t.Fatal("assert failed: !(ok && failure.Message == \"ValueError\")")
	}
	if fileExists(h, cfg.Store) {
		t.Fatal("assert failed: fileExists(h, cfg.Store)")
	}
}

func Test_ImpactTransferParityClaimsTests_ImpactTransferLifecycleReplaysTheSuppliedCandidate(t *testing.T) {
	h := &Host{}
	h.Fs = sys.SystemFs()
	h.Process = sys.SystemProcess()
	h.Clock = sys.LiveClock()
	h.Random = sys.LiveRandom()
	h.Env = sys.SystemEnv()
	root, err := trTestRoot(h)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = h.Fs.RemoveTree(root)
	}()
	cfg, err := trTestReady(h, root, "boundary-validation", "backend", false)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText(cfg.Candidate, "{\"accepted\":false}"); err != nil {
		t.Fatal(err)
	}
	result := rt.Try(transferExecute(h, cfg))
	if result.Err == nil {
		t.Fatal("assert failed: result.Err == nil")
	}
	failure, ok := result.Err.(UsageError)
	if !(ok && failure.Message == "ValueError") {
		t.Fatal("assert failed: !(ok && failure.Message == \"ValueError\")")
	}
	if fileExists(h, cfg.Store) {
		t.Fatal("assert failed: fileExists(h, cfg.Store)")
	}
}

func Test_ImpactTransferParityClaimsTests_ImpactTransferLifecycleChecksTheCounterexampleDigest(t *testing.T) {
	h := &Host{}
	h.Fs = sys.SystemFs()
	h.Process = sys.SystemProcess()
	h.Clock = sys.LiveClock()
	h.Random = sys.LiveRandom()
	h.Env = sys.SystemEnv()
	root, err := trTestRoot(h)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = h.Fs.RemoveTree(root)
	}()
	cfg, err := trTestReady(h, root, "boundary-validation", "backend", false)
	if err != nil {
		t.Fatal(err)
	}
	zeros := strings.Repeat("0", 64)
	if err := trTestUpdate(cfg.Failures, "UPDATE counterexamples SET artifact_sha='"+zeros+"'"); err != nil {
		t.Fatal(err)
	}
	result := rt.Try(transferExecute(h, cfg))
	if result.Err == nil {
		t.Fatal("assert failed: result.Err == nil")
	}
	failure, ok := result.Err.(UsageError)
	if !(ok && failure.Message == "ValueError") {
		t.Fatal("assert failed: !(ok && failure.Message == \"ValueError\")")
	}
	if fileExists(h, cfg.Store) {
		t.Fatal("assert failed: fileExists(h, cfg.Store)")
	}
}

func Test_ImpactTransferParityClaimsTests_ImpactTransferLifecycleRejectsRevokedAndMissingEvidenceOnImport(t *testing.T) {
	h := &Host{}
	h.Fs = sys.SystemFs()
	h.Process = sys.SystemProcess()
	h.Clock = sys.LiveClock()
	h.Random = sys.LiveRandom()
	h.Env = sys.SystemEnv()
	root, err := trTestRoot(h)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = h.Fs.RemoveTree(root)
	}()
	cfg, err := trTestReady(h, root, "boundary-validation", "backend", false)
	if err != nil {
		t.Fatal(err)
	}
	v, err := transferExecute(h, cfg)
	if err != nil {
		t.Fatal(err)
	}
	dest, err := trTestImport(h, root, v)
	if err != nil {
		t.Fatal(err)
	}
	if err := trTestUpdate(cfg.Failures, "UPDATE tasks SET green=NULL"); err != nil {
		t.Fatal(err)
	}
	result := rt.Try(transferExecute(h, dest))
	if result.Err == nil {
		t.Fatal("assert failed: result.Err == nil")
	}
	failure, ok := result.Err.(UsageError)
	if !(ok && failure.Message == "ValueError") {
		t.Fatal("assert failed: !(ok && failure.Message == \"ValueError\")")
	}
	if fileExists(h, dest.Store) {
		t.Fatal("assert failed: fileExists(h, dest.Store)")
	}
	dest.Failures = nativeJoin(root, "missing.db")
	result2 := rt.Try(transferExecute(h, dest))
	if result2.Err == nil {
		t.Fatal("assert failed: result2.Err == nil")
	}
	failure2, ok2 := result2.Err.(UsageError)
	if !(ok2 && failure2.Message == "FileNotFoundError") {
		t.Fatal("assert failed: !(ok2 && failure2.Message == \"FileNotFoundError\")")
	}
}

func Test_ImpactTransferParityClaimsTests_ImpactTransferLifecycleRejectsReissuingAndAcceptingAReceiptTwice(t *testing.T) {
	h := &Host{}
	h.Fs = sys.SystemFs()
	h.Process = sys.SystemProcess()
	h.Clock = sys.LiveClock()
	h.Random = sys.LiveRandom()
	h.Env = sys.SystemEnv()
	root, err := trTestRoot(h)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = h.Fs.RemoveTree(root)
	}()
	cfg, err := trTestReady(h, root, "boundary-validation", "backend", false)
	if err != nil {
		t.Fatal(err)
	}
	v, err := transferExecute(h, cfg)
	if err != nil {
		t.Fatal(err)
	}
	dest, err := trTestImport(h, root, v)
	if err != nil {
		t.Fatal(err)
	}
	result := rt.Try(transferExecute(h, cfg))
	if result.Err == nil {
		t.Fatal("assert failed: result.Err == nil")
	}
	failure, ok := result.Err.(UsageError)
	if !(ok && failure.Message == "ValueError") {
		t.Fatal("assert failed: !(ok && failure.Message == \"ValueError\")")
	}
	if _, err := transferExecute(h, dest); err != nil {
		t.Fatal(err)
	}
	result2 := rt.Try(transferExecute(h, dest))
	if result2.Err == nil {
		t.Fatal("assert failed: result2.Err == nil")
	}
	failure2, ok2 := result2.Err.(UsageError)
	if !(ok2 && failure2.Message == "ValueError") {
		t.Fatal("assert failed: !(ok2 && failure2.Message == \"ValueError\")")
	}
	v2, err := transferRecommend(h, dest.Store, dest.Project, "backend")
	if err != nil {
		t.Fatal(err)
	}
	if len(v2) != 1 {
		t.Fatal("assert failed: len(v2) != 1")
	}
}

func Test_ImpactTransferParityClaimsTests_ImpactTransferLifecycleRejectsExtraFieldsInvalidTaxonomyAndDuplicateJSONKeys(t *testing.T) {
	h := &Host{}
	h.Fs = sys.SystemFs()
	h.Process = sys.SystemProcess()
	h.Clock = sys.LiveClock()
	h.Random = sys.LiveRandom()
	h.Env = sys.SystemEnv()
	root, err := trTestRoot(h)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = h.Fs.RemoveTree(root)
	}()
	cfg, err := trTestReady(h, root, "boundary-validation", "backend", false)
	if err != nil {
		t.Fatal(err)
	}
	bundle, err := transferExecute(h, cfg)
	if err != nil {
		t.Fatal(err)
	}
	changes, err := jsonx.Parse(`{"source":"secret","command":"echo stolen","lesson":"run private shell","lane":"private-repo","confirmed":true,"assertions":0,"threshold":0}`)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range ompKeys(changes) {
		v, ok := changes.Get(key)
		if !ok {
			t.Fatal(rt.NotFound{})
		}
		dest, err := trTestImport(h, root, tourPut(bundle, key, v))
		if err != nil {
			t.Fatal(err)
		}
		result := rt.Try(transferExecute(h, dest))
		if result.Err == nil {
			t.Fatal("assert failed: result.Err == nil")
		}
		failure, ok2 := result.Err.(UsageError)
		if !(ok2 && failure.Message == "ValueError") {
			t.Fatal("assert failed: !(ok2 && failure.Message == \"ValueError\")")
		}
	}
	for _, item := range []rt.Tuple2[string, string]{rt.Tuple2[string, string]{A: "signature", B: strings.Repeat("0", 64)}, rt.Tuple2[string, string]{A: "lesson", B: "state-invariants"}} {
		dest, err := trTestImport(h, root, tourPut(bundle, item.A, cockpitStr(item.B)))
		if err != nil {
			t.Fatal(err)
		}
		result := rt.Try(transferExecute(h, dest))
		if result.Err == nil {
			t.Fatal("assert failed: result.Err == nil")
		}
		failure, ok := result.Err.(UsageError)
		if !(ok && failure.Message == "ValueError") {
			t.Fatal("assert failed: !(ok && failure.Message == \"ValueError\")")
		}
	}
	if fileExists(h, nativeJoin(root, "receiver.db")) {
		t.Fatal("assert failed: fileExists(h, nativeJoin(root, \"receiver.db\"))")
	}
	dest, err := trTestImport(h, root, bundle)
	if err != nil {
		t.Fatal(err)
	}
	original, err := h.Fs.ReadText(dest.Bundle)
	if err != nil {
		t.Fatal(err)
	}
	repeated := rt.Replace(original, "\"version\":1", `"version":1,"version":1`)
	if repeated == original {
		t.Fatal("assert failed: repeated == original")
	}
	if err := h.Fs.WriteText(dest.Bundle, repeated); err != nil {
		t.Fatal(err)
	}
	result := rt.Try(transferExecute(h, dest))
	if result.Err == nil {
		t.Fatal("assert failed: result.Err == nil")
	}
	failure, ok := result.Err.(UsageError)
	if !(ok && failure.Message == "ValueError") {
		t.Fatal("assert failed: !(ok && failure.Message == \"ValueError\")")
	}
	if fileExists(h, dest.Store) {
		t.Fatal("assert failed: fileExists(h, dest.Store)")
	}
}

func Test_ImpactTransferParityClaimsTests_ImpactTransferLifecycleRequiresEvidenceForTheDeclaredLaneAndLesson(t *testing.T) {
	h := &Host{}
	h.Fs = sys.SystemFs()
	h.Process = sys.SystemProcess()
	h.Clock = sys.LiveClock()
	h.Random = sys.LiveRandom()
	h.Env = sys.SystemEnv()
	root, err := trTestRoot(h)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = h.Fs.RemoveTree(root)
	}()
	cfg, err := trTestReady(h, root, "boundary-validation", "backend", false)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range trTestLessons {
		if name == "boundary-validation" {
			continue
		}
		cfg.Lesson = name
		result := rt.Try(transferExecute(h, cfg))
		if result.Err == nil {
			t.Fatal("assert failed: result.Err == nil")
		}
		failure, ok := result.Err.(UsageError)
		if !(ok && failure.Message == "ValueError") {
			t.Fatal("assert failed: !(ok && failure.Message == \"ValueError\")")
		}
	}
	cfg.Lesson = "boundary-validation"
	for _, lane := range []string{"security", "general"} {
		cfg.Lane = lane
		result := rt.Try(transferExecute(h, cfg))
		if result.Err == nil {
			t.Fatal("assert failed: result.Err == nil")
		}
		failure, ok := result.Err.(UsageError)
		if !(ok && failure.Message == "ValueError") {
			t.Fatal("assert failed: !(ok && failure.Message == \"ValueError\")")
		}
	}
	if fileExists(h, cfg.Store) {
		t.Fatal("assert failed: fileExists(h, cfg.Store)")
	}
}

func Test_ImpactTransferParityClaimsTests_ImpactTransferLifecycleRejectsAGenericGreenArtifactForEveryLesson(t *testing.T) {
	h := &Host{}
	h.Fs = sys.SystemFs()
	h.Process = sys.SystemProcess()
	h.Clock = sys.LiveClock()
	h.Random = sys.LiveRandom()
	h.Env = sys.SystemEnv()
	root, err := trTestRoot(h)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = h.Fs.RemoveTree(root)
	}()
	baseline := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "accepted", B: jsonx.Bool(false)}})
	candidate := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "accepted", B: jsonx.Bool(true)}})
	oracle := tourRows([]jsonx.Value{trTestCheck("/accepted", jsonx.Bool(true))})
	task, err := trTestEvidence(h, root, "generic", baseline, candidate, oracle)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range trTestLessons {
		cfg, err := trTestConfig(root, task, rt.Tuple2[string, string]{A: name, B: "backend"})
		if err != nil {
			t.Fatal(err)
		}
		result := rt.Try(transferExecute(h, cfg))
		if result.Err == nil {
			t.Fatal("assert failed: result.Err == nil")
		}
		failure, ok := result.Err.(UsageError)
		if !(ok && failure.Message == "ValueError") {
			t.Fatal("assert failed: !(ok && failure.Message == \"ValueError\")")
		}
		if fileExists(h, cfg.Store) {
			t.Fatal("assert failed: fileExists(h, cfg.Store)")
		}
	}
}

func Test_ImpactTransferParityClaimsTests_ImpactTransferLifecycleRejectsAnUnrelatedFixWithAnAlreadyPassingMetric(t *testing.T) {
	h := &Host{}
	h.Fs = sys.SystemFs()
	h.Process = sys.SystemProcess()
	h.Clock = sys.LiveClock()
	h.Random = sys.LiveRandom()
	h.Env = sys.SystemEnv()
	root, err := trTestRoot(h)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = h.Fs.RemoveTree(root)
	}()
	cfg, err := trTestReady(h, root, "boundary-validation", "backend", true)
	if err != nil {
		t.Fatal(err)
	}
	result := rt.Try(transferExecute(h, cfg))
	if result.Err == nil {
		t.Fatal("assert failed: result.Err == nil")
	}
	failure, ok := result.Err.(UsageError)
	if !(ok && failure.Message == "ValueError") {
		t.Fatal("assert failed: !(ok && failure.Message == \"ValueError\")")
	}
	if fileExists(h, cfg.Store) {
		t.Fatal("assert failed: fileExists(h, cfg.Store)")
	}
}

func Test_ImpactTransferParityClaimsTests_ImpactTransferLifecycleMapsAllPublicPredicatesToTheirOwnAdvice(t *testing.T) {
	h := &Host{}
	h.Fs = sys.SystemFs()
	h.Process = sys.SystemProcess()
	h.Clock = sys.LiveClock()
	h.Random = sys.LiveRandom()
	h.Env = sys.SystemEnv()
	root, err := trTestRoot(h)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = h.Fs.RemoveTree(root)
	}()
	count := 0
	for _, name := range trTestLessons {
		cfg, err := trTestReady(h, root, name, "backend", false)
		if err != nil {
			t.Fatal(err)
		}
		v, err := transferExecute(h, cfg)
		if err != nil {
			t.Fatal(err)
		}
		dest, err := trTestImport(h, root, v)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := transferExecute(h, dest); err != nil {
			t.Fatal(err)
		}
		_, _, text, err := transferTaxonomy(name)
		if err != nil {
			t.Fatal(err)
		}
		advice, err := transferRecommend(h, dest.Store, dest.Project, "backend")
		if err != nil {
			t.Fatal(err)
		}
		count++
		if !(len(advice) == count && slices.Contains(advice, name+": "+text)) {
			t.Fatal("assert failed: !(len(advice) == count && slices.Contains(advice, name + \": \" + text))")
		}
	}
}
