package rt

import (
	"path"
	"runtime"
	"strings"
)

// PathFlavor is the set of path rules to apply, which need not be those of this machine.
type PathFlavor int

const (
	Posix PathFlavor = iota
	Windows
)

func (f PathFlavor) String() string {
	if f == Windows {
		return "PathFlavor.Windows"
	}
	return "PathFlavor.Posix"
}

// HostFlavor returns the path rules of this machine.
func HostFlavor() PathFlavor {
	if runtime.GOOS == "windows" {
		return Windows
	}
	return Posix
}

type prefixKind int

const (
	relative prefixKind = iota
	rooted
	driveRelative
	driveAbsolute
	unc
	verbatimDrive
	verbatimUNC
	verbatim
	device
)

// winPrefix describes the volume at the start of a Windows path: p[:end] names it, and
// p[root:] is what follows its separator.
type winPrefix struct {
	kind      prefixKind
	end, root int
	hasRoot   bool
}

func (w winPrefix) literal() bool {
	return w.kind == verbatimDrive || w.kind == verbatimUNC || w.kind == verbatim
}

func (w winPrefix) named() bool { return w.kind != relative && w.kind != rooted }

func isSep(f PathFlavor, literal bool, c byte) bool {
	if f == Posix {
		return c == '/'
	}
	return c == '\\' || c == '/' && !literal
}

func isLetter(c byte) bool { return c|0x20 >= 'a' && c|0x20 <= 'z' }

func parseWinPrefix(p string) winPrefix {
	n := len(p)
	if n == 0 {
		return winPrefix{}
	}
	if isSep(Windows, false, p[0]) {
		if n >= 3 && isSep(Windows, false, p[1]) {
			return parseDoublePrefix(p)
		}
		return winPrefix{rooted, 0, 1, true}
	}
	if n >= 2 && p[1] == ':' && isLetter(p[0]) {
		if n >= 3 && isSep(Windows, false, p[2]) {
			return winPrefix{driveAbsolute, 2, 3, true}
		}
		return winPrefix{driveRelative, 2, 2, false}
	}
	return winPrefix{}
}

func parseDoublePrefix(p string) winPrefix {
	n := len(p)
	// after places the root behind the separator that ends the prefix, if there is one.
	after := func(kind prefixKind, end int) winPrefix {
		return winPrefix{kind, end, min(end+1, n), true}
	}
	isUNC := n >= 7 && strings.EqualFold(p[4:7], "UNC")
	if strings.HasPrefix(p, `\\?\`) {
		switch {
		case n == 4:
			return winPrefix{verbatim, 4, 4, true}
		case n >= 6 && p[5] == ':' && isLetter(p[4]) && (n == 6 || p[6] == '\\'):
			return after(verbatimDrive, 6)
		case n >= 8 && isUNC && p[7] == '\\':
			return parseShare(p, 8, verbatimUNC, true)
		}
		return after(verbatim, untilSep(p, 4, true))
	}
	if p[2] == '.' || p[2] == '?' {
		if n == 3 {
			return winPrefix{device, 3, 3, true}
		}
		if isSep(Windows, false, p[3]) {
			end := untilSep(p, 4, false)
			switch {
			case end == 4:
				return winPrefix{device, 4, 4, true}
			case end == 7 && isUNC && n == 7:
				return winPrefix{device, 7, 7, true}
			case end == 7 && isUNC:
				return parseShare(p, 8, device, false)
			}
			return after(device, end)
		}
	}
	if !isSep(Windows, false, p[2]) {
		return parseShare(p, 2, unc, false)
	}
	return winPrefix{rooted, 0, 1, true}
}

// parseShare reads the server and share names that start at from.
func parseShare(p string, from int, kind prefixKind, literal bool) winPrefix {
	n := len(p)
	server := untilSep(p, from, literal)
	if server == from || server == n {
		return winPrefix{kind, server, server, true}
	}
	if share := untilSep(p, server+1, literal); share > server+1 {
		return winPrefix{kind, share, min(share+1, n), true}
	}
	return winPrefix{kind, server, server + 1, true}
}

func untilSep(p string, i int, literal bool) int {
	for i < len(p) && !isSep(Windows, literal, p[i]) {
		i++
	}
	return i
}

func trimSeps(p string, floor, end int, f PathFlavor, literal bool) int {
	for end > floor && isSep(f, literal, p[end-1]) {
		end--
	}
	return end
}

// IsAbsolute reports whether p starts at a root under the rules of this machine.
func IsAbsolute(p string) bool { return IsAbsoluteIn(HostFlavor(), p) }

// IsAbsoluteIn reports whether p starts at a root under f.
func IsAbsoluteIn(f PathFlavor, p string) bool {
	if f == Posix {
		return strings.HasPrefix(p, "/")
	}
	return parseWinPrefix(p).hasRoot
}

// NormalizePath cleans a slash-separated path by its text alone.
func NormalizePath(p string) string { return path.Clean(p) }

// NormalizePathIn cleans p by its text alone under f.
func NormalizePathIn(f PathFlavor, p string) string {
	if f == Posix {
		return path.Clean(p)
	}
	if p == "" {
		return "."
	}
	w := parseWinPrefix(p)
	if w.literal() || w.kind == device {
		return p
	}
	var parts []string
	up := 0
	for _, s := range strings.FieldsFunc(p[w.root:], func(r rune) bool { return r == '\\' || r == '/' }) {
		switch {
		case s == ".":
		case s != "..":
			parts = append(parts, s)
		case len(parts) > up:
			parts = parts[:len(parts)-1]
		case !w.hasRoot:
			parts = append(parts, s)
			up++
		}
	}
	head := strings.ReplaceAll(p[:w.end], "/", `\`)
	switch {
	case len(parts) == 0 && w.kind == relative:
		return "."
	case w.hasRoot && (len(parts) > 0 || w.root > w.end):
		head += `\`
	}
	return head + strings.Join(parts, `\`)
}

// leaf finds the last component of p and where its parent ends.
func leaf(f PathFlavor, p string) (start, end, parent int, ok bool) {
	var w winPrefix
	if f == Windows {
		w = parseWinPrefix(p)
	}
	end = trimSeps(p, w.root, len(p), f, w.literal())
	if end <= w.root {
		return 0, 0, 0, false
	}
	start = end
	for start > w.root && !isSep(f, w.literal(), p[start-1]) {
		start--
	}
	if start == w.root {
		return start, end, w.root, true
	}
	parent = trimSeps(p, w.root, start-1, f, w.literal())
	if f == Posix && parent == 0 {
		parent = 1
	}
	return start, end, parent, true
}

// ParentPath returns the folder that holds the slash-separated path p.
func ParentPath(p string) (string, error) { return ParentPathIn(Posix, p) }

// ParentPathIn returns the folder that holds p under f.
func ParentPathIn(f PathFlavor, p string) (string, error) {
	_, _, parent, ok := leaf(f, p)
	if !ok {
		return "", NotFound{}
	}
	return p[:parent], nil
}

// FileName returns the last component of the slash-separated path p.
func FileName(p string) (string, error) { return FileNameIn(Posix, p) }

// FileNameIn returns the last component of p under f.
func FileNameIn(f PathFlavor, p string) (string, error) {
	start, end, _, ok := leaf(f, p)
	if !ok || p[start:end] == "." || p[start:end] == ".." {
		return "", NotFound{}
	}
	return p[start:end], nil
}

// Extension returns the text after the last dot of the file name, without the dot. A name that
// only starts with a dot has none.
func Extension(p string) (string, error) {
	name, err := FileName(p)
	if err != nil {
		return "", err
	}
	dot := strings.LastIndexByte(name, '.')
	if dot < 1 {
		return "", NotFound{}
	}
	return name[dot+1:], nil
}

// JoinPath puts child under base with a slash. An absolute child replaces base.
func JoinPath(base, child string) string {
	switch {
	case child == "":
		return base
	case base == "" || child[0] == '/':
		return child
	case strings.HasSuffix(base, "/"):
		return base + child
	}
	return base + "/" + child
}

// JoinPathIn puts child under base by the rules of f.
func JoinPathIn(f PathFlavor, base, child string) string {
	if f == Posix {
		return JoinPath(base, child)
	}
	if child == "" {
		return base
	}
	c := parseWinPrefix(child)
	if base == "" || c.named() {
		return child
	}
	b := parseWinPrefix(base)
	if c.kind == rooted {
		if !b.named() {
			return child
		}
		if b.literal() && child[0] == '/' {
			child = `\` + child[1:]
		}
		return base[:b.end] + child
	}
	if b.kind == driveRelative && len(base) == 2 || isSep(Windows, b.literal(), base[len(base)-1]) {
		return base + child
	}
	return base + `\` + child
}

// SplitPaths splits a PATH-style list under the rules of this machine.
func SplitPaths(list string) []string {
	var out []string
	if HostFlavor() == Posix {
		for p := range strings.SplitSeq(list, ":") {
			if p != "" {
				out = append(out, p)
			}
		}
		return out
	}
	var cur strings.Builder
	quoted := false
	for i := 0; i <= len(list); i++ {
		switch {
		case i == len(list) || list[i] == ';' && !quoted:
			if cur.Len() > 0 {
				out = append(out, cur.String())
				cur.Reset()
			}
		case list[i] == '"':
			quoted = !quoted
		default:
			cur.WriteByte(list[i])
		}
	}
	return out
}

const maxSymlinks = 40

// ResolveWalk follows a path one component at a time, so that the caller can look for links.
type ResolveWalk struct {
	flavor     PathFlavor
	absolute   bool
	prefix     string
	prefixSep  bool
	done, todo []string
	hops       int
}

// StartResolve begins at base, unless p is absolute by itself.
func StartResolve(f PathFlavor, base, p string) ResolveWalk {
	w := ResolveWalk{flavor: f}
	if f == Posix {
		useBase := base != "" && !strings.HasPrefix(p, "/")
		w.push(p, false)
		w.absolute = strings.HasPrefix(p, "/")
		if useBase {
			w.push(base, false)
			w.absolute = strings.HasPrefix(base, "/")
		}
		return w
	}
	pp, bp := parseWinPrefix(p), parseWinPrefix(base)
	w.push(p[pp.root:], pp.literal())
	switch {
	case pp.named():
		w.setVolume(p, pp)
	case pp.kind == rooted:
		w.absolute, w.prefixSep = true, true
		if bp.named() {
			w.prefix = volume(base, bp)
		}
	case base != "":
		w.push(base[bp.root:], bp.literal())
		w.setVolume(base, bp)
	}
	return w
}

func (w *ResolveWalk) setVolume(p string, x winPrefix) {
	w.prefix, w.absolute, w.prefixSep = volume(p, x), x.hasRoot, x.root > x.end
}

func volume(p string, w winPrefix) string {
	if w.literal() || w.kind == device && w.end >= 3 && p[2] == '?' {
		return p[:w.end]
	}
	return strings.ReplaceAll(p[:w.end], "/", `\`)
}

// push puts the components of p in front of those still to visit.
func (w *ResolveWalk) push(p string, literal bool) {
	parts := strings.FieldsFunc(p, func(r rune) bool { return r < 0x80 && isSep(w.flavor, literal, byte(r)) })
	for i := len(parts) - 1; i >= 0; i-- {
		if parts[i] != "." {
			w.todo = append(w.todo, parts[i])
		}
	}
}

// Next returns the next path to test for being a link, or nil at the end.
func (w *ResolveWalk) Next() *string {
	for len(w.todo) > 0 {
		s := w.todo[len(w.todo)-1]
		w.todo = w.todo[:len(w.todo)-1]
		if s == ".." {
			if n := len(w.done); n > 0 && w.done[n-1] != ".." {
				w.done = w.done[:n-1]
			} else if !w.absolute {
				w.done = append(w.done, s)
			}
			continue
		}
		w.done = append(w.done, s)
		return new(w.Path())
	}
	return nil
}

// Link replaces the component that Next just returned by the target of a link. It returns false
// when the path has gone through too many links.
func (w *ResolveWalk) Link(target string) bool {
	if w.hops >= maxSymlinks {
		return false
	}
	w.hops++
	t := winPrefix{}
	if w.flavor == Windows {
		t = parseWinPrefix(target)
	} else if strings.HasPrefix(target, "/") {
		t.kind = rooted
	}
	switch {
	case t.named():
		w.setVolume(target, t)
		w.done = nil
	case t.kind == rooted:
		w.absolute, w.prefixSep = true, w.prefixSep || w.flavor == Windows
		w.done = nil
	case len(w.done) > 0:
		w.done = w.done[:len(w.done)-1]
	}
	w.push(target[t.root:], t.literal())
	return true
}

// Path returns the path resolved so far.
func (w *ResolveWalk) Path() string {
	sep := "/"
	if w.flavor == Windows {
		sep = `\`
	}
	joined := strings.Join(w.done, sep)
	switch {
	case w.absolute && (joined != "" || w.prefix == "" || w.prefixSep):
		return w.prefix + sep + joined
	case joined == "" && w.prefix == "":
		return "."
	}
	return w.prefix + joined
}

// HasPrefix reports whether p starts with a drive, a share or a device of Windows.
func HasPrefix(p string) bool { return parseWinPrefix(p).named() }

// NamesStream reports whether p names an alternate data stream of Windows, as in file.txt:notes.
func NamesStream(p string) bool { return strings.Contains(p[parseWinPrefix(p).end:], ":") }

// FullyQualified reports whether a Windows path means the same file from every drive and folder.
func FullyQualified(p string) bool {
	w := parseWinPrefix(p)
	switch w.kind {
	case driveAbsolute:
		return true
	case unc:
		return namesShare(p, 2, false)
	case verbatimDrive:
		return w.root > w.end
	case verbatimUNC:
		return namesShare(p, 8, true)
	case verbatim:
		return w.end > 4 && (w.end != 7 || !strings.EqualFold(p[4:7], "UNC"))
	case device:
		if w.end > 4 && len(p) >= 7 && strings.EqualFold(p[4:7], "UNC") && (len(p) == 7 || isSep(Windows, false, p[7])) {
			return namesShare(p, 8, false)
		}
		return w.end > 4
	}
	return false
}

// namesShare reports whether a server and the start of a share name follow at from.
func namesShare(p string, from int, literal bool) bool {
	if len(p) <= from {
		return false
	}
	server := untilSep(p, from, literal)
	return server > from && server+1 < len(p) && !isSep(Windows, literal, p[server+1])
}
