package dmb

import (
	"encoding/hex"
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type LedgerArgs struct {
	Root              string
	Slug              string
	StateDir          *string
	Goal              string
	VerifyCmd         string
	Artifact          string
	Receipt           string
	Notes             string
	Model             string
	SignerName        string
	Transcript        *string
	Gates             []string
	References        []string
	Thresholds        []string
	RequiredProducers []string
	TrustedPubkeys    []string
	Artifacts         []string
	Inputs            []string
	Renders           []string
	Force             bool
	Strict            bool
	JSON              bool
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *LedgerArgs) SetDefaults() {
	v.Root = "."
	v.Model = "@smol"
}

type LedgerFile struct {
	Path string
	Sha  string
	Size int
}

func ledgerNorm(raw string) string {
	path := rt.Replace(rt.Trim(raw), "\\", "/")
	for strings.HasPrefix(path, "./") {
		path = path[2:len(path)]
	}
	for strings.HasPrefix(path, "/") {
		path = path[1:len(path)]
	}
	return path
}

func ledgerHash(h *Host, root, raw string) (LedgerFile, error) {
	path := ledgerNorm(raw)
	if path == "" || slices.Contains(rt.Split(path, "/"), "..") || sys.Target() == sys.Windows && strings.Contains(path, ":") {
		return LedgerFile{}, DbError{Message: "invalid repo-relative path: " + jsonx.Encode(raw)}
	}
	missing := "missing required file: " + path
	base, err := realPath(h, root)
	if err != nil {
		return LedgerFile{}, DbError{Message: missing}
	}
	file := base
	for _, segment := range rt.Split(path, "/") {
		if segment == "." || segment == "" {
			continue
		}
		file = nativeJoin(file, segment)
		info, err := h.Fs.Lstat(file)
		if err != nil {
			return LedgerFile{}, DbError{Message: missing}
		}
		if info.Kind == sys.KindSymlink {
			return LedgerFile{}, DbError{Message: "not a regular file (symlinks rejected): " + path}
		}
	}
	v, _ := inside(h, file, base)
	if !v {
		return LedgerFile{}, DbError{Message: "path escapes project root: " + jsonx.Encode(raw)}
	}
	if !f2pRegular(h, file) {
		return LedgerFile{}, DbError{Message: "not a regular file (symlinks rejected): " + path}
	}
	data, err := h.Fs.Read(file)
	if err != nil {
		failure := err.(sys.IoError)
		return LedgerFile{}, DbError{Message: "read " + path + ": " + gateMapError(failure.Kind)}
	}
	return LedgerFile{Path: path, Sha: hex.EncodeToString(rt.SHA256(data)), Size: len(data)}, nil
}

func ledgerDir(h *Host, root, slug string, stateDir *string) (string, error) {
	if !gapSlug(slug) {
		return "", DbError{Message: "invalid slug " + jsonx.Encode(slug) + ": use lowercase kebab-case"}
	}
	found := stateDir
	if found == nil {
		found = new(rt.Or(h.Env.Var("DEEPMODEBOT_REWARD_STATE_DIR"), ""))
	}
	external := *found
	base := ""
	dir := ""
	label := "project root"
	if stateDir != nil || !(rt.Trim(external) == "") {
		v, err := realPath(h, external)
		if err != nil {
			return "", DbError{Message: "invalid state_dir: " + external}
		}
		base = v
		dir = nativeJoin(base, slug)
		label = "state_dir"
	} else {
		v, err := realPath(h, root)
		if err != nil {
			return "", DbError{Message: "invalid root: " + root}
		}
		base = v
		scratch, err := scratchDir(h, base)
		if err != nil {
			switch failure := err.(type) {
			case sys.IoError:
				return "", DbError{Message: gateMapError(failure.Kind)}
			default:
				return "", err
			}
		}
		dir = nativeJoin(nativeJoin(scratch, "reward-guard"), slug)
	}
	v2, _ := inside(h, dir, base)
	if !v2 {
		return "", DbError{Message: "slug escapes " + label + ": " + slug}
	}
	if err := h.Fs.MakeDirAll(dir); err != nil {
		failure := err.(sys.IoError)
		return "", DbError{Message: gateMapError(failure.Kind)}
	}
	return dir, nil
}

func ledgerDB(h *Host, path string) (int, error) {
	if cqSymlink(h, path) {
		return 0, DbError{Message: "refusing symlinked reward DB: " + path}
	}
	db, err := openDB(path, false)
	if err != nil {
		return 0, err
	}
	schema := "CREATE TABLE IF NOT EXISTS contracts ( slug TEXT PRIMARY KEY, goal_text TEXT NOT NULL DEFAULT '', verify_cmd TEXT NOT NULL DEFAULT '', gates_json TEXT NOT NULL, references_json TEXT NOT NULL, thresholds_json TEXT NOT NULL, required_producers_json TEXT NOT NULL, trusted_pubkeys_json TEXT NOT NULL DEFAULT '{}', required_artifacts_json TEXT NOT NULL, created_at REAL NOT NULL ); "
	schema += "CREATE TABLE IF NOT EXISTS provenance_receipts ( id INTEGER PRIMARY KEY AUTOINCREMENT, slug TEXT NOT NULL, artifact_path TEXT NOT NULL, artifact_sha256 TEXT NOT NULL, artifact_bytes INTEGER NOT NULL, raw_sha256 TEXT NOT NULL, producer TEXT NOT NULL, job_id TEXT NOT NULL, receipt_path TEXT NOT NULL, receipt_sha256 TEXT NOT NULL, signature_scheme TEXT NOT NULL, inputs_json TEXT NOT NULL, notes TEXT NOT NULL DEFAULT '', created_at REAL NOT NULL, UNIQUE(slug, artifact_path), FOREIGN KEY(slug) REFERENCES contracts(slug) ON DELETE CASCADE ); "
	schema += "CREATE TABLE IF NOT EXISTS judge_verdicts ( id INTEGER PRIMARY KEY AUTOINCREMENT, slug TEXT NOT NULL, artifact_path TEXT NOT NULL, artifact_sha256 TEXT NOT NULL, judge_model TEXT NOT NULL, credential_id TEXT NOT NULL, transcript_path TEXT NOT NULL, transcript_sha256 TEXT NOT NULL, renders_json TEXT NOT NULL, compared_refs_json TEXT NOT NULL, verdict TEXT NOT NULL, open_p0_p1 INTEGER NOT NULL DEFAULT 0, is_shortcut INTEGER NOT NULL DEFAULT 0, goal_match_notes TEXT NOT NULL, shortcut_audit TEXT NOT NULL, verdict_signer TEXT NOT NULL DEFAULT '', verdict_sig TEXT NOT NULL DEFAULT '', created_at REAL NOT NULL, UNIQUE(slug, artifact_path), FOREIGN KEY(slug) REFERENCES contracts(slug) ON DELETE CASCADE );"
	if err := execute(db, "PRAGMA foreign_keys=ON; PRAGMA journal_mode=WAL;"+schema); err != nil {
		failure := err.(DbError)
		SqliteClose(db)
		return 0, DbError{Message: failure.Message}
	}
	return db, nil
}
