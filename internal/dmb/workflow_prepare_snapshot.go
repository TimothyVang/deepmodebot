package dmb

import (
	"encoding/hex"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func wfIgnored(part string) bool {
	return ciIn([]string{".git", ".omp", ".scratch", ".worktrees", "__pycache__"}, part)
}

func wfSnapshotBytes(h *Host, path string, remaining int) ([]byte, error) {
	data := []byte(nil)
	fd, err := h.Fs.Open(path, sys.OpenReadNonBlockNoFollow)
	if err != nil {
		failure := err.(sys.IoError)
		return nil, UsageError{Message: path + ": " + gateMapError(failure.Kind)}
	}
	defer func() {
		_ = h.Fs.Close(fd)
	}()
	chunk := []byte(nil)
	for {
		chunk = chunk[:0]
		count, err := h.Fs.ReadSomeMax(fd, &chunk, min(65536, remaining-len(data)+1))
		if err != nil {
			failure := err.(sys.IoError)
			return nil, UsageError{Message: path + ": " + gateMapError(failure.Kind)}
		}
		if count == 0 {
			break
		}
		if count > remaining-len(data) {
			return nil, UsageError{Message: "project capture exceeds 10 MB"}
		}
		data = append(data, chunk...)
	}
	return data, nil
}

func wfSnapshot(h *Host, project string, destination *string) (rt.Map[string, string], error) {
	var hashes rt.Map[string, string]
	v, _ := h.Fs.Exists(project)
	if !v {
		return hashes, nil
	}
	dirs := []string{""}
	remaining := 10000000
	for !(len(dirs) == 0) {
		prefixValue, ok := rt.Pop(&dirs)
		if !ok {
			break
		}
		dir, err := workflowInside(h, project, prefixValue)
		if err != nil {
			return rt.Map[string, string]{}, err
		}
		v2, err := freezeEntries(h, dir)
		if err != nil {
			return rt.Map[string, string]{}, err
		}
		for _, entry := range v2 {
			if wfIgnored(entry.Name) {
				continue
			}
			var name string
			if prefixValue == "" {
				name = entry.Name
			} else {
				name = prefixValue + "/" + entry.Name
			}
			path, err := workflowInside(h, project, name)
			if err != nil {
				return rt.Map[string, string]{}, err
			}
			info, err := h.Fs.Lstat(path)
			if err != nil {
				failure := err.(sys.IoError)
				return rt.Map[string, string]{}, UsageError{Message: path + ": " + gateMapError(failure.Kind)}
			}
			if info.Kind == sys.KindDir {
				dirs = append(dirs, name)
				continue
			}
			if info.Kind != sys.KindFile {
				continue
			}
			if info.Len > remaining {
				return rt.Map[string, string]{}, UsageError{Message: "project capture exceeds 10 MB"}
			}
			data, err := wfSnapshotBytes(h, path, remaining)
			if err != nil {
				return rt.Map[string, string]{}, err
			}
			remaining -= len(data)
			if err := wfWriteSnapshotFile(h, destination, name, data); err != nil {
				return rt.Map[string, string]{}, err
			}
			hashes.Insert(name, hex.EncodeToString(rt.SHA256(data)))
		}
	}
	return hashes, nil
}

func wfWriteSnapshotFile(h *Host, destination *string, name string, data []byte) error {
	if destination != nil {
		target, err := workflowInside(h, *destination, name)
		if err != nil {
			return err
		}
		v3, err := rt.ParentPathIn(rt.HostFlavor(), target)
		if err != nil {
			return UsageError{Message: "missing artifact parent"}
		}
		if err := f2pMkdir(h, v3); err != nil {
			return err
		}
		if err := workflowWriteNew(h, target, data); err != nil {
			return err
		}
	}
	return nil
}

func wfSnapshotJSON(hashes rt.Map[string, string]) jsonx.Value {
	v, err := jsonx.Parse(jsonx.Encode(hashes))
	if err != nil {
		v = jsonx.Value{}
	}
	return v
}
