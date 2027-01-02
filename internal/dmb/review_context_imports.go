package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

var rvContextJs []string = []string{".js", ".jsx", ".ts", ".tsx", ".mjs", ".cjs"}

func rvContextExt(path string) string {
	file := rt.Split(path, "/")
	name := file[len(file)-1]
	chunks := rt.Split(name, ".")
	if len(chunks) < 2 || len(chunks) == 2 && chunks[0] == "" {
		return ""
	}
	return "." + rt.AsciiLower(chunks[len(chunks)-1])
}

func rvContextSafe(path string) bool {
	if path == "" || len(path) > 240 {
		return false
	}
	ext := rvContextExt(path)
	if !slices.Contains(rvContextJs, ext) && !ciIn([]string{".py", ".go", ".rs", ".java", ".c", ".h", ".cpp", ".hpp", ".cs", ".rb"}, ext) {
		return false
	}
	for _, byteValue := range []byte(path) {
		if !(byteValue >= 65 && byteValue <= 90) && !(byteValue >= 97 && byteValue <= 122) && !(byteValue >= 48 && byteValue <= 57) && byteValue != 95 && byteValue != 43 && byteValue != 46 && byteValue != 45 && byteValue != 47 {
			return false
		}
	}
	for _, part := range rt.Split(path, "/") {
		if part == "" || strings.HasPrefix(part, ".") {
			return false
		}
		lower := rt.AsciiLower(part)
		for _, word := range []string{"secret", "credential", "password", "passwd", "token", "private"} {
			if strings.Contains(lower, word) {
				return false
			}
		}
		for _, word2 := range rt.Split(rt.Replace(rt.Replace(lower, "-", "."), "_", "."), ".") {
			if ciIn([]string{"config", "settings", "auth", "key"}, word2) {
				return false
			}
		}
	}
	return true
}

func rvContextPyImport(dir string, hit Hit, candidates *[]string) {
	root := dir
	end := len(hit.Groups[1])
	for i := 1; i < end; i++ {
		root = graphParent(root)
	}
	moduleName := rt.Replace(rt.Trim(hit.Groups[2]), ".", "/")
	if !(moduleName == "") {
		root = graphJoin(root, moduleName)
	}
	if !(root == "") {
		*candidates = append(*candidates, root+".py")
		*candidates = append(*candidates, graphJoin(root, "__init__.py"))
	}
	for _, name := range rt.Split(mdTrim(rt.Trim(hit.Groups[3]), "()"), ",") {
		if len(*candidates) > 128 {
			break
		}
		alias, _ := rt.At(rt.Fields(name), 0)
		if alias == "" || alias == "*" {
			continue
		}
		*candidates = append(*candidates, graphJoin(root, rt.Replace(alias, ".", "/")+".py"))
	}
}

// Keep one extra candidate so the caller can report the per-file import limit.
func rvContextImports(path, text string) ([]string, bool) {
	dir := graphParent(path)
	var candidates []string
	if strings.HasSuffix(path, ".py") {
		relative := compileRule(`(?:^|\n)\s*from\s+(\.+)([A-Za-z0-9_.]*)\s+import\s+([^\n#]+)`)
		absolute := compileRule(`(?:^|\n)\s*(?:import\s+[A-Za-z_]|from\s+[A-Za-z_])`)
		pos := 0
		for pos < len(text) && len(candidates) <= 128 {
			found := findRule(relative, text, pos)
			if found == nil {
				break
			}
			rvContextPyImport(dir, *found, &candidates)
			pos = found.End
		}
		return candidates, findRule(absolute, text, 0) != nil
	}
	if slices.Contains(rvContextJs, rvContextExt(path)) {
		pattern := compileRule(`(?:\bfrom\s*|\bimport\s*\(|\brequire\s*\(|\bimport\s*)['"](\.{1,2}/[^'"]+)['"]`)
		pos := 0
		for pos < len(text) && len(candidates) <= 128 {
			found := findRule(pattern, text, pos)
			if found == nil {
				break
			}
			root := suggestNormpath(graphJoin(dir, found.Groups[1]))
			candidates = append(candidates, root)
			for _, ext := range rvContextJs {
				candidates = append(candidates, root+ext)
			}
			for _, ext2 := range []string{".js", ".ts", ".jsx", ".tsx"} {
				candidates = append(candidates, graphJoin(root, "index"+ext2))
			}
			pos = found.End
		}
	}
	return candidates, true
}
