package dmb

import (
	"strconv"
	"strings"
	"time"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func visualBrowser(h *Host) *string {
	for _, name := range []string{"chrome", "chromium", "chromium-browser", "google-chrome", "msedge"} {
		if found := doctorTool(h, name); found != nil {
			return new(*found)
		}
	}
	var paths []string
	if sys.Target() == sys.Windows {
		paths = []string{`C:\Program Files\Google\Chrome\Application\chrome.exe`, `C:\Program Files (x86)\Google\Chrome\Application\chrome.exe`, `C:\Program Files (x86)\Microsoft\Edge\Application\msedge.exe`, `C:\Program Files\Microsoft\Edge\Application\msedge.exe`}
	} else if sys.Target() == sys.MacOS {
		paths = []string{"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome", "/Applications/Microsoft Edge.app/Contents/MacOS/Microsoft Edge"}
	} else {
		paths = []string{}
	}
	for _, path := range paths {
		if motionRegular(h, path) {
			return new(path)
		}
	}
	return nil
}

func visualMime(path string) string {
	v, _ := rt.Extension(path)
	subject := rt.AsciiLower(v)
	switch subject {
	case "html", "htm":
		return "text/html; charset=utf-8"
	case "css":
		return "text/css; charset=utf-8"
	case "js", "mjs":
		return "application/javascript; charset=utf-8"
	case "json":
		return "application/json; charset=utf-8"
	case "svg":
		return "image/svg+xml"
	case "png":
		return "image/png"
	case "jpg", "jpeg":
		return "image/jpeg"
	case "webp":
		return "image/webp"
	case "woff2":
		return "font/woff2"
	default:
		return "application/octet-stream"
	}
}

func visualAsset(h *Host, root, request string) *string {
	parts := rt.Fields(request)
	if len(parts) < 2 || parts[0] != "GET" || !strings.HasPrefix(parts[1], "/") {
		return nil
	}
	raw := rt.Split(parts[1], "?")[0]
	rel := raw[1:len(raw)]
	if strings.Contains(rel, "\\") || strings.Contains(rel, ":") || strings.HasPrefix(rel, "/") {
		return nil
	}
	path := nativeJoin(root, rel)
	if wsIsDir(h, path) {
		path = nativeJoin(path, "index.html")
	}
	realValue, err := realPath(h, path)
	if err != nil {
		return nil
	}
	ok := !motionRegular(h, realValue)
	if !ok {
		v, _ := inside(h, realValue, root)
		ok = !v
	}
	if ok {
		return nil
	}
	return new(realValue)
}

func visualServe(h *Host, fd *sys.File, root string) error {
	if err := h.Net.SetNonblocking(fd, true); err != nil {
		return err
	}
	bytesValue := []byte(nil)
	start := h.Clock.Now()
	for len(bytesValue) < 16384 && h.Clock.Now()-start < 2000000000 {
		n, err := h.Net.RecvUpto(fd, &bytesValue, 4096)
		if err != nil {
			if failure, ok := err.(sys.IoError); ok && failure.Kind == sys.WouldBlock {
				h.Clock.Sleep(time.Duration(2) * time.Millisecond)
				continue
			}
			if failure2, ok2 := err.(sys.IoError); ok2 {
				return sys.IoError{Kind: failure2.Kind, Path: failure2.Path}
			}
		}
		if n == 0 {
			return nil
		}
		if httpEnd(bytesValue, 0, true) == nil {
			continue
		}
		request := rt.Lossy(bytesValue)
		found := visualAsset(h, root, request)
		if found == nil {
			if err := h.Net.Send(fd, []byte("HTTP/1.1 404 Not Found\r\nContent-Length: 9\r\nConnection: close\r\n\r\nNot Found")); err != nil {
				return err
			}
			return nil
		}
		body, err := h.Fs.Read(*found)
		if err != nil {
			return err
		}
		data := rulesBytes("HTTP/1.1 200 OK\r\nContent-Type: " + visualMime(*found) + "\r\nContent-Length: " + strconv.Itoa(len(body)) + "\r\nConnection: close\r\n\r\n")
		data = append(data, body...)
		return visualSendAll(h, fd, start, data)
	}
	return nil
}

func visualSendAll(h *Host, fd *sys.File, start int, data []byte) error {
	sent := 0
	for sent < len(data) && h.Clock.Now()-start < 10000000000 {
		wrote, err := h.Net.SendFrom(fd, data, sent)
		if err != nil {
			if failure, ok := err.(sys.IoError); ok && failure.Kind == sys.WouldBlock {
				h.Clock.Sleep(time.Duration(2) * time.Millisecond)
				continue
			}
			if failure2, ok2 := err.(sys.IoError); ok2 {
				return sys.IoError{Kind: failure2.Kind, Path: failure2.Path}
			}
		}
		if wrote == 0 {
			break
		}
		sent += wrote
	}
	return nil
}

type VisualCapture struct {
	Browser string
	URL     string
	Root    string
	WaitMs  int
}

func visualScreenshot(h *Host, cfg VisualCapture, listener **sys.File, output, size string) bool {
	cmd := sys.NewCommand(cfg.Browser)
	cmd.Args = []string{"--headless=new", "--disable-gpu", "--hide-scrollbars", "--window-size=" + size, "--virtual-time-budget=" + strconv.Itoa(cfg.WaitMs), "--screenshot=" + output, cfg.URL}
	opts := sys.SpawnOptions{Stdin: sys.StdinNull, Stdout: sys.Discard, Stderr: sys.Discard, OwnGroup: true, ResetSigpipe: true}
	child, err := h.Process.Spawn(cmd, opts)
	if err != nil {
		return false
	}
	start := h.Clock.Now()
	for h.Clock.Now()-start < 120000000000 {
		v, err := child.WaitWithin(5000000)
		if err != nil {
			break
		}
		if v != nil {
			status, err := child.CloseExit()
			if err != nil {
				return false
			}
			return status == sys.ExitCode(0) && motionRegular(h, output)
		}
		if listener != nil {
			leave := func() (leave bool) {
				fd, err := h.Net.AcceptNonblocking(*listener)
				if err != nil {
					return true
				}
				defer func() {
					h.Net.CloseQuiet(fd)
				}()
				_ = visualServe(h, fd, cfg.Root)
				return false
			}()
			if leave {
				continue
			}
		}
	}
	child.Abort()
	return false
}

func visualCapture(h *Host, target, dir string, wait int) (rt.Map[string, string], error) {
	var shots rt.Map[string, string]
	found := visualBrowser(h)
	if found == nil {
		return shots, nil
	}
	cfg := VisualCapture{Browser: *found, URL: target, Root: "", WaitMs: max(wait, 800)}
	var listener **sys.File
	if visualRemote(target) {
		listener = nil
	} else {
		directory := wsIsDir(h, target)
		if directory {
			cfg.Root = target
		} else {
			v, err := rt.ParentPathIn(rt.HostFlavor(), target)
			if err != nil {
				v = "."
			}
			cfg.Root = v
		}
		var file string
		if directory {
			file = ""
		} else {
			file = structureLeaf(rt.Replace(target, "\\", "/"))
		}
		addr, err := sys.ParseSocket("127.0.0.1:0")
		if err != nil {
			return shots, nil
		}
		server, err := h.Net.Listen(addr, sys.ListenOptions{})
		if err != nil {
			return rt.Map[string, string]{}, err
		}
		port, err := h.Net.LocalPort(server)
		if err != nil {
			h.Net.CloseQuiet(server)
			return shots, nil
		}
		cfg.URL = "http://127.0.0.1:" + strconv.Itoa(int(port)) + "/" + file
		listener = new(server)
	}
	defer func() {
		if listener != nil {
			h.Net.CloseQuiet(*listener)
		}
	}()
	for _, item := range []rt.Tuple2[string, string]{rt.Tuple2[string, string]{A: "desktop", B: "1440,900"}, rt.Tuple2[string, string]{A: "mobile", B: "390,844"}} {
		file2 := nativeJoin(dir, item.A+"-top.png")
		if visualScreenshot(h, cfg, listener, file2, item.B) {
			shots.Insert(item.A+"_top", file2)
		}
	}
	return shots, nil
}
