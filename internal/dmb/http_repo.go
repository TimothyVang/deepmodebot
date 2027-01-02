package dmb

import (
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

const studioRepoLimit int = 1048576

// Resolve each fixed path component, including missing destinations. Reject
// dangling links and links to a directory outside the selected repository.
func httpRepoPath(h *Host, repo, relative string) (string, error) {
	path := repo
	for _, part := range rt.Split(relative, "/") {
		next := nativeJoin(path, part)
		info, err := h.Fs.Lstat(next)
		if err != nil {
			if failure, ok := err.(sys.IoError); ok && failure.Kind == sys.NotFound {
				path = next
				continue
			}
			return "", DbError{Message: "cannot inspect workspace path"}
		}
		if info.Kind == sys.KindSymlink && rt.Try(h.Fs.Resolve(next)).Err != nil {
			return "", DbError{Message: "dangling symlink rejected"}
		}
		v, err := realPath(h, next)
		if err != nil {
			return "", DbError{Message: "cannot resolve workspace path"}
		}
		path = v
		v2, _ := inside(h, path, repo)
		if !v2 {
			return "", DbError{Message: "path escapes workspace via symlink"}
		}
	}
	return path, nil
}

func httpRepoFile(h *Host, repo, path string) *[]byte {
	info, err := h.Fs.Stat(path)
	if err != nil {
		return nil
	}
	ok := info.Kind != sys.KindFile || info.Len > studioRepoLimit
	if !ok {
		v, _ := inside(h, path, repo)
		ok = !v
	}
	if ok {
		return nil
	}
	fd, err := h.Fs.Open(path, sys.OpenRead)
	if err != nil {
		return nil
	}
	defer func() {
		_ = h.Fs.Close(fd)
	}()
	opened, err := h.Fs.StatFd(fd)
	if err != nil {
		return nil
	}
	ok2 := opened.Kind != sys.KindFile || opened.Len > studioRepoLimit || opened.Inode != info.Inode || opened.InodeHi != info.InodeHi || opened.Dev != info.Dev
	if !ok2 {
		v2, _ := inside(h, path, repo)
		ok2 = !v2
	}
	if ok2 {
		return nil
	}
	data := []byte(nil)
	for len(data) <= studioRepoLimit {
		n, err := h.Fs.ReadSomeMax(fd, &data, studioRepoLimit+1-len(data))
		if err != nil {
			return nil
		}
		if n == 0 {
			return new(data)
		}
	}
	return nil
}

func httpRepoContent(data []byte, textFallback bool) string {
	if result := rt.Try(rt.Text(data)); result.Err == nil {
		if result2 := rt.Try(jsonx.Parse(result.Value)); result2.Err == nil {
			return orderedJSON(result2.Value)
		}
	}
	if textFallback {
		return jsonx.Encode(rt.Lossy(data))
	}
	return "null"
}

func httpRepoSim(h *Host, repo, dir string) HttpResponse {
	entries, err := h.Fs.List(dir)
	if err != nil {
		return httpJSON(200, "{\"dir\":"+jsonx.Encode(dir)+`,"exists":false,"files":[]}`)
	}
	var files []string
	for _, entry := range entries {
		full, err := h.Fs.Resolve(nativeJoin(dir, entry.Name))
		if err != nil {
			continue
		}
		if found := httpRepoFile(h, repo, full); found != nil {
			files = append(files, "{\"content\":"+httpRepoContent(*found, true)+",\"name\":"+jsonx.Encode(entry.Name)+"}")
		}
	}
	return httpJSON(200, "{\"dir\":"+jsonx.Encode(dir)+`,"exists":true,"files":[`+strings.Join(files, ",")+"]}")
}

func httpRepoRules(h *Host, repo, path string) HttpResponse {
	ledger := httpRepoFile(h, repo, path)
	var content string
	if ledger != nil {
		content = httpRepoContent(*ledger, false)
	} else {
		content = "null"
	}
	return httpJSON(200, "{\"exists\":"+strconv.FormatBool(ledger != nil)+",\"ledger\":"+content+",\"path\":"+jsonx.Encode(path)+"}")
}

type RepoMemoryRow struct {
	Content   string `json:"content,required"`
	ID        int64  `json:"id,required"`
	Key       string `json:"key,required"`
	Kind      string `json:"kind,required"`
	Priority  int64  `json:"priority,required"`
	Source    string `json:"source,required"`
	Tags      string `json:"tags,required"`
	UpdatedAt string `json:"updated_at,required"`
}

type RepoAuditRow struct {
	Categories string `json:"categories,required"`
	CreatedAt  string `json:"created_at,required"`
	Key        string `json:"key,required"`
}

func httpMemoryRows(db int, search string) (string, error) {
	sql := "SELECT id,key,kind,content,priority,COALESCE(tags,''),COALESCE(source,''),updated_at FROM memories"
	var args []Param
	if !(search == "") {
		sql += " WHERE content LIKE ?1 OR key LIKE ?1 OR tags LIKE ?1"
		args = append(args, ParamText{"%" + search + "%"})
	}
	sql += " ORDER BY updated_at DESC LIMIT 80"
	stmt, err := prepareBound(db, sql, args)
	if err != nil {
		return "", err
	}
	defer func() {
		SqliteFinalize(stmt)
	}()
	var rows []string
	for {
		v, err := nextRow(db, stmt)
		if err != nil {
			return "", err
		}
		if !v {
			break
		}
		rows = append(rows, jsonx.Encode(RepoMemoryRow{
			ID:        SqliteNumber(stmt, 0),
			Key:       columnText(stmt, 1),
			Kind:      columnText(stmt, 2),
			Content:   columnText(stmt, 3),
			Priority:  SqliteNumber(stmt, 4),
			Tags:      columnText(stmt, 5),
			Source:    columnText(stmt, 6),
			UpdatedAt: columnText(stmt, 7),
		}))
	}
	return "[" + strings.Join(rows, ",") + "]", nil
}

func httpMemoryAudits(db int) (string, error) {
	stmt, err := prepare(db, "SELECT key,categories,created_at FROM memory_audit ORDER BY created_at DESC LIMIT 40")
	if err != nil {
		return "", err
	}
	defer func() {
		SqliteFinalize(stmt)
	}()
	var rows []string
	for {
		v, err := nextRow(db, stmt)
		if err != nil {
			return "", err
		}
		if !v {
			break
		}
		rows = append(rows, jsonx.Encode(RepoAuditRow{Key: columnText(stmt, 0), Categories: columnText(stmt, 1), CreatedAt: columnText(stmt, 2)}))
	}
	return "[" + strings.Join(rows, ",") + "]", nil
}

func httpRepoMemory(h *Host, path string, req HttpRequest) (HttpResponse, error) {
	encoded := jsonx.Encode(path)
	v2, err := func() (bool, error) {
		v, err := h.Fs.Stat(path)
		if err != nil {
			return false, err
		}
		return v.Kind == sys.KindFile, nil
	}()
	if err != nil {
		switch err.(type) {
		case sys.IoError:
			v2 = false
		}
	}
	if !v2 {
		return httpJSON(200, `{"audits":[],"db_path":`+encoded+`,"exists":false,"records":[]}`), nil
	}
	db, err := openDB(path, true)
	if err != nil {
		return HttpResponse{}, err
	}
	defer func() {
		SqliteClose(db)
	}()
	v3, _ := req.Query.Get("q")
	search := rt.Trim(v3)
	rows, err := httpMemoryRows(db, search)
	if err != nil {
		rows = "[]"
	}
	audits, err := httpMemoryAudits(db)
	if err != nil {
		audits = "[]"
	}
	return httpJSON(200, "{\"audits\":"+audits+",\"db_path\":"+encoded+`,"exists":true,"records":`+rows+"}"), nil
}

func httpRepo(h *Host, server StudioMcp, req HttpRequest) (*HttpResponse, error) {
	var relative string
	switch req.Path {
	case "/api/studio/memory", "/api/memory":
		relative = ".scratch/deepmode-memory.db"
	case "/api/studio/sim":
		relative = ".deepmodebot/sim"
	case "/api/studio/rules", "/api/rules":
		relative = ".deepmodebot/rules/ledger.json"
	default:
		return nil, nil
	}
	if req.Method != "GET" && req.Method != "HEAD" {
		return new(HttpResponse{Status: 405, ContentType: ""}), nil
	}
	v, _ := req.Query.Get("repo")
	repo, err := httpThreadRepo(h, server.Cfg, v)
	if err != nil {
		failure := err.(DbError)
		return new(httpError(403, failure.Message)), nil
	}
	if repo == "" {
		return new(httpError(403, "no repo_root configured on server")), nil
	}
	path, err := httpRepoPath(h, repo, relative)
	if err != nil {
		failure := err.(DbError)
		return new(httpError(403, failure.Message)), nil
	}
	switch req.Path {
	case "/api/studio/memory", "/api/memory":
		v2, err := httpRepoMemory(h, path, req)
		if err != nil {
			return nil, err
		}
		return new(v2), nil
	case "/api/studio/sim":
		return new(httpRepoSim(h, repo, path)), nil
	default:
		return new(httpRepoRules(h, repo, path)), nil
	}
}
