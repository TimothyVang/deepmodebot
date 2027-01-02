package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

var cacheNames []string = []string{"__pycache__", ".pytest_cache", ".mypy_cache", ".ruff_cache"}

var cacheExclude []string = []string{".git", "node_modules", "target", ".venv", "venv", ".worktrees"}

type CacheItem struct {
	Path  string `json:"path,required"`
	Bytes int    `json:"bytes,required"`
}

type CleanupReport struct {
	Engine  string      `json:"engine"`
	Apply   bool        `json:"apply,required"`
	Count   int         `json:"count,required"`
	Removed int         `json:"removed"`
	Bytes   int         `json:"bytes"`
	Targets []CacheItem `json:"targets,required"`
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *CleanupReport) SetDefaults() {
	v.Engine = "rust-parallel"
}

func cachePaths(h *Host, root string) []string {
	var result []string
	stack := []string{""}
	for !(len(stack) == 0) {
		parent, ok := rt.Pop(&stack)
		if !ok {
			break
		}
		v, _ := h.Fs.List(nativeJoin(root, parent))
		for _, entry := range v {
			name := entry.Name
			var rel string
			if parent == "" {
				rel = name
			} else {
				rel = parent + "/" + name
			}
			if entry.Kind == sys.KindDir && !slices.Contains(cacheExclude, name) {
				if slices.Contains(cacheNames, name) {
					result = append(result, rel)
				} else {
					stack = append(stack, rel)
				}
			} else if entry.Kind == sys.KindFile && strings.HasSuffix(name, ".pyc") && len(name) > 4 {
				result = append(result, rel)
			}
		}
	}
	slices.SortStableFunc(result, gatePathOrder)
	return result
}

func cacheSize(h *Host, root, rel string) CacheItem {
	bytesValue := 0
	stack := []string{nativeJoin(root, rel)}
	for !(len(stack) == 0) {
		path, ok := rt.Pop(&stack)
		if !ok {
			break
		}
		info, err := h.Fs.Lstat(path)
		if err != nil {
			continue
		}
		if info.Kind == sys.KindFile {
			bytesValue += info.Len
		} else if info.Kind == sys.KindDir {
			v, _ := h.Fs.List(path)
			for _, entry := range v {
				if entry.Kind != sys.KindSymlink {
					stack = append(stack, nativeJoin(path, entry.Name))
				}
			}
		}
	}
	return CacheItem{Path: rel, Bytes: bytesValue}
}

func cacheKb(bytesValue int) string {
	// Render hundredths with ties rounded to even, as in Rust's decimal formatter.
	value := bytesValue/1024*100 + bytesValue%1024*100/1024
	rem := bytesValue % 1024 * 100 % 1024
	if rem > 512 || rem == 512 && value%2 != 0 {
		value++
	}
	hi := value / 100
	lo := value % 100
	if lo < 10 {
		return strconv.Itoa(hi) + ".0" + strconv.Itoa(lo)
	}
	return strconv.Itoa(hi) + "." + strconv.Itoa(lo)
}

func gateCleanup(h *Host, args []string) (byte, error) {
	apply := false
	project := "."
	i := 0
	for i < len(args) {
		subject := args[i]
		switch subject {
		case "--root":
			i++
			project = args[i]
		case "--apply":
			apply = true
		case "--dry-run":
			apply = false
		default:
		}
		i++
	}
	root, err := realPath(h, project)
	if err != nil {
		return 0, err
	}
	paths := cachePaths(h, root)
	targets := rt.ParMap(h.Tasks, paths, func(p string) CacheItem { return cacheSize(h, root, p) })
	report := CleanupReport{Apply: apply, Count: len(paths), Targets: targets, Engine: "rust-parallel"}
	for _, item := range report.Targets {
		report.Bytes += item.Bytes
		if apply && clearCache(h, root, item.Path) {
			report.Removed++
		}
	}
	if slices.Contains(args, "--json") {
		if err := h.Stdio.Write([]byte(jsonx.Encode(report) + "\n")); err != nil {
			return 0, err
		}
	} else {
		var mode string
		if apply {
			mode = "apply"
		} else {
			mode = "dry-run"
		}
		var tail string
		if apply {
			tail = ", removed " + strconv.Itoa(report.Removed)
		} else {
			tail = ""
		}
		if err := h.Stdio.Write([]byte("dmb-gate cleanup (" + mode + "): " + strconv.Itoa(report.Count) + " cache target(s), " + cacheKb(report.Bytes) + " KB" + tail + "\n")); err != nil {
			return 0, err
		}
	}
	if apply && report.Removed != report.Count {
		return 1, nil
	}
	return 0, nil
}
