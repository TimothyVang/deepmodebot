package dmb

import (
	"math"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func parseAddress(h *Host, addr string) *netip.AddrPort {
	if result := rt.Try(sys.ParseSocket(addr)); result.Err == nil {
		return new(netip.AddrPort(result.Value))
	}
	parts := rt.Split(addr, ":")
	if !validStudioAddr(addr) {
		return nil
	}
	port, err := rt.ParseUint(parts[1], uint16(math.MaxUint16))
	if err != nil {
		return nil
	}
	ips, err := h.DNS.Resolve(parts[0])
	if err != nil {
		return nil
	}
	if len(ips) == 0 {
		return nil
	}
	v, err := sys.SocketOf(ips[0], port)
	if err != nil {
		return nil
	}
	return new(netip.AddrPort(v))
}

func studioRequest(h *Host, addr, request string, timeout int64) (string, error) {
	found := parseAddress(h, addr)
	if found == nil {
		return "", nil
	}
	wait := sys.Timespec{Sec: timeout / 1000, Nsec: timeout % 1000 * 1000000}
	fd, err := h.Net.Connect(*found, new(wait))
	if err != nil {
		return "", err
	}
	defer func() {
		h.Net.CloseQuiet(fd)
	}()
	if err := h.Net.Send(fd, []byte(request)); err != nil {
		return "", err
	}
	if err := h.Net.SetNonblocking(fd, true); err != nil {
		return "", err
	}
	start := h.Clock.Now()
	buf := []byte(nil)
	for h.Clock.Now()-start < int(timeout)*1000000 {
		n, err := h.Net.RecvUpto(fd, &buf, 256)
		if err != nil {
			if failure, ok := err.(sys.IoError); ok && failure.Kind == sys.WouldBlock {
				h.Clock.Sleep(time.Duration(10) * time.Millisecond)
				continue
			}
			if failure2, ok2 := err.(sys.IoError); ok2 {
				return "", sys.IoError{Kind: failure2.Kind, Path: failure2.Path}
			}
		}
		if n == 0 || len(buf) >= 12 {
			break
		}
	}
	return rt.Lossy(buf), nil
}

func studioRegistered(h *Host) bool {
	var path string
	if sys.Target() == sys.Windows {
		cmd := sys.NewCommand("schtasks")
		cmd.Args = []string{"/Query", "/TN", "DeepmodebotStudio"}
		result := rt.Try(h.Process.Run(cmd)).Option()
		if result != nil {
			return true
		}
		found := h.Env.Var("APPDATA")
		if found == nil {
			return false
		}
		app := *found
		path = nativeJoin(app, "Microsoft/Windows/Start Menu/Programs/Startup/DeepmodebotStudio.vbs")
	} else if sys.Target() == sys.MacOS {
		path = nativeJoin(homeDir(h), "Library/LaunchAgents/com.deepmodebot.studio.plist")
	} else {
		path = nativeJoin(homeDir(h), ".config/systemd/user/deepmodebot-studio.service")
	}
	info, err := h.Fs.StatFollow(path)
	if err != nil {
		return false
	}
	return info.Kind == sys.KindFile
}

type StudioStatus struct {
	Registered   bool   `json:"registered,required"`
	Running      bool   `json:"running,required"`
	StableBinary string `json:"stable_binary,required"`
	URL          string `json:"url,required"`
}

func studioStatus(h *Host, address string) StudioStatus {
	var addr string
	if address == "" {
		addr = "127.0.0.1:8765"
	} else {
		addr = address
	}
	request := "GET /ok HTTP/1.1\r\nHost: " + addr + "\r\nConnection: close\r\n\r\n"
	head, _ := studioRequest(h, addr, request, 1500)
	healthy := strings.HasPrefix(head, "HTTP/1.1 200") || strings.HasPrefix(head, "HTTP/1.0 200")
	return StudioStatus{
		Registered:   studioRegistered(h),
		Running:      healthy,
		StableBinary: nativeJoin(deepmodebotHome(h), "bin/dmb-studio"+sys.ExeSuffix),
		URL:          "http://" + addr,
	}
}

func statusHarnesses(list []Harness) string {
	var rows []string
	for _, hValue := range list {
		var file string
		if hValue.Binary == "" {
			file = ""
		} else {
			file = "\"binary\":" + jsonx.Encode(hValue.Binary) + ","
		}
		rows = append(rows, "{\"allowed\":"+strconv.FormatBool(hValue.Allowed)+","+file+`"id":"`+hValue.ID+`","installed":`+strconv.FormatBool(hValue.Installed)+",\"label\":"+jsonx.Encode(hValue.Label)+`,"mode":"`+hValue.Mode+`","supports_fs":true}`)
	}
	return "[" + strings.Join(rows, ",") + "]"
}

func statusCLI(h *Host, args []string) (byte, error) {
	opts, err := parseThreads(args, true)
	if err != nil {
		failure := err.(UsageError)
		h.Stdio.Eprintln("deepmode status: " + failure.Message)
		return 2, nil
	}
	if opts.Action == "help" {
		if err := h.Stdio.Write([]byte("Usage: deepmode status [thread-id|prefix] [--repo DIR] [--limit N] [--addr HOST:PORT] [--json]\n")); err != nil {
			return 0, err
		}
		return 0, nil
	}
	if !(opts.Target == "") {
		opts.Action = "show"
	}
	records, err := readThreads(h, opts)
	if err != nil {
		switch failure := err.(type) {
		case DbError:
			h.Stdio.Eprintln("deepmode status: " + failure.Message)
			return 1, nil
		case sys.IoError:
			return 0, sys.IoError{Kind: failure.Kind, Path: failure.Path}
		default:
			panic("unreachable")
		}
	}
	if opts.Action == "show" {
		if err := h.Stdio.Write([]byte(records)); err != nil {
			return 0, err
		}
		return 0, nil
	}
	var repo string
	if opts.Repo == "" {
		v, err := realPath(h, ".")
		if err != nil {
			return 0, err
		}
		repo = v
	} else {
		repo = opts.Repo
	}
	list := detectHarnesses(h, studioConfig(h, repo))
	status := studioStatus(h, opts.Addr)
	if opts.JSON {
		raw := "{\"harnesses\":" + statusHarnesses(list) + ",\"studio\":" + jsonx.Encode(status) + ",\"threads\":" + records + `,"version":"` + dmbVersion + "\"}"
		if err := h.Stdio.Write([]byte(prettyJSON(raw) + "\n")); err != nil {
			return 0, err
		}
		return 0, nil
	}
	var names []string
	for _, hValue := range list {
		if hValue.Installed && hValue.Allowed {
			names = append(names, hValue.ID)
		}
	}
	var installed string
	if len(names) == 0 {
		installed = "none"
	} else {
		installed = strings.Join(names, ", ")
	}
	var state string
	if status.Running {
		state = "running"
	} else {
		state = "stopped"
	}
	if err := h.Stdio.Write([]byte("deepmode " + dmbVersion + "  studio=" + state + " (" + status.URL + ")  harnesses=[" + installed + "]\n")); err != nil {
		return 0, err
	}
	if records == "" {
		if err := h.Stdio.Write([]byte("No durable threads recorded yet.\n")); err != nil {
			return 0, err
		}
	} else {
		count := len(rt.Lines(records))
		if err := h.Stdio.Write([]byte("Recent threads (" + strconv.Itoa(count) + "):\n" + records)); err != nil {
			return 0, err
		}
	}
	return 0, nil
}

func studioInfo(h *Host, args []string) (byte, error) {
	addr := "127.0.0.1:8765"
	i := 0
	for i < len(args) {
		parts := rt.SplitN(args[i], "=", 2)
		i++
		if parts[0] == "--addr" || parts[0] == "-addr" {
			if len(parts) > 1 {
				addr = parts[1]
			} else if i < len(args) {
				addr = args[i]
				i++
			}
		}
	}
	url := "http://" + addr
	if sys.Target() == sys.Windows {
		if err := h.Stdio.Write([]byte("$env:LANGSMITH_ENDPOINT = \"" + url + `"
$env:LANGSMITH_TRACING = "true"
$env:OPENAI_BASE_URL = "` + url + "/v1\"\n")); err != nil {
			return 0, err
		}
	} else if err := h.Stdio.Write([]byte("export LANGSMITH_ENDPOINT=\"" + url + `"
export LANGSMITH_TRACING=true
export OPENAI_BASE_URL="` + url + "/v1\"\n")); err != nil {
		return 0, err
	}
	return 0, nil
}
