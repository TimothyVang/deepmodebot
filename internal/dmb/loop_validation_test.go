package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_LoopValidation_LoopGoalDoesNotLetASmallerManifestSilentlyRedefineUserRequirements(t *testing.T) {
	data, err := jsonx.Parse(`{"inventory":[{"id":"find","status":"included","slice":"search"},{"id":"read","status":"blocked"},{"id":"sync","status":"pending"},{"id":"pdf","status":"non_target"},{"id":"export","status":"duplicate"}]}`)
	if err != nil {
		t.Fatal(err)
	}
	manifest := new(data)
	if err := loopCheckRequirements(new("find, read, sync"), manifest, "goal"); err != nil {
		t.Fatal(err)
	}
	if err := loopCheckRequirements(nil, nil, "goal"); err != nil {
		t.Fatal(err)
	}
	if rt.TryUnit(loopCheckRequirements(nil, manifest, "goal")).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(loopCheckRequirements(nil, manifest, \"goal\")).Err == nil")
	}
	if rt.TryUnit(loopCheckRequirements(new("find"), nil, "goal")).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(loopCheckRequirements(new(\"find\"), nil, \"goal\")).Err == nil")
	}
	for _, raw := range []string{"", "find,find", "find,,read", "find,missing", "find,pdf", "find,export"} {
		if rt.TryUnit(loopCheckRequirements(new(raw), manifest, "goal")).Err == nil {
			t.Fatal("assert failed: rt.TryUnit(loopCheckRequirements(new(raw), manifest, \"goal\")).Err == nil")
		}
	}
}

func Test_LoopValidation_LoopCoverageRejectsUnprovenSourcesUncountedSweepsAndAnUnstatedArtifactPolicy(t *testing.T) {
	raw := `{"product":"P","slices":[{"id":"s","title":"Ship","check":"run"}],"inventory":[{"id":"i","status":"included","slice":"s"}],"coverage":{"sources":[{"id":"a","status":"exhausted","evidence":"page 9"},{"id":"b","status":"pending"}],"sweeps":[{"query":"q","new_sources":0,"new_items":3}],"artifacts":"required"}}`
	v, err := jsonx.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	if err := loopValidateManifestValue(v, "manifest"); err != nil {
		t.Fatal(err)
	}
	for _, item := range []rt.Tuple3[string, string, string]{rt.Tuple3[string, string, string]{A: `[{"id":"i","status":"included","slice":"s"}]`, B: "[]", C: "manifest: 'coverage' requires a non-empty 'inventory' of the collected items"}, rt.Tuple3[string, string, string]{A: "\"sources\"", B: "\"places\"", C: "manifest: coverage requires a non-empty 'sources' array"}, rt.Tuple3[string, string, string]{A: `"id":"a"`, B: `"id":" "`, C: "manifest: coverage source #1 requires a non-empty 'id' string"}, rt.Tuple3[string, string, string]{A: "\"exhausted\"", B: "\"done\"", C: "manifest: coverage source #1 (a) 'status' must be one of exhausted, blocked, pending"}, rt.Tuple3[string, string, string]{A: "page 9", B: " ", C: "manifest: coverage source #1 (a) status 'exhausted' requires non-empty 'evidence'"}, rt.Tuple3[string, string, string]{A: `"id":"b"`, B: `"id":"a"`, C: "manifest: duplicate coverage source id \"a\""}, rt.Tuple3[string, string, string]{A: "\"sweeps\"", B: "\"passes\"", C: "manifest: coverage requires a 'sweeps' array"}, rt.Tuple3[string, string, string]{A: "\"new_items\":3", B: "\"new_items\":-1", C: "manifest: coverage sweep #1 requires a 'query' string and non-negative integer 'new_sources' and 'new_items'"}, rt.Tuple3[string, string, string]{A: "\"new_items\":3", B: `"new_items":"3"`, C: "manifest: coverage sweep #1 requires a 'query' string and non-negative integer 'new_sources' and 'new_items'"}, rt.Tuple3[string, string, string]{A: `"artifacts":"required"`, B: `"artifacts":"links"`, C: "manifest: coverage 'artifacts' must be 'required' or 'none'"}} {
		invalid, err := jsonx.Parse(rt.Replace(raw, item.A, item.B))
		if err != nil {
			t.Fatal(err)
		}
		actual := ""
		if err := loopValidateManifestValue(invalid, "manifest"); err != nil {
			switch failure := err.(type) {
			case DbError:
				actual = failure.Message
			}
		}
		if actual != item.C {
			t.Fatal("assert failed: actual != item.C")
		}
	}
	v2, err := jsonx.Parse(`{"product":"P","slices":[{"id":"s","title":"Ship","check":"run"}],"coverage":null}`)
	if err != nil {
		t.Fatal(err)
	}
	if err := loopValidateManifestValue(v2, "manifest"); err != nil {
		t.Fatal(err)
	}
}

func Test_LoopValidation_LoopManifestsResolveForwardReferencesAndPreservePinnedSeedChoices(t *testing.T) {
	raw := `{"product":"P","slices":[{"id":"s","title":"Ship","check":"run","sprint":1}],"seed_ledger":{"underlying_job":"work","candidates":[{"id":"a","ref":"doc","status":"superseded","replaced_by":"b","evidence":"review","pinned":false},{"id":"b","ref":"doc2","status":"adopted"}]},"inventory":[{"id":"i","status":"duplicate","duplicate_of":"j"},{"id":"j","status":"included","slice":"s"}]}`
	v, err := jsonx.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	if err := loopValidateManifestValue(v, "manifest"); err != nil {
		t.Fatal(err)
	}
	for _, item := range []rt.Tuple2[string, string]{rt.Tuple2[string, string]{A: "false", B: "true"}, rt.Tuple2[string, string]{A: "review", B: " "}, rt.Tuple2[string, string]{A: "adopted", B: "unknown"}, rt.Tuple2[string, string]{A: "\"sprint\":1", B: "\"sprint\":true"}, rt.Tuple2[string, string]{A: `"slice":"s"`, B: `"slice":"missing"`}, rt.Tuple2[string, string]{A: `,"slice":"s"`, B: ""}, rt.Tuple2[string, string]{A: `"slice":"s"`, B: "\"slice\":null"}, rt.Tuple2[string, string]{A: `"status":"included","slice":"s"`, B: `"status":"duplicate","duplicate_of":"i"`}, rt.Tuple2[string, string]{A: `"duplicate_of":"j"`, B: `"duplicate_of":"i"`}} {
		invalid, err := jsonx.Parse(rt.Replace(raw, item.A, item.B))
		if err != nil {
			t.Fatal(err)
		}
		if rt.TryUnit(loopValidateManifestValue(invalid, "manifest")).Err == nil {
			t.Fatal("assert failed: rt.TryUnit(loopValidateManifestValue(invalid, \"manifest\")).Err == nil")
		}
	}
}

func Test_LoopValidation_LoopBlockedInventoryNeedsEvidenceAnUnblockStepAndValidAttempts(t *testing.T) {
	raw := `{"product":"P","sme_gate":"required","slices":[{"id":"s","title":"Ship","check":"run"}],"inventory":[{"id":"i","status":"blocked","evidence":"offline","unblock":"connect","attempts":["retry"]}]}`
	v, err := jsonx.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	if err := loopValidateManifestValue(v, "manifest"); err != nil {
		t.Fatal(err)
	}
	for _, attempt := range []string{"false", "-1", "[1]", "[\"  \"]", "2.5"} {
		invalid, err := jsonx.Parse(rt.Replace(raw, "[\"retry\"]", attempt))
		if err != nil {
			t.Fatal(err)
		}
		if rt.TryUnit(loopValidateManifestValue(invalid, "manifest")).Err == nil {
			t.Fatal("assert failed: rt.TryUnit(loopValidateManifestValue(invalid, \"manifest\")).Err == nil")
		}
	}
	for _, key := range []string{"evidence", "unblock", "required"} {
		v2, err := jsonx.Parse(rt.Replace(raw, key, ""))
		if err != nil {
			t.Fatal(err)
		}
		if rt.TryUnit(loopValidateManifestValue(v2, "manifest")).Err == nil {
			t.Fatal("assert failed: rt.TryUnit(loopValidateManifestValue(v2, \"manifest\")).Err == nil")
		}
	}
}

func Test_LoopValidation_LoopManifestPathsStayBeneathTheRepository(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/project"); err != nil {
		t.Fatal(err)
	}
	root, err := h.Fs.Resolve("/project")
	if err != nil {
		t.Fatal(err)
	}
	raw := `{"product":"X","slices":[{"id":"first","title":"Build","check":"verify"}]}`
	if err := h.Fs.WriteText(nativeJoin(root, "scope.json"), raw); err != nil {
		t.Fatal(err)
	}
	path, data, err := loopLoadManifest(h, "scope.json", root, "goal")
	if err != nil {
		t.Fatal(err)
	}
	if !(path == "scope.json" && boardDisplay(data, "product", "") == "X") {
		t.Fatal("assert failed: !(path == \"scope.json\" && boardDisplay(data, \"product\", \"\") == \"X\")")
	}
	if loopRelInsideRoot(h, root, root) != nil {
		t.Fatal("assert failed: loopRelInsideRoot(h, root, root) != nil")
	}
	if loopRelInsideRoot(h, nativeJoin(root, "../sibling/file"), root) != nil {
		t.Fatal("assert failed: loopRelInsideRoot(h, nativeJoin(root, \"../sibling/file\"), root) != nil")
	}
	if rt.Try2(loopLoadManifest(h, "../scope.json", root, "goal")).Err == nil {
		t.Fatal("assert failed: rt.Try2(loopLoadManifest(h, \"../scope.json\", root, \"goal\")).Err == nil")
	}
}
