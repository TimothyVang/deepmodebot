package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_ReviewScoreFiles_ReviewAdjudicationOnlyAcceptsFilesUnderReviewRuns(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	root := "/project"
	if err := h.Fs.MakeDirAll(nativeJoin(root, ".scratch/review-runs")); err != nil {
		t.Fatal(err)
	}
	output, err := rvOutputPath(h, root, ".scratch/review-runs/worksheet.json")
	if err != nil {
		t.Fatal(err)
	}
	v, err := inside(h, output, root)
	if err != nil {
		t.Fatal(err)
	}
	if !v {
		t.Fatal("assert failed: !v")
	}
	for _, bad := range []string{".scratch/review-runs", ".scratch/review-runs/../wrong.json", ".scratch/review-runs-copy/sheet.json"} {
		result := rt.Try(rvOutputPath(h, root, bad))
		if result.Err == nil {
			t.Fatal("assert failed: result.Err == nil")
		}
		failure, ok := result.Err.(UsageError)
		if !(ok && failure.Message == "adjudication output must be under .scratch/review-runs") {
			t.Fatal("assert failed: !(ok && failure.Message == \"adjudication output must be under .scratch/review-runs\")")
		}
	}
}

func Test_ReviewScoreFiles_ReviewEvidenceCreateNewReportsFileCollisionsWithoutReplacingTheFirstReceipt(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/run"); err != nil {
		t.Fatal(err)
	}
	if err := rvWriteFile(h, "/run/sheet", "first"); err != nil {
		t.Fatal(err)
	}
	var expected string
	if sys.Target() == sys.Windows {
		expected = "The file exists. (os error 80)"
	} else {
		expected = gateMapError(sys.Exists)
	}
	if err := rvWriteFile(h, "/run/sheet", "other"); err != nil {
		switch failure := err.(type) {
		case UsageError:
			if failure.Message != "/run/sheet: "+expected {
				t.Fatal("assert failed: failure.Message != \"/run/sheet: \" + expected")
			}
		}
	}
	v, err := h.Fs.ReadText("/run/sheet")
	if err != nil {
		t.Fatal(err)
	}
	if v != "first" {
		t.Fatal("assert failed: v != \"first\"")
	}
}
