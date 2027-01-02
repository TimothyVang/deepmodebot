package dmb

import (
	"encoding/hex"
	"slices"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func browserDriver(h *Host, root string) *string {
	if found := h.Env.Var("DMB_PLAYWRIGHT_DRIVER"); found != nil && !(*found == "") {
		return new(*found)
	}
	found2 := assetsRoot(h)
	if found2 == nil {
		return nil
	}
	packageValue := *found2
	if wsReal(h, root) != wsReal(h, packageValue) {
		return nil
	}
	dir := nativeJoin(packageValue, ".scratch/playwright-driver")
	if fileExists(h, nativeJoin(dir, "package/cli.js")) {
		return new(dir)
	}
	return nil
}

func browserLaunchOptions(h *Host) jsonx.Value {
	var flags []jsonx.Value
	for _, flag := range []string{"--disable-background-networking", "--disable-sync", "--no-first-run", "--disable-background-timer-throttling", "--disable-renderer-backgrounding", "--disable-backgrounding-occluded-windows"} {
		flags = append(flags, cockpitStr(flag))
	}
	result := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "args", B: tourRows(flags)}, rt.Tuple2[string, jsonx.Value]{A: "headless", B: jsonx.Bool(true)}})
	if sys.Target() == sys.Windows {
		chrome := nativeJoin(rt.Or(h.Env.Var("PROGRAMFILES"), "C:/Program Files"), "Google/Chrome/Application/chrome.exe")
		edge := nativeJoin(rt.Or(h.Env.Var("PROGRAMFILES(X86)"), "C:/Program Files (x86)"), "Microsoft/Edge/Application/msedge.exe")
		for _, exe := range []string{chrome, edge} {
			if fileExists(h, exe) {
				return tourPut(result, "executablePath", cockpitStr(exe))
			}
		}
	}
	return result
}

func browserOpen(h *Host, pw *AppBrowser, html string, builtin bool) error {
	if _, err := browserCall(h, pw, "", "initialize", cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "sdkLanguage", B: cockpitStr("javascript")}})); err != nil {
		return err
	}
	kind := pw.Chromium
	launched, err := browserCall(h, pw, kind, "launch", browserLaunchOptions(h))
	if err != nil {
		return err
	}
	browser, err := browserChannel(launched, "browser")
	if err != nil {
		return err
	}
	pw.Browser = browser
	isolation := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "offline", B: jsonx.Bool(true)}, rt.Tuple2[string, jsonx.Value]{A: "serviceWorkers", B: cockpitStr("block")}, rt.Tuple2[string, jsonx.Value]{A: "acceptDownloads", B: cockpitStr("deny")}})
	v, err := browserCall(h, pw, browser, "newContext", isolation)
	if err != nil {
		return err
	}
	context, err := browserChannel(v, "context")
	if err != nil {
		return err
	}
	all := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "patterns", B: tourRows([]jsonx.Value{cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "glob", B: cockpitStr("**/*")}})})}})
	if _, err := browserCall(h, pw, context, "setNetworkInterceptionPatterns", all); err != nil {
		return err
	}
	if _, err := browserCall(h, pw, context, "setWebSocketInterceptionPatterns", all); err != nil {
		return err
	}
	if _, err := browserCall(h, pw, context, "newPage", cockpitObject([]rt.Tuple2[string, jsonx.Value]{})); err != nil {
		return err
	}
	if pw.Frame == "" {
		return UsageError{Message: "missing disposable page"}
	}
	if _, err := browserFrameCall(h, pw, "setContent", cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "html", B: cockpitStr(html)}})); err != nil {
		return err
	}
	if builtin {
		probe := tourPut(browserLocator("body"), "name", cockpitStr("data-fuzz-target"))
		marker, err := browserFrameCall(h, pw, "getAttribute", probe)
		if err != nil {
			return err
		}
		if !rt.Equal(marker.AsString(), new("disposable-v1")) {
			return UsageError{Message: "browser target did not opt in"}
		}
	}
	return nil
}

func browserHTML(h *Host, plan jsonx.Value) (string, error) {
	v, v2 := plan.Get("subject")
	if result := rt.TryOK(v, v2, rt.NotFound{}); result.Err == nil {
		bytesValue, err := recoverBytes(h, boardDisplay(result.Value, "entry", ""))
		if err != nil {
			return "", err
		}
		if len(bytesValue) > 1048576 || hex.EncodeToString(rt.SHA256(bytesValue)) != boardDisplay(result.Value, "sha256", "") {
			return "", UsageError{Message: "subject entry identity changed"}
		}
		v3, err := rt.Text(bytesValue)
		if err != nil {
			return "", UsageError{Message: "expected UTF-8 HTML"}
		}
		return v3, nil
	}
	v3, err := packageAsset(h, "native/data/workflow.html")
	if err != nil {
		return "", UsageError{Message: "missing bundled application"}
	}
	return v3, nil
}

func browserSession(h *Host, dir string, plan jsonx.Value, timeout int) error {
	if !rt.IsAbsolute(dir) {
		return UsageError{Message: "expected an absolute Playwright driver path"}
	}
	var v string
	if sys.Target() == sys.Windows {
		v = "node.exe"
	} else {
		v = "node"
	}
	exe := nativeJoin(dir, v)
	cmd := sys.NewCommand(exe)
	cmd.Args = []string{nativeJoin(dir, "package/cli.js"), "run-driver"}
	html, err := browserHTML(h, plan)
	if err != nil {
		return err
	}
	opts := sys.SpawnOptions{Stdin: sys.StdinPipe, Stdout: sys.Capture, Stderr: sys.Inherit, OwnGroup: false, ResetSigpipe: true}
	child, err := h.Process.Spawn(cmd, opts)
	if err != nil {
		return UsageError{Message: "cannot start Playwright driver"}
	}
	pw := AppBrowser{Child: child, Buffer: []byte(nil), Timeout: 30000}
	result := rt.TryUnit(func() error {
		if err := browserOpen(h, &pw, html, !slices.Contains(ompKeys(plan), "subject")); err != nil {
			return err
		}
		pw.Timeout = timeout
		if err := browserSteps(h, &pw, plan); err != nil {
			return err
		}
		return nil
	}())
	closed := false
	if !(pw.Browser == "") {
		browser := pw.Browser
		closed = rt.Try(browserCall(h, &pw, browser, "close", cockpitObject([]rt.Tuple2[string, jsonx.Value]{}))).Err == nil
	}
	driver := pw.Child
	driver.CloseStdin()
	v2, _ := driver.WaitWithin(2000000000)
	if v2 == nil {
		driver.Abort()
		closed = false
	} else if rt.Try(driver.CloseExit()).Err != nil {
		closed = false
	}
	if result.Err != nil {
		errValue := result.Err.(UsageError)
		return errValue
	}
	if !closed {
		return UsageError{Message: "Playwright session did not close cleanly"}
	}
	return nil
}

func browserWorker(h *Host, root string, args []string) error {
	if len(args) != 1 || args[0] != "--allow-disposable-targets" {
		return UsageError{Message: "missing disposable target consent"}
	}
	if err := scheduleContain(48, 3072); err != nil {
		return err
	}
	found := browserDriver(h, root)
	if found == nil {
		return UsageError{Message: "missing Playwright driver"}
	}
	driver := *found
	packet, err := controlPacket(h)
	if err != nil {
		return err
	}
	plan, _ := packet.Get("plan")
	if err := appValidate(h, root, "browser", plan, false); err != nil {
		return err
	}
	ms, err := impactLimit(packet, "action_ms", 1)
	if err != nil {
		return err
	}
	if err := browserSession(h, driver, plan, ms); err != nil {
		return err
	}
	return nil
}

func browserExecute(h *Host, run AppRun, folder string) (AppExit, string, error) {
	exe, err := h.Process.SelfPath()
	if err != nil {
		return AppExit{}, "", UsageError{Message: "missing Blood executable"}
	}
	cmd := sys.NewCommand(exe)
	cmd.Cwd = folder
	cmd.Args = []string{"verify-control", "impact-browser-worker", "--root", run.Root, "--allow-disposable-targets"}
	cmd.Env = new(appEnvironment(h, folder))
	packet := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "plan", B: run.Plan}, rt.Tuple2[string, jsonx.Value]{A: "action_ms", B: cockpitNum(run.ActionMs)}})
	out := []byte(nil)
	exit, err := appProcess(h, cmd, packet.Encode(), run.Timeout, &out)
	if err != nil {
		return AppExit{}, "", err
	}
	v, _ := rt.Text(out)
	return exit, v, nil
}
