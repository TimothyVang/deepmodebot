package dmb

import (
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type LvSession struct {
	Port  uint16
	Token string
}

const lvUsage string = `Usage: dmb live-view <command> [--root <folder>]
  open [--no-browser]                              Start the page for this project and open it
  plan [--goal <text>] <step>... | <plan.json|->   Show the goal and the plan
  status <step-id> pending|active|done|blocked [note]
  step start|finish <name>                         Show a running activity
  say <text|->                                     Show a message
  visual mermaid|table|markdown|code|image <file|-> [--title <text>]
  proof <claim> --evidence <file> [--cmd <command>]
  ask <question> [--choices "A|B"] [--timeout <seconds>]   Wait for an answer from the page
  done [summary]
  stop
`

// The folder ignores itself so that the page token never reaches Git.
func lvFolder(h *Host, root string) (string, error) {
	scratch := nativeJoin(root, ".scratch")
	dir := nativeJoin(scratch, "live-view")
	if err := h.Fs.MakeDirAll(dir); err != nil {
		return "", err
	}
	for _, path := range []string{scratch, dir} {
		v, err := h.Fs.Lstat(path)
		if err != nil {
			return "", err
		}
		if v.Kind != sys.KindDir {
			return "", sys.IoError{Kind: sys.Exists, Path: path}
		}
	}
	ignore := nativeJoin(dir, ".gitignore")
	if !fileExists(h, ignore) {
		if err := h.Fs.WriteAtomic(ignore, []byte("*\n")); err != nil {
			return "", err
		}
	}
	return dir, nil
}

func lvSession(h *Host, root string) *LvSession {
	raw, err := h.Fs.ReadText(nativeJoin(root, ".scratch/live-view/session.json"))
	if err != nil {
		return nil
	}
	value, err := jsonx.Parse(raw)
	if err != nil {
		return nil
	}
	v, _ := value.Get("port")
	port := rt.Or(relayDemoInteger(v), 0)
	token := boardDisplay(value, "token", "")
	if port == 0 || port > 65535 || token == "" {
		return nil
	}
	return new(LvSession{Port: uint16(port), Token: token})
}

func lvExchange(h *Host, session LvSession, method string, path, body string, seconds int) (uint16, string, error) {
	gone := sys.IoError{Kind: sys.NotFound, Path: "live view"}
	sock, err := sys.ParseSocket("127.0.0.1:" + strconv.Itoa(int(session.Port)))
	if err != nil {
		return 0, "", gone
	}
	fd, err := h.Net.Connect(sock, new(sys.Timespec{Sec: 2, Nsec: 0}))
	if err != nil {
		return 0, "", err
	}
	defer func() {
		h.Net.CloseQuiet(fd)
	}()
	if err := h.Net.SetNonblocking(fd, true); err != nil {
		return 0, "", err
	}
	out := []byte(nil)
	out = append(out, (method + " " + path + " HTTP/1.1\r\nHost: 127.0.0.1:" + strconv.Itoa(int(session.Port)) + "\r\nX-Live-View-Token: " + session.Token + "\r\nContent-Type: application/json\r\nContent-Length: " + strconv.Itoa(len(body)) + "\r\n\r\n" + body)...)
	end := h.Clock.Now() + seconds*1000000000
	sent := 0
	buf := []byte(nil)
	for {
		if h.Clock.Now() > end {
			return 0, "", sys.IoError{Kind: sys.TimedOut, Path: "live view"}
		}
		n, err := func() (int, error) {
			if sent < len(out) {
				v, err := h.Net.SendFrom(fd, out, sent)
				if err != nil {
					return 0, err
				}
				return v, nil
			}
			v2, err := h.Net.RecvUpto(fd, &buf, 65536)
			if err != nil {
				return 0, err
			}
			return v2, nil
		}()
		if err != nil {
			if failure, ok := err.(sys.IoError); ok && failure.Kind == sys.WouldBlock {
				h.Clock.Sleep(time.Duration(5) * time.Millisecond)
				continue
			}
			if failure2, ok2 := err.(sys.IoError); ok2 {
				return 0, "", sys.IoError{Kind: failure2.Kind, Path: failure2.Path}
			}
		}
		if sent < len(out) {
			sent += n
			continue
		}
		if n == 0 {
			break
		}
	}
	raw := rt.Lossy(buf)
	parts := rt.SplitN(raw, "\r\n\r\n", 2)
	first := rt.Split(parts[0], " ")
	if len(parts) != 2 || len(first) < 2 {
		return 0, "", gone
	}
	v, _ := rt.ParseUint(first[1], uint16(math.MaxUint16))
	return v, parts[1], nil
}

func lvRunning(h *Host, root string) *LvSession {
	found := lvSession(h, root)
	if found == nil {
		return nil
	}
	status, _, err := lvExchange(h, *found, "GET", "/health", "", 3)
	if err != nil {
		return nil
	}
	if status == 200 {
		return new(*found)
	}
	return nil
}

func lvOpen(h *Host, root string, browser bool) error {
	found := lvRunning(h, root)
	if found == nil {
		exe, err := studioExecutable(h)
		if err != nil {
			failure := err.(DbError)
			return UsageError{Message: failure.Message}
		}
		cmd := sys.NewCommand(exe)
		cmd.Args = []string{"live-view", "serve", "--root", root}
		opts := sys.SpawnOptions{Stdin: sys.StdinNull, Stdout: sys.Discard, Stderr: sys.Discard, OwnGroup: false, ResetSigpipe: true, Detached: true}
		child, err := h.Process.Spawn(cmd, opts)
		if err != nil {
			return err
		}
		subject := child.Detach()
		if subject.Err == nil {
		} else {
			errorValue := subject.Err.(sys.IoDetachError)
			errorValue.Child.Abort()
			return UsageError{Message: "cannot start the page in the background"}
		}
		for range 100 {
			h.Clock.Sleep(time.Duration(100) * time.Millisecond)
			found = lvRunning(h, root)
			if found != nil {
				break
			}
		}
	}
	if found == nil {
		return UsageError{Message: "the page did not start; `dmb live-view serve` shows why"}
	}
	url := "http://127.0.0.1:" + strconv.Itoa(int(found.Port)) + "/?t=" + found.Token
	if browser {
		httpOpenBrowser(h, url)
	}
	if err := h.Stdio.Write([]byte(url + "\n")); err != nil {
		return err
	}
	return nil
}

func lvInput(h *Host, path string) (string, error) {
	if path != "-" {
		v, err := devRead(h, path)
		if err != nil {
			failure := err.(DbError)
			return "", UsageError{Message: failure.Message}
		}
		return v, nil
	}
	bytesValue, err := h.Stdio.ReadAll(lvBodyLimit)
	if err != nil {
		return "", UsageError{Message: "cannot read standard input"}
	}
	v, err := rt.Text(bytesValue)
	if err != nil {
		return "", UsageError{Message: path + " is not text"}
	}
	return v, nil
}

func lvMedia(path string) string {
	name := rt.AsciiLower(path)
	for _, item := range []rt.Tuple2[string, string]{rt.Tuple2[string, string]{A: ".png", B: "png"}, rt.Tuple2[string, string]{A: ".jpg", B: "jpeg"}, rt.Tuple2[string, string]{A: ".jpeg", B: "jpeg"}, rt.Tuple2[string, string]{A: ".webp", B: "webp"}, rt.Tuple2[string, string]{A: ".gif", B: "gif"}, rt.Tuple2[string, string]{A: ".svg", B: "svg+xml"}} {
		if strings.HasSuffix(name, item.A) {
			return item.B
		}
	}
	return ""
}

func lvFile(h *Host, path string, image bool) (string, error) {
	if !image {
		v, err := lvInput(h, path)
		if err != nil {
			return "", err
		}
		return "\"body\":" + jsonx.Encode(v), nil
	}
	kind := lvMedia(path)
	if kind == "" {
		return "", UsageError{Message: "the image must be PNG, JPEG, WebP, GIF or SVG"}
	}
	bytesValue, err := h.Fs.Read(path)
	if err != nil {
		return "", UsageError{Message: "cannot read " + path}
	}
	if len(bytesValue) > 6291456 {
		return "", UsageError{Message: "the image is over 6 MB"}
	}
	return `"src":"data:image/` + kind + ";base64," + rt.Base64Encode(bytesValue, rt.Base64Standard) + "\"", nil
}

type LvArgs struct {
	Words []string
	Flags rt.Map[string, string]
}

func lvArgs(args []string) (LvArgs, error) {
	out := LvArgs{}
	i := 1
	for i < len(args) {
		arg := args[i]
		i++
		if arg == "--no-browser" {
			out.Flags.Insert(arg, "1")
			continue
		}
		if !strings.HasPrefix(arg, "--") || strings.Contains(arg, " ") {
			out.Words = append(out.Words, arg)
			continue
		}
		if !ciIn([]string{"--root", "--goal", "--title", "--evidence", "--cmd", "--choices", "--timeout"}, arg) {
			return LvArgs{}, UsageError{Message: "unknown option " + arg}
		}
		v, ok := rt.At(args, i)
		if !ok {
			return LvArgs{}, UsageError{Message: arg + " needs a value"}
		}
		out.Flags.Insert(arg, v)
		i++
	}
	return out, nil
}

func lvPlanBody(h *Host, opts LvArgs) (string, error) {
	v, _ := opts.Flags.Get("--goal")
	goal := lvOptional(v)
	first, _ := rt.At(opts.Words, 0)
	if len(opts.Words) != 1 || !(first == "-" || strings.HasSuffix(first, ".json")) {
		return "{\"goal\":" + goal + ",\"steps\":" + jsonx.Encode(opts.Words) + "}", nil
	}
	raw, err := lvInput(h, first)
	if err != nil {
		return "", err
	}
	value, err := jsonx.Parse(raw)
	if err != nil {
		return "", UsageError{Message: "the plan is not JSON"}
	}
	if value.IsList() {
		return "{\"goal\":" + goal + ",\"steps\":" + raw + "}", nil
	}
	return raw, nil
}

func lvBody(h *Host, cmd string, opts LvArgs) (string, error) {
	words := opts.Words
	text := strings.Join(words, " ")
	switch cmd {
	case "plan":
		v, err := lvPlanBody(h, opts)
		if err != nil {
			return "", err
		}
		return v, nil
	case "status":
		v, _ := rt.At(words, 0)
		v3 := jsonx.Encode(v)
		v2, _ := rt.At(words, 1)
		v5 := jsonx.Encode(v2)
		var v4 string
		if len(words) > 2 {
			v4 = strings.Join(slices.Clone(words[2:len(words)]), " ")
		} else {
			v4 = ""
		}
		return "{\"id\":" + v3 + ",\"status\":" + v5 + ",\"note\":" + jsonx.Encode(v4) + "}", nil
	case "step":
		v6, _ := rt.At(words, 0)
		v8 := jsonx.Encode(v6)
		var v7 string
		if len(words) > 1 {
			v7 = strings.Join(slices.Clone(words[1:len(words)]), " ")
		} else {
			v7 = ""
		}
		return "{\"phase\":" + v8 + ",\"name\":" + jsonx.Encode(v7) + "}", nil
	case "visual":
		if len(words) != 2 {
			return "", UsageError{Message: "visual needs a kind and a file"}
		}
		v10 := jsonx.Encode(words[0])
		v9, _ := opts.Flags.Get("--title")
		v12 := lvOptional(v9)
		v11, err := lvFile(h, words[1], words[0] == "image")
		if err != nil {
			return "", err
		}
		return "{\"kind\":" + v10 + ",\"title\":" + v12 + "," + v11 + "}", nil
	case "proof":
		file, ok := opts.Flags.Get("--evidence")
		if !ok {
			return "", UsageError{Message: "proof needs --evidence <file>"}
		}
		image := !(lvMedia(file) == "")
		var kind string
		if image {
			kind = "image"
		} else {
			kind = "code"
		}
		v14 := jsonx.Encode(text)
		v15 := jsonx.Encode(text)
		v13, _ := opts.Flags.Get("--cmd")
		v17 := lvOptional(v13)
		v16, err := lvFile(h, file, image)
		if err != nil {
			return "", err
		}
		return `{"kind":"` + kind + `","title":` + v14 + ",\"claim\":" + v15 + ",\"cmd\":" + v17 + "," + v16 + "}", nil
	case "ask":
		var choices []string
		v18, _ := opts.Flags.Get("--choices")
		for _, choice := range rt.Split(v18, "|") {
			if !(rt.Trim(choice) == "") {
				choices = append(choices, rt.Trim(choice))
			}
		}
		v20 := jsonx.Encode(text)
		v21 := jsonx.Encode(choices)
		v19, err := lvSeconds(opts)
		if err != nil {
			return "", err
		}
		return "{\"question\":" + v20 + ",\"choices\":" + v21 + ",\"timeout\":" + strconv.Itoa(v19) + "}", nil
	default:
		var v22 string
		if text == "-" {
			v23, err := lvInput(h, "-")
			if err != nil {
				return "", err
			}
			v22 = v23
		} else {
			v22 = text
		}
		return "{\"text\":" + jsonx.Encode(v22) + "}", nil
	}
}

func lvSeconds(opts LvArgs) (int, error) {
	v, ok := opts.Flags.Get("--timeout")
	if !ok {
		v = "900"
	}
	seconds, _ := rt.ParseCount(v)
	if seconds == 0 || seconds > 86400 {
		return 0, UsageError{Message: "--timeout is 1 to 86400 seconds"}
	}
	return seconds, nil
}

func lvCommand(h *Host, cmd string, opts LvArgs) error {
	v, ok := opts.Flags.Get("--root")
	if !ok {
		v = "."
	}
	root := wsReal(h, v)
	if cmd == "serve" {
		{
			h := h.Clone()
			h.Signals = sys.LiveSignals()
			if err := lvServe(h, root); err != nil {
				return err
			}
		}
		return nil
	}
	if cmd == "open" {
		if err := lvOpen(h, root, opts.Flags.Lookup("--no-browser") == nil); err != nil {
			return err
		}
		return nil
	}
	found := lvRunning(h, root)
	if found == nil {
		if cmd == "stop" {
			if err := h.Stdio.Write([]byte("{\"ok\":true}\n")); err != nil {
				return err
			}
			return nil
		}
		return UsageError{Message: "no page is running for this project; start it with `dmb live-view open`"}
	}
	session := *found
	var wait int
	if cmd == "ask" {
		v2, err := lvSeconds(opts)
		if err != nil {
			return err
		}
		wait = v2 + 10
	} else {
		wait = 30
	}
	v2, err := lvBody(h, cmd, opts)
	if err != nil {
		return err
	}
	status, body, err := lvExchange(h, session, "POST", "/act/"+cmd, v2, wait)
	if err != nil {
		return err
	}
	if status != 200 {
		v3, err := jsonx.Parse(body)
		if err != nil {
			v3 = jsonx.Value{}
		}
		return UsageError{Message: boardDisplay(v3, "error", "the page answered "+strconv.Itoa(int(status)))}
	}
	if err := h.Stdio.Write([]byte(body + "\n")); err != nil {
		return err
	}
	return nil
}

func liveViewCLI(h *Host, args []string) (byte, error) {
	cmd, _ := rt.At(args, 0)
	if ciIn([]string{"--help", "-h", "help"}, cmd) {
		if err := h.Stdio.Write([]byte(lvUsage)); err != nil {
			return 0, err
		}
		return 0, nil
	}
	if !ciIn([]string{"serve", "open", "plan", "status", "step", "say", "visual", "proof", "ask", "done", "stop"}, cmd) {
		h.Stdio.Eprintln(lvUsage)
		return 2, nil
	}
	opts, err := lvArgs(args)
	if err != nil {
		failure := err.(UsageError)
		h.Stdio.Eprintln("live-view: " + failure.Message)
		return 2, nil
	}
	if err := lvCommand(h, cmd, opts); err != nil {
		switch failure := err.(type) {
		case UsageError:
			h.Stdio.Eprintln("live-view: " + failure.Message)
			return 1, nil
		case sys.IoError:
			h.Stdio.Eprintln("live-view: " + failure.Path + ": " + gateMapError(failure.Kind))
			return 1, nil
		default:
			panic("unreachable")
		}
	}
	return 0, nil
}
