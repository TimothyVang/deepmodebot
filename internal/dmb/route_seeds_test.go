package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
)

func Test_RouteSeeds_RouteSeedsValidateReportedQuotesAndMaskMechanisms(t *testing.T) {
	decision, err := jsonx.Parse(`{"candidate_seeds":[{"kind":" Mechanism ","seed":"pipeline","quote":"Queue EVENTS"},{"kind":"example","seed":"made up","quote":"elsewhere"},{"kind":"bad"},{"kind":"url","seed":" "}],"underlying_job":"  Handle bursts   "}`)
	if err != nil {
		t.Fatal(err)
	}
	var violations []string
	prompt := "Build a service to queue  events reliably"
	result := routeSeeds(decision, prompt, "feature", &violations)
	if !(result.Compare && len(result.Seeds) == 1 && result.Seeds[0].Kind == "mechanism") {
		t.Fatal("assert failed: !(result.Compare && len(result.Seeds) == 1 && result.Seeds[0].Kind == \"mechanism\")")
	}
	if !(len(violations) == 3 && strings.Contains(violations[0], "candidate_seeds[1] quote \"elsewhere\"")) {
		t.Fatal("assert failed: !(len(violations) == 3 && strings.Contains(violations[0], \"candidate_seeds[1] quote \\\"elsewhere\\\"\"))")
	}
	ledger := routeLedger(result, decision, "intent", prompt)
	if boardDisplay(ledger, "underlying_job", "") != "Handle bursts" {
		t.Fatal("assert failed: boardDisplay(ledger, \"underlying_job\", \"\") != \"Handle bursts\"")
	}
	if boardDisplay(ledger, "seed_blind_prompt", "") != "Build a service to [SEED-MASKED] reliably" {
		t.Fatal("assert failed: boardDisplay(ledger, \"seed_blind_prompt\", \"\") != \"Build a service to [SEED-MASKED] reliably\"")
	}
	if cqAckNumber(ledger, "min_alternatives") != 2 {
		t.Fatal("assert failed: cqAckNumber(ledger, \"min_alternatives\") != 2")
	}
	if routeSeedSize(result, "S", false) != nil {
		t.Fatal("assert failed: routeSeedSize(result, \"S\", false) != nil")
	}
	companions := routeCompanions(result, "feature", "M", false, []string{"prior-art"})
	if !(len(companions) == 1 && companions[0] == "architect") {
		t.Fatal("assert failed: !(len(companions) == 1 && companions[0] == \"architect\")")
	}
}

func Test_RouteSeeds_RouteSeedsMergeReportedAndDetectedNamesWithoutLosingAPin(t *testing.T) {
	decision, err := jsonx.Parse(`{"candidate_seeds":[{"kind":"example","seed":"linear","quote":"Linear","pinned":true}]}`)
	if err != nil {
		t.Fatal(err)
	}
	var violations []string
	prompt := "Build a dashboard like Linear"
	seeds := routeSeeds(decision, prompt, "feature", &violations)
	if !(len(violations) == 0 && len(seeds.Seeds) == 1 && seeds.Seeds[0].Pinned) {
		t.Fatal("assert failed: !(len(violations) == 0 && len(seeds.Seeds) == 1 && seeds.Seeds[0].Pinned)")
	}
	if !(!seeds.Compare && len(routeCompanions(seeds, "feature", "M", false, []string{})) == 0) {
		t.Fatal("assert failed: !(!seeds.Compare && len(routeCompanions(seeds, \"feature\", \"M\", false, []string{})) == 0)")
	}
	ledger := routeLedger(seeds, decision, "intent", prompt)
	if boardDisplay(ledger, "underlying_job", "") != "intent" {
		t.Fatal("assert failed: boardDisplay(ledger, \"underlying_job\", \"\") != \"intent\"")
	}
	if boardDisplay(ledger, "seed_blind_prompt", "") != prompt {
		t.Fatal("assert failed: boardDisplay(ledger, \"seed_blind_prompt\", \"\") != prompt")
	}
	if cqAckNumber(ledger, "min_alternatives") != 0 {
		t.Fatal("assert failed: cqAckNumber(ledger, \"min_alternatives\") != 0")
	}
}

func Test_RouteSeeds_RouteReferencesRespectReadOnlyWorkOptOutsAndExemptModes(t *testing.T) {
	var violations []string
	prompt := "Build an app like https://github.com/acme/example"
	seeds := routeSeeds(jsonx.Value{}, prompt, "feature", &violations)
	if !(routeSeedSize(seeds, "S", false) != nil && routeSeedSize(seeds, "S", true) == nil) {
		t.Fatal("assert failed: !(routeSeedSize(seeds, \"S\", false) != nil && routeSeedSize(seeds, \"S\", true) == nil)")
	}
	if len(routeCompanions(seeds, "feature", "L", false, []string{})) != 2 {
		t.Fatal("assert failed: len(routeCompanions(seeds, \"feature\", \"L\", false, []string{})) != 2")
	}
	if len(routeCompanions(seeds, "research", "M", true, []string{})) != 1 {
		t.Fatal("assert failed: len(routeCompanions(seeds, \"research\", \"M\", true, []string{})) != 1")
	}
	if len(routeCompanions(seeds, "investigation", "M", true, []string{})) != 0 {
		t.Fatal("assert failed: len(routeCompanions(seeds, \"investigation\", \"M\", true, []string{})) != 0")
	}
	if routeRaiseGrill(seeds, "checks", "M", false) != "both" {
		t.Fatal("assert failed: routeRaiseGrill(seeds, \"checks\", \"M\", false) != \"both\"")
	}
	if routeRaiseGrill(seeds, "none", "M", true) != "plan" {
		t.Fatal("assert failed: routeRaiseGrill(seeds, \"none\", \"M\", true) != \"plan\"")
	}
	if routeRaiseGrill(seeds, "checks", "M", true) != "checks" {
		t.Fatal("assert failed: routeRaiseGrill(seeds, \"checks\", \"M\", true) != \"checks\"")
	}
	if routeSeeds(jsonx.Value{}, prompt, "bug-fix", &violations).Compare {
		t.Fatal("assert failed: routeSeeds(jsonx.Value{}, prompt, \"bug-fix\", &violations).Compare")
	}
	if routeSeeds(jsonx.Value{}, prompt+" as a throwaway prototype", "feature", &violations).Compare {
		t.Fatal("assert failed: routeSeeds(jsonx.Value{}, prompt + \" as a throwaway prototype\", \"feature\", &violations).Compare")
	}
	invalid, err := jsonx.Parse("{\"candidate_seeds\":42}")
	if err != nil {
		t.Fatal(err)
	}
	routeSeeds(invalid, "", "feature", &violations)
	if !(len(violations) == 1 && violations[0] == "candidate_seeds must be a JSON list of seed objects") {
		t.Fatal("assert failed: !(len(violations) == 1 && violations[0] == \"candidate_seeds must be a JSON list of seed objects\")")
	}
}
