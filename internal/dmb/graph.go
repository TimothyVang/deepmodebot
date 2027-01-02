package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func graphParent(path string) string {
	parts := rt.Split(path, "/")
	_, _ = rt.Pop(&parts)
	return strings.Join(parts, "/")
}

func graphJoin(dir, name string) string {
	if dir == "" || strings.HasPrefix(name, "/") {
		return name
	}
	return dir + "/" + name
}

func graphRustPath(source string, parent, name string, parts []string, crates rt.Map[string, string]) string {
	tail := strings.Join(slices.Clone(parts[1:len(parts)]), "/")
	subject := parts[0]
	switch subject {
	case "self":
		return graphJoin(parent, tail)
	case "super":
		return graphJoin(graphParent(parent), tail)
	case "crate":
		roots := rt.Split(source, "/src/")
		var dir string
		if len(roots) == 1 {
			dir = "src"
		} else {
			dir = graphJoin(roots[0], "src")
		}
		return graphJoin(dir, tail)
	default:
		if found := crates.Lookup(parts[0]); found != nil {
			return graphJoin(*found, tail)
		}
		return rt.Replace(rt.Replace(name, "::", "/"), ".", "/")
	}
}

func graphBase(source, name string, crates rt.Map[string, string]) string {
	parent := graphParent(source)
	parts := rt.Split(name, "::")
	var raw string
	if strings.HasPrefix(name, ".") && !strings.HasPrefix(name, "..") && !strings.HasPrefix(name, "./") {
		dotted := rt.Split(name, ".")
		raw = graphJoin(parent, strings.Join(slices.Clone(dotted[1:len(dotted)]), "/"))
	} else if strings.HasPrefix(name, ".") {
		raw = graphJoin(parent, name)
	} else if len(parts) > 1 {
		raw = graphRustPath(source, parent, name, parts, crates)
	} else if found := crates.Lookup(name); found != nil {
		raw = *found + "/lib.rs"
	} else {
		raw = rt.Replace(name, ".", "/")
	}
	var stack []string
	for _, part := range rt.Split(raw, "/") {
		if part == "" || part == "." {
			continue
		}
		if part == ".." && !(len(stack) == 0) && stack[len(stack)-1] != ".." {
			_, _ = rt.Pop(&stack)
		} else {
			stack = append(stack, part)
		}
	}
	base := strings.Join(stack, "/")
	if strings.HasPrefix(raw, "/") {
		return "/" + base
	}
	return base
}

func graphImport(source, name string, files, crates rt.Map[string, string], edges *rt.Map[string, string]) {
	var suffixes []string
	subject := intelLang(source)
	switch subject {
	case "rust":
		suffixes = []string{"", ".rs", "/mod.rs"}
	case "python":
		suffixes = []string{"", ".py", "/__init__.py"}
	case "typescript", "javascript":
		suffixes = []string{"", ".ts", ".tsx", ".js", ".jsx", "/index.ts", "/index.js"}
	default:
		suffixes = []string{""}
	}
	parts := rt.Split(name, "::")
	for !(len(parts) == 0) {
		base := graphBase(source, strings.Join(parts, "::"), crates)
		for _, suffix := range suffixes {
			target := base + suffix
			if files.Lookup(target) != nil {
				if target != source {
					edges.Insert(target, "import "+name)
				}
				return
			}
		}
		_, _ = rt.Pop(&parts)
	}
}

func graphModules(path, text string, files rt.Map[string, string], rules rt.Map[string, Pattern], edges *rt.Map[string, string]) {
	components := rt.Split(path, "/")
	v, _ := rt.Pop(&components)
	stemParts := rt.Split(v, ".")
	_, _ = rt.Pop(&stemParts)
	stem := strings.Join(stemParts, ".")
	dir := graphParent(path)
	if stem != "mod" && stem != "lib" && stem != "main" {
		dir = graphJoin(dir, stem)
	}
	for _, hit := range captures(rules, "modules", text) {
		name := hit.Groups[1]
		for _, target := range []string{graphJoin(dir, name+".rs"), graphJoin(dir, name+"/mod.rs")} {
			if files.Lookup(target) != nil {
				edges.Insert(target, "module "+name)
				break
			}
		}
	}
}

func graphCrates(paths []string) rt.Map[string, string] {
	var crates rt.Map[string, string]
	for _, path := range paths {
		if strings.HasSuffix(path, "/src/lib.rs") {
			root := graphParent(path)
			dirs := rt.Split(graphParent(root), "/")
			name, _ := rt.Pop(&dirs)
			if !(name == "") {
				crates.Insert(rt.Replace(name, "-", "_"), root)
			}
		}
	}
	return crates
}

func graphPythonImports(path, text string, files, crates rt.Map[string, string], edges *rt.Map[string, string]) {
	for _, line := range rt.Split(text, "\n") {
		clean := rt.Trim(line)
		if !strings.HasPrefix(clean, "from ") {
			continue
		}
		pair := rt.Split(clean, " import ")
		if len(pair) < 2 {
			continue
		}
		words := rt.Fields(pair[0])
		if len(words) < 2 {
			continue
		}
		module := rt.Split(words[1], ".")
		for !(len(module) == 0) && module[len(module)-1] == "" {
			_, _ = rt.Pop(&module)
		}
		prefixValue := strings.Join(module, ".")
		for _, field := range rt.Split(pair[1], ",") {
			name, ok := rt.At(rt.Fields(field), 0)
			if !ok {
				continue
			}
			graphImport(path, prefixValue+"."+name, files, crates, edges)
		}
	}
}

func intelGraph(files rt.Map[string, string]) rt.Map[string, rt.Map[string, string]] {
	var rules rt.Map[string, Pattern]
	rules.Insert("imports", compileRule(`(?:\bfrom\s+|\bimport\s+|\buse\s+|\brequire\s*\(\s*|\bfrom\s*)["']?([.\w/:-]+)`))
	rules.Insert("modules", compileRule(`(?:^|\n)\s*(?:pub\s+)?mod\s+(\w+)\s*;`))
	var paths []string
	for _, path := range files.Keys() {
		paths = append(paths, path)
	}
	rt.Sort(paths)
	crates := graphCrates(paths)
	var graph rt.Map[string, rt.Map[string, string]]
	for _, path2 := range paths {
		var edges rt.Map[string, string]
		lang := intelLang(path2)
		if lang != "markdown" {
			text, ok := files.Get(path2)
			if !ok {
				continue
			}
			if strings.Contains(text, "from") || strings.Contains(text, "use") || strings.Contains(text, "import") || strings.Contains(text, "require") {
				for _, hit := range captures(rules, "imports", text) {
					graphImport(path2, hit.Groups[1], files, crates, &edges)
				}
			}
			if lang == "python" {
				graphPythonImports(path2, text, files, crates, &edges)
			}
			if lang == "rust" && strings.Contains(text, "mod") {
				graphModules(path2, text, files, rules, &edges)
			}
		}
		graph.Insert(path2, edges)
	}
	return graph
}
