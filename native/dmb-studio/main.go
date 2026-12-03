package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"deepmodebot/dmb-studio/internal/api"
	"deepmodebot/dmb-studio/internal/autostart"
	"deepmodebot/dmb-studio/internal/config"
	"deepmodebot/dmb-studio/internal/evals"
	"deepmodebot/dmb-studio/internal/guard"
	"deepmodebot/dmb-studio/internal/harness"
	"deepmodebot/dmb-studio/internal/ingest"
	"deepmodebot/dmb-studio/internal/orchestrator"
	"deepmodebot/dmb-studio/internal/providers"
	"deepmodebot/dmb-studio/internal/sandbox"
	"deepmodebot/dmb-studio/internal/store"
)

const version = "0.12.0"

func main() {
	if len(os.Args) < 2 {
		printHelp()
		return
	}
	sub := os.Args[1]
	rest := os.Args[2:]
	var err error
	switch sub {
	case "-h", "--help", "help":
		printHelp()
	case "-V", "--version", "version":
		fmt.Println("dmb-studio", version)
	case "serve":
		err = cmdServe(rest, false)
	case "studio":
		err = cmdServe(rest, true)
	case "providers":
		err = cmdProviders(rest)
	case "harnesses":
		err = cmdHarnesses(rest)
	case "run":
		err = cmdRun(rest)
	case "threads":
		err = cmdThreads(rest)
	case "autostart":
		err = cmdAutostart(rest)
	case "env":
		cmdEnv(rest)
	default:
		fmt.Fprintf(os.Stderr, "dmb-studio: unknown command %q\n", sub)
		printHelp()
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "dmb-studio %s: %v\n", sub, err)
		os.Exit(1)
	}
}

func printHelp() {
	fmt.Println(`dmb-studio ` + version + ` — Self-hosted LangSmith + Managed Deep Agents + Subscription Runtime in Go
Usage:
  dmb-studio studio    [--addr 127.0.0.1:8765] [--no-open]   Start local server + open Deepmode Studio UI
  dmb-studio serve     [--addr 127.0.0.1:8765] [--stdio]     Headless daemon (LangSmith + LangGraph + Sandbox + /v1 + /mcp)
  dmb-studio providers [list|login <id>|apikey <id> <key>]   Inspect/connect all 109 omp OAuth + models.yml providers
  dmb-studio harnesses [--json]                              Detect installed subscription CLIs (agy, claude, codex, omp, direct)
  dmb-studio run       [--harness auto] [--model ...] <prompt>  Run one guarded durable turn locally
  dmb-studio threads   [list]                                List local durable threads
  dmb-studio autostart [on|off|status] [--addr 127.0.0.1:8765] Auto-run Studio on logon and start detached now
  dmb-studio env       [--addr 127.0.0.1:8765]               Print keyless LANGSMITH_ENDPOINT / OPENAI_BASE_URL exports`)
}

func boot(repoRoot string) (*api.Server, func(), error) {
	if repoRoot == "" {
		repoRoot, _ = os.Getwd()
	}
	cfg := config.Load(repoRoot)
	st, err := store.Open(cfg.DBPath)
	if err != nil {
		return nil, nil, err
	}
	reg, err := providers.LoadRegistry(cfg.OmpAgentDir)
	if err != nil {
		_ = st.Close()
		return nil, nil, err
	}
	httpClient := cfg.HTTPClient(120 * time.Second)
	pool := providers.NewPool(reg, st, cfg.OmpAgentDir, httpClient)
	oa := providers.NewOAuthManager(pool)
	hm := harness.NewManager(cfg, pool)
	ge := guard.NewEngine(cfg.DeepmodeRoot, cfg.MaxRejections, cfg.StallLimit)
	ge.Pool = pool
	ge.EnableMutate = cfg.EnableMutate
	ge.EnableBlindedJudge = cfg.EnableBlindedJudge
	ge.RevertOnFail = cfg.RevertOnFail
	sm := sandbox.NewManager(cfg.WorktreesDir)
	orch := orchestrator.NewEngine(cfg, st, hm, ge, sm)
	ev := evals.NewRunner(st, hm)
	srv := api.NewServer(cfg, st, pool, oa, hm, ge, sm, orch, ev)
	return srv, func() { _ = st.Close() }, nil
}

func cmdServe(args []string, openUI bool) error {
	if len(args) > 0 && args[0] == "autostart" {
		return cmdAutostart(args[1:])
	}
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	addr := fs.String("addr", "", "Bind address (default 127.0.0.1:8765)")
	repo := fs.String("repo", "", "Default repository root")
	stdio := fs.Bool("stdio", false, "Run MCP JSON-RPC 2.0 on stdio instead of HTTP")
	noOpen := fs.Bool("no-open", false, "Do not auto-open browser")
	ifNotRunning := fs.Bool("if-not-running", false, "Exit 0 immediately if Studio is already healthy on --addr")
	if err := fs.Parse(args); err != nil {
		return err
	}
	bindCheck := *addr
	if bindCheck == "" {
		bindCheck = "127.0.0.1:8765"
	}
	if !*stdio && *ifNotRunning && autostart.IsHealthy(bindCheck) {
		return nil
	}
	if !*stdio && openUI && autostart.IsHealthy(bindCheck) {
		if !*noOpen {
			openBrowser("http://" + bindCheck)
		}
		fmt.Printf("Deepmode Studio is already running at http://%s\n", bindCheck)
		return nil
	}
	srv, cleanup, err := boot(*repo)
	if err != nil {
		return err
	}
	defer cleanup()
	if *addr != "" {
		if _, _, err := net.SplitHostPort(*addr); err != nil {
			return fmt.Errorf("invalid --addr %q: %w", *addr, err)
		}
		srv.Cfg.BindAddr = *addr
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if *stdio {
		return srv.ServeStdioMCP(ctx, os.Stdin, os.Stdout)
	}
	httpSrv := &http.Server{
		Addr:              srv.Cfg.BindAddr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 15 * time.Second,
	}
	url := "http://" + srv.Cfg.BindAddr
	fmt.Printf("Deepmode Studio v%s listening on %s\n", version, url)
	fmt.Printf("  LangSmith Endpoint (keyless): LANGSMITH_ENDPOINT=%s LANGSMITH_TRACING=true\n", url)
	fmt.Printf("  OpenAI Provider Gateway:      OPENAI_BASE_URL=%s/v1\n", url)
	fmt.Printf("  MCP Endpoint:                 %s/mcp\n", url)
	fmt.Printf("  SQLite DB:                    %s\n", srv.Cfg.DBPath)
	fmt.Printf("  omp Providers Catalog:        %d providers (agent.db=%v)\n",
		len(srv.Providers.Registry.ByID), srv.Providers.OmpDBPath != "")
	if openUI && !*noOpen {
		openBrowser(url)
	}
	// Start background cron scheduler and passive CLI session auto-ingestor after listener starts.
	orchestrator.NewScheduler(srv.Orchestrator).Start(ctx)
	ingest.NewWatcher(srv.Store).Start(ctx)
	go func() {
		<-ctx.Done()
		shCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = httpSrv.Shutdown(shCtx)
	}()
	if err := httpSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		return err
	}
	return nil
}

func cmdProviders(args []string) error {
	srv, cleanup, err := boot("")
	if err != nil {
		return err
	}
	defer cleanup()
	ctx := context.Background()
	sub := "list"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		sub = args[0]
		args = args[1:]
	}
	switch sub {
	case "list":
		fs := flag.NewFlagSet("providers list", flag.ContinueOnError)
		connOnly := fs.Bool("connected", false, "Only show connected providers")
		asJSON := fs.Bool("json", false, "Emit JSON")
		_ = fs.Parse(args)
		list := srv.Providers.ListSummaries(ctx, *connOnly)
		if *asJSON {
			b, _ := json.MarshalIndent(list, "", "  ")
			fmt.Println(string(b))
			return nil
		}
		for _, p := range list {
			mark := " "
			if p.Connected {
				mark = "*"
			}
			fmt.Printf("[%s] %-24s %-12s %s\n", mark, p.ID, p.LoginKind, p.Name)
		}
		return nil
	case "login":
		if len(args) < 1 {
			return fmt.Errorf("usage: dmb-studio providers login <provider-id>")
		}
		sess, err := srv.OAuth.StartLogin(ctx, args[0])
		if err != nil {
			return err
		}
		fmt.Printf("Provider: %s (%s)\n", sess.ProviderName, sess.FlowKind)
		if sess.UserCode != "" {
			fmt.Printf("User Code: %s\n", sess.UserCode)
		}
		fmt.Printf("Open URL: %s\n", sess.AuthURL)
		if sess.Instructions != "" {
			fmt.Println(sess.Instructions)
		}
		openBrowser(sess.AuthURL)
		fmt.Println("Waiting for OAuth completion...")
		for i := 0; i < 300; i++ {
			time.Sleep(1 * time.Second)
			cur, _ := srv.OAuth.Get(sess.SessionID)
			if cur.Status == "complete" {
				fmt.Println("Connected successfully!")
				return nil
			}
			if cur.Status == "error" {
				return fmt.Errorf("login failed: %s", cur.Error)
			}
		}
		return fmt.Errorf("login timed out")
	case "apikey":
		if len(args) < 2 {
			return fmt.Errorf("usage: dmb-studio providers apikey <provider-id> <key>")
		}
		if err := srv.OAuth.SaveAPIKey(ctx, args[0], args[1]); err != nil {
			return err
		}
		fmt.Printf("Saved local API key for %s\n", args[0])
		return nil
	default:
		return fmt.Errorf("unknown providers subcommand %q", sub)
	}
}

func cmdHarnesses(args []string) error {
	fs := flag.NewFlagSet("harnesses", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "Emit JSON")
	_ = fs.Parse(args)
	srv, cleanup, err := boot("")
	if err != nil {
		return err
	}
	defer cleanup()
	list := srv.Harness.DetectAll(context.Background())
	if *asJSON {
		b, _ := json.MarshalIndent(list, "", "  ")
		fmt.Println(string(b))
		return nil
	}
	for _, h := range list {
		state := "missing"
		if h.Installed {
			state = "ready"
		}
		if !h.Allowed {
			state += " (disabled)"
		}
		fmt.Printf("%-8s %-18s %-18s %s\n", h.ID, state, h.Mode, h.Label)
	}
	return nil
}

func cmdRun(args []string) error {
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	h := fs.String("harness", "auto", "Harness: auto|agy|claude|codex|omp|direct")
	model := fs.String("model", "", "Model selector (e.g. maven/ri.language-model-service..language-model.gpt-5-6-sol)")
	sandboxTier := fs.String("sandbox", "none", "Sandbox tier: none|worktree|docker")
	repo := fs.String("repo", "", "Repository root")
	if err := fs.Parse(args); err != nil {
		return err
	}
	prompt := strings.TrimSpace(strings.Join(fs.Args(), " "))
	if prompt == "" {
		return fmt.Errorf("prompt is required")
	}
	srv, cleanup, err := boot(*repo)
	if err != nil {
		return err
	}
	defer cleanup()
	ctx := context.Background()
	t, err := srv.Orchestrator.CreateThread(ctx, "deepmode-worker", *h, *model, *repo, *sandboxTier, nil)
	if err != nil {
		return err
	}
	run, err := srv.Orchestrator.ExecuteRun(ctx, t.ThreadID, orchestrator.RunInput{
		Prompt:  prompt,
		Harness: *h,
		Model:   *model,
	})
	if err != nil {
		return err
	}
	var out struct {
		Answer string `json:"answer"`
	}
	_ = json.Unmarshal(run.Outputs, &out)
	fmt.Println(out.Answer)
	return nil
}

func cmdThreads(args []string) error {
	srv, cleanup, err := boot("")
	if err != nil {
		return err
	}
	defer cleanup()
	list, err := srv.Store.ListThreads(context.Background(), 50)
	if err != nil {
		return err
	}
	for _, t := range list {
		fmt.Printf("%s  %-8s  %-8s  %s  %s\n", t.ThreadID[:8], t.Status, t.Harness, t.UpdatedAt[:19], filepath.Base(t.RepoRoot))
	}
	return nil
}

func cmdEnv(args []string) {
	fs := flag.NewFlagSet("env", flag.ContinueOnError)
	addr := fs.String("addr", "127.0.0.1:8765", "Studio bind address")
	_ = fs.Parse(args)
	u := "http://" + *addr
	if runtime.GOOS == "windows" {
		fmt.Printf("$env:LANGSMITH_ENDPOINT = %q\n$env:LANGSMITH_TRACING = \"true\"\n$env:OPENAI_BASE_URL = %q\n", u, u+"/v1")
	} else {
		fmt.Printf("export LANGSMITH_ENDPOINT=%q\nexport LANGSMITH_TRACING=true\nexport OPENAI_BASE_URL=%q\n", u, u+"/v1")
	}
}

func openBrowser(rawURL string) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return
	}
	safeURL := u.String()
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", safeURL)
	case "darwin":
		cmd = exec.Command("open", safeURL)
	default:
		cmd = exec.Command("xdg-open", safeURL)
	}
	_ = cmd.Start()
}

func cmdAutostart(args []string) error {
	sub := "status"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		sub = strings.ToLower(args[0])
		args = args[1:]
	}
	fs := flag.NewFlagSet("autostart", flag.ContinueOnError)
	addr := fs.String("addr", "127.0.0.1:8765", "Bind address")
	asJSON := fs.Bool("json", false, "Emit JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	switch sub {
	case "on", "enable", "start":
		msg, err := autostart.Enable(*addr)
		if err != nil {
			return err
		}
		fmt.Println("Deepmode Studio autostart:", msg)
		return nil
	case "off", "disable":
		fmt.Println("Deepmode Studio autostart:", autostart.Disable())
		return nil
	case "status":
		st := autostart.Status(*addr)
		if *asJSON {
			b, _ := json.MarshalIndent(st, "", "  ")
			fmt.Println(string(b))
			return nil
		}
		fmt.Printf("registered=%v running=%v url=%s binary=%s\n", st["registered"], st["running"], st["url"], st["stable_binary"])
		return nil
	default:
		return fmt.Errorf("usage: dmb-studio autostart [on|off|status] [--addr 127.0.0.1:8765]")
	}
}
