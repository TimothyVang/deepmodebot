package dmb

import (
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type RuleDecision struct {
	Repo     string `json:"repo"`
	RuleID   string `json:"rule_id"`
	Decision string `json:"decision"`
	Note     string `json:"note"`
}

func decisionFields(value jsonx.Value) rt.Map[string, jsonx.Value] {
	var fields rt.Map[string, jsonx.Value]
	if value.IsObject() {
		keys := value.Keys()
		values := value.Items()
		for i := range len(keys) {
			fields.Insert(keys[i], values[i])
		}
	}
	return fields
}

func decisionLedger(h *Host, current jsonx.Value, decision RuleDecision) (string, error) {
	fields := decisionFields(current)
	if !current.IsObject() {
		v, err := jsonx.Parse("1")
		if err != nil {
			return "", err
		}
		fields.Insert("schema_version", v)
		v2, err := jsonx.Parse("[]")
		if err != nil {
			return "", err
		}
		fields.Insert("history", v2)
	}
	v, _ := fields.Get("entries")
	entries := decisionFields(v)
	old, _ := entries.Get(decision.RuleID)
	entry := decisionFields(old)
	if !old.IsObject() {
		entry.Insert("id", jsonx.String(decision.RuleID))
	}
	entry.Insert("status", jsonx.String(decision.Decision))
	entry.Insert("decided_at", jsonx.String(traceIso(h.Clock.Wall())))
	entry.Insert("decided_via", jsonx.String("deepmode-studio"))
	if !(decision.Note == "") {
		entry.Insert("note", jsonx.String(decision.Note))
	}
	v2, err := jsonx.Parse(jsonx.Encode(entry))
	if err != nil {
		return "", err
	}
	entries.Insert(decision.RuleID, v2)
	v3, err := jsonx.Parse(jsonx.Encode(entries))
	if err != nil {
		return "", err
	}
	fields.Insert("entries", v3)
	updated, err := jsonx.Parse(jsonx.Encode(fields))
	if err != nil {
		return "", err
	}
	return prettyJSON(orderedJSON(updated)) + "\n", nil
}

func httpDecide(h *Host, server StudioMcp, req HttpRequest) HttpResponse {
	if req.Method != "POST" {
		return httpError(405, "POST required")
	}
	if len(req.Body) > 2097152 {
		return httpError(400, "length limit exceeded")
	}
	invalid := "valid rule_id and decision required"
	args, err := jsonx.Decode[RuleDecision](req.Body)
	if err != nil {
		return httpError(400, invalid)
	}
	id := args.RuleID
	if rt.Trim(id) == "" || strings.Contains(id, "..") || strings.Contains(id, "\n") || strings.Contains(id, "\r") || strings.Contains(id, "\x00") {
		return httpError(400, invalid)
	}
	if args.Decision != "approved" && args.Decision != "rejected" {
		return httpError(400, "decision must be approved or rejected")
	}
	repo, err := httpThreadRepo(h, server.Cfg, args.Repo)
	if err != nil {
		failure := err.(DbError)
		return httpError(403, failure.Message)
	}
	if repo == "" {
		return httpError(403, "no repo_root configured on server")
	}
	relative := ".deepmodebot/rules/ledger.json"
	path, err := httpRepoPath(h, repo, relative)
	if err != nil {
		failure := err.(DbError)
		return httpError(403, failure.Message)
	}
	var current jsonx.Value = jsonx.Value{}
	exists, err := h.Fs.Exists(path)
	if err != nil {
		return httpError(403, "cannot inspect ledger")
	}
	if exists {
		info, err := h.Fs.Stat(path)
		if err != nil {
			return httpError(403, "cannot inspect ledger")
		}
		if info.Kind != sys.KindFile {
			return httpError(403, "target path is not a regular file")
		}
		if info.Len > studioRepoLimit {
			return httpError(413, "file exceeds "+strconv.Itoa(studioRepoLimit)+" byte limit")
		}
		found := httpRepoFile(h, repo, path)
		if found == nil {
			return httpError(403, "cannot read ledger")
		}
		if result := rt.Try(rt.Text(*found)); result.Err == nil {
			v, err := jsonx.Parse(result.Value)
			if err != nil {
				v = jsonx.Value{}
			}
			current = v
		}
	}
	output, err := decisionLedger(h, current, args)
	if err != nil {
		return httpError(500, "cannot serialize ledger")
	}
	parent, err := rt.ParentPathIn(rt.HostFlavor(), path)
	if err != nil {
		return httpError(403, "invalid ledger path")
	}
	if err := h.Fs.MakeDirAll(parent); err != nil {
		return httpError(500, "cannot create rules directory")
	}
	target, err := httpRepoPath(h, repo, relative)
	if err != nil {
		failure := err.(DbError)
		return httpError(403, failure.Message)
	}
	ok := target != path
	if !ok {
		v, _ := inside(h, target, repo)
		ok = !v
	}
	if ok {
		return httpError(403, "ledger path changed while opening")
	}
	if result := rt.Try(h.Fs.Lstat(target)); result.Err == nil && result.Value.Kind != sys.KindFile {
		return httpError(403, "ledger path is not a regular file")
	}
	if err := h.Fs.WriteAtomic(target, []byte(output)); err != nil {
		return httpError(500, "cannot write ledger")
	}
	return httpJSON(200, "{\"decision\":"+jsonx.Encode(args.Decision)+`,"ok":true,"rule_id":`+jsonx.Encode(id)+"}")
}
