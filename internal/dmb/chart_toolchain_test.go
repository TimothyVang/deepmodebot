package dmb

import (
	"slices"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_ChartToolchain_StatechartToolchainHonorsExplicitJarAndOptionalJavaWithoutMise(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Env = sys.NewEnv()
	h.Process = sys.TestProcess()
	h.Env.Set("TLA2TOOLS", "/my tools/tla2tools.jar")
	defaults, err := chartToolchain(h, "/runner", "/specs")
	if err != nil {
		t.Fatal(err)
	}
	if !(defaults.Java == "java" && defaults.Jar == wsAbsolute(h, "/my tools/tla2tools.jar")) {
		t.Fatal("assert failed: !(defaults.Java == \"java\" && defaults.Jar == wsAbsolute(h, \"/my tools/tla2tools.jar\"))")
	}
	h.Env.Set("JAVA", "/my tools/bin/java")
	explicit, err := chartToolchain(h, "/runner", "/specs")
	if err != nil {
		t.Fatal(err)
	}
	if !(explicit.Java == "/my tools/bin/java" && explicit.Dir == "/runner" && explicit.Folder == "/specs") {
		t.Fatal("assert failed: !(explicit.Java == \"/my tools/bin/java\" && explicit.Dir == \"/runner\" && explicit.Folder == \"/specs\")")
	}
}

func Test_ChartToolchain_StatechartToolchainConfinesMiseConfigDiscoveryToItsWorkingDirectory(t *testing.T) {
	h := &Host{}
	h.Env = sys.NewEnv()
	h.Env.Set("MISE_CEILING_PATHS", "/other")
	h.Env.Set("CUSTOM", "kept")
	cmd := chartMiseCommand(h, "mise", "/run dir")
	found := cmd.Env
	if found == nil {
		found = new([]string{})
	}
	env := *found
	if !(cmd.Program == "mise" && cmd.Cwd == "/run dir") {
		t.Fatal("assert failed: !(cmd.Program == \"mise\" && cmd.Cwd == \"/run dir\")")
	}
	if !(slices.Contains(env, "MISE_CEILING_PATHS=/run dir") && !slices.Contains(env, "MISE_CEILING_PATHS=/other")) {
		t.Fatal("assert failed: !(slices.Contains(env, \"MISE_CEILING_PATHS=/run dir\") && !slices.Contains(env, \"MISE_CEILING_PATHS=/other\"))")
	}
	if !slices.Contains(env, "CUSTOM=kept") {
		t.Fatal("assert failed: !slices.Contains(env, \"CUSTOM=kept\")")
	}
}
