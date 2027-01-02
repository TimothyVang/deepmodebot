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

type LeaseRequest struct {
	History    string
	Output     string
	Markers    []string
	Candidates []LeaseCase
	Excluded   []jsonx.Value
	Blocked    [][]string
}

func leasePrivate(h *Host, root, path string) (string, error) {
	full, err := realPath(h, nativeJoin(root, path))
	if err != nil {
		return "", UsageError{Message: "cannot resolve private path"}
	}
	v, err := inside(h, full, root)
	if err != nil {
		v = true
	}
	if v {
		v2, _ := inside(h, full, nativeJoin(root, ".scratch"))
		if !v2 {
			return "", UsageError{Message: "private corpus and history must be outside the repository or in .scratch"}
		}
	}
	return full, nil
}

func leaseToken(h *Host) (string, error) {
	bytesValue, err := h.Random.Bytes(16)
	if err != nil {
		return "", UsageError{Message: "cannot generate lease identity"}
	}
	hValue := hex.EncodeToString(bytesValue)
	variant := "89ab"[int(bytesValue[8]%4)]
	id := hValue[:12] + "4" + hValue[13:16]
	id += string(rune(uint32(uint32(variant))))
	return id + hValue[17:], nil
}

func leaseMarker(source string) string {
	flavor := rt.HostFlavor()
	name, _ := rt.FileNameIn(flavor, source)
	v, _ := rt.ParentPathIn(flavor, source)
	return nativeJoin(v, "."+name+".lease-history")
}

func leaseRequest(h *Host, root string, poolName, historyName string, opt ImpactPlanOptions) (LeaseRequest, error) {
	pool, err := leasePrivate(h, root, poolName)
	if err != nil {
		return LeaseRequest{}, err
	}
	history, err := leasePrivate(h, root, historyName)
	if err != nil {
		return LeaseRequest{}, err
	}
	v, err := inside(h, history, pool)
	if err != nil {
		v = true
	}
	if v {
		return LeaseRequest{}, UsageError{Message: "history must be separate from the incoming pool"}
	}
	var sources []string
	var markers []string
	if wsIsDir(h, pool) {
		markers = append(markers, nativeJoin(pool, ".lease-history"))
		v2, err := h.Fs.List(pool)
		if err != nil {
			return LeaseRequest{}, UsageError{Message: "cannot list incoming pool"}
		}
		for _, entry := range v2 {
			if strings.HasSuffix(entry.Name, ".json") {
				v3, err := leasePrivate(h, root, nativeJoin(pool, entry.Name))
				if err != nil {
					return LeaseRequest{}, err
				}
				sources = append(sources, v3)
			}
		}
		rt.Sort(sources)
		if len(sources) == 0 {
			return LeaseRequest{}, UsageError{Message: "incoming pool is empty"}
		}
	} else {
		sources = append(sources, pool)
	}
	for _, path := range sources {
		marker := leaseMarker(path)
		if !slices.Contains(markers, marker) {
			markers = append(markers, marker)
		}
	}
	standard := "evals/impact/corpus.json"
	publicPath := nativeJoin(root, standard)
	if !fileExists(h, publicPath) {
		publicPath = nativeJoin(rt.Or(assetsRoot(h), root), standard)
	}
	var excluded []jsonx.Value
	var blocked [][]string
	index, err := leaseUnicode(h)
	if err != nil {
		return LeaseRequest{}, err
	}
	paths := []string{publicPath}
	for _, name := range opt.Excluded {
		paths = append(paths, nativeJoin(root, name))
	}
	for _, path2 := range paths {
		v2, err := impactReadCorpus(h, path2)
		if err != nil {
			return LeaseRequest{}, err
		}
		v3, err := impactSummaryArray(v2, "corpus must be a JSON array: "+path2)
		if err != nil {
			return LeaseRequest{}, err
		}
		for _, item := range v3 {
			v4, err := leaseFingerprint(item, index)
			if err != nil {
				return LeaseRequest{}, err
			}
			blocked = append(blocked, v4)
			excluded = append(excluded, item)
		}
	}
	candidates, err := leaseCandidates(h, sources, index, opt.Seed)
	if err != nil {
		return LeaseRequest{}, err
	}
	dir, err := leasePrivate(h, root, history+".reservations")
	if err != nil {
		return LeaseRequest{}, err
	}
	v2, err := inside(h, dir, pool)
	if err != nil {
		v2 = true
	}
	if v2 {
		return LeaseRequest{}, UsageError{Message: "reservation output must be separate from the incoming pool"}
	}
	if err := f2pMkdir(h, dir); err != nil {
		return LeaseRequest{}, err
	}
	v3, err := leaseToken(h)
	if err != nil {
		return LeaseRequest{}, err
	}
	output := nativeJoin(dir, v3+".json")
	return LeaseRequest{History: history, Output: output, Markers: markers, Candidates: candidates, Excluded: excluded, Blocked: blocked}, nil
}

func leaseWrite(h *Host, path, line string, initial bool) error {
	file := path
	var fd *sys.File
	if initial {
		v, err := h.Fs.OpenMode(file, sys.OpenCreateNew, 384)
		if err != nil {
			return err
		}
		fd = v
	} else {
		v, err := h.Fs.OpenMode(file, sys.OpenAppend, 384)
		if err != nil {
			return err
		}
		fd = v
	}
	defer func() {
		_ = h.Fs.Close(fd)
	}()
	if err := h.Fs.WriteAll(fd, []byte(line+"\n")); err != nil {
		return err
	}
	if err := h.Fs.Sync(fd, sys.SyncStable); err != nil {
		return err
	}
	return nil
}

func leaseHistory(db int) ([][]string, error) {
	if err := execute(db, "CREATE TABLE IF NOT EXISTS leases (id TEXT NOT NULL, prompt TEXT NOT NULL, oracle TEXT NOT NULL, files TEXT NOT NULL, reference TEXT NOT NULL)"); err != nil {
		return nil, err
	}
	stmt, err := prepare(db, "SELECT id, prompt, oracle, files, reference FROM leases ORDER BY rowid")
	if err != nil {
		return nil, err
	}
	defer func() {
		SqliteFinalize(stmt)
	}()
	var previous [][]string
	for {
		v, err := nextRow(db, stmt)
		if err != nil {
			return nil, err
		}
		if !v {
			break
		}
		previous = append(previous, []string{columnText(stmt, 0), columnText(stmt, 1), columnText(stmt, 2), columnText(stmt, 3), columnText(stmt, 4)})
	}
	return previous, nil
}

func leaseIdentity(db int, path, token string) (string, error) {
	if err := execute(db, "CREATE TABLE IF NOT EXISTS history_identity (singleton INTEGER PRIMARY KEY CHECK(singleton=1), identity TEXT NOT NULL)"); err != nil {
		return "", err
	}
	if err := executeBound(db, "INSERT OR IGNORE INTO history_identity VALUES (1, ?)", []Param{ParamText{token}}); err != nil {
		return "", err
	}
	stmt, err := prepare(db, "SELECT identity FROM history_identity WHERE singleton=1")
	if err != nil {
		return "", err
	}
	defer func() {
		SqliteFinalize(stmt)
	}()
	v, err := nextRow(db, stmt)
	if err != nil {
		return "", err
	}
	if !v {
		return "", DbError{Message: "missing lease history identity"}
	}
	var normalized string
	if sys.Target() == sys.Windows {
		normalized = httpCatalogLower(rt.Replace(path, "/", "\\"))
	} else {
		normalized = path
	}
	return reviewScoreDigest(outcomeModelList([]string{columnText(stmt, 0), normalized})), nil
}

func leaseDigest(rows [][]string) string {
	var data []jsonx.Value
	for _, row := range rows {
		data = append(data, outcomeModelList(row))
	}
	return reviewScoreDigest(tourRows(data))
}

func leaseCommitment(identity string, rows [][]string) string {
	return impactCanonical(tourRows([]jsonx.Value{cockpitStr(identity), cockpitNum(len(rows)), cockpitStr(leaseDigest(rows))}), true, false)
}

func leaseCheckMarker(h *Host, path, identity string, rows [][]string) error {
	stat, err := h.Fs.Lstat(path)
	if err != nil {
		if failure, ok := err.(sys.IoError); ok && failure.Kind == sys.NotFound {
			if err := leaseWrite(h, path, leaseCommitment(identity, rows), true); err != nil {
				return err
			}
			return nil
		}
		return err
	}
	if stat.Kind != sys.KindFile {
		return UsageError{Message: "unsafe lease marker"}
	}
	v, err := h.Fs.ReadText(path)
	if err != nil {
		return UsageError{Message: "incomplete lease marker"}
	}
	lines := outcomeLines(v)
	last, ok := rt.Pop(&lines)
	if !ok {
		return UsageError{Message: "incomplete lease marker"}
	}
	v2, err := jsonx.Parse(last)
	if err != nil {
		v2 = jsonx.Value{}
	}
	fields, err := impactSummaryArray(v2, "invalid lease marker")
	if err != nil {
		return err
	}
	if len(fields) != 3 || rt.Or(fields[0].AsString(), "") != identity {
		return UsageError{Message: "private pool is bound to a different lease history"}
	}
	count := rt.Or(fields[1].AsInt(), math.MaxInt)
	if count > len(rows) || rt.Or(fields[2].AsString(), "") != leaseDigest(rt.Clone(rows[0:count])) {
		return UsageError{Message: "lease history was rolled back or altered"}
	}
	return nil
}

func leaseTransaction(h *Host, req LeaseRequest) (_ jsonx.Value, err error) {
	db, err := openDB(req.History, false)
	if err != nil {
		return jsonx.Value{}, err
	}
	defer func() {
		SqliteClose(db)
	}()
	if err := execute(db, "PRAGMA busy_timeout=60000; PRAGMA synchronous=FULL; BEGIN IMMEDIATE"); err != nil {
		return jsonx.Value{}, err
	}
	defer func() {
		if err != nil {
			_ = execute(db, "ROLLBACK")
		}
	}()
	rows, err := leaseHistory(db)
	if err != nil {
		return jsonx.Value{}, err
	}
	selected, err := leaseChoose(req.Candidates, req.Blocked, rows)
	if err != nil {
		return jsonx.Value{}, err
	}
	var tasks []jsonx.Value
	for _, item := range selected {
		tasks = append(tasks, item.Task)
	}
	corpus := tourRows(tasks)
	if _, err := impactCases(corpus, req.Excluded); err != nil {
		return jsonx.Value{}, err
	}
	v, err := leaseToken(h)
	if err != nil {
		return jsonx.Value{}, err
	}
	identity, err := leaseIdentity(db, req.History, v)
	if err != nil {
		return jsonx.Value{}, err
	}
	for _, path := range req.Markers {
		if err := leaseCheckMarker(h, path, identity, rows); err != nil {
			return jsonx.Value{}, err
		}
	}
	for _, item2 := range selected {
		var params []Param
		for _, field := range item2.Fingerprint {
			params = append(params, ParamText{field})
		}
		if err := executeBound(db, "INSERT INTO leases VALUES (?, ?, ?, ?, ?)", params); err != nil {
			return jsonx.Value{}, err
		}
		rows = append(rows, slices.Clone(item2.Fingerprint))
	}
	commitment := leaseCommitment(identity, rows)
	for _, path2 := range req.Markers {
		if err := leaseWrite(h, path2, commitment, false); err != nil {
			return jsonx.Value{}, err
		}
	}
	if err := execute(db, "COMMIT"); err != nil {
		return jsonx.Value{}, err
	}
	return corpus, nil
}

func leaseReserve(h *Host, root string, pool, history string, opt ImpactPlanOptions) (string, error) {
	req, err := leaseRequest(h, root, pool, history, opt)
	if err != nil {
		return "", err
	}
	// A lost output must never make a committed batch available again.
	if err := func() error {
		corpus, err := leaseTransaction(h, req)
		if err != nil {
			return err
		}
		if err := leaseWrite(h, req.Output, prettyJSON(corpus.Encode()), true); err != nil {
			return err
		}
		return nil
	}(); err != nil {
		switch failure := err.(type) {
		case DbError:
			return "", UsageError{Message: failure.Message}
		case sys.IoError:
			return "", UsageError{Message: gateMapError(failure.Kind)}
		default:
			return "", err
		}
	}
	return req.Output, nil
}
