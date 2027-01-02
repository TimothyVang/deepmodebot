package dmb

import (
	"strconv"
	"strings"
	"time"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

const autostartTask string = "DeepmodebotStudio"

const autostartService string = "deepmodebot-studio.service"

const autostartDefault string = "127.0.0.1:8765"

func autostartPath(h *Host) string {
	if sys.Target() == sys.Windows {
		return nativeJoin(deepmodebotHome(h), "studio-autostart.vbs")
	}
	if sys.Target() == sys.MacOS {
		return nativeJoin(homeDir(h), "Library/LaunchAgents/com.deepmodebot.studio.plist")
	}
	return nativeJoin(homeDir(h), ".config/systemd/user/"+autostartService)
}

func autostartStartup(h *Host) *string {
	found := h.Env.Var("APPDATA")
	if found == nil {
		return nil
	}
	app := *found
	if app == "" {
		return nil
	}
	return new(nativeJoin(app, "Microsoft/Windows/Start Menu/Programs/Startup/"+autostartTask+".vbs"))
}

func autostartInstall(h *Host) (string, error) {
	src, err := studioExecutable(h)
	if err != nil {
		failure := err.(DbError)
		return "", UsageError{Message: "current_exe: " + failure.Message}
	}
	dir := nativeJoin(deepmodebotHome(h), "bin")
	dst := nativeJoin(dir, "dmb-studio"+sys.ExeSuffix)
	if !installPlain(h, dst) {
		return "", UsageError{Message: "invalid Studio installation path"}
	}
	if err := h.Fs.MakeDirAll(dir); err != nil {
		failure := err.(sys.IoError)
		return "", UsageError{Message: "mkdir bin dir: " + gateMapError(failure.Kind)}
	}
	srcKey, err := normCompareKey(h, src)
	if err != nil {
		srcKey = src
	}
	v, err := normCompareKey(h, dst)
	if err != nil {
		v = dst
	}
	if srcKey == v {
		return dst, nil
	}
	v2, err := installNonce(h)
	if err != nil {
		return "", err
	}
	tmp := nativeJoin(dir, ".studio-"+v2+".new")
	if _, err := h.Fs.CopyFileWith(src, tmp, sys.CopyOptions{Overwrite: sys.FailIfExists}); err != nil {
		failure := err.(sys.IoError)
		return "", UsageError{Message: "copy binary: " + gateMapError(failure.Kind)}
	}
	defer func() {
		_ = h.Fs.Remove(tmp)
	}()
	if sys.Target() != sys.Windows {
		installCommand(h, "/bin/chmod", []string{"755", tmp})
	}
	if err := h.Fs.Rename(tmp, dst); err != nil {
		switch failure := err.(type) {
		case sys.IoError:
			if !fileExists(h, dst) {
				return "", UsageError{Message: "rename binary: " + gateMapError(failure.Kind)}
			}
		}
	}
	return dst, nil
}

func autostartLaunch(h *Host, binaryValue, addr string) error {
	if err := autostartValidate(addr); err != nil {
		return err
	}
	cmd := sys.NewCommand(binaryValue)
	cmd.Args = []string{"serve", "--addr", addr, "--if-not-running"}
	opts := sys.SpawnOptions{Stdin: sys.StdinNull, Stdout: sys.Discard, Stderr: sys.Discard, OwnGroup: false, ResetSigpipe: true, Detached: true}
	child, err := h.Process.Spawn(cmd, opts)
	if err != nil {
		failure := err.(sys.IoError)
		return UsageError{Message: "start detached daemon: " + gateMapError(failure.Kind)}
	}
	subject := child.Detach()
	if subject.Err == nil {
	} else {
		errorValue := subject.Err.(sys.IoDetachError)
		errorValue.Child.Abort()
		return UsageError{Message: "start detached daemon: detach failed"}
	}
	for range 30 {
		if httpHealthy(h, addr) {
			return nil
		}
		h.Clock.Sleep(time.Duration(150) * time.Millisecond)
	}
	return UsageError{Message: "daemon started but did not become healthy on http://" + addr + "/ok within 4.5s"}
}

func autostartWrite(h *Host, path string, body, label string) error {
	if !installPlain(h, path) {
		return UsageError{Message: label + ": invalid path"}
	}
	if err := h.Fs.WriteAtomic(path, []byte(body)); err != nil {
		failure := err.(sys.IoError)
		return UsageError{Message: label + ": " + gateMapError(failure.Kind)}
	}
	return nil
}

func autostartEnable(h *Host, addr string) (string, error) {
	if err := autostartValidate(addr); err != nil {
		return "", err
	}
	binaryValue, err := autostartInstall(h)
	if err != nil {
		failure := err.(UsageError)
		return "", UsageError{Message: "install binary: " + failure.Message}
	}
	path := autostartPath(h)
	if sys.Target() == sys.Windows {
		script, err := autostartVbs(binaryValue, addr)
		if err != nil {
			return "", err
		}
		if err := autostartWrite(h, path, script, "write vbs"); err != nil {
			return "", err
		}
		action := "wscript.exe //B //Nologo \"" + path + "\""
		task := installCommand(h, "schtasks", []string{"/Create", "/F", "/SC", "ONLOGON", "/TN", autostartTask, "/TR", action})
		if !task.OK {
			found := autostartStartup(h)
			if found == nil {
				return "", UsageError{Message: "schtasks failed and startup folder failed: APPDATA unavailable"}
			}
			fallback := *found
			if err := autostartWrite(h, fallback, script, "schtasks failed and startup folder failed"); err != nil {
				return "", err
			}
		}
		if !httpHealthy(h, addr) {
			if err := autostartLaunch(h, binaryValue, addr); err != nil {
				return "", err
			}
		}
		return "enabled (task " + autostartTask + " + " + binaryValue + "; live at http://" + addr + ")", nil
	}
	dir, err := rt.ParentPathIn(rt.HostFlavor(), path)
	if err != nil {
		dir = "."
	}
	_ = h.Fs.MakeDirAll(dir)
	if sys.Target() == sys.MacOS {
		if err := autostartWrite(h, path, autostartPlist(binaryValue, addr), "write plist"); err != nil {
			return "", err
		}
		installCommand(h, "launchctl", []string{"unload", path})
		result := installCommand(h, "launchctl", []string{"load", "-w", path})
		if !result.OK {
			return "", UsageError{Message: "launchctl load failed: " + rt.Trim(result.Stderr)}
		}
		return "enabled (launchd " + path + "; live at http://" + addr + ")", nil
	}
	if err := autostartWrite(h, path, autostartUnit(binaryValue, addr), "write unit"); err != nil {
		return "", err
	}
	installCommand(h, "systemctl", []string{"--user", "daemon-reload"})
	installCommand(h, "systemctl", []string{"--user", "enable", "--now", autostartService})
	return "enabled (systemd user unit " + path + "; live at http://" + addr + ")", nil
}

func autostartDisable(h *Host) string {
	path := autostartPath(h)
	var message string
	if sys.Target() == sys.Windows {
		installCommand(h, "schtasks", []string{"/Delete", "/F", "/TN", autostartTask})
		if found := autostartStartup(h); found != nil && installPlain(h, *found) {
			_ = h.Fs.Remove(*found)
		}
		message = "removed Windows autostart task " + autostartTask
	} else if sys.Target() == sys.MacOS {
		installCommand(h, "launchctl", []string{"unload", path})
		message = "removed launchd agent " + path
	} else {
		installCommand(h, "systemctl", []string{"--user", "disable", "--now", autostartService})
		message = "removed systemd user service " + path
	}
	if installPlain(h, path) {
		_ = h.Fs.Remove(path)
	}
	return message
}

func autostartParse(args []string) (string, string, bool, error) {
	first, ok := rt.At(args, 0)
	if !ok {
		first = "status"
	}
	var action string
	if strings.HasPrefix(first, "-") {
		action = "status"
	} else {
		action = rt.AsciiLower(first)
	}
	var i int
	if strings.HasPrefix(first, "-") {
		i = 0
	} else {
		i = 1
	}
	addr := autostartDefault
	json := false
	for i < len(args) {
		arg := args[i]
		i++
		if arg == "--json" || arg == "-json" {
			json = true
		}
		parts := rt.SplitN(arg, "=", 2)
		if parts[0] != "--addr" && parts[0] != "-addr" {
			continue
		}
		if len(parts) == 2 {
			addr = parts[1]
		} else {
			v, ok2 := rt.At(args, i)
			if !ok2 {
				return "", "", false, UsageError{Message: "flag --addr requires a value"}
			}
			addr = v
			i++
		}
	}
	if addr == "" {
		addr = autostartDefault
	}
	if !ciIn([]string{"on", "enable", "start", "off", "disable", "status"}, action) {
		return "", "", false, UsageError{Message: "usage: dmb-studio autostart [on|off|status] [--addr 127.0.0.1:8765]"}
	}
	return action, addr, json, nil
}

func autostartResult(h *Host, args []string) (string, error) {
	action, addr, json, err := autostartParse(args)
	if err != nil {
		return "", err
	}
	if action == "status" {
		st := studioStatus(h, addr)
		if json {
			return prettyJSON(jsonx.Encode(st)), nil
		}
		return "registered=" + strconv.FormatBool(st.Registered) + " running=" + strconv.FormatBool(st.Running) + " url=" + st.URL + " binary=" + st.StableBinary, nil
	}
	var message string
	if action == "off" || action == "disable" {
		message = autostartDisable(h)
	} else {
		v, err := autostartEnable(h, addr)
		if err != nil {
			return "", err
		}
		message = v
	}
	return "Deepmode Studio autostart: " + message, nil
}

func autostartCLI(h *Host, args []string, sub string) (byte, error) {
	output, err := autostartResult(h, args)
	if err != nil {
		failure := err.(UsageError)
		h.Stdio.Eprintln("dmb-studio " + sub + ": " + failure.Message)
		return 1, nil
	}
	if err := h.Stdio.Write([]byte(output + "\n")); err != nil {
		return 0, err
	}
	return 0, nil
}
