package dmb

import (
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func autostartValidate(addr string) error {
	if !validStudioAddr(addr) {
		return UsageError{Message: "invalid bind address \"" + addr + "\""}
	}
	return nil
}

func autostartPlist(binaryValue, addr string) string {
	exe := rt.Replace(xmlEscape(binaryValue), "'", "&apos;")
	host := rt.Replace(xmlEscape(addr), "'", "&apos;")
	lines := []string{`<?xml version="1.0" encoding="UTF-8"?>`, `<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">`, "<plist version=\"1.0\"><dict>", "  <key>Label</key><string>com.deepmodebot.studio</string>", "  <key>ProgramArguments</key><array>", "    <string>" + exe + "</string><string>serve</string><string>--addr</string><string>" + host + "</string>", "  </array>", "  <key>RunAtLoad</key><true/>", "  <key>KeepAlive</key><true/>", "</dict></plist>", ""}
	return strings.Join(lines, "\n")
}

func autostartUnit(binaryValue, addr string) string {
	exe := rt.Replace(rt.Replace(rt.Replace(rt.Replace(rt.Replace(rt.Replace(binaryValue, "\\", "\\\\"), "\"", "\\\""), "%", "%%"), "\r", ""), "\n", ""), "\x00", "")
	return `[Unit]
Description=Deepmode Studio Self-Hosted Runtime
After=network.target

[Service]
ExecStart="` + exe + "\" serve --addr " + addr + `
Restart=always
RestartSec=3

[Install]
WantedBy=default.target
`
}

func autostartVbs(binaryValue, addr string) (string, error) {
	if strings.Contains(binaryValue, "\r") || strings.Contains(binaryValue, "\n") || strings.Contains(binaryValue, "\x00") {
		return "", UsageError{Message: "invalid control character in binary path"}
	}
	if err := autostartValidate(addr); err != nil {
		return "", err
	}
	exe := rt.Replace(binaryValue, "\"", "\"\"")
	return `CreateObject("WScript.Shell").Run """` + exe + "\"\" serve --addr " + addr + " --if-not-running\", 0, False\r\n", nil
}
