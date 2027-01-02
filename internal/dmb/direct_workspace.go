package dmb

import (
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

// Check each component before descending. A resolved internal link is safe,
// but a broken link must not be treated as a missing directory for writes.
func directValidateComponent(part string, windows bool) error {
	if part == "" || part == "." || part == ".." || windows && (strings.Contains(part, ":") || strings.HasSuffix(part, ".") || strings.HasSuffix(part, " ")) {
		return DbError{Message: "invalid path component"}
	}
	return nil
}

func directFollow(h *Host, cursorPath string, windows bool, prefixValue, start string, hops *int) (string, error) {
	*hops++
	if *hops > 32 {
		return "", DbError{Message: "too many symlink hops"}
	}
	v, err := h.Fs.Resolve(cursorPath)
	if err != nil {
		return "", DbError{Message: "dangling symlink rejected"}
	}
	cursor := stripWinNamespace(v)
	var resolved string
	if windows {
		resolved = rt.Replace(cursor, "\\", "/")
	} else {
		resolved = cursor
	}
	if resolved != prefixValue && !strings.HasPrefix(resolved, start) {
		return "", DbError{Message: "path escapes workspace via symlink"}
	}
	return cursor, nil
}

func directTarget(h *Host, root, raw string) (string, error) {
	v, err := h.Fs.Resolve(root)
	if err != nil {
		return "", DbError{Message: "cannot resolve workspace root"}
	}
	base := stripWinNamespace(v)
	windows := sys.Target() == sys.Windows
	var target string
	if windows {
		target = rt.Replace(raw, "\\", "/")
	} else {
		target = raw
	}
	if strings.Contains(target, "\x00") {
		return "", DbError{Message: "invalid path"}
	}
	absolute := rt.IsAbsolute(target) || strings.HasPrefix(target, "/")
	v3 := rt.HostFlavor()
	var v2 string
	if absolute {
		v2 = target
	} else {
		v2 = nativeJoin(base, target)
	}
	path := rt.NormalizePathIn(v3, v2)
	var prefixValue string
	if windows {
		prefixValue = rt.Replace(base, "\\", "/")
	} else {
		prefixValue = base
	}
	var full string
	if windows {
		full = rt.Replace(path, "\\", "/")
	} else {
		full = path
	}
	return directResolveInside(h, base, windows, prefixValue, full)
}

func directResolveInside(h *Host, base string, windows bool, prefixValue, full string) (string, error) {
	if full == prefixValue {
		return "", DbError{Message: "expected a file"}
	}
	var start string
	if strings.HasSuffix(prefixValue, "/") {
		start = prefixValue
	} else {
		start = prefixValue + "/"
	}
	if !strings.HasPrefix(full, start) {
		return "", DbError{Message: "path escapes workspace root"}
	}
	parts := rt.Split(full[len(start):], "/")
	cursor := base
	hops := 0
	for i := range len(parts) {
		part := parts[i]
		if err := directValidateComponent(part, windows); err != nil {
			return "", err
		}
		cursor = nativeJoin(cursor, part)
		info, err := h.Fs.Lstat(cursor)
		if err != nil {
			if failure, ok := err.(sys.IoError); ok && failure.Kind == sys.NotFound {
				continue
			}
			if failure2, ok2 := err.(sys.IoError); ok2 {
				return "", DbError{Message: gateMapError(failure2.Kind)}
			}
		}
		kind := info.Kind
		if info.Kind == sys.KindSymlink || rt.Try(h.Fs.ReadLink(cursor)).Err == nil {
			v4, err := directFollow(h, cursor, windows, prefixValue, start, &hops)
			if err != nil {
				return "", err
			}
			cursor = v4
			v5, err := h.Fs.Lstat(cursor)
			if err != nil {
				return "", DbError{Message: "cannot inspect target"}
			}
			kind = v5.Kind
		}
		if i+1 == len(parts) {
			if kind != sys.KindFile {
				return "", DbError{Message: "expected a file"}
			}
		} else if kind != sys.KindDir {
			return "", DbError{Message: "expected a directory"}
		}
	}
	return cursor, nil
}

func directFileText(h *Host, path string, limit int) (string, error) {
	bytesValue, err := h.Fs.ReadRegularBoundedNofollow(path, limit)
	if err != nil {
		failure := err.(sys.IoError)
		return "", DbError{Message: gateMapError(failure.Kind)}
	}
	v, err := rt.Text(bytesValue)
	if err != nil {
		return "", DbError{Message: "stream did not contain valid UTF-8"}
	}
	return v, nil
}

func directLines(raw string, input jsonx.Value) string {
	line := 1
	begin := 0
	v, _ := input.Get("start_line")
	start := rt.Or(v.AsInt(), 1)
	v2, _ := input.Get("end_line")
	last := rt.Or(v2.AsInt(), 0)
	for line < start {
		next, ok3 := rt.FindFrom(raw, "\n", begin)
		if !ok3 {
			return ""
		}
		begin = next + 1
		line++
	}
	end := len(raw)
	pos := begin
	for line <= last && pos-begin <= 32768 {
		next, ok3 := rt.FindFrom(raw, "\n", pos)
		if !ok3 {
			break
		}
		if line == last {
			end = next
			break
		}
		pos = next + 1
		line++
	}
	if end-begin <= 32768 {
		return raw[begin:end]
	}
	cut := begin + 32768
	for !rt.CharBoundary(raw, cut) {
		cut--
	}
	return raw[begin:cut] + "\n...[truncated]"
}

func directMatch(h *Host, root string, name, filter string, grep bool, hits *[]string) {
	if !grep {
		if filter == "" || strings.Contains(httpCatalogLower(name), filter) {
			*hits = append(*hits, name)
		}
		return
	}
	safe, err := directTarget(h, root, name)
	if err != nil {
		return
	}
	text, err := directFileText(h, safe, 524288)
	if err != nil {
		return
	}
	index := 0
	for _, line := range rt.Lines(text) {
		index++
		if strings.Contains(line, filter) {
			*hits = append(*hits, name+":"+strconv.Itoa(index)+":"+rt.Trim(line))
			if len(*hits) >= 100 {
				return
			}
		}
	}
}

func directWalk(h *Host, root, rel string, depth int, filter string, grep bool, hits *[]string) {
	if depth >= 32 {
		return
	}
	var dir string
	if rel == "" {
		dir = root
	} else {
		dir = nativeJoin(root, rel)
	}
	v, _ := h.Fs.List(dir)
	for _, entry := range v {
		v3 := len(*hits)
		var v2 int
		if grep {
			v2 = 100
		} else {
			v2 = 200
		}
		if v3 >= v2 {
			return
		}
		path := nativeJoin(dir, entry.Name)
		if entry.Kind == sys.KindSymlink || rt.Try(h.Fs.ReadLink(path)).Err == nil {
			continue
		}
		var name string
		if rel == "" {
			name = entry.Name
		} else {
			name = rel + "/" + entry.Name
		}
		if entry.Kind == sys.KindDir {
			if ciIn([]string{".git", "node_modules", ".venv"}, entry.Name) {
				continue
			}
			directWalk(h, root, name, depth+1, filter, grep, hits)
		} else if entry.Kind == sys.KindFile {
			directMatch(h, root, name, filter, grep, hits)
		}
	}
}

func directSearch(h *Host, root, name string, input jsonx.Value) (string, error) {
	if root == "" {
		return "", DbError{Message: "no workspace attached"}
	}
	filter := streamString(input, []string{"query"})
	if name == "glob" {
		pattern := httpCatalogLower(streamString(input, []string{"pattern"}))
		left := 0
		right := len(pattern)
		for left < right && pattern[left] == 42 {
			left++
		}
		for left < right && pattern[right-1] == 42 {
			right--
		}
		filter = pattern[left:right]
	}
	var hits []string
	directWalk(h, root, "", 0, filter, name == "grep", &hits)
	return strings.Join(hits, "\n"), nil
}

func directWorkspace(h *Host, root, name string, input jsonx.Value) (string, error) {
	if name == "glob" || name == "grep" {
		v, err := directSearch(h, root, name, input)
		if err != nil {
			return "", err
		}
		return v, nil
	}
	if !ciIn([]string{"read_file", "write_file", "edit_file"}, name) {
		return "", DbError{Message: "unknown tool " + name}
	}
	if root == "" {
		return "", DbError{Message: "no workspace directory attached"}
	}
	rel := streamString(input, []string{"path"})
	path, err := directTarget(h, root, rel)
	if err != nil {
		failure := err.(DbError)
		return "", DbError{Message: "path \"" + rel + "\" rejected: " + failure.Message}
	}
	updated := streamString(input, []string{"content"})
	if name == "write_file" {
		parent, err := rt.ParentPathIn(rt.HostFlavor(), path)
		if err != nil {
			return "", DbError{Message: "missing parent"}
		}
		if err := h.Fs.MakeDirAll(parent); err != nil {
			failure := err.(sys.IoError)
			return "", DbError{Message: gateMapError(failure.Kind)}
		}
	} else {
		stat, err := h.Fs.Lstat(path)
		if err != nil {
			failure := err.(sys.IoError)
			return "", DbError{Message: gateMapError(failure.Kind)}
		}
		text, err := directFileText(h, path, stat.Len)
		if err != nil {
			return "", err
		}
		if name == "read_file" {
			return directLines(text, input), nil
		}
		target := streamString(input, []string{"target"})
		var at int
		if target == "" {
			at = 0
		} else {
			v, ok := rt.Find(text, target)
			if !ok {
				return "", DbError{Message: "target text not found in " + rel}
			}
			at = v
		}
		replacement := streamString(input, []string{"replacement"})
		updated = text[:at] + replacement + text[at+len(target):]
	}
	// Replace via a new sibling so writes cannot modify another hard link.
	v2, err := directTarget(h, root, rel)
	if err != nil {
		return "", err
	}
	if v2 != path {
		return "", DbError{Message: "workspace path changed"}
	}
	var mode uint32 = 438
	if result := rt.Try(h.Fs.Lstat(path)); result.Err == nil {
		if result.Value.Kind != sys.KindFile {
			return "", DbError{Message: "expected a file"}
		}
		if sys.Target() != sys.Windows {
			mode = uint32(result.Value.Mode & 511)
		}
	}
	destination, err := boardContained(h, root, path)
	if err != nil {
		return "", err
	}
	if err := boardReplace(h, destination, updated, mode); err != nil {
		failure := err.(sys.IoError)
		return "", DbError{Message: gateMapError(failure.Kind)}
	}
	if name == "write_file" {
		return "OK: wrote " + rel, nil
	}
	return "OK: edited " + rel, nil
}
