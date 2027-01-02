package dmb

import (
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type HttpOptions struct {
	Repo         string
	Addr         string
	NoOpen       bool
	IfNotRunning bool
	Help         bool
}

func httpValueOption(opts *HttpOptions, arg string, args []string, i *int) error {
	pair := rt.SplitN(arg, "=", 2)
	var flag string
	subject := pair[0]
	switch subject {
	case "--addr", "-addr":
		flag = "--addr"
	case "--repo", "-repo":
		flag = "--repo"
	default:
		return UsageError{Message: "unknown flag \"" + arg + "\""}
	}
	var value string
	if len(pair) == 2 {
		value = pair[1]
	} else {
		next, ok := rt.At(args, *i)
		if !ok {
			return UsageError{Message: "flag " + flag + " requires a value"}
		}
		*i++
		value = next
	}
	if flag == "--addr" {
		opts.Addr = value
	} else {
		opts.Repo = value
	}
	return nil
}

func httpOptions(args []string) (HttpOptions, error) {
	opts := HttpOptions{}
	i := 0
	for i < len(args) {
		arg := args[i]
		i++
		switch arg {
		case "--no-open", "-no-open":
			opts.NoOpen = true
		case "--if-not-running", "-if-not-running":
			opts.IfNotRunning = true
		case "-h", "--help", "help":
			opts.Help = true
			return opts, nil
		default:
			if err := httpValueOption(&opts, arg, args, &i); err != nil {
				return HttpOptions{}, err
			}
		}
	}
	if !(opts.Addr == "") && !validStudioAddr(opts.Addr) {
		return HttpOptions{}, UsageError{Message: "invalid --addr \"" + opts.Addr + "\""}
	}
	return opts, nil
}

func httpHealthy(h *Host, addr string) bool {
	request := "GET /ok HTTP/1.1\r\nHost: " + addr + "\r\nConnection: close\r\n\r\n"
	head, _ := studioRequest(h, addr, request, 1500)
	return strings.HasPrefix(head, "HTTP/1.1 200") || strings.HasPrefix(head, "HTTP/1.0 200")
}

func httpBrowserURL(url string) bool {
	parsed, err := rt.ParseURL(url)
	if err != nil {
		return false
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return false
	}
	for _, b := range []byte(url) {
		if b <= 32 || b == 34 || b == 92 || b == 127 {
			return false
		}
	}
	return !(parsed.Host == "")
}

func httpOpenBrowser(h *Host, url string) {
	if !httpBrowserURL(url) {
		return
	}
	var cmd sys.Command
	if sys.Target() == sys.Windows {
		start := sys.NewCommand("rundll32")
		start.Args = []string{"url.dll,FileProtocolHandler", url}
		cmd = start
	} else {
		var v string
		if sys.Target() == sys.MacOS {
			v = "open"
		} else {
			v = "xdg-open"
		}
		start := sys.NewCommand(v)
		start.Args = []string{url}
		cmd = start
	}
	options := sys.SpawnOptions{Stdin: sys.StdinNull, Stdout: sys.Discard, Stderr: sys.Discard, OwnGroup: false, ResetSigpipe: true, Detached: true}
	child, err := h.Process.Spawn(cmd, options)
	if err != nil {
		return
	}
	subject := child.Detach()
	if subject.Err == nil {
	} else {
		errorValue := subject.Err.(sys.IoDetachError)
		errorValue.Child.Abort()
	}
}

// Keep the server token outside the serializable StudioConfig.
func httpServerToken(h *Host) string {
	value := rt.Or(h.Env.Var("DMB_STUDIO_TOKEN"), "")
	if !(value == "") {
		return value
	}
	raw, err := h.Fs.ReadText(nativeJoin(deepmodebotHome(h), "runtime.json"))
	if err != nil {
		return ""
	}
	cfg, err := jsonx.Parse(raw)
	if err != nil {
		return ""
	}
	v, _ := cfg.Get("auth_token")
	return rt.Or(v.AsString(), "")
}

func httpCLI(h *Host, args []string, openUI bool) (byte, error) {
	var sub string
	if openUI {
		sub = "studio"
	} else {
		sub = "serve"
	}
	opts, err := httpOptions(args)
	if err != nil {
		failure := err.(UsageError)
		h.Stdio.Eprintln("dmb-studio " + sub + ": " + failure.Message)
		return 1, nil
	}
	if opts.Help {
		if err := h.Stdio.Write([]byte("Usage: dmb-studio " + sub + " [--addr 127.0.0.1:8765] [--repo DIR] [--no-open] [--if-not-running] [--stdio]\n")); err != nil {
			return 0, err
		}
		return 0, nil
	}
	var repo string
	if opts.Repo == "" {
		v, err := realPath(h, ".")
		if err != nil {
			v = "."
		}
		repo = v
	} else {
		repo = opts.Repo
	}
	cfg := studioConfig(h, repo)
	if !(opts.Addr == "") {
		cfg.BindAddr = opts.Addr
	}
	addr := cfg.BindAddr
	if !validStudioAddr(addr) {
		h.Stdio.Eprintln("dmb-studio " + sub + ": invalid --addr \"" + addr + "\"")
		return 1, nil
	}
	if (opts.IfNotRunning || openUI) && httpHealthy(h, addr) {
		if opts.IfNotRunning {
			return 0, nil
		}
		if !opts.NoOpen {
			httpOpenBrowser(h, "http://"+addr)
		}
		if err := h.Stdio.Write([]byte("Deepmode Studio is already running at http://" + addr + "\n")); err != nil {
			return 0, err
		}
		return 0, nil
	}
	token := httpServerToken(h)
	if err := httpValidateBind(addr, token); err != nil {
		failure := err.(UsageError)
		h.Stdio.Eprintln("dmb-studio " + sub + ": " + failure.Message)
		return 1, nil
	}
	db, err := openStudioDB(h, cfg.DBPath)
	if err != nil {
		switch failure := err.(type) {
		case DbError:
			h.Stdio.Eprintln("dmb-studio " + sub + ": " + failure.Message)
			return 1, nil
		case sys.IoError:
			return 0, sys.IoError{Kind: failure.Kind, Path: failure.Path}
		default:
			panic("unreachable")
		}
	}
	defer func() {
		SqliteClose(db)
	}()
	server := StudioMcp{DB: db, Cfg: cfg, Logins: PvLogins{}, WebhookReplay: HttpWebhookReplay{}}
	v, err := httpListen(h, &server, token, openUI && !opts.NoOpen)
	if err != nil {
		return 0, err
	}
	return v, nil
}
