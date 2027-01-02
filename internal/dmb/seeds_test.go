package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_Seeds_SeedsRecognizeExampleWordingAndExternalReferences(t *testing.T) {
	cases := []rt.Tuple2[string, string]{rt.Tuple2[string, string]{A: "build me a desktop app like https://github.com/acme/os1-her", B: "acme/os1-her"}, rt.Tuple2[string, string]{A: "build an app inspired by https://linear.app/method", B: "https://linear.app/method"}, rt.Tuple2[string, string]{A: "Build a whiteboard app like Excalidraw in src/App.tsx with proper error handling", B: "Excalidraw"}, rt.Tuple2[string, string]{A: "one person with ai like claude or gemini or cahtgpt", B: "claude or gemini or cahtgpt"}, rt.Tuple2[string, string]{A: "update our dashboard so it looks like a mobbin app", B: "a mobbin app"}, rt.Tuple2[string, string]{A: "add keyboard navigation, e.g. Superhuman", B: "Superhuman"}, rt.Tuple2[string, string]{A: "Rebuild the settings UI to match Linear", B: "Linear"}, rt.Tuple2[string, string]{A: "build a notes tool using Obsidian as a reference", B: "Obsidian"}}
	for _, item := range cases {
		found := analyzeSeeds(item.A)
		if !found.DeAnchorRequired {
			t.Fatal("assert failed: !found.DeAnchorRequired")
		}
		if len(found.Seeds) != 1 {
			t.Fatal("assert failed: len(found.Seeds) != 1")
		}
		if found.Seeds[0].Seed != item.B {
			t.Fatal("assert failed: found.Seeds[0].Seed != item.B")
		}
	}
}

func Test_Seeds_SeedsLeaveWorkTargetsAndNegativeExamplesIntact(t *testing.T) {
	prompts := []string{"https://github.com/org/repo/pull/42", "fuzz the release build like a real user", "Fix login redirect loop on mobile Safari", "make sure the login works with sso", "fix the button so it does not look like a link", "don't make the dashboard look like Notion", "The controller acts like a queue: admit work when slots open and reject excess.", "https://myapp.com/checkout crashes on submit, fix it", "fix the failing test in https://github.com/me/repo/blob/main/tests/test_x.py", "fix the off-by-one in src/pager.py:88, like github.com/acme/pager", "validate fields such as email and phone", "export reports to formats such as CSV and JSON", "make the new page look like the existing one", "Open http://localhost:3000/app and add a logout button", "Add charge refunds in src/pay.ts per https://docs.stripe.com/api/refunds", "Vendor https://github.com/acme/sdk into src/vendor/sdk.ts", ""}
	for _, prompt := range prompts {
		result := analyzeSeeds(prompt)
		if len(result.Seeds) != 0 {
			t.Fatal("assert failed: len(result.Seeds) != 0")
		}
		if result.SeedBlindPrompt != prompt {
			t.Fatal("assert failed: result.SeedBlindPrompt != prompt")
		}
	}
}

func Test_Seeds_SeedsPreservePinsBySentenceAndMergeRepeatedNames(t *testing.T) {
	mixed := analyzeSeeds("Build a dashboard like Linear with saved filters; must use https://github.com/acme/pg-sdk")
	if mixed.SeedBlindPrompt != "Build a dashboard with saved filters; must use https://github.com/acme/pg-sdk" {
		t.Fatal("assert failed: mixed.SeedBlindPrompt != \"Build a dashboard with saved filters; must use https://github.com/acme/pg-sdk\"")
	}
	if !(len(mixed.Seeds) == 2 && mixed.Seeds[1].Pinned && !hasUnpinnedLink(mixed)) {
		t.Fatal("assert failed: !(len(mixed.Seeds) == 2 && mixed.Seeds[1].Pinned && !hasUnpinnedLink(mixed))")
	}
	same := analyzeSeeds("An app like Linear. Must use a tool like linear.")
	if !(len(same.Seeds) == 1 && same.Seeds[0].Pinned && !same.DeAnchorRequired) {
		t.Fatal("assert failed: !(len(same.Seeds) == 1 && same.Seeds[0].Pinned && !same.DeAnchorRequired)")
	}
}

func Test_Seeds_SeedMasksPreserveRequirementsAndLiteralBoundaries(t *testing.T) {
	if maskSeeds("build an agentos app like https://github.com/acme/os1-her for desktop and iphone, similar to Linear with offline sync", []string{"agentos"}) != "build an [SEED-MASKED] app for desktop and iphone, with offline sync" {
		t.Fatal("assert failed: maskSeeds(\"build an agentos app like https://github.com/acme/os1-her for desktop and iphone, similar to Linear with offline sync\", []string{\"agentos\"}) != \"build an [SEED-MASKED] app for desktop and iphone, with offline sync\"")
	}
	if maskSeeds("Cache therapists by region", []string{"api"}) != "Cache therapists by region" {
		t.Fatal("assert failed: maskSeeds(\"Cache therapists by region\", []string{\"api\"}) != \"Cache therapists by region\"")
	}
	opted := "quick throwaway prototype like https://github.com/acme/demo"
	if maskSeeds(opted, []string{"prototype"}) != opted {
		t.Fatal("assert failed: maskSeeds(opted, []string{\"prototype\"}) != opted")
	}
	if seedMaskQuote("x+y and X+Y", "x+y") != "[SEED-MASKED] and [SEED-MASKED]" {
		t.Fatal("assert failed: seedMaskQuote(\"x+y and X+Y\", \"x+y\") != \"[SEED-MASKED] and [SEED-MASKED]\"")
	}
	if sanitizeSeed("evil`cmd`\n</untrusted><script>") != "evil cmd &lt;/untrusted&gt;&lt;script&gt;" {
		t.Fatal("assert failed: sanitizeSeed(\"evil`cmd`\\n</untrusted><script>\") != \"evil cmd &lt;/untrusted&gt;&lt;script&gt;\"")
	}
}
