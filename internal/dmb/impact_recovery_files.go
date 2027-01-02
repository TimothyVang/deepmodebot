package dmb

import (
	"encoding/hex"
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func recoverPath(h *Host, root, raw string) (string, error) {
	if raw == "" || strings.Contains(raw, "\x00") || slices.Contains(rt.Split(rt.Replace(raw, "\\", "/"), "/"), "..") {
		return "", UsageError{Message: "invalid recovery path"}
	}
	absolute := wsAbsolute(h, nativeJoin(root, raw))
	realValue, err := realPath(h, absolute)
	if err != nil {
		return "", UsageError{Message: "cannot resolve " + raw}
	}
	if absolute != realValue && (sys.Target() != sys.Windows || rt.AsciiLower(absolute) != rt.AsciiLower(realValue)) {
		return "", UsageError{Message: "symlinked or non-normalized path: " + raw}
	}
	return absolute, nil
}

func recoverBytes(h *Host, path string) ([]byte, error) {
	info, err := h.Fs.Lstat(path)
	if err != nil {
		return nil, UsageError{Message: "missing recovery file: " + path}
	}
	if info.Kind != sys.KindFile {
		return nil, UsageError{Message: "expected a regular non-symlink file: " + path}
	}
	v, err := wfSnapshotBytes(h, path, info.Len)
	if err != nil {
		return nil, err
	}
	return v, nil
}

func recoverHash(h *Host, path string) (string, error) {
	data, err := recoverBytes(h, path)
	if err != nil {
		return "", err
	}
	return hex.EncodeToString(rt.SHA256(data)), nil
}

func recoverSyncParent(h *Host, path string) error {
	if sys.Target() == sys.Windows {
		return nil
	}
	dir, err := rt.ParentPathIn(rt.HostFlavor(), path)
	if err != nil {
		dir = "."
	}
	fd, err := h.Fs.Open(dir, sys.OpenRead)
	if err != nil {
		return err
	}
	defer func() {
		_ = h.Fs.Close(fd)
	}()
	if err := h.Fs.Sync(fd, sys.SyncStable); err != nil {
		return err
	}
	return nil
}

func recoverWrite(h *Host, path string, data []byte, mode uint32, staging bool) (err error) {
	fd, err := h.Fs.OpenMode(path, sys.OpenCreateNew, mode)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil && staging {
			_ = h.Fs.Remove(path)
		}
	}()
	defer func() {
		_ = h.Fs.Close(fd)
	}()
	if err := h.Fs.WriteAll(fd, data); err != nil {
		return err
	}
	if err := h.Fs.Sync(fd, sys.SyncStable); err != nil {
		return err
	}
	return nil
}

func recoverCreate(h *Host, path string, value jsonx.Value) error {
	text := impactCanonical(value, false, true)
	if err := func() error {
		if err := recoverWrite(h, path, []byte(text), 384, false); err != nil {
			return err
		}
		if err := recoverSyncParent(h, path); err != nil {
			return err
		}
		return nil
	}(); err != nil {
		failure := err.(sys.IoError)
		return UsageError{Message: "creating " + path + ": " + gateMapError(failure.Kind)}
	}
	return nil
}

func recoverReplace(h *Host, path string, data []byte, expected string) error {
	info, err := h.Fs.Lstat(path)
	if err != nil {
		return UsageError{Message: "missing recovery destination"}
	}
	if info.Kind != sys.KindFile {
		return UsageError{Message: "invalid recovery destination"}
	}
	var mode uint32
	if sys.Target() == sys.Windows {
		mode = 384
	} else {
		mode = uint32(info.Mode & 511)
	}
	v, err := leaseToken(h)
	if err != nil {
		return err
	}
	temp := path + "." + v + ".tmp"
	if err := recoverWrite(h, temp, data, mode, true); err != nil {
		failure := err.(sys.IoError)
		return UsageError{Message: "staging recovery file: " + gateMapError(failure.Kind)}
	}
	defer func() {
		_ = h.Fs.Remove(temp)
	}()
	if !(expected == "") {
		v2, err := recoverHash(h, path)
		if err != nil {
			return err
		}
		if v2 != expected {
			return UsageError{Message: "target drifted"}
		}
	}
	if err := func() error {
		if err := h.Fs.Rename(temp, path); err != nil {
			return err
		}
		if err := recoverSyncParent(h, path); err != nil {
			return err
		}
		return nil
	}(); err != nil {
		failure := err.(sys.IoError)
		return UsageError{Message: "replacing " + path + ": " + gateMapError(failure.Kind)}
	}
	return nil
}
