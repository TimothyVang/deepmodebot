package dmb

import (
	"encoding/hex"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_RulesWatch_RulesWatchPreservesExplicitCwdAndForwardsBlockedSubcommand(t *testing.T) {
	if !rt.Equal(rulesWatchArgs([]string{"blocked", "--reason", "denied"}, "/repo"), []string{"blocked", "--reason", "denied", "--cwd", "/repo"}) {
		t.Fatal("assert failed: !rt.Equal(rulesWatchArgs([]string{\"blocked\", \"--reason\", \"denied\"}, \"/repo\"), []string{\"blocked\", \"--reason\", \"denied\", \"--cwd\", \"/repo\"})")
	}
	if !rt.Equal(rulesWatchArgs([]string{"--cwd=/other"}, "/repo"), []string{"--cwd=/other"}) {
		t.Fatal("assert failed: !rt.Equal(rulesWatchArgs([]string{\"--cwd=/other\"}, \"/repo\"), []string{\"--cwd=/other\"})")
	}
	if !rt.Equal(rulesWatchArgs([]string{"--help"}, "/repo"), []string{"--help"}) {
		t.Fatal("assert failed: !rt.Equal(rulesWatchArgs([]string{\"--help\"}, \"/repo\"), []string{\"--help\"})")
	}
}

func Test_RulesWatch_RulesWatchCleanOutputAndUninitializedUserHookFormats(t *testing.T) {
	clean := rulesWatchSummary([]WatchEntry{})
	if rulesWatchRender(clean, "omp") != "{}" {
		t.Fatal("assert failed: rulesWatchRender(clean, \"omp\") != \"{}\"")
	}
	if !(rulesWatchRender(clean, "claude") == "" && rulesWatchRender(clean, "agy") == "") {
		t.Fatal("assert failed: !(rulesWatchRender(clean, \"claude\") == \"\" && rulesWatchRender(clean, \"agy\") == \"\")")
	}
	n := rulesWatchSummary([]WatchEntry{WatchEntry{Scope: "user", Root: "/home", Label: "~", Initialized: false, Files: 3}})
	if !(n.Pending == 0 && strings.Contains(n.Message, "Your 3 user-level") && strings.HasSuffix(n.Message, "rules init --user")) {
		t.Fatal("assert failed: !(n.Pending == 0 && strings.Contains(n.Message, \"Your 3 user-level\") && strings.HasSuffix(n.Message, \"rules init --user\"))")
	}
	if n.Fingerprint != hex.EncodeToString(rt.SHA256([]byte("uninitialized"))) {
		t.Fatal("assert failed: n.Fingerprint != hex.EncodeToString(rt.SHA256([]byte(\"uninitialized\")))")
	}
	if !strings.Contains(rulesWatchRender(n, "claude"), "SessionStart") {
		t.Fatal("assert failed: !strings.Contains(rulesWatchRender(n, \"claude\"), \"SessionStart\")")
	}
	if !strings.Contains(rulesWatchRender(n, "agy"), "Agents never") {
		t.Fatal("assert failed: !strings.Contains(rulesWatchRender(n, \"agy\"), \"Agents never\")")
	}
	if strings.Contains(rulesWatchRender(n, "json"), "\"toasted\"") {
		t.Fatal("assert failed: strings.Contains(rulesWatchRender(n, \"json\"), \"\\\"toasted\\\"\")")
	}
}

func Test_RulesWatch_RulesWatchFingerprintsIncludeHiddenChangesAndIgnoreChangeOrder(t *testing.T) {
	e := WatchEntry{Scope: "repo", Root: "/src", Label: "/src", Initialized: true}
	for i := range 8 {
		e.Changes = append(e.Changes, WatchChange{Kind: "new", Item: "a" + strconv.Itoa(i)})
	}
	n := rulesWatchSummary([]WatchEntry{rt.Clone(e)})
	if !(n.Pending == 8 && strings.Contains(n.Message, "... and 2 more") && !strings.Contains(n.Message, "a6")) {
		t.Fatal("assert failed: !(n.Pending == 8 && strings.Contains(n.Message, \"... and 2 more\") && !strings.Contains(n.Message, \"a6\"))")
	}
	slices.Reverse(e.Changes)
	if rulesWatchSummary([]WatchEntry{rt.Clone(e)}).Fingerprint != n.Fingerprint {
		t.Fatal("assert failed: rulesWatchSummary([]WatchEntry{rt.Clone(e)}).Fingerprint != n.Fingerprint")
	}
	e.Changes[0].Sha = "changed"
	if rulesWatchSummary([]WatchEntry{rt.Clone(e)}).Fingerprint == n.Fingerprint {
		t.Fatal("assert failed: rulesWatchSummary([]WatchEntry{rt.Clone(e)}).Fingerprint == n.Fingerprint")
	}
}
