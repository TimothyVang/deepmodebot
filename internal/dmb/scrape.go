package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type YtError struct {
	Message string
	Blocked jsonx.Value
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *YtError) SetDefaults() {
	v.Blocked = jsonx.Value{}
}

func (e YtError) Error() string { return rt.Failure("YtError", e) }

func ytRedact(h *Host, text string) string {
	clean := text
	for _, name := range []string{"YOUTUBE_API_KEY", "GEMINI_API_KEY", "GOOGLE_API_KEY"} {
		found := h.Env.Var(name)
		if found == nil {
			continue
		}
		key := *found
		if len(key) >= 6 {
			clean = rt.Replace(clean, key, "<REDACTED>")
		}
	}
	return clean
}

func ytBlocked(h *Host, url string, status uint16, reason, evidence string) YtError {
	blocked := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "state", B: cockpitStr("blocked")}, rt.Tuple2[string, jsonx.Value]{A: "observed_utc", B: cockpitStr(cqIso(h))}, rt.Tuple2[string, jsonx.Value]{A: "source_url", B: cockpitStr(url)}, rt.Tuple2[string, jsonx.Value]{A: "http_status", B: cockpitNum(int(status))}, rt.Tuple2[string, jsonx.Value]{A: "reason", B: cockpitStr(reason)}, rt.Tuple2[string, jsonx.Value]{A: "evidence", B: cockpitStr(evidence)}, rt.Tuple2[string, jsonx.Value]{A: "action", B: cockpitStr("Stopped immediately without retry. Record blocked.json and wait for user clearance.")}})
	return YtError{Message: reason + " (" + evidence + ")", Blocked: blocked}
}

func ytOrigin(raw string, allowLocal bool) (string, error) {
	invalid := YtError{Message: "invalid scrape URL " + simDebug(raw) + ": invalid authority", Blocked: jsonx.Value{}}
	for c := range rt.Chars(raw) {
		if c <= 32 || c == 127 || c == 92 {
			return "", invalid
		}
	}
	re := compileRule("^([A-Za-z]+)://([A-Za-z0-9.-]+|\\[::1\\])(:[0-9]+)?([/?#]|$)")
	found := findRule(re, raw, 0)
	if found == nil {
		return "", invalid
	}
	hit := *found
	scheme := rt.AsciiLower(hit.Groups[1])
	host := rt.AsciiLower(hit.Groups[2])
	port := hit.Groups[3]
	if !(port == "") {
		v, err := rt.ParseCount(port[1:])
		if err != nil {
			v = 65536
		}
		if v > 65535 {
			return "", invalid
		}
	}
	local := allowLocal && ciIn([]string{"127.0.0.1", "localhost", "[::1]"}, host)
	publicHost := ciIn([]string{"www.youtube.com", "youtube.com", "m.youtube.com", "i.ytimg.com"}, host)
	if scheme == "https" && (publicHost || local) || scheme == "http" && local {
		return host, nil
	}
	return "", YtError{
		Message: "refusing scrape request to disallowed URL scheme/host (" + scheme + "://" + host + "); require https://www.youtube.com (or set DMB_ALLOW_LOCAL_API_BASE=1 for loopback)",
		Blocked: jsonx.Value{},
	}
}

// Read redirects from curl's metadata. A redirect never starts a request
// until its protocol, authority and host have been checked again.
func ytGet(h *Host, url string, cookie bool) (string, error) {
	local := rt.Or(h.Env.Var("DMB_ALLOW_LOCAL_API_BASE"), "") == "1"
	host, err := ytOrigin(url, local)
	if err != nil {
		return "", err
	}
	found := doctorTool(h, "curl")
	if found == nil {
		var v string
		{
			var fallback string
			if sys.Target() == sys.Windows {
				fallback = nativeJoin(rt.Or(h.Env.Var("SystemRoot"), "C:\\Windows"), "System32/curl.exe")
			} else {
				fallback = "/usr/bin/curl"
			}
			if !fileExists(h, fallback) {
				return "", YtError{Message: "curl is required for video metadata", Blocked: jsonx.Value{}}
			}
			v = fallback
		}
		found = new(v)
	}
	curl := *found
	lower := rt.AsciiLower(curl)
	if strings.HasSuffix(lower, ".cmd") || strings.HasSuffix(lower, ".bat") {
		return "", YtError{Message: "a native curl executable is required", Blocked: jsonx.Value{}}
	}
	current := url
	started := h.Clock.Now()
	for range 5 {
		res, err := ytRequest(h, cookie, local, host, curl, current, started)
		if err != nil {
			return "", err
		}
		raw := res.Stdout
		mark, ok := rt.FindLast(raw, "\n")
		if !ok {
			return "", YtError{Message: "missing HTTP status", Blocked: jsonx.Value{}}
		}
		meta := raw[mark+1:]
		if len(meta) < 4 || meta[3] != 58 {
			return "", YtError{Message: "invalid HTTP status", Blocked: jsonx.Value{}}
		}
		status, err := rt.ParseCount(meta[:3])
		if err != nil {
			return "", YtError{Message: "invalid HTTP status", Blocked: jsonx.Value{}}
		}
		if status >= 300 && status < 400 && len(meta) > 4 {
			current = meta[4:]
			continue
		}
		body := raw[:mark]
		if status == 403 || status == 429 {
			preview := firstChars(rt.Trim(body), 300)
			return "", ytBlocked(h, ytRedact(h, url), uint16(status), "http_"+strconv.Itoa(status), ytRedact(h, "Single GET returned HTTP "+strconv.Itoa(status)+": "+preview))
		}
		if status >= 400 {
			return "", YtError{Message: ytRedact(h, "HTTP "+strconv.Itoa(status)+" for "+url), Blocked: jsonx.Value{}}
		}
		return body, nil
	}
	return "", YtError{Message: "too many redirects", Blocked: jsonx.Value{}}
}

func ytRequest(h *Host, cookie, local bool, host, curl, current string, started int) (sys.Output, error) {
	v2, err := ytOrigin(current, local)
	if err != nil {
		return sys.Output{}, err
	}
	if v2 != host {
		return sys.Output{}, YtError{Message: "refusing cross-host redirect during scrape", Blocked: jsonx.Value{}}
	}
	elapsed := (h.Clock.Now() - started) / 1000000000
	if elapsed >= 25 {
		return sys.Output{}, YtError{Message: "HTTP request timed out", Blocked: jsonx.Value{}}
	}
	cmd := sys.NewCommand(curl)
	cmd.Args = []string{"-q", "--silent", "--show-error", "--globoff", "--noproxy", "*", "--max-time", strconv.Itoa(25 - elapsed), "--max-filesize", "16777216", "--proto", "=http,https", "--header", "Accept-Language: en-US,en;q=0.9", "--user-agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/142.0.0.0 Safari/537.36"}
	if cookie {
		cmd.Args = append(cmd.Args, "--header")
		cmd.Args = append(cmd.Args, "Cookie: SOCS=CAI")
	}
	cmd.Args = append(cmd.Args, "--write-out")
	cmd.Args = append(cmd.Args, "\n%{http_code}:%{redirect_url}")
	cmd.Args = append(cmd.Args, "--url")
	cmd.Args = append(cmd.Args, current)
	res, err := h.Process.Run(cmd)
	if err != nil {
		switch failure := err.(type) {
		case sys.Nonzero:
			return sys.Output{}, YtError{Message: ytRedact(h, "HTTP request failed: "+rt.Trim(failure.Output.Stderr)), Blocked: jsonx.Value{}}
		case sys.IoError:
			return sys.Output{}, YtError{Message: "HTTP request failed: " + gateMapError(failure.Kind), Blocked: jsonx.Value{}}
		default:
			panic("unreachable")
		}
	}
	return res, nil
}

func ytFetchWatch(h *Host, vid string) (jsonx.Value, error) {
	if !ytValidID(vid) {
		return jsonx.Value{}, YtError{Message: "invalid YouTube video id: " + simDebug(vid), Blocked: jsonx.Value{}}
	}
	v, err := ytGet(h, "https://www.youtube.com/watch?v="+vid+"&hl=en", true)
	if err != nil {
		return jsonx.Value{}, err
	}
	v2, err := ytWatchHTML(h, vid, v)
	if err != nil {
		return jsonx.Value{}, err
	}
	return v2, nil
}

func ytFeed(h *Host, cid string) (jsonx.Value, error) {
	if cid == "" || len(cid) > 64 || !(findRule(compileRule("^[a-zA-Z0-9_-]+$"), cid, 0) != nil) {
		return jsonx.Value{}, YtError{Message: "invalid channel_id: " + simDebug(cid), Blocked: jsonx.Value{}}
	}
	v, err := ytGet(h, "https://www.youtube.com/feeds/videos.xml?channel_id="+cid, false)
	if err != nil {
		return jsonx.Value{}, err
	}
	return ytAtom(h, v), nil
}

func ytOembed(h *Host, vid string) (jsonx.Value, error) {
	if !ytValidID(vid) {
		return jsonx.Value{}, YtError{Message: "invalid YouTube video id: " + simDebug(vid), Blocked: jsonx.Value{}}
	}
	raw, err := ytGet(h, "https://www.youtube.com/oembed?url=https%3A%2F%2Fwww.youtube.com%2Fwatch%3Fv%3D"+vid+"&format=json", false)
	if err != nil {
		return jsonx.Value{}, err
	}
	value, err := jsonx.Parse(raw)
	if err != nil {
		bad := err.(jsonx.Bad)
		return jsonx.Value{}, YtError{Message: "invalid oEmbed JSON: " + guardJSONError(raw, bad), Blocked: jsonx.Value{}}
	}
	v2 := rt.Tuple2[string, jsonx.Value]{A: "id", B: cockpitStr(vid)}
	v3 := rt.Tuple2[string, jsonx.Value]{A: "url", B: cockpitStr("https://www.youtube.com/watch?v=" + vid)}
	v4 := rt.Tuple2[string, jsonx.Value]{A: "state", B: cockpitStr("ok")}
	v5 := rt.Tuple2[string, jsonx.Value]{A: "source_tier", B: cockpitStr("tier0_oembed")}
	v, _ := value.Get("title")
	v7 := rt.Tuple2[string, jsonx.Value]{A: "title", B: v}
	v6, _ := value.Get("author_name")
	v9 := rt.Tuple2[string, jsonx.Value]{A: "author", B: v6}
	v8, _ := value.Get("author_url")
	v11 := rt.Tuple2[string, jsonx.Value]{A: "author_url", B: v8}
	v10, _ := value.Get("thumbnail_url")
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{v2, v3, v4, v5, v7, v9, v11, rt.Tuple2[string, jsonx.Value]{A: "thumbnail_url", B: v10}, rt.Tuple2[string, jsonx.Value]{A: "thumbnails", B: ytThumbnails(vid)}, rt.Tuple2[string, jsonx.Value]{A: "observed_utc", B: cockpitStr(cqIso(h))}}), nil
}

func ytEmit(h *Host, val jsonx.Value, out string) error {
	text := prettyJSON(orderedJSON(val)) + "\n"
	if out == "" {
		if err := h.Stdio.Write([]byte(text)); err != nil {
			return err
		}
	} else if err := h.Fs.WriteAtomic(out, []byte(text)); err != nil {
		return err
	}
	return nil
}

func ytCLI(h *Host, tool string, args []string) (byte, error) {
	if tool == "yt-meta" {
		v, err := ytMeta(h, args)
		if err != nil {
			return 0, err
		}
		return v, nil
	}
	if tool == "yt-enrich" {
		v, err := ytEnrich(h, args)
		if err != nil {
			return 0, err
		}
		return v, nil
	}
	if len(args) == 0 {
		if err := h.Stdio.Write([]byte("Usage: dmb scrape <meta|enrich> [args...]\n")); err != nil {
			return 0, err
		}
		return 0, nil
	}
	if ciIn([]string{"meta", "yt-meta"}, args[0]) {
		v2, err := ytMeta(h, slices.Clone(args[1:len(args)]))
		if err != nil {
			return 0, err
		}
		return v2, nil
	}
	if ciIn([]string{"enrich", "yt-enrich"}, args[0]) {
		v3, err := ytEnrich(h, slices.Clone(args[1:len(args)]))
		if err != nil {
			return 0, err
		}
		return v3, nil
	}
	v4, err := ytEnrich(h, args)
	if err != nil {
		return 0, err
	}
	return v4, nil
}
