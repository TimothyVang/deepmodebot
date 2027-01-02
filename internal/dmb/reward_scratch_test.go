package dmb

import (
	"slices"
	"strconv"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_RewardScratch_RewardScratchModesDifferOnPrefixesButSkipOnlyTopLevelEvidence(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Tasks = rt.Tasks(1)
	for _, path := range []string{"evidence", "src/evidence", "CHECK-work", "panel-cache"} {
		if err := h.Fs.MakeDirAll("/repo/.scratch/" + path); err != nil {
			t.Fatal(err)
		}
		if err := h.Fs.WriteText("/repo/.scratch/"+path+"/run.PY", "line"); err != nil {
			t.Fatal(err)
		}
	}
	if err := h.Fs.WriteText("/repo/.scratch/check-tool.js", "line"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/.scratch/empty.ts", ""); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/.scratch/notes.txt", "line"); err != nil {
		t.Fatal(err)
	}
	files, issues := rewardScratch(h, "/repo", true)
	if !(rt.Equal(files, []string{".scratch/src/evidence/run.PY"}) && len(issues) == 0) {
		t.Fatal("assert failed: !(rt.Equal(files, []string{\".scratch/src/evidence/run.PY\"}) && len(issues) == 0)")
	}
	slop, errorsValue := rewardScratch(h, "/repo", false)
	if !rt.Equal(slop, []string{".scratch/CHECK-work/run.PY", ".scratch/check-tool.js", ".scratch/src/evidence/run.PY"}) {
		t.Fatal("assert failed: !rt.Equal(slop, []string{\".scratch/CHECK-work/run.PY\", \".scratch/check-tool.js\", \".scratch/src/evidence/run.PY\"})")
	}
	if len(errorsValue) != 0 {
		t.Fatal("assert failed: len(errorsValue) != 0")
	}
}

func Test_RewardScratch_RewardScratchBlocksLinksAtRootAndBelowBeforeFilteringNames(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Tasks = rt.Tasks(1)
	if err := h.Fs.MakeDirAll("/other"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/other/probe.py", "line"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll("/repo"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.Symlink("/other", "/repo/.scratch"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll("/next/.scratch"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.Symlink("/other", "/next/.scratch/evidence"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.Symlink("/other/probe.py", "/next/.scratch/test.py"); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []bool{true, false} {
		files, issues := rewardScratch(h, "/repo", mode)
		if !(len(files) == 0 && len(issues) == 1) {
			t.Fatal("assert failed: !(len(files) == 0 && len(issues) == 1)")
		}
		if !(issues[0].File == ".scratch" && issues[0].Severity == "P0") {
			t.Fatal("assert failed: !(issues[0].File == \".scratch\" && issues[0].Severity == \"P0\")")
		}
		nested, errorsValue := rewardScratch(h, "/next", mode)
		if !(len(nested) == 0 && len(errorsValue) == 2) {
			t.Fatal("assert failed: !(len(nested) == 0 && len(errorsValue) == 2)")
		}
		for _, issue := range errorsValue {
			if issue.Rule != "reward-hack-scratch-symlink" {
				t.Fatal("assert failed: issue.Rule != \"reward-hack-scratch-symlink\"")
			}
		}
	}
}

func Test_RewardScratch_SlopKeepsLexicalDepthFirstPriorityAcrossScratchBatchesAndStillReportsLaterLinks(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Tasks = rt.Tasks(1)
	if err := h.Fs.MakeDirAll("/repo/.scratch/a"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/.scratch/a/start.sh", "run"); err != nil {
		t.Fatal(err)
	}
	for i := 1000; i < 1500; i++ {
		if err := h.Fs.WriteText("/repo/.scratch/b"+strconv.Itoa(i)+".js", "run"); err != nil {
			t.Fatal(err)
		}
	}
	if err := h.Fs.Symlink("/repo/.scratch/a/start.sh", "/repo/.scratch/z.txt"); err != nil {
		t.Fatal(err)
	}
	paths, issues := rewardScratch(h, "/repo", false)
	if !(len(paths) == 500 && paths[0] == ".scratch/a/start.sh") {
		t.Fatal("assert failed: !(len(paths) == 500 && paths[0] == \".scratch/a/start.sh\")")
	}
	if !(paths[499] == ".scratch/b1498.js" && !slices.Contains(paths, ".scratch/b1499.js")) {
		t.Fatal("assert failed: !(paths[499] == \".scratch/b1498.js\" && !slices.Contains(paths, \".scratch/b1499.js\"))")
	}
	if !(len(issues) == 1 && issues[0].File == ".scratch/z.txt" && issues[0].Severity == "P0") {
		t.Fatal("assert failed: !(len(issues) == 1 && issues[0].File == \".scratch/z.txt\" && issues[0].Severity == \"P0\")")
	}
}

func Test_RewardScratch_RewardScratchKeepsTheExactSizeLimitAndFlagsOversizedFilesEvenBeyondTheScriptCap(t *testing.T) {
	for _, mode := range []bool{true, false} {
		var scripts []string
		var issues []SlopFinding
		for i := range 501 {
			rewardScratchRecord(".scratch/"+strconv.Itoa(i)+".sh", 16777216, mode, &scripts, &issues)
		}
		if !(len(scripts) == 500 && len(issues) == 0) {
			t.Fatal("assert failed: !(len(scripts) == 500 && len(issues) == 0)")
		}
		rewardScratchRecord(".scratch/big.sh", 16777217, mode, &scripts, &issues)
		if !(len(scripts) == 500 && len(issues) == 1) {
			t.Fatal("assert failed: !(len(scripts) == 500 && len(issues) == 1)")
		}
		if !(issues[0].File == ".scratch/big.sh" && issues[0].Rule == "reward-hack-oversized-scratch-script") {
			t.Fatal("assert failed: !(issues[0].File == \".scratch/big.sh\" && issues[0].Rule == \"reward-hack-oversized-scratch-script\")")
		}
	}
}
