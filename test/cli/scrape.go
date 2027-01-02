package main

import (
	"encoding/hex"
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type Media struct {
	Local   GitFixture
	Exe     string
	Origin  string
	Paths   []string
	Records []jsonx.Value
	Current bool
}

func mediaReply(req LocalRequest) LocalReply {
	switch req.Target {
	case "/redirect":
		return LocalReply{Status: "302 Found", Headers: "Location: /videos\r\n", Body: "", Mime: "application/json"}
	case "/videos":
		return LocalReply{
			Mime:   "text/html",
			Body:   `<script>var ytInitialData = {"metadata":{"channelMetadataRenderer":{"externalId":"fixture","title":"Local channel"}},"contents":{"twoColumnBrowseResultsRenderer":{"tabs":[{"tabRenderer":{"selected":false,"title":"Shorts"}},{"tabRenderer":{"selected":true,"title":"Videos","endpoint":{"commandMetadata":{"webCommandMetadata":{"url":"/@local/videos"}}},"content":[{"lockupViewModel":{"contentId":"demo_000001","metadata":{"lockupMetadataViewModel":{"title":{"content":"A & B"}}},"thumbnailBadgeViewModel":{"text":"1:10"}}},{"videoRenderer":{"videoId":"demo_000001","title":{"simpleText":"Duplicate"}}},{"videoRenderer":{"videoId":"demo-000002","title":{"runs":[{"text":"Local "},{"text":"notes"}]},"lengthText":{"simpleText":"2:15"}}},{"videoRenderer":{"videoId":"bad"}}]}}]}}};</script>`,
			Status: "200 OK",
		}
	case "/missing":
		return LocalReply{Mime: "text/html", Body: "<html>No data</html>", Status: "200 OK"}
	case "/blocked":
		return LocalReply{Status: "429 Too Many Requests", Body: "Synthetic rate limit", Mime: "application/json"}
	case "/forbidden":
		return LocalReply{Status: "403 Forbidden", Body: "Synthetic refusal", Mime: "application/json"}
	default:
		return LocalReply{Status: "404 Not Found", Body: "Absent", Mime: "application/json"}
	}
}

func mediaRead(h *Host, c Media, path string) (string, error) {
	v, err := h.Fs.ReadText(join(c.Local.Repo, path))
	if err != nil {
		return "", Failure{Message: "cannot read " + path}
	}
	return v, nil
}

func mediaFiles(h *Host, dir string, files *[]string) error {
	v, err := h.Fs.List(dir)
	if err != nil {
		return err
	}
	for _, entry := range v {
		path := join(dir, entry.Name)
		if entry.Kind == sys.KindDir {
			if err := mediaFiles(h, path, files); err != nil {
				return err
			}
		}
		if entry.Kind == sys.KindFile {
			*files = append(*files, path)
		}
	}
	return nil
}

func mediaTree(h *Host, c *Media, dir string) ([]string, error) {
	var paths []string
	var contents []string
	root := join(c.Local.Repo, dir)
	if err := mediaFiles(h, root, &paths); err != nil {
		return nil, err
	}
	rt.Sort(paths)
	for _, path := range paths {
		data, err := h.Fs.ReadText(path)
		if err != nil {
			return nil, Failure{Message: "cannot read " + path}
		}
		entry := []string{path[len(root):len(path)], data}
		v, err := parse(jsonx.Encode(entry))
		if err != nil {
			return nil, err
		}
		c.Records = append(c.Records, v)
		contents = append(contents, data)
	}
	return contents, nil
}

func mediaJSON(raw string) (jsonx.Value, error) {
	doc, err := parse(raw)
	if err != nil {
		return jsonx.Value{}, err
	}
	v, v2 := doc.Get("observed_utc")
	if result := rt.TryOK(v, v2, rt.NotFound{}); result.Err == nil {
		if _, err := rt.ParseTime(rt.Or(result.Value.AsString(), "")); err != nil {
			return jsonx.Value{}, Failure{Message: "invalid observation time"}
		}
		v3, err := jsonWithout(doc, []string{"observed_utc"}, []string{})
		if err != nil {
			return jsonx.Value{}, err
		}
		return v3, nil
	}
	return doc, nil
}

func mediaRun(h *Host, listener *sys.File, c *Media, args []string, status byte) (jsonx.Value, error) {
	server := LocalServer{API: "media", Second: false}
	r, err := localRun(h, listener, &server, c.Local, c.Exe, args, 15000000000)
	if err != nil {
		return jsonx.Value{}, err
	}
	if err := require(r.Status == status, "media "+jsonx.Encode(args)+": "+r.Out+" "+r.Err); err != nil {
		return jsonx.Value{}, err
	}
	for _, req := range server.Requests {
		if err := require(req.Method == "GET", "expected media GET"); err != nil {
			return jsonx.Value{}, err
		}
		c.Paths = append(c.Paths, req.Target)
	}
	var output jsonx.Value
	if strings.HasPrefix(rt.Trim(r.Out), "{") {
		v, err := mediaJSON(r.Out)
		if err != nil {
			return jsonx.Value{}, err
		}
		output = v
	} else {
		v, err := parse(jsonx.Encode(r.Out))
		if err != nil {
			return jsonx.Value{}, err
		}
		output = v
	}
	v2, err := parse(jsonx.Encode(r.Err))
	if err != nil {
		return jsonx.Value{}, err
	}
	c.Records = append(c.Records, v2)
	c.Records = append(c.Records, output)
	if status != 2 {
		for i := range len(args) {
			if args[i] == "--out" {
				if err := require(r.Out == "" && i+1 < len(args), "invalid --out response"); err != nil {
					return jsonx.Value{}, err
				}
				v3, err := mediaRead(h, *c, args[i+1])
				if err != nil {
					return jsonx.Value{}, err
				}
				saved, err := mediaJSON(v3)
				if err != nil {
					return jsonx.Value{}, err
				}
				c.Records = append(c.Records, saved)
				return saved, nil
			}
		}
	}
	return output, nil
}

func mediaSuite(h *Host, pair Pair, base string) error {
	listener, err := localListener(h)
	if err != nil {
		return err
	}
	defer func() {
		h.Net.CloseQuiet(listener)
	}()
	v, err := h.Net.LocalPort(listener)
	if err != nil {
		return err
	}
	origin := "http://127.0.0.1:" + strconv.Itoa(int(v))
	for _, label := range []string{"metadata", "links", "render", "channels"} {
		root, err := fixture(h, base, label)
		if err != nil {
			return err
		}
		var expected []jsonx.Value
		for _, side := range []string{"reference", "candidate"} {
			var exe string
			if side == "reference" {
				exe = pair.Reference
			} else {
				exe = pair.Candidate
			}
			v2, err := fixture(h, root, side)
			if err != nil {
				return err
			}
			v3, err := gitFixture(h, v2)
			if err != nil {
				return err
			}
			c := Media{Local: v3, Exe: exe, Origin: origin, Current: side == "candidate"}
			switch label {
			case "metadata":
				if err := mediaMetadata(h, listener, &c); err != nil {
					return err
				}
			case "links":
				if err := mediaLinks(h, listener, &c); err != nil {
					return err
				}
			case "render":
				if err := mediaRender(h, listener, &c); err != nil {
					return err
				}
			default:
				if err := mediaChannels(h, listener, &c); err != nil {
					return err
				}
			}
			v4, err := parse(jsonx.Encode(c.Paths))
			if err != nil {
				return err
			}
			c.Records = append(c.Records, v4)
			if side == "reference" {
				expected = slices.Clone(c.Records)
			} else if err := compareRecords(label, expected, c.Records); err != nil {
				return err
			}
		}
		if err := h.Stdio.Write([]byte("ok: scrape " + label + "\n")); err != nil {
			return err
		}
	}
	return nil
}

func mediaBatchReceipt(c *Media, output jsonx.Value, legacy string) error {
	expected := legacy + "\n"
	if c.Current {
		expected = legacy + " partial_descriptions=0\n"
	}
	if err := require(rt.Or(output.AsString(), "") == expected, "unexpected batch progress: "+output.Encode()); err != nil {
		return err
	}
	c.Records[len(c.Records)-1] = jsonx.String(legacy + "\n")
	return nil
}

func mediaMetadata(h *Host, listener *sys.File, c *Media) error {
	for _, name := range []string{"scrape", "yt-meta", "yt-enrich"} {
		if _, err := mediaRun(h, listener, c, []string{name}, 0); err != nil {
			return err
		}
	}
	if _, err := mediaRun(h, listener, c, []string{"scrape", "meta", "--help"}, 0); err != nil {
		return err
	}
	if _, err := mediaRun(h, listener, c, []string{"scrape", "yt-enrich", "--help"}, 0); err != nil {
		return err
	}
	if _, err := mediaRun(h, listener, c, []string{"yt-meta", "--url", "bad", "--json"}, 1); err != nil {
		return err
	}
	if _, err := mediaRun(h, listener, c, []string{"scrape", "yt-meta", "--unknown"}, 2); err != nil {
		return err
	}
	if _, err := mediaRun(h, listener, c, []string{"yt-meta", "--json"}, 2); err != nil {
		return err
	}
	if err := writeJSON(h, c.Local.Repo, "bad.json", "{\"ids\":[]}"); err != nil {
		return err
	}
	if _, err := mediaRun(h, listener, c, []string{"yt-meta", "bad.json", "items.jsonl"}, 1); err != nil {
		return err
	}
	if err := writeJSON(h, c.Local.Repo, "ids.json", `["bad","skip","missing","blocked"]`); err != nil {
		return err
	}
	if err := writeJSON(h, c.Local.Repo, "batch/out.jsonl", `{"id":"skip","state":"ok","metadata_revision":2,"description_complete":true}
{"id":"missing","error":"old error"}
{"id":"blocked","state":"blocked"}
`); err != nil {
		return err
	}
	progress, err := mediaRun(h, listener, c, []string{"scrape", "meta", "ids.json", "batch/out.jsonl", "--workers", "2"}, 0)
	if err != nil {
		return err
	}
	if err := mediaBatchReceipt(c, progress, "1 done, 3 to fetch\nfinished errors=3"); err != nil {
		return err
	}
	rows, err := mediaRead(h, *c, "batch/out.jsonl")
	if err != nil {
		return err
	}
	rowLines := rt.Split(rt.Trim(rows), "\n")
	if err := require(len(rowLines) == 6, "wrong number of batch results"); err != nil {
		return err
	}
	ids := []string{"bad", "missing", "blocked"}
	for i := range len(rowLines) {
		row, err := parse(rowLines[i])
		if err != nil {
			return err
		}
		if i >= 3 {
			v, err := field(row, "id")
			if err != nil {
				return err
			}
			if err := require(rt.Equal(v.AsString(), new(ids[i-3])), "wrong batch id"); err != nil {
				return err
			}
			v2, err := field(row, "error")
			if err != nil {
				return err
			}
			if err := require(strings.Contains(rt.Or(v2.AsString(), ""), "invalid YouTube video id"), "missing invalid ID error"); err != nil {
				return err
			}
		}
	}
	if _, err := mediaTree(h, c, "batch"); err != nil {
		return err
	}
	if err := writeJSON(h, c.Local.Repo, "empty.json", "[]"); err != nil {
		return err
	}
	progress, err = mediaRun(h, listener, c, []string{"yt-meta", "empty.json", "empty.jsonl"}, 0)
	if err != nil {
		return err
	}
	if err := mediaBatchReceipt(c, progress, "0 done, 0 to fetch\nfinished errors=0"); err != nil {
		return err
	}
	v, err := mediaRead(h, *c, "empty.jsonl")
	if err != nil {
		return err
	}
	if err := require(v == "", "nonempty batch"); err != nil {
		return err
	}
	invalidInputs := [][]string{[]string{"inspect", "bad"}, []string{"oembed", "bad"}, []string{"feed", "not an id"}, []string{"thumbs", "bad"}, []string{"channel-tabs", "@demo", "--tab", "other"}, []string{"unknown"}}
	for _, args := range invalidInputs {
		if _, err := mediaRun(h, listener, c, extended([]string{"yt-enrich"}, args), 1); err != nil {
			return err
		}
	}
	missingInputs := [][]string{[]string{"inspect"}, []string{"oembed"}, []string{"channel-tabs", "@bad handle"}, []string{"feed"}}
	for _, args2 := range missingInputs {
		if _, err := mediaRun(h, listener, c, extended([]string{"scrape", "enrich"}, args2), 2); err != nil {
			return err
		}
	}
	return nil
}

func mediaLinks(h *Host, listener *sys.File, c *Media) error {
	if err := writeJSON(h, c.Local.Repo, "notes.txt", `Code: https://www.youtube.com/redirect?q=https%3A%2F%2Fgithub.com%2Flocal%2Fnotes
Board: https://www.tldraw.com/f/fixture
Slides: https://speakerdeck.com/local/notes
Paper: https://arxiv.org/abs/0000.00001
Podcast: https://podcasts.apple.com/us/podcast/test/id123
Video: https://www.youtube.com/watch?v=demo_000001`); err != nil {
		return err
	}
	if err := writeJSON(h, c.Local.Repo, "more.txt", "Code: https://github.com/local/notes and https://github.com/local/calculator\n"); err != nil {
		return err
	}
	args := []string{"links", "notes.txt", "more.txt", "absent.txt"}
	result, err := mediaRun(h, listener, c, extended([]string{"yt-enrich"}, args), 0)
	if err != nil {
		return err
	}
	links, err := field(result, "companion_links")
	if err != nil {
		return err
	}
	v, err := field(links, "github")
	if err != nil {
		return err
	}
	github, err := arrayOf(v)
	if err != nil {
		return err
	}
	if err := require(len(github) == 2, "wrong link count"); err != nil {
		return err
	}
	if err := require(rt.Equal(github[0].AsString(), new("https://github.com/local/notes")), "wrong first link"); err != nil {
		return err
	}
	if err := require(rt.Equal(github[1].AsString(), new("https://github.com/local/calculator")), "wrong second link"); err != nil {
		return err
	}
	v2, err := field(result, "files_scanned")
	if err != nil {
		return err
	}
	if err := require(rt.Equal(v2.AsInt64(), new(int64(3))), "wrong file count"); err != nil {
		return err
	}
	written, err := mediaRun(h, listener, c, extended([]string{"scrape", "--out", "links.json"}, args), 0)
	if err != nil {
		return err
	}
	if err := require(equivalent(written, result), "saved links differ"); err != nil {
		return err
	}
	for _, raw := range []string{"demo_000001", "https://youtu.be/demo_000001?t=45", "https://www.youtube.com/shorts/demo_000001", "https://www.youtube.com/watch?list=test&v=demo_000001", "https://m.youtube.com/live/demo_000001"} {
		plan, err := mediaRun(h, listener, c, []string{"scrape", "gemini", raw, "--dry-run", "--model", "fixture", "--prompt", "List chapter titles"}, 0)
		if err != nil {
			return err
		}
		v3, err := field(plan, "state")
		if err != nil {
			return err
		}
		if err := require(rt.Equal(v3.AsString(), new("dry_run")), "expected dry run"); err != nil {
			return err
		}
		v4, err := field(plan, "video_url")
		if err != nil {
			return err
		}
		if err := require(rt.Equal(v4.AsString(), new("https://www.youtube.com/watch?v=demo_000001")), "wrong canonical video URL"); err != nil {
			return err
		}
	}
	return nil
}

func mediaRender(h *Host, listener *sys.File, c *Media) error {
	manifest, err := mediaRun(h, listener, c, []string{"yt-enrich", "thumbs", "demo_000001", "--out-dir", "stills"}, 0)
	if err != nil {
		return err
	}
	v, err := field(manifest, "manifest_sha256")
	if err != nil {
		return err
	}
	manifestSha := rt.Or(v.AsString(), "")
	v2, err := field(manifest, "files")
	if err != nil {
		return err
	}
	if err := require(manifestSha == hex.EncodeToString(rt.SHA256([]byte(v2.Encode()))), "manifest digest differs"); err != nil {
		return err
	}
	v3, err := mediaRead(h, *c, "stills/demo_000001/thumbs_manifest.json")
	if err != nil {
		return err
	}
	v4, err := parse(v3)
	if err != nil {
		return err
	}
	if err := require(equivalent(v4, manifest), "saved manifest differs"); err != nil {
		return err
	}
	v5, err := mediaTree(h, c, "stills")
	if err != nil {
		return err
	}
	if err := require(len(v5) == 1, "unexpected stills"); err != nil {
		return err
	}
	if err := writeJSON(h, c.Local.Repo, "transcripts/demo_000001.json", `{"items":[{"chapter":"Intro"},{"t":"0:05","x":"  Add two numbers.  "},{"t":"01:02:03","x":"Sum"},{"t":"unknown","x":"Example"}]}`); err != nil {
		return err
	}
	items := `[{"id":"demo_000001","title":"Initial"},{"id":"demo_000001","state":"ok","title":"Sum, \"Quoted\" | Example","channel_name":"Sample","date_text":"Oct 11, 2026","views_text":"1,234 views","likes":11,"length_seconds":4000,"description":"A local example.","chapters":[{"start_seconds":5,"time":"0:05","title":"Introduction"},{"start_seconds":3661,"title":"Example"}],"companion_links":{"github":["https://github.com/local/notes"],"slides":["https://speakerdeck.com/local/notes"]}},{"id":"demo_000001","state":"error","error":"later failure"},{"id":"demo-000002","title":"Another example","published_at":"2025-03-04T11:00:00Z","author":"Local","views":99},{"id":"demo_000003","title":null,"state":"error"},{"title":"No ID"}]`
	var lines []string
	v6, err := parse(items)
	if err != nil {
		return err
	}
	values, err := arrayOf(v6)
	if err != nil {
		return err
	}
	for i := range len(values) {
		lines = append(lines, values[i].Encode())
	}
	if err := writeJSON(h, c.Local.Repo, "items.jsonl", strings.Join(lines, "\n")+"\nignored line\n"); err != nil {
		return err
	}
	if err := writeJSON(h, c.Local.Repo, "array.json", items); err != nil {
		return err
	}
	if err := writeJSON(h, c.Local.Repo, "items.json", "{\"items\":"+items+"}"); err != nil {
		return err
	}
	for _, file := range []string{"items.jsonl", "array.json", "items.json"} {
		output := "render-" + file
		summary, err := mediaRun(h, listener, c, []string{"scrape", "enrich", "render", "--items", file, "--out-dir", output, "--transcripts-dir", "transcripts", "--diagrams-dir", "stills"}, 0)
		if err != nil {
			return err
		}
		v7, err := field(summary, "rendered_count")
		if err != nil {
			return err
		}
		if err := require(rt.Equal(v7.AsInt64(), new(int64(3))), "wrong rendered count"); err != nil {
			return err
		}
		files, err := mediaTree(h, c, output)
		if err != nil {
			return err
		}
		if err := require(len(files) == 5, "wrong output file count"); err != nil {
			return err
		}
		v8, err := mediaRead(h, *c, join(output, "index.csv"))
		if err != nil {
			return err
		}
		if err := require(strings.Contains(v8, `2026-10-11,demo_000001,"Sum, ""Quoted""`), "wrong CSV date or quoting"); err != nil {
			return err
		}
		found := false
		for _, page := range files {
			if strings.Contains(page, "&t=3723s") && strings.Contains(page, "## Downloaded Static Stills") {
				found = true
			}
		}
		if err := require(found, "missing transcript timestamp or stills"); err != nil {
			return err
		}
	}
	if err := writeJSON(h, c.Local.Repo, "invalid.json", `{"id":"not-valid"}`); err != nil {
		return err
	}
	if _, err := mediaRun(h, listener, c, []string{"yt-enrich", "--out", "error.json", "render", "--items", "invalid.json", "--out-dir", "invalid"}, 1); err != nil {
		return err
	}
	return nil
}

func mediaChannels(h *Host, listener *sys.File, c *Media) error {
	refused, err := mediaRun(h, listener, c, []string{"yt-enrich", "channel-tabs", c.Origin + "/videos"}, 1)
	if err != nil {
		return err
	}
	v, err := field(refused, "error")
	if err != nil {
		return err
	}
	if err := require(strings.Contains(rt.Or(v.AsString(), ""), "disallowed URL"), "missing URL refusal"); err != nil {
		return err
	}
	if err := require(len(c.Paths) == 0, "unexpected outbound request"); err != nil {
		return err
	}
	c.Local.Env = append(c.Local.Env, "DMB_ALLOW_LOCAL_API_BASE=1")
	result, err := mediaRun(h, listener, c, []string{"yt-enrich", "channel-tabs", c.Origin + "/videos", "--tab", "VIDEOS"}, 0)
	if err != nil {
		return err
	}
	v2, err := field(result, "tab_verified")
	if err != nil {
		return err
	}
	if err := require(rt.Equal(v2.AsBool(), new(true)), "expected verified tab"); err != nil {
		return err
	}
	v3, err := field(result, "items")
	if err != nil {
		return err
	}
	items, err := arrayOf(v3)
	if err != nil {
		return err
	}
	if err := require(len(items) == 2, "wrong video count"); err != nil {
		return err
	}
	v4, err := field(items[0], "id")
	if err != nil {
		return err
	}
	if err := require(rt.Equal(v4.AsString(), new("demo_000001")), "wrong first video"); err != nil {
		return err
	}
	v5, err := field(items[1], "id")
	if err != nil {
		return err
	}
	if err := require(rt.Equal(v5.AsString(), new("demo-000002")), "wrong second video"); err != nil {
		return err
	}
	redirected, err := mediaRun(h, listener, c, []string{"yt-enrich", "channel-tabs", c.Origin + "/redirect", "--tab", "videos"}, 0)
	if err != nil {
		return err
	}
	v6, err := field(redirected, "items")
	if err != nil {
		return err
	}
	v7, err := field(result, "items")
	if err != nil {
		return err
	}
	if err := require(equivalent(v6, v7), "redirect changed items"); err != nil {
		return err
	}
	fallback, err := mediaRun(h, listener, c, []string{"scrape", "yt-enrich", "--out", "fallback.json", "channel-tabs", c.Origin + "/videos", "--tab", "shorts"}, 0)
	if err != nil {
		return err
	}
	v8, err := field(fallback, "tab_verified")
	if err != nil {
		return err
	}
	if err := require(rt.Equal(v8.AsBool(), new(false)), "unexpected verified fallback"); err != nil {
		return err
	}
	v9, err := field(fallback, "unverified_fallback_count")
	if err != nil {
		return err
	}
	if err := require(rt.Equal(v9.AsInt64(), new(int64(2))), "wrong fallback count"); err != nil {
		return err
	}
	v10, err := field(fallback, "items")
	if err != nil {
		return err
	}
	v11, err := arrayOf(v10)
	if err != nil {
		return err
	}
	if err := require(len(v11) == 0, "unexpected fallback items"); err != nil {
		return err
	}
	if _, err := mediaRun(h, listener, c, []string{"yt-enrich", "channel-tabs", c.Origin + "/missing"}, 1); err != nil {
		return err
	}
	if _, err := mediaRun(h, listener, c, []string{"yt-enrich", "channel-tabs", c.Origin + "/absent"}, 1); err != nil {
		return err
	}
	blocked, err := mediaRun(h, listener, c, []string{"yt-enrich", "channel-tabs", c.Origin + "/blocked"}, 3)
	if err != nil {
		return err
	}
	v12, err := field(blocked, "http_status")
	if err != nil {
		return err
	}
	if err := require(rt.Equal(v12.AsInt64(), new(int64(429))), "wrong rate limit status"); err != nil {
		return err
	}
	if _, err := mediaRun(h, listener, c, []string{"yt-enrich", "--out", "refused.json", "channel-tabs", c.Origin + "/forbidden"}, 3); err != nil {
		return err
	}
	if err := require(rt.Equal(c.Paths, []string{"/videos", "/redirect", "/videos", "/videos", "/missing", "/absent", "/blocked", "/forbidden"}), "wrong channel request sequence"); err != nil {
		return err
	}
	return nil
}
