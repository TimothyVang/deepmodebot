package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func ytSlugify(text string) string {
	var slug strings.Builder
	separator := false
	for c := range rt.Chars(rt.AsciiLower(text)) {
		if c >= 97 && c <= 122 || c >= 48 && c <= 57 {
			if separator {
				slug.WriteString("-")
				separator = false
			}
			slug.WriteRune(rune(c))
			if len(slug.String()) >= 60 {
				break
			}
		} else {
			separator = !(slug.String() == "")
		}
	}
	if slug.String() == "" {
		return "video"
	}
	return firstChars(slug.String(), 60)
}

func ytMonthDate(hit Hit) string {
	short := rt.AsciiLower(hit.Groups[1])
	month := 0
	for _, label := range []string{"jan", "feb", "mar", "apr", "may", "jun", "jul", "aug", "sep", "oct", "nov", "dec"} {
		month++
		if short == label {
			break
		}
	}
	day, err := rt.ParseCount(hit.Groups[2])
	if err != nil {
		return ""
	}
	year, err := rt.ParseCount(hit.Groups[3])
	if err != nil {
		return ""
	}
	leap := year%4 == 0 && (year%100 != 0 || year%400 == 0)
	var days int
	switch month {
	case 2:
		if leap {
			days = 29
		} else {
			days = 28
		}
	case 4, 6, 9, 11:
		days = 30
	default:
		days = 31
	}
	if day == 0 || day > days {
		return ""
	}
	var mm string
	if month < 10 {
		mm = "0" + strconv.Itoa(month)
	} else {
		mm = strconv.Itoa(month)
	}
	var dd string
	if day < 10 {
		dd = "0" + strconv.Itoa(day)
	} else {
		dd = strconv.Itoa(day)
	}
	return hit.Groups[3] + "-" + mm + "-" + dd
}

func ytParseIsoDate(rec jsonx.Value, iso, month Pattern) string {
	for _, key := range []string{"published", "published_at", "date", "date_text"} {
		found := hookString(rec, key)
		if found == nil {
			continue
		}
		if found2 := findRule(iso, *found, 0); found2 != nil {
			return found2.Groups[0]
		}
		if found3 := findRule(month, *found, 0); found3 != nil {
			date := ytMonthDate(*found3)
			if !(date == "") {
				return date
			}
		}
	}
	return ""
}

func ytParseViews(rec jsonx.Value) string {
	v, _ := rec.Get("views")
	if found := v.AsInt(); found != nil {
		return strconv.Itoa(*found)
	}
	var out strings.Builder
	for c := range rt.Chars(boardDisplay(rec, "views_text", "")) {
		if outcomeDecimalDigit(c) != nil {
			out.WriteRune(rune(c))
		}
	}
	return out.String()
}

func ytCsv(field string) string {
	if strings.Contains(field, ",") || strings.Contains(field, "\"") || strings.Contains(field, "\n") || strings.Contains(field, "\r") {
		return "\"" + rt.Replace(field, "\"", "\"\"") + "\""
	}
	return field
}

func ytRenderRecords(raw string) ([]jsonx.Value, error) {
	trimmed := rt.Trim(raw)
	if strings.HasPrefix(trimmed, "{") {
		if result := rt.Try(jsonx.Parse(trimmed)); result.Err == nil {
			v, _ := result.Value.Get("items")
			if v.IsList() {
				return rulesRows(result.Value, "items"), nil
			}
			return []jsonx.Value{result.Value}, nil
		}
	} else if strings.HasPrefix(trimmed, "[") {
		value, err := jsonx.Parse(trimmed)
		if err != nil {
			errValue := err.(jsonx.Bad)
			return nil, UsageError{Message: "invalid JSON array: " + guardJSONError(trimmed, errValue)}
		}
		v, err := impactSummaryArray(value, "invalid JSON array")
		if err != nil {
			return nil, err
		}
		return v, nil
	}
	var records []jsonx.Value
	for _, line := range rt.Lines(raw) {
		if rt.Trim(line) == "" {
			continue
		}
		if result := rt.Try(jsonx.Parse(rt.Trim(line))); result.Err == nil {
			records = append(records, result.Value)
		}
	}
	return records, nil
}

func ytRecordOK(rec jsonx.Value) bool {
	return boardDisplay(rec, "state", "") == "ok" || rec.Lookup("error") == nil && rec.Lookup("state") == nil
}

type YtRenderItem struct {
	Rec     jsonx.Value
	ID      string
	Date    string
	Title   string
	URL     string
	State   string
	Channel string
	Name    string
}

func ytRenderOrder(a, b YtRenderItem) int {
	if a.Date != b.Date {
		return gatePathOrder(b.Date, a.Date)
	}
	return gatePathOrder(a.ID, b.ID)
}

func ytRenderItems(raw string) ([]YtRenderItem, error) {
	var best rt.Map[string, jsonx.Value]
	v, err := ytRenderRecords(raw)
	if err != nil {
		return nil, err
	}
	for _, rec := range v {
		found := hookString(rec, "id")
		if found == nil {
			continue
		}
		if !ytValidID(*found) {
			return nil, UsageError{Message: "invalid video_id " + simDebug(*found) + ": expected 11-char [A-Za-z0-9_-] YouTube ID"}
		}
		if !ytRecordOK(rec) {
			if found2 := best.Lookup(*found); found2 != nil && ytRecordOK(*found2) {
				continue
			}
		}
		best.Insert(*found, rec)
	}
	iso := compileRule(`\d{4}-\d{2}-\d{2}`)
	month := compileRule(`(?i)(Jan|Feb|Mar|Apr|May|Jun|Jul|Aug|Sep|Oct|Nov|Dec)[a-z]*\s+(\d{1,2}),?\s+(\d{4})`)
	var items []YtRenderItem
	for _, id := range slices.Clone(best.Keys()) {
		rec2, ok := best.Get(id)
		if !ok {
			continue
		}
		date := ytParseIsoDate(rec2, iso, month)
		var prefixValue string
		if date == "" {
			prefixValue = "undated"
		} else {
			prefixValue = date
		}
		title := boardDisplay(rec2, "title", id)
		name := prefixValue + "_" + id + "_" + ytSlugify(title) + ".md"
		url := boardDisplay(rec2, "url", ytWatchURL(id))
		state := boardDisplay(rec2, "state", "unknown")
		v2, ok2 := rec2.Get("channel_name")
		if !ok2 {
			v3, ok3 := rec2.Get("channel_title")
			if !ok3 {
				v4, _ := rec2.Get("author")
				v3 = v4
			}
			v2 = v3
		}
		channel := rt.Or(v2.AsString(), "")
		items = append(items, YtRenderItem{Rec: rec2, ID: id, Date: date, Title: title, URL: url, State: state, Channel: channel, Name: name})
	}
	slices.SortStableFunc(items, ytRenderOrder)
	return items, nil
}

func ytRenderChapters(md *[]string, item YtRenderItem) {
	chapters := rulesRows(item.Rec, "chapters")
	if len(chapters) == 0 {
		return
	}
	*md = append(*md, "## Chapters")
	*md = append(*md, "")
	for _, chapter := range chapters {
		link := item.URL
		fallback := ""
		v, _ := chapter.Get("start_seconds")
		if found := v.AsInt(); found != nil {
			link += ("&t=" + strconv.Itoa(*found) + "s")
			fallback = ytMmss(*found)
		}
		label := boardDisplay(chapter, "time", fallback)
		*md = append(*md, "- ["+label+"]("+link+") — "+boardDisplay(chapter, "title", ""))
	}
	*md = append(*md, "")
}

func ytRenderLinks(md *[]string, rec jsonx.Value) {
	links, _ := rec.Get("companion_links")
	names := slices.Clone(decisionFields(links).Keys())
	if len(names) == 0 {
		return
	}
	rt.Sort(names)
	*md = append(*md, "## Companion Links")
	*md = append(*md, "")
	for _, bucket := range names {
		*md = append(*md, "### "+bucket)
		for _, url := range visualStrings(links, bucket) {
			*md = append(*md, "- "+url)
		}
	}
	*md = append(*md, "")
}

func ytRenderExtra(h *Host, dir string, rel, key string) []jsonx.Value {
	if dir == "" {
		return []jsonx.Value{}
	}
	path := nativeJoin(dir, rel)
	v, _ := inside(h, path, dir)
	if !v || !fileExists(h, path) {
		return []jsonx.Value{}
	}
	content, err := h.Fs.ReadText(path)
	if err != nil {
		return []jsonx.Value{}
	}
	data, err := jsonx.Parse(content)
	if err != nil {
		return []jsonx.Value{}
	}
	return rulesRows(data, key)
}

func ytRenderNote(h *Host, item YtRenderItem, transcripts, diagrams string) string {
	var date string
	if item.Date == "" {
		date = "unknown"
	} else {
		date = item.Date
	}
	md := []string{"# " + item.Title, "", "- **Video ID:** `" + item.ID + "`", "- **URL:** " + item.URL, "- **Channel:** " + item.Channel, "- **Published:** " + date, "- **State:** `" + item.State + "`", ""}
	ytRenderChapters(&md, item)
	ytRenderLinks(&md, item.Rec)
	files := ytRenderExtra(h, diagrams, item.ID+"/thumbs_manifest.json", "files")
	if !(len(files) == 0) {
		md = append(md, "## Downloaded Static Stills")
		md = append(md, "")
		for _, file := range files {
			v, ok := file.Get("title")
			if !ok {
				v2, _ := file.Get("kind")
				v = v2
			}
			label := rt.Or(v.AsString(), "")
			md = append(md, "- `"+boardDisplay(file, "file", "")+"` — "+label)
		}
		md = append(md, "")
	}
	desc := boardDisplay(item.Rec, "description", "")
	if !(desc == "") {
		md = append(md, "## Description")
		md = append(md, "")
		md = append(md, desc)
		md = append(md, "")
	}
	parts := ytRenderExtra(h, transcripts, item.ID+".json", "items")
	if !(len(parts) == 0) {
		md = append(md, "## Transcript")
		md = append(md, "")
		for _, part := range parts {
			if found := hookString(part, "chapter"); found != nil {
				md = append(md, "\n### "+*found+"\n")
				continue
			}
			ts := boardDisplay(part, "t", "")
			var prefixValue string
			if ts == "" {
				prefixValue = ""
			} else {
				prefixValue = "`" + ts + "`"
			}
			if found2 := ytTimestamp(ts); found2 != nil {
				prefixValue = "[" + ts + "](" + item.URL + "&t=" + strconv.Itoa(*found2) + "s)"
			}
			md = append(md, "- "+prefixValue+" "+rt.Trim(boardDisplay(part, "x", "")))
		}
		md = append(md, "")
	}
	return strings.Join(md, "\n")
}

func ytRenderWrite(h *Host, path string, name, text string) error {
	if err := boardReplace(h, path, text, 384); err != nil {
		failure := err.(sys.IoError)
		return UsageError{Message: "failed writing " + name + ": " + gateMapError(failure.Kind)}
	}
	return nil
}

func ytRenderIndex(csv, index *[]string, item YtRenderItem) {
	views := ytParseViews(item.Rec)
	likes := boardDisplay(item.Rec, "likes", "")
	v, _ := item.Rec.Get("likes")
	if found := v.AsInt(); found != nil {
		likes = strconv.Itoa(*found)
	}
	length := ""
	v2, _ := item.Rec.Get("length_seconds")
	if found2 := v2.AsInt(); found2 != nil {
		length = strconv.Itoa(*found2)
	}
	rel := "videos/" + item.Name
	row := []string{ytCsv(item.Date), ytCsv(item.ID), ytCsv(item.Title), ytCsv(item.Channel), ytCsv(length), ytCsv(views), ytCsv(likes), ytCsv(item.State), ytCsv(rel)}
	*csv = append(*csv, strings.Join(row, ","))
	title := rt.Replace(item.Title, "|", "\\|")
	*index = append(*index, "| "+item.Date+" | `"+item.ID+"` | "+title+" | "+views+" | `"+item.State+"` | ["+item.Name+"]("+rel+") |")
}

func ytRenderPath(h *Host, path string) (string, error) {
	v, err := realPath(h, path)
	if err != nil {
		failure := err.(sys.IoError)
		return "", UsageError{Message: "failed resolving " + path + ": " + gateMapError(failure.Kind)}
	}
	return v, nil
}

func ytRender(h *Host, opts YtEnrichArgs) (jsonx.Value, error) {
	itemsPath := opts.Items
	outDir := opts.OutDir
	raw, err := h.Fs.ReadText(itemsPath)
	if err != nil {
		switch failure := err.(type) {
		case sys.IoError:
			return jsonx.Value{}, UsageError{Message: "failed reading " + itemsPath + ": " + gateMapError(failure.Kind)}
		default:
			return jsonx.Value{}, UsageError{Message: "failed reading " + itemsPath + ": stream did not contain valid UTF-8"}
		}
	}
	items, err := ytRenderItems(raw)
	if err != nil {
		return jsonx.Value{}, err
	}
	videos := nativeJoin(outDir, "videos")
	if err := h.Fs.MakeDirAll(videos); err != nil {
		failure := err.(sys.IoError)
		return jsonx.Value{}, UsageError{Message: "failed creating " + videos + ": " + gateMapError(failure.Kind)}
	}
	base, err := ytRenderPath(h, outDir)
	if err != nil {
		return jsonx.Value{}, err
	}
	folder, err := ytRenderPath(h, videos)
	if err != nil {
		return jsonx.Value{}, err
	}
	v, _ := inside(h, folder, base)
	if !v {
		return jsonx.Value{}, UsageError{Message: "videos dir " + folder + " escapes out_dir " + base}
	}
	csv := []string{"date,id,title,channel,length_s,views,likes,metadata_state,file"}
	index := []string{"# Video Index", "", "Rendered " + strconv.Itoa(len(items)) + " video(s).", "", "| Date | ID | Title | Views | State | Note |", "| --- | --- | --- | --- | --- | --- |"}
	for _, item := range items {
		note := ytRenderNote(h, item, opts.Transcripts, opts.Diagrams)
		target, err := ytRenderPath(h, nativeJoin(videos, item.Name))
		if err != nil {
			return jsonx.Value{}, err
		}
		v2, _ := inside(h, target, folder)
		ok := !v2
		if !ok {
			v3, _ := inside(h, target, base)
			ok = !v3
		}
		if ok {
			return jsonx.Value{}, UsageError{Message: "refusing render path " + target + " outside out_dir " + base}
		}
		if err := ytRenderWrite(h, target, item.Name, note); err != nil {
			return jsonx.Value{}, err
		}
		ytRenderIndex(&csv, &index, item)
	}
	csvPath := nativeJoin(outDir, "index.csv")
	mdPath := nativeJoin(outDir, "index.md")
	if err := ytRenderWrite(h, csvPath, "index.csv", strings.Join(csv, "\n")+"\n"); err != nil {
		return jsonx.Value{}, err
	}
	if err := ytRenderWrite(h, mdPath, "index.md", strings.Join(index, "\n")+"\n"); err != nil {
		return jsonx.Value{}, err
	}
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "state", B: cockpitStr("ok")}, rt.Tuple2[string, jsonx.Value]{A: "rendered_count", B: cockpitNum(len(items))}, rt.Tuple2[string, jsonx.Value]{A: "out_dir", B: cockpitStr(outDir)}, rt.Tuple2[string, jsonx.Value]{A: "index_csv", B: cockpitStr(csvPath)}, rt.Tuple2[string, jsonx.Value]{A: "index_md", B: cockpitStr(mdPath)}}), nil
}
