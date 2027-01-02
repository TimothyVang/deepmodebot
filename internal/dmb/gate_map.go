package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

var gateSkipDirs []string = []string{".git", ".worktrees", ".scratch", "node_modules", "target", "dist", "build", "__pycache__", ".venv", "venv", ".pytest_cache", ".next", ".lake", ".playwright-mcp", ".turbo", "coverage", ".cache", "out", ".nuxt", ".svelte-kit"}

// Rust Path ordering compares whole components. In particular, a/b precedes a.rs.
func gatePathOrder(a, b string) int {
	i := 0
	for i < len(a) && i < len(b) {
		x := a[i]
		y := b[i]
		if x != y {
			if x == 47 || y != 47 && x < y {
				return -1
			}
			return 1
		}
		i++
	}
	if len(a) < len(b) {
		return -1
	}
	if len(a) > len(b) {
		return 1
	}
	return 0
}

func gateWalkFiles(h *Host, root string, extensions []string) []string {
	stack := []string{""}
	var paths []string
	for !(len(stack) == 0) {
		parent, ok := rt.Pop(&stack)
		if !ok {
			break
		}
		dir := nativeJoin(root, parent)
		v, _ := h.Fs.List(dir)
		for _, entry := range v {
			name := entry.Name
			rel := gateChildPath(parent, name)
			if entry.Kind == sys.KindDir {
				if !slices.Contains(gateSkipDirs, name) {
					stack = append(stack, rel)
				}
			} else if entry.Kind == sys.KindFile {
				ok2 := len(extensions) == 0
				if !ok2 {
					v2, _ := rt.Extension(name)
					ok2 = slices.Contains(extensions, rt.AsciiLower(v2))
				}
				if ok2 {
					paths = append(paths, rel)
				}
			}
		}
	}
	slices.SortStableFunc(paths, gatePathOrder)
	return paths
}

func gateChildPath(parent, name string) string {
	var rel string
	if parent == "" {
		rel = name
	} else {
		rel = parent + "/" + name
	}
	return rel
}

func gateMapSymbol(ext, line string) string {
	trim := rt.Trim(line)
	var prefixes []string
	delimiters := []string{"(", "<", "{", " "}
	switch ext {
	case "py":
		if !strings.HasPrefix(line, "def ") && !strings.HasPrefix(line, "async def ") && !strings.HasPrefix(line, "class ") {
			return ""
		}
		prefixes = []string{"async ", "def ", "class "}
		delimiters = []string{"(", ":"}
	case "rs":
		if !strings.HasPrefix(trim, "pub fn ") && !strings.HasPrefix(trim, "pub async fn ") && !strings.HasPrefix(trim, "async fn ") && !strings.HasPrefix(trim, "fn ") && !strings.HasPrefix(trim, "pub struct ") && !strings.HasPrefix(trim, "pub enum ") {
			return ""
		}
		prefixes = []string{"pub ", "async ", "fn ", "struct ", "enum "}
	case "go":
		if !strings.HasPrefix(line, "func ") && !strings.HasPrefix(line, "type ") {
			return ""
		}
		prefixes = []string{"func ", "type "}
		delimiters = []string{"(", "[", " "}
	case "ts", "tsx", "js", "mjs":
		if !strings.HasPrefix(trim, "export function ") && !strings.HasPrefix(trim, "export async function ") && !strings.HasPrefix(trim, "export class ") && !strings.HasPrefix(trim, "function ") {
			return ""
		}
		prefixes = []string{"export ", "async ", "function ", "class "}
	default:
		return ""
	}
	offset := 0
	for _, part := range prefixes {
		for strings.HasPrefix(trim[offset:len(trim)], part) {
			offset += len(part)
		}
	}
	rest := trim[offset:len(trim)]
	if ext == "go" && strings.HasPrefix(rest, "(") {
		end, ok := rt.Find(rest, ")")
		if !ok {
			return ""
		}
		rest = rt.Trim(rest[end+1 : len(rest)])
	}
	return gateCutAtDelimiter(delimiters, rest)
}

func gateCutAtDelimiter(delimiters []string, rest string) string {
	end2 := len(rest)
	for _, delimiter := range delimiters {
		pos, ok2 := rt.Find(rest, delimiter)
		if !ok2 {
			continue
		}
		if pos < end2 {
			end2 = pos
		}
	}
	return rt.Trim(rest[:end2])
}

type GateMapEntry struct {
	Path    string   `json:"path,required"`
	Bytes   int      `json:"bytes,required"`
	Lines   int      `json:"lines,required"`
	Symbols []string `json:"symbols,required"`
}

type GateMap struct {
	// Keep the engine label used by existing consumers of the gate map schema.
	Engine  string         `json:"engine"`
	Branch  string         `json:"branch,required"`
	Files   int            `json:"files,required"`
	Symbols int            `json:"symbols,required"`
	Entries []GateMapEntry `json:"entries,required"`
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *GateMap) SetDefaults() {
	v.Engine = "rust-parallel"
}

func gateMapEntry(h *Host, root, rel string) GateMapEntry {
	path := nativeJoin(root, rel)
	v, _ := rt.Extension(rel)
	ext := rt.AsciiLower(v)
	bytesValue, err := func() (int, error) {
		v2, err := h.Fs.Stat(path)
		if err != nil {
			return 0, err
		}
		return v2.Len, nil
	}()
	if err != nil {
		switch err.(type) {
		case sys.IoError:
			bytesValue = 0
		}
	}
	var text string
	if bytesValue <= 512000 {
		v3, _ := h.Fs.ReadText(path)
		text = v3
	} else {
		text = ""
	}
	lines := rt.Lines(text)
	var symbols []string
	if ext == "blood" {
		for _, item := range bloodSymbols(text) {
			symbols = append(symbols, item.Name)
			if len(symbols) == 32 {
				break
			}
		}
	} else {
		for _, line := range lines {
			name := gateMapSymbol(ext, line)
			if !(name == "") {
				symbols = append(symbols, name)
			}
			if len(symbols) == 32 {
				break
			}
		}
	}
	return GateMapEntry{Path: rt.Replace(rel, "\\", "/"), Bytes: bytesValue, Lines: len(lines), Symbols: symbols}
}

func gateMapReport(h *Host, root, branch string) GateMap {
	files := gateWalkFiles(h, root, []string{"py", "rs", "blood", "go", "ts", "tsx", "js", "mjs"})
	entries := rt.ParMap(h.Tasks, files, func(path string) GateMapEntry { return gateMapEntry(h, root, path) })
	symbols := 0
	for _, entry := range entries {
		symbols += len(entry.Symbols)
	}
	return GateMap{Branch: branch, Files: len(files), Symbols: symbols, Entries: entries, Engine: "rust-parallel"}
}

func gateMapError(kind sys.IoKind) string {
	if sys.Target() == sys.Windows {
		switch kind {
		case sys.IsDir, sys.Denied:
			return "Access is denied. (os error 5)"
		case sys.Exists:
			return "Cannot create a file when that file already exists. (os error 183)"
		default:
		}
	} else {
		switch kind {
		case sys.IsDir:
			return "Is a directory (os error 21)"
		case sys.Denied:
			return "Permission denied (os error 13)"
		case sys.Exists:
			return "File exists (os error 17)"
		case sys.NotDir:
			return "Not a directory (os error 20)"
		case sys.NotFound:
			return "No such file or directory (os error 2)"
		default:
		}
	}
	return kind.Message()
}

func gateMapWrite(h *Host, path, payload string) bool {
	if result := rt.Try(rt.ParentPathIn(rt.HostFlavor(), path)); result.Err == nil && !(result.Value == "") {
		if err := h.Fs.MakeDirAll(result.Value); err != nil {
			failure := err.(sys.IoError)
			h.Stdio.Eprintln("dmb-gate map: failed to create " + result.Value + ": " + gateMapError(failure.Kind))
			return false
		}
	}
	if err := h.Fs.WriteText(path, payload); err != nil {
		failure := err.(sys.IoError)
		h.Stdio.Eprintln("dmb-gate map: failed to write " + path + ": " + gateMapError(failure.Kind))
		return false
	}
	return true
}

func gateMap(h *Host, args []string) (byte, error) {
	root := "."
	out := ""
	json := false
	i := 0
	for i < len(args) {
		subject := args[i]
		switch subject {
		case "--root":
			i++
			root = args[i]
		case "--out":
			i++
			out = args[i]
		case "--json":
			json = true
		default:
		}
		i++
	}
	resolved, err := realPath(h, root)
	if err != nil {
		resolved = root
	}
	branch := rt.Trim(rt.Or(intelGit(h, resolved, []string{"branch", "--show-current"}), ""))
	report := gateMapReport(h, resolved, branch)
	if json || !(out == "") {
		payload := jsonx.Encode(report)
		if !(out == "") && !gateMapWrite(h, out, payload) {
			return 1, nil
		}
		if json {
			if err := h.Stdio.Write([]byte(payload + "\n")); err != nil {
				return 0, err
			}
			return 0, nil
		}
	}
	var current string
	if branch == "" {
		current = "detached"
	} else {
		current = branch
	}
	if err := h.Stdio.Write([]byte("dmb-gate map: branch=" + current + " files=" + strconv.Itoa(report.Files) + " symbols=" + strconv.Itoa(report.Symbols) + "\n")); err != nil {
		return 0, err
	}
	return 0, nil
}
