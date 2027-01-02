package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_Threads_StatusAndThreadsUseTheRuntimeDatabaseAndMigrateAnEmptyStoreBeforeListing(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Env = sys.NewEnv()
	h.Env.Set("DEEPMODEBOT_HOME", "/home")
	if err := h.Fs.MakeDirAll("/home"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll("/repo"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/home/runtime.json", `{"db_path":":memory:"}`); err != nil {
		t.Fatal(err)
	}
	if studioConfig(h, "/repo").DBPath != ":memory:" {
		t.Fatal("assert failed: studioConfig(h, \"/repo\").DBPath != \":memory:\"")
	}
	// Mark the path present in MemFs so a raw, unmigrated SQLite open
	// would fail the listing instead of returning an empty shortcut.
	if err := h.Fs.WriteText(":memory:", ""); err != nil {
		t.Fatal(err)
	}
	for _, status := range []bool{true, false} {
		opts := ThreadOptions{Repo: "/repo", JSON: true, Status: status, Action: "list", Limit: 50, Addr: "127.0.0.1:8765"}
		v, err := readThreads(h, opts)
		if err != nil {
			t.Fatal(err)
		}
		if v != "[]\n" {
			t.Fatal("assert failed: v != \"[]\\n\"")
		}
	}
	h.Env.Set("DMB_STUDIO_DB", "override.db")
	if studioConfig(h, "/repo").DBPath != "override.db" {
		t.Fatal("assert failed: studioConfig(h, \"/repo\").DBPath != \"override.db\"")
	}
}
