package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_WorkflowsParityInventoryTests_WorkflowProtocolValidatesEveryPinnedNamedItem(t *testing.T) {
	h := &Host{}
	h.Fs = sys.SystemFs()
	h.Process = sys.SystemProcess()
	h.Clock = sys.LiveClock()
	h.Random = sys.LiveRandom()
	h.Env = sys.SystemEnv()
	root, err := wftRoot(h)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = h.Fs.RemoveTree(root)
	}()
	if wftCode(h, root, "validate", []string{}) != 0 {
		t.Fatal("assert failed: wftCode(h, root, \"validate\", []string{}) != 0")
	}
}

func Test_WorkflowsParityInventoryTests_WorkflowProtocolRejectsMissingMappings(t *testing.T) {
	h := &Host{}
	h.Fs = sys.SystemFs()
	h.Process = sys.SystemProcess()
	h.Clock = sys.LiveClock()
	h.Random = sys.LiveRandom()
	h.Env = sys.SystemEnv()
	root, err := wftRoot(h)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = h.Fs.RemoveTree(root)
	}()
	path := nativeJoin(root, "evals/workflows/matrix.json")
	matrix, err := wfLoad(h, path)
	if err != nil {
		t.Fatal(err)
	}
	rows := rulesRows(matrix, "entries")
	if _, ok := rt.Pop(&rows); !ok {
		t.Fatal(rt.NotFound{})
	}
	if err := h.Fs.WriteText(path, tourPut(matrix, "entries", tourRows(rows)).Encode()); err != nil {
		t.Fatal(err)
	}
	if wftCode(h, root, "validate", []string{}) != 2 {
		t.Fatal("assert failed: wftCode(h, root, \"validate\", []string{}) != 2")
	}
}

func Test_WorkflowsParityInventoryTests_WorkflowProtocolRejectsDuplicateMappings(t *testing.T) {
	h := &Host{}
	h.Fs = sys.SystemFs()
	h.Process = sys.SystemProcess()
	h.Clock = sys.LiveClock()
	h.Random = sys.LiveRandom()
	h.Env = sys.SystemEnv()
	root, err := wftRoot(h)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = h.Fs.RemoveTree(root)
	}()
	path := nativeJoin(root, "evals/workflows/matrix.json")
	matrix, err := wfLoad(h, path)
	if err != nil {
		t.Fatal(err)
	}
	rows := rulesRows(matrix, "entries")
	rows = append(rows, rows[0])
	if err := h.Fs.WriteText(path, tourPut(matrix, "entries", tourRows(rows)).Encode()); err != nil {
		t.Fatal(err)
	}
	if wftCode(h, root, "validate", []string{}) != 2 {
		t.Fatal("assert failed: wftCode(h, root, \"validate\", []string{}) != 2")
	}
}

func Test_WorkflowsParityInventoryTests_WorkflowProtocolRequiresAnEvidenceFileForAssertedExecution(t *testing.T) {
	h := &Host{}
	h.Fs = sys.SystemFs()
	h.Process = sys.SystemProcess()
	h.Clock = sys.LiveClock()
	h.Random = sys.LiveRandom()
	h.Env = sys.SystemEnv()
	root, err := wftRoot(h)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = h.Fs.RemoveTree(root)
	}()
	path := nativeJoin(root, "evals/workflows/matrix.json")
	matrix, err := wfLoad(h, path)
	if err != nil {
		t.Fatal(err)
	}
	rows := rulesRows(matrix, "entries")
	var index int
	found := false
	for i := range len(rows) {
		if !(len(rulesRows(rows[i], "scenarios")) == 0) {
			index = i
			found = true
			break
		}
	}
	if !found {
		index = len(rows)
	}
	file := wfcFile("missing.json", strings.Repeat("0", 64))
	rows[index] = tourPut(tourPut(rows[index], "state", cockpitStr("executed")), "evidence", tourRows([]jsonx.Value{file}))
	if err := h.Fs.WriteText(path, tourPut(matrix, "entries", tourRows(rows)).Encode()); err != nil {
		t.Fatal(err)
	}
	if wftCode(h, root, "validate", []string{}) != 2 {
		t.Fatal("assert failed: wftCode(h, root, \"validate\", []string{}) != 2")
	}
}

func Test_WorkflowsParityInventoryTests_WorkflowProtocolRejectsUnmappedShippedPluginSkills(t *testing.T) {
	h := &Host{}
	h.Fs = sys.SystemFs()
	h.Process = sys.SystemProcess()
	h.Clock = sys.LiveClock()
	h.Random = sys.LiveRandom()
	h.Env = sys.SystemEnv()
	root, err := wftRoot(h)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = h.Fs.RemoveTree(root)
	}()
	path := nativeJoin(root, "evals/workflows/matrix.json")
	matrix, err := wfLoad(h, path)
	if err != nil {
		t.Fatal(err)
	}
	rows := rulesRows(matrix, "entries")
	var index int
	found := false
	for i := range len(rows) {
		if boardDisplay(rows[i], "upstream", "") == wfPlugin && boardDisplay(rows[i], "distribution", "") == "shipped" {
			index = i
			found = true
			break
		}
	}
	if !found {
		index = len(rows)
	}
	row := tourPut(rows[index], "disposition", cockpitStr("missing"))
	rows[index] = tourPut(tourPut(row, "routes", tourRows([]jsonx.Value{})), "state", cockpitStr("blocked"))
	if err := h.Fs.WriteText(path, tourPut(matrix, "entries", tourRows(rows)).Encode()); err != nil {
		t.Fatal(err)
	}
	if wftCode(h, root, "validate", []string{}) != 2 {
		t.Fatal("assert failed: wftCode(h, root, \"validate\", []string{}) != 2")
	}
}

func Test_WorkflowsParityInventoryTests_WorkflowProtocolRequiresMappingANewUpstreamSkill(t *testing.T) {
	h := &Host{}
	h.Fs = sys.SystemFs()
	h.Process = sys.SystemProcess()
	h.Clock = sys.LiveClock()
	h.Random = sys.LiveRandom()
	h.Env = sys.SystemEnv()
	root, err := wftRoot(h)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = h.Fs.RemoveTree(root)
	}()
	path := nativeJoin(root, "evals/workflows/sources/"+wfPlugin+".json")
	source, err := wfLoad(h, path)
	if err != nil {
		t.Fatal(err)
	}
	files := rulesRows(source, "files")
	files = append(files, cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "path", B: cockpitStr("skills/new-workflow/SKILL.md")}, rt.Tuple2[string, jsonx.Value]{A: "sha", B: cockpitStr(strings.Repeat("a", 40))}, rt.Tuple2[string, jsonx.Value]{A: "size", B: cockpitNum(1)}}))
	if err := h.Fs.WriteText(path, tourPut(source, "files", tourRows(files)).Encode()); err != nil {
		t.Fatal(err)
	}
	if wftCode(h, root, "validate", []string{}) != 2 {
		t.Fatal("assert failed: wftCode(h, root, \"validate\", []string{}) != 2")
	}
}

func Test_WorkflowsParityInventoryTests_WorkflowProtocolRejectsMissingLocalRoutes(t *testing.T) {
	h := &Host{}
	h.Fs = sys.SystemFs()
	h.Process = sys.SystemProcess()
	h.Clock = sys.LiveClock()
	h.Random = sys.LiveRandom()
	h.Env = sys.SystemEnv()
	root, err := wftRoot(h)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = h.Fs.RemoveTree(root)
	}()
	matrix, err := wfLoad(h, nativeJoin(root, "evals/workflows/matrix.json"))
	if err != nil {
		t.Fatal(err)
	}
	var route string
	found := false
	for _, row := range rulesRows(matrix, "entries") {
		routes := cockpitStrings(row, "routes")
		if !(len(routes) == 0) {
			route = routes[0]
			found = true
			break
		}
	}
	if !found {
		route = ""
	}
	if route == "" {
		t.Fatal("assert failed: (route == \"\")")
	}
	v, err := workflowInside(h, root, route)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.Remove(v); err != nil {
		t.Fatal(err)
	}
	if wftCode(h, root, "validate", []string{}) != 2 {
		t.Fatal("assert failed: wftCode(h, root, \"validate\", []string{}) != 2")
	}
}

func Test_WorkflowsParityInventoryTests_WorkflowProtocolRejectsPathsOutsideTheRoot(t *testing.T) {
	h := &Host{}
	h.Fs = sys.SystemFs()
	h.Process = sys.SystemProcess()
	h.Clock = sys.LiveClock()
	h.Random = sys.LiveRandom()
	h.Env = sys.SystemEnv()
	root, err := wftRoot(h)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = h.Fs.RemoveTree(root)
	}()
	result := rt.Try(workflowInside(h, root, "../outside.json"))
	if result.Err == nil {
		t.Fatal("assert failed: result.Err == nil")
	}
	failure, ok := result.Err.(UsageError)
	if !(ok && failure.Message == "unsafe relative path: ../outside.json") {
		t.Fatal("assert failed: !(ok && failure.Message == \"unsafe relative path: ../outside.json\")")
	}
}
