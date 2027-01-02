package dmb

import (
	"slices"
	"strconv"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type RehPaths struct {
	Root string
	Slug string
	DB   string
	Md   string
}

type RehFlow struct {
	App      string
	Kind     string
	Intent   string
	Beats    []string
	Standard jsonx.Value
	Approved bool
	Note     string
	Cap      int64
}

type RehRun struct {
	Version     int64
	Video       string
	Sha         string
	Duration    float64
	Covered     []string
	AutoOK      bool
	Watched     bool
	Notes       string
	Critic      string
	Defects     int64
	CriticNotes string
	Passed      bool
	Provenance  string
	Compared    []string
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *RehRun) SetDefaults() {
	v.Critic = "revise"
}

func e2eRehPaths(h *Host, root, raw string) (RehPaths, error) {
	slug := []byte(nil)
	for _, c := range []byte(rt.AsciiLower(rt.Trim(raw))) {
		if rt.IsASCIIAlnum(c) || c == 45 || c == 95 {
			slug = append(slug, c)
		}
	}
	clean, _ := rt.Text(slug)
	if clean == "" {
		return RehPaths{}, DbError{Message: "invalid slug: " + simDebug(raw)}
	}
	safe, err := boardReal(h, root)
	if err != nil {
		return RehPaths{}, err
	}
	scratch, err := grillScratch(h, safe)
	if err != nil {
		return RehPaths{}, err
	}
	dir, err := proofContained(h, nativeJoin(scratch, "e2e/"+clean), safe)
	if err != nil {
		return RehPaths{}, err
	}
	if err := h.Fs.MakeDirAll(dir); err != nil {
		failure := err.(sys.IoError)
		return RehPaths{}, DbError{Message: gateMapError(failure.Kind)}
	}
	db := nativeJoin(dir, "rehearsal.db")
	if result := rt.Try(h.Fs.Lstat(db)); result.Err == nil && result.Value.Kind == sys.KindSymlink {
		return RehPaths{}, DbError{Message: "refusing symlinked rehearsal DB: " + db}
	}
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		if err := boardCheckLink(h, db+suffix, "rehearsal sidecar"); err != nil {
			return RehPaths{}, err
		}
	}
	return RehPaths{Root: safe, Slug: clean, DB: db, Md: nativeJoin(dir, "REHEARSAL.md")}, nil
}

func e2eRehSchema(db int) error {
	if err := execute(db, "PRAGMA busy_timeout=5000; PRAGMA journal_mode=WAL; PRAGMA synchronous=NORMAL; PRAGMA foreign_keys=ON;"); err != nil {
		return err
	}
	if err := execute(db, "CREATE TABLE IF NOT EXISTS workflows ( slug TEXT PRIMARY KEY, app_name TEXT NOT NULL, target_kind TEXT NOT NULL, intent TEXT NOT NULL, beats_json TEXT NOT NULL, standard_json TEXT NOT NULL, approved_by_user INTEGER NOT NULL DEFAULT 0, approved_at REAL, approval_note TEXT NOT NULL DEFAULT '', max_rounds INTEGER NOT NULL DEFAULT 25, created_at REAL NOT NULL );"); err != nil {
		return err
	}
	if err := execute(db, "CREATE TABLE IF NOT EXISTS rehearsals ( id INTEGER PRIMARY KEY AUTOINCREMENT, slug TEXT NOT NULL, version INTEGER NOT NULL, video_path TEXT NOT NULL, video_sha256 TEXT NOT NULL, video_bytes INTEGER NOT NULL, video_duration_sec REAL NOT NULL, desktop_width INTEGER NOT NULL DEFAULT 1440, mobile_width INTEGER NOT NULL DEFAULT 390, beats_covered_json TEXT NOT NULL, automated_gate_ok INTEGER NOT NULL DEFAULT 0, watched_full_video INTEGER NOT NULL DEFAULT 0, video_notes TEXT NOT NULL DEFAULT '', critic_verdict TEXT NOT NULL DEFAULT 'revise', open_p0_p1 INTEGER NOT NULL DEFAULT 0, critic_notes TEXT NOT NULL DEFAULT '', passed INTEGER NOT NULL DEFAULT 0, provenance_receipt TEXT NOT NULL DEFAULT '', compared_refs_json TEXT NOT NULL DEFAULT '[]', created_at REAL NOT NULL, UNIQUE(slug, version), FOREIGN KEY(slug) REFERENCES workflows(slug) ON DELETE CASCADE );"); err != nil {
		return err
	}
	return nil
}

func e2eRehHash(h *Host, root, raw string, video bool) (string, string, int64, error) {
	if rt.IsAbsolute(raw) {
		return "", "", 0, DbError{Message: "path must be repo-relative: " + simDebug(raw)}
	}
	candidate := nativeJoin(root, raw)
	if result := rt.Try(h.Fs.Lstat(candidate)); result.Err == nil && result.Value.Kind == sys.KindSymlink {
		return "", "", 0, DbError{Message: "refusing symlinked file: " + candidate}
	}
	path, err := boardReal(h, candidate)
	if err != nil {
		return "", "", 0, err
	}
	found := fenceRelative(root, path)
	if found == nil {
		return "", "", 0, DbError{Message: "path escapes project root: " + simDebug(raw)}
	}
	rel := *found
	if !fileExists(h, path) {
		return "", "", 0, DbError{Message: "file not found: " + path}
	}
	if video {
		ext := cqExt(path)
		if !ciIn([]string{".mp4", ".webm", ".mov", ".mkv", ".gif"}, ext) {
			var suffix string
			if ext == "" {
				suffix = "."
			} else {
				suffix = ext
			}
			return "", "", 0, DbError{Message: `video must be one of ["mp4", "webm", "mov", "mkv", "gif"], got '` + suffix + "'"}
		}
	}
	info, err := h.Fs.Stat(path)
	if err != nil {
		return "", "", 0, DbError{Message: "file not found: " + path}
	}
	if info.Len == 0 {
		return "", "", 0, DbError{Message: "file is empty (0 bytes): " + path}
	}
	digest := boardDigest(h, path)
	if len(digest) != 64 {
		return "", "", 0, DbError{Message: "cannot hash file: " + path}
	}
	return rel, digest, int64(info.Len), nil
}

func e2eRehProvenance(receipt, producer string) bool {
	colon, ok := rt.Find(receipt, ":")
	if !ok {
		return false
	}
	name := rt.AsciiLower(rt.Trim(receipt[:colon]))
	job := rt.AsciiLower(rt.Trim(receipt[colon+1 : len(receipt)]))
	if name == "" || ciIn([]string{"local", "mock", "fake", "primitive", "primitives", "blender-primitives", "none"}, name) {
		return false
	}
	if len(job) < 4 || ciIn([]string{"none", "null", "local", "mock", "fake", "todo", "0"}, job) {
		return false
	}
	return producer == "" || name == rt.AsciiLower(rt.Trim(producer))
}

func e2eRehFlow(db int, slug string) (*RehFlow, error) {
	stmt, err := prepareBound(db, "SELECT app_name,target_kind,intent,beats_json,standard_json,approved_by_user,approval_note,max_rounds FROM workflows WHERE slug=?1", []Param{ParamText{slug}})
	if err != nil {
		return nil, err
	}
	defer func() {
		SqliteFinalize(stmt)
	}()
	v, err := nextRow(db, stmt)
	if err != nil {
		return nil, err
	}
	if !v {
		return nil, nil
	}
	v3 := columnText(stmt, 0)
	v4 := columnText(stmt, 1)
	v5 := columnText(stmt, 2)
	v2, _ := jsonx.Decode[[]string](columnText(stmt, 3))
	v6, err := jsonx.Parse(columnText(stmt, 4))
	if err != nil {
		v6 = jsonx.Value{}
	}
	return new(RehFlow{
		App:      v3,
		Kind:     v4,
		Intent:   v5,
		Beats:    v2,
		Standard: v6,
		Approved: SqliteNumber(stmt, 5) != 0,
		Note:     columnText(stmt, 6),
		Cap:      SqliteNumber(stmt, 7),
	}), nil
}

func e2eRehInit(h *Host, db int, p RehPaths, o RehOptions) (err error) {
	var locked rt.Map[string, jsonx.Value]
	for _, path := range o.Refs {
		rel, sha, _, err := e2eRehHash(h, p.Root, path, false)
		if err != nil {
			return err
		}
		locked.Insert(rel, cockpitStr(sha))
	}
	v, err := jsonx.Parse(`{"require_user_approval":true,"require_full_video":true,"require_collective_video_review":true,"require_fresh_eye_critic":true,"viewports":["1440x900","390x844"]}`)
	if err != nil {
		v = jsonx.Value{}
	}
	standard := decisionFields(v)
	if locked.Len() != 0 {
		standard.Insert("locked_references", rulesObj(locked))
	}
	v2, _ := o.Fields.Get("--required-producer")
	producer := rt.Trim(v2)
	if !(producer == "") {
		standard.Insert("required_producer", cockpitStr(producer))
	}
	if err := execute(db, "BEGIN IMMEDIATE"); err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = execute(db, "ROLLBACK")
		}
	}()
	v9 := "INSERT INTO workflows(slug,app_name,target_kind,intent,beats_json,standard_json,approved_by_user,max_rounds,created_at) VALUES (?1,?2,?3,?4,?5,?6,0,?7,?8) ON CONFLICT(slug) DO UPDATE SET app_name=excluded.app_name,target_kind=excluded.target_kind,intent=excluded.intent,beats_json=excluded.beats_json,standard_json=excluded.standard_json,approved_by_user=0,approved_at=NULL,approval_note='',max_rounds=excluded.max_rounds"
	v4 := ParamText{p.Slug}
	v3, _ := o.Fields.Get("--app")
	v6 := ParamText{rt.Trim(v3)}
	v5, ok3 := o.Fields.Get("--kind")
	if !ok3 {
		v5 = "web"
	}
	v8 := ParamText{v5}
	v7, _ := o.Fields.Get("--intent")
	if err := executeBound(db, v9, []Param{v4, v6, v8, ParamText{rt.Trim(v7)}, ParamText{jsonx.Encode(o.Beats)}, ParamText{orderedJSON(rulesObj(standard))}, ParamInteger{max(1, o.Cap)}, ParamReal{boardNow(h)}}); err != nil {
		return err
	}
	if err := executeBound(db, "DELETE FROM rehearsals WHERE slug=?1", []Param{ParamText{p.Slug}}); err != nil {
		return err
	}
	if err := execute(db, "COMMIT"); err != nil {
		return err
	}
	return nil
}

func e2eRehNext(db int, slug string) (int64, error) {
	stmt, err := prepareBound(db, "SELECT COALESCE(MAX(version),0)+1 FROM rehearsals WHERE slug=?1", []Param{ParamText{slug}})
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
		return 0, DbError{Message: "missing rehearsal version"}
	}
	return SqliteNumber(stmt, 0), nil
}

func e2eRehRecord(h *Host, db int, p RehPaths, o RehOptions) (err error) {
	v, _ := o.Fields.Get("--video")
	video, sha, size, err := e2eRehHash(h, p.Root, v, true)
	if err != nil {
		return err
	}
	var compared []string
	for _, path := range o.Refs {
		rel, _, _, err := e2eRehHash(h, p.Root, path, false)
		if err != nil {
			return err
		}
		if !slices.Contains(compared, rel) {
			compared = append(compared, rel)
		}
	}
	rt.Sort(compared)
	if err := execute(db, "BEGIN IMMEDIATE"); err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = execute(db, "ROLLBACK")
		}
	}()
	v2, err := e2eRehFlow(db, p.Slug)
	if err != nil {
		return err
	}
	if v2 == nil {
		return DbError{Message: "workflow " + simDebug(p.Slug) + " not found; run init first"}
	}
	flow := *v2
	version, err := e2eRehNext(db, p.Slug)
	if err != nil {
		return err
	}
	if version > flow.Cap {
		return DbError{Message: "rehearsal round cap reached (" + strconv.FormatInt(flow.Cap, 10) + "); review blockers with user before extending"}
	}
	v4 := slices.Clone(o.Beats)
	v3, _ := o.Fields.Get("--video-notes")
	v6 := rt.Trim(v3)
	v5, ok3 := o.Fields.Get("--critic-verdict")
	if !ok3 {
		v5 = "revise"
	}
	v7, _ := o.Fields.Get("--critic-notes")
	v9 := rt.Trim(v7)
	v8, _ := o.Fields.Get("--provenance-receipt")
	run := RehRun{
		Version:     version,
		Video:       video,
		Sha:         sha,
		Duration:    o.Duration,
		Covered:     v4,
		AutoOK:      o.AutoOK,
		Watched:     o.Watched,
		Notes:       v6,
		Critic:      v5,
		Defects:     o.Defects,
		CriticNotes: v9,
		Provenance:  rt.Trim(v8),
		Compared:    compared,
	}
	failed, _ := e2eRehChecks(h, p.Root, flow, run, true)
	passed := len(failed) == 0 && run.Defects == 0
	v28 := "INSERT INTO rehearsals(slug,version,video_path,video_sha256,video_bytes,video_duration_sec,desktop_width,mobile_width,beats_covered_json,automated_gate_ok,watched_full_video,video_notes,critic_verdict,open_p0_p1,critic_notes,passed,provenance_receipt,compared_refs_json,created_at) VALUES (?1,?2,?3,?4,?5,?6,?7,?8,?9,?10,?11,?12,?13,?14,?15,?16,?17,?18,?19)"
	v11 := ParamText{p.Slug}
	v12 := ParamInteger{version}
	v13 := ParamText{run.Video}
	v14 := ParamText{run.Sha}
	v15 := ParamInteger{size}
	v16 := ParamReal{run.Duration}
	v17 := ParamInteger{o.Desktop}
	v18 := ParamInteger{o.Mobile}
	v19 := ParamText{jsonx.Encode(run.Covered)}
	var v10 int64
	if run.AutoOK {
		v10 = 1
	} else {
		v10 = 0
	}
	v21 := ParamInteger{v10}
	var v20 int64
	if run.Watched {
		v20 = 1
	} else {
		v20 = 0
	}
	v23 := ParamInteger{v20}
	v24 := ParamText{run.Notes}
	v25 := ParamText{run.Critic}
	v26 := ParamInteger{run.Defects}
	v27 := ParamText{run.CriticNotes}
	var v22 int64
	if passed {
		v22 = 1
	} else {
		v22 = 0
	}
	if err := executeBound(db, v28, []Param{v11, v12, v13, v14, v15, v16, v17, v18, v19, v21, v23, v24, v25, v26, v27, ParamInteger{v22}, ParamText{run.Provenance}, ParamText{jsonx.Encode(run.Compared)}, ParamReal{boardNow(h)}}); err != nil {
		return err
	}
	if err := execute(db, "COMMIT"); err != nil {
		return err
	}
	return nil
}
