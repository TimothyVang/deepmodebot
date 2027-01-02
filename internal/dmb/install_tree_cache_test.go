package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_InstallTreeCache_CacheSyncOnlyUpdatesExistingManagedVersionsAndHandlesNestedInstalls(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/pkg/plugins/deepmodebot"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/pkg/plugins/deepmodebot/a", "current"); err != nil {
		t.Fatal(err)
	}
	dirs := installCacheDirs("omp", "1.2.3", "/home")
	if len(dirs) != 2 {
		t.Fatal("assert failed: len(dirs) != 2")
	}
	if err := h.Fs.MakeDirAll(nativeJoin(dirs[1], "plugins/deepmodebot")); err != nil {
		t.Fatal(err)
	}
	v, err := installSyncClientCache(h, "omp", InstallSource{Root: "/pkg", Version: "1.2.3", Home: "/home"})
	if err != nil {
		t.Fatal(err)
	}
	if v != 1 {
		t.Fatal("assert failed: v != 1")
	}
	v2, err := h.Fs.Exists(dirs[0])
	if err != nil {
		t.Fatal(err)
	}
	if v2 {
		t.Fatal("assert failed: v2")
	}
	v3, err := h.Fs.ReadText(nativeJoin(dirs[1], "plugins/deepmodebot/a"))
	if err != nil {
		t.Fatal(err)
	}
	if v3 != "current" {
		t.Fatal("assert failed: v3 != \"current\"")
	}
	v4, err := installSyncClientCache(h, "omp", InstallSource{Root: "/pkg", Version: "1.2.3", Home: "/home"})
	if err != nil {
		t.Fatal(err)
	}
	if v4 != 0 {
		t.Fatal("assert failed: v4 != 0")
	}
	if !rt.Equal(installRuntimeDiffs(h, "codex", InstallSource{Root: "/pkg", Version: "1.2.3", Home: "/home"}, nil), []string{"managed cache not found"}) {
		t.Fatal("assert failed: !rt.Equal(installRuntimeDiffs(h, \"codex\", InstallSource{Root: \"/pkg\", Version: \"1.2.3\", Home: \"/home\"}, nil), []string{\"managed cache not found\"})")
	}
	if !rt.Equal(installRuntimeDiffs(h, "claude", InstallSource{Root: "/pkg", Version: "1.2.3", Home: "/home"}, nil), []string{"installed plugin not listed"}) {
		t.Fatal("assert failed: !rt.Equal(installRuntimeDiffs(h, \"claude\", InstallSource{Root: \"/pkg\", Version: \"1.2.3\", Home: \"/home\"}, nil), []string{\"installed plugin not listed\"})")
	}
	if rt.Try(installSyncClientCache(h, "codex", InstallSource{Root: "/pkg", Version: "..", Home: "/home"})).Err == nil {
		t.Fatal("assert failed: rt.Try(installSyncClientCache(h, \"codex\", InstallSource{Root: \"/pkg\", Version: \"..\", Home: \"/home\"})).Err == nil")
	}
}

func Test_InstallTreeCache_InventoryValidatesClaudeRuntimeAndReadFolderIndependently(t *testing.T) {
	var path string
	if sys.Target() == sys.Windows {
		path = "C:/pkg"
	} else {
		path = "/pkg"
	}
	folder := path + "/live"
	obj, err := jsonx.Parse(`{"installPath":"` + path + `","readFromFolder":"` + folder + "\"}")
	if err != nil {
		t.Fatal(err)
	}
	v, err := installInventoryRuntimePaths("claude", new(obj))
	if err != nil {
		t.Fatal(err)
	}
	if !rt.Equal(v, []string{path, folder}) {
		t.Fatal("assert failed: !rt.Equal(v, []string{path, folder})")
	}
	v2, err := installInventoryRuntimePaths("omp", new(obj))
	if err != nil {
		t.Fatal(err)
	}
	if !rt.Equal(v2, []string{path}) {
		t.Fatal("assert failed: !rt.Equal(v2, []string{path})")
	}
	bad, err := jsonx.Parse(`{"installPath":"` + path + `","readFromFolder":"relative"}`)
	if err != nil {
		t.Fatal(err)
	}
	if rt.Try(installInventoryRuntimePaths("claude", new(bad))).Err == nil {
		t.Fatal("assert failed: rt.Try(installInventoryRuntimePaths(\"claude\", new(bad))).Err == nil")
	}
}

func Test_InstallTreeCache_OMPExtensionHonorsDisabledMarkerAndStaleShadowsSkipLinkedRoots(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	src := "/pkg/plugins/deepmodebot/skills/deepmodebot/assets/contain"
	dst := "/home/.omp/agent/extensions"
	if err := h.Fs.MakeDirAll(src); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll(dst); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText(src+"/omp-contain-link.ts", "extension"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText(dst+"/omp-contain-link.ts.disabled", ""); err != nil {
		t.Fatal(err)
	}
	if installOmpContainExtension(h, "/pkg", "/home") {
		t.Fatal("assert failed: installOmpContainExtension(h, \"/pkg\", \"/home\")")
	}
	if err := h.Fs.Remove(dst + "/omp-contain-link.ts.disabled"); err != nil {
		t.Fatal(err)
	}
	if !installOmpContainExtension(h, "/pkg", "/home") {
		t.Fatal("assert failed: !installOmpContainExtension(h, \"/pkg\", \"/home\")")
	}
	if installOmpContainExtension(h, "/pkg", "/home") {
		t.Fatal("assert failed: installOmpContainExtension(h, \"/pkg\", \"/home\")")
	}
	if err := h.Fs.MakeDirAll("/skills/deep-mode"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.Symlink(dst, "/skills/deepmodebot"); err != nil {
		t.Fatal(err)
	}
	if !rt.Equal(installPruneStaleOmpShadows(h, "/skills"), []string{"deep-mode"}) {
		t.Fatal("assert failed: !rt.Equal(installPruneStaleOmpShadows(h, \"/skills\"), []string{\"deep-mode\"})")
	}
	v, err := h.Fs.ReadText(dst + "/omp-contain-link.ts")
	if err != nil {
		t.Fatal(err)
	}
	if v != "extension" {
		t.Fatal("assert failed: v != \"extension\"")
	}
}
