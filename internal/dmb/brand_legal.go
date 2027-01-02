package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

// Keep every original byte, including non-UTF-8 licenses and CRLF line ends.
func brandAppendCredit(h *Host, path, line string) error {
	data, err := h.Fs.Read(path)
	if err != nil {
		failure := err.(sys.IoError)
		return DbError{Message: "failed reading " + path + ": " + gateMapError(failure.Kind)}
	}
	if len(data) == 0 || data[len(data)-1] != 10 {
		data = append(data, 10)
	}
	data = append(data, 10)
	data = append(data, line...)
	data = append(data, 10)
	if err := h.Fs.WriteAtomic(path, data); err != nil {
		failure := err.(sys.IoError)
		return DbError{Message: "failed writing " + path + ": " + gateMapError(failure.Kind)}
	}
	return nil
}

func brandLegalNotes(src, dst BrandSpec, notice, year string) (string, string) {
	credit := "Copyright (c) " + year + " " + dst.Author.Name + " (the " + dst.Name + " rebrand of this software)"
	lines := []string{"## " + dst.Name, "", dst.Name + " is a rebranded copy of " + src.Name + " (https://github.com/" + src.Repo + "), built with its brand kit. " + credit + ".", "", "The paths above are the upstream layout. In this copy:", ""}
	rb := rebrandNew(src, dst)
	var moved rt.Map[string, string]
	for _, hit := range craftHits(notice, compileRule("`(plugins/[^`]+)`")) {
		path := hit.Groups[1]
		trimmed := gapTrimEnd(path, "/")
		start := 0
		// Only directory prefixes qualify. An ancestor rename should not
		// trigger a second notice for every unchanged directory beneath it.
		for end := range len(trimmed) + 1 {
			if end == len(trimmed) {
				if !strings.HasSuffix(path, "/") {
					break
				}
			} else if trimmed[end] != 47 {
				continue
			}
			old := trimmed[:end]
			newValue := rebrandPath(rb, old)
			var after int
			v, v2 := rt.FindLast(newValue, "/")
			if result := rt.TryOK(v, v2, rt.NotFound{}); result.Err == nil {
				after = result.Value + 1
			} else {
				after = 0
			}
			if newValue[after:] != trimmed[start:end] {
				moved.Insert(old, "- `"+old+"/` is `"+newValue+"/` here.")
			}
			start = end + 1
		}
	}
	keys := slices.Clone(moved.Keys())
	rt.Sort(keys)
	for _, key := range keys {
		v, ok := moved.Get(key)
		if !ok {
			continue
		}
		lines = append(lines, v)
	}
	return credit, strings.Join(lines, "\n")
}

func brandCredits(h *Host, src, dst BrandSpec, root, out string) error {
	license := nativeJoin(out, "LICENSE")
	notice := nativeJoin(out, "NOTICE.md")
	if !fileExists(h, license) || !fileExists(h, notice) {
		return nil
	}
	original, _ := h.Fs.ReadText(nativeJoin(root, "NOTICE.md"))
	stamp := rt.FormatTime(h.Clock.Wall())
	credit, notes := brandLegalNotes(src, dst, original, stamp[:4])
	if err := brandAppendCredit(h, license, credit); err != nil {
		return err
	}
	if err := brandAppendCredit(h, notice, notes); err != nil {
		return err
	}
	return nil
}
