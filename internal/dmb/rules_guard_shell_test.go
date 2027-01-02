package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_RulesGuardShell_RulesShellSeparatesRedirectsAndUnpacksWrapperArguments(t *testing.T) {
	found := rgTokens("A=1 sudo -u me timeout 10 cp 'first file' next 2>&1 > out")
	if found == nil {
		found = new([]string{})
	}
	tokens := *found
	words, targets, via := rgWords(tokens)
	if !(!via && len(words) == 3 && words[1] == "first file") {
		t.Fatal("assert failed: !(!via && len(words) == 3 && words[1] == \"first file\")")
	}
	if !(len(targets) == 1 && targets[0] == "out") {
		t.Fatal("assert failed: !(len(targets) == 1 && targets[0] == \"out\")")
	}
	if rgOwner([]string{"node", "deepmodebot.mjs", "rules", "review"}) != nil {
		t.Fatal("assert failed: rgOwner([]string{\"node\", \"deepmodebot.mjs\", \"rules\", \"review\"}) != nil")
	}
	if !rt.Equal(rgOwner([]string{"dmb.exe", "rules", "approve"}), new("approve")) {
		t.Fatal("assert failed: !rt.Equal(rgOwner([]string{\"dmb.exe\", \"rules\", \"approve\"}), new(\"approve\"))")
	}
	if !rgSkip([]string{"git", "commit", "-an"}) {
		t.Fatal("assert failed: !rgSkip([]string{\"git\", \"commit\", \"-an\"})")
	}
	if rgSkip([]string{"git", "config", "--get", "core.hooksPath"}) {
		t.Fatal("assert failed: rgSkip([]string{\"git\", \"config\", \"--get\", \"core.hooksPath\"})")
	}
}

func Test_RulesGuardShell_RulesShellTracksQuotedHeredocsAndIgnoresLiteralMarkers(t *testing.T) {
	lines, bodies := rgHeredocs(`echo '<<x'
sh <<-'END'
echo data
	END
pwd`)
	if !(len(lines) == 3 && len(bodies) == 1) {
		t.Fatal("assert failed: !(len(lines) == 3 && len(bodies) == 1)")
	}
	pair := bodies[0]
	_, body := pair.A, pair.B
	if body != "echo data" {
		t.Fatal("assert failed: body != \"echo data\"")
	}
	if len(rgDelims("cat <<< text")) != 0 {
		t.Fatal("assert failed: len(rgDelims(\"cat <<< text\")) != 0")
	}
}

func Test_RulesGuardShell_RulesShellDistinguishesOwnerOperationsInExecutableAndPlainHeredocs(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Env = sys.NewEnv()
	h.Process = sys.SystemProcess()
	if rulesShellReason(h, "/repo", "sh <<'END'\ndmb rules init\nEND", 0) == nil {
		t.Fatal("assert failed: rulesShellReason(h, \"/repo\", \"sh <<'END'\\ndmb rules init\\nEND\", 0) == nil")
	}
	if rulesShellReason(h, "/repo", "cat <<'END'\ndmb rules init\nEND", 0) != nil {
		t.Fatal("assert failed: rulesShellReason(h, \"/repo\", \"cat <<'END'\\ndmb rules init\\nEND\", 0) != nil")
	}
	if rulesShellReason(h, "/repo", "bash -lc 'dmb rules approve'", 0) == nil {
		t.Fatal("assert failed: rulesShellReason(h, \"/repo\", \"bash -lc 'dmb rules approve'\", 0) == nil")
	}
	if rulesShellReason(h, "/repo", "echo \"$(dmb rules reject)\"", 0) == nil {
		t.Fatal("assert failed: rulesShellReason(h, \"/repo\", \"echo \\\"$(dmb rules reject)\\\"\", 0) == nil")
	}
}
