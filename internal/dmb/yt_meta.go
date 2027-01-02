package dmb

import (
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

const ytMetaHelp string = "Usage:\ndmb yt-meta --url <youtube-url-or-id> [--json]\ndmb yt-meta <ids.json> <out.jsonl> [--workers N]\n"

type YtMetaOpts struct {
	URL   *string
	JSON  bool
	Paths []string
}

func ytMetaOpts(args []string) (YtMetaOpts, error) {
	opts := YtMetaOpts{}
	i := 0
	for i < len(args) {
		arg := args[i]
		i++
		if (arg == "--url" || arg == "--workers") && i < len(args) {
			if arg == "--url" {
				opts.URL = new(args[i])
			}
			i++
		} else if arg == "--json" {
			opts.JSON = true
		} else if !strings.HasPrefix(arg, "-") {
			opts.Paths = append(opts.Paths, arg)
		} else {
			return YtMetaOpts{}, UsageError{Message: "unknown argument " + simDebug(arg)}
		}
	}
	if opts.URL == nil && len(opts.Paths) < 2 {
		return YtMetaOpts{}, UsageError{Message: "pass --url <url> or <ids.json> <out.jsonl>"}
	}
	return opts, nil
}

func ytMetaDisplay(meta jsonx.Value, vid string, json bool) string {
	if json {
		return prettyJSON(orderedJSON(meta))
	}
	title := boardDisplay(meta, "title", vid)
	channel := boardDisplay(meta, "channel_name", "")
	views := boardDisplay(meta, "views_text", "")
	return title + " (" + vid + ") — " + channel + " | " + views
}

func ytMetaOne(h *Host, url string, json bool) (byte, error) {
	vid, err := ytVideoID(url)
	if err != nil {
		failure := err.(UsageError)
		h.Stdio.Eprintln("yt-meta: " + failure.Message)
		return 1, nil
	}
	meta, err := ytFetchWatch(h, vid)
	if err != nil {
		failure := err.(YtError)
		if failure.Blocked.IsNull() {
			h.Stdio.Eprintln("yt-meta: " + failure.Message)
			return 1, nil
		}
		if err := h.Stdio.Write([]byte(prettyJSON(orderedJSON(failure.Blocked)) + "\n")); err != nil {
			return 0, err
		}
		return 3, nil
	}
	if err := h.Stdio.Write([]byte(ytMetaDisplay(meta, vid, json) + "\n")); err != nil {
		return 0, err
	}
	return 0, nil
}

func ytMetaResume(existing string, ids []string) (int, []string) {
	var done rt.Set[string]
	for _, line := range rt.Lines(existing) {
		row, err := jsonx.Parse(line)
		if err != nil {
			continue
		}
		_, failed := row.Get("error")
		_, skipped := row.Get("skipped")
		revision, _ := row.Get("metadata_revision")
		if failed || skipped || boardDisplay(row, "state", "") == "blocked" || rt.Or(revision.AsInt(), 0) != ytMetadataRevision || !mcpBool(row, "description_complete") {
			continue
		}
		v5, _ := row.Get("id")
		if found := v5.AsString(); found != nil {
			done.Insert(*found)
		}
	}
	var pending []string
	for _, id := range ids {
		if !done.Has(id) {
			pending = append(pending, id)
		}
	}
	return done.Len(), pending
}

func ytMetaBlocked(vid string, blocked jsonx.Value) jsonx.Value {
	v2 := rt.Tuple2[string, jsonx.Value]{A: "id", B: cockpitStr(vid)}
	v, _ := blocked.Get("state")
	v4 := rt.Tuple2[string, jsonx.Value]{A: "state", B: v}
	v3, _ := blocked.Get("http_status")
	v6 := rt.Tuple2[string, jsonx.Value]{A: "http_status", B: v3}
	v5, _ := blocked.Get("source_url")
	v8 := rt.Tuple2[string, jsonx.Value]{A: "source_url", B: v5}
	v7, _ := blocked.Get("observed_utc")
	v10 := rt.Tuple2[string, jsonx.Value]{A: "observed_utc", B: v7}
	v9, _ := blocked.Get("evidence")
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{v2, v4, v6, v8, v10, rt.Tuple2[string, jsonx.Value]{A: "error", B: v9}})
}

func ytMetaBatch(h *Host, input, output string) (byte, error) {
	v, _ := h.Fs.ReadText(input)
	ids, err := jsonx.Decode[[]string](v)
	if err != nil {
		h.Stdio.Eprintln("yt-meta: cannot read JSON list from " + input)
		return 1, nil
	}
	v2, _ := h.Fs.ReadText(output)
	count, pending := ytMetaResume(v2, ids)
	if err := h.Stdio.Write([]byte(strconv.Itoa(count) + " done, " + strconv.Itoa(len(pending)) + " to fetch\n")); err != nil {
		return 0, err
	}
	fd, err := h.Fs.Open(output, sys.OpenAppend)
	if err != nil {
		failure := err.(sys.IoError)
		h.Stdio.Eprintln("yt-meta: cannot open " + output + ": " + gateMapError(failure.Kind))
		return 1, nil
	}
	defer func() {
		_ = h.Fs.Close(fd)
	}()
	errorsValue, partials := 0, 0
	for _, vid := range pending {
		rec, err := ytFetchWatch(h, vid)
		if err != nil {
			switch failure := err.(type) {
			case YtError:
				if !failure.Blocked.IsNull() {
					return ytMetaWriteBlocked(h, output, fd, vid, failure)
				}
				errorsValue++
				rec = cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "id", B: cockpitStr(vid)}, rt.Tuple2[string, jsonx.Value]{A: "error", B: cockpitStr(failure.Message)}})
			}
		} else if !mcpBool(rec, "description_complete") {
			partials++
		}
		if err := h.Fs.WriteAll(fd, []byte(orderedJSON(rec)+"\n")); err != nil {
			return 0, err
		}
	}
	if err := h.Stdio.Write([]byte("finished errors=" + strconv.Itoa(errorsValue) + " partial_descriptions=" + strconv.Itoa(partials) + "\n")); err != nil {
		return 0, err
	}
	return 0, nil
}

func ytMetaWriteBlocked(h *Host, output string, fd *sys.File, vid string, failure YtError) (byte, error) {
	row := ytMetaBlocked(vid, failure.Blocked)
	raw := orderedJSON(row)
	if err := h.Fs.WriteAll(fd, []byte(raw+"\n")); err != nil {
		return 0, err
	}
	parent, _ := rt.ParentPathIn(rt.HostFlavor(), output)
	var path string
	if parent == "" {
		path = "blocked.json"
	} else {
		path = nativeJoin(parent, "blocked.json")
	}
	if err := h.Fs.WriteAtomic(path, []byte(prettyJSON(raw))); err != nil {
		return 0, err
	}
	var status string
	v3, _ := row.Get("http_status")
	if found := v3.AsInt(); found != nil {
		status = "Some(" + strconv.Itoa(*found) + ")"
	} else {
		status = "None"
	}
	if err := h.Stdio.Write([]byte("blocked id=" + vid + " status=" + status + " wrote=" + path + "\n")); err != nil {
		return 0, err
	}
	return 3, nil
}

func ytMeta(h *Host, args []string) (byte, error) {
	if len(args) == 0 || ciIn([]string{"-h", "--help", "help"}, args[0]) {
		if err := h.Stdio.Write([]byte(ytMetaHelp)); err != nil {
			return 0, err
		}
		return 0, nil
	}
	opts, err := ytMetaOpts(args)
	if err != nil {
		failure := err.(UsageError)
		h.Stdio.Eprintln("yt-meta: " + failure.Message)
		return 2, nil
	}
	if opts.URL != nil {
		v, err := ytMetaOne(h, *opts.URL, opts.JSON)
		if err != nil {
			return 0, err
		}
		return v, nil
	}
	v2, err := ytMetaBatch(h, opts.Paths[0], opts.Paths[1])
	if err != nil {
		return 0, err
	}
	return v2, nil
}
