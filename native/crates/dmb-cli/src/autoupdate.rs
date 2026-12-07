use crate::state::state_dir;
use dmb_core::process::CmdResult;
use std::fs;
use std::path::Path;

pub const TASK_NAME: &str = "DeepmodebotAutoUpdate";
const CRON_TAG: &str = "# deepmodebot-auto-update";

pub fn cron_with_line(crontab: &str, line: Option<&str>) -> String {
    let mut kept: Vec<String> = crontab
        .split('\n')
        .filter(|l| !l.trim().is_empty() && !l.contains(CRON_TAG))
        .map(str::to_string)
        .collect();
    if let Some(l) = line {
        kept.push(format!("{l} {CRON_TAG}"));
    }
    if kept.is_empty() {
        String::new()
    } else {
        format!("{}\n", kept.join("\n"))
    }
}

fn vbs_run_script(bin_s: &str) -> String {
    let escaped = bin_s.replace('"', "\"\"");
    format!("CreateObject(\"WScript.Shell\").Run \"\"\"{escaped}\"\" update --quiet\", 0, False\r\n")
}

fn cron_command_line(bin_s: &str) -> String {
    let sh_quoted = format!("'{}'", bin_s.replace('\'', "'\\''"));
    let cron_safe = sh_quoted.replace('%', "\\%");
    format!("17 * * * * {cron_safe} update --quiet")
}

pub fn enable_auto_update<F: Fn(&str, &[&str]) -> CmdResult>(
    run: F,
    dmb_bin: &Path,
) -> (bool, String) {
    let bin_s = dmb_bin.to_string_lossy();
    if cfg!(windows) {
        let dir = state_dir();
        if let Err(e) = fs::create_dir_all(&dir) {
            return (false, format!("failed creating {}: {e}", dir.display()));
        }
        let vbs = dir.join("auto-update.vbs");
        let body = vbs_run_script(&bin_s);
        if let Err(e) = fs::write(&vbs, body) {
            return (false, format!("failed writing {}: {e}", vbs.display()));
        }
        let tr = format!("wscript.exe //B //Nologo \"{}\"", vbs.display());
        let r = run(
            "schtasks",
            &["/Create", "/F", "/SC", "HOURLY", "/TN", TASK_NAME, "/TR", &tr],
        );
        let detail = if r.code == 0 {
            format!("scheduled task {TASK_NAME} (hourly)")
        } else {
            r.out.chars().take(300).collect()
        };
        return (r.code == 0, detail);
    }
    let current = run("crontab", &["-l"]);
    let cur_text = if current.code == 0 { &current.stdout } else { "" };
    let line = cron_command_line(&bin_s);
    let next = cron_with_line(cur_text, Some(&line));
    let dir = state_dir();
    if let Err(e) = fs::create_dir_all(&dir) {
        return (false, format!("failed creating {}: {e}", dir.display()));
    }
    let tmp = dir.join(format!("crontab.{}.tmp", std::process::id()));
    if let Err(e) = fs::write(&tmp, next) {
        return (false, format!("failed writing {}: {e}", tmp.display()));
    }
    let tmp_s = tmp.to_string_lossy().to_string();
    let r = run("crontab", &[&tmp_s]);
    let _ = fs::remove_file(&tmp);
    let detail = if r.code == 0 {
        "cron entry (hourly at :17)".to_string()
    } else {
        r.out.chars().take(300).collect()
    };
    (r.code == 0, detail)
}

pub fn disable_auto_update<F: Fn(&str, &[&str]) -> CmdResult>(run: F) {
    if cfg!(windows) {
        let _ = run("schtasks", &["/Delete", "/F", "/TN", TASK_NAME]);
        let _ = fs::remove_file(state_dir().join("auto-update.vbs"));
        return;
    }
    let current = run("crontab", &["-l"]);
    if current.code != 0 {
        return;
    }
    let dir = state_dir();
    if fs::create_dir_all(&dir).is_err() {
        return;
    }
    let tmp = dir.join(format!("crontab.{}.tmp", std::process::id()));
    if fs::write(&tmp, cron_with_line(&current.stdout, None)).is_err() {
        return;
    }
    let tmp_s = tmp.to_string_lossy().to_string();
    let _ = run("crontab", &[&tmp_s]);
    let _ = fs::remove_file(&tmp);
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn cron_line_is_replaced_not_duplicated_and_removable() {
        let base = "0 1 * * * backup\n";
        let once = cron_with_line(base, Some("17 * * * * dmb update --quiet"));
        let twice = cron_with_line(&once, Some("17 * * * * dmb update --quiet"));
        assert_eq!(once, twice);
        assert_eq!(twice.matches(CRON_TAG).count(), 1);
        assert_eq!(cron_with_line(&twice, None), base);
    }

    #[test]
    fn cron_and_vbs_escape_metacharacters() {
        let cron = cron_command_line("/opt/my's 100% $(id)/dmb");
        assert_eq!(cron, "17 * * * * '/opt/my'\\''s 100\\% $(id)/dmb' update --quiet");

        let vbs = vbs_run_script(r#"C:\tools\a"b\dmb.exe"#);
        assert_eq!(
            vbs,
            "CreateObject(\"WScript.Shell\").Run \"\"\"C:\\tools\\a\"\"b\\dmb.exe\"\" update --quiet\", 0, False\r\n"
        );
    }
}
