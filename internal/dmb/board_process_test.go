package dmb

import (
	"slices"
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_BoardProcess_BoardProcessCaptureRetainsOnlyTheLatestMiBAcrossWrapAndOversizedWrites(t *testing.T) {
	tail := BoardTail{Data: []byte(nil)}
	boardTailPush(&tail, []byte("12345"))
	fill := rt.Filled[byte](boardPipeCap-2, 97)
	boardTailPush(&tail, fill)
	first := boardTailText(tail)
	if !(len(first) == boardPipeCap && strings.HasPrefix(first, "45a")) {
		t.Fatal("assert failed: !(len(first) == boardPipeCap && strings.HasPrefix(first, \"45a\"))")
	}
	boardTailPush(&tail, []byte("end"))
	next := boardTailText(tail)
	if !(len(next) == boardPipeCap && strings.HasPrefix(next, "aaa") && strings.HasSuffix(next, "end")) {
		t.Fatal("assert failed: !(len(next) == boardPipeCap && strings.HasPrefix(next, \"aaa\") && strings.HasSuffix(next, \"end\"))")
	}
	big := rt.Filled[byte](boardPipeCap+1, 98)
	big[0] = 99
	boardTailPush(&tail, big)
	last := boardTailText(tail)
	if !(len(last) == boardPipeCap && strings.HasPrefix(last, "bbb") && strings.HasSuffix(last, "bbb")) {
		t.Fatal("assert failed: !(len(last) == boardPipeCap && strings.HasPrefix(last, \"bbb\") && strings.HasSuffix(last, \"bbb\"))")
	}
}

func Test_BoardProcess_BoardProcessUsesNativeShellSyntaxAndOverridesBytecodeSetting(t *testing.T) {
	h := &Host{}
	h.Env = sys.NewEnv()
	h.Env.Set("PYTHONDONTWRITEBYTECODE", "0")
	h.Env.Set("CUSTOM", "yes")
	cmd := boardShell(h, "/root", "run \"a b\"")
	found := cmd.Env
	if found == nil {
		found = new([]string{})
	}
	env := *found
	if !(cmd.Cwd == "/root" && slices.Contains(env, "CUSTOM=yes") && slices.Contains(env, "PYTHONDONTWRITEBYTECODE=1")) {
		t.Fatal("assert failed: !(cmd.Cwd == \"/root\" && slices.Contains(env, \"CUSTOM=yes\") && slices.Contains(env, \"PYTHONDONTWRITEBYTECODE=1\"))")
	}
	if slices.Contains(env, "PYTHONDONTWRITEBYTECODE=0") {
		t.Fatal("assert failed: slices.Contains(env, \"PYTHONDONTWRITEBYTECODE=0\")")
	}
	if sys.Target() == sys.Windows {
		if !(cmd.Program == nativeJoin("C:\\Windows", "System32/cmd.exe") && rt.Equal(cmd.RawWinArgs, new(`/d /s /c "run "a b""`))) {
			t.Fatal("assert failed: !(cmd.Program == nativeJoin(\"C:\\\\Windows\", \"System32/cmd.exe\") && rt.Equal(cmd.RawWinArgs, new(`/d /s /c \"run \"a b\"\"`)))")
		}
	} else if !(cmd.Program == "sh" && cmd.Args[0] == "-c" && cmd.Args[1] == "run \"a b\"") {
		t.Fatal("assert failed: !(cmd.Program == \"sh\" && cmd.Args[0] == \"-c\" && cmd.Args[1] == \"run \\\"a b\\\"\")")
	}
}
