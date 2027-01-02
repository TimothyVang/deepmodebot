package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_Structure_StructureMarkdownPreservesHeadingLevelsCodeExclusionsLinksAndFrontmatter(t *testing.T) {
	lines := mdProseLines("# One\n## Inputs ##\n```\n## Hidden\n```\n### Details\nbody\n## Next")
	found := mdSection(lines, "inputs")
	if found == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	if !(len(*found) == 2 && (*found)[0].Number == 6 && (*found)[1].Text == "body") {
		t.Fatal("assert failed: !(len(*found) == 2 && (*found)[0].Number == 6 && (*found)[1].Text == \"body\")")
	}
	if !(mdHasPlaceholder("Name {one job}") && !mdHasPlaceholder("Name `{one job}`")) {
		t.Fatal("assert failed: !(mdHasPlaceholder(\"Name {one job}\") && !mdHasPlaceholder(\"Name `{one job}`\"))")
	}
	if len(mdCodeSpans("`one` `two words` `unclosed")) != 1 {
		t.Fatal("assert failed: len(mdCodeSpans(\"`one` `two words` `unclosed\")) != 1")
	}
	links := mdRelativeLinks("`[unused](path)` [ok](<my doc.md>) [site](https://example.org)")
	if !(len(links) == 1 && links[0] == "my doc.md") {
		t.Fatal("assert failed: !(len(links) == 1 && links[0] == \"my doc.md\")")
	}
	if len(mdRelativeLinks("@docs/README.md")) != 1 {
		t.Fatal("assert failed: len(mdRelativeLinks(\"@docs/README.md\")) != 1")
	}
	if !rt.Equal(mdJoin("docs/notes", "../read%20me.md#intro"), new("docs/read me.md")) {
		t.Fatalf("%s", "assert failed: !rt.Equal(mdJoin(\"docs/notes\", \"../read%20me.md#intro\"), new(\"docs/read me.md\"))")
	}
	if mdJoin("docs", "../../outside") != nil {
		t.Fatal("assert failed: mdJoin(\"docs\", \"../../outside\") != nil")
	}
	text := "\ufeff---\ntitle: 'A # name'\nconsumes: [a.md, \"b.md\"]\n---\n"
	if !rt.Equal(mdField(text, "title"), new("A # name")) {
		t.Fatal("assert failed: !rt.Equal(mdField(text, \"title\"), new(\"A # name\"))")
	}
	if len(mdTypedLinks(text)) != 2 {
		t.Fatal("assert failed: len(mdTypedLinks(text)) != 2")
	}
}

func Test_Structure_StructureInitializationAddsMissingJobsOncePreservingProjectInstructions(t *testing.T) {
	tree := StructureTree{Root: "/repo", Folders: []string{".git", "_archive", "bin", "bin/child", "src", "target"}}
	first := structureWithRows(tree, "Existing rules.\n")
	if first != "Existing rules.\n\n## Where things live\n\n| Folder | Its one job |\n|---|---|\n| `bin/` | {one job} |\n| `src/` | {one job} |\n" {
		t.Fatal("assert failed: first != \"Existing rules.\\n\\n## Where things live\\n\\n| Folder | Its one job |\\n|---|---|\\n| `bin/` | {one job} |\\n| `src/` | {one job} |\\n\"")
	}
	if structureWithRows(tree, first) != first {
		t.Fatal("assert failed: structureWithRows(tree, first) != first")
	}
	if structureOwnLines(`a
<!-- deepmodebot:begin -->
b
<!-- deepmodebot:end -->
c
`) != 2 {
		t.Fatal("assert failed: structureOwnLines(`a\n<!-- deepmodebot:begin -->\nb\n<!-- deepmodebot:end -->\nc\n`) != 2")
	}
	next := StructureTree{Root: "/repo", Folders: []string{"bin", "src", "web"}}
	if !strings.HasSuffix(structureWithRows(next, first+"\n## Other\n"), "| `web/` | {one job} |\n\n## Other\n") {
		t.Fatal("assert failed: !strings.HasSuffix(structureWithRows(next, first + \"\\n## Other\\n\"), \"| `web/` | {one job} |\\n\\n## Other\\n\")")
	}
}

func Test_Structure_StructureDetectsStaleVagueMissingAndDuplicateFolderJobs(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/repo"); err != nil {
		t.Fatal(err)
	}
	var rows []SlopFinding
	tree := StructureTree{Root: "/repo", Folders: []string{"misc", "src", "web"}}
	structureMap(h, tree, "AGENTS.md", `| Folder | Job |
|---|---|
| src/ | code |
| old/ | CODE |
`, &rows)
	if len(rows) != 4 {
		t.Fatal("assert failed: len(rows) != 4")
	}
	if !(rows[0].Rule == "folder-name-vague" && rows[1].Rule == "folder-unlisted") {
		t.Fatal("assert failed: !(rows[0].Rule == \"folder-name-vague\" && rows[1].Rule == \"folder-unlisted\")")
	}
	if !(rows[2].Rule == "folder-map-stale" && rows[3].Rule == "folder-job-duplicate") {
		t.Fatal("assert failed: !(rows[2].Rule == \"folder-map-stale\" && rows[3].Rule == \"folder-job-duplicate\")")
	}
	if structureReport([]SlopFinding{}, true, true) != "{\"findings\":[],\"ok\":true,\"required\":true}\n" {
		t.Fatal("assert failed: structureReport([]SlopFinding{}, true, true) != \"{\\\"findings\\\":[],\\\"ok\\\":true,\\\"required\\\":true}\\n\"")
	}
}

func Test_Structure_StructureWritesCannotLeaveTheRepositoryThroughPolicyPathsOrLinks(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/repo"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll("/outside"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/outside/file", "keep"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.Symlink("/outside/file", "/repo/AGENTS.md"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.Symlink("/outside", "/repo/link"); err != nil {
		t.Fatal(err)
	}
	if rt.TryUnit(structureWrite(h, "/repo", "../outside/file", "bad")).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(structureWrite(h, \"/repo\", \"../outside/file\", \"bad\")).Err == nil")
	}
	if rt.TryUnit(structureWrite(h, "/repo", "AGENTS.md", "bad")).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(structureWrite(h, \"/repo\", \"AGENTS.md\", \"bad\")).Err == nil")
	}
	if rt.TryUnit(structureWrite(h, "/repo", "link/file", "bad")).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(structureWrite(h, \"/repo\", \"link/file\", \"bad\")).Err == nil")
	}
	v, err := h.Fs.ReadText("/outside/file")
	if err != nil {
		t.Fatal(err)
	}
	if v != "keep" {
		t.Fatal("assert failed: v != \"keep\"")
	}
	if err := structureWrite(h, "/repo", "GLOSSARY.md", "terms"); err != nil {
		t.Fatal(err)
	}
	v2, err := h.Fs.ReadText("/repo/GLOSSARY.md")
	if err != nil {
		t.Fatal(err)
	}
	if v2 != "terms" {
		t.Fatal("assert failed: v2 != \"terms\"")
	}
}
