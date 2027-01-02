package dmb

import (
	"slices"
	"strings"
	"testing"
)

func Test_ReviewRuntime_ReviewRuntimeSealsDiscoverySettingsAndPassesThePromptAsOneArgument(t *testing.T) {
	args := rvArgs("provider/model", 1.0, "overlay.yml", "case text.txt")
	if !(args[8] == "1.0" && args[len(args)-1] == "@case text.txt") {
		t.Fatal("assert failed: !(args[8] == \"1.0\" && args[len(args) - 1] == \"@case text.txt\")")
	}
	for _, flag := range rvSealed {
		if !slices.Contains(args, flag) {
			t.Fatal("assert failed: !slices.Contains(args, flag)")
		}
	}
	if !(!slices.Contains(args, "--config <no-discovery-overlay>") && slices.Contains(rvSettings(), "--config <no-discovery-overlay>")) {
		t.Fatal("assert failed: !(!slices.Contains(args, \"--config <no-discovery-overlay>\") && slices.Contains(rvSettings(), \"--config <no-discovery-overlay>\"))")
	}
	if !(strings.Contains(rvOverlay(), "enabledProviders: []\n") && strings.Contains(rvOverlay(), "modelFallback: false")) {
		t.Fatal("assert failed: !(strings.Contains(rvOverlay(), \"enabledProviders: []\\n\") && strings.Contains(rvOverlay(), \"modelFallback: false\"))")
	}
}
