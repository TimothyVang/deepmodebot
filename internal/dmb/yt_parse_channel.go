package dmb

import (
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func ytChannelItem(vid string, title, duration string) jsonx.Value {
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "id", B: cockpitStr(vid)}, rt.Tuple2[string, jsonx.Value]{A: "title", B: cockpitStr(title)}, rt.Tuple2[string, jsonx.Value]{A: "duration_text", B: cockpitStr(duration)}, rt.Tuple2[string, jsonx.Value]{A: "url", B: cockpitStr(ytWatchURL(vid))}})
}

func ytChannelItems(selected jsonx.Value) []jsonx.Value {
	var items []jsonx.Value
	var lockups rt.Set[string]
	for _, entry := range ytHits(selected, "lockupViewModel") {
		id := boardDisplay(entry, "contentId", "")
		if !ytValidID(id) {
			continue
		}
		title := rt.Or(ytPath(entry, "metadata/lockupMetadataViewModel/title/content").AsString(), "")
		duration := ""
		for _, badge := range ytHits(entry, "thumbnailBadgeViewModel") {
			if found := hookString(badge, "text"); found != nil {
				duration = *found
				break
			}
		}
		items = append(items, ytChannelItem(id, title, duration))
		lockups.Insert(id)
	}
	for _, entry2 := range ytHits(selected, "videoRenderer") {
		id := boardDisplay(entry2, "videoId", "")
		if lockups.Has(id) || !ytValidID(id) {
			continue
		}
		v, _ := entry2.Get("title")
		title := rt.Or(ytText(v), "")
		v2, _ := entry2.Get("lengthText")
		duration := rt.Or(ytText(v2), "")
		items = append(items, ytChannelItem(id, title, duration))
	}
	return items
}

func ytChannelHTML(h *Host, html string, tab, sourceURL string) (jsonx.Value, error) {
	data := ytInitial(html, false)
	if data.IsNull() {
		return jsonx.Value{}, UsageError{Message: "no ytInitialData in channel tab HTML"}
	}
	info := ytPath(data, "metadata/channelMetadataRenderer")
	expected := rt.AsciiLower(tab)
	var selected jsonx.Value = jsonx.Value{}
	verified := false
	for _, tValue := range rulesRows(ytPath(data, "contents/twoColumnBrowseResultsRenderer"), "tabs") {
		renderer, ok := tValue.Get("tabRenderer")
		if !ok {
			continue
		}
		if !mcpBool(renderer, "selected") {
			continue
		}
		url := rt.Or(ytPath(renderer, "endpoint/commandMetadata/webCommandMetadata/url").AsString(), "")
		if strings.HasSuffix(rt.AsciiLower(url), "/"+expected) || rt.AsciiLower(boardDisplay(renderer, "title", "")) == expected {
			verified = true
		}
		selected = renderer
	}
	items := ytChannelItems(selected)
	fallback := 0
	if !verified {
		fallback = len(items)
		items = items[:0]
	}
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "channel_id", B: cockpitStr(boardDisplay(info, "externalId", ""))}, rt.Tuple2[string, jsonx.Value]{A: "channel_title", B: cockpitStr(boardDisplay(info, "title", ""))}, rt.Tuple2[string, jsonx.Value]{A: "tab", B: cockpitStr(tab)}, rt.Tuple2[string, jsonx.Value]{A: "source_url", B: cockpitStr(sourceURL)}, rt.Tuple2[string, jsonx.Value]{A: "tab_verified", B: jsonx.Bool(verified)}, rt.Tuple2[string, jsonx.Value]{A: "items", B: tourRows(items)}, rt.Tuple2[string, jsonx.Value]{A: "unverified_fallback_count", B: cockpitNum(fallback)}, rt.Tuple2[string, jsonx.Value]{A: "observed_utc", B: cockpitStr(cqIso(h))}}), nil
}
