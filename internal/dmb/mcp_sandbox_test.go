package dmb

import (
	"slices"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_McpSandbox_ThreadForksOnlyInheritValuesFromCheckpointsOwnedByTheirSource(t *testing.T) {
	db, err := openDB(":memory:", false)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		SqliteClose(db)
	}()
	if err := migrateStudioDB(db); err != nil {
		t.Fatal(err)
	}
	if err := execute(db, "INSERT INTO threads(thread_id,values_json,created_at,updated_at) VALUES ('one','[1]','t','t'),('two','[2]','t','t'); INSERT INTO checkpoints(checkpoint_id,thread_id,values_json,created_at) VALUES ('early','one','[0]','t'),('foreign','two','[3]','t')"); err != nil {
		t.Fatal(err)
	}
	v, err := forkSource(db, "one", "early")
	if err != nil {
		t.Fatal(err)
	}
	if v.Values != "[0]" {
		t.Fatal("assert failed: v.Values != \"[0]\"")
	}
	v2, err := forkSource(db, "one", "foreign")
	if err != nil {
		t.Fatal(err)
	}
	if v2.Values != "[1]" {
		t.Fatal("assert failed: v2.Values != \"[1]\"")
	}
	v3, err := forkSource(db, "two", "")
	if err != nil {
		t.Fatal(err)
	}
	if v3.Values != "[2]" {
		t.Fatal("assert failed: v3.Values != \"[2]\"")
	}
}

func Test_McpSandbox_SandboxEnvironmentFiltersCredentialsIndependentlyOfHarnessSettings(t *testing.T) {
	h := &Host{}
	h.Env = sys.NewEnv()
	h.Env.Set("PATH", "/test")
	h.Env.Set("DMB_STUDIO_TOKEN", "placeholder")
	h.Env.Set("OpenAI_Api_Key", "placeholder")
	vars := sandboxEnvironment(h)
	if !slices.Contains(vars, "PATH=/test") {
		t.Fatal("assert failed: !slices.Contains(vars, \"PATH=/test\")")
	}
	if slices.Contains(vars, "DMB_STUDIO_TOKEN=placeholder") {
		t.Fatal("assert failed: slices.Contains(vars, \"DMB_STUDIO_TOKEN=placeholder\")")
	}
	if slices.Contains(vars, "OpenAI_Api_Key=placeholder") {
		t.Fatal("assert failed: slices.Contains(vars, \"OpenAI_Api_Key=placeholder\")")
	}
}
