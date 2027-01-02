package dmb

import (
	"slices"
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_InstallBin_InstallBinStagesReplacementsAndRetainsTheLastDistinctBytes(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Random = sys.FixedRandom()
	if err := h.Fs.MakeDirAll("/fixture"); err != nil {
		t.Fatal(err)
	}
	src := "/fixture/source"
	dst := "/fixture/dmb"
	backup := nativeJoin("/fixture", ".dmb-previous-dmb")
	if err := h.Fs.WriteText(src, "new"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText(dst, "old"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/fixture/.dmb-retired-unused", "retired"); err != nil {
		t.Fatal(err)
	}
	if err := installCopyBinaryFile(h, src, dst); err != nil {
		t.Fatal(err)
	}
	v, err := h.Fs.ReadText(dst)
	if err != nil {
		t.Fatal(err)
	}
	if v != "new" {
		t.Fatal("assert failed: v != \"new\"")
	}
	v2, err := h.Fs.ReadText(backup)
	if err != nil {
		t.Fatal(err)
	}
	if v2 != "old" {
		t.Fatal("assert failed: v2 != \"old\"")
	}
	if err := installCopyBinaryFile(h, src, dst); err != nil {
		t.Fatal(err)
	}
	v3, err := h.Fs.ReadText(backup)
	if err != nil {
		t.Fatal(err)
	}
	if v3 != "old" {
		t.Fatal("assert failed: v3 != \"old\"")
	}
	if err := h.Fs.WriteText(src, "next"); err != nil {
		t.Fatal(err)
	}
	if err := installCopyBinaryFile(h, src, dst); err != nil {
		t.Fatal(err)
	}
	v4, err := h.Fs.ReadText(dst)
	if err != nil {
		t.Fatal(err)
	}
	if v4 != "next" {
		t.Fatal("assert failed: v4 != \"next\"")
	}
	v5, err := h.Fs.ReadText(backup)
	if err != nil {
		t.Fatal(err)
	}
	if v5 != "new" {
		t.Fatal("assert failed: v5 != \"new\"")
	}
	v6, err := h.Fs.List("/fixture")
	if err != nil {
		t.Fatal(err)
	}
	if len(v6) != 3 {
		t.Fatal("assert failed: len(v6) != 3")
	}
	if rt.TryUnit(installCopyBinaryFile(h, "/fixture/missing", dst)).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(installCopyBinaryFile(h, \"/fixture/missing\", dst)).Err == nil")
	}
	v7, err := h.Fs.ReadText(dst)
	if err != nil {
		t.Fatal(err)
	}
	if v7 != "next" {
		t.Fatal("assert failed: v7 != \"next\"")
	}
}

func Test_InstallBin_InstallBinChoosesOnlyActiveUserDirectoriesAndSkipsThePrimaryBin(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Env = sys.NewEnv()
	h.Random = sys.FixedRandom()
	home := "/home"
	cargo := nativeJoin(home, "custom/bin")
	local := nativeJoin(home, ".local/bin")
	primary := nativeJoin(home, ".deepmodebot/bin")
	for _, dir := range []string{cargo, local, primary} {
		if err := h.Fs.MakeDirAll(dir); err != nil {
			t.Fatal(err)
		}
	}
	h.Env.Set("CARGO_HOME", nativeJoin(home, "custom"))
	var sep string
	if sys.Target() == sys.Windows {
		sep = ";"
	} else {
		sep = ":"
	}
	raw := strings.Join([]string{local, cargo}, sep)
	if !rt.Equal(installFindActiveUserPathBinDir(h, home, new(raw), primary), new(cargo)) {
		t.Fatal("assert failed: !rt.Equal(installFindActiveUserPathBinDir(h, home, new(raw), primary), new(cargo))")
	}
	if !rt.Equal(installFindActiveUserPathBinDir(h, home, new(raw), cargo), new(local)) {
		t.Fatal("assert failed: !rt.Equal(installFindActiveUserPathBinDir(h, home, new(raw), cargo), new(local))")
	}
	if installFindActiveUserPathBinDir(h, home, new(primary), primary) != nil {
		t.Fatal("assert failed: installFindActiveUserPathBinDir(h, home, new(primary), primary) != nil")
	}
	if installFindActiveUserPathBinDir(h, home, nil, primary) != nil {
		t.Fatal("assert failed: installFindActiveUserPathBinDir(h, home, nil, primary) != nil")
	}
	if err := h.Fs.WriteText("/source", "synthetic executable"); err != nil {
		t.Fatal(err)
	}
	mainValue, err := installAliasesFrom(h, "/source", primary)
	if err != nil {
		t.Fatal(err)
	}
	v, err := h.Fs.List(primary)
	if err != nil {
		t.Fatal(err)
	}
	if len(v) != 6 {
		t.Fatal("assert failed: len(v) != 6")
	}
	mirror, err := installMirrorDmbBinary(h, mainValue, local)
	if err != nil {
		t.Fatal(err)
	}
	v2, err := h.Fs.ReadText(mirror)
	if err != nil {
		t.Fatal(err)
	}
	if v2 != "synthetic executable" {
		t.Fatal("assert failed: v2 != \"synthetic executable\"")
	}
	v3, err := h.Fs.List(local)
	if err != nil {
		t.Fatal(err)
	}
	if len(v3) != 2 {
		t.Fatal("assert failed: len(v3) != 2")
	}
}

func Test_InstallBin_InstallBinPassesWindowsUserDirectoryAsDataWithoutRunningThePATHCommand(t *testing.T) {
	h := &Host{}
	h.Env = sys.NewEnv()
	h.Env.Set("DMB_ADD_PATH_DIR", "old")
	dir := "C:/fixture/with space's/bin"
	cmd := installUserPathCommand(h, dir)
	if strings.Contains(cmd.Args[3], dir) {
		t.Fatal("assert failed: strings.Contains(cmd.Args[3], dir)")
	}
	found := cmd.Env
	if found == nil {
		found = new([]string{})
	}
	vars := *found
	if !slices.Contains(vars, "DMB_ADD_PATH_DIR="+dir) {
		t.Fatal("assert failed: !slices.Contains(vars, \"DMB_ADD_PATH_DIR=\" + dir)")
	}
	if slices.Contains(vars, "DMB_ADD_PATH_DIR=old") {
		t.Fatal("assert failed: slices.Contains(vars, \"DMB_ADD_PATH_DIR=old\")")
	}
}
