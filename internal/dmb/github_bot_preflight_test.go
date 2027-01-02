package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_GithubBotPreflight_BotPreflightRequiresExplicitExactModelIdentitiesAndASealedReviewer(t *testing.T) {
	role := GhbRole{Agent: "omp"}
	if rt.Try(ghbRoleModel(role)).Err == nil {
		t.Fatal("assert failed: rt.Try(ghbRoleModel(role)).Err == nil")
	}
	role.Model = new("example/model")
	v, err := ghbRoleModel(role)
	if err != nil {
		t.Fatal(err)
	}
	if err := ghbCheckModel(v); err != nil {
		t.Fatal(err)
	}
	role.Agent = "other"
	if rt.Try(ghbRoleModel(role)).Err == nil {
		t.Fatal("assert failed: rt.Try(ghbRoleModel(role)).Err == nil")
	}
	for _, invalid := range []string{"foo", "/foo", "foo/", "foo/bar baz"} {
		if rt.TryUnit(ghbCheckModel(invalid)).Err == nil {
			t.Fatal("assert failed: rt.TryUnit(ghbCheckModel(invalid)).Err == nil")
		}
	}
	if !ghbCatalogContains("example model description", "example/model") {
		t.Fatal("assert failed: !ghbCatalogContains(\"example model description\", \"example/model\")")
	}
	if !ghbCatalogContains("example/model  123", "example/model") {
		t.Fatal("assert failed: !ghbCatalogContains(\"example/model  123\", \"example/model\")")
	}
	if ghbCatalogContains("example/model-2", "example/model") {
		t.Fatal("assert failed: ghbCatalogContains(\"example/model-2\", \"example/model\")")
	}
	flags := strings.Join(rvSealed, ",") + " [--no-session] --no-title --mode --model=ID --config --system-prompt --max-cost --list-models"
	if err := ghbCheckHelp(flags); err != nil {
		t.Fatal(err)
	}
	if rt.TryUnit(ghbCheckHelp(rt.Replace(flags, "--no-tools", "--no-tools-extra"))).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(ghbCheckHelp(rt.Replace(flags, \"--no-tools\", \"--no-tools-extra\"))).Err == nil")
	}
}
