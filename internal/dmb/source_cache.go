package dmb

import (
	"encoding/hex"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

// An executable started by go run publishes itself. Copy before replacing the
// cache so concurrent launches can only see complete, tested executables.
func cacheCandidate(h *Host, dir string) (string, error) {
	file := nativeJoin(dir, "dmb"+sys.ExeSuffix)
	if !installPlain(h, file) {
		return "", UsageError{Message: "refusing linked cache entry " + file}
	}
	v, _ := h.Fs.Exists(file)
	if v {
		if err := prebuiltMarker(h, file, "dmb"); err != nil {
			return "", err
		}
	}
	return file, nil
}

func cachePublish(h *Host, stage, dir string) (string, error) {
	primary, err := cacheCandidate(h, dir)
	if err != nil {
		return "", err
	}
	if err := h.Fs.Rename(stage, primary); err != nil {
		failure := err.(sys.IoError)
		if sys.Target() != sys.Windows || !fileExists(h, primary) {
			return "", UsageError{Message: "cannot publish " + primary + ": " + gateMapError(failure.Kind)}
		}
		next := nativeJoin(dir, "next")
		alternate, err := cacheCandidate(h, next)
		if err != nil {
			return "", err
		}
		if err := h.Fs.MakeDirAll(next); err != nil {
			return "", UsageError{Message: "cannot create " + next}
		}
		if err := h.Fs.Rename(stage, alternate); err != nil {
			return "", UsageError{Message: "cannot publish " + alternate}
		}
		return alternate, nil
	}
	return primary, nil
}

// Read the current process image through a new file instead of copying a symlink or its metadata.
func cacheStage(h *Host, source, stage string) (_ string, err error) {
	image, err := h.Fs.Read(source)
	if err != nil {
		return "", UsageError{Message: "cannot read " + source}
	}
	fd, err := h.Fs.Open(stage, sys.OpenCreateNew)
	if err != nil {
		return "", UsageError{Message: "cannot create " + stage}
	}
	defer func() {
		if err != nil {
			_ = h.Fs.Remove(stage)
		}
	}()
	defer func() {
		_ = h.Fs.Close(fd)
	}()
	if err := h.Fs.WriteAll(fd, image); err != nil {
		return "", UsageError{Message: "cannot write " + stage}
	}
	return hex.EncodeToString(rt.SHA256(image)), nil
}

func cacheSource(h *Host, target string) (string, error) {
	dir := nativeJoin(wsAbsolute(h, target), "release")
	if !installPlain(h, dir) {
		return "", UsageError{Message: "refusing linked cache directory " + dir}
	}
	var source string
	if sys.Target() == sys.Linux {
		source = "/proc/self/exe"
	} else {
		v, err := studioExecutable(h)
		if err != nil {
			return "", UsageError{Message: "cannot resolve the running executable"}
		}
		source = v
	}
	if err := h.Fs.MakeDirAll(dir); err != nil {
		return "", UsageError{Message: "cannot create " + dir}
	}
	v2, err := installNonce(h)
	if err != nil {
		return "", err
	}
	stage := nativeJoin(dir, ".dmb-build-"+v2+sys.ExeSuffix)
	digest, err := cacheStage(h, source, stage)
	if err != nil {
		return "", err
	}
	defer func() {
		_ = h.Fs.Remove(stage)
	}()
	v3, err := installExecutableFingerprint(h, stage)
	if err != nil {
		return "", err
	}
	if digest != v3 {
		return "", UsageError{Message: "cached binary differs from compiler output"}
	}
	if err := installProbe(h, stage, dmbVersion); err != nil {
		return "", err
	}
	v4, err := cachePublish(h, stage, dir)
	if err != nil {
		return "", err
	}
	return stripWinNamespace(v4), nil
}
