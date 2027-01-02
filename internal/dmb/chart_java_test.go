package dmb

import (
	"slices"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_ChartJava_StatechartJavaPassesLibraryPathsAndJVMArgumentsWithoutShellParsing(t *testing.T) {
	h := &Host{}
	h.Env = sys.NewEnv()
	ctx := ChartJava{Java: "java", Jar: "a b.jar", Folder: "dir & spec", Dir: "work dir"}
	cmd := chartJavaCommand(h, ctx, "tmp path", "tlc2.TLC", []string{"-config", "a b.cfg"}, []string{"-Xmx1g"})
	if cmd.Cwd != ctx.Dir {
		t.Fatal("assert failed: cmd.Cwd != ctx.Dir")
	}
	if !rt.Equal(cmd.Args, []string{"-Djava.io.tmpdir=tmp path", "-DTLA-Library=dir & spec", "-Dstdout.encoding=UTF-8", "-Dstderr.encoding=UTF-8", "-Xmx1g", "-cp", "a b.jar", "tlc2.TLC", "-config", "a b.cfg"}) {
		t.Fatal("assert failed: !rt.Equal(cmd.Args, []string{\"-Djava.io.tmpdir=tmp path\", \"-DTLA-Library=dir & spec\", \"-Dstdout.encoding=UTF-8\", \"-Dstderr.encoding=UTF-8\", \"-Xmx1g\", \"-cp\", \"a b.jar\", \"tlc2.TLC\", \"-config\", \"a b.cfg\"})")
	}
	if sys.Target() == sys.MacOS {
		if cmd.Env != nil {
			t.Fatal("assert failed: cmd.Env != nil")
		}
	} else {
		found := cmd.Env
		if found == nil {
			found = new([]string{})
		}
		if !slices.Contains(*found, "LC_ALL=C.UTF-8") {
			t.Fatal("assert failed: !slices.Contains(*found, \"LC_ALL=C.UTF-8\")")
		}
	}
}
