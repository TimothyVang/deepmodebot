package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_QuotaRules_ExplicitRoutesHonorCompoundTriggersPrecedenceAndExclusions(t *testing.T) {
	rules := quotaRules()
	cases := []rt.Tuple3[string, string, string]{rt.Tuple3[string, string, string]{A: "PR #19, land it", B: "pr-conversation", C: "execute"}, rt.Tuple3[string, string, string]{A: "PR #19", B: "pr-review", C: "audit"}, rt.Tuple3[string, string, string]{A: "Find gaps", B: "self-grill", C: "audit"}, rt.Tuple3[string, string, string]{A: "GRILL MY CODE", B: "self-grill", C: "audit"}, rt.Tuple3[string, string, string]{A: "inner-loop", B: "inner-loop", C: "execute"}, rt.Tuple3[string, string, string]{A: "AUDIT the inner loop", B: "inner-loop", C: "audit"}, rt.Tuple3[string, string, string]{A: "memory leak trace", B: "runtime-forensics", C: "audit"}, rt.Tuple3[string, string, string]{A: "teach me over the next week", B: "course", C: "question"}, rt.Tuple3[string, string, string]{A: "pick a stack", B: "deep-stack", C: "question"}, rt.Tuple3[string, string, string]{A: "build a tool and pick a stack", B: "", C: ""}}
	for _, row := range cases {
		text, mode, intent := row.A, row.B, row.C
		route := quotaExplicit(rules, text, false)
		if !(route.Mode == mode && route.Intent == intent) {
			t.Fatal("assert failed: !(route.Mode == mode && route.Intent == intent)")
		}
	}
	if quotaExplicit(rules, "find gaps in research gaps", false).Mode == "self-grill" {
		t.Fatal("assert failed: quotaExplicit(rules, \"find gaps in research gaps\", false).Mode == \"self-grill\"")
	}
	if quotaExplicit(rules, "self-grill research gaps", false).Mode != "self-grill" {
		t.Fatal("assert failed: quotaExplicit(rules, \"self-grill research gaps\", false).Mode != \"self-grill\"")
	}
}

func Test_QuotaRules_CollectEverythingPromptsRouteToScrapeAndBareNudgesResumeTheGoal(t *testing.T) {
	rules := quotaRules()
	for _, text := range []string{"find all 2026 devpost and chinese hackathon winners and get every one of their open source github repos", "clone every repo from the AdventureX hackathon", "we are missing chinese hackthons thaya e better too", "thats pretty good can you put all their githubs in one private repo? i dont need the refrence i need to clone", "go get it t enumerate each devpost  and find the winners", "is it all 2026 use omp relay and check every devpost and winners", "https://devpost.com/?x=1  scrape devpost the usally  share winning githubs"} {
		route := quotaExplicit(rules, text, false)
		if !(route.Mode == "scrape" && route.Intent == "execute") {
			t.Fatal("assert failed: !(route.Mode == \"scrape\" && route.Intent == \"execute\")")
		}
	}
	for _, text2 := range []string{"find all bugs in every repo", "fix the scrape command so it handles all repos", "build a page that can list all hackathon winners", "find every place repositories are opened", "list all callers of the products endpoint", "we are missing error handling in the repo loader", "we are missing tests for the login page", "put all docs in the repo", "fix the page, you missed the winners"} {
		if quotaExplicit(rules, text2, false).Mode == "scrape" {
			t.Fatal("assert failed: quotaExplicit(rules, text2, false).Mode == \"scrape\"")
		}
	}
	for _, text3 := range []string{"i think you can do more", "do all", "keep going", "you give up too soon"} {
		if quotaExplicit(rules, text3, false).Mode != "run-a-goal" {
			t.Fatal("assert failed: quotaExplicit(rules, text3, false).Mode != \"run-a-goal\"")
		}
	}
	for _, text4 := range []string{"do all the login forms validate email?", "what can you do more cheaply here?"} {
		if quotaExplicit(rules, text4, false).Mode == "run-a-goal" {
			t.Fatal("assert failed: quotaExplicit(rules, text4, false).Mode == \"run-a-goal\"")
		}
	}
}
