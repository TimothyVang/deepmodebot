package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_Ci_CICacheRoundtripsSortedTrimmedEntriesWithEmbeddedEquals(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	var cache rt.Map[string, string]
	cache.Insert("z", "other")
	cache.Insert("a", "a=b")
	ciSaveCache(h, "/job/cache", cache)
	v, err := h.Fs.ReadText("/job/cache")
	if err != nil {
		t.Fatal(err)
	}
	if v != "a=a=b\nz=other\n" {
		t.Fatal("assert failed: v != \"a=a=b\\nz=other\\n\"")
	}
	v2, ok := ciLoadCache(h, "/job/cache").Get("a")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if v2 != "a=b" {
		t.Fatal("assert failed: v2 != \"a=b\"")
	}
}
