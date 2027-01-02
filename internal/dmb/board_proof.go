package dmb

import (
	"encoding/hex"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func boardLockedProof(command string, checks []BoardCheck) string {
	if len(checks) == 0 {
		return command
	}
	var definitions []string
	for _, check := range checks {
		definitions = append(definitions, "["+jsonx.Encode(check.ID)+","+jsonx.Encode(check.Label)+","+jsonx.Encode(check.ProofKind)+","+jsonx.Encode(check.ProofCmd)+"]")
	}
	return command + "\nSUBCHECKS:[" + strings.Join(definitions, ",") + "]"
}

func boardReceiptDigest(slug string, row BoardSpec, receipt string) string {
	payload := "dmb-spec-v1|" + slug + "|" + row.ID + "|" + row.ProofKind + "|" + row.ProofCmd + "|" + receipt + "|" + row.VerifiedTreeSha
	return hex.EncodeToString(rt.SHA256([]byte(payload)))
}

func boardReceiptEvidence(raw jsonx.Value, receipt string) bool {
	checks, err := jsonx.Decode[[]BoardCheck](raw.Encode())
	if err != nil {
		return false
	}
	if len(checks) == 0 {
		return true
	}
	doc, err := jsonx.Parse(receipt)
	if err != nil {
		return false
	}
	v, _ := doc.Get("subchecks")
	if !v.IsList() {
		return false
	}
	items := v.Items()
	if len(checks) != len(items) {
		return false
	}
	for i := range len(checks) {
		check := checks[i]
		if !check.Passed {
			return false
		}
		v2, _ := items[i].Get("id")
		found := v2.AsString()
		if found == nil {
			return false
		}
		id := *found
		v3, _ := items[i].Get("kind")
		found2 := v3.AsString()
		if found2 == nil {
			return false
		}
		kind := *found2
		v4, _ := items[i].Get("cmd")
		found3 := v4.AsString()
		if found3 == nil {
			return false
		}
		cmd := *found3
		v5, _ := items[i].Get("output_sha256")
		found4 := v5.AsString()
		if found4 == nil {
			return false
		}
		digest := *found4
		if id != check.ID || kind != check.ProofKind || cmd != check.ProofCmd || len(digest) != 64 {
			return false
		}
	}
	return true
}

func boardReceiptMatches(slug string, row BoardSpec, receipt, hash string) bool {
	return row.Score == 100 && row.Status == "verified" && !(receipt == "") && hash == boardReceiptDigest(slug, row, receipt) && boardReceiptEvidence(row.Subchecks, receipt)
}

func boardReal(h *Host, path string) (string, error) {
	v, err := realPath(h, path)
	if err != nil {
		failure := err.(sys.IoError)
		return "", DbError{Message: gateMapError(failure.Kind)}
	}
	return v, nil
}

func boardCheckLink(h *Host, path, label string) error {
	meta, err := h.Fs.Lstat(path)
	if err != nil {
		if failure, ok := err.(sys.IoError); ok && failure.Kind == sys.NotFound {
			return nil
		}
		if failure2, ok2 := err.(sys.IoError); ok2 {
			return DbError{Message: gateMapError(failure2.Kind)}
		}
	}
	if meta.Kind == sys.KindSymlink {
		return DbError{Message: "refusing symlink " + label + ": " + path}
	}
	return nil
}

func boardContained(h *Host, root, raw string) (string, error) {
	var candidate string
	if rt.IsAbsolute(raw) || strings.HasPrefix(raw, "/") {
		candidate = raw
	} else {
		candidate = nativeJoin(root, raw)
	}
	if err := boardCheckLink(h, candidate, "target"); err != nil {
		return "", err
	}
	path, err := boardReal(h, candidate)
	if err != nil {
		return "", err
	}
	base, err := boardReal(h, root)
	if err != nil {
		return "", err
	}
	var prefixValue int
	if strings.HasSuffix(base, "/") || sys.Target() == sys.Windows && strings.HasSuffix(base, "\\") {
		prefixValue = len(base)
	} else {
		prefixValue = len(base) + 1
	}
	if path == base {
		return path, nil
	}
	if !strings.HasPrefix(path, base) || len(path) < prefixValue || path[prefixValue-1] != 47 && !(sys.Target() == sys.Windows && path[prefixValue-1] == 92) {
		return "", DbError{Message: "path " + jsonx.Encode(raw) + " escapes project root " + root}
	}
	tail := path[prefixValue:len(path)]
	var relative string
	if sys.Target() == sys.Windows {
		relative = rt.Replace(tail, "\\", "/")
	} else {
		relative = tail
	}
	probe := base
	for _, part := range rt.Split(relative, "/") {
		probe = nativeJoin(probe, part)
		if err := boardCheckLink(h, probe, "component inside root"); err != nil {
			return "", err
		}
	}
	return path, nil
}

func boardNormalizeTarget(h *Host, root, raw string) string {
	if result := rt.Try(boardContained(h, root, raw)); result.Err == nil {
		if result2 := rt.Try(boardReal(h, root)); result2.Err == nil {
			if found := fenceRelative(result2.Value, result.Value); found != nil {
				return *found
			}
		}
	}
	fallback := rt.Replace(rt.Trim(raw), "\\", "/")
	i := 0
	for i+2 <= len(fallback) && fallback[i] == 46 && fallback[i+1] == 47 {
		i += 2
	}
	return fallback[i:len(fallback)]
}

func boardProofStatus(h *Host, root, slug string, row BoardSpec, receipt string, hash, tree string) string {
	if row.Status != "verified" && row.Score != 100 {
		if row.Status != "blocked" {
			return "open"
		}
		if rt.Trim(row.BlockEvidence) == "" || rt.Trim(row.BlockUnblock) == "" {
			return "tampered"
		}
		return "blocked"
	}
	if !boardReceiptMatches(slug, row, receipt, hash) {
		return "tampered"
	}
	if row.ProofKind == "artifact" || row.ProofKind == "critic" {
		doc, err := jsonx.Parse(receipt)
		if err != nil {
			return "tampered"
		}
		target := boardDisplay(doc, "artifact", "")
		digest := boardDisplay(doc, "artifact_sha256", "")
		if target == "" || digest == "" {
			return "tampered"
		}
		if row.ProofKind == "artifact" && target != boardNormalizeTarget(h, root, row.ProofCmd) {
			return "tampered"
		}
		path, err := boardContained(h, root, target)
		if err != nil {
			return "stale"
		}
		meta, err := h.Fs.Stat(path)
		if err != nil {
			return "stale"
		}
		if meta.Kind != sys.KindFile || boardDigest(h, path) != digest {
			return "stale"
		}
	}
	if boardProofCurrent(row, receipt, tree) {
		return "fresh"
	}
	return "stale"
}

func boardProofCurrent(row BoardSpec, receipt, tree string) bool {
	if row.VerifiedTreeSha == tree {
		return true
	}
	if row.CurrentProofSha == tree || row.CurrentProofSha == "" {
		return false
	}
	doc, err := jsonx.Parse(receipt)
	if err != nil {
		return false
	}
	return boardDisplay(doc, "proof_input_sha", "") == row.CurrentProofSha
}
