package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_Menu_MenuPriorMirrorsTournamentSizeAndReviewRules(t *testing.T) {
	rules := quotaRules()
	bug := menuPrior(rules, "fix typo", false, []string{}, []string{})
	if !(bug.Mode == "bug-fix" && bug.Size == "S" && bug.SelfGrill == "none") {
		t.Fatal("assert failed: !(bug.Mode == \"bug-fix\" && bug.Size == \"S\" && bug.SelfGrill == \"none\")")
	}
	login := menuPrior(rules, "Add a login button", false, []string{}, []string{})
	if !(login.Mode == "feature" && login.Size == "M" && login.SelfGrill == "checks") {
		t.Fatal("assert failed: !(login.Mode == \"feature\" && login.Size == \"M\" && login.SelfGrill == \"checks\")")
	}
	feature := menuPrior(rules, "Add an authentication button", false, []string{}, []string{})
	if !(feature.Mode == "feature" && feature.Size == "M" && feature.SelfGrill == "both") {
		t.Fatal("assert failed: !(feature.Mode == \"feature\" && feature.Size == \"M\" && feature.SelfGrill == \"both\")")
	}
}

func Test_Menu_MenuKeepsPriorAndExplicitHintsAheadOfScoredMatchesAndBreaksTiesByName(t *testing.T) {
	catalog := MenuCatalog{Playbooks: rt.Map[string, MenuEntry]{}, Modes: rt.Map[string, MenuEntry]{}, Skills: rt.Map[string, MenuEntry]{}}
	for _, mode := range []string{"zeta", "gamma", "alpha", "beta", "feature", "investigation", "delta", "omega"} {
		var v string
		if mode == "omega" {
			v = "rust compiler"
		} else {
			v = "compiler"
		}
		item := MenuEntry{Kind: "playbook", File: mode + ".md", Summary: v}
		catalog.Playbooks.Insert(mode, item)
		catalog.Modes.Insert(mode, item)
	}
	core := menuCore(catalog)
	if !(len(core) == 2 && core[0].Mode == "feature") {
		t.Fatal("assert failed: !(len(core) == 2 && core[0].Mode == \"feature\")")
	}
	selected := menuMatches(catalog, core, "compiler rust compiler", "feature", []string{"feature", "zeta"}, []string{})
	if !(len(selected) == 6 && selected[0].Mode == "feature" && selected[1].Mode == "zeta") {
		t.Fatal("assert failed: !(len(selected) == 6 && selected[0].Mode == \"feature\" && selected[1].Mode == \"zeta\")")
	}
	if !(selected[2].Mode == "omega" && selected[3].Mode == "alpha" && selected[4].Mode == "beta" && selected[5].Mode == "delta") {
		t.Fatal("assert failed: !(selected[2].Mode == \"omega\" && selected[3].Mode == \"alpha\" && selected[4].Mode == \"beta\" && selected[5].Mode == \"delta\")")
	}
}
