package autostart

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const WindowsTaskName = "DeepmodebotStudio"

func homeDir() string {
	h, err := os.UserHomeDir()
	if err != nil {
		return "."
	}
	return h
}

// StableBinaryPath returns ~/.deepmodebot/bin/dmb-studio(.exe) so autostart survives worktree cleanup.
func StableBinaryPath() string {
	ext := ""
	if runtime.GOOS == "windows" {
		ext = ".exe"
	}
	return filepath.Join(homeDir(), ".deepmodebot", "bin", "dmb-studio"+ext)
}

// InstallBinary copies the currently running dmb-studio binary into ~/.deepmodebot/bin/.
func InstallBinary() (string, error) {
	src, err := os.Executable()
	if err != nil {
		return "", err
	}
	dst := StableBinaryPath()
	if strings.EqualFold(filepath.Clean(src), filepath.Clean(dst)) {
		return dst, nil
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return "", err
	}
	tmp := dst + ".new"
	in, err := os.Open(src)
	if err != nil {
		return "", err
	}
	defer in.Close()
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
	if err != nil {
		return "", err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return "", err
	}
	_ = out.Close()
	if err := os.Rename(tmp, dst); err != nil {
		// If running binary is locked on Windows, keep existing stable copy if present.
		_ = os.Remove(tmp)
		if _, stErr := os.Stat(dst); stErr == nil {
			return dst, nil
		}
		return "", err
	}
	return dst, nil
}

// IsHealthy probes http://<addr>/ok.
func IsHealthy(addr string) bool {
	if addr == "" {
		addr = "127.0.0.1:8765"
	}
	client := &http.Client{Timeout: 1500 * time.Millisecond}
	resp, err := client.Get("http://" + addr + "/ok")
	if err != nil {
		return false
	}
	_ = resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

// Enable installs the stable binary, registers OS logon autostart, and starts the daemon detached now.
func Enable(addr string) (string, error) {
	if addr == "" {
		addr = "127.0.0.1:8765"
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil || host == "" || port == "" || strings.ContainsAny(addr, " \t\r\n\"'`;|&$") {
		return "", fmt.Errorf("invalid bind address %q", addr)
	}
	bin, err := InstallBinary()
	if err != nil {
		return "", fmt.Errorf("install binary: %w", err)
	}
	stateDir := filepath.Join(homeDir(), ".deepmodebot")
	_ = os.MkdirAll(stateDir, 0o755)

	switch runtime.GOOS {
	case "windows":
		vbs := filepath.Join(stateDir, "studio-autostart.vbs")
		vbsBody := fmt.Sprintf("CreateObject(\"WScript.Shell\").Run \"\"\"%s\"\" serve --addr %s --if-not-running\", 0, False\r\n", bin, addr)
		if err := os.WriteFile(vbs, []byte(vbsBody), 0o600); err != nil {
			return "", err
		}
		tr := fmt.Sprintf(`wscript.exe //B //Nologo "%s"`, vbs)
		// Register ONLOGON scheduled task (runs hidden on login).
		out, err := exec.Command("schtasks", "/Create", "/F", "/SC", "ONLOGON", "/TN", WindowsTaskName, "/TR", tr).CombinedOutput()
		if err != nil {
			// Fallback to Startup folder shortcut/VBS if schtasks requires elevated privileges.
			startupVBS := filepath.Join(os.Getenv("APPDATA"), "Microsoft", "Windows", "Start Menu", "Programs", "Startup", "DeepmodebotStudio.vbs")
			if wErr := os.WriteFile(startupVBS, []byte(vbsBody), 0o600); wErr != nil {
				return "", fmt.Errorf("schtasks failed (%s) and startup folder failed: %w", strings.TrimSpace(string(out)), wErr)
			}
		}
		if !IsHealthy(addr) {
			if err := startDetachedWindows(bin, addr); err != nil {
				return "", err
			}
		}
		return fmt.Sprintf("enabled (task %s + %s; live at http://%s)", WindowsTaskName, bin, addr), nil

	case "darwin":
		plistDir := filepath.Join(homeDir(), "Library", "LaunchAgents")
		_ = os.MkdirAll(plistDir, 0o755)
		plistPath := filepath.Join(plistDir, "com.deepmodebot.studio.plist")
		plist := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
  <key>Label</key><string>com.deepmodebot.studio</string>
  <key>ProgramArguments</key><array>
    <string>%s</string><string>serve</string><string>--addr</string><string>%s</string>
  </array>
  <key>RunAtLoad</key><true/>
  <key>KeepAlive</key><true/>
</dict></plist>
`, bin, addr)
		if err := os.WriteFile(plistPath, []byte(plist), 0o644); err != nil {
			return "", err
		}
		_ = exec.Command("launchctl", "unload", plistPath).Run()
		if out, err := exec.Command("launchctl", "load", "-w", plistPath).CombinedOutput(); err != nil {
			return "", fmt.Errorf("launchctl load failed: %w (%s)", err, strings.TrimSpace(string(out)))
		}
		return fmt.Sprintf("enabled (launchd %s; live at http://%s)", plistPath, addr), nil

	default:
		unitDir := filepath.Join(homeDir(), ".config", "systemd", "user")
		_ = os.MkdirAll(unitDir, 0o755)
		unitPath := filepath.Join(unitDir, "deepmodebot-studio.service")
		unit := fmt.Sprintf(`[Unit]
Description=Deepmode Studio Self-Hosted Runtime
After=network.target

[Service]
ExecStart=%s serve --addr %s
Restart=always
RestartSec=3

[Install]
WantedBy=default.target
`, bin, addr)
		if err := os.WriteFile(unitPath, []byte(unit), 0o644); err != nil {
			return "", err
		}
		_ = exec.Command("systemctl", "--user", "daemon-reload").Run()
		_ = exec.Command("systemctl", "--user", "enable", "--now", "deepmodebot-studio.service").Run()
		return fmt.Sprintf("enabled (systemd user unit %s; live at http://%s)", unitPath, addr), nil
	}
}

func startDetachedWindows(bin, addr string) error {
	// Use WMI Win32_Process.Create so the daemon lives outside the caller's process tree / job object.
	psCmd := fmt.Sprintf(
		`Invoke-CimMethod -ClassName Win32_Process -MethodName Create -Arguments @{ CommandLine = '"%s" serve --addr %s --if-not-running' } | Out-Null`,
		strings.ReplaceAll(bin, `'`, `''`), addr,
	)
	out, err := exec.Command("powershell", "-NoProfile", "-WindowStyle", "Hidden", "-Command", psCmd).CombinedOutput()
	if err != nil {
		return fmt.Errorf("start detached daemon: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	for i := 0; i < 30; i++ {
		if IsHealthy(addr) {
			return nil
		}
		time.Sleep(150 * time.Millisecond)
	}
	return fmt.Errorf("daemon started but did not become healthy on http://%s/ok within 4.5s", addr)
}

// Disable removes the OS logon autostart task/service.
func Disable() string {
	stateDir := filepath.Join(homeDir(), ".deepmodebot")
	switch runtime.GOOS {
	case "windows":
		_ = exec.Command("schtasks", "/Delete", "/F", "/TN", WindowsTaskName).Run()
		_ = os.Remove(filepath.Join(stateDir, "studio-autostart.vbs"))
		_ = os.Remove(filepath.Join(os.Getenv("APPDATA"), "Microsoft", "Windows", "Start Menu", "Programs", "Startup", "DeepmodebotStudio.vbs"))
		return "removed Windows autostart task " + WindowsTaskName
	case "darwin":
		p := filepath.Join(homeDir(), "Library", "LaunchAgents", "com.deepmodebot.studio.plist")
		_ = exec.Command("launchctl", "unload", p).Run()
		_ = os.Remove(p)
		return "removed launchd agent " + p
	default:
		_ = exec.Command("systemctl", "--user", "disable", "--now", "deepmodebot-studio.service").Run()
		p := filepath.Join(homeDir(), ".config", "systemd", "user", "deepmodebot-studio.service")
		_ = os.Remove(p)
		return "removed systemd user service " + p
	}
}

// Status reports whether autostart is registered and whether the local server is currently healthy.
func Status(addr string) map[string]any {
	if addr == "" {
		addr = "127.0.0.1:8765"
	}
	registered := false
	switch runtime.GOOS {
	case "windows":
		if exec.Command("schtasks", "/Query", "/TN", WindowsTaskName).Run() == nil {
			registered = true
		} else if _, err := os.Stat(filepath.Join(os.Getenv("APPDATA"), "Microsoft", "Windows", "Start Menu", "Programs", "Startup", "DeepmodebotStudio.vbs")); err == nil {
			registered = true
		}
	case "darwin":
		_, err := os.Stat(filepath.Join(homeDir(), "Library", "LaunchAgents", "com.deepmodebot.studio.plist"))
		registered = err == nil
	default:
		_, err := os.Stat(filepath.Join(homeDir(), ".config", "systemd", "user", "deepmodebot-studio.service"))
		registered = err == nil
	}
	return map[string]any{
		"registered":    registered,
		"running":       IsHealthy(addr),
		"url":           "http://" + addr,
		"stable_binary": StableBinaryPath(),
	}
}
