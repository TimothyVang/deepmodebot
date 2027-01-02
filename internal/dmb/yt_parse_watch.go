package dmb

import (
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

const ytMetadataRevision = 2

func ytWatchMeta(html string) rt.Map[string, string] {
	var rules rt.Map[string, Pattern]
	rules.Insert("meta", compileRule(`(?i)<meta\b[^>]*(?:name|property)=["']([^"']+)["'][^>]*content=["']([^"']*)["']|<meta\b[^>]*content=["']([^"']*)["'][^>]*(?:name|property)=["']([^"']+)["']`))
	var meta rt.Map[string, string]
	for _, hit := range captures(rules, "meta", html) {
		if hit.Groups[1] == "" {
			meta.Insert(rt.AsciiLower(hit.Groups[4]), ptUnescapeHTML(hit.Groups[3]))
		} else {
			meta.Insert(rt.AsciiLower(hit.Groups[1]), ptUnescapeHTML(hit.Groups[2]))
		}
	}
	return meta
}

func ytWatchFallback(text *string, details jsonx.Value, key string, meta rt.Map[string, string], name string) *string {
	if text != nil {
		return text
	}
	if found := hookString(details, key); found != nil {
		return new(*found)
	}
	v, v2 := meta.Get("og:" + name)
	if result := rt.TryOK(v, v2, rt.NotFound{}); result.Err == nil {
		return new(result.Value)
	}
	v3, v4 := meta.Get(name)
	value := rt.TryOK(v3, v4, rt.NotFound{}).Option()
	return value
}

func ytWatchChapters(initial jsonx.Value, description string) jsonx.Value {
	var chapters []jsonx.Value
	var seen rt.Set[string]
	for _, marker := range ytHits(initial, "macroMarkersListItemRenderer") {
		v, _ := marker.Get("timeDescription")
		timeValue := rt.Or(ytText(v), "")
		v2, _ := marker.Get("title")
		title := rt.Or(ytText(v2), "")
		key := strconv.Itoa(len(timeValue)) + ":" + timeValue + title
		if timeValue == "" || seen.Has(key) {
			continue
		}
		seen.Insert(key)
		chapters = append(chapters, cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "start_seconds", B: ytOptionalNumber(ytTimestamp(timeValue))}, rt.Tuple2[string, jsonx.Value]{A: "time", B: cockpitStr(timeValue)}, rt.Tuple2[string, jsonx.Value]{A: "title", B: cockpitStr(title)}}))
	}
	if len(chapters) == 0 {
		return ytChapters(description)
	}
	return tourRows(chapters)
}

func ytWatchRenderer(contents []jsonx.Value, key string) jsonx.Value {
	for _, row := range contents {
		v, v2 := row.Get(key)
		if result := rt.TryOK(v, v2, rt.NotFound{}); result.Err == nil {
			return result.Value
		}
	}
	return jsonx.Value{}
}

func ytWatchTitle(primary, details jsonx.Value, meta rt.Map[string, string], html string) *string {
	v, _ := primary.Get("title")
	if title := ytWatchFallback(ytText(v), details, "title", meta, "title"); title != nil {
		return title
	}
	if found := findRule(compileRule("(?i)<title[^>]*>([\\s\\S]*?)</title>"), html, 0); found != nil {
		return new(ptUnescapeHTML(rt.Trim(found.Groups[1])))
	}
	return nil
}

func ytWatchDescription(vid string, details, secondary jsonx.Value, meta rt.Map[string, string]) (*string, string, error) {
	owner := hookString(details, "videoId")
	if owner != nil && *owner != vid {
		return nil, "", YtError{Message: "player identity does not match requested video"}
	}
	if description := hookString(details, "shortDescription"); owner != nil && description != nil {
		return description, "matched-player", nil
	}
	partial := ytPath(secondary, "attributedDescription/content").AsString()
	return ytWatchFallback(partial, details, "shortDescription", meta, "description"), "displayed-partial", nil
}

func ytWatchHTML(h *Host, vid, html string) (jsonx.Value, error) {
	url := ytWatchURL(vid)
	if !strings.Contains(html, "ytInitialData") && (strings.Contains(html, "LOGIN_REQUIRED") || strings.Contains(html, "Sign in to confirm")) {
		return jsonx.Value{}, ytBlocked(h, url+"&hl=en", 200, "bot_or_login_wall", "bot_or_login_wall (stopped immediately without retry)")
	}
	initial := ytInitial(html, false)
	player := ytInitial(html, true)
	meta := ytWatchMeta(html)
	if initial.IsNull() && player.IsNull() && meta.Len() == 0 {
		return jsonx.Value{}, YtError{Message: "no ytInitialData or HTML meta found", Blocked: jsonx.Value{}}
	}
	contents := rulesRows(ytPath(initial, "contents/twoColumnWatchNextResults/results/results"), "contents")
	primary := ytWatchRenderer(contents, "videoPrimaryInfoRenderer")
	secondary := ytWatchRenderer(contents, "videoSecondaryInfoRenderer")
	details, _ := player.Get("videoDetails")
	description, source, err := ytWatchDescription(vid, details, secondary, meta)
	if err != nil {
		return jsonx.Value{}, err
	}
	title := ytWatchTitle(primary, details, meta, html)
	v2, _ := primary.Get("dateText")
	date := ytValue(ytText(v2))
	views := ytText(ytPath(primary, "viewCount/videoViewCountRenderer/viewCount"))
	likes := ytHits(primary, "likeCountIfLikedNumber")
	channel := ytText(ytPath(secondary, "owner/videoOwnerRenderer/title"))
	if channel == nil {
		channel = hookString(details, "author")
	}
	text := rt.Or(description, "")
	seconds := rt.Try(rt.ParseCount(boardDisplay(details, "lengthSeconds", ""))).Option()
	hasCaptions := !(len(rulesRows(ytPath(player, "captions/playerCaptionsTracklistRenderer"), "captionTracks")) == 0)
	v4 := rt.Tuple2[string, jsonx.Value]{A: "id", B: cockpitStr(vid)}
	v5 := rt.Tuple2[string, jsonx.Value]{A: "url", B: cockpitStr(url)}
	v6 := rt.Tuple2[string, jsonx.Value]{A: "state", B: cockpitStr("ok")}
	v7 := rt.Tuple2[string, jsonx.Value]{A: "source_tier", B: cockpitStr("tier2_watch_html")}
	v8 := rt.Tuple2[string, jsonx.Value]{A: "title", B: ytValue(title)}
	v9 := rt.Tuple2[string, jsonx.Value]{A: "channel_name", B: ytValue(channel)}
	v10 := rt.Tuple2[string, jsonx.Value]{A: "date", B: date}
	v11 := rt.Tuple2[string, jsonx.Value]{A: "date_text", B: date}
	v12 := rt.Tuple2[string, jsonx.Value]{A: "views_text", B: ytValue(views)}
	var v3 jsonx.Value
	if len(likes) == 0 {
		v3 = jsonx.Value{}
	} else {
		v3 = likes[0]
	}
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{
		v4, v5, v6, v7, v8, v9, v10, v11, v12,
		{A: "likes", B: v3},
		{A: "length_seconds", B: ytOptionalNumber(seconds)},
		{A: "metadata_revision", B: cockpitNum(ytMetadataRevision)},
		{A: "description_complete", B: jsonx.Bool(source == "matched-player")},
		{A: "description_source", B: cockpitStr(source)},
		{A: "description", B: ytValue(description)},
		{A: "chapters", B: ytWatchChapters(initial, text)},
		{A: "has_captions", B: jsonx.Bool(hasCaptions)},
		{A: "companion_links", B: ytLinks([]string{text}, nil)},
		{A: "thumbnails", B: ytThumbnails(vid)},
		{A: "observed_utc", B: cockpitStr(cqIso(h))},
	}), nil
}
