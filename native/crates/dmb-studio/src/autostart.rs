use serde_json::{json, Value};
use std::io::{Read, Write};
use std::net::{TcpStream, ToSocketAddrs};
use std::path::PathBuf;
use std::process::Command;
use std::time::Duration;

pub const WINDOWS_TASK_NAME: &str = "DeepmodebotStudio";

pub fn stable_binary_path() -> PathBuf {
    let name = if cfg!(windows) {
        "dmb-studio.exe"
    } else {
        "dmb-studio"
    };
    dmb_core::paths::home_dir()
        .join(".deepmodebot")
        .join("bin")
        .join(name)
}

pub fn install_binary() -> Result<PathBuf, String> {
    let src = std::env::current_exe().map_err(|e| format!("current_exe: {e}"))?;
    let dst = stable_binary_path();
    if dmb_core::paths::norm_compare_key(&src) == dmb_core::paths::norm_compare_key(&dst) {
        return Ok(dst);
    }
    if let Some(parent) = dst.parent() {
        std::fs::create_dir_all(parent).map_err(|e| format!("mkdir bin dir: {e}"))?;
    }
    let tmp = dst.with_extension(if cfg!(windows) { "exe.new" } else { "new" });
    std::fs::copy(&src, &tmp).map_err(|e| format!("copy binary: {e}"))?;
    #[cfg(unix)]
    {
        use std::os::unix::fs::PermissionsExt;
        let _ = std::fs::set_permissions(&tmp, std::fs::Permissions::from_mode(0o755));
    }
    match std::fs::rename(&tmp, &dst) {
        Ok(()) => Ok(dst),
        Err(e) => {
            let _ = std::fs::remove_file(&tmp);
            if dst.is_file() {
                Ok(dst)
            } else {
                Err(format!("rename binary: {e}"))
            }
        }
    }
}

pub fn is_healthy(addr: &str) -> bool {
    let addr = if addr.is_empty() {
        "127.0.0.1:8765"
    } else {
        addr
    };
    if validate_bind_addr(addr).is_err() {
        return false;
    }
    let Ok(mut addrs) = addr.to_socket_addrs() else {
        return false;
    };
    let Some(sock) = addrs.next() else {
        return false;
    };
    let Ok(mut stream) = TcpStream::connect_timeout(&sock, Duration::from_millis(1500)) else {
        return false;
    };
    let _ = stream.set_read_timeout(Some(Duration::from_millis(1500)));
    let _ = stream.set_write_timeout(Some(Duration::from_millis(1500)));
    let req = format!("GET /ok HTTP/1.1\r\nHost: {addr}\r\nConnection: close\r\n\r\n");
    if stream.write_all(req.as_bytes()).is_err() {
        return false;
    }
    let mut buf = [0u8; 256];
    let Ok(n) = stream.read(&mut buf) else {
        return false;
    };
    let head = String::from_utf8_lossy(&buf[..n]);
    head.starts_with("HTTP/1.1 200") || head.starts_with("HTTP/1.0 200")
}

pub(crate) fn validate_bind_addr(addr: &str) -> Result<(), String> {
    if addr.parse::<std::net::SocketAddr>().is_ok() {
        return Ok(());
    }
    let Some((host, port)) = addr.rsplit_once(':') else {
        return Err(format!("invalid bind address \"{addr}\""));
    };
    if host.is_empty()
        || host.starts_with('-')
        || host.contains("..")
        || port.is_empty()
        || !port.bytes().all(|b| b.is_ascii_digit())
        || port.parse::<u16>().is_err()
    {
        return Err(format!("invalid bind address \"{addr}\""));
    }
    if host.starts_with('[') || host.ends_with(']') {
        let Some(inner) = host.strip_prefix('[').and_then(|s| s.strip_suffix(']')) else {
            return Err(format!("invalid bind address \"{addr}\""));
        };
        if inner.parse::<std::net::Ipv6Addr>().is_err() {
            return Err(format!("invalid bind address \"{addr}\""));
        }
        return Ok(());
    }
    if host.contains(':')
        || !host
            .bytes()
            .all(|b| b.is_ascii_alphanumeric() || matches!(b, b'.' | b'_' | b'-'))
    {
        return Err(format!("invalid bind address \"{addr}\""));
    }
    Ok(())
}

fn xml_escape(s: &str) -> String {
    let mut out = String::with_capacity(s.len());
    for ch in s.chars() {
        match ch {
            '&' => out.push_str("&amp;"),
            '<' => out.push_str("&lt;"),
            '>' => out.push_str("&gt;"),
            '"' => out.push_str("&quot;"),
            '\'' => out.push_str("&apos;"),
            c => out.push(c),
        }
    }
    out
}

fn render_macos_plist(bin_str: &str, addr: &str) -> String {
    let bin_xml = xml_escape(bin_str);
    let addr_xml = xml_escape(addr);
    format!(
        r#"<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
  <key>Label</key><string>com.deepmodebot.studio</string>
  <key>ProgramArguments</key><array>
    <string>{bin_xml}</string><string>serve</string><string>--addr</string><string>{addr_xml}</string>
  </array>
  <key>RunAtLoad</key><true/>
  <key>KeepAlive</key><true/>
</dict></plist>
"#
    )
}

fn systemd_quote(s: &str) -> String {
    let mut out = String::with_capacity(s.len() + 2);
    out.push('"');
    for ch in s.chars() {
        match ch {
            '\\' => out.push_str("\\\\"),
            '"' => out.push_str("\\\""),
            '%' => out.push_str("%%"),
            '\r' | '\n' | '\0' => {}
            c => out.push(c),
        }
    }
    out.push('"');
    out
}

fn render_systemd_unit(bin_str: &str, addr: &str) -> String {
    let quoted_bin = systemd_quote(bin_str);
    format!(
        "[Unit]\nDescription=Deepmode Studio Self-Hosted Runtime\nAfter=network.target\n\n[Service]\nExecStart={quoted_bin} serve --addr {addr}\nRestart=always\nRestartSec=3\n\n[Install]\nWantedBy=default.target\n"
    )
}

fn render_windows_vbs(bin_str: &str, addr: &str) -> Result<String, String> {
    if bin_str.chars().any(|c| matches!(c, '\r' | '\n' | '\0')) {
        return Err("invalid control character in binary path".to_string());
    }
    validate_bind_addr(addr)?;
    let escaped_bin = bin_str.replace('"', "\"\"");
    let escaped_addr = addr.replace('"', "\"\"");
    Ok(format!(
        "CreateObject(\"WScript.Shell\").Run \"\"\"{escaped_bin}\"\" serve --addr {escaped_addr} --if-not-running\", 0, False\r\n"
    ))
}

pub fn enable(addr: &str) -> Result<String, String> {
    let addr = if addr.is_empty() {
        "127.0.0.1:8765"
    } else {
        addr
    };
    validate_bind_addr(addr)?;
    let bin = install_binary().map_err(|e| format!("install binary: {e}"))?;
    let bin_str = bin.to_string_lossy().to_string();
    let state_dir = dmb_core::paths::home_dir().join(".deepmodebot");
    let _ = std::fs::create_dir_all(&state_dir);

    if cfg!(windows) {
        let vbs = state_dir.join("studio-autostart.vbs");
        let vbs_body = render_windows_vbs(&bin_str, addr)?;
        std::fs::write(&vbs, &vbs_body).map_err(|e| format!("write vbs: {e}"))?;
        let tr = format!("wscript.exe //B //Nologo \"{}\"", vbs.to_string_lossy());
        let out = Command::new("schtasks")
            .args([
                "/Create",
                "/F",
                "/SC",
                "ONLOGON",
                "/TN",
                WINDOWS_TASK_NAME,
                "/TR",
                &tr,
            ])
            .output();
        let schtasks_ok = out.as_ref().map(|o| o.status.success()).unwrap_or(false);
        if !schtasks_ok {
            let appdata = std::env::var("APPDATA").unwrap_or_default();
            let startup_vbs = PathBuf::from(appdata)
                .join("Microsoft")
                .join("Windows")
                .join("Start Menu")
                .join("Programs")
                .join("Startup")
                .join("DeepmodebotStudio.vbs");
            std::fs::write(&startup_vbs, &vbs_body).map_err(|w_err| {
                format!("schtasks failed and startup folder failed: {w_err}")
            })?;
        }
        if !is_healthy(addr) {
            start_detached_windows(&bin_str, addr)?;
        }
        Ok(format!(
            "enabled (task {WINDOWS_TASK_NAME} + {bin_str}; live at http://{addr})"
        ))
    } else if cfg!(target_os = "macos") {
        let plist_dir = dmb_core::paths::home_dir()
            .join("Library")
            .join("LaunchAgents");
        let _ = std::fs::create_dir_all(&plist_dir);
        let plist_path = plist_dir.join("com.deepmodebot.studio.plist");
        let plist = render_macos_plist(&bin_str, addr);
        std::fs::write(&plist_path, plist).map_err(|e| format!("write plist: {e}"))?;
        let p_str = plist_path.to_string_lossy().to_string();
        let _ = Command::new("launchctl").args(["unload", &p_str]).output();
        let out = Command::new("launchctl")
            .args(["load", "-w", &p_str])
            .output()
            .map_err(|e| format!("launchctl load: {e}"))?;
        if !out.status.success() {
            return Err(format!(
                "launchctl load failed: {}",
                String::from_utf8_lossy(&out.stderr).trim()
            ));
        }
        Ok(format!("enabled (launchd {p_str}; live at http://{addr})"))
    } else {
        let unit_dir = dmb_core::paths::home_dir()
            .join(".config")
            .join("systemd")
            .join("user");
        let _ = std::fs::create_dir_all(&unit_dir);
        let unit_path = unit_dir.join("deepmodebot-studio.service");
        let unit = render_systemd_unit(&bin_str, addr);
        std::fs::write(&unit_path, unit).map_err(|e| format!("write unit: {e}"))?;
        let _ = Command::new("systemctl")
            .args(["--user", "daemon-reload"])
            .output();
        let _ = Command::new("systemctl")
            .args(["--user", "enable", "--now", "deepmodebot-studio.service"])
            .output();
        Ok(format!(
            "enabled (systemd user unit {}; live at http://{addr})",
            unit_path.display()
        ))
    }
}

fn start_detached_windows(bin: &str, addr: &str) -> Result<(), String> {
    use std::process::Stdio;
    validate_bind_addr(addr)?;
    let mut cmd = Command::new(bin);
    cmd.args(["serve", "--addr", addr, "--if-not-running"])
        .stdin(Stdio::null())
        .stdout(Stdio::null())
        .stderr(Stdio::null());
    #[cfg(windows)]
    {
        use std::os::windows::process::CommandExt;
        const CREATE_DETACHED_PROCESS: u32 = 0x0000_0008;
        const CREATE_NO_WINDOW: u32 = 0x0800_0000;
        cmd.creation_flags(CREATE_DETACHED_PROCESS | CREATE_NO_WINDOW);
    }
    let _child = cmd
        .spawn()
        .map_err(|e| format!("start detached daemon: {e}"))?;
    for _ in 0..30 {
        if is_healthy(addr) {
            return Ok(());
        }
        std::thread::sleep(Duration::from_millis(150));
    }
    Err(format!(
        "daemon started but did not become healthy on http://{addr}/ok within 4.5s"
    ))
}

pub fn disable() -> String {
    let state_dir = dmb_core::paths::home_dir().join(".deepmodebot");
    if cfg!(windows) {
        let _ = Command::new("schtasks")
            .args(["/Delete", "/F", "/TN", WINDOWS_TASK_NAME])
            .output();
        let _ = std::fs::remove_file(state_dir.join("studio-autostart.vbs"));
        if let Ok(appdata) = std::env::var("APPDATA") {
            let _ = std::fs::remove_file(
                PathBuf::from(appdata)
                    .join("Microsoft")
                    .join("Windows")
                    .join("Start Menu")
                    .join("Programs")
                    .join("Startup")
                    .join("DeepmodebotStudio.vbs"),
            );
        }
        format!("removed Windows autostart task {WINDOWS_TASK_NAME}")
    } else if cfg!(target_os = "macos") {
        let p = dmb_core::paths::home_dir()
            .join("Library")
            .join("LaunchAgents")
            .join("com.deepmodebot.studio.plist");
        let p_str = p.to_string_lossy().to_string();
        let _ = Command::new("launchctl").args(["unload", &p_str]).output();
        let _ = std::fs::remove_file(&p);
        format!("removed launchd agent {p_str}")
    } else {
        let _ = Command::new("systemctl")
            .args(["--user", "disable", "--now", "deepmodebot-studio.service"])
            .output();
        let p = dmb_core::paths::home_dir()
            .join(".config")
            .join("systemd")
            .join("user")
            .join("deepmodebot-studio.service");
        let _ = std::fs::remove_file(&p);
        format!("removed systemd user service {}", p.display())
    }
}

pub fn status(addr: &str) -> Value {
    let addr = if addr.is_empty() {
        "127.0.0.1:8765"
    } else {
        addr
    };
    let registered = if cfg!(windows) {
        let sch = Command::new("schtasks")
            .args(["/Query", "/TN", WINDOWS_TASK_NAME])
            .output()
            .map(|o| o.status.success())
            .unwrap_or(false);
        if sch {
            true
        } else if let Ok(appdata) = std::env::var("APPDATA") {
            PathBuf::from(appdata)
                .join("Microsoft")
                .join("Windows")
                .join("Start Menu")
                .join("Programs")
                .join("Startup")
                .join("DeepmodebotStudio.vbs")
                .is_file()
        } else {
            false
        }
    } else if cfg!(target_os = "macos") {
        dmb_core::paths::home_dir()
            .join("Library")
            .join("LaunchAgents")
            .join("com.deepmodebot.studio.plist")
            .is_file()
    } else {
        dmb_core::paths::home_dir()
            .join(".config")
            .join("systemd")
            .join("user")
            .join("deepmodebot-studio.service")
            .is_file()
    };

    json!({
        "registered": registered,
        "running": is_healthy(addr),
        "url": format!("http://{addr}"),
        "stable_binary": stable_binary_path().to_string_lossy().to_string(),
    })
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn bind_addr_validation_is_strict() {
        assert!(validate_bind_addr("127.0.0.1:8765").is_ok());
        assert!(validate_bind_addr("[::1]:8765").is_ok());
        assert!(validate_bind_addr("localhost:8765").is_ok());
        assert!(validate_bind_addr("studio.local:9000").is_ok());
        assert!(validate_bind_addr("127.0.0.1:8765\r\nX-Inject: 1").is_err());
        assert!(validate_bind_addr("host<xml>:8765").is_err());
        assert!(validate_bind_addr("127.0.0.1:+8765").is_err());
        assert!(validate_bind_addr("-flag:8765").is_err());
        assert!(validate_bind_addr("a/b:8765").is_err());
        assert!(validate_bind_addr("bad;cmd:8765").is_err());
    }

    #[test]
    fn autostart_renderers_escape_paths_and_addresses() {
        let plist = render_macos_plist("/Users/a&b/<dir>/dmb-studio", "127.0.0.1:8765");
        assert!(plist.contains("<string>/Users/a&amp;b/&lt;dir&gt;/dmb-studio</string>"));
        assert!(!plist.contains("<dir>"));

        let unit = render_systemd_unit("/home/my user/bin/dmb-studio", "127.0.0.1:8765");
        assert!(unit.contains("ExecStart=\"/home/my user/bin/dmb-studio\" serve --addr 127.0.0.1:8765"));

        let vbs = render_windows_vbs(r#"C:\Users\a"b\dmb-studio.exe"#, "127.0.0.1:8765").unwrap();
        assert!(vbs.contains(r#"C:\Users\a""b\dmb-studio.exe"#));
        assert!(render_windows_vbs("C:\\bad\npath\\dmb.exe", "127.0.0.1:8765").is_err());
    }
}
