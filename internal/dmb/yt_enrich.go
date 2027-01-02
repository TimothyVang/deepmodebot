package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type YtEnrichArgs struct {
	Out         string
	Missing     bool
	Sub         string
	Args        []string
	Target      string
	Tab         string
	Model       string
	Prompt      string
	DryRun      bool
	Items       string
	OutDir      string
	Transcripts string
	Diagrams    string
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *YtEnrichArgs) SetDefaults() {
	v.Missing = true
	v.Tab = "videos"
	v.Model = "gemini-2.5-flash"
	v.Prompt = "Summarize this video with timestamps."
}

func ytEnrichValue(opts *YtEnrichArgs, flag, value string) bool {
	if opts.Sub == "channel-tabs" && flag == "--tab" {
		opts.Tab = rt.AsciiLower(value)
	} else if opts.Sub == "gemini" && flag == "--model" {
		opts.Model = value
	} else if opts.Sub == "gemini" && flag == "--prompt" {
		opts.Prompt = value
	} else if ciIn([]string{"thumbs", "render"}, opts.Sub) && flag == "--out-dir" {
		opts.OutDir = value
	} else if opts.Sub == "render" && flag == "--items" {
		opts.Items = value
	} else if opts.Sub == "render" && flag == "--transcripts-dir" {
		opts.Transcripts = value
	} else if opts.Sub == "render" && flag == "--diagrams-dir" {
		opts.Diagrams = value
	} else {
		return false
	}
	return true
}

func ytEnrichArgs(args []string) YtEnrichArgs {
	opts := YtEnrichArgs{Missing: true, Tab: "videos", Model: "gemini-2.5-flash", Prompt: "Summarize this video with timestamps."}
	i := 0
	for i+1 < len(args) && args[i] == "--out" {
		opts.Out = args[i+1]
		i += 2
	}
	if i == len(args) {
		return opts
	}
	opts.Missing = false
	opts.Sub = args[i]
	i++
	opts.Args = slices.Clone(args[i:len(args)])
	if !ciIn([]string{"channel-tabs", "gemini", "thumbs", "render"}, opts.Sub) {
		return opts
	}
	for i < len(args) {
		flag := args[i]
		i++
		if opts.Sub == "gemini" && flag == "--dry-run" {
			opts.DryRun = true
			continue
		}
		if !strings.HasPrefix(flag, "-") && opts.Target == "" {
			opts.Target = flag
			continue
		}
		if i >= len(args) {
			break
		}
		if !ytEnrichValue(&opts, flag, args[i]) {
			continue
		}
		i++
	}
	return opts
}

func ytEnrichChannel(channel, tab string) (*string, error) {
	if channel == "" {
		return nil, nil
	}
	if !ciIn([]string{"videos", "shorts", "streams", "playlists", "featured"}, tab) {
		return nil, YtError{Message: "invalid channel tab: " + simDebug(tab), Blocked: jsonx.Value{}}
	}
	if strings.HasPrefix(channel, "https://") || strings.HasPrefix(channel, "http://") {
		return new(channel), nil
	}
	if strings.HasPrefix(channel, "@") {
		if !(findRule(compileRule("^@[A-Za-z0-9_.-]+$"), channel, 0) != nil) {
			return nil, nil
		}
		return new("https://www.youtube.com/" + channel + "/" + tab), nil
	}
	if !(findRule(compileRule("^[A-Za-z0-9_-]+$"), channel, 0) != nil) {
		return nil, nil
	}
	return new("https://www.youtube.com/channel/" + channel + "/" + tab), nil
}

func ytEnrichLinks(h *Host, paths []string) jsonx.Value {
	var texts []string
	for _, path := range paths {
		text, err := h.Fs.ReadText(path)
		if err != nil {
			continue
		}
		texts = append(texts, text)
	}
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "state", B: cockpitStr("ok")}, rt.Tuple2[string, jsonx.Value]{A: "files_scanned", B: cockpitNum(len(paths))}, rt.Tuple2[string, jsonx.Value]{A: "companion_links", B: ytLinks(texts, []string{})}})
}

func ytEnrichID(value string) (string, error) {
	v, err := ytVideoID(value)
	if err != nil {
		failure := err.(UsageError)
		return "", YtError{Message: failure.Message, Blocked: jsonx.Value{}}
	}
	return v, nil
}

func ytEnrichGemini(opts YtEnrichArgs) (jsonx.Value, error) {
	id, err := ytEnrichID(opts.Target)
	if err != nil {
		return jsonx.Value{}, err
	}
	var v string
	if opts.DryRun {
		v = "dry_run"
	} else {
		v = "planned"
	}
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "state", B: cockpitStr(v)}, rt.Tuple2[string, jsonx.Value]{A: "model", B: cockpitStr(opts.Model)}, rt.Tuple2[string, jsonx.Value]{A: "video_url", B: cockpitStr(ytWatchURL(id))}, rt.Tuple2[string, jsonx.Value]{A: "prompt", B: cockpitStr(opts.Prompt)}}), nil
}

// Missing positional arguments and malformed channel handles use the CLI's
// silent usage exit. Scrape errors and blocked responses have JSON payloads.
func ytEnrichAction(h *Host, opts YtEnrichArgs) (*jsonx.Value, error) {
	if ciIn([]string{"oembed", "inspect", "feed"}, opts.Sub) {
		if len(opts.Args) == 0 {
			return nil, nil
		}
		if opts.Sub == "feed" {
			v, err := ytFeed(h, opts.Args[0])
			if err != nil {
				return nil, err
			}
			return new(v), nil
		}
		id, err := ytEnrichID(opts.Args[0])
		if err != nil {
			return nil, err
		}
		if opts.Sub == "inspect" {
			v2, err := ytFetchWatch(h, id)
			if err != nil {
				return nil, err
			}
			return new(v2), nil
		}
		v3, err := ytOembed(h, id)
		if err != nil {
			return nil, err
		}
		return new(v3), nil
	}
	if opts.Sub == "channel-tabs" {
		v, err := ytEnrichChannel(opts.Target, opts.Tab)
		if err != nil {
			return nil, err
		}
		if v == nil {
			return nil, nil
		}
		html, err := ytGet(h, *v, true)
		if err != nil {
			return nil, err
		}
		val, err := ytChannelHTML(h, html, opts.Tab, *v)
		if err != nil {
			failure := err.(UsageError)
			return nil, YtError{Message: failure.Message, Blocked: jsonx.Value{}}
		}
		return new(val), nil
	}
	if opts.Sub == "render" {
		val2, err := ytRender(h, opts)
		if err != nil {
			failure := err.(UsageError)
			return nil, YtError{Message: failure.Message, Blocked: jsonx.Value{}}
		}
		return new(val2), nil
	}
	if opts.Sub == "thumbs" {
		v2, err := ytEnrichThumbs(h, opts.Target, opts.OutDir)
		if err != nil {
			return nil, err
		}
		return new(v2), nil
	}
	if opts.Sub == "gemini" {
		v3, err := ytEnrichGemini(opts)
		if err != nil {
			return nil, err
		}
		return new(v3), nil
	}
	if opts.Sub == "links" {
		return new(ytEnrichLinks(h, opts.Args)), nil
	}
	return nil, YtError{Message: "unsupported yt-enrich subcommand: " + opts.Sub, Blocked: jsonx.Value{}}
}

func ytEnrich(h *Host, args []string) (byte, error) {
	if len(args) == 0 || ciIn([]string{"-h", "--help", "help"}, args[0]) {
		if err := h.Stdio.Write([]byte("Usage: dmb yt-enrich [--out FILE] <oembed|feed|inspect|channel-tabs|thumbs|render|gemini|links> [args...]\n")); err != nil {
			return 0, err
		}
		return 0, nil
	}
	opts := ytEnrichArgs(args)
	if opts.Missing {
		h.Stdio.Eprintln("yt-enrich: missing subcommand")
		return 2, nil
	}
	value, err := ytEnrichAction(h, opts)
	if err != nil {
		failure := err.(YtError)
		if failure.Blocked.IsNull() {
			if err := ytEmit(h, cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "state", B: cockpitStr("error")}, rt.Tuple2[string, jsonx.Value]{A: "error", B: cockpitStr(failure.Message)}}), opts.Out); err != nil {
				return 0, err
			}
			return 1, nil
		}
		if err := ytEmit(h, failure.Blocked, opts.Out); err != nil {
			return 0, err
		}
		return 3, nil
	}
	if value == nil {
		return 2, nil
	}
	if err := ytEmit(h, *value, opts.Out); err != nil {
		return 0, err
	}
	return 0, nil
}
