package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_GithubBrand_GitHubBrandRejectsInvalidRepositoryAndConfigurationPaths(t *testing.T) {
	brand, err := ghbDerive("sample", jsonx.Value{})
	if err != nil {
		t.Fatal(err)
	}
	if boardDisplay(brand, "autostartId", "") != "sample-bot" {
		t.Fatal("assert failed: boardDisplay(brand, \"autostartId\", \"\") != \"sample-bot\"")
	}
	if boardDisplay(brand, "repoConfigFile", "") != ".sample.json" {
		t.Fatal("assert failed: boardDisplay(brand, \"repoConfigFile\", \"\") != \".sample.json\"")
	}
	for _, key := range []string{"repo", "configDirName", "autostartId"} {
		if rt.Try(ghbDerive("sample", cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: key, B: cockpitStr("../outside")}}))).Err == nil {
			t.Fatal("assert failed: rt.Try(ghbDerive(\"sample\", cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: key, B: cockpitStr(\"../outside\")}}))).Err == nil")
		}
	}
}
