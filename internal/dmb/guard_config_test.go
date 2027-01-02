package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_GuardConfig_GuardValidatesTOMLStructureAndYAMLCollections(t *testing.T) {
	if !rt.Equal(guardTomlError("[bad\n"), new("unclosed table header at line 1")) {
		t.Fatal("assert failed: !rt.Equal(guardTomlError(\"[bad\\n\"), new(\"unclosed table header at line 1\"))")
	}
	if !rt.Equal(guardTomlError("a = '''hello\nunclosed"), new("unterminated multiline string or bracket")) {
		t.Fatal("assert failed: !rt.Equal(guardTomlError(\"a = '''hello\\nunclosed\"), new(\"unterminated multiline string or bracket\"))")
	}
	if guardTomlError(`a = [
  "#[]", 1,
]
`) != nil {
		t.Fatal("assert failed: guardTomlError(`a = [\n  \"#[]\", 1,\n]\n`) != nil")
	}
	if guardYamlFlow("name: [one, two") == nil {
		t.Fatal("assert failed: guardYamlFlow(\"name: [one, two\") == nil")
	}
	if guardYamlFlow("name: [one, two]\nexample: |\n  [literal\n") != nil {
		t.Fatal("assert failed: guardYamlFlow(\"name: [one, two]\\nexample: |\\n  [literal\\n\") != nil")
	}
}

func Test_GuardConfig_GuardChecksPendingManifestsAndConfigExamples(t *testing.T) {
	manifest := `{"slices":[],"inventory":[{"status":"pending","id":"S1"},{"status":"pending"}]}`
	v, err := jsonx.Parse(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(guardPending(v), ",") != "S1,?" {
		t.Fatal("assert failed: strings.Join(guardPending(v), \",\") != \"S1,?\"")
	}
	sample := "token = 'CHANGEME'"
	if len(guardConfigData("a.toml", "toml", sample, []GuardRule{})) != 1 {
		t.Fatal("assert failed: len(guardConfigData(\"a.toml\", \"toml\", sample, []GuardRule{})) != 1")
	}
	if len(guardConfigData("a.example.toml", "toml", sample, []GuardRule{})) != 0 {
		t.Fatal("assert failed: len(guardConfigData(\"a.example.toml\", \"toml\", sample, []GuardRule{})) != 0")
	}
}

func Test_GuardConfig_GuardTracksTickScopesAndGameDiagnostics(t *testing.T) {
	gd := `func _process(dt):
    load('res://actor')
func init():
    load('res://actor')
func _physics_process(dt): pass`
	issues := guardGameSource("actor.gd", "gd", gd, []GuardRule{})
	if !(len(issues) == 2 && issues[0].Line == 2 && issues[1].Line == 5) {
		t.Fatal("assert failed: !(len(issues) == 2 && issues[0].Line == 2 && issues[1].Line == 5)")
	}
	cs := `void Update() {
 FindObjectOfType<X>();
}
FindObjectOfType<X>();
void Update() {}`
	if len(guardGameSource("actor.cs", "cs", cs, []GuardRule{})) != 2 {
		t.Fatal("assert failed: len(guardGameSource(\"actor.cs\", \"cs\", cs, []GuardRule{})) != 2")
	}
	if len(guardGameSource("a.cpp", "cpp", "#pragma warning(disable:1234)\nconst_cast<X>(ptr)", []GuardRule{})) != 2 {
		t.Fatal("assert failed: len(guardGameSource(\"a.cpp\", \"cpp\", \"#pragma warning(disable:1234)\\nconst_cast<X>(ptr)\", []GuardRule{})) != 2")
	}
}

func Test_GuardConfig_GuardChecksGodotProjectResourcesAndEncodedPaths(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/root/game/levels"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/root/game/project.godot", ""); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/root/game/a b.png", ""); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/root/out.png", ""); err != nil {
		t.Fatal(err)
	}
	scene := `[ext_resource path="res://a%20b.png"]
[ext_resource path="res://%2e%2e/out.png"]
[ext_resource path="res://missing.png"]`
	issues := guardResources(h, "/root", "game/levels/one.tscn", scene, []GuardRule{})
	if !(len(issues) == 2 && issues[0].Line == 2 && issues[1].Line == 3) {
		t.Fatal("assert failed: !(len(issues) == 2 && issues[0].Line == 2 && issues[1].Line == 3)")
	}
}
