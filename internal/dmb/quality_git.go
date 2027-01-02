package dmb

import (
	"encoding/hex"
	"math"
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func cqIsGit(h *Host, root string) bool {
	v, _ := h.Fs.Exists(nativeJoin(root, ".git"))
	return v || boardGit(h, root, []string{"rev-parse", "--is-inside-work-tree"}) != nil
}

func cqBase(h *Host, root string, base *string) *string {
	if base != nil && !(rt.Trim(*base) == "") {
		return new(*base)
	}
	status := rt.Or(boardGit(h, root, []string{"status", "--porcelain"}), "")
	if !(rt.Trim(status) == "") && boardGit(h, root, []string{"rev-parse", "--verify", "HEAD"}) != nil {
		return new("HEAD")
	}
	for _, branch := range []string{"origin/HEAD", "origin/main", "origin/master", "main", "master"} {
		id := rt.Trim(rt.Or(boardGit(h, root, []string{"merge-base", "HEAD", branch}), ""))
		if !(id == "") {
			return new(id)
		}
	}
	previous := rt.Trim(rt.Or(boardGit(h, root, []string{"rev-parse", "--verify", "HEAD~1"}), ""))
	if previous == "" {
		return nil
	}
	return new(previous)
}

func cqNulPaths(h *Host, root string, args []string, paths *rt.Set[string]) {
	found := boardGit(h, root, args)
	if found == nil {
		return
	}
	for _, entry := range rt.Split(*found, "\x00") {
		path := mdTrim(entry, "\r\n")
		if !(path == "") && cqAnalyzable(path, 0) {
			paths.Insert(path)
		}
	}
}

func cqChanged(h *Host, root string, base *string, staged bool, explicit []string) []string {
	var paths rt.Set[string]
	if !(len(explicit) == 0) {
		for _, file := range explicit {
			path := rt.Replace(rt.Trim(file), "\\", "/")
			i := 0
			for strings.HasPrefix(path[i:len(path)], "./") {
				i += 2
			}
			if i < len(path) {
				paths.Insert(path[i:len(path)])
			}
		}
	} else if staged {
		cqNulPaths(h, root, []string{"diff", "--cached", "--name-only", "-z"}, &paths)
	} else {
		if base != nil && !strings.HasPrefix(*base, "-") {
			cqNulPaths(h, root, []string{"diff", "--name-only", "-z", *base}, &paths)
		}
		cqNulPaths(h, root, []string{"ls-files", "--others", "--exclude-standard", "-z"}, &paths)
	}
	return slopUnique(paths)
}

func cqDiffPaths(h *Host, root string, base *string, staged bool, explicit []string, includeTests bool) []string {
	changed := cqChanged(h, root, base, staged, explicit)
	if includeTests {
		return changed
	}
	var files []string
	for _, path := range changed {
		if !cqTestPath(path) {
			files = append(files, path)
		}
	}
	return files
}

// Missing names are echoed verbatim by Git and may contain spaces. Only
// object headers have a hex id followed by a type and a decimal byte count.
func cqBlobHeader(line string) *rt.Tuple2[bool, int] {
	fields := rt.Split(rt.Trim(line), " ")
	if len(fields) != 3 || fields[0] == "" {
		return nil
	}
	for _, c := range []byte(fields[0]) {
		if rt.HexNibble(c) == nil {
			return nil
		}
	}
	size, err := rt.ParseCount(fields[2])
	if err != nil {
		return nil
	}
	if size == math.MaxInt {
		return nil
	}
	return new(rt.Tuple2[bool, int]{A: fields[1] == "blob" && size <= cqMaxBytes, B: size})
}

// Write just one request at a time. This prevents a full stdout pipe from
// blocking the next write and keeps oversized blobs out of the source buffer.
func cqBatchRead(child *sys.Child, spec string) (*string, error) {
	if err := child.WriteAll([]byte(spec + "\n")); err != nil {
		return nil, err
	}
	chunk := []byte(nil)
	pos := 0
	for {
		n, err := child.ReadStdout(&chunk)
		if err != nil {
			return nil, err
		}
		if n == 0 {
			return nil, sys.IoError{Kind: sys.Invalid, Path: "git cat-file"}
		}
		pos = rt.FindByte(chunk, pos, len(chunk), 10)
		if pos < len(chunk) {
			break
		}
	}
	header := rt.Lossy(chunk[:pos])
	found := cqBlobHeader(header)
	if found == nil {
		return nil, nil
	}
	content := []byte(nil)
	left := found.B + 1
	pos++
	for {
		n2 := len(chunk) - pos
		if n2 > left {
			return nil, sys.IoError{Kind: sys.Invalid, Path: "git cat-file"}
		}
		if found.A {
			var end int
			if n2 == left {
				end = len(chunk) - 1
			} else {
				end = len(chunk)
			}
			content = append(content, chunk[pos:end]...)
		}
		left -= n2
		if left == 0 {
			break
		}
		chunk = chunk[:0]
		pos = 0
		v, err := child.ReadStdout(&chunk)
		if err != nil {
			return nil, err
		}
		if v == 0 {
			return nil, sys.IoError{Kind: sys.Invalid, Path: "git cat-file"}
		}
	}
	if found.A {
		return new(rt.Lossy(content)), nil
	}
	return nil, nil
}

func cqArtifact(rel string) bool {
	lower := rt.AsciiLower(rel)
	for _, suffix := range []string{".min.js", ".min.mjs", ".min.cjs", ".bundle.js", ".js.map"} {
		if strings.HasSuffix(lower, suffix) {
			return true
		}
	}
	return false
}

func cqBatch(h *Host, root, reference string, files []string, blobs *[]*string) {
	cmd := sys.NewCommand("git")
	cmd.Args = []string{"-C", root, "cat-file", "--batch"}
	opts := sys.SpawnOptions{Stdin: sys.StdinPipe, Stdout: sys.Capture, Stderr: sys.Capture, OwnGroup: true, ResetSigpipe: true}
	child, err := h.Process.Spawn(cmd, opts)
	if err != nil {
		return
	}
	for _, path := range files {
		if cqArtifact(path) {
			*blobs = append(*blobs, nil)
			continue
		}
		if strings.Contains(path, "\r") || strings.Contains(path, "\n") {
			break
		}
		data, err := cqBatchRead(child, reference+":"+path)
		if err != nil {
			child.Abort()
			return
		}
		*blobs = append(*blobs, data)
	}
	child.CloseStdin()
	if _, err := child.CloseExit(); err != nil {
		return
	}
}

func cqGitBlobs(h *Host, root string, base *string, files []string) []*string {
	var blobs []*string
	if len(files) == 0 {
		return blobs
	}
	if base == nil {
		for range files {
			blobs = append(blobs, nil)
		}
		return blobs
	}
	cqBatch(h, root, *base, files, &blobs)
	for len(blobs) < len(files) {
		path := files[len(blobs)]
		if !cqArtifact(path) && !strings.HasPrefix(*base, "-") {
			if found := boardGit(h, root, []string{"cat-file", "blob", *base + ":" + path}); found != nil && len(*found) <= cqMaxBytes {
				blobs = append(blobs, new(*found))
				continue
			}
		}
		blobs = append(blobs, nil)
	}
	return blobs
}

func cqHeadSources(h *Host, root string, files []string, staged bool) []*string {
	if staged {
		return cqGitBlobs(h, root, new(""), files)
	}
	var blobs []*string
	for _, path := range files {
		if cqArtifact(path) {
			blobs = append(blobs, nil)
		} else {
			blobs = append(blobs, cqReadSource(h, nativeJoin(root, path)))
		}
	}
	return blobs
}

func cqDiff(h *Host, root string, base *string, staged bool, explicit []string, includeTests bool) CqDiffReport {
	resolved := wsReal(h, root)
	reference := cqBase(h, resolved, base)
	files := cqDiffPaths(h, resolved, reference, staged, explicit, includeTests)
	baseBlobs := cqGitBlobs(h, resolved, reference, files)
	headBlobs := cqHeadSources(h, resolved, files, staged)
	var before []CqFunction
	var after []CqFunction
	for i := range len(files) {
		if found := baseBlobs[i]; found != nil {
			for _, f := range cqAnalyze(files[i], *found) {
				before = append(before, f)
			}
		}
		if found2 := headBlobs[i]; found2 != nil {
			for _, f := range cqAnalyze(files[i], *found2) {
				after = append(after, f)
			}
		}
	}
	report := cqCompare(before, after)
	report.Root = wsDisplay(resolved)
	report.Base = reference
	report.FilesCompared = files
	return report
}

func cqShaText(source *string) string {
	if source == nil {
		return "MISSING"
	}
	return hex.EncodeToString(rt.SHA256([]byte(rt.Replace(*source, "\r\n", "\n"))))
}

func cqTreeSha(h *Host, root string, base *string, files []string, staged bool) string {
	sorted := slices.Clone(files)
	rt.Sort(sorted)
	checkout := jsonx.Encode(wsReal(h, root))
	revision := ""
	if base != nil {
		revision = rt.Trim(rt.Or(boardGit(h, root, []string{"rev-parse", "--verify", "--end-of-options", *base}), ""))
	}
	var mode string
	if staged {
		mode = "staged"
	} else {
		mode = "worktree"
	}
	rows := []string{"checkout:" + checkout + "\nbase:" + revision + "\nmode:" + mode + "\n"}
	before := cqGitBlobs(h, root, base, sorted)
	after := cqHeadSources(h, root, sorted, staged)
	for i := range len(sorted) {
		path := sorted[i]
		b := cqShaText(before[i])
		hValue := cqShaText(after[i])
		rows = append(rows, path+"|"+b+"|"+hValue+"\n")
	}
	return hex.EncodeToString(rt.SHA256([]byte(strings.Join(rows, ""))))
}

func cqStagedDiffers(h *Host, root string, includeTests bool) bool {
	files := cqDiffPaths(h, root, nil, true, []string{}, includeTests)
	index := cqHeadSources(h, root, files, true)
	work := cqHeadSources(h, root, files, false)
	for i := range len(files) {
		if rt.Replace(rt.Or(index[i], ""), "\r\n", "\n") != rt.Replace(rt.Or(work[i], ""), "\r\n", "\n") {
			return true
		}
	}
	return false
}
