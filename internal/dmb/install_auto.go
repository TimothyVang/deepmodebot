package dmb

import (
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

const installTaskName string = "DeepmodebotAutoUpdate"

const installCronTag string = "# deepmodebot-auto-update"

func installCronWithLine(crontab string, line *string) string {
	var kept strings.Builder
	for _, row := range rt.Split(crontab, "\n") {
		if rt.Trim(row) == "" || strings.Contains(row, installCronTag) {
			continue
		}
		kept.WriteString(row + "\n")
	}
	if line != nil {
		kept.WriteString(*line + " " + installCronTag + "\n")
	}
	return kept.String()
}

func installVbsRunScript(exe string) string {
	escaped := rt.Replace(exe, "\"", "\"\"")
	return `CreateObject("WScript.Shell").Run """` + escaped + "\"\" update --quiet\", 0, False\r\n"
}

func installCronCommandLine(exe string) string {
	safe := rt.Replace(rt.Replace(exe, "'", "'\\''"), "%", "\\%")
	return "17 * * * * '" + safe + "' update --quiet"
}

func installAutoResult(result InstallCommand, success string) (bool, string) {
	if result.Code == 0 {
		return true, success
	}
	return false, firstChars(result.Out, 300)
}

func installAutoFile(h *Host, path, body string) *string {
	dir := deepmodebotHome(h)
	if err := h.Fs.MakeDirAll(dir); err != nil {
		failure := err.(sys.IoError)
		return new("failed creating " + dir + ": " + gateMapError(failure.Kind))
	}
	if err := h.Fs.WriteAtomic(path, []byte(body)); err != nil {
		failure := err.(sys.IoError)
		return new("failed writing " + path + ": " + gateMapError(failure.Kind))
	}
	return nil
}

func installUpdateCron(h *Host, line *string) (bool, string) {
	current := installCommand(h, "crontab", []string{"-l"})
	if line == nil && current.Code != 0 {
		return false, firstChars(current.Out, 300)
	}
	var text string
	if current.Code == 0 {
		text = current.Stdout
	} else {
		text = ""
	}
	next := installCronWithLine(text, line)
	path := installStatePath(h, "crontab."+strconv.Itoa(int(sys.PID()))+".tmp")
	if found := installAutoFile(h, path, next); found != nil {
		return false, *found
	}
	defer func() {
		_ = h.Fs.Remove(path)
	}()
	result := installCommand(h, "crontab", []string{path})
	var v string
	if line != nil {
		v = "cron entry (hourly at :17)"
	} else {
		v = "cron entry removed"
	}
	return installAutoResult(result, v)
}

func installScheduleArgs(path string) []string {
	return []string{"/Create", "/F", "/SC", "HOURLY", "/TN", installTaskName, "/TR", "wscript.exe //B //Nologo \"" + path + "\""}
}

func installEnableAutoUpdate(h *Host, exe string) (bool, string) {
	if sys.Target() != sys.Windows {
		return installUpdateCron(h, new(installCronCommandLine(exe)))
	}
	path := installStatePath(h, "auto-update.vbs")
	if found := installAutoFile(h, path, installVbsRunScript(exe)); found != nil {
		return false, *found
	}
	result := installCommand(h, "schtasks", installScheduleArgs(path))
	return installAutoResult(result, "scheduled task "+installTaskName+" (hourly)")
}

func installDisableAutoUpdate(h *Host) (bool, string) {
	if sys.Target() != sys.Windows {
		return installUpdateCron(h, nil)
	}
	result := installCommand(h, "schtasks", []string{"/Delete", "/F", "/TN", installTaskName})
	_ = h.Fs.Remove(installStatePath(h, "auto-update.vbs"))
	return installAutoResult(result, "scheduled task "+installTaskName+" removed")
}
