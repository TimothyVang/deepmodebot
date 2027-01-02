package dmb

import (
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func boardSlug(slug string) (string, error) {
	bytesValue := []byte(nil)
	separator := false
	for _, c := range []byte(rt.AsciiLower(rt.Trim(slug))) {
		if !rt.IsASCIIAlnum(c) && c != 95 && c != 45 {
			separator = true
			continue
		}
		if separator {
			bytesValue = append(bytesValue, 45)
			separator = false
		}
		bytesValue = append(bytesValue, c)
	}
	v, _ := rt.Text(bytesValue)
	cleaned := mdTrim(v, "-_")
	if cleaned == "" {
		return "", DbError{Message: "invalid slug: " + jsonx.Encode(slug)}
	}
	return firstChars(cleaned, 64), nil
}

func boardSession(session string) string {
	bytesValue := []byte(nil)
	for _, c := range []byte(session) {
		if rt.IsASCIIAlnum(c) || c == 95 || c == 45 {
			bytesValue = append(bytesValue, c)
		}
		if len(bytesValue) == 96 {
			break
		}
	}
	v, _ := rt.Text(bytesValue)
	return v
}

func boardNoLink(h *Host, path, label string) error {
	info, err := h.Fs.Lstat(path)
	if err != nil {
		if failure, ok := err.(sys.IoError); ok && failure.Kind == sys.NotFound {
			return nil
		}
		if failure2, ok2 := err.(sys.IoError); ok2 {
			return DbError{Message: gateMapError(failure2.Kind)}
		}
	}
	if info.Kind == sys.KindSymlink {
		return DbError{Message: "refusing symlinked " + label + ": " + path}
	}
	return nil
}

func boardPath(h *Host, root, slug string) (string, error) {
	clean, err := boardSlug(slug)
	if err != nil {
		return "", err
	}
	if err := boardNoLink(h, nativeJoin(root, ".scratch"), ".scratch dir"); err != nil {
		return "", err
	}
	scratch, err := scratchDir(h, root)
	if err != nil {
		switch failure := err.(type) {
		case sys.IoError:
			return "", DbError{Message: gateMapError(failure.Kind)}
		default:
			return "", err
		}
	}
	dir := nativeJoin(scratch, "spec-rubric")
	if err := boardNoLink(h, dir, "spec-rubric dir"); err != nil {
		return "", err
	}
	if err := h.Fs.MakeDirAll(dir); err != nil {
		failure := err.(sys.IoError)
		return "", DbError{Message: gateMapError(failure.Kind)}
	}
	path := nativeJoin(dir, clean+".db")
	for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
		if err := boardNoLink(h, path+suffix, "db"); err != nil {
			return "", err
		}
	}
	v, _ := inside(h, path, root)
	if !v {
		return "", DbError{Message: "unsafe board path: " + path}
	}
	return path, nil
}

func boardSchema(db int) (err error) {
	if err := execute(db, "PRAGMA busy_timeout=5000;"); err != nil {
		return err
	}
	if err := execute(db, "PRAGMA journal_mode=WAL;"); err != nil {
		return err
	}
	if err := execute(db, "PRAGMA synchronous=NORMAL;"); err != nil {
		return err
	}
	if err := execute(db, "PRAGMA foreign_keys=ON;"); err != nil {
		return err
	}
	if err := execute(db, "CREATE TABLE IF NOT EXISTS boards ( slug TEXT PRIMARY KEY, session_id TEXT NOT NULL DEFAULT '', title TEXT NOT NULL, size TEXT NOT NULL DEFAULT 'M', spec_lock_sha256 TEXT NOT NULL, baseline_tree_sha TEXT NOT NULL, max_rounds INTEGER NOT NULL DEFAULT 3, paused INTEGER NOT NULL DEFAULT 0, pause_reason TEXT NOT NULL DEFAULT '', paused_at REAL NOT NULL DEFAULT 0, created_at REAL NOT NULL, updated_at REAL NOT NULL );"); err != nil {
		return err
	}
	if err := execute(db, "CREATE TABLE IF NOT EXISTS specs ( id TEXT PRIMARY KEY, title TEXT NOT NULL, proof_kind TEXT NOT NULL DEFAULT 'cmd', proof_cmd TEXT NOT NULL DEFAULT '', subchecks_json TEXT NOT NULL DEFAULT '[]', score INTEGER NOT NULL DEFAULT 0, status TEXT NOT NULL DEFAULT 'open', gap_to_100 TEXT NOT NULL DEFAULT '', next_action TEXT NOT NULL DEFAULT '', proof_receipt TEXT NOT NULL DEFAULT '', receipt_sha256 TEXT NOT NULL DEFAULT '', verified_tree_sha TEXT NOT NULL DEFAULT '', rounds INTEGER NOT NULL DEFAULT 0, block_evidence TEXT NOT NULL DEFAULT '', block_unblock TEXT NOT NULL DEFAULT '', updated_at REAL NOT NULL );"); err != nil {
		return err
	}
	if err := execute(db, "CREATE TABLE IF NOT EXISTS events ( id INTEGER PRIMARY KEY AUTOINCREMENT, spec_id TEXT NOT NULL DEFAULT '', action TEXT NOT NULL, score INTEGER, detail TEXT NOT NULL DEFAULT '', created_at REAL NOT NULL );"); err != nil {
		return err
	}
	if err := execute(db, "CREATE TABLE IF NOT EXISTS notes ( id INTEGER PRIMARY KEY AUTOINCREMENT, spec_id TEXT NOT NULL DEFAULT '', kind TEXT NOT NULL DEFAULT 'note', body TEXT NOT NULL, created_at REAL NOT NULL );"); err != nil {
		return err
	}
	// Serialize inspection and migration so two clients can open a legacy board concurrently.
	if err := execute(db, "BEGIN IMMEDIATE"); err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = execute(db, "ROLLBACK")
		}
	}()
	for _, item := range []rt.Tuple2[string, string]{rt.Tuple2[string, string]{A: "paused", B: "INTEGER NOT NULL DEFAULT 0"}, rt.Tuple2[string, string]{A: "pause_reason", B: "TEXT NOT NULL DEFAULT ''"}, rt.Tuple2[string, string]{A: "paused_at", B: "REAL NOT NULL DEFAULT 0"}} {
		v, err := scalar(db, "SELECT count(*) FROM pragma_table_info('boards') WHERE name='"+item.A+"'")
		if err != nil {
			return err
		}
		if v == 0 {
			if err := execute(db, "ALTER TABLE boards ADD COLUMN "+item.A+" "+item.B); err != nil {
				return err
			}
		}
	}
	if err := execute(db, "COMMIT"); err != nil {
		return err
	}
	return nil
}

func boardOpen(h *Host, root, slug string) (_ int, err error) {
	path, err := boardPath(h, root, slug)
	if err != nil {
		return 0, err
	}
	db, err := openDB(path, false)
	if err != nil {
		return 0, err
	}
	defer func() {
		if err != nil {
			SqliteClose(db)
		}
	}()
	if err := boardSchema(db); err != nil {
		return 0, err
	}
	return db, nil
}

func boardExistingDir(h *Host, root string) *string {
	scratch := nativeJoin(root, ".scratch")
	dir := nativeJoin(scratch, "spec-rubric")
	for _, path := range []string{scratch, dir} {
		info, err := h.Fs.Lstat(path)
		if err != nil {
			return nil
		}
		if info.Kind != sys.KindDir {
			return nil
		}
	}
	return new(dir)
}

func boardPointer(h *Host, path, key string) string {
	info, err := h.Fs.Lstat(path)
	if err != nil {
		return ""
	}
	if info.Kind != sys.KindFile {
		return ""
	}
	text, err := h.Fs.ReadText(path)
	if err != nil {
		return ""
	}
	doc, err := jsonx.Parse(text)
	if err != nil {
		return ""
	}
	v, _ := doc.Get(key)
	return rt.Or(v.AsString(), "")
}

func boardImplicitSession(h *Host, dir string, explicit *string) string {
	if explicit != nil {
		return boardSession(*explicit)
	}
	for _, key := range []string{"OMP_SESSION_ID", "CLAUDE_SESSION_ID", "CODEX_THREAD_ID", "CODEX_SESSION_ID", "ANTIGRAVITY_CONVERSATION_ID"} {
		clean := boardSession(rt.Or(h.Env.Var(key), ""))
		if !(clean == "") {
			return clean
		}
	}
	sessions := nativeJoin(dir, "sessions")
	info, err := h.Fs.Lstat(sessions)
	if err != nil {
		return ""
	}
	if info.Kind != sys.KindDir {
		return ""
	}
	candidate := ""
	v, _ := h.Fs.List(sessions)
	for _, entry := range v {
		if !strings.HasSuffix(entry.Name, ".json") || entry.Name == ".json" {
			continue
		}
		if !(candidate == "") {
			return ""
		}
		candidate = nativeJoin(sessions, entry.Name)
	}
	if candidate == "" {
		return ""
	}
	return boardSession(boardPointer(h, candidate, "session_id"))
}

func boardExistingSlug(h *Host, dir, slug string) *string {
	clean, err := boardSlug(slug)
	if err != nil {
		return nil
	}
	// Resolve a linked file here so board_open rejects it explicitly instead of
	// redirecting a note to an unrelated latest board.
	info, err := h.Fs.Stat(nativeJoin(dir, clean+".db"))
	if err != nil {
		return nil
	}
	if info.Kind == sys.KindFile {
		return new(clean)
	}
	return nil
}

func boardGlobal(h *Host, root string) *string {
	found := boardExistingDir(h, root)
	if found == nil {
		return nil
	}
	return boardExistingSlug(h, *found, boardPointer(h, nativeJoin(*found, "latest.json"), "slug"))
}

func boardResolve(h *Host, root string, slug, session *string) *string {
	found := boardExistingDir(h, root)
	if found == nil {
		return nil
	}
	if slug != nil && !(rt.Trim(*slug) == "") {
		return boardExistingSlug(h, *found, *slug)
	}
	id := boardImplicitSession(h, *found, session)
	if id == "" {
		return boardGlobal(h, root)
	}
	sessions := nativeJoin(*found, "sessions")
	info, err := h.Fs.Lstat(sessions)
	if err != nil {
		return nil
	}
	if info.Kind != sys.KindDir {
		return nil
	}
	return boardExistingSlug(h, *found, boardPointer(h, nativeJoin(sessions, id+".json"), "slug"))
}
