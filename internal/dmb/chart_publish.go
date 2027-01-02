package dmb

import (
	"strconv"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func chartDestination(h *Host, path string) (string, error) {
	dest := wsAbsolute(h, path)
	info, err := h.Fs.Lstat(dest)
	if err != nil {
		if failure, ok := err.(sys.IoError); ok && failure.Kind == sys.NotFound {
			return dest, nil
		}
		return "", UsageError{Message: "Cannot inspect " + path + ". Pass --out with a new folder."}
	}
	if info.Kind != sys.KindDir {
		return "", UsageError{Message: path + " cannot be the output folder. ENOTDIR: not a directory. Pass --out with a new folder."}
	}
	entries, err := h.Fs.List(dest)
	if err != nil {
		return "", UsageError{Message: "Cannot read output folder " + path + "."}
	}
	if !(len(entries) == 0) {
		var names []string
		for _, entry := range entries {
			names = append(names, entry.Name)
		}
		rt.Sort(names)
		return "", UsageError{Message: path + " is not empty. It has " + names[0] + ". Pass --out with a new folder."}
	}
	return dest, nil
}

func chartWriteFiles(h *Host, dir string, files jsonx.Value) error {
	if !files.IsObject() {
		return UsageError{Message: "Missing model report."}
	}
	keys := files.Keys()
	values := files.Items()
	log := compileRule("^tlc-[A-Za-z0-9_]+\\.out$")
	for i := range len(keys) {
		err := func() (err error) {
			name := keys[i]
			if !ciIn([]string{"chart.mmd", "report.md", "tlc.out"}, name) && findRule(log, name, 0) == nil {
				return UsageError{Message: "Invalid chart output filename: " + name}
			}
			found := values[i].AsString()
			if found == nil {
				return UsageError{Message: "Invalid chart output: " + name}
			}
			content := *found
			fd, err := h.Fs.Open(nativeJoin(dir, name), sys.OpenCreateNew)
			if err != nil {
				return UsageError{Message: "Cannot create " + name}
			}
			defer func() {
				_ = h.Fs.Close(fd)
			}()
			if err := h.Fs.WriteAll(fd, []byte(content+"\n")); err != nil {
				return UsageError{Message: "Cannot write " + name}
			}
			return nil
		}()
		if err != nil {
			return err
		}
	}
	return nil
}

func chartPublish(h *Host, dest string, files jsonx.Value) (err error) {
	parent := wsAbsolute(h, nativeJoin(dest, ".."))
	if err := h.Fs.MakeDirAll(parent); err != nil {
		return UsageError{Message: "Cannot create " + parent}
	}
	v, err := installNonce(h)
	if err != nil {
		return err
	}
	stage := nativeJoin(parent, ".statechart-"+v)
	if err := h.Fs.CreateDirMode(stage, 448); err != nil {
		return UsageError{Message: "Cannot stage output under " + parent}
	}
	defer func() {
		if err != nil && !cqSymlink(h, stage) {
			_ = h.Fs.RemoveTree(stage)
		}
	}()
	if err := chartWriteFiles(h, stage, files); err != nil {
		return err
	}
	// Never remove anything at the destination. A concurrent writer wins.
	if _, err := chartDestination(h, dest); err != nil {
		return err
	}
	if err := h.Fs.Rename(stage, dest); err != nil {
		return UsageError{Message: "Cannot publish " + dest + ". Pass --out with a new folder."}
	}
	return nil
}

// The callback host supplies labels, never filenames or file contents.
func chartPublishChecked(h *Host, path, raw string) (string, error) {
	dest, err := chartDestination(h, path)
	if err != nil {
		return "", err
	}
	input, err := jsonx.Parse(raw)
	if err != nil {
		return "", UsageError{Message: "Expected statechart JSON."}
	}
	result, _ := input.Get("result")
	v, _ := result.Get("exit")
	status := rt.Or(v.AsInt(), 2)
	if status > 1 {
		return "", UsageError{Message: "Cannot publish an incomplete statechart check."}
	}
	report, err := chartCollectFiles(input)
	if err != nil {
		return "", err
	}
	v2, _ := report.Get("files")
	if err := chartPublish(h, dest, v2); err != nil {
		return "", err
	}
	return strconv.Itoa(status), nil
}
