package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

// show-thread serializes a Rust Voice struct in declaration order. Arena JSON
// instead serializes a JSON object, whose keys are sorted recursively.
func ptShowJSON(rows []jsonx.Value) string {
	var records []string
	for _, row := range rows {
		var parts []string
		for _, key := range []string{"id", "html_url", "time", "role", "voice", "kind", "number", "lens", "agent", "model", "head", "gist", "findings", "body"} {
			v, _ := row.Get(key)
			parts = append(parts, "\""+key+"\":"+orderedJSON(v))
		}
		records = append(records, "{"+strings.Join(parts, ",")+"}")
	}
	return prettyJSON("[" + strings.Join(records, ",") + "]")
}

func ptShow(h *Host, opt PtArgs) (byte, error) {
	found := ptURL(opt.Urls[0])
	if found == nil {
		return 2, nil
	}
	repo, number, _ := (*found).A, (*found).B, (*found).C
	rows, err := ptLoad(h, repo, number, new(140))
	if err != nil {
		failure := err.(UsageError)
		h.Stdio.Eprintln("show-thread: " + failure.Message)
		return 1, nil
	}
	var shown []jsonx.Value
	for _, row := range rows {
		if cqAckNumber(row, "id") > opt.Since {
			shown = append(shown, row)
		}
	}
	if opt.Format == "json" {
		if err := h.Stdio.Write([]byte(ptShowJSON(shown) + "\n")); err != nil {
			return 0, err
		}
	} else if len(shown) == 0 {
		var suffix string
		if opt.Since > 0 {
			suffix = " since that id"
		} else {
			suffix = ""
		}
		if err := h.Stdio.Write([]byte("show-thread: no bot or PR-Agent comments" + suffix + "\n")); err != nil {
			return 0, err
		}
	} else {
		for _, line := range ptDigest(shown, opt.Full) {
			if err := h.Stdio.Write([]byte(line + "\n")); err != nil {
				return 0, err
			}
		}
	}
	return 0, nil
}

func ptSummary(thread jsonx.Value, opt PtArgs) string {
	title := boardDisplay(thread, "label", "") + " · " + boardDisplay(thread, "state", "") + " · " + boardDisplay(thread, "title", "")
	var out strings.Builder
	out.WriteString(ptPrintable(title) + "\n" + boardDisplay(thread, "url", "") + "\n")
	var rows []jsonx.Value
	for _, row := range rulesRows(thread, "turns") {
		if cqAckNumber(row, "id") <= opt.Since {
			continue
		}
		if boardDisplay(row, "body", "") == "" {
			rows = append(rows, tourPut(row, "body", cockpitStr(strings.Join(visualStrings(row, "gist"), "\n"))))
		} else {
			rows = append(rows, row)
		}
	}
	found := opt.Last
	if found == nil {
		found = new(len(rows))
	}
	count := *found
	var first int
	if count < len(rows) {
		first = len(rows) - count
	} else {
		first = 0
	}
	for _, line := range ptDigest(slices.Clone(rows[first:len(rows)]), opt.Full) {
		out.WriteString(line + "\n")
	}
	out.WriteString("\n")
	return out.String()
}

func ptPrintFrames(h *Host, threads []jsonx.Value, errorsValue []string, opt PtArgs, code byte) (byte, error) {
	if code == 1 {
		h.Stdio.Eprintln("arena: could not load any thread")
		return 1, nil
	}
	output := ptFrames(h, threads, opt.Since, opt.Last, opt.Width, opt.Ascii, opt.Color)
	if !(len(errorsValue) == 0) && !(len(output) == 0) {
		index := len(output) - 1
		output[index] = "arena: " + strconv.Itoa(len(errorsValue)) + " thread(s) failed to load; run again with the same --since"
	}
	if err := h.Stdio.Write([]byte(strings.Join(output, "\n") + "\n")); err != nil {
		return 0, err
	}
	if !(len(errorsValue) == 0) {
		return 1, nil
	}
	return code, nil
}

func ptCLI(h *Host, tool string, args []string) (byte, error) {
	show := tool == "show-thread"
	var name string
	if show {
		name = "show-thread"
	} else {
		name = "pr-thread"
	}
	if len(args) == 0 || ciIn([]string{"-h", "--help", "help"}, args[0]) {
		if show {
			if err := h.Stdio.Write([]byte("Usage: dmb show-thread <pr-or-issue-url> [--full] [--since <comment-id>] [--json]\n")); err != nil {
				return 0, err
			}
		} else if err := h.Stdio.Write([]byte("Usage: dmb pr-thread [<thread-url> ...] [--pr N] [--repo owner/repo] [--format text|frames|json|html] [--frames] [--full] [--since ID] [--last N] [--width 80] [--color|--ascii] [--out FILE] [--serve] [--port 8765] [--limit 30]\n")); err != nil {
			return 0, err
		}
		return 0, nil
	}
	opt, err := ptArgs(args, tool == "arena-tui", show)
	if err != nil {
		failure := err.(UsageError)
		h.Stdio.Eprintln(name + ": " + failure.Message)
		return 2, nil
	}
	if show {
		v, err := ptShow(h, opt)
		if err != nil {
			return 0, err
		}
		return v, nil
	}
	return ptShowThreads(h, opt)
}

func ptShowThreads(h *Host, opt PtArgs) (byte, error) {
	threads, errorsValue := ptGather(h, opt.Urls, opt.Repo, opt.Limit)
	for _, errorValue := range errorsValue {
		h.Stdio.Eprintln("arena: " + errorValue)
	}
	var code byte
	if !(len(errorsValue) == 0) && len(threads) == 0 {
		code = 1
	} else {
		code = 0
	}
	if opt.Out != nil {
		html, err := ptHTML(h, ptPayload(h, threads, errorsValue, false))
		if err != nil {
			failure := err.(UsageError)
			h.Stdio.Eprintln("arena: " + failure.Message)
			return 1, nil
		}
		if err := boardReplace(h, *opt.Out, html, 384); err != nil {
			failure := err.(sys.IoError)
			h.Stdio.Eprintln("arena: failed writing " + *opt.Out + ": " + gateMapError(failure.Kind))
			return 1, nil
		}
		if err := h.Stdio.Write([]byte("arena: wrote " + *opt.Out + " (" + strconv.Itoa(len(threads)) + " thread(s))\n")); err != nil {
			return 0, err
		}
		if !opt.Serve {
			return code, nil
		}
	}
	if opt.Serve {
		v2, err := ptServe(h, opt.Port, opt.Urls, opt.Repo, opt.Limit, ptPayload(h, threads, errorsValue, true))
		if err != nil {
			return 0, err
		}
		return v2, nil
	}
	if opt.Format == "html" {
		html2, err := ptHTML(h, ptPayload(h, threads, errorsValue, false))
		if err != nil {
			failure := err.(UsageError)
			h.Stdio.Eprintln("arena: " + failure.Message)
			return 1, nil
		}
		if err := h.Stdio.Write([]byte(html2)); err != nil {
			return 0, err
		}
	} else if opt.Format == "json" {
		if err := h.Stdio.Write([]byte(prettyJSON(orderedJSON(ptPayload(h, threads, errorsValue, false))) + "\n")); err != nil {
			return 0, err
		}
	} else {
		if opt.Format == "frames" {
			v3, err := ptPrintFrames(h, threads, errorsValue, opt, code)
			if err != nil {
				return 0, err
			}
			return v3, nil
		}
		if code == 1 {
			h.Stdio.Eprintln("pr-thread: could not load any thread")
			return 1, nil
		}
		for _, thread := range threads {
			if err := h.Stdio.Write([]byte(ptSummary(thread, opt))); err != nil {
				return 0, err
			}
		}
	}
	return code, nil
}
