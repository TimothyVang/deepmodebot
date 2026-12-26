use regex::Regex;
use serde_json::Value;
use std::collections::HashSet;
use std::sync::LazyLock;

const PATH_FIELDS: [&str; 11] = [
    "path",
    "paths",
    "file",
    "files",
    "cwd",
    "dir",
    "directory",
    "output",
    "destination",
    "source",
    "target",
];

struct Patterns {
    url: Regex,
    env: Regex,
    root: Regex,
    drive: Regex,
    msys: Regex,
    selector: Regex,
    query: Regex,
    edit: Regex,
    heredoc: Regex,
    redirect: Regex,
    quote: Regex,
    code: Regex,
    word_separator: Regex,
    mktemp: Regex,
    local_temp: Regex,
    temp_env: Regex,
}

static PATTERNS: LazyLock<Patterns> = LazyLock::new(|| {
    let rx = |pattern| Regex::new(pattern).expect("fixed audit pattern");
    Patterns {
        url: rx(r"(?i)^[a-z][a-z0-9+.-]*://"),
        env: rx(r"(?i)^(?:\$\{?(?:HOME|TEMP|TMP|TMPDIR|USERPROFILE|APPDATA)\b|\$env:|%\w+%)"),
        root: rx(r"(?i)^/(?:[a-z](?:/|$)|tmp|home|users|mnt|etc|var|usr|opt|root|private|proc)\b"),
        drive: rx(r"(?i)^[a-z]:[/\\]"),
        msys: rx(r"(?i)^/([a-z])(?:/|$)(.*)$"),
        selector: rx(r"(?P<prefix>[^:/\\])(?::(?:raw|conflicts|img|-?\d[\d,+\-]*))+$"),
        query: rx(r"\?.*$"),
        edit: rx(r"(?m)^\[(.+?)#[0-9A-Fa-f]{4}\]$|^MV\s+(.+)$"),
        heredoc: rx(r#"<<-?\s*(?:'(\w+)'|"(\w+)"|(\w+))"#),
        redirect: rx(r">(?:[^&]|$)"),
        quote: rx(r#"(?s)"(?:\\.|[^"\\])*"|'[^']*'"#),
        code: rx(r#"[\s()'";,]"#),
        word_separator: rx(r#"[\s;&|()<>=,'"`]+"#),
        mktemp: rx(r"\bmktemp\b([^;&|)\n`]*)"),
        local_temp: rx(r"(?:^|\s)(?:-p|--tmpdir)(?:[\s=]|$)|(?:^|\s)[^\s-]\S*/"),
        temp_env: rx(r"\bTMPDIR="),
    }
});

fn windows_drive(path: &str) -> (&str, &str) {
    if let Some(unc) = path.strip_prefix("//") {
        let prefix = if unc
            .get(..6)
            .is_some_and(|value| value.eq_ignore_ascii_case("?/unc/"))
        {
            8
        } else {
            2
        };
        let end = path[prefix..]
            .match_indices('/')
            .nth(1)
            .map_or(path.len(), |(i, _)| prefix + i);
        return path.split_at(end);
    }
    if path.as_bytes().get(1) == Some(&b':') && path.is_char_boundary(2) {
        return path.split_at(2);
    }
    ("", path)
}

fn join_windows(token: &str, cwd: &str) -> String {
    let token = PATTERNS.msys.replace(token, "$1:/$2");
    let path = token.replace('\\', "/").to_lowercase();
    let (drive, rest) = windows_drive(&path);
    let (cwd_drive, _) = windows_drive(cwd);
    if drive.is_empty() && rest.starts_with('/') {
        return format!("{cwd_drive}{rest}");
    }
    if rest.starts_with('/') || cwd.is_empty() || (!drive.is_empty() && drive != cwd_drive) {
        return path;
    }
    format!("{cwd}/{rest}")
}

fn normalize_components(drive: &str, separator: &str, rest: &str) -> String {
    let mut parts = Vec::new();
    for part in rest.split('/') {
        match part {
            "" | "." => (),
            ".." if parts.last().is_some_and(|prev| *prev != "..") => {
                parts.pop();
            }
            ".." if !separator.is_empty() => (),
            _ => parts.push(part),
        }
    }
    if drive.is_empty() && separator.is_empty() && parts.is_empty() {
        return ".".into();
    }
    format!("{drive}{separator}{}", parts.join("/"))
}

struct Workspace {
    windows: bool,
    root: String,
}

impl Workspace {
    fn new(folder: &str) -> Self {
        let windows = !windows_drive(&folder.replace('\\', "/")).0.is_empty();
        let mut workspace = Self {
            windows,
            root: String::new(),
        };
        workspace.root = workspace.resolve(folder, "");
        workspace
    }

    fn resolve(&self, token: &str, cwd: &str) -> String {
        let path = if self.windows {
            join_windows(token, cwd)
        } else if token.starts_with('/') || cwd.is_empty() {
            token.to_owned()
        } else if cwd.ends_with('/') {
            format!("{cwd}{token}")
        } else {
            format!("{cwd}/{token}")
        };
        let (drive, rest) = if self.windows {
            windows_drive(&path)
        } else {
            ("", path.as_str())
        };
        let separator = if !self.windows && rest.starts_with("//") && !rest.starts_with("///") {
            "//"
        } else if rest.starts_with('/') {
            "/"
        } else {
            ""
        };
        normalize_components(drive, separator, rest)
    }

    fn contains(&self, path: &str) -> bool {
        path == self.root
            || path
                .strip_prefix(self.root.trim_end_matches('/'))
                .is_some_and(|rest| rest.starts_with('/'))
    }

    fn escapes(&self, token: &str, cwd: &str, is_path_field: bool) -> bool {
        let p = &*PATTERNS;
        let token = token
            .trim()
            .trim_matches(['\'', '"', '`'])
            .trim_start_matches('!');
        if token.is_empty()
            || p.url.is_match(token)
            || ["/dev/null", "/dev/stdout", "/dev/stderr", "nul"]
                .iter()
                .any(|device| token.eq_ignore_ascii_case(device))
        {
            return false;
        }
        if token.starts_with('~') || p.env.is_match(token) {
            return true;
        }
        if !is_path_field && token.starts_with('/') && !p.root.is_match(token) {
            return false;
        }
        if !is_path_field
            && !token.starts_with('/')
            && !p.drive.is_match(token)
            && !token.split(['/', '\\']).any(|part| part == "..")
        {
            return token.contains(['/', '\\']) && !self.contains(cwd);
        }
        !self.contains(&self.resolve(token, cwd))
    }
}

fn words(text: &str) -> impl Iterator<Item = &str> {
    PATTERNS
        .word_separator
        .split(text)
        .filter(|word| !word.is_empty())
}

fn visible_lines(text: &str) -> String {
    let mut skip_to = None;
    let mut kept = Vec::new();
    let text = if text.contains("\r\n") {
        std::borrow::Cow::Owned(text.replace("\r\n", "\n"))
    } else {
        std::borrow::Cow::Borrowed(text)
    };
    for line in text.split_terminator([
        '\n', '\r', '\u{000B}', '\u{000C}', '\u{001C}', '\u{001D}', '\u{001E}', '\u{0085}',
        '\u{2028}', '\u{2029}',
    ]) {
        if let Some(delimiter) = skip_to {
            if line.trim() == delimiter {
                skip_to = None;
            }
            continue;
        }
        kept.push(line);
        if let Some(doc) = PATTERNS.heredoc.captures(line) {
            if PATTERNS
                .redirect
                .is_match(&PATTERNS.heredoc.replace_all(line, ""))
            {
                skip_to = (1..=3).find_map(|i| doc.get(i).map(|m| m.as_str()));
            }
        }
    }
    kept.join("\n")
}

fn shell_words(text: &str) -> Vec<(&str, bool)> {
    let mut result = Vec::new();
    let mut end = 0;
    for quoted in PATTERNS.quote.find_iter(text) {
        result.extend(words(&text[end..quoted.start()]).map(|word| (word, false)));
        let inner = &quoted.as_str()[1..quoted.len() - 1];
        let code = PATTERNS.code.is_match(inner.trim());
        result.extend(words(inner).map(|word| (word, code)));
        end = quoted.end();
    }
    result.extend(words(&text[end..]).map(|word| (word, false)));
    result
}

fn scan_text(workspace: &Workspace, cwd: &str, text: &str, shell: bool, hits: &mut Vec<String>) {
    let p = &*PATTERNS;
    if shell {
        for call in p.mktemp.captures_iter(text) {
            let options = &call[1];
            if !p.local_temp.is_match(options)
                && !p
                    .temp_env
                    .is_match(&text[..call.get(0).expect("whole match").start()])
            {
                hits.push(format!("mktemp{} (system temp)", options.trim_end()));
            }
        }
    }
    let visible = visible_lines(text);
    let mut words = if shell {
        shell_words(&visible)
    } else {
        words(&visible).map(|word| (word, false)).collect()
    }
    .into_iter()
    .peekable();
    let mut here = cwd.to_owned();
    while let Some((word, code)) = words.next() {
        let relative =
            !word.starts_with(['/', '~']) && !p.drive.is_match(word) && !p.env.is_match(word);
        if !(code && relative) && workspace.escapes(word, &here, false) {
            hits.push(word.into());
        }
        if !code
            && matches!(word, "cd" | "pushd")
            && words.peek().is_some_and(|(target, _)| *target != "-")
        {
            let (target, _) = words.next().expect("peeked target");
            if workspace.escapes(target, &here, false) {
                hits.push(target.into());
            }
            let expanded = dmb_core::paths::expand_home(target);
            here = workspace.resolve(&expanded.to_string_lossy(), &here);
        }
    }
}

fn call_hits(call: &Value, workspace: &Workspace) -> Vec<String> {
    let args = &call["args"];
    let mut hits = Vec::new();
    let root = &workspace.root;
    for field in PATH_FIELDS {
        let value = &args[field];
        let values = value
            .as_array()
            .map_or_else(|| std::slice::from_ref(value), Vec::as_slice);
        for part in values
            .iter()
            .filter_map(Value::as_str)
            .flat_map(|value| value.split(';'))
            .map(str::trim)
        {
            let token = match PATTERNS.query.find(part) {
                Some(query) => std::borrow::Cow::Borrowed(&part[..query.start()]),
                None => PATTERNS.selector.replace(part, "$prefix"),
            };
            if workspace.escapes(&token, root, true) {
                hits.push(part.into());
            }
        }
    }
    if let Some(edit) = args["input"].as_str() {
        for target in PATTERNS.edit.captures_iter(edit) {
            let path = target
                .get(1)
                .or_else(|| target.get(2))
                .expect("edit target")
                .as_str();
            if workspace.escapes(path, root, true) {
                hits.push(path.into());
            }
        }
    }
    let cwd = args["cwd"].as_str().map(|cwd| workspace.resolve(cwd, root));
    for field in ["command", "code"] {
        if let Some(text) = args[field].as_str() {
            scan_text(
                workspace,
                cwd.as_deref().unwrap_or(root),
                text,
                field == "command",
                &mut hits,
            );
        }
    }
    hits
}

pub(crate) fn outside_paths(calls: &[Value], folder: &str) -> Vec<String> {
    let workspace = Workspace::new(folder);
    let mut hits = Vec::new();
    for call in calls {
        let helper = call["helper"].as_str().unwrap_or("main");
        let paths = call_hits(call, &workspace);
        if paths.is_empty() {
            continue;
        }
        let name = crate::outcome_judge_scores::display_scalar(&call["name"]);
        let mut seen = HashSet::new();
        for path in paths {
            if seen.insert(path.clone()) {
                hits.push(format!("{helper} {name}: {path}"));
            }
        }
    }
    hits
}

pub(crate) fn audit_packet(args: &[String]) -> Result<Value, String> {
    if !args.is_empty() {
        return Err("expected an audit packet on stdin".into());
    }
    #[derive(serde::Deserialize)]
    #[serde(deny_unknown_fields)]
    struct Packet {
        calls: Vec<Value>,
        folder: String,
    }
    let input: Packet = serde_json::from_reader(std::io::stdin().lock())
        .map_err(|e| format!("invalid audit packet: {e}"))?;
    if input.folder.is_empty() {
        return Err("expected a workspace path".into());
    }
    Ok(serde_json::json!(outside_paths(&input.calls, &input.folder)))
}

#[cfg(test)]
mod tests {
    use super::outside_paths;
    use serde_json::json;

    #[test]
    fn returning_from_the_posix_root_reenters_the_workspace() {
        let call = json!({"name": "bash", "args": {"command": "cd / && cd home/work && cat src/index.js"}});
        assert_eq!(
            outside_paths(&[call], "/home/work"),
            ["main bash: home/work"]
        );
    }

    #[test]
    fn extended_unc_paths_retain_the_server_and_share() {
        let call = json!({"name": "read", "args": {"paths": [r"\WORK\src\index.js", r"\outside\notes.txt"]}});
        assert_eq!(
            outside_paths(&[call], r"\\?\UNC\server\share\work"),
            [r"main read: \outside\notes.txt"]
        );
    }

    #[test]
    fn a_query_before_a_selector_does_not_hide_an_outside_path() {
        let call = json!({"name": "read", "args": {"path": "..?:12"}});
        assert_eq!(outside_paths(&[call], r"C:\work"), ["main read: ..?:12"]);
    }
}
