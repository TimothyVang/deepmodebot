package dmb

import (
	"encoding/hex"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type GhuJournal struct {
	Path   string `json:"path,required"`
	Origin string `json:"origin,required"`
	Prefix string `json:"prefix,required"`
	Base   string `json:"base,required"`
	Sha    string `json:"sha,required"`
	Token  string `json:"token,required"`
	Backup string `json:"backup,required"`
}

func ghuBackupKey(tree GhuTree) string {
	var rows []string
	for _, name := range ghuNames(tree) {
		pair, ok := tree.Files.Get(name)
		oid, mode := pair.A, pair.B
		if !ok {
			continue
		}
		rows = append(rows, jsonx.Encode(name)+":[\""+oid+"\",\""+mode+"\"]")
	}
	body := strings.Join(rows, ",")
	return hex.EncodeToString(rt.SHA256([]byte("{" + body + "}")))
}

func ghuBackup(h *Host, path string, tree GhuTree, cache string) (string, error) {
	key := ghuBackupKey(tree)
	backups := nativeJoin(cache, "backups")
	folder := nativeJoin(backups, key)
	marker := folder + ".complete"
	if ghuLinked(h, folder) || ghuLinked(h, marker) {
		return "", UsageError{Message: "linked update backup; preserved"}
	}
	if wsIsDir(h, folder) && fileExists(h, marker) {
		v, err := ghuInventory(h, folder)
		if err != nil {
			return "", err
		}
		if ghuMatches(tree, v) {
			return folder, nil
		}
	}
	v2, err := installNonce(h)
	if err != nil {
		return "", err
	}
	stage := nativeJoin(backups, key+"."+v2+".partial")
	if err := func() error {
		if err := h.Fs.MakeDirAll(backups); err != nil {
			return err
		}
		if err := h.Fs.CreateDirMode(stage, 448); err != nil {
			return err
		}
		return nil
	}(); err != nil {
		failure := err.(sys.IoError)
		return "", UsageError{Message: "failed creating backup staging: " + gateMapError(failure.Kind)}
	}
	for _, name := range ghuNames(tree) {
		dest := nativeJoin(stage, name)
		parent, err := rt.ParentPathIn(rt.HostFlavor(), dest)
		if err != nil {
			return "", UsageError{Message: "missing backup parent"}
		}
		if err := f2pMkdir(h, parent); err != nil {
			return "", err
		}
		src := nativeJoin(path, name)
		if ghuLinked(h, src) || ghuLinked(h, dest) {
			return "", UsageError{Message: "linked backup path: " + name}
		}
		if _, err := h.Fs.CopyFileWith(src, dest, sys.CopyOptions{Overwrite: sys.FailIfExists}); err != nil {
			failure := err.(sys.IoError)
			return "", UsageError{Message: "backup copy error for " + name + ": " + gateMapError(failure.Kind)}
		}
	}
	v3, err := ghuInventory(h, stage)
	if err != nil {
		return "", err
	}
	if !ghuMatches(tree, v3) {
		return "", UsageError{Message: "backup verification failed; preserved"}
	}
	if rt.Try(h.Fs.Lstat(folder)).Err == nil {
		return stage, nil
	}
	if err := h.Fs.Rename(stage, folder); err != nil {
		failure := err.(sys.IoError)
		return "", UsageError{Message: "backup rename error: " + gateMapError(failure.Kind)}
	}
	if err := workflowWriteNew(h, marker, []byte(key)); err != nil {
		return "", err
	}
	return folder, nil
}

func ghuJournalPath(h *Host, cache, path string) (string, error) {
	norm, err := normCompareKey(h, path)
	if err != nil {
		return "", UsageError{Message: "failed resolving update path"}
	}
	key := hex.EncodeToString(rt.SHA256([]byte(norm)))
	return nativeJoin(cache, "pending/"+key+".json"), nil
}

func ghuReadJournal(h *Host, file string, path, prefixValue string, source GhuSource) (*GhuJournal, error) {
	if ghuLinked(h, file) {
		return nil, UsageError{Message: "linked update journal; preserved"}
	}
	stat, err := h.Fs.Lstat(file)
	if err != nil {
		if failure, ok := err.(sys.IoError); ok && failure.Kind == sys.NotFound {
			return nil, nil
		}
		if failure2, ok2 := err.(sys.IoError); ok2 {
			return nil, UsageError{Message: "failed reading pending journal: " + gateMapError(failure2.Kind)}
		}
	}
	errorValue := UsageError{Message: "invalid pending update provenance; preserved"}
	if stat.Kind != sys.KindFile {
		return nil, errorValue
	}
	raw, err := h.Fs.ReadText(file)
	if err != nil {
		return nil, errorValue
	}
	data, err := jsonx.Decode[GhuJournal](raw)
	if err != nil {
		return nil, errorValue
	}
	v, err := realPath(h, path)
	if err != nil {
		return nil, errorValue
	}
	if data.Path != v || data.Origin != ghuCanonicalValue || data.Prefix != prefixValue || !ghuAncestor(h, source, data.Base) || !ghuAncestor(h, source, data.Sha) || !rvHexID(cockpitStr(data.Token), []int32{32}) {
		return nil, errorValue
	}
	return new(data), nil
}

func ghuNewJournal(h *Host, file string, plan GhuPlan, path string, prefixValue, cache string) (GhuJournal, error) {
	backup, err := ghuBackup(h, path, plan.Previous, cache)
	if err != nil {
		return GhuJournal{}, err
	}
	random, err := h.Random.Bytes(16)
	if err != nil {
		return GhuJournal{}, UsageError{Message: "cannot generate update token"}
	}
	absolute, err := realPath(h, path)
	if err != nil {
		return GhuJournal{}, UsageError{Message: "failed resolving update path"}
	}
	journal := GhuJournal{
		Path:   absolute,
		Origin: ghuCanonicalValue,
		Prefix: prefixValue,
		Base:   plan.Base,
		Sha:    plan.Sha,
		Token:  hex.EncodeToString(random),
		Backup: backup,
	}
	parent, err := rt.ParentPathIn(rt.HostFlavor(), file)
	if err != nil {
		return GhuJournal{}, UsageError{Message: "missing pending directory"}
	}
	if err := f2pMkdir(h, parent); err != nil {
		return GhuJournal{}, err
	}
	if ghuLinked(h, file) || rt.Try(h.Fs.Lstat(file)).Err == nil {
		return GhuJournal{}, UsageError{Message: "update journal changed; preserved"}
	}
	if err := boardReplace(h, file, jsonx.Encode(journal), 384); err != nil {
		failure := err.(sys.IoError)
		return GhuJournal{}, UsageError{Message: "failed writing pending journal: " + gateMapError(failure.Kind)}
	}
	return journal, nil
}
