use std::collections::{BTreeMap, BTreeSet};

#[derive(Debug, Clone)]
pub struct ParsedFlags {
    values: BTreeMap<String, String>,
    bools: BTreeMap<String, bool>,
    explicit: BTreeSet<String>,
    pub help_requested: bool,
}

impl ParsedFlags {
    pub fn get_str<'a>(&'a self, name: &str, default: &'a str) -> &'a str {
        self.values
            .get(name)
            .map(String::as_str)
            .unwrap_or(default)
    }

    pub fn get_bool(&self, name: &str, default: bool) -> bool {
        self.bools.get(name).copied().unwrap_or(default)
    }

    pub fn get_usize(&self, name: &str, default: usize) -> Result<usize, String> {
        match self.values.get(name) {
            None => Ok(default),
            Some(raw) => raw
                .parse::<usize>()
                .map_err(|_| format!("invalid integer value {raw:?} for flag --{name}")),
        }
    }

    pub fn is_explicit(&self, name: &str) -> bool {
        self.explicit.contains(name)
    }
}

/// Go `flag.FlagSet`-compatible parser supporting `--flag val`, `--flag=val`,
/// `-flag val`, `-flag=val`, and boolean flags (`--json`, `--json=true|false`).
pub fn parse_flags(
    args: &[String],
    value_flags: &[&str],
    bool_flags: &[&str],
) -> Result<ParsedFlags, String> {
    let mut values = BTreeMap::new();
    let mut bools = BTreeMap::new();
    let mut explicit = BTreeSet::new();
    let mut help_requested = false;

    let mut i = 0;
    while i < args.len() {
        let arg = &args[i];
        if arg == "--" {
            break;
        }
        if arg == "-h" || arg == "--help" || arg == "-help" {
            help_requested = true;
            i += 1;
            continue;
        }
        let stripped = if let Some(s) = arg.strip_prefix("--") {
            s
        } else if let Some(s) = arg.strip_prefix('-') {
            s
        } else {
            return Err(format!("unexpected positional argument: {arg:?}"));
        };

        let (name, inline_val) = match stripped.split_once('=') {
            Some((k, v)) => (k, Some(v)),
            None => (stripped, None),
        };

        if bool_flags.contains(&name) {
            let val = match inline_val {
                None => true,
                Some(raw) => parse_bool(raw, name)?,
            };
            bools.insert(name.to_string(), val);
            explicit.insert(name.to_string());
            i += 1;
            continue;
        }

        if value_flags.contains(&name) {
            let val = take_flag_value(args, &mut i, name, inline_val, value_flags, bool_flags)?;
            values.insert(name.to_string(), val);
            explicit.insert(name.to_string());
            continue;
        }

        return Err(format!("flag provided but not defined: --{name}"));
    }

    Ok(ParsedFlags {
        values,
        bools,
        explicit,
        help_requested,
    })
}

fn take_flag_value(
    args: &[String],
    i: &mut usize,
    name: &str,
    inline_val: Option<&str>,
    value_flags: &[&str],
    bool_flags: &[&str],
) -> Result<String, String> {
    if let Some(v) = inline_val {
        *i += 1;
        return Ok(v.to_string());
    }
    let next = args
        .get(*i + 1)
        .ok_or_else(|| format!("flag needs an argument: --{name}"))?;
    let is_flag = next == "-h"
        || next.strip_prefix("--").is_some_and(|rest| {
            let fname = rest.split('=').next().unwrap_or(rest);
            fname == "help" || bool_flags.contains(&fname) || value_flags.contains(&fname)
        });
    if is_flag {
        return Err(format!("flag needs an argument: --{name}"));
    }
    *i += 2;
    Ok(next.clone())
}

fn parse_bool(raw: &str, name: &str) -> Result<bool, String> {
    match raw.to_ascii_lowercase().as_str() {
        "1" | "t" | "true" => Ok(true),
        "0" | "f" | "false" => Ok(false),
        _ => Err(format!("invalid boolean value {raw:?} for flag --{name}")),
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn s(items: &[&str]) -> Vec<String> {
        items.iter().map(|x| (*x).to_string()).collect()
    }

    #[test]
    fn parses_double_and_single_dash_forms() {
        let parsed = parse_flags(
            &s(&[
                "--topics=rust,go",
                "-limit",
                "10",
                "--json",
                "-api-base=http://127.0.0.1:9999",
            ]),
            &["topics", "limit", "api-base"],
            &["json"],
        )
        .expect("parse flags");

        assert_eq!(parsed.get_str("topics", ""), "rust,go");
        assert_eq!(parsed.get_usize("limit", 5).unwrap(), 10);
        assert!(parsed.get_bool("json", false));
        assert_eq!(parsed.get_str("api-base", ""), "http://127.0.0.1:9999");
        assert!(parsed.is_explicit("topics"));
        assert!(!parsed.is_explicit("orgs"));
    }

    #[test]
    fn rejects_unknown_and_missing_value_flags() {
        assert!(parse_flags(&s(&["--bogus"]), &["topics"], &["json"]).is_err());
        assert!(parse_flags(&s(&["--limit"]), &["limit"], &["json"]).is_err());
        assert!(parse_flags(&s(&["--json=maybe"]), &[], &["json"]).is_err());
    }
}
