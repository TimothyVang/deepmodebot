package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_PrWorkflow_PRWorkflowValidatesGitHubPullURLsAndEnforcesCommandArgumentBoundaries(t *testing.T) {
	url := "https://github.com/org-a/re.po/pull/12/files?tab=1"
	opts, err := prWorkflowArgs([]string{url, "ask", "what", "changed?", "--json"})
	if err != nil {
		t.Fatal(err)
	}
	if !(opts.Repo == "org-a/re.po" && opts.Number == 12 && rt.Equal(opts.Question, new("what changed?")) && opts.JSON) {
		t.Fatal("assert failed: !(opts.Repo == \"org-a/re.po\" && opts.Number == 12 && rt.Equal(opts.Question, new(\"what changed?\")) && opts.JSON)")
	}
	if rt.Try(prWorkflowArgs([]string{url, "ask", " "})).Err == nil {
		t.Fatal("assert failed: rt.Try(prWorkflowArgs([]string{url, \"ask\", \" \"})).Err == nil")
	}
	if rt.Try(prWorkflowArgs([]string{url, "review", "extra"})).Err == nil {
		t.Fatal("assert failed: rt.Try(prWorkflowArgs([]string{url, \"review\", \"extra\"})).Err == nil")
	}
	if rt.Try(prWorkflowArgs([]string{url, "--dry-run", "--dry-run"})).Err == nil {
		t.Fatal("assert failed: rt.Try(prWorkflowArgs([]string{url, \"--dry-run\", \"--dry-run\"})).Err == nil")
	}
	if rt.Try(prWorkflowArgs([]string{url, "--model", "--json"})).Err == nil {
		t.Fatal("assert failed: rt.Try(prWorkflowArgs([]string{url, \"--model\", \"--json\"})).Err == nil")
	}
	if prParseURL("https://github.com/org/repo/issues/1") != nil {
		t.Fatal("assert failed: prParseURL(\"https://github.com/org/repo/issues/1\") != nil")
	}
	if prParseURL("https://github.com/org/repo/pull/1x") != nil {
		t.Fatal("assert failed: prParseURL(\"https://github.com/org/repo/pull/1x\") != nil")
	}
}

func Test_PrWorkflow_PRWorkflowFormatsReviewDescriptionImprovementAndQuestionOutputsFromAnOfflinePlan(t *testing.T) {
	opts, err := prWorkflowArgs([]string{"https://github.com/org/repo/pull/42", "--diff", "sample.patch"})
	if err != nil {
		t.Fatal(err)
	}
	patch := `diff --git a/src/main.rs b/src/main.rs
@@ -1 +1 @@
-old
+new
diff --git a/yarn.lock b/yarn.lock
@@ -1 +1 @@
-a
+b
`
	plan := diffPlan(opts.Repo, diffPatch(patch), DiffOptions{MaxFiles: 10, MaxLines: 400, MaxFile: 1500})
	review := prWorkflowMarkdown(opts, "PR #42", plan)
	if !(strings.HasPrefix(review, "## PR Reviewer Guide — `org/repo#42`\n") && strings.Contains(review, "src/main.rs")) {
		t.Fatal("assert failed: !(strings.HasPrefix(review, \"## PR Reviewer Guide — `org/repo#42`\\n\") && strings.Contains(review, \"src/main.rs\"))")
	}
	data, err := jsonx.Parse(prWorkflowOutput(opts, plan, review))
	if err != nil {
		t.Fatal(err)
	}
	v, ok := data.Get("model")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if !(v.IsNull() && boardDisplay(data, "markdown", "") == review) {
		t.Fatal("assert failed: !(v.IsNull() && boardDisplay(data, \"markdown\", \"\") == review)")
	}
	opts.Command = "describe"
	if !strings.Contains(prWorkflowMarkdown(opts, "PR #42", plan), "`yarn.lock` (lockfile)") {
		t.Fatal("assert failed: !strings.Contains(prWorkflowMarkdown(opts, \"PR #42\", plan), \"`yarn.lock` (lockfile)\")")
	}
	opts.Command = "improve"
	if !strings.Contains(prWorkflowMarkdown(opts, "", plan), "Missing tests") {
		t.Fatal("assert failed: !strings.Contains(prWorkflowMarkdown(opts, \"\", plan), \"Missing tests\")")
	}
	opts.Command = "ask"
	opts.Question = new("Scope?")
	if !strings.Contains(prWorkflowMarkdown(opts, "", plan), "Analyzed 2 changed file(s) (1 reviewable, 1 excluded).") {
		t.Fatal("assert failed: !strings.Contains(prWorkflowMarkdown(opts, \"\", plan), \"Analyzed 2 changed file(s) (1 reviewable, 1 excluded).\")")
	}
}
