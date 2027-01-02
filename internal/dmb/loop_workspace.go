package dmb

import (
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

var loopCacheParts []string = []string{"__pycache__", ".pytest_cache", ".mypy_cache", ".ruff_cache"}

var loopSlopSkipDirs []string = []string{".git", ".scratch", ".worktrees", "node_modules", ".venv", "venv", "dist", "build", "target", "vendor"}

var loopGuardrailConfigs []string = []string{"package.blood", "native/blood/package.blood", "ruff.toml", ".ruff.toml", "mypy.ini", ".mypy.ini", "pyrightconfig.json", "pytest.ini", ".pytest.ini", "conftest.py", "setup.cfg", "tox.ini", ".flake8", ".coveragerc", ".pylintrc", "pylintrc", ".bandit", "tsconfig.json", "tsconfig.base.json", "biome.json", "biome.jsonc", ".eslintrc", ".eslintrc.json", ".eslintrc.js", ".eslintrc.cjs", ".eslintrc.yml", ".eslintrc.yaml", "eslint.config.js", "eslint.config.mjs", "eslint.config.cjs", "eslint.config.ts", "eslint.config.mts", "eslint.config.cts", "vitest.config.ts", "vitest.config.mts", "vitest.config.js", "vitest.config.mjs", "jest.config.js", "jest.config.cjs", "jest.config.mjs", "jest.config.ts", ".pre-commit-config.yaml", "lefthook.yml", ".husky", ".githooks", ".golangci.yml", ".golangci.yaml", "clippy.toml", ".clippy.toml"}

var loopPyprojectGuardrailTools []string = []string{"ruff", "mypy", "pyright", "pytest", "coverage", "flake8", "pylint", "bandit"}

var loopPackageJSONGuardrailKeys []string = []string{"scripts", "eslintConfig", "jest", "biome", "prettier", "stylelint", "lint-staged", "husky"}

func loopVisitDir(h *Host, dir, root string, visited *rt.Set[string]) bool {
	actual, err := realPath(h, dir)
	if err != nil {
		return false
	}
	v, _ := inside(h, actual, root)
	if !v {
		return false
	}
	key := loopNormcaseKey(actual)
	if visited.Has(key) {
		return false
	}
	visited.Insert(key)
	return true
}

func loopListDir(h *Host, dir, parent string, ignored rt.Set[string], follow bool, skipNames rt.Set[string], out *[]string) []string {
	var subdirs []string
	v, _ := h.Fs.List(dir)
	for _, entry := range v {
		name := entry.Name
		var path string
		if parent == "" {
			path = name
		} else {
			path = parent + "/" + name
		}
		norm := rt.Replace(path, "\\", "/")
		if ignored.Has(loopNormcaseKey(norm)) {
			continue
		}
		full := nativeJoin(dir, name)
		info, err := h.Fs.Lstat(full)
		if err != nil {
			continue
		}
		link := info.Kind == sys.KindSymlink
		if info.Kind == sys.KindDir || link && follow && wsIsDir(h, full) {
			if name == ".git" || slices.Contains(loopCacheParts, name) || skipNames.Has(name) {
				continue
			}
			if link {
				*out = append(*out, norm)
			}
			subdirs = append(subdirs, path)
		} else {
			*out = append(*out, norm)
		}
	}
	rt.Sort(subdirs)
	return subdirs
}

func loopWalkFiles(h *Host, root, rel string, skip rt.Set[string], follow bool, skipNames rt.Set[string]) []string {
	var ignored rt.Set[string]
	for _, key := range skip.Items() {
		ignored.Insert(loopNormcaseKey(key))
	}
	var first string
	if rel == "." {
		first = ""
	} else {
		first = rel
	}
	if !wsIsDir(h, nativeJoin(root, first)) {
		if ignored.Has(loopNormcaseKey(rel)) {
			return []string{}
		}
		return []string{rt.Replace(rel, "\\", "/")}
	}
	var out []string
	var visited rt.Set[string]
	stack := []string{first}
	for !(len(stack) == 0) {
		parent, ok := rt.Pop(&stack)
		if !ok {
			break
		}
		dir := nativeJoin(root, parent)
		if follow && !loopVisitDir(h, dir, root, &visited) {
			continue
		}
		subdirs := loopListDir(h, dir, parent, ignored, follow, skipNames, &out)
		for !(len(subdirs) == 0) {
			v, ok2 := rt.Pop(&subdirs)
			if !ok2 {
				break
			}
			stack = append(stack, v)
		}
	}
	rt.Sort(out)
	return out
}

func loopLoadPyprojectTools(text string) rt.Map[string, []string] {
	var tools rt.Map[string, []string]
	rule := compileRule(`^\s*\[tool\.([A-Za-z0-9_-]+)`)
	current := ""
	for _, line := range rt.Lines(text) {
		value := rt.Trim(line)
		if found := findRule(rule, line, 0); found != nil {
			current = found.Groups[1]
		} else if strings.HasPrefix(value, "[") {
			current = ""
		}
		if current == "" || value == "" || strings.HasPrefix(value, "#") {
			continue
		}
		rows, _ := tools.GetClone(current)
		rows = append(rows, value)
		tools.Insert(current, rows)
	}
	return tools
}

func loopConfigDigest(h *Host, path string, python bool) *string {
	meta, err := h.Fs.Lstat(path)
	if err != nil {
		return nil
	}
	if meta.Kind != sys.KindFile {
		return nil
	}
	text, err := h.Fs.ReadText(path)
	if err != nil {
		return nil
	}
	var fields rt.Map[string, jsonx.Value]
	if python {
		tools := loopLoadPyprojectTools(text)
		for _, key := range loopPyprojectGuardrailTools {
			rows, ok := tools.GetClone(key)
			if !ok {
				continue
			}
			v, err := jsonx.Parse(jsonx.Encode(rows))
			if err != nil {
				v = jsonx.Value{}
			}
			fields.Insert(key, v)
		}
	} else {
		pkg, err := jsonx.Parse(text)
		if err != nil {
			return nil
		}
		for _, key := range loopPackageJSONGuardrailKeys {
			value, ok := pkg.Get(key)
			if !ok {
				continue
			}
			fields.Insert(key, value)
		}
	}
	if fields.Len() == 0 {
		return nil
	}
	return new(hex.EncodeToString(rt.SHA256([]byte(orderedJSON(rulesObj(fields))))))
}

func loopDiscoverGuardrailConfigs(h *Host, root string) []string {
	var found []string
	var seen rt.Set[string]
	for _, name := range loopGuardrailConfigs {
		if _, err := h.Fs.Lstat(nativeJoin(root, name)); err != nil {
			continue
		}
		key := loopNormcaseKey(name)
		if seen.Has(key) {
			continue
		}
		seen.Insert(key)
		found = append(found, name)
	}
	rt.Sort(found)
	return found
}

func loopGuardrailState(h *Host, root string, skip rt.Set[string]) rt.Map[string, string] {
	var names rt.Set[string]
	for _, cfg := range loopGuardrailConfigs {
		names.Insert(loopNormcaseKey(cfg))
	}
	var ignore rt.Set[string]
	for _, dir := range loopSlopSkipDirs {
		ignore.Insert(dir)
	}
	var state rt.Map[string, string]
	for _, rel := range loopWalkFiles(h, root, ".", skip, false, ignore) {
		base := loopNormcaseKey(structureLeaf(rel))
		path := nativeJoin(root, rel)
		if names.Has(base) {
			v, _ := inside(h, path, root)
			if !v || !fileExists(h, path) {
				continue
			}
			bytesValue, err := h.Fs.Read(path)
			if err != nil {
				continue
			}
			state.Insert(rel, hex.EncodeToString(rt.SHA256(bytesValue)))
		} else if base == "pyproject.toml" || base == "package.json" {
			python := base == "pyproject.toml"
			found := loopConfigDigest(h, path, python)
			if found == nil {
				continue
			}
			var suffix string
			if python {
				suffix = "pyproject-tools"
			} else {
				suffix = "package-json"
			}
			state.Insert(rel+"#"+suffix, *found)
		}
	}
	return state
}

func loopPushPath(paths *[]string, seen *rt.Set[string], rel string) {
	key := loopNormcaseKey(rel)
	if !seen.Has(key) {
		seen.Insert(key)
		*paths = append(*paths, rel)
	}
}

func loopProtectEntry(h *Host, entry string, root, goalLabel string) (string, error) {
	absent := strings.HasPrefix(entry, "absent:")
	var name string
	if absent {
		name = entry[7:]
	} else {
		name = entry
	}
	full := wsAbsolute(h, nativeJoin(root, name))
	found := loopRelInsideRoot(h, full, root)
	if found == nil {
		return "", DbError{Message: goalLabel + ": protect path " + simDebug(name) + " must be inside the project root and not the root"}
	}
	exists := rt.Try(h.Fs.Lstat(full)).Err == nil
	if absent && exists {
		return "", DbError{Message: goalLabel + ": protect path " + simDebug(name) + " exists; drop its `absent:` prefix"}
	}
	if !absent && !exists {
		return "", DbError{Message: goalLabel + ": protect path " + simDebug(name) + " does not exist (write `absent:" + name + "` for a path that must stay absent)"}
	}
	return *found, nil
}

func loopProtectedPaths(h *Host, fields rt.Map[string, string], root, goalLabel string) ([]string, error) {
	raw, _ := fields.Get("protect")
	none := rt.AsciiLower(rt.Trim(raw)) == "none"
	configs, err := loopParseBoolField(fields, "protect_configs", !none, goalLabel)
	if err != nil {
		return nil, err
	}
	var paths []string
	var seen rt.Set[string]
	if !none {
		v, err := loopShlexSplit(raw)
		if err != nil {
			return nil, err
		}
		for _, entry := range v {
			v2, err := loopProtectEntry(h, entry, root, goalLabel)
			if err != nil {
				return nil, err
			}
			loopPushPath(&paths, &seen, v2)
		}
	}
	v2, _ := fields.Get("manifest")
	manifest := rt.Trim(v2)
	if !(manifest == "") {
		rel, _, err := loopLoadManifest(h, manifest, root, goalLabel)
		if err != nil {
			return nil, err
		}
		loopPushPath(&paths, &seen, rel)
	}
	refs, _ := fields.Get("reward_references")
	if !(rt.Trim(refs) == "") {
		v3, err := loopShlexSplit(refs)
		if err != nil {
			return nil, err
		}
		for _, entry := range v3 {
			full := wsAbsolute(h, nativeJoin(root, entry))
			reason := goalLabel + ": reward_references path " + simDebug(entry) + " must be an existing file inside root"
			found := loopRelInsideRoot(h, full, root)
			if found == nil {
				return nil, DbError{Message: reason}
			}
			ok4 := !fileExists(h, full)
			if !ok4 {
				v4, _ := inside(h, full, root)
				ok4 = !v4
			}
			if ok4 {
				return nil, DbError{Message: reason}
			}
			loopPushPath(&paths, &seen, *found)
		}
	}
	if configs {
		for _, cfg := range loopDiscoverGuardrailConfigs(h, root) {
			loopPushPath(&paths, &seen, cfg)
		}
	}
	return paths, nil
}

func loopProtectDigest(h *Host, root string, paths []string) rt.Map[string, string] {
	var digests rt.Map[string, string]
	var empty rt.Set[string]
	for _, path := range paths {
		files := loopWalkFiles(h, root, path, empty, true, empty)
		files = append(files, path)
		for _, rel := range files {
			if digests.Has(rel) {
				continue
			}
			full := nativeJoin(root, rel)
			entry := ""
			if cqSymlink(h, full) {
				target, _ := h.Fs.ReadLink(full)
				entry += ("link:" + target + "\x00")
			}
			v, _ := inside(h, full, root)
			if !v {
				entry += "missing"
			} else if fileExists(h, full) {
				digest := boardDigest(h, full)
				if len(digest) == 64 {
					entry += digest
				}
			} else if !wsIsDir(h, full) {
				entry += "missing"
			}
			digests.Insert(rel, entry)
		}
	}
	return digests
}

func loopWorkspaceState(h *Host, root string, skip rt.Set[string]) string {
	hash := sha256.New()
	for _, rel := range loopWalkFiles(h, root, ".", skip, false, rt.Set[string]{}) {
		full := nativeJoin(root, rel)
		info, err := h.Fs.Lstat(full)
		if err != nil {
			continue
		}
		entry := ""
		if info.Kind == sys.KindSymlink {
			target, _ := h.Fs.ReadLink(full)
			entry = "link:" + target
		} else if info.Len > 16777216 {
			mtime := max(info.Modified.Ns, 0)
			entry = strconv.Itoa(info.Len) + "\x00" + strconv.FormatInt(mtime, 10)
		} else if info.Kind == sys.KindFile {
			entry = boardDigest(h, full)
			if len(entry) != 64 {
				continue
			}
		} else {
			continue
		}
		hash.Write([]byte(rel + "\x00" + entry + "\x00"))
	}
	return hex.EncodeToString(hash.Sum(nil))
}

func loopChangedKeys(a, b rt.Map[string, string]) []string {
	var changed rt.Set[string]
	arenaChanged(a, b, &changed)
	return slopUnique(changed)
}

// Resolve only ordinary descendants of the selected project. In particular,
// a linked protected file must never redirect cleanup to its target's parent.
func loopCachePath(h *Host, root, rel string) *string {
	if rel == "" || strings.Contains(rel, "\\") || strings.Contains(rel, ":") || strings.Contains(rel, "\x00") {
		return nil
	}
	path := root
	for _, part := range rt.Split(rel, "/") {
		if part == "" || part == "." || part == ".." || strings.HasSuffix(part, " ") || strings.HasSuffix(part, ".") {
			return nil
		}
		path = nativeJoin(path, part)
		if cqSymlink(h, path) {
			return nil
		}
	}
	actual, err := realPath(h, path)
	if err != nil {
		return nil
	}
	ok := sameWorkspace(actual, root) || !sameWorkspace(actual, path)
	if !ok {
		v, _ := inside(h, actual, root)
		ok = !v
	}
	if ok {
		return nil
	}
	return new(actual)
}

func loopCacheUnlinked(h *Host, dir string) bool {
	stack := []string{dir}
	for !(len(stack) == 0) {
		path, ok := rt.Pop(&stack)
		if !ok {
			break
		}
		entries, err := h.Fs.List(path)
		if err != nil {
			return false
		}
		for _, entry := range entries {
			child := nativeJoin(path, entry.Name)
			info, err := h.Fs.Lstat(child)
			if err != nil {
				return false
			}
			if info.Kind == sys.KindDir {
				stack = append(stack, child)
			} else if info.Kind != sys.KindFile {
				return false
			}
		}
	}
	return true
}

func loopRemoveCache(h *Host, root, rel string) {
	if !slices.Contains(loopCacheParts, structureLeaf(rel)) {
		return
	}
	found := loopCachePath(h, root, rel)
	if found == nil {
		return
	}
	info, err := h.Fs.Lstat(*found)
	if err != nil {
		return
	}
	if info.Kind != sys.KindDir || !loopCacheUnlinked(h, *found) {
		return
	}
	found2 := loopCachePath(h, root, rel)
	if found2 == nil {
		return
	}
	if sameWorkspace(*found2, *found) {
		_ = h.Fs.RemoveTree(*found2)
	}
}

func loopClearCacheTree(h *Host, project, rel string) {
	stack := []string{rel}
	for !(len(stack) == 0) {
		prefixValue, ok := rt.Pop(&stack)
		if !ok {
			break
		}
		found := loopCachePath(h, project, prefixValue)
		if found == nil {
			continue
		}
		v, _ := h.Fs.List(*found)
		for _, entry := range v {
			if entry.Kind != sys.KindDir {
				continue
			}
			child := prefixValue + "/" + entry.Name
			if slices.Contains(loopCacheParts, entry.Name) {
				loopRemoveCache(h, project, child)
			} else {
				stack = append(stack, child)
			}
		}
	}
}

func loopClearCaches(h *Host, root string, protect []string) {
	if rt.Trim(root) == "" || cqSymlink(h, root) {
		return
	}
	project, err := realPath(h, root)
	if err != nil {
		return
	}
	parentDir, err := rt.ParentPathIn(rt.HostFlavor(), project)
	if err != nil {
		return
	}
	if !wsIsDir(h, project) || parentDir == "" || sameWorkspace(project, parentDir) {
		return
	}
	for _, rel := range protect {
		found := loopCachePath(h, project, rel)
		if found == nil {
			continue
		}
		if !wsIsDir(h, *found) {
			parent := graphParent(rel)
			for _, name := range loopCacheParts {
				var cache string
				if parent == "" {
					cache = name
				} else {
					cache = parent + "/" + name
				}
				loopRemoveCache(h, project, cache)
			}
			continue
		}
		loopClearCacheTree(h, project, rel)
	}
}
