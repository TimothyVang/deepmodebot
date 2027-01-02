package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_GuardPython_UnsafePythonLoadersAreFlaggedByLineAndSafeLoadersPass(t *testing.T) {
	file, err := jsonx.Decode[GuardCatalogFile](`{"rules":[{"id":"AI068","slug":"loader","category":"test","surface":"code","severity":"P1","wrong":"a","must_do":"b","never_do":"c","verify":"d"}]}`)
	if err != nil {
		t.Fatal(err)
	}
	catalog := file.Rules
	src := `import pickle, marshal, yaml
pickle.loads(b)
marshal.load(f)
yaml.unsafe_load(x)
yaml.full_load_all(x)
yaml.load(x)
yaml.load_all(x, Loader=yaml.Loader)
yaml.load(x, Loader=yaml.SafeLoader)
yaml.load(x, Loader=yaml.CSafeLoader)
yaml.load(x,
    Loader=yaml.BaseLoader)
note = 'yaml.load(x)' # pickle.loads(b)
`
	rows := guardPython("src/loaders.py", src, catalog, nil)
	var lines []int
	for _, row := range rows {
		if row.GuardrailID != "AI068" {
			t.Fatal("assert failed: row.GuardrailID != \"AI068\"")
		}
		lines = append(lines, row.Line)
	}
	if !rt.Equal(lines, []int{2, 3, 4, 5, 6, 7}) {
		t.Fatal("assert failed: !rt.Equal(lines, []int{2, 3, 4, 5, 6, 7})")
	}
	var changed rt.Set[int]
	changed.Insert(6)
	if len(guardPython("src/loaders.py", src, catalog, new(changed))) != 1 {
		t.Fatal("assert failed: len(guardPython(\"src/loaders.py\", src, catalog, new(changed))) != 1")
	}
	if len(guardPython("tests/test_loaders.py", src, catalog, nil)) != 0 {
		t.Fatal("assert failed: len(guardPython(\"tests/test_loaders.py\", src, catalog, nil)) != 0")
	}
}
