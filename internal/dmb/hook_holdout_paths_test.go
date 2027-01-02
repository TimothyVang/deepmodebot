package dmb

import (
	"slices"
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_HookHoldoutPaths_HookPathsDistinguishNetworkURLsFromLocalFilePrefixesAndDriveShares(t *testing.T) {
	for _, word := range []string{"https://example.org/a", "--url=HTTPS://host/a", "wss://host/a", "ftp://host/a"} {
		for _, variant := range hookWordVariants(word) {
			if strings.HasPrefix(variant, "//") {
				t.Fatal("assert failed: strings.HasPrefix(variant, \"//\")")
			}
		}
	}
	if !slices.Contains(hookWordVariants("--out:/tmp/x"), "/tmp/x") {
		t.Fatal("assert failed: !slices.Contains(hookWordVariants(\"--out:/tmp/x\"), \"/tmp/x\")")
	}
	if !slices.Contains(hookWordVariants("file:///C:/x"), "///C:/x") {
		t.Fatal("assert failed: !slices.Contains(hookWordVariants(\"file:///C:/x\"), \"///C:/x\")")
	}
	if !slices.Contains(hookWordVariants("xhttps://h/x"), "//h/x") {
		t.Fatal("assert failed: !slices.Contains(hookWordVariants(\"xhttps://h/x\"), \"//h/x\")")
	}
	if hookPrepPath("file://localhost/C:/foo") != "C:/foo" {
		t.Fatal("assert failed: hookPrepPath(\"file://localhost/C:/foo\") != \"C:/foo\"")
	}
	if hookPrepPath(`\\?\UNC\host\C$\dir`) != "C:/dir" {
		t.Fatal("assert failed: hookPrepPath(`\\\\?\\UNC\\host\\C$\\dir`) != \"C:/dir\"")
	}
	if hookPrepPath("//?/GLOBALROOT/Device/HarddiskVolume11/dir") != "/dir" {
		t.Fatal("assert failed: hookPrepPath(\"//?/GLOBALROOT/Device/HarddiskVolume11/dir\") != \"/dir\"")
	}
	if hookPrepPath("//./GLOBALROOT/??/UNC/host/d$/dir") != "d:/dir" {
		t.Fatal("assert failed: hookPrepPath(\"//./GLOBALROOT/??/UNC/host/d$/dir\") != \"d:/dir\"")
	}
	if !hookHasHoldoutSegment([][]string{[]string{"dir", ".DEEPMODEBOT-holdout. :stream"}}) {
		t.Fatal("assert failed: !hookHasHoldoutSegment([][]string{[]string{\"dir\", \".DEEPMODEBOT-holdout. :stream\"}})")
	}
	if !rt.Equal(hookExpandBraces("x{a,b}{1,2}", 3), []string{"xa1", "xa2", "xb1"}) {
		t.Fatal("assert failed: !rt.Equal(hookExpandBraces(\"x{a,b}{1,2}\", 3), []string{\"xa1\", \"xa2\", \"xb1\"})")
	}
}

func Test_HookHoldoutPaths_HookGlobsIsolateDotDirectoriesAndCatchNamedTargetPatterns(t *testing.T) {
	root := []string{"/", "users", "test", ".private"}
	if !hookGlobMatchSegs([]string{"/", "users", "*", ".pri[!x]ate"}, root) {
		t.Fatal("assert failed: !hookGlobMatchSegs([]string{\"/\", \"users\", \"*\", \".pri[!x]ate\"}, root)")
	}
	if !hookGlobMatchSegs([]string{"/", "**", "**", ".private", "entry"}, root) {
		t.Fatal("assert failed: !hookGlobMatchSegs([]string{\"/\", \"**\", \"**\", \".private\", \"entry\"}, root)")
	}
	if !hookGlobMatchSegs([]string{"/", "users", "test", "**"}, root) {
		t.Fatal("assert failed: !hookGlobMatchSegs([]string{\"/\", \"users\", \"test\", \"**\"}, root)")
	}
	if hookGlobMatchSegs([]string{"/", "users", "test", "*"}, root) {
		t.Fatal("assert failed: hookGlobMatchSegs([]string{\"/\", \"users\", \"test\", \"*\"}, root)")
	}
	if hookGlobMatchSegs([]string{"/", "users", "test", ".*"}, root) {
		t.Fatal("assert failed: hookGlobMatchSegs([]string{\"/\", \"users\", \"test\", \".*\"}, root)")
	}
	if hookGlobMatchSegs([]string{"/", "users", "test", ".private2"}, root) {
		t.Fatal("assert failed: hookGlobMatchSegs([]string{\"/\", \"users\", \"test\", \".private2\"}, root)")
	}
	scan := HookHoldoutScan{
		Homes:      []string{},
		Cwd:        []string{"/", "tmp", "repo"},
		Roots:      [][]string{root},
		Tmp:        [][]string{[]string{"/", "tmp"}},
		RealBudget: 200,
	}
	if !hookAbove(scan, [][]string{[]string{"/", "users", "*"}}, true) {
		t.Fatal("assert failed: !hookAbove(scan, [][]string{[]string{\"/\", \"users\", \"*\"}}, true)")
	}
	if hookAbove(scan, [][]string{[]string{"/", "users", "*"}}, false) {
		t.Fatal("assert failed: hookAbove(scan, [][]string{[]string{\"/\", \"users\", \"*\"}}, false)")
	}
	if !hookInTmp(scan, []string{"/", "tmp", "other"}) {
		t.Fatal("assert failed: !hookInTmp(scan, []string{\"/\", \"tmp\", \"other\"})")
	}
	if hookInTmp(scan, []string{"/", "tmp", "repo", "file"}) {
		t.Fatal("assert failed: hookInTmp(scan, []string{\"/\", \"tmp\", \"repo\", \"file\"})")
	}
}

func Test_HookHoldoutPaths_HookPathChecksRespectHomeBoundariesAndCacheRealPathsUnderAFixedBudget(t *testing.T) {
	if !rt.Equal(hookMatchPrefixSlashOrEnd(hookHomeSpelling(), "$env:USERPROFILE/path"), new(16)) {
		t.Fatal("assert failed: !rt.Equal(hookMatchPrefixSlashOrEnd(hookHomeSpelling(), \"$env:USERPROFILE/path\"), new(16))")
	}
	if hookMatchPrefixSlashOrEnd(hookHomeSpelling(), "$HOMEWORK/path") != nil {
		t.Fatal("assert failed: hookMatchPrefixSlashOrEnd(hookHomeSpelling(), \"$HOMEWORK/path\") != nil")
	}
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/.scratch/repo"); err != nil {
		t.Fatal(err)
	}
	found := hookToSegs(h, "/.scratch/repo")
	if found == nil {
		found = new([]string{"/"})
	}
	cwd := *found
	scan := HookHoldoutScan{Homes: []string{}, Cwd: slices.Clone(cwd), Roots: [][]string{}, Tmp: [][]string{}, RealBudget: 1}
	first := hookResolveRealCached(h, &scan, "src/a", cwd, false)
	if scan.RealBudget != 0 {
		t.Fatal("assert failed: scan.RealBudget != 0")
	}
	if !rt.Equal(hookResolveRealCached(h, &scan, "src/a", cwd, false), first) {
		t.Fatal("assert failed: !rt.Equal(hookResolveRealCached(h, &scan, \"src/a\", cwd, false), first)")
	}
	if scan.BudgetExhausted {
		t.Fatal("assert failed: scan.BudgetExhausted")
	}
	if hookResolveRealCached(h, &scan, "src/b", cwd, false) != nil {
		t.Fatal("assert failed: hookResolveRealCached(h, &scan, \"src/b\", cwd, false) != nil")
	}
	if !scan.BudgetExhausted {
		t.Fatal("assert failed: !scan.BudgetExhausted")
	}
	if !rt.Equal(hookToAbsSegs(h, "src/../file", cwd), hookToAbsSegs(h, "file", cwd)) {
		t.Fatal("assert failed: !rt.Equal(hookToAbsSegs(h, \"src/../file\", cwd), hookToAbsSegs(h, \"file\", cwd))")
	}
}
