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

fn validate_bind_addr(addr: &str) -> Result<(), String> {
    if addr.chars().any(|c| " \t\r\n\"'`;|&$".contains(c)) {
        return Err(format!("invalid bind address \"{addr}\""));
    }
    let Some((host, port)) = addr.rsplit_once(':') else {
        return Err(format!("invalid bind address \"{addr}\""));
    };
    if host.is_empty() || port.is_empty() || port.parse::<u16>().is_err() {
        return Err(format!("invalid bind address \"{addr}\""));
    }
    Ok(())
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
        let vbs_body = format!(
            "CreateObject(\"WScript.Shell\").Run \"\"\"{bin_str}\"\" serve --addr {addr} --if-not-running\", 0, False\r\n"
        );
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
        let plist = format!(
            r#"<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
  <key>Label</key><string>com.deepmodebot.studio</string>
  <key>ProgramArguments</key><array>
    <string>{bin_str}</string><string>serve</string><string>--addr</string><string>{addr}</string>
  </array>
  <key>RunAtLoad</key><true/>
  <key>KeepAlive</key><true/>
</dict></plist>
"#
        );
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
        let unit = format!(
            "[Unit]\nDescription=Deepmode Studio Self-Hosted Runtime\nAfter=network.target\n\n[Service]\nExecStart={bin_str} serve --addr {addr}\nRestart=always\nRestartSec=3\n\n[Install]\nWantedBy=default.target\n"
        );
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
    let escaped = bin.replace('\'', "''");
    let ps_cmd = format!(
        "Invoke-CimMethod -ClassName Win32_Process -MethodName Create -Arguments @{{ CommandLine = '\"{escaped}\" serve --addr {addr} --if-not-running' }} | Out-Null"
    );
    let out = Command::new("powershell")
        .args(["-NoProfile", "-WindowStyle", "Hidden", "-Command", &ps_cmd])
        .output()
        .map_err(|e| format!("start detached daemon: {e}"))?;
    if !out.status.success() {
        return Err(format!(
            "start detached daemon failed: {}",
            String::from_utf8_lossy(&out.stderr).trim()
        ));
    }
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
