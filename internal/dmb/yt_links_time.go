package dmb

import (
	"math"
	"strconv"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func ytTimestamp(ts string) *int {
	parts := rt.Split(rt.Trim(ts), ":")
	if len(parts) != 2 && len(parts) != 3 {
		return nil
	}
	seconds := 0
	for _, part := range parts {
		value, err := rt.ParseCount(part)
		if err != nil {
			return nil
		}
		if seconds > (math.MaxInt-value)/60 {
			return nil
		}
		seconds = seconds*60 + value
	}
	return new(seconds)
}

func ytMmss(secs int) string {
	hours := secs / 3600
	minutes := secs % 3600 / 60
	seconds := secs % 60
	var ss string
	if seconds < 10 {
		ss = "0" + strconv.Itoa(seconds)
	} else {
		ss = strconv.Itoa(seconds)
	}
	if hours == 0 {
		return strconv.Itoa(minutes) + ":" + ss
	}
	var mm string
	if minutes < 10 {
		mm = "0" + strconv.Itoa(minutes)
	} else {
		mm = strconv.Itoa(minutes)
	}
	return strconv.Itoa(hours) + ":" + mm + ":" + ss
}

func ytChapters(description string) jsonx.Value {
	// This matcher anchors at the start of the input. Include the preceding
	// newline in later matches so whitespace may span lines as in multiline mode.
	chapter := compileRule(`(?:^|\n)\s*(?:[-*•]\s*)?((?:\d{1,2}:)?\d{1,2}:\d{2})\s*(?:[-–—:|]\s*|\s+)([^\n]+)`)
	var rows []jsonx.Value
	var seen rt.Set[string]
	pos := 0
	for pos < len(description) {
		found := findRule(chapter, description, pos)
		if found == nil {
			break
		}
		pos = found.End
		ts := found.Groups[1]
		title := rt.Trim(found.Groups[2])
		if !seen.Insert(ts + " " + title) {
			continue
		}
		var start jsonx.Value
		if found2 := ytTimestamp(ts); found2 != nil {
			start = cockpitNum(*found2)
		} else {
			start = jsonx.Value{}
		}
		rows = append(rows, cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "time", B: cockpitStr(ts)}, rt.Tuple2[string, jsonx.Value]{A: "start_seconds", B: start}, rt.Tuple2[string, jsonx.Value]{A: "title", B: cockpitStr(title)}}))
	}
	return tourRows(rows)
}

func ytThumbnails(vid string) jsonx.Value {
	base := "https://i.ytimg.com/vi/" + vid
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "hq", B: cockpitStr(base + "/hqdefault.jpg")}, rt.Tuple2[string, jsonx.Value]{A: "keyframe_1", B: cockpitStr(base + "/hq1.jpg")}, rt.Tuple2[string, jsonx.Value]{A: "keyframe_2", B: cockpitStr(base + "/hq2.jpg")}, rt.Tuple2[string, jsonx.Value]{A: "keyframe_3", B: cockpitStr(base + "/hq3.jpg")}, rt.Tuple2[string, jsonx.Value]{A: "maxres", B: cockpitStr(base + "/maxresdefault.jpg")}, rt.Tuple2[string, jsonx.Value]{A: "sd", B: cockpitStr(base + "/sddefault.jpg")}})
}
