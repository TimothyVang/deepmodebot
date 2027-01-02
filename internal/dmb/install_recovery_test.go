package dmb

import (
	"slices"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_InstallRecovery_UpgradeRecoveryKeepsAFailedClientJournalUntilAllClientsRecover(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Env = sys.NewEnv()
	h.Random = sys.FixedRandom()
	h.Process = sys.TestProcess()
	h.Stdio = sys.NullStdio()
	h.Env.Set("DEEPMODEBOT_HOME", "/fixture")
	if err := h.Fs.MakeDirAll("/pkg/plugins/deepmodebot"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/pkg/package.json", "{}"); err != nil {
		t.Fatal(err)
	}
	previous := InstallState{Clients: []string{"unknown"}, PkgRoot: new("/pkg"), Version: new("1.2.3")}
	backups := installStatePath(h, "versions/stage-0123456789abcdef01234567/previous-binaries")
	journal, err := installPrepareUpgradeJournal(h, previous, backups)
	if err != nil {
		t.Fatal(err)
	}
	if err := installWriteJournal(h, journal); err != nil {
		t.Fatal(err)
	}
	if rt.TryUnit(installRecoverUpgrade(h)).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(installRecoverUpgrade(h)).Err == nil")
	}
	v, err := installReadJournal(h)
	if err != nil {
		t.Fatal(err)
	}
	if v == nil {
		t.Fatal("assert failed: v == nil")
	}
	if installReadState(h).Version != nil {
		t.Fatal("assert failed: installReadState(h).Version != nil")
	}
	journal.Previous.Clients = []string{}
	if err := installWriteJournal(h, journal); err != nil {
		t.Fatal(err)
	}
	if err := installRecoverUpgrade(h); err != nil {
		t.Fatal(err)
	}
	v2, err := installReadJournal(h)
	if err != nil {
		t.Fatal(err)
	}
	if v2 != nil {
		t.Fatal("assert failed: v2 != nil")
	}
	if !rt.Equal(installReadState(h).Version, new("1.2.3")) {
		t.Fatal("assert failed: !rt.Equal(installReadState(h).Version, new(\"1.2.3\"))")
	}
	if err := installRecoverUpgrade(h); err != nil {
		t.Fatal(err)
	}
}

func Test_InstallRecovery_UpgradeJournalRestoresOriginalAliasesAndRemovesNewOnesIdempotently(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Env = sys.NewEnv()
	h.Random = sys.FixedRandom()
	h.Env.Set("DEEPMODEBOT_HOME", "/fixture")
	backups := installStatePath(h, "versions/stage-0123456789abcdef01234567/previous-binaries")
	if err := h.Fs.MakeDirAll(installStatePath(h, "bin")); err != nil {
		t.Fatal(err)
	}
	aliases := installRecoveryDestinations(h)
	if err := h.Fs.WriteText(aliases[0], "old"); err != nil {
		t.Fatal(err)
	}
	journal, err := installPrepareUpgradeJournal(h, InstallState{}, backups)
	if err != nil {
		t.Fatal(err)
	}
	if len(journal.Binaries) != len(installAliases) {
		t.Fatal("assert failed: len(journal.Binaries) != len(installAliases)")
	}
	if err := h.Fs.WriteText(aliases[0], "updated"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText(aliases[1], "new"); err != nil {
		t.Fatal(err)
	}
	if err := installRestoreUpgradeBinaries(h, journal.Binaries); err != nil {
		t.Fatal(err)
	}
	if err := installRestoreUpgradeBinaries(h, journal.Binaries); err != nil {
		t.Fatal(err)
	}
	v, err := h.Fs.ReadText(aliases[0])
	if err != nil {
		t.Fatal(err)
	}
	if v != "old" {
		t.Fatal("assert failed: v != \"old\"")
	}
	v2, err := h.Fs.Exists(aliases[1])
	if err != nil {
		t.Fatal(err)
	}
	if v2 {
		t.Fatal("assert failed: v2")
	}
}

func Test_InstallRecovery_UpgradeJournalChecksAllBackupAndDestinationPathsBeforeRestoring(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Env = sys.NewEnv()
	h.Random = sys.FixedRandom()
	h.Env.Set("DEEPMODEBOT_HOME", "/fixture")
	backups := installStatePath(h, "versions/stage-0123456789abcdef01234567/node_modules/deepmodebot/previous-binaries")
	journal, err := installPrepareUpgradeJournal(h, InstallState{}, backups)
	if err != nil {
		t.Fatal(err)
	}
	aliases := installRecoveryDestinations(h)
	if err := h.Fs.WriteText(aliases[0], "preserve"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/outside", "untouched"); err != nil {
		t.Fatal(err)
	}
	items := slices.Clone(journal.Binaries)
	items[1].Destination = "/outside"
	if rt.TryUnit(installRestoreUpgradeBinaries(h, items)).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(installRestoreUpgradeBinaries(h, items)).Err == nil")
	}
	items[1].Destination = aliases[1]
	items[1].Backup = new("/outside")
	if rt.TryUnit(installRestoreUpgradeBinaries(h, items)).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(installRestoreUpgradeBinaries(h, items)).Err == nil")
	}
	link := nativeJoin(backups, "1.bin")
	if err := h.Fs.Symlink("/outside", link); err != nil {
		t.Fatal(err)
	}
	items[1].Backup = new(link)
	if rt.TryUnit(installRestoreUpgradeBinaries(h, items)).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(installRestoreUpgradeBinaries(h, items)).Err == nil")
	}
	v, err := h.Fs.ReadText(aliases[0])
	if err != nil {
		t.Fatal(err)
	}
	if v != "preserve" {
		t.Fatal("assert failed: v != \"preserve\"")
	}
	v2, err := h.Fs.ReadText("/outside")
	if err != nil {
		t.Fatal(err)
	}
	if v2 != "untouched" {
		t.Fatal("assert failed: v2 != \"untouched\"")
	}
}
