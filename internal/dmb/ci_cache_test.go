package dmb

import (
	"strconv"
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_CiCache_CIStepsLookForDmbBesideTheProgramThatRunsTheGate(t *testing.T) {
	if sys.Target() == sys.Windows {
		if ciFoldersWith("C:\\new\\dmb.exe", "C:\\old;C:\\x") != `C:\new;C:\old;C:\x` {
			t.Fatal("assert failed: ciFoldersWith(\"C:\\\\new\\\\dmb.exe\", \"C:\\\\old;C:\\\\x\") != `C:\\new;C:\\old;C:\\x`")
		}
		if ciFoldersWith("C:\\new\\dmb-gate.exe", "C:\\old") != "C:\\old" {
			t.Fatal("assert failed: ciFoldersWith(\"C:\\\\new\\\\dmb-gate.exe\", \"C:\\\\old\") != \"C:\\\\old\"")
		}
	} else {
		if ciFoldersWith("/new/dmb", "/old:/x") != "/new:/old:/x" {
			t.Fatal("assert failed: ciFoldersWith(\"/new/dmb\", \"/old:/x\") != \"/new:/old:/x\"")
		}
		if ciFoldersWith("/new/dmb-gate", "/old") != "/old" {
			t.Fatal("assert failed: ciFoldersWith(\"/new/dmb-gate\", \"/old\") != \"/old\"")
		}
	}
}

func Test_CiCache_WindowsBloodToolIdentityFollowsTestSDKInstallationAndLibraryReplacement(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	sdk := nativeJoin("/repo", ciTestSdkValue)
	var identities []string
	for _, content := range []string{"", "first", "other"} {
		if !(content == "") {
			if err := h.Fs.MakeDirAll(sdk + "/um/x64"); err != nil {
				t.Fatal(err)
			}
			if err := h.Fs.WriteText(sdk+"/um/x64/winsqlite3.lib", content); err != nil {
				t.Fatal(err)
			}
		}
		var tools rt.Map[string, string]
		cache := CiTools{Paths: rt.Map[string, *string]{}, Identities: rt.Map[string, string]{}}
		if !ciTestSdk(h, "/repo", &tools, &cache) {
			t.Fatal("assert failed: !ciTestSdk(h, \"/repo\", &tools, &cache)")
		}
		v, _ := tools.Get(sdk)
		identities = append(identities, v)
	}
	if identities[0] != "" {
		t.Fatal("assert failed: identities[0] != \"\"")
	}
	if !(len(identities[1]) == 64 && len(identities[2]) == 64) {
		t.Fatal("assert failed: !(len(identities[1]) == 64 && len(identities[2]) == 64)")
	}
	if identities[1] == identities[2] {
		t.Fatal("assert failed: identities[1] == identities[2]")
	}
}

func Test_CiCache_CIFileIdentitiesUsePlatformFileModesAndTheCurrentDigest(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	path := "/dmb-ci-identity-fixture"
	if err := h.Fs.WriteText(path, "first"); err != nil {
		t.Fatal(err)
	}
	var mode uint16
	if sys.Target() == sys.Windows {
		mode = ciReadonly(path)
	} else {
		v, err := h.Fs.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		mode = v.Mode
	}
	expected := strconv.Itoa(int(mode)) + ":" + boardDigest(h, path)
	if !rt.Equal(ciFileIdentity(h, path), new(expected)) {
		t.Fatal("assert failed: !rt.Equal(ciFileIdentity(h, path), new(expected))")
	}
	if err := h.Fs.WriteText(path, "second"); err != nil {
		t.Fatal(err)
	}
	if !rt.Equal(ciFileIdentity(h, path), new(strconv.Itoa(int(mode))+":"+boardDigest(h, path))) {
		t.Fatal("assert failed: !rt.Equal(ciFileIdentity(h, path), new(strconv.Itoa(int(mode)) + \":\" + boardDigest(h, path)))")
	}
	if ciFileIdentity(h, "/") != nil {
		t.Fatal("assert failed: ciFileIdentity(h, \"/\") != nil")
	}
}

func Test_CiCache_CISourceFingerprintsIncludeInstalledEditorAndGeneratedFiles(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/repo/node_modules/pkg"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll("/repo/.venv/pkg/__pycache__"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll("/repo/nested/.scratch"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/node_modules/pkg/cache.tmp", "a"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/.venv/pkg/__pycache__/a.pyc", "a"); err != nil {
		t.Fatal(err)
	}
	first := ciSourceDigest(h, "/repo")
	if first == nil {
		t.Fatal("assert failed: first == nil")
	}
	if err := h.Fs.WriteText("/repo/nested/.scratch/cache", "b"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/cache.tmp", "b"); err != nil {
		t.Fatal(err)
	}
	if !rt.Equal(ciSourceDigest(h, "/repo"), first) {
		t.Fatal("assert failed: !rt.Equal(ciSourceDigest(h, \"/repo\"), first)")
	}
	if err := h.Fs.WriteText("/repo/node_modules/pkg/cache.tmp", "b"); err != nil {
		t.Fatal(err)
	}
	second := ciSourceDigest(h, "/repo")
	if rt.Equal(first, second) {
		t.Fatal("assert failed: rt.Equal(first, second)")
	}
	if err := h.Fs.WriteText("/repo/.venv/pkg/__pycache__/a.pyc", "b"); err != nil {
		t.Fatal(err)
	}
	if rt.Equal(second, ciSourceDigest(h, "/repo")) {
		t.Fatal("assert failed: rt.Equal(second, ciSourceDigest(h, \"/repo\"))")
	}
	if err := h.Fs.Symlink("/repo/nested", "/repo/link"); err != nil {
		t.Fatal(err)
	}
	if ciSourceDigest(h, "/repo") != nil {
		t.Fatal("assert failed: ciSourceDigest(h, \"/repo\") != nil")
	}
}

func Test_CiCache_CICacheInvalidatesFailedAndDriftingJobs(t *testing.T) {
	var cache rt.Map[string, string]
	var after rt.Map[string, string]
	for _, id := range []string{"stable", "failed", "changed", "untouched"} {
		cache.Insert(id, "old")
		after.Insert(id, "new")
	}
	results := []CiResult{CiResult{ID: "stable", Status: "cached", Hash: new("new")}, CiResult{ID: "failed", Status: "failed", Hash: new("new")}, CiResult{ID: "changed", Status: "passed", Hash: new("old")}}
	ciCacheUpdate(&cache, &results, after)
	if !(results[2].Status == "failed" && strings.Contains(results[2].Tail, "inputs changed")) {
		t.Fatal("assert failed: !(results[2].Status == \"failed\" && strings.Contains(results[2].Tail, \"inputs changed\"))")
	}
	if cache.Len() != 2 {
		t.Fatal("assert failed: cache.Len() != 2")
	}
	v, ok := cache.Get("stable")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if v != "new" {
		t.Fatal("assert failed: v != \"new\"")
	}
	v2, ok2 := cache.Get("untouched")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	if v2 != "old" {
		t.Fatal("assert failed: v2 != \"old\"")
	}
}

func Test_CiCache_CICacheRequiresEveryDeclaredInputAndExplicitGeneratedPaths(t *testing.T) {
	if !ciValidInputs([]string{"src/*.rs"}, []string{"src/main.rs"}) {
		t.Fatal("assert failed: !ciValidInputs([]string{\"src/*.rs\"}, []string{\"src/main.rs\"})")
	}
	if ciValidInputs([]string{"../foo"}, []string{"../foo"}) {
		t.Fatal("assert failed: ciValidInputs([]string{\"../foo\"}, []string{\"../foo\"})")
	}
	if ciValidInputs([]string{"src/*.rs", "other/*.rs"}, []string{"src/main.rs"}) {
		t.Fatal("assert failed: ciValidInputs([]string{\"src/*.rs\", \"other/*.rs\"}, []string{\"src/main.rs\"})")
	}
	if !ciSkipInput("target", "target", true, new([]string{"**"})) {
		t.Fatal("assert failed: !ciSkipInput(\"target\", \"target\", true, new([]string{\"**\"}))")
	}
	if ciSkipInput("target", "target", true, new([]string{"target/**"})) {
		t.Fatal("assert failed: ciSkipInput(\"target\", \"target\", true, new([]string{\"target/**\"}))")
	}
	if !ciSharedConfig("native/blood/package.blood") {
		t.Fatal("assert failed: !ciSharedConfig(\"native/blood/package.blood\")")
	}
	if !(ciSharedConfig("src/package.json") && ciSharedConfig("nested/node_modules/x")) {
		t.Fatal("assert failed: !(ciSharedConfig(\"src/package.json\") && ciSharedConfig(\"nested/node_modules/x\"))")
	}
	if !(ciSharedConfig(".deepmodebot/policy.xml") && !ciSharedConfig(".deepmodebot/sim.json")) {
		t.Fatal("assert failed: !(ciSharedConfig(\".deepmodebot/policy.xml\") && !ciSharedConfig(\".deepmodebot/sim.json\"))")
	}
	if !(!ciSharedConfig(".deepmodebot/sim/shards/r1.json") && ciSharedConfig(".deepmodebot/sim/other.json")) {
		t.Fatal("assert failed: !(!ciSharedConfig(\".deepmodebot/sim/shards/r1.json\") && ciSharedConfig(\".deepmodebot/sim/other.json\"))")
	}
}
