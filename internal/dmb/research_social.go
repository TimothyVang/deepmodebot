package dmb

import (
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func rhXLinks(query string) []rt.Tuple2[string, string] {
	var links []rt.Tuple2[string, string]
	for _, word := range rt.Fields(query) {
		url := rt.SplitN(rt.SplitN(word, "?", 2)[0], "#", 2)[0]
		for _, prefixValue := range []string{"https://", "http://", "www.", "mobile."} {
			if strings.HasPrefix(url, prefixValue) {
				url = url[len(prefixValue):len(url)]
			}
		}
		parts := rt.SplitN(url, "/", 5)
		if len(parts) < 4 || !ciIn([]string{"x.com", "twitter.com"}, rt.AsciiLower(parts[0])) {
			continue
		}
		if parts[1] == "" || parts[2] != "status" || parts[3] == "" || !rgDigits(parts[3]) {
			continue
		}
		links = append(links, rt.Tuple2[string, string]{A: parts[1], B: parts[3]})
	}
	return links
}

func rhParseX(v jsonx.Value, user, id string) (jsonx.Value, error) {
	post, _ := v.Get("tweet")
	if boardDisplay(post, "id", "") != id {
		return jsonx.Value{}, UsageError{Message: "X lookup did not return post " + id}
	}
	v2, _ := post.Get("author")
	author := rhClean(v2, "screen_name")
	same := user == "i" || rt.AsciiLower(author) == rt.AsciiLower(user)
	text := rhClean(post, "text")
	v3, _ := post.Get("created_timestamp")
	secs := rt.Or(v3.AsInt64(), 0)
	var date string
	if secs > 0 && secs < 9223372036 {
		date = firstChars(rt.FormatTime(rt.Timestamp{Ns: secs * 1000000000}), 10)
	} else {
		date = ""
	}
	likes := cqAckNumber(post, "likes")
	replies := cqAckNumber(post, "replies")
	var note string
	if same {
		note = ""
	} else {
		note = " author differs from the link (@" + user + ")"
	}
	v5 := firstChars(text, 120)
	v6 := []string{"@" + author}
	v7 := rhYearFromStr(date)
	v8 := new(false)
	var v4 string
	if same {
		v4 = "docs-only"
	} else {
		v4 = "unverified"
	}
	return rhHit(RhHit{
		Source:       "x",
		ID:           "x:" + id,
		Title:        v5,
		Authors:      v6,
		Venue:        "X",
		Year:         v7,
		Published:    date,
		URL:          "https://x.com/" + author + "/status/" + id,
		PeerReviewed: v8,
		EvidenceHint: v4,
		Summary:      text,
		Extra:        "likes=" + strconv.Itoa(likes) + " replies=" + strconv.Itoa(replies) + note,
	}), nil
}

func rhFetchX(h *Host, ctx RhContext) ([]jsonx.Value, error) {
	links := rhXLinks(ctx.Query)
	if len(links) == 0 {
		return nil, UsageError{Message: "source `x` checks posts by link; pass https://x.com/<user>/status/<id>"}
	}
	var hits []jsonx.Value
	for _, item := range links {
		if len(hits) == ctx.Limit {
			break
		}
		v, err := rhPathSegment(item.A)
		if err != nil {
			return nil, err
		}
		path := "/" + v + "/status/" + item.B
		v2, err := rhGet(h, rhEndpoint(ctx, "https://api.fxtwitter.com", path))
		if err != nil {
			return nil, err
		}
		v3, err := rhParseX(v2, item.A, item.B)
		if err != nil {
			return nil, err
		}
		hits = append(hits, v3)
	}
	return hits, nil
}
