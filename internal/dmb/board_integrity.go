package dmb

import (
	"slices"
	"strconv"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

// A passing command proves nothing when the tests behind it check nothing.
// This runs once, after a command proof passes, and never while work is under way.
type TestIntegrity struct {
	Empty    string
	Unproven string
}

var integrityExts []string = []string{".go", ".rs", ".py", ".js", ".mjs", ".cjs", ".jsx", ".ts", ".tsx"}

var integrityRules []string = []string{"test-theater-no-assert", "test-theater-tautology"}

const integrityTimeout float64 = 300.0

// An honest refactor can touch tests without a new failing one. The reason is
// logged on the board, for one spec or for all of them.
func integrityExempt(h *Host, root string, slug, id string) (bool, error) {
	db, err := boardOpen(h, root, slug)
	if err != nil {
		return false, err
	}
	defer func() {
		SqliteClose(db)
	}()
	stmt, err := prepareBound(db, "SELECT 1 FROM notes WHERE kind='decision' AND spec_id IN ('',?1) AND lower(body) LIKE 'tests exempt:%' AND length(trim(substr(body,14)))>2", []Param{ParamText{id}})
	if err != nil {
		return false, err
	}
	defer func() {
		SqliteFinalize(stmt)
	}()
	v, err := nextRow(db, stmt)
	if err != nil {
		return false, err
	}
	return v, nil
}

func integrityCreated(h *Host, root, slug string) (int64, error) {
	db, err := boardOpen(h, root, slug)
	if err != nil {
		return 0, err
	}
	defer func() {
		SqliteClose(db)
	}()
	stmt, err := prepareBound(db, "SELECT created_at FROM boards WHERE slug=?1", []Param{ParamText{slug}})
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
		return 0, DbError{Message: "missing board"}
	}
	return int64(SqliteReal(stmt, 0)), nil
}

// The commit the board started from, moved up to the merge base when the
// branch has since taken in newer upstream commits.
func integrityBase(h *Host, root string, created int64) string {
	head := rt.Trim(rt.Or(quotaGit(h, root, []string{"rev-parse", "--verify", "HEAD"}), ""))
	if head == "" {
		return ""
	}
	base := rt.Trim(rt.Or(quotaGit(h, root, []string{"rev-list", "-1", "--min-age=" + strconv.FormatInt(created, 10), "HEAD"}), ""))
	for _, branch := range []string{"origin/HEAD", "origin/main", "origin/master", "main", "master"} {
		found := slopMergeBase(h, root, branch)
		if found == nil {
			continue
		}
		if *found == head {
			continue
		}
		if base == "" || slopMergeBaseOf(h, root, base, *found) == base {
			base = *found
		}
		break
	}
	if base == "" {
		return head
	}
	return base
}

func slopMergeBaseOf(h *Host, root string, a, b string) string {
	return rt.Trim(rt.Or(quotaGit(h, root, []string{"merge-base", a, b}), ""))
}

func integrityEmpty(h *Host, root, base string) (string, error) {
	changes, err := slopChanges(h, root, false, []string{}, base)
	if err != nil {
		return "", err
	}
	for _, rel := range changes.Changed {
		if f2pIsScratch(rel) {
			continue
		}
		found := slopSource(h, root, rel, false, 1048576)
		if found == nil {
			continue
		}
		v, _ := rt.Extension(rel)
		ext := rt.AsciiLower(v)
		added := slopAdded(h, changes, rel, *found)
		for _, finding := range slopTestScan(rel, ext, *found, added, false, false).Findings {
			if slices.Contains(integrityRules, finding.Rule) {
				return rel + ":" + strconv.Itoa(finding.Line) + " is a test that checks nothing", nil
			}
		}
	}
	return "", nil
}

// Only a definite result counts against the work. A runner that is missing or
// a test that cannot load on the old code says nothing about the change.
func integrityUnproven(h *Host, root, base string) (string, error) {
	var tests rt.Map[string, []byte]
	code := false
	removed := ""
	v, err := f2pChanged(h, root, base)
	if err != nil {
		return "", err
	}
	for _, path := range v {
		if f2pIsTest(path) {
			v2, err := f2pPathAt(h, root, path)
			if err != nil {
				return "", err
			}
			v3, _ := h.Fs.Exists(v2)
			if v3 {
				v4, err := f2pReadTest(h, root, path)
				if err != nil {
					return "", err
				}
				tests.Insert(path, v4)
			} else {
				removed = path
			}
		} else if !f2pIsScratch(path) && slices.Contains(integrityExts, cqExt(path)) {
			code = true
		}
	}
	if !code {
		return "", nil
	}
	return integrityReplacementTests(h, root, base, tests, removed)
}

func integrityReplacementTests(h *Host, root, base string, tests rt.Map[string, []byte], removed string) (string, error) {
	paths := slices.Clone(tests.Keys())
	rt.Sort(paths)
	if len(paths) == 0 {
		if removed == "" {
			return "", nil
		}
		return removed + " was deleted and no test replaces it", nil
	}
	passed := ""
	for _, path2 := range paths {
		var out string
		leave, err := func() (leave bool, err error) {
			found := tests.Lookup(path2)
			if found == nil {
				return false, nil
			}
			data := *found
			v2, err := f2pCommandFor(h, root, path2, data, nil)
			if err != nil {
				return false, err
			}
			if v2 == nil {
				out = ""
				return true, nil
			}
			commands := []F2pCommand{F2pCommand{Path: path2, Runner: v2.A, Argv: v2.B, Expected: v2.C}}
			v3, err := f2pPathAt(h, root, ".scratch/tmp")
			if err != nil {
				return false, err
			}
			ws, err := f2pTemp(h, v3, "integrity-")
			if err != nil {
				return false, err
			}
			defer func() {
				f2pCleanup(h, ws)
			}()
			red, err := f2pBasePhase(h, root, base, ws, tests, commands, integrityTimeout)
			if err != nil {
				return false, err
			}
			if red.Error == "" {
				green := f2pPhase(h, root, ws, commands, integrityTimeout, false, nativeJoin(ws, "head-cargo-target"))
				if green.Error == "" {
					out = ""
					return true, nil
				}
				out = path2 + " still fails: " + green.Error
				return true, nil
			}
			if red.Error != path2+" passed on BASE" {
				out = ""
				return true, nil
			}
			passed = path2
			return false, nil
		}()
		if err != nil {
			return "", err
		}
		if leave {
			return out, nil
		}
	}
	return passed + " passed before the change too. Test the change, or log: dmb note --decision 'tests exempt: <why>'", nil
}

func integritySkipped(h *Host, message string) string {
	h.Stdio.Eprintln("note: changed tests not checked: " + message)
	return ""
}

func integrityScan(h *Host, root, slug string) (TestIntegrity, error) {
	top := rt.Trim(rt.Or(quotaGit(h, root, []string{"rev-parse", "--show-toplevel"}), ""))
	if top == "" {
		return TestIntegrity{}, nil
	}
	realValue := wsReal(h, top)
	v, err := integrityCreated(h, root, slug)
	if err != nil {
		return TestIntegrity{}, err
	}
	base := integrityBase(h, realValue, v)
	if base == "" {
		return TestIntegrity{}, nil
	}
	empty, err := integrityEmpty(h, realValue, base)
	if err != nil {
		switch failure := err.(type) {
		case UsageError:
			empty = integritySkipped(h, failure.Message)
		}
	}
	if !(empty == "") {
		return TestIntegrity{Empty: empty}, nil
	}
	unproven, err := integrityUnproven(h, realValue, base)
	if err != nil {
		switch failure := err.(type) {
		case UsageError:
			unproven = integritySkipped(h, failure.Message)
		}
	}
	return TestIntegrity{Unproven: unproven}, nil
}

// Turns a passing command proof into a failing one when the changed tests do
// not support it. `seen` keeps one scan for all rows of a run.
func boardHold(h *Host, root, slug string, row BoardSpec, proof BoardProof, seen **TestIntegrity) (BoardProof, error) {
	if !proof.Passed || row.ProofKind != "cmd" && row.ProofKind != "test" {
		return proof, nil
	}
	if *seen == nil {
		v, err := integrityScan(h, root, slug)
		if err != nil {
			return BoardProof{}, err
		}
		*seen = new(v)
	}
	found := *seen
	if found == nil {
		return proof, nil
	}
	if !(found.Empty == "") {
		return boardDemote(h, row, "proof command failed (exit 1): "+found.Empty), nil
	}
	ok := found.Unproven == ""
	if !ok {
		v2, err := integrityExempt(h, root, slug, row.ID)
		if err != nil {
			return BoardProof{}, err
		}
		ok = v2
	}
	if ok {
		return proof, nil
	}
	return boardDemote(h, row, "proof command failed (exit 1): "+found.Unproven), nil
}
