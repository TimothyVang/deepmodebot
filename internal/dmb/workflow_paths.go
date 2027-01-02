package dmb

import (
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func outcomeSlug(value string) bool {
	if value == "" || value[0] < 97 || value[0] > 122 {
		return false
	}
	for _, c := range []byte(value) {
		if !(c >= 97 && c <= 122) && !(c >= 48 && c <= 57) && c != 45 {
			return false
		}
	}
	return true
}

func outcomeTrimmed(text string, left bool) string {
	begin := 0
	end := 0
	at := 0
	for at < len(text) {
		ch := rt.DecodeCharBounded(text, at, len(text))
		at += ch.Len
		if rt.IsSpace(ch.C) || ch.C >= 28 && ch.C <= 31 {
			if left && end == 0 {
				begin = at
			}
		} else {
			end = at
		}
	}
	if end == 0 {
		return ""
	}
	return text[begin:end]
}

func outcomeTrim(text string) string {
	return outcomeTrimmed(text, true)
}

func outcomeTrimEnd(text string) string {
	return outcomeTrimmed(text, false)
}

func workflowInside(h *Host, root, name string) (string, error) {
	if strings.HasPrefix(name, "/") || strings.Contains(name, "\\") || strings.Contains(name, "\x00") {
		return "", UsageError{Message: "unsafe relative path: " + name}
	}
	target := root
	for _, part := range rt.Split(name, "/") {
		if part == "" || part == "." {
			continue
		}
		if impactBadComponent(part) {
			return "", UsageError{Message: "unsafe relative path: " + name}
		}
		target = nativeJoin(target, part)
		meta, err := h.Fs.Lstat(target)
		if err != nil {
			if failure, ok := err.(sys.IoError); ok && failure.Kind == sys.NotFound {
				continue
			}
			if failure2, ok2 := err.(sys.IoError); ok2 {
				return "", UsageError{Message: target + ": " + gateMapError(failure2.Kind)}
			}
		}
		if meta.Kind == sys.KindSymlink {
			return "", UsageError{Message: "symlink path: " + name}
		}
	}
	return target, nil
}

func workflowWriteNew(h *Host, path string, bytesValue []byte) error {
	fd, err := h.Fs.OpenMode(path, sys.OpenCreateNew, 384)
	if err != nil {
		failure := err.(sys.IoError)
		return UsageError{Message: path + ": " + gateMapError(failure.Kind)}
	}
	defer func() {
		_ = h.Fs.Close(fd)
	}()
	if err := h.Fs.WriteAll(fd, bytesValue); err != nil {
		failure := err.(sys.IoError)
		return UsageError{Message: path + ": " + gateMapError(failure.Kind)}
	}
	return nil
}

func workflowLocalText(text string) string {
	if sys.Target() == sys.Windows {
		return rt.Replace(text, "\n", "\r\n")
	}
	return text
}
