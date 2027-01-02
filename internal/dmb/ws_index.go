package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type WsStamp struct {
	ID    int64
	Mtime int64
	Size  int64
	Sha   string
}

type WsChange struct {
	Path    string
	Stamp   WsStamp
	Symbols []IntelSymbol
}

type WsIndex struct {
	Target   string
	Skipped  int
	Filtered int
	Changes  []WsChange
	Removed  []int64
	Deleted  []string
}

func wsSkip(path string) bool {
	norm := rt.Replace(rt.AsciiLower(path), "\\", "/")
	start := 0
	for strings.HasPrefix(norm[start:len(norm)], "./") {
		start += 2
	}
	for start < len(norm) && norm[start] == 47 {
		start++
	}
	if start == len(norm) {
		return true
	}
	parts := rt.Split(norm[start:len(norm)], "/")
	base, _ := rt.Pop(&parts)
	for _, part := range parts {
		switch part {
		case ".git", ".scratch", ".worktrees", "node_modules", "__pycache__", ".venv", "venv", ".tox", ".mypy_cache", ".pytest_cache", ".ruff_cache":
			return true
		default:
		}
	}
	switch base {
	case "package-lock.json", "yarn.lock", "pnpm-lock.yaml", "cargo.lock", "poetry.lock", "uv.lock", "composer.lock", "gemfile.lock", "bun.lock", "bun.lockb", "flake.lock", "pipfile.lock", "podfile.lock", "go.sum", "shrinkwrap.yaml", "npm-shrinkwrap.json":
		return true
	default:
	}
	for _, suffix := range []string{".min.js", ".min.css", ".min.mjs", ".min.cjs", ".bundle.js", ".js.map", ".css.map"} {
		if strings.HasSuffix(base, suffix) {
			return true
		}
	}
	dot, ok2 := rt.FindLast(base, ".")
	if !ok2 {
		return false
	}
	subject := base[dot:len(base)]
	switch subject {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".ico", ".bmp", ".tif", ".tiff", ".psd", ".avif", ".heic", ".tga", ".exr", ".hdr", ".icns", ".svg", ".mp3", ".wav", ".ogg", ".flac", ".m4a", ".aac", ".mp4", ".mov", ".avi", ".mkv", ".webm", ".blend", ".blend1", ".fbx", ".glb", ".gltf", ".obj", ".stl", ".dae", ".usdz", ".usd", ".usda", ".usdc", ".abc", ".ply", ".3ds", ".uasset", ".umap", ".pak", ".unitypackage", ".dds", ".ktx", ".ktx2", ".zip", ".tar", ".gz", ".bz2", ".xz", ".7z", ".rar", ".exe", ".dll", ".so", ".dylib", ".pdb", ".lib", ".a", ".o", ".pyc", ".pyo", ".class", ".jar", ".war", ".wasm", ".pdf", ".woff", ".woff2", ".ttf", ".otf", ".eot", ".sqlite", ".sqlite3", ".db", ".bin", ".dat", ".hex", ".dmg", ".iso":
		return true
	default:
		return false
	}
}

func wsTestPath(parts []string, base string) bool {
	if slices.Contains(parts, "test") || slices.Contains(parts, "tests") || slices.Contains(parts, "__tests__") || strings.HasPrefix(base, "test_") {
		return true
	}
	if strings.HasSuffix(base, ".blood") && setupTestStem(base) {
		return true
	}
	for _, suffix := range []string{"_test.py", "_test.go", "_test.rs", ".test.ts", ".test.js", ".test.tsx", ".spec.ts", ".spec.js"} {
		if strings.HasSuffix(base, suffix) {
			return true
		}
	}
	return false
}

func wsRole(path string) string {
	norm := rt.Replace(rt.AsciiLower(path), "\\", "/")
	parts := rt.Split(norm, "/")
	first, _ := rt.At(parts, 0)
	base, _ := rt.Pop(&parts)
	if base == "skill.md" {
		if !(len(parts) == 0) && strings.HasPrefix(parts[len(parts)-1], "verify-") {
			return "verify-skill"
		}
		return "skill"
	}
	if strings.HasSuffix(base, "-manifest.json") && (strings.HasPrefix(norm, "docs/specs/") || strings.HasPrefix(norm, ".scratch/goals/")) {
		return "manifest"
	}
	if wsTestPath(parts, base) {
		return "test"
	}
	if (first == "docs" || len(parts) == 0) && strings.HasSuffix(base, ".md") {
		return "doc"
	}
	switch base {
	case "readme.md", "agents.md", "claude.md", "contributing.md", "project_brief.md":
		return "doc"
	case "main.py", "app.py", "cli.py", "server.py", "manage.py", "run.py", "__main__.py", "index.ts", "index.tsx", "index.js", "index.mjs", "main.ts", "main.js", "server.ts", "server.js", "main.rs", "lib.rs", "main.go", "program.cs", "makefile", "justfile", "main.blood", "lib.blood", "package.blood", "package.json", "pyproject.toml", "cargo.toml", "go.mod":
		return "entrypoint"
	default:
	}
	if (first == "bin" || first == "cmd" || first == "scripts") && !strings.HasSuffix(base, ".md") {
		return "entrypoint"
	}
	if strings.HasPrefix(norm, ".github/workflows/") {
		return "config"
	}
	for _, suffix := range []string{".json", ".toml", ".yaml", ".yml", ".ini", ".cfg"} {
		if strings.HasSuffix(base, suffix) {
			return "config"
		}
	}
	return "source"
}

func wsBlobs(index, diff string) []rt.Tuple2[string, string] {
	var dirty rt.Set[string]
	for _, path := range rt.Split(diff, "\x00") {
		if !(path == "") {
			dirty.Insert(rt.Replace(path, "\\", "/"))
		}
	}
	var seen rt.Map[string, int]
	var rows []rt.Tuple2[string, string]
	for _, entry := range rt.Split(index, "\x00") {
		tab, ok := rt.Find(entry, "\t")
		if !ok {
			continue
		}
		path2 := rt.Replace(entry[tab+1:len(entry)], "\\", "/")
		var sha string
		if dirty.Has(path2) {
			sha = ""
		} else {
			v, _ := rt.At(rt.Fields(entry[:tab]), 1)
			sha = v
		}
		if found := seen.Lookup(path2); found != nil {
			rows[*found] = rt.Tuple2[string, string]{A: path2, B: sha}
		} else {
			seen.Insert(path2, len(rows))
			rows = append(rows, rt.Tuple2[string, string]{A: path2, B: sha})
		}
	}
	return rows
}

func wsTracked(h *Host, root string) ([]rt.Tuple2[string, string], error) {
	if found := boardGit(h, root, []string{"ls-files", "-s", "-z"}); found != nil {
		return wsBlobs(*found, rt.Or(boardGit(h, root, []string{"diff", "--name-only", "-z"}), "")), nil
	}
	// A failed listing must not turn a transient Git error into deleting the index.
	found2 := boardGit(h, root, []string{"ls-files", "-z"})
	if found2 == nil {
		return nil, DbError{Message: "unable to list tracked files"}
	}
	var rows []rt.Tuple2[string, string]
	for _, path := range rt.Split(*found2, "\x00") {
		if !(path == "") {
			rows = append(rows, rt.Tuple2[string, string]{A: rt.Replace(path, "\\", "/"), B: ""})
		}
	}
	return rows, nil
}

func wsExisting(db int, repo, wt string) (rt.Map[string, WsStamp], error) {
	stmt, err := prepareBound(db, "SELECT id,rel_path,mtime_ns,size,blob_sha,lang FROM files WHERE repo_key=?1 AND worktree_key=?2", []Param{ParamText{repo}, ParamText{wt}})
	if err != nil {
		return rt.Map[string, WsStamp]{}, err
	}
	defer func() {
		SqliteFinalize(stmt)
	}()
	var rows rt.Map[string, WsStamp]
	for {
		v, err := nextRow(db, stmt)
		if err != nil {
			return rt.Map[string, WsStamp]{}, err
		}
		if !v {
			break
		}
		path := columnText(stmt, 1)
		// Reindex unchanged Blood files once when upgrading a text-only index.
		if columnText(stmt, 5) != "blood" && strings.HasSuffix(rt.AsciiLower(path), ".blood") {
			rows.Insert(path, WsStamp{ID: SqliteNumber(stmt, 0), Mtime: -1})
		} else {
			rows.Insert(path, WsStamp{ID: SqliteNumber(stmt, 0), Mtime: SqliteNumber(stmt, 2), Size: SqliteNumber(stmt, 3), Sha: columnText(stmt, 4)})
		}
	}
	return rows, nil
}

func wsReadFile(h *Host, root, path string) *[]byte {
	v, _ := inside(h, path, root)
	if !v {
		return nil
	}
	fd, err := h.Fs.Open(path, sys.OpenRead)
	if err != nil {
		return nil
	}
	defer func() {
		_ = h.Fs.Close(fd)
	}()
	bytesValue := []byte(nil)
	for len(bytesValue) <= 262144 {
		n, err := h.Fs.ReadSomeMax(fd, &bytesValue, 262145-len(bytesValue))
		if err != nil {
			return nil
		}
		if n == 0 {
			break
		}
	}
	return new(bytesValue)
}

func wsIndexFile(h *Host, root string, rel, sha string, old WsStamp, plan *WsIndex, present, seen *rt.Set[string]) {
	path := nativeJoin(root, rel)
	info, err := h.Fs.Stat(path)
	if err != nil {
		return
	}
	if info.Kind != sys.KindFile {
		return
	}
	if info.Len > 262144 {
		plan.Filtered++
		return
	}
	present.Insert(rel)
	stamp := WsStamp{ID: old.ID, Mtime: max(info.Modified.Ns, 0), Size: int64(info.Len), Sha: sha}
	if old.ID != 0 && old.Mtime == stamp.Mtime && old.Size == stamp.Size && old.Sha == sha {
		seen.Insert(rel)
		plan.Skipped++
		return
	}
	found := wsReadFile(h, root, path)
	if found == nil {
		return
	}
	var binaryValue bool
	found2 := false
	for i := range min(8192, len(*found)) {
		if (*found)[i] == 0 {
			binaryValue = true
			found2 = true
			break
		}
	}
	if !found2 {
		binaryValue = false
	}
	if len(*found) > 262144 || binaryValue {
		plan.Filtered++
		return
	}
	symbols := intelSymbols(rel, rt.Lossy(*found))
	plan.Changes = append(plan.Changes, WsChange{Path: rel, Stamp: stamp, Symbols: symbols})
	seen.Insert(rel)
}

func wsScanIndex(h *Host, root, target string, tracked []rt.Tuple2[string, string], baseline, existing rt.Map[string, WsStamp]) WsIndex {
	plan := WsIndex{Target: target}
	var seen rt.Set[string]
	var present rt.Set[string]
	for _, item := range tracked {
		if wsSkip(item.A) {
			plan.Filtered++
			continue
		}
		if !(target == "") && !(item.B == "") {
			v, ok := baseline.Get(item.A)
			if !ok {
				v = WsStamp{}
			}
			if v.Sha == item.B {
				present.Insert(item.A)
				plan.Skipped++
				continue
			}
		}
		old, ok2 := existing.Get(item.A)
		if !ok2 {
			old = WsStamp{}
		}
		if !(item.B == "") && old.Sha == item.B {
			present.Insert(item.A)
			seen.Insert(item.A)
			plan.Skipped++
			continue
		}
		wsIndexFile(h, root, item.A, item.B, old, &plan, &present, &seen)
	}
	wsRemovedPaths(existing, &plan, &seen)
	if !(target == "") {
		for _, path2 := range baseline.Keys() {
			if !present.Has(path2) {
				plan.Deleted = append(plan.Deleted, path2)
			}
		}
	}
	return plan
}

func wsRemovedPaths(existing rt.Map[string, WsStamp], plan *WsIndex, seen *rt.Set[string]) {
	for _, path := range existing.Keys() {
		if !seen.Has(path) {
			if found := existing.Lookup(path); found != nil {
				plan.Removed = append(plan.Removed, found.ID)
			}
		}
	}
}

func wsPrepareIndex(h *Host, db int, repo WsRepo) (WsIndex, error) {
	tracked, err := wsTracked(h, repo.CheckoutRoot)
	if err != nil {
		return WsIndex{}, err
	}
	baseline, err := wsExisting(db, repo.RepoKey, "")
	if err != nil {
		return WsIndex{}, err
	}
	if repo.RepoKey == repo.WorktreeKey {
		return wsScanIndex(h, repo.CheckoutRoot, "", tracked, baseline, baseline), nil
	}
	existing, err := wsExisting(db, repo.RepoKey, repo.WorktreeKey)
	if err != nil {
		return WsIndex{}, err
	}
	return wsScanIndex(h, repo.CheckoutRoot, repo.WorktreeKey, tracked, baseline, existing), nil
}

func wsApplyChange(db int, repo, wt string, item WsChange) error {
	key := []Param{ParamText{repo}, ParamText{wt}, ParamText{item.Path}}
	if err := executeBound(db, "INSERT INTO files(repo_key,worktree_key,rel_path,mtime_ns,size,lang,role,blob_sha) VALUES(?1,?2,?3,?4,?5,?6,?7,?8) ON CONFLICT(repo_key,worktree_key,rel_path) DO UPDATE SET mtime_ns=excluded.mtime_ns,size=excluded.size,lang=excluded.lang,role=excluded.role,blob_sha=excluded.blob_sha", []Param{ParamText{repo}, ParamText{wt}, ParamText{item.Path}, ParamInteger{item.Stamp.Mtime}, ParamInteger{item.Stamp.Size}, ParamText{intelLang(item.Path)}, ParamText{wsRole(item.Path)}, ParamText{item.Stamp.Sha}}); err != nil {
		return err
	}
	// Another sync may have inserted or replaced this row since preparation.
	stmt, err := prepareBound(db, "SELECT id FROM files WHERE repo_key=?1 AND worktree_key=?2 AND rel_path=?3", key)
	if err != nil {
		return err
	}
	defer func() {
		SqliteFinalize(stmt)
	}()
	v, err := nextRow(db, stmt)
	if err != nil {
		return err
	}
	if !v {
		return DbError{Message: "indexed file missing after upsert"}
	}
	id := SqliteNumber(stmt, 0)
	if err := executeBound(db, "DELETE FROM symbols WHERE file_id=?1", []Param{ParamInteger{id}}); err != nil {
		return err
	}
	for _, sym := range item.Symbols {
		if err := executeBound(db, "INSERT INTO symbols(file_id,repo_key,worktree_key,rel_path,name,kind,line,signature) VALUES(?1,?2,?3,?4,?5,?6,?7,?8)", []Param{ParamInteger{id}, ParamText{repo}, ParamText{wt}, ParamText{item.Path}, ParamText{sym.Name}, ParamText{sym.Kind}, ParamInteger{int64(sym.Line)}, ParamText{sym.Signature}}); err != nil {
			return err
		}
	}
	return nil
}

func wsActiveCount(db int, repo, wt string, symbols bool) (int, error) {
	var table string
	if symbols {
		table = "symbols"
	} else {
		table = "files"
	}
	var clause string
	if wt == "" {
		clause = "f.worktree_key=?2"
	} else {
		clause = "(f.worktree_key=?2 OR (f.worktree_key='' AND NOT EXISTS (SELECT 1 FROM files ov WHERE ov.repo_key=f.repo_key AND ov.worktree_key=?2 AND ov.rel_path=f.rel_path) AND NOT EXISTS (SELECT 1 FROM worktree_deleted wd WHERE wd.repo_key=f.repo_key AND wd.worktree_key=?2 AND wd.rel_path=f.rel_path)))"
	}
	stmt, err := prepareBound(db, "SELECT COUNT(*) FROM "+table+" f WHERE f.repo_key=?1 AND "+clause, []Param{ParamText{repo}, ParamText{wt}})
	if err != nil {
		return 0, err
	}
	defer func() {
		SqliteFinalize(stmt)
	}()
	v, err := nextRow(db, stmt)
	if err != nil {
		return 0, err
	}
	if !v {
		return 0, DbError{Message: "missing workspace index count"}
	}
	return int(SqliteNumber(stmt, 0)), nil
}

func wsCounts(db int, repo WsRepo) (int, int, error) {
	var target string
	if repo.RepoKey == repo.WorktreeKey {
		target = ""
	} else {
		target = repo.WorktreeKey
	}
	v, err := wsActiveCount(db, repo.RepoKey, target, false)
	if err != nil {
		return 0, 0, err
	}
	v2, err := wsActiveCount(db, repo.RepoKey, target, true)
	if err != nil {
		return 0, 0, err
	}
	return v, v2, nil
}

func wsApplyIndex(db int, repo WsRepo, plan WsIndex) (WsFiles, error) {
	key := repo.RepoKey
	wt := plan.Target
	for _, item := range plan.Changes {
		if err := wsApplyChange(db, key, wt, item); err != nil {
			return WsFiles{}, err
		}
	}
	for _, id := range plan.Removed {
		if err := executeBound(db, "DELETE FROM files WHERE id=?1", []Param{ParamInteger{id}}); err != nil {
			return WsFiles{}, err
		}
	}
	if wt == "" {
		if err := executeBound(db, "DELETE FROM files WHERE repo_key=?1 AND worktree_key!='' AND blob_sha!='' AND EXISTS (SELECT 1 FROM files b WHERE b.repo_key=files.repo_key AND b.worktree_key='' AND b.rel_path=files.rel_path AND b.blob_sha=files.blob_sha)", []Param{ParamText{key}}); err != nil {
			return WsFiles{}, err
		}
	} else {
		if err := executeBound(db, "DELETE FROM worktree_deleted WHERE repo_key=?1 AND worktree_key=?2", []Param{ParamText{key}, ParamText{wt}}); err != nil {
			return WsFiles{}, err
		}
		for _, path := range plan.Deleted {
			if err := executeBound(db, "INSERT OR IGNORE INTO worktree_deleted(repo_key,worktree_key,rel_path) VALUES(?1,?2,?3)", []Param{ParamText{key}, ParamText{wt}, ParamText{path}}); err != nil {
				return WsFiles{}, err
			}
		}
	}
	files, symbols, err := wsCounts(db, repo)
	if err != nil {
		return WsFiles{}, err
	}
	return WsFiles{
		FilesIndexed:  len(plan.Changes),
		FilesSkipped:  plan.Skipped,
		FilesFiltered: plan.Filtered,
		FilesRemoved:  len(plan.Removed),
		TotalFiles:    files,
		TotalSymbols:  symbols,
	}, nil
}
