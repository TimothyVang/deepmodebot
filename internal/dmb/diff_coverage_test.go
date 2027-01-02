package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_DiffCoverage_DiffCoverageRecoversAtNewHunksAndAccumulatesRepeatedPaths(t *testing.T) {
	diff := `diff --git a/x.rs b/x.rs
@@ -1,3 +1,4 @@

+two
@@ -5 +6 @@
-old
+six
+++ b/y.rs
@@ -0,0 +1 @@
+y
+++ b/x.rs
@@ -8,0 +9 @@
+nine
`
	added := coverageAdded(diff)
	xs, _ := added.GetClone("x.rs")
	if !(len(xs) == 3 && xs[0] == 2 && xs[1] == 6 && xs[2] == 9) {
		t.Fatal("assert failed: !(len(xs) == 3 && xs[0] == 2 && xs[1] == 6 && xs[2] == 9)")
	}
	v, _ := added.GetClone("y.rs")
	if len(v) != 1 {
		t.Fatal("assert failed: len(v) != 1")
	}
}

func Test_DiffCoverage_DiffCoverageCountsAddedLinesDuplicateLCOVRecordsAndContiguousMisses(t *testing.T) {
	diff := `diff --git a/src/auth.rs b/src/auth.rs
--- a/src/auth.rs
+++ b/src/auth.rs
@@ -1,2 +1,7 @@
 fn check() {
+a
+b
+c
+d
+e
+f
 true
 }
`
	fmtValue, data, err := coverageParse(`TN:
SF:./src/auth.rs
DA:2,0
DA:2,1
DA:3,0
DA:4,0
DA:5,1
DA:6,0
DA:7,5
end_of_record
DA:3,8`, "")
	if err != nil {
		t.Fatal(err)
	}
	report := coverageReport(fmtValue, diff, &data)
	if !(report.TotalChangedLines == 6 && report.CoveredChangedLines == 3) {
		t.Fatal("assert failed: !(report.TotalChangedLines == 6 && report.CoveredChangedLines == 3)")
	}
	if coverageText(report) != "diff-coverage (lcov): 50.00% (3/6 instrumented changed lines covered, 6 total changed)\n  src/auth.rs (50.0%): uncovered lines 3-4, 6\n" {
		t.Fatalf("%s", "assert failed: coverageText(report) != \"diff-coverage (lcov): 50.00% (3/6 instrumented changed lines covered, 6 total changed)\\n  src/auth.rs (50.0%): uncovered lines 3-4, 6\\n\"")
	}
}

func Test_DiffCoverage_DiffCoverageReadsBothCoberturaAttributeOrdersAndOverlappingGoStatements(t *testing.T) {
	diff := `+++ b/pkg/calc.go
@@ -10,0 +11,4 @@
+a
+b
+c
+d
`
	xml := `<coverage><class filename="pkg/calc.go"><lines><line number="11" hits="1"/><line number="12" hits="1"/><line number="13" hits="0"/><line hits="1" number="14"/></lines></class><line number="13" hits="1"/></coverage>`
	fmtValue, data, err := coverageParse(xml, "")
	if err != nil {
		t.Fatal(err)
	}
	report := coverageReport(fmtValue, diff, &data)
	if !(report.Format == "cobertura" && report.CoveragePercent == 75.0) {
		t.Fatal("assert failed: !(report.Format == \"cobertura\" && report.CoveragePercent == 75.0)")
	}
	goValue, profile, err := coverageParse("mode: set\ngithub.com/a/pkg/calc.go:11.1,12.10 2 1\ngithub.com/a/pkg/calc.go:12.1,999999999.10 2 0\n", "")
	if err != nil {
		t.Fatal(err)
	}
	result := coverageReport(goValue, diff, &profile)
	if !(result.Format == "gocover" && result.CoveragePercent == 50.0) {
		t.Fatal("assert failed: !(result.Format == \"gocover\" && result.CoveragePercent == 50.0)")
	}
	if !(result.Files[0].UncoveredHunks[0].StartLine == 13 && result.Files[0].UncoveredHunks[0].EndLine == 14) {
		t.Fatal("assert failed: !(result.Files[0].UncoveredHunks[0].StartLine == 13 && result.Files[0].UncoveredHunks[0].EndLine == 14)")
	}
}

func Test_DiffCoverage_DiffCoveragePreservesQuotedGitPathsAndIgnoresDeletionOnlyChanges(t *testing.T) {
	diff := `+++ "b/caf\303\251.rs"
@@ -2 +2,2 @@
-old
+++ source
\ No newline at end of file
+more
+++ /dev/null
@@ -1 +0,0 @@
-removed
`
	fmtValue, data, err := coverageParse("SF:other.rs\nDA:1,1\n", "lcov")
	if err != nil {
		t.Fatal(err)
	}
	report := coverageReport(fmtValue, diff, &data)
	if !(len(report.Files) == 1 && report.Files[0].Path == "café.rs") {
		t.Fatal("assert failed: !(len(report.Files) == 1 && report.Files[0].Path == \"café.rs\")")
	}
	if !(report.TotalChangedLines == 2 && report.InstrumentedChangedLines == 0 && report.CoveragePercent == 0.0) {
		t.Fatal("assert failed: !(report.TotalChangedLines == 2 && report.InstrumentedChangedLines == 0 && report.CoveragePercent == 0.0)")
	}
	if coverageReport(fmtValue, "", &data).CoveragePercent != 100.0 {
		t.Fatal("assert failed: coverageReport(fmtValue, \"\", &data).CoveragePercent != 100.0")
	}
	if rt.Try2(coverageParse("not coverage", "")).Err == nil {
		t.Fatal("assert failed: rt.Try2(coverageParse(\"not coverage\", \"\")).Err == nil")
	}
	if rt.Try(coverageOptions([]string{"--lcov", "a", "--min-pct", "NaN"})).Err == nil {
		t.Fatal("assert failed: rt.Try(coverageOptions([]string{\"--lcov\", \"a\", \"--min-pct\", \"NaN\"})).Err == nil")
	}
	if rt.Try(coverageOptions([]string{"--coverage", "a", "--min-pct", "100.1"})).Err == nil {
		t.Fatal("assert failed: rt.Try(coverageOptions([]string{\"--coverage\", \"a\", \"--min-pct\", \"100.1\"})).Err == nil")
	}
	v, err := coverageOptions([]string{"--lcov", "a", "--coverage", "b", "--min-pct", "72.5"})
	if err != nil {
		t.Fatal(err)
	}
	if !rt.Equal(v.Minimum, new(float64(72.5))) {
		t.Fatal("assert failed: !rt.Equal(v.Minimum, new(float64(72.5)))")
	}
}

func Test_DiffCoverage_DiffCoverageCLIAppliesThresholdsToInstrumentedLinesAndDistinguishesUsageErrors(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Process = sys.TestProcess()
	h.Stdio = sys.NullStdio()
	if err := h.Fs.WriteText("/changes", `+++ b/lib.rs
@@ -0,0 +1,3 @@
+a
+b
+c
`); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/report", "SF:lib.rs\nDA:1,1\nDA:2,0\n"); err != nil {
		t.Fatal(err)
	}
	v, err := coverageReportCLI(h, []string{"--diff", "/changes", "--coverage", "/report", "--min-pct", "50", "--json"})
	if err != nil {
		t.Fatal(err)
	}
	if v != 0 {
		t.Fatal("assert failed: v != 0")
	}
	v2, err := coverageReportCLI(h, []string{"--diff", "/changes", "--lcov", "/report", "--min-pct", "50.01"})
	if err != nil {
		t.Fatal(err)
	}
	if v2 != 1 {
		t.Fatal("assert failed: v2 != 1")
	}
	v3, err := coverageReportCLI(h, []string{"--min-pct", "-1"})
	if err != nil {
		t.Fatal(err)
	}
	if v3 != 2 {
		t.Fatal("assert failed: v3 != 2")
	}
	v4, err := coverageReportCLI(h, []string{"--coverage", "/missing"})
	if err != nil {
		t.Fatal(err)
	}
	if v4 != 1 {
		t.Fatal("assert failed: v4 != 1")
	}
}
