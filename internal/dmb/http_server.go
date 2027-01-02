package dmb

import (
	"net/netip"
	"strconv"
	"strings"
	"time"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func httpBanner(h *Host, cfg StudioConfig, url string) error {
	catalog, err := providerCatalog(h)
	if err != nil {
		catalog = jsonx.Value{}
	}
	auth, _ := catalog.Get("auth")
	rules, _ := auth.Get("providers")
	count := 0
	if rules.IsList() {
		items := rules.Items()
		count = len(items)
	}
	omp := rt.Or(cfg.OmpAgentDir, "")
	ok3 := !(omp == "")
	if ok3 {
		v, _ := h.Fs.Exists(nativeJoin(omp, "agent.db"))
		ok3 = v
	}
	agent := ok3
	if err := h.Stdio.Write([]byte("Deepmode Studio v" + dmbVersion + " listening on " + url + "\n  LangSmith Endpoint (keyless): LANGSMITH_ENDPOINT=" + url + " LANGSMITH_TRACING=true\n  OpenAI Provider Gateway:      OPENAI_BASE_URL=" + url + "/v1\n  MCP Endpoint:                 " + url + "/mcp\n  SQLite DB:                    " + cfg.DBPath + "\n  omp Providers Catalog:        " + strconv.Itoa(count) + " providers (agent.db=" + strconv.FormatBool(agent) + ")\n")); err != nil {
		return err
	}
	return nil
}

func httpListen(h *Host, server *StudioMcp, token string, openUI bool) (byte, error) {
	{
		h := h.Clone()
		h.Signals = sys.LiveSignals()
		v, err := httpServeUntilSignal(h, server, token, openUI)
		if err != nil {
			return 0, err
		}
		return v, nil
	}
}

func httpServeUntilSignal(h *Host, server *StudioMcp, token string, openUI bool) (byte, error) {
	defer func() {
		oauthCloseAll(h, &server.Logins)
	}()
	shutdown, err := studioSignals(h)
	if err != nil {
		return 0, err
	}
	defer func() {
		studioSignalClose(h, shutdown)
	}()
	server.Bridge = bridgeDiscover(h, homeDir(h))
	addr := server.Cfg.BindAddr
	host, _ := httpSplitHostPort(addr)
	var address string
	if host == "localhost" {
		address = rt.Replace(addr, "localhost", "127.0.0.1")
	} else {
		address = addr
	}
	found := parseAddress(h, address)
	if found == nil {
		h.Stdio.Eprintln("dmb-studio serve: invalid --addr \"" + addr + "\"")
		return 1, nil
	}
	var sock netip.AddrPort = *found
	listener, err := h.Net.Listen(sock, sys.ListenOptions{})
	if err != nil {
		return 0, err
	}
	defer func() {
		h.Net.CloseQuiet(listener)
	}()
	port, err := h.Net.LocalPort(listener)
	if err != nil {
		return 0, err
	}
	if strings.Contains(host, ":") {
		server.Cfg.BindAddr = "[" + host + "]:" + strconv.Itoa(int(port))
	} else {
		server.Cfg.BindAddr = host + ":" + strconv.Itoa(int(port))
	}
	url := "http://" + server.Cfg.BindAddr
	if err := httpBanner(h, server.Cfg, url); err != nil {
		return 0, err
	}
	if openUI {
		httpOpenBrowser(h, url)
	}
	var workers []HttpWorker
	defer func() {
		rt.Each(workers, func(worker HttpWorker) { httpStop(h, worker) })
	}()
	var connections []HttpClient
	defer func() {
		rt.Each(connections, func(client HttpClient) { httpClose(h, client) })
	}()
	watcher := SessionWatcher{Home: homeDir(h)}
	clock := StudioScheduler{Next: h.Clock.Now() + 30000000000, Minute: -1}
	if err := h.Net.SetNonblocking(listener, true); err != nil {
		return 0, err
	}
	for {
		v, err := h.Signals.TryRecv(shutdown)
		if err != nil {
			return 0, err
		}
		if v != nil {
			break
		}
		oauthTick(h, server)
		ingestTick(h, &watcher, server.DB)
		var events []string
		prior := len(workers)
		httpReap(h, &workers, &events)
		if len(workers) < prior {
			proxyReconcile(h, &workers, server)
		}
		cronTick(h, &clock, &workers, *server)
		httpClients(h, &connections, &workers, server, token, events)
		client, err := h.Net.AcceptNonblocking(listener)
		if err != nil {
			if failure, ok := err.(sys.IoError); ok && failure.Kind == sys.WouldBlock {
				httpServeTick(h, &workers, &connections, &watcher)
				continue
			}
			if failure2, ok2 := err.(sys.IoError); ok2 {
				return 0, sys.IoError{Kind: failure2.Kind, Path: failure2.Path}
			}
		}
		if len(connections) >= 64 {
			h.Net.CloseQuiet(client)
			continue
		}
		connections = append(connections, HttpClient{
			Fd:     client,
			Start:  h.Clock.Now(),
			Buf:    []byte(nil),
			Frame:  HttpFrame{Req: HttpRequest{Raw: []byte(nil), Method: "GET", Path: "/"}, Decoded: []byte(nil)},
			Output: []byte(nil),
		})
	}
	httpShutdown(h, server.DB, &connections, &workers)
	return 0, nil
}

func httpServeTick(h *Host, workers *[]HttpWorker, connections *[]HttpClient, watcher *SessionWatcher) {
	var delay int64
	if len(*connections) > 0 || len(watcher.Queue) > 0 {
		delay = 1
	} else if len(*workers) > 0 {
		delay = 5
	} else {
		delay = 25
	}
	h.Clock.Sleep(time.Duration(delay) * time.Millisecond)
}

// Stop accepting requests and scheduling work. Give already running jobs
// and buffered replies a bounded drain before the caller closes their handles.
func httpShutdown(h *Host, db int, clients *[]HttpClient, workers *[]HttpWorker) {
	deadline := h.Clock.Now() + 5000000000
	i := 0
	for i < len(*workers) {
		if (*workers)[i].Cron == "@proxy" || (*workers)[i].Pending != nil {
			worker, ok := rt.SwapRemove(workers, i)
			if !ok {
				break
			}
			httpStop(h, worker)
		} else {
			i++
		}
	}
	for h.Clock.Now() < deadline {
		var events []string
		httpReap(h, workers, &events)
		flushing := false
		flushing = httpFlushClients(h, clients, flushing)
		if !flushing && len(*workers) == 0 {
			return
		}
		h.Clock.Sleep(time.Duration(5) * time.Millisecond)
	}
	for j := range len(*workers) {
		_, _ = httpCancelRun(h, *workers, db, (*workers)[j].Thread, (*workers)[j].ID)
	}
}

func httpFlushClients(h *Host, clients *[]HttpClient, flushing bool) bool {
	for j := range len(*clients) {
		if (*clients)[j].Sent >= len((*clients)[j].Output) {
			continue
		}
		state, err := httpWrite(h, &(*clients)[j])
		if err != nil {
			if failure, ok := err.(sys.IoError); ok && failure.Kind == sys.WouldBlock {
				state = HttpProgressPending
			} else if _, ok := err.(sys.IoError); ok {
				state = HttpProgressClose
			}
		}
		if state == HttpProgressPending {
			flushing = true
		}
	}
	return flushing
}
