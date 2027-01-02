package sys

import (
	"path"
	"slices"
	"strings"
)

// maxLinks is how many symbolic links one path may pass through.
const maxLinks = 40

// memNode is one file, folder or link of a memTree. An open handle keeps its node after a removal.
type memNode struct {
	kind   FileKind
	data   []byte
	target string
	id     int
	mode   uint16
	// modified counts nanoseconds since 1970.
	modified int64
	mtime    int64
}

// memTree holds files in memory. order lists the paths as they were added, which is how List returns them.
// Relative paths start at "." and absolute ones at "/"; each of the two is its own parent.
type memTree struct {
	nodes map[string]*memNode
	order []string
	next  int
}

func newMemTree() *memTree {
	t := &memTree{nodes: map[string]*memNode{}}
	t.add("/", &memNode{kind: KindDir})
	t.add(".", &memNode{kind: KindDir})
	return t
}

func (t *memTree) add(p string, n *memNode) {
	if n.id == 0 {
		t.next++
		n.id = t.next
	}
	if t.nodes[p] == nil {
		t.order = append(t.order, p)
	}
	t.nodes[p] = n
}

func (t *memTree) drop(p string) {
	delete(t.nodes, p)
	if i := slices.Index(t.order, p); i >= 0 {
		t.order = slices.Delete(t.order, i, i+1)
	}
}

func (t *memTree) is(p string, kind FileKind) bool {
	n := t.nodes[p]
	return n != nil && n.kind == kind
}

func isRoot(p string) bool { return p == "/" || p == "." }

func slashed(p string) string { return strings.ReplaceAll(p, `\`, "/") }

func endsIn(p, leaf string) bool { return p == leaf || strings.HasSuffix(p, "/"+leaf) }

func dotLeaf(p string) bool {
	p = strings.TrimRight(slashed(p), "/")
	return endsIn(p, ".") || endsIn(p, "..")
}

func trailingSlash(p string) bool {
	p = slashed(p)
	return strings.HasSuffix(p, "/") && strings.Trim(p, "/") != ""
}

func memParent(p string) string {
	if isRoot(p) {
		return p
	}
	return path.Dir(p)
}

func under(p, dir string) bool {
	switch dir {
	case "/":
		return p != "/" && strings.HasPrefix(p, "/")
	case ".":
		return p != "." && !strings.HasPrefix(p, "/")
	}
	return strings.HasPrefix(p, dir+"/")
}

func checkPath(p string) error {
	if p == "" {
		return IoError{NotFound, p}
	}
	if strings.ContainsRune(p, 0) {
		return IoError{Invalid, p}
	}
	return nil
}

// linkMode says what to do with a link at the end of a path.
type linkMode int

const (
	follow linkMode = iota
	// keepLink follows a final link only when a slash comes after it.
	keepLink
	keepLinkIgnoreSlash
)

// memWalk is a path being resolved: done holds finished parts, queue the ones to come.
type memWalk struct {
	abs   bool
	done  []string
	queue []string
	links int
}

func walkOf(p string) *memWalk {
	p = slashed(p)
	return &memWalk{abs: strings.HasPrefix(p, "/"), queue: strings.Split(p, "/")}
}

func (w *memWalk) path() string {
	p := strings.Join(w.done, "/")
	if w.abs {
		return "/" + p
	}
	if p == "" {
		return "."
	}
	return p
}

// step moves to the next named part and reports whether there was one.
func (w *memWalk) step() bool {
	for len(w.queue) > 0 {
		part := w.queue[0]
		w.queue = w.queue[1:]
		switch part {
		case "", ".":
		case "..":
			if n := len(w.done); n > 0 && w.done[n-1] != ".." {
				w.done = w.done[:n-1]
			} else if !w.abs {
				w.done = append(w.done, "..")
			}
		default:
			w.done = append(w.done, part)
			return true
		}
	}
	return false
}

// last reports whether only slashes and dots are left.
func (w *memWalk) last() bool {
	return !slices.ContainsFunc(w.queue, func(part string) bool { return part != "" && part != "." })
}

func (w *memWalk) expand(target, raw string) error {
	if w.links++; w.links > maxLinks {
		return ErrnoError(eloop, raw)
	}
	target = slashed(target)
	if strings.HasPrefix(target, "/") {
		w.abs, w.done = true, nil
	} else {
		w.done = w.done[:len(w.done)-1]
	}
	w.queue = append(strings.Split(target, "/"), w.queue...)
	return nil
}

// walk resolves raw to the path its node is stored under, whether or not there is one.
func (t *memTree) walk(raw string, mode linkMode) (string, error) {
	if err := checkPath(raw); err != nil {
		return "", err
	}
	w := walkOf(raw)
	for w.step() {
		p := w.path()
		last := w.last()
		n := t.nodes[p]
		switch {
		case n != nil && n.kind == KindSymlink:
			if last && (mode == keepLinkIgnoreSlash || mode == keepLink && len(w.queue) == 0) {
				return p, nil
			}
			if err := w.expand(n.target, raw); err != nil {
				return "", err
			}
		case last:
		case n == nil:
			return "", IoError{NotFound, raw}
		case n.kind != KindDir:
			return "", IoError{NotDir, raw}
		}
	}
	return w.path(), nil
}

func (t *memTree) requireParent(raw, p string) error {
	switch n := t.nodes[memParent(p)]; {
	case n == nil:
		return IoError{NotFound, raw}
	case n.kind != KindDir:
		return IoError{NotDir, raw}
	}
	return nil
}

// stat finds the node of raw itself, not what a final link points to.
func (t *memTree) stat(raw string) (*memNode, string, error) {
	mode := keepLink
	if trailingSlash(raw) {
		mode = follow
	}
	p, err := t.walk(raw, mode)
	if err != nil {
		return nil, "", err
	}
	n := t.nodes[p]
	if n == nil {
		return nil, "", IoError{NotFound, raw}
	}
	if mode == follow && n.kind != KindDir {
		return nil, "", IoError{NotDir, raw}
	}
	return n, p, nil
}

func (t *memTree) exists(raw string) (bool, error) {
	if raw == "" {
		return false, nil
	}
	_, _, err := t.stat(raw)
	if e, ok := err.(IoError); ok {
		if e.Kind == NotFound || e.Kind == NotDir {
			return false, nil
		}
		return false, IoError{e.Kind, raw}
	}
	return true, nil
}

// file finds the regular file raw leads to.
func (t *memTree) file(raw string) (*memNode, error) {
	p, err := t.walk(raw, follow)
	if err != nil {
		return nil, err
	}
	n := t.nodes[p]
	switch {
	case n == nil:
		return nil, IoError{NotFound, raw}
	case n.kind == KindDir:
		return nil, IoError{IsDir, raw}
	case trailingSlash(raw):
		return nil, IoError{NotDir, raw}
	}
	return n, nil
}

func (t *memTree) write(raw string, data []byte) error {
	p, err := t.walk(raw, keepLink)
	if err != nil {
		return err
	}
	if t.is(p, KindDir) {
		return IoError{IsDir, raw}
	}
	if trailingSlash(raw) {
		return IoError{NotDir, raw}
	}
	if err := t.requireParent(raw, p); err != nil {
		return err
	}
	if t.is(p, KindSymlink) {
		t.drop(p)
	}
	mode := uint16(0)
	if old := t.nodes[p]; old != nil {
		mode = old.mode
	}
	t.add(p, &memNode{kind: KindFile, data: slices.Clone(data), mode: mode})
	return nil
}

func (t *memTree) readLink(raw string) (string, error) {
	p, err := t.walk(raw, keepLink)
	if err != nil {
		return "", err
	}
	n := t.nodes[p]
	if n == nil {
		return "", IoError{NotFound, raw}
	}
	if n.kind != KindSymlink {
		return "", IoError{Invalid, raw}
	}
	return n.target, nil
}

func (t *memTree) list(raw string) ([]DirEntry, error) {
	dir, err := t.walk(raw, follow)
	if err != nil {
		return nil, err
	}
	if n := t.nodes[dir]; n == nil {
		return nil, IoError{NotFound, raw}
	} else if n.kind != KindDir {
		return nil, IoError{NotDir, raw}
	}
	var out []DirEntry
	for _, kind := range []FileKind{KindDir, KindFile, KindSymlink} {
		for _, p := range t.order {
			if t.nodes[p].kind == kind && !isRoot(p) && memParent(p) == dir {
				out = append(out, DirEntry{Name: path.Base(p), Kind: kind})
			}
		}
	}
	return out, nil
}

func (t *memTree) createDir(raw string) error {
	p, err := t.walk(raw, keepLinkIgnoreSlash)
	if err != nil {
		return err
	}
	if dotLeaf(raw) || t.nodes[p] != nil {
		return IoError{Exists, raw}
	}
	if err := t.requireParent(raw, p); err != nil {
		return err
	}
	t.add(p, &memNode{kind: KindDir})
	return nil
}

func (t *memTree) makeDirAll(raw string) error {
	if err := checkPath(raw); err != nil {
		return err
	}
	w := walkOf(raw)
	for w.step() {
		p := w.path()
		n := t.nodes[p]
		switch {
		case n == nil:
			if err := t.requireParent(raw, p); err != nil {
				return err
			}
			t.add(p, &memNode{kind: KindDir})
		case n.kind == KindSymlink:
			if w.last() && !endsIn(strings.TrimRight(slashed(raw), "/"), ".") {
				continue
			}
			if err := w.expand(n.target, raw); err != nil {
				return err
			}
		case n.kind != KindDir:
			if len(w.queue) > 0 && (w.queue[0] == "." || w.queue[0] == "..") {
				return IoError{NotDir, raw}
			}
			return IoError{Exists, p}
		}
	}
	return nil
}

func (t *memTree) remove(raw string) error {
	if err := checkPath(raw); err != nil {
		return err
	}
	if dotLeaf(raw) {
		if _, err := t.walk(raw, keepLink); err != nil && !endsIn(strings.TrimRight(slashed(raw), "/"), "..") {
			return err
		}
		return IoError{Invalid, raw}
	}
	p, err := t.walk(raw, keepLink)
	if err != nil {
		return err
	}
	n := t.nodes[p]
	switch {
	case isRoot(p):
		return IoError{IsDir, raw}
	case n == nil:
		return IoError{NotFound, raw}
	case n.kind == KindDir && slices.ContainsFunc(t.order, func(q string) bool { return under(q, p) }):
		return IoError{NotEmpty, raw}
	}
	t.drop(p)
	return nil
}

func (t *memTree) removeTree(raw string) error {
	if dotLeaf(raw) {
		return IoError{Invalid, raw}
	}
	p, err := t.walk(raw, keepLink)
	if e, ok := err.(IoError); ok {
		if e.Kind == NotFound {
			return nil
		}
		return err
	}
	if isRoot(p) {
		return IoError{IsDir, raw}
	}
	dir := t.is(p, KindDir)
	t.order = slices.DeleteFunc(t.order, func(q string) bool {
		gone := q == p || dir && under(q, p)
		if gone {
			delete(t.nodes, q)
		}
		return gone
	})
	return nil
}

func (t *memTree) rename(from, to string) error {
	for _, raw := range []string{from, to} {
		if dotLeaf(raw) {
			return IoError{Invalid, raw}
		}
	}
	src, err := t.walk(from, keepLink)
	if err != nil {
		return err
	}
	dst, err := t.walk(to, keepLink)
	if err != nil {
		return err
	}
	if t.is(src, KindDir) {
		return t.renameDir(from, to, src, dst)
	}
	if err := t.requireParent(to, dst); err != nil {
		return err
	}
	n, old := t.nodes[src], t.nodes[dst]
	switch {
	case t.is(dst, KindDir) && n != nil:
		return IoError{IsDir, to}
	case old == nil && trailingSlash(to):
		return IoError{NotDir, to}
	case n == nil:
		return IoError{NotFound, from}
	case old == n:
		return nil
	case trailingSlash(to):
		return IoError{NotDir, to}
	}
	t.drop(src)
	if old != nil && old.kind != n.kind {
		t.drop(dst)
	}
	t.add(dst, n)
	return nil
}

func (t *memTree) renameDir(from, to, src, dst string) error {
	switch {
	case isRoot(src) || isRoot(dst):
		return IoError{Invalid, from}
	case src == dst:
		return nil
	case under(dst, src):
		return IoError{Invalid, to}
	}
	if err := t.requireParent(to, dst); err != nil {
		return err
	}
	if old := t.nodes[dst]; old != nil {
		if old.kind != KindDir {
			return IoError{NotDir, to}
		}
		if slices.ContainsFunc(t.order, func(p string) bool { return under(p, dst) }) {
			return IoError{NotEmpty, to}
		}
		t.drop(dst)
	}
	for _, p := range slices.Clone(t.order) {
		if p == src || under(p, src) {
			n := t.nodes[p]
			t.drop(p)
			t.add(dst+p[len(src):], n)
		}
	}
	return nil
}

func (t *memTree) symlink(target, raw string) error {
	if target == "" || raw == "" {
		return IoError{NotFound, raw}
	}
	if hasNUL(target) {
		return IoError{Invalid, raw}
	}
	p, err := t.walk(raw, keepLink)
	if err != nil {
		return err
	}
	if trailingSlash(raw) && !t.is(p, KindDir) {
		return IoError{NotDir, raw}
	}
	if dotLeaf(raw) || t.nodes[p] != nil {
		return IoError{Exists, raw}
	}
	if err := t.requireParent(raw, p); err != nil {
		return err
	}
	t.add(p, &memNode{kind: KindSymlink, target: target})
	return nil
}

// link gives the file at from a second name.
func (t *memTree) link(from, to string) error {
	if from == "" {
		return IoError{NotFound, from}
	}
	if to == "" {
		return IoError{NotFound, to}
	}
	src, err := t.walk(from, keepLink)
	if err != nil {
		return err
	}
	n := t.nodes[src]
	switch {
	case n == nil:
		return IoError{NotFound, from}
	case n.kind == KindDir:
		return IoError{NotPermitted, from}
	case trailingSlash(to):
		return IoError{NotDir, to}
	}
	dst, err := t.walk(to, keepLink)
	if err != nil {
		return err
	}
	if dotLeaf(to) || t.nodes[dst] != nil {
		return IoError{Exists, to}
	}
	if err := t.requireParent(to, dst); err != nil {
		return err
	}
	t.add(dst, n)
	return nil
}

// resolve follows every link of raw. The end of the path need not exist.
func (t *memTree) resolve(raw string) (string, error) {
	if err := checkPath(raw); err != nil {
		return "", err
	}
	w := walkOf(raw)
	needDir := trailingSlash(raw) || endsIn(slashed(raw), ".")
	missing := false
	for w.step() {
		p := w.path()
		if missing {
			if w.goesUp() {
				return "", IoError{NotFound, raw}
			}
			continue
		}
		if t.is(memParent(p), KindFile) {
			return "", IoError{NotDir, raw}
		}
		n := t.nodes[p]
		switch {
		case n != nil && n.kind == KindSymlink:
			if hasNUL(n.target) {
				return "", IoError{Invalid, raw}
			}
			needDir = needDir || w.last() && trailingSlash(n.target)
			if err := w.expand(n.target, raw); err != nil {
				return "", err
			}
		case w.last():
		case n == nil:
			if w.goesUp() {
				return "", IoError{NotFound, raw}
			}
			missing = true
		case n.kind == KindFile:
			return "", IoError{NotDir, raw}
		}
	}
	if p := w.path(); !needDir || missing || !t.is(p, KindFile) {
		return p, nil
	}
	return "", IoError{NotDir, raw}
}

// goesUp reports whether the next part is "..".
func (w *memWalk) goesUp() bool {
	for _, part := range w.queue {
		if part != "" && part != "." {
			return part == ".."
		}
	}
	return false
}

// open finds or makes the node that raw names for how.
func (t *memTree) open(raw string, how OpenHow) (*memNode, string, error) {
	p, err := t.walk(raw, keepLinkIgnoreSlash)
	if err != nil {
		return nil, "", err
	}
	if t.is(p, KindSymlink) {
		if how.createsNew() {
			return nil, "", IoError{Exists, raw}
		}
		if how.noFollow() {
			return nil, "", IoError{Invalid, raw}
		}
		if p, err = t.walk(raw, follow); err != nil {
			return nil, "", err
		}
	}
	n := t.nodes[p]
	dir := n != nil && n.kind == KindDir
	switch {
	case n != nil && !dir && trailingSlash(raw):
		return nil, "", IoError{NotDir, raw}
	case n != nil && how.createsNew():
		return nil, "", IoError{Exists, raw}
	case dir && !how.readsOnly():
		return nil, "", IoError{IsDir, raw}
	case n == nil && !how.creates():
		return nil, "", IoError{NotFound, raw}
	case n == nil && trailingSlash(raw):
		return nil, "", IoError{NotDir, raw}
	case n == nil:
		if err := t.write(p, nil); err != nil {
			return nil, "", err
		}
		n = t.nodes[p]
	case how == OpenTruncate || how == OpenReadWriteCreateTrunc:
		n.data = nil
	}
	return n, p, nil
}

func (t *memTree) names(n *memNode) int {
	count := 0
	for _, other := range t.nodes {
		if other == n {
			count++
		}
	}
	return count
}
