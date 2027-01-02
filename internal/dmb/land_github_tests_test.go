package dmb

import (
	"strconv"
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

const landTHead string = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

const landTReviews string = `[{"author":{"login":"reviewer"},"commit":{"oid":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}}]`

const landTRollup string = `{"contexts":{"pageInfo":{"hasNextPage":false},"nodes":[{"name":"test","status":"COMPLETED","conclusion":"SUCCESS","databaseId":1,"detailsUrl":"u","checkSuite":{"workflowRun":{"databaseId":2}}},{"context":"old style","state":"SUCCESS","targetUrl":"v"}]}}`

// A pull request that is ready to merge.
func landTPull() string {
	return `{"number":7,"url":"https://example.com/pull/7","headRefOid":"` + landTHead + `","baseRefName":"main","mergeable":"MERGEABLE","isDraft":false,"body":"","labels":{"nodes":[]},"commits":{"nodes":[{"commit":{"statusCheckRollup":` + landTRollup + `}}]},"reviewThreads":{"pageInfo":{"hasNextPage":false},"nodes":[]},"comments":{"nodes":[]},"reviews":{"nodes":` + landTReviews + "}}"
}

// The same pull request with one part of its text changed.
func landTChanged(part, other string) (string, error) {
	pull := landTPull()
	if !strings.Contains(pull, part) {
		return "", DbError{Message: "the pull request has no " + part}
	}
	return rt.Replace(pull, part, other), nil
}

func landTJudge(pull string, reviewers []LandReviewer, tested bool) (LandFinding, error) {
	v, err := landAnswer(pull)
	if err != nil {
		return nil, err
	}
	return landJudgePull(v, landTHead, "main", reviewers, true, tested), nil
}

func landTReviewers() []LandReviewer {
	return []LandReviewer{LandReviewer{Login: "Reviewer[bot]", Ask: nil}}
}

func landTName(finding LandFinding) string {
	switch kind := finding.(type) {
	case LandFindingFailed:
		var text strings.Builder
		text.WriteString("failed")
		for _, check := range kind.Checks {
			text.WriteString(" " + strconv.Itoa(check.Check) + " " + strconv.Itoa(check.Run) + " " + check.What)
		}
		return text.String()
	case LandFindingUnreviewed:
		return "unreviewed " + strconv.Itoa(kind.At)
	case LandFindingDecided:
		switch kind2 := kind.Verdict.(type) {
		case LandVerdictReady:
			return "ready"
		case LandVerdictPending:
			return "pending"
		case LandVerdictRejected:
			return "rejected " + kind2.Why
		case LandVerdictConflicts:
			return "conflicts"
		case LandVerdictMerged:
			return "merged"
		default:
			panic("unreachable")
		}
	default:
		panic("unreachable")
	}
}

func landTSeen(pull string) (string, error) {
	v, err := landTJudge(pull, landTReviewers(), false)
	if err != nil {
		return "", err
	}
	return landTName(v), nil
}

// Why this pull request is not merged after its checks, or an empty text.
func landTLate(pull string) (string, error) {
	v, err := landTJudge(pull, landTReviewers(), true)
	if err != nil {
		return "", err
	}
	return rt.Or(landNoLongerReady(v), ""), nil
}

func landTThread(resolved bool, association string, kind, login string) (string, error) {
	empty := `"reviewThreads":{"pageInfo":{"hasNextPage":false},"nodes":[]`
	v, err := landTChanged(empty, `"reviewThreads":{"pageInfo":{"hasNextPage":false},"nodes":[{"id":"T1","isResolved":`+strconv.FormatBool(resolved)+`,"comments":{"nodes":[{"path":"a.rs","line":3,"body":"broken","authorAssociation":"`+association+`","author":{"login":"`+login+`","__typename":"`+kind+"\"}}]}}]")
	if err != nil {
		return "", err
	}
	return v, nil
}

func landTComment(body string) (string, error) {
	pull, err := landTChanged(landTReviews, "[]")
	if err != nil {
		return "", err
	}
	text := jsonx.Encode(cockpitStr(body))
	v, err := landTSeen(rt.Replace(pull, `"comments":{"nodes":[]}`, `"comments":{"nodes":[{"body":`+text+`,"author":{"login":"reviewer"}}]}`))
	if err != nil {
		return "", err
	}
	return v, nil
}

func landTState(commit, status string) string {
	return `<!-- codex-review-state:v1 {"code_review":{"commit_sha":"` + commit + `","status":"` + status + "\"}} -->\nCode Review of `" + landTHead + "`"
}

func landTReview(state string, commit, association string) string {
	return `{"state":"` + state + `","body":"rename it","authorAssociation":"` + association + `","author":{"login":"reviewer","__typename":"User"},"commit":{"oid":"` + commit + "\"}}"
}

func landTGiven(reviews []string) (string, error) {
	v, err := landTChanged(landTReviews, "["+strings.Join(reviews, ",")+"]")
	if err != nil {
		return "", err
	}
	v2, err := landTJudge(v, []LandReviewer{}, false)
	if err != nil {
		return "", err
	}
	return landTName(v2), nil
}

func landTMethod(squash, merge bool) (string, error) {
	v, err := landAnswer("{\"squashMergeAllowed\":" + strconv.FormatBool(squash) + ",\"mergeCommitAllowed\":" + strconv.FormatBool(merge) + "}")
	if err != nil {
		return "", err
	}
	return rt.Or(landMergeMethod(v), "none"), nil
}

func Test_LandGithubTests_ACheckWithoutAMachineWaitsForTheRestOfItsRun(t *testing.T) {
	if landAgain("1 in_progress") != LandAgainLater {
		t.Fatal("assert failed: landAgain(\"1 in_progress\") != LandAgainLater")
	}
	if landAgain("1 completed") != LandAgainNow {
		t.Fatal("assert failed: landAgain(\"1 completed\") != LandAgainNow")
	}
	if landAgain("4 completed") != LandAgainNever {
		t.Fatal("assert failed: landAgain(\"4 completed\") != LandAgainNever")
	}
	if landAgain("") != LandAgainNever {
		t.Fatal("assert failed: landAgain(\"\") != LandAgainNever")
	}
}

func Test_LandGithubTests_OnlyACheckedReviewedAndMergeableCommitIsReady(t *testing.T) {
	v, err := landTSeen(landTPull())
	if err != nil {
		t.Fatal(err)
	}
	if v != "ready" {
		t.Fatal("assert failed: v != \"ready\"")
	}
	waits := []rt.Tuple2[string, string]{rt.Tuple2[string, string]{A: `"headRefOid":"` + landTHead + "\"", B: `"headRefOid":"b"`}, rt.Tuple2[string, string]{A: "\"isDraft\":false", B: "\"isDraft\":true"}, rt.Tuple2[string, string]{A: "\"MERGEABLE\"", B: "\"UNKNOWN\""}, rt.Tuple2[string, string]{A: `"labels":{"nodes":[]}`, B: `"labels":{"nodes":[{"name":"Hold"}]}`}, rt.Tuple2[string, string]{A: landTRollup, B: "null"}, rt.Tuple2[string, string]{A: "\"COMPLETED\"", B: "\"IN_PROGRESS\""}, rt.Tuple2[string, string]{A: `"state":"SUCCESS"`, B: `"state":"PENDING"`}, rt.Tuple2[string, string]{A: `"contexts":{"pageInfo":{"hasNextPage":false}`, B: `"contexts":{"pageInfo":{"hasNextPage":true}`}, rt.Tuple2[string, string]{A: `"reviewThreads":{"pageInfo":{"hasNextPage":false}`, B: `"reviewThreads":{"pageInfo":{"hasNextPage":true}`}}
	for _, pair := range waits {
		part, other := pair.A, pair.B
		v2, err := landTChanged(part, other)
		if err != nil {
			t.Fatal(err)
		}
		found, err := landTSeen(v2)
		if err != nil {
			t.Fatal(err)
		}
		if other+" "+found != other+" pending" {
			t.Fatal("assert failed: other + \" \" + found != other + \" pending\"")
		}
	}
	v2, err := landTChanged("\"MERGEABLE\"", "\"CONFLICTING\"")
	if err != nil {
		t.Fatal(err)
	}
	v3, err := landTSeen(v2)
	if err != nil {
		t.Fatal(err)
	}
	if v3 != "conflicts" {
		t.Fatal("assert failed: v3 != \"conflicts\"")
	}
	v4, err := landTChanged(`"baseRefName":"main"`, `"baseRefName":"release"`)
	if err != nil {
		t.Fatal(err)
	}
	v5, err := landTSeen(v4)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(v5, "rejected ") {
		t.Fatal("assert failed: !strings.HasPrefix(v5, \"rejected \")")
	}
	v6, err := landTChanged(`"oid":"`+landTHead+"\"", `"oid":"older"`)
	if err != nil {
		t.Fatal(err)
	}
	v7, err := landTSeen(v6)
	if err != nil {
		t.Fatal(err)
	}
	if v7 != "unreviewed 0" {
		t.Fatal("assert failed: v7 != \"unreviewed 0\"")
	}
	v8, err := landTChanged(`"conclusion":"SUCCESS"`, `"conclusion":"CANCELLED"`)
	if err != nil {
		t.Fatal(err)
	}
	v9, err := landTSeen(v8)
	if err != nil {
		t.Fatal(err)
	}
	if v9 != "failed 1 2 the check test failed: u" {
		t.Fatal("assert failed: v9 != \"failed 1 2 the check test failed: u\"")
	}
}

func Test_LandGithubTests_AReviewThatHasOnlyStartedIsNoReview(t *testing.T) {
	v, err := landTComment(landTState(landTHead, "in_progress"))
	if err != nil {
		t.Fatal(err)
	}
	if v != "unreviewed 0" {
		t.Fatal("assert failed: v != \"unreviewed 0\"")
	}
	v2, err := landTComment(landTState("older", "completed"))
	if err != nil {
		t.Fatal(err)
	}
	if v2 != "unreviewed 0" {
		t.Fatal("assert failed: v2 != \"unreviewed 0\"")
	}
	v3, err := landTComment("<!-- codex-review-state:v1 unreadable\n" + landTHead)
	if err != nil {
		t.Fatal(err)
	}
	if v3 != "unreviewed 0" {
		t.Fatal("assert failed: v3 != \"unreviewed 0\"")
	}
	v4, err := landTComment(landTState(landTHead, "completed"))
	if err != nil {
		t.Fatal(err)
	}
	if v4 != "ready" {
		t.Fatal("assert failed: v4 != \"ready\"")
	}
	v5, err := landTComment("No problems in " + landTHead + ".")
	if err != nil {
		t.Fatal(err)
	}
	if v5 != "ready" {
		t.Fatal("assert failed: v5 != \"ready\"")
	}
}

func Test_LandGithubTests_WhatComesUpDuringTheChecksStopsTheMerge(t *testing.T) {
	v, err := landTLate(landTPull())
	if err != nil {
		t.Fatal(err)
	}
	if v != "" {
		t.Fatal("assert failed: v != \"\"")
	}
	v2, err := landTChanged("\"MERGEABLE\"", "\"UNKNOWN\"")
	if err != nil {
		t.Fatal(err)
	}
	v3, err := landTLate(v2)
	if err != nil {
		t.Fatal(err)
	}
	if v3 != "" {
		t.Fatal("assert failed: v3 != \"\"")
	}
	v4, err := landTChanged("\"MERGEABLE\"", "\"CONFLICTING\"")
	if err != nil {
		t.Fatal(err)
	}
	v5, err := landTLate(v4)
	if err != nil {
		t.Fatal(err)
	}
	if v5 == "" {
		t.Fatal("assert failed: v5 == \"\"")
	}
	v6, err := landTThread(false, "NONE", "Bot", "reviewer")
	if err != nil {
		t.Fatal(err)
	}
	v7, err := landTLate(v6)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(v7, "a.rs:3 broken") {
		t.Fatal("assert failed: !strings.Contains(v7, \"a.rs:3 broken\")")
	}
	v8, err := landTChanged(`"labels":{"nodes":[]}`, `"labels":{"nodes":[{"name":"Hold"}]}`)
	if err != nil {
		t.Fatal(err)
	}
	v9, err := landTLate(v8)
	if err != nil {
		t.Fatal(err)
	}
	if v9 == "" {
		t.Fatal("assert failed: v9 == \"\"")
	}
	v10, err := landTChanged(landTReviews, "[]")
	if err != nil {
		t.Fatal(err)
	}
	v11, err := landTLate(v10)
	if err != nil {
		t.Fatal(err)
	}
	if v11 == "" {
		t.Fatal("assert failed: v11 == \"\"")
	}
	v12, err := landTChanged(`"baseRefName":"main"`, `"baseRefName":"side"`)
	if err != nil {
		t.Fatal(err)
	}
	v13, err := landTLate(v12)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(v13, "side instead of main") {
		t.Fatal("assert failed: !strings.Contains(v13, \"side instead of main\")")
	}
	v14, err := landTChanged(`"conclusion":"SUCCESS"`, `"conclusion":"FAILURE"`)
	if err != nil {
		t.Fatal(err)
	}
	v15, err := landTLate(v14)
	if err != nil {
		t.Fatal(err)
	}
	if v15 == "" {
		t.Fatal("assert failed: v15 == \"\"")
	}
}

func Test_LandGithubTests_AReviewerWhoAsksForChangesBlocksUntilTheyApprove(t *testing.T) {
	asks := landTReview("CHANGES_REQUESTED", landTHead, "OWNER")
	v, err := landTGiven([]string{asks})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(v, "reviewer asks for changes: rename it") {
		t.Fatal("assert failed: !strings.Contains(v, \"reviewer asks for changes: rename it\")")
	}
	v2, err := landTGiven([]string{asks, landTReview("APPROVED", landTHead, "OWNER")})
	if err != nil {
		t.Fatal(err)
	}
	if v2 != "ready" {
		t.Fatal("assert failed: v2 != \"ready\"")
	}
	v3, err := landTGiven([]string{landTReview("CHANGES_REQUESTED", "older", "OWNER")})
	if err != nil {
		t.Fatal(err)
	}
	if v3 != "ready" {
		t.Fatal("assert failed: v3 != \"ready\"")
	}
	v4, err := landTGiven([]string{landTReview("CHANGES_REQUESTED", landTHead, "NONE")})
	if err != nil {
		t.Fatal(err)
	}
	if v4 != "ready" {
		t.Fatal("assert failed: v4 != \"ready\"")
	}
}

func Test_LandGithubTests_AMergeUsesAMethodTheRepositoryAllowsAndCanUndo(t *testing.T) {
	v, err := landTMethod(true, true)
	if err != nil {
		t.Fatal(err)
	}
	if v != "--squash" {
		t.Fatal("assert failed: v != \"--squash\"")
	}
	v2, err := landTMethod(false, true)
	if err != nil {
		t.Fatal(err)
	}
	if v2 != "--merge" {
		t.Fatal("assert failed: v2 != \"--merge\"")
	}
	v3, err := landTMethod(false, false)
	if err != nil {
		t.Fatal(err)
	}
	if v3 != "none" {
		t.Fatal("assert failed: v3 != \"none\"")
	}
}

func Test_LandGithubTests_OpenCommentsOfTheProjectSendAJobBackAndThoseOfStrangersDoNot(t *testing.T) {
	people := []rt.Tuple3[string, string, string]{rt.Tuple3[string, string, string]{A: "OWNER", B: "User", C: "me"}, rt.Tuple3[string, string, string]{A: "NONE", B: "Bot", C: "robot"}, rt.Tuple3[string, string, string]{A: "NONE", B: "User", C: "reviewer"}}
	for _, person := range people {
		association, kind, login := person.A, person.B, person.C
		v, err := landTThread(false, association, kind, login)
		if err != nil {
			t.Fatal(err)
		}
		why, err := landTSeen(v)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(why, "rejected ") {
			t.Fatal("assert failed: !strings.HasPrefix(why, \"rejected \")")
		}
		parts := []string{"a.rs:3 broken", "https://example.com/pull/7", "Thread T1", "resolveReviewThread(input:{threadId:$id})"}
		for _, part := range parts {
			if !strings.Contains(why, part) {
				t.Fatal("assert failed: !strings.Contains(why, part)")
			}
		}
	}
	v, err := landTThread(true, "OWNER", "User", "me")
	if err != nil {
		t.Fatal(err)
	}
	v2, err := landTSeen(v)
	if err != nil {
		t.Fatal(err)
	}
	if v2 != "ready" {
		t.Fatal("assert failed: v2 != \"ready\"")
	}
	v3, err := landTThread(false, "NONE", "User", "stranger")
	if err != nil {
		t.Fatal(err)
	}
	v4, err := landTSeen(v3)
	if err != nil {
		t.Fatal(err)
	}
	if v4 != "ready" {
		t.Fatal("assert failed: v4 != \"ready\"")
	}
}
