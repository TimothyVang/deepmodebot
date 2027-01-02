package dmb

import (
	"strconv"
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_InstallState_InstallStateKeepsCamelCaseWireFieldsAndClearsWithoutAffectingRollbackJournal(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Env = sys.NewEnv()
	h.Env.Set("DEEPMODEBOT_HOME", "/.scratch/install")
	if len(installReadState(h).Clients) != 0 {
		t.Fatal("assert failed: len(installReadState(h).Clients) != 0")
	}
	v, err := installReadJournal(h)
	if err != nil {
		t.Fatal(err)
	}
	if v != nil {
		t.Fatal("assert failed: v != nil")
	}
	v3 := []string{"codex"}
	v2, err := jsonx.Parse("{\"ok\":true}")
	if err != nil {
		t.Fatal(err)
	}
	state := InstallState{
		Clients:          v3,
		AutoUpdate:       true,
		LastResult:       new(v2),
		PkgRoot:          new("root"),
		ExecutableSha256: new("exe"),
		RuntimeSha256:    new("runtime"),
	}
	if err := installWriteState(h, state); err != nil {
		t.Fatal(err)
	}
	raw, err := h.Fs.ReadText(installStatePath(h, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(raw, "\n") {
		t.Fatal("assert failed: !strings.HasSuffix(raw, \"\\n\")")
	}
	obj, err := jsonx.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	if !mcpBool(obj, "autoUpdate") {
		t.Fatal("assert failed: !mcpBool(obj, \"autoUpdate\")")
	}
	v4, ok := obj.Get("lastResult")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if !mcpBool(v4, "ok") {
		t.Fatal("assert failed: !mcpBool(v4, \"ok\")")
	}
	if !(boardDisplay(obj, "pkgRoot", "") == "root" && boardDisplay(obj, "executableSha256", "") == "exe") {
		t.Fatal("assert failed: !(boardDisplay(obj, \"pkgRoot\", \"\") == \"root\" && boardDisplay(obj, \"executableSha256\", \"\") == \"exe\")")
	}
	if boardDisplay(obj, "runtimeSha256", "") != "runtime" {
		t.Fatal("assert failed: boardDisplay(obj, \"runtimeSha256\", \"\") != \"runtime\"")
	}
	v5, v6 := obj.Get("lastUpdate")
	if rt.TryOK(v5, v6, rt.NotFound{}).Err == nil {
		t.Fatal("assert failed: rt.TryOK(v5, v6, rt.NotFound{}).Err == nil")
	}
	v7, v8 := obj.Get("version")
	if rt.TryOK(v7, v8, rt.NotFound{}).Err == nil {
		t.Fatal("assert failed: rt.TryOK(v7, v8, rt.NotFound{}).Err == nil")
	}
	saved := installReadState(h)
	if !(saved.AutoUpdate && len(saved.Clients) == 1) {
		t.Fatal("assert failed: !(saved.AutoUpdate && len(saved.Clients) == 1)")
	}
	journal := UpgradeJournal{
		Previous: saved,
		Binaries: []BinaryBackup{BinaryBackup{Destination: "dmb"}, BinaryBackup{Destination: "other", Backup: new("backup")}},
	}
	if err := installWriteJournal(h, journal); err != nil {
		t.Fatal(err)
	}
	installClearState(h)
	if len(installReadState(h).Clients) != 0 {
		t.Fatal("assert failed: len(installReadState(h).Clients) != 0")
	}
	v9, err := installReadJournal(h)
	if err != nil {
		t.Fatal(err)
	}
	if v9 == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	recovered := *v9
	if !(recovered.Previous.AutoUpdate && len(recovered.Binaries) == 2) {
		t.Fatal("assert failed: !(recovered.Previous.AutoUpdate && len(recovered.Binaries) == 2)")
	}
	if !(recovered.Binaries[0].Backup == nil && rt.Equal(recovered.Binaries[1].Backup, new("backup"))) {
		t.Fatal("assert failed: !(recovered.Binaries[0].Backup == nil && rt.Equal(recovered.Binaries[1].Backup, new(\"backup\")))")
	}
	if err := installClearJournal(h); err != nil {
		t.Fatal(err)
	}
	if err := installClearJournal(h); err != nil {
		t.Fatal(err)
	}
	v10, err := installReadJournal(h)
	if err != nil {
		t.Fatal(err)
	}
	if v10 != nil {
		t.Fatal("assert failed: v10 != nil")
	}
}

func Test_InstallState_CorruptInstallStateFallsBackToDefaultsButABadRollbackJournalStopsRecovery(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Env = sys.NewEnv()
	h.Env.Set("DEEPMODEBOT_HOME", "/.scratch/install")
	if err := h.Fs.MakeDirAll(deepmodebotHome(h)); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText(installStatePath(h, "state.json"), "invalid"); err != nil {
		t.Fatal(err)
	}
	if installReadState(h).AutoUpdate {
		t.Fatal("assert failed: installReadState(h).AutoUpdate")
	}
	if err := h.Fs.WriteText(installStatePath(h, "upgrade-journal.json"), "invalid"); err != nil {
		t.Fatal(err)
	}
	if rt.Try(installReadJournal(h)).Err == nil {
		t.Fatal("assert failed: rt.Try(installReadJournal(h)).Err == nil")
	}
}

func Test_InstallState_InstallTimestampReclamationPreservesFreshLocksAndObservesThe30MinuteBoundary(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Env = sys.NewEnv()
	h.Clock = sys.FixedClock()
	h.Env.Set("DEEPMODEBOT_HOME", "/.scratch/install")
	if err := h.Fs.MakeDirAll(deepmodebotHome(h)); err != nil {
		t.Fatal(err)
	}
	lock := installStatePath(h, "update.lock")
	if err := h.Fs.WriteText(lock, ""); err != nil {
		t.Fatal(err)
	}
	meta, err := h.Fs.StatFollow(lock)
	if err != nil {
		t.Fatal(err)
	}
	if installTakeTimestamp(h, lock, meta.Modified.Ns/1000000) {
		t.Fatal("assert failed: installTakeTimestamp(h, lock, meta.Modified.Ns / 1000000)")
	}
	if err := h.Fs.WriteText(lock, "1000"); err != nil {
		t.Fatal(err)
	}
	if installTakeTimestamp(h, lock, 1000+installStaleMs-1) {
		t.Fatal("assert failed: installTakeTimestamp(h, lock, 1000 + installStaleMs - 1)")
	}
	if !installTakeTimestamp(h, lock, 1000+installStaleMs) {
		t.Fatal("assert failed: !installTakeTimestamp(h, lock, 1000 + installStaleMs)")
	}
	v, err := h.Fs.ReadText(lock)
	if err != nil {
		t.Fatal(err)
	}
	if v != "1801000" {
		t.Fatal("assert failed: v != \"1801000\"")
	}
}

func Test_InstallState_InstallUpdateLogRetainsTheLast500SplitLinesAfter600(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Env = sys.NewEnv()
	h.Clock = sys.FixedClock()
	h.Env.Set("DEEPMODEBOT_HOME", "/.scratch/install")
	if err := h.Fs.MakeDirAll(deepmodebotHome(h)); err != nil {
		t.Fatal(err)
	}
	path := installStatePath(h, "update.log")
	var text strings.Builder
	for i := range 599 {
		text.WriteString("entry " + strconv.Itoa(i) + "\n")
	}
	if err := h.Fs.WriteText(path, text.String()); err != nil {
		t.Fatal(err)
	}
	installLog(h, "latest")
	body, err := h.Fs.ReadText(path)
	if err != nil {
		t.Fatal(err)
	}
	if !(strings.HasPrefix(body, "entry 101\n") && strings.HasSuffix(body, "Z] latest\n")) {
		t.Fatal("assert failed: !(strings.HasPrefix(body, \"entry 101\\n\") && strings.HasSuffix(body, \"Z] latest\\n\"))")
	}
	if len(rt.Split(body, "\n")) != 500 {
		t.Fatal("assert failed: len(rt.Split(body, \"\\n\")) != 500")
	}
}
