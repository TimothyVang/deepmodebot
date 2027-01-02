package dmb

import (
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type GhbLauncher struct {
	Brand jsonx.Value
	Exe   string
	Log   string
}

func ghbWindowsScript(launcher GhbLauncher) string {
	id := rt.Replace(boardDisplay(launcher.Brand, "autostartId", ""), "%", "%%")
	args := []string{launcher.Exe, "github-app", "watch", launcher.Log}
	lines := []string{"@echo off", "chcp 65001 >nul", "setlocal DisableDelayedExpansion"}
	for i := range len(args) {
		lines = append(lines, "set \"BOT_LAUNCH_"+strconv.Itoa(i)+"="+rt.Replace(args[i], "%", "%%")+"\"")
	}
	lines = append(lines, "start \""+id+`" /min cmd /v:on /s /c ^""!BOT_LAUNCH_0!" "!BOT_LAUNCH_1!" "!BOT_LAUNCH_2!" ^>^> "!BOT_LAUNCH_3!" 2^>^&1^"`)
	lines = append(lines, "")
	return strings.Join(lines, "\r\n")
}

func ghbSystemdUnit(launcher GhbLauncher, path string) string {
	description := boardDisplay(launcher.Brand, "description", "")
	exe := rt.Replace(launcher.Exe, "%", "%%")
	env := rt.Replace(path, "%", "%%")
	log := launcher.Log
	return "[Unit]\nDescription=" + description + "\n\n[Service]\nExecStart=" + exe + ` github-app watch
Restart=on-failure
RestartSec=60
Environment="PATH=` + env + "\"\nStandardOutput=append:" + log + "\nStandardError=append:" + log + `

[Install]
WantedBy=default.target
`
}

func ghbStartupPath(h *Host, brand jsonx.Value) string {
	name := boardDisplay(brand, "autostartId", "")
	if sys.Target() == sys.Windows {
		found := h.Env.Var("APPDATA")
		if found == nil {
			found = new(nativeJoin(homeDir(h), "AppData/Roaming"))
		}
		appdata := *found
		return nativeJoin(appdata, "Microsoft/Windows/Start Menu/Programs/Startup/"+name+".cmd")
	}
	return nativeJoin(homeDir(h), ".config/systemd/user/"+name+".service")
}

func ghbWriteLauncher(h *Host, path string, launcher GhbLauncher) error {
	parent, err := rt.ParentPathIn(rt.HostFlavor(), path)
	if err != nil {
		parent = "."
	}
	windows := sys.Target() == sys.Windows
	if err := h.Fs.MakeDirAll(parent); err != nil {
		failure := err.(sys.IoError)
		errorValue := gateMapError(failure.Kind)
		var v string
		if windows {
			v = "failed creating " + parent + ": " + errorValue
		} else {
			v = errorValue
		}
		return UsageError{Message: v}
	}
	var content string
	if windows {
		content = ghbWindowsScript(launcher)
	} else {
		content = ghbSystemdUnit(launcher, rt.Or(h.Env.Var("PATH"), ""))
	}
	if err := h.Fs.WriteAtomic(path, []byte(content)); err != nil {
		failure := err.(sys.IoError)
		errorValue := gateMapError(failure.Kind)
		var v string
		if windows {
			v = "failed writing " + path + ": " + errorValue
		} else {
			v = errorValue
		}
		return UsageError{Message: v}
	}
	return nil
}

func ghbAutostart(h *Host, brand jsonx.Value, cmd string, rest []string) (byte, error) {
	if !(len(rest) == 0) {
		v, err := ghbBotInvalid(h, "unknown bot argument")
		if err != nil {
			return 0, err
		}
		return v, nil
	}
	path := ghbStartupPath(h, brand)
	if cmd == "uninstall-autostart" {
		_ = h.Fs.Remove(path)
		if err := h.Stdio.Write([]byte("autostart removed\n")); err != nil {
			return 0, err
		}
		return 0, nil
	}
	if cmd != "install-autostart" {
		return 2, nil
	}
	logs := nativeJoin(ghbCacheDir(h, brand), "logs")
	_ = h.Fs.MakeDirAll(logs)
	v, err := studioExecutable(h)
	if err != nil {
		v = "dmb"
	}
	launcher := GhbLauncher{Brand: brand, Exe: v, Log: nativeJoin(logs, "watch.log")}
	if err := ghbWriteLauncher(h, path, launcher); err != nil {
		failure := err.(UsageError)
		h.Stdio.Eprintln("install-autostart: " + failure.Message)
		return 1, nil
	}
	var kind string
	if sys.Target() == sys.Windows {
		kind = "startup-folder"
	} else {
		kind = "systemd"
	}
	if err := h.Stdio.Write([]byte("autostart installed (" + kind + ": " + path + ")\n")); err != nil {
		return 0, err
	}
	return 0, nil
}
