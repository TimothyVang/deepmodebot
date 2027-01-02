package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func suggestSubsystem(rel string) string {
	norm := mdTrim(rt.Replace(rel, "\\", "/"), "/")
	if strings.HasPrefix(norm, "plugins/") {
		i, ok := rt.Find(norm, "/assets/")
		if !ok {
			i = len(norm)
		}
		if i < len(norm) {
			rest := norm[i+8 : len(norm)]
			end, _ := rt.Find(rest, "/")
			if end > 0 {
				return "assets/" + rest[:end]
			}
		}
	}
	parts := rt.Split(norm, "/")
	if len(parts) <= 1 {
		return "root"
	}
	groups := []string{"src", "lib", "packages", "apps", "services", "native", "plugins", "docs", "skills"}
	if len(parts) >= 3 && slices.Contains(groups, parts[0]) {
		return parts[0] + "/" + parts[1]
	}
	return parts[0]
}

func suggestAux(rel string) bool {
	path := mdTrim(rt.Replace(rel, "\\", "/"), "/")
	path += "/"
	for _, prefixValue := range []string{"docs/assets/", "docs/evidence/", "docs/research/", "examples/", "evals/", "trending/"} {
		if strings.HasPrefix(path, prefixValue) {
			return true
		}
	}
	return false
}

func suggestNormpath(path string) string {
	var stack []string
	for _, seg := range rt.Split(path, "/") {
		if seg == "" || seg == "." {
			continue
		}
		if seg == ".." && !(len(stack) == 0) && stack[len(stack)-1] != ".." {
			_, _ = rt.Pop(&stack)
		} else {
			stack = append(stack, seg)
		}
	}
	return strings.Join(stack, "/")
}

func suggestDecode(raw string) []string {
	var paths []string
	for _, name := range rt.Split(raw, "\x00") {
		rel := mdTrim(rt.Replace(name, "\\", "/"), "/")
		if rel == "" {
			continue
		}
		var skip bool
		found := false
		for _, seg := range rt.Split(rel, "/") {
			if slices.Contains(gateSkipDirs, seg) {
				skip = true
				found = true
				break
			}
		}
		if !found {
			skip = false
		}
		if !skip {
			paths = append(paths, rel)
		}
	}
	return paths
}

func suggestBucket(rel string) string {
	parts := rt.Split(rel, "/")
	if len(parts) >= 3 {
		return parts[0] + "/" + parts[1]
	}
	return parts[0]
}

func suggestFilterBulk(tracked, untracked []string) []string {
	if len(tracked) == 0 || len(untracked) < 400 {
		return slices.Clone(untracked)
	}
	code := []string{"py", "ts", "tsx", "js", "jsx", "mjs", "cjs", "rs", "go", "cs", "java", "kt", "luau"}
	var buckets rt.Map[string, rt.Tuple2[int, int]]
	for _, rel := range untracked {
		key := suggestBucket(rel)
		pair, ok := buckets.Get(key)
		n, count := pair.A, pair.B
		if !ok {
			n, count = 0, 0
		}
		v, _ := rt.Extension(rel)
		ext := rt.AsciiLower(v)
		var extra int
		if slices.Contains(code, ext) {
			extra = 1
		} else {
			extra = 0
		}
		buckets.Insert(key, rt.Tuple2[int, int]{A: n + 1, B: count + extra})
	}
	var kept []string
	for _, rel2 := range untracked {
		pair, ok := buckets.Get(suggestBucket(rel2))
		n, count := pair.A, pair.B
		if !ok {
			n, count = 0, 0
		}
		if n > 250 && (count < 10 || count < n*15/100) {
			continue
		}
		kept = append(kept, rel2)
	}
	return kept
}

// Missing tracked paths and filtered dumps still count when resolving references.
func suggestKnown(paths []string) rt.Set[string] {
	var known rt.Set[string]
	known.Insert("")
	for _, path := range paths {
		cur := path
		for !known.Has(cur) {
			known.Insert(cur)
			cur = graphParent(cur)
		}
	}
	return known
}

func suggestCollect(h *Host, root string, tracked, untracked []string) ([]string, rt.Set[string]) {
	candidates := slices.Clone(tracked)
	for _, rel := range suggestFilterBulk(tracked, untracked) {
		candidates = append(candidates, rel)
	}
	rt.Sort(candidates)
	var files []string
	prev := ""
	for _, rel2 := range candidates {
		if prev == rel2 {
			continue
		}
		prev = rel2
		info, err := h.Fs.Lstat(nativeJoin(root, rel2))
		if err != nil {
			continue
		}
		if info.Kind == sys.KindFile {
			files = append(files, rel2)
		}
	}
	all := slices.Clone(tracked)
	for _, rel3 := range untracked {
		all = append(all, rel3)
	}
	return files, suggestKnown(all)
}

func suggestFiles(h *Host, root string) ([]string, rt.Set[string]) {
	v, _ := h.Fs.Exists(nativeJoin(root, ".git"))
	if v {
		a := rulesGitBytes(h, root, []string{"--no-optional-locks", "ls-files", "-z", "--cached"})
		b := rulesGitBytes(h, root, []string{"--no-optional-locks", "ls-files", "-z", "--others", "--exclude-standard"})
		if a != nil && b != nil {
			return suggestCollect(h, root, suggestDecode(rt.Lossy(*a)), suggestDecode(rt.Lossy(*b)))
		}
	}
	files := gateWalkFiles(h, root, []string{})
	known := suggestKnown(files)
	return files, known
}

func suggestCountChurn(log string) rt.Map[string, int] {
	var counts rt.Map[string, int]
	for _, line := range rt.Split(log, "\n") {
		rel := rt.Trim(line)
		if rel == "" {
			continue
		}
		key := suggestSubsystem(rel)
		count, _ := counts.Get(key)
		counts.Insert(key, count+1)
	}
	return counts
}

func suggestChurn(h *Host, root string) rt.Map[string, int] {
	v, _ := h.Fs.Exists(nativeJoin(root, ".git"))
	if !v {
		return rt.Map[string, int]{}
	}
	args := []string{"--no-optional-locks", "-c", "core.quotePath=false", "log", "-n", "30", "--format=", "--name-only"}
	return suggestCountChurn(rt.Or(wsGitText(h, root, args), ""))
}
