use serde_json::Value;

pub fn parse_release(v: Option<&str>) -> Option<[u64; 3]> {
    let s = v?.trim();
    let mut parts = s.split('.');
    let a = parts.next()?.parse::<u64>().ok()?;
    let b = parts.next()?.parse::<u64>().ok()?;
    let c = parts.next()?.parse::<u64>().ok()?;
    if parts.next().is_some() {
        return None;
    }
    Some([a, b, c])
}

#[derive(Debug, Clone, PartialEq, Eq)]
pub struct UpgradeDecision {
    pub install: bool,
    pub reason: String,
}

pub fn upgrade_decision(current: &str, latest: &Value, bin: &str) -> UpgradeDecision {
    let latest_ver = latest.get("version").and_then(Value::as_str);
    let Some(want) = parse_release(latest_ver) else {
        return UpgradeDecision {
            install: false,
            reason: format!("latest is {}, not a release", latest_ver.unwrap_or("unknown")),
        };
    };
    if let Some(have) = parse_release(Some(current)) {
        if want <= have {
            return UpgradeDecision {
                install: false,
                reason: format!("already {current}"),
            };
        }
    }
    let has_bin = match latest.get("bin") {
        Some(Value::String(s)) if !s.is_empty() => {
            latest.get("name").and_then(Value::as_str).unwrap_or(bin) == bin
        }
        Some(Value::Object(map)) => map
            .get(bin)
            .and_then(Value::as_str)
            .map(|s| !s.is_empty())
            .unwrap_or(false),
        _ => false,
    };
    if !has_bin {
        return UpgradeDecision {
            install: false,
            reason: format!("{} has no {bin} command", latest_ver.unwrap_or("unknown")),
        };
    }
    UpgradeDecision {
        install: true,
        reason: format!("{current} -> {}", latest_ver.unwrap_or("unknown")),
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use serde_json::json;

    fn manifest(version: &str, bin: Value) -> Value {
        json!({ "name": "deepmodebot", "version": version, "bin": bin })
    }

    #[test]
    fn parse_release_takes_plain_releases_only() {
        assert_eq!(parse_release(Some("0.9.0")), Some([0, 9, 0]));
        assert_eq!(parse_release(Some("0.0.0-stage")), None);
        assert_eq!(parse_release(None), None);
    }

    #[test]
    fn newer_release_with_command_is_installed() {
        let d = upgrade_decision(
            "0.9.0",
            &manifest("0.9.1", json!({ "deepmodebot": "bin/deepmodebot.mjs" })),
            "deepmodebot",
        );
        assert_eq!(
            d,
            UpgradeDecision {
                install: true,
                reason: "0.9.0 -> 0.9.1".into()
            }
        );
        assert!(
            upgrade_decision(
                "0.9.0",
                &manifest("0.10.0", json!({ "deepmodebot": "bin/deepmodebot.mjs" })),
                "deepmodebot"
            )
            .install
        );
    }

    #[test]
    fn placeholder_downgrade_and_missing_bin_refused() {
        let p = upgrade_decision(
            "0.9.0",
            &json!({ "name": "deepmodebot", "version": "0.0.0-stage" }),
            "deepmodebot",
        );
        assert!(!p.install);
        assert!(p.reason.contains("not a release"));

        assert!(
            !upgrade_decision(
                "0.9.0",
                &manifest("0.9.0", json!({ "deepmodebot": "bin/deepmodebot.mjs" })),
                "deepmodebot"
            )
            .install
        );
        assert!(
            !upgrade_decision(
                "0.9.1",
                &manifest("0.9.0", json!({ "deepmodebot": "bin/deepmodebot.mjs" })),
                "deepmodebot"
            )
            .install
        );

        let no_bin = upgrade_decision("0.9.0", &manifest("0.9.1", json!({})), "deepmodebot");
        assert!(!no_bin.install);
        assert!(no_bin.reason.contains("no deepmodebot command"));
    }
}
