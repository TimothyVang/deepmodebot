package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_PrebuiltPack_NpmPlansRejectPathEscapesLegacySourceFilesAndDuplicateEntries(t *testing.T) {
	good := `{"files":[{"path":"package.json"},{"path":"bin/cli.mjs"},{"path":"cmd/dmb/main.go"}]}`
	v, err := jsonx.Parse(good)
	if err != nil {
		t.Fatal(err)
	}
	files, err := packPaths(v)
	if err != nil {
		t.Fatal(err)
	}
	if !rt.Equal(files, []string{"package.json", "bin/cli.mjs", "cmd/dmb/main.go"}) {
		t.Fatal("assert failed: !rt.Equal(files, []string{\"package.json\", \"bin/cli.mjs\", \"cmd/dmb/main.go\"})")
	}
	for _, bad := range []string{"../outside", "/file", "a/../file", "a//b", "C:/file", "a\\b", "a/./b", "package.json", "native/lib.rs", "code.PY", "mod.pyi", "a.pyc", "data.ipynb", "Cargo.lock", "tools/Cargo.toml", "pyproject.toml", "requirements-dev.txt"} {
		plan, err := jsonx.Parse(`{"files":[{"path":"package.json"},{"path":` + jsonx.Encode(bad) + "}]}")
		if err != nil {
			t.Fatal(err)
		}
		if rt.Try(packPaths(plan)).Err == nil {
			t.Fatal("assert failed: rt.Try(packPaths(plan)).Err == nil")
		}
	}
	for _, raw := range []string{"{}", "null", "{\"files\":[]}", "{\"files\":[{}]}"} {
		v2, err := jsonx.Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		if rt.Try(packPaths(v2)).Err == nil {
			t.Fatal("assert failed: rt.Try(packPaths(v2)).Err == nil")
		}
	}
}

func Test_PrebuiltPack_AReleasePlanMustDescribeOneArchiveInsideTheDestination(t *testing.T) {
	plan, err := packResult(`[{"filename":"deepmodebot-1.2.3.tgz"}]`, "1.2.3")
	if err != nil {
		t.Fatal(err)
	}
	if boardDisplay(plan, "filename", "") != "deepmodebot-1.2.3.tgz" {
		t.Fatal("assert failed: boardDisplay(plan, \"filename\", \"\") != \"deepmodebot-1.2.3.tgz\"")
	}
	for _, raw := range []string{"[]", "[{},{}]", "null", `[{"filename":"../deepmodebot-1.2.3.tgz"}]`, `[{"filename":"deepmodebot-0.1.0.tgz"}]`} {
		if rt.Try(packResult(raw, "1.2.3")).Err == nil {
			t.Fatal("assert failed: rt.Try(packResult(raw, \"1.2.3\")).Err == nil")
		}
	}
}
