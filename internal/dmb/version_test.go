package dmb

import (
	"testing"
)

func Test_Version_ReleaseParserAcceptsThreeDecimalComponentsWithoutPrereleaseSuffixes(t *testing.T) {
	found := parseRelease(new(" 0.9.0\n"))
	if found == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	if !((*found)[0] == 0 && (*found)[1] == 9 && (*found)[2] == 0) {
		t.Fatal("assert failed: !((*found)[0] == 0 && (*found)[1] == 9 && (*found)[2] == 0)")
	}
	if parseRelease(nil) != nil {
		t.Fatal("assert failed: parseRelease(nil) != nil")
	}
	for _, v := range []string{"0.0.0-stage", "1.2", "1.2.3.4", "v1.2.3", "1. 2.3", "1..3", "18446744073709551616.0.0"} {
		if parseRelease(new(v)) != nil {
			t.Fatal("assert failed: parseRelease(new(v)) != nil")
		}
	}
}

func Test_Version_UpgradeComparesNumbersAndRejectsPlaceholdersAndDowngrades(t *testing.T) {
	manifest := `{"version":"0.10.0","bin":{"deepmodebot":"bin/deepmodebot.mjs"}}`
	decision := upgradeDecision("0.9.0", manifest, "deepmodebot")
	if !(decision.Install && decision.Reason == "0.9.0 -> 0.10.0") {
		t.Fatal("assert failed: !(decision.Install && decision.Reason == \"0.9.0 -> 0.10.0\")")
	}
	if !upgradeDecision("local", manifest, "deepmodebot").Install {
		t.Fatal("assert failed: !upgradeDecision(\"local\", manifest, \"deepmodebot\").Install")
	}
	if upgradeDecision("0.10.0", manifest, "deepmodebot").Install {
		t.Fatal("assert failed: upgradeDecision(\"0.10.0\", manifest, \"deepmodebot\").Install")
	}
	older := upgradeDecision("0.10.1", manifest, "deepmodebot")
	if !(!older.Install && older.Reason == "already 0.10.1") {
		t.Fatal("assert failed: !(!older.Install && older.Reason == \"already 0.10.1\")")
	}
	placeholder := upgradeDecision("0.9.0", `{"version":"0.0.0-stage"}`, "deepmodebot")
	if !(!placeholder.Install && placeholder.Reason == "latest is 0.0.0-stage, not a release") {
		t.Fatal("assert failed: !(!placeholder.Install && placeholder.Reason == \"latest is 0.0.0-stage, not a release\")")
	}
	if upgradeDecision("0.9.0", "{}", "deepmodebot").Install {
		t.Fatal("assert failed: upgradeDecision(\"0.9.0\", \"{}\", \"deepmodebot\").Install")
	}
}

func Test_Version_UpgradeRequiresAMatchingNonemptyCommandInEitherNpmBinFormat(t *testing.T) {
	single := `{"version":"1.0.0","name":"deepmodebot","bin":"bin/dmb.mjs"}`
	if !upgradeDecision("0.0.0", single, "deepmodebot").Install {
		t.Fatal("assert failed: !upgradeDecision(\"0.0.0\", single, \"deepmodebot\").Install")
	}
	if upgradeDecision("0.0.0", single, "other").Install {
		t.Fatal("assert failed: upgradeDecision(\"0.0.0\", single, \"other\").Install")
	}
	noName := `{"version":"1.0.0","bin":"bin/dmb.mjs"}`
	if !upgradeDecision("0.0.0", noName, "deepmodebot").Install {
		t.Fatal("assert failed: !upgradeDecision(\"0.0.0\", noName, \"deepmodebot\").Install")
	}
	for _, value := range []string{"{}", "null", "false", "\"\"", `{"other":"bin"}`, `{"deepmodebot":""}`} {
		manifest := `{"version":"1.0.0","bin":` + value + "}"
		decision := upgradeDecision("0.0.0", manifest, "deepmodebot")
		if !(!decision.Install && decision.Reason == "1.0.0 has no deepmodebot command") {
			t.Fatal("assert failed: !(!decision.Install && decision.Reason == \"1.0.0 has no deepmodebot command\")")
		}
	}
}
