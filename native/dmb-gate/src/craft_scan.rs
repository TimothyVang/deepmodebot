use regex::Regex;
use std::borrow::Cow;

pub(crate) struct Lines(Vec<usize>);

impl Lines {
    pub(crate) fn new(text: &str) -> Self {
        Self(text.match_indices('\n').map(|(i, _)| i).collect())
    }

    pub(crate) fn line(&self, off: usize) -> usize {
        self.0.partition_point(|&newline| newline < off) + 1
    }

    pub(crate) fn lines_matching(&self, hay: &str, re: &Regex) -> Vec<usize> {
        let mut lines: Vec<_> = re.find_iter(hay).map(|m| self.line(m.start())).collect();
        lines.dedup();
        lines
    }
}

pub(crate) fn quoted_end(bytes: &[u8], start: usize) -> usize {
    let quote = bytes[start];
    let mut i = start + 1;
    while i < bytes.len() {
        match bytes[i] {
            b'\\' => i += 2,
            b if b == quote => return i + 1,
            _ => i += 1,
        }
    }
    bytes.len()
}

fn code_positions(text: &str) -> impl Iterator<Item = (usize, u8)> + '_ {
    let bytes = text.as_bytes();
    let mut i = 0;
    std::iter::from_fn(move || {
        while let Some(&b) = bytes.get(i) {
            let pos = i;
            if matches!(b, b'\'' | b'"' | b'`') {
                i = quoted_end(bytes, i);
            } else {
                i += 1;
                return Some((pos, b));
            }
        }
        None
    })
}

pub(crate) fn call_bodies<'a>(text: &'a str, pattern: &'a Regex) -> impl Iterator<Item = (usize, &'a str)> {
    let mut positions = code_positions(text).peekable();
    pattern.find_iter(text).filter_map(move |m| {
        while positions.peek().is_some_and(|&(pos, _)| pos < m.start()) {
            positions.next();
        }
        if positions.peek()?.0 != m.start() {
            return None;
        }
        let body = &text[m.end()..];
        let mut depth = 0usize;
        for (pos, b) in code_positions(body) {
            match b {
                b'(' => depth += 1,
                b')' if depth == 0 => return Some((m.start(), &body[..pos])),
                b')' => depth -= 1,
                _ => {}
            }
        }
        Some((m.start(), body))
    })
}

pub(crate) fn leaves_scope(text: &str) -> bool {
    let mut depth = 0usize;
    for (_, byte) in code_positions(text) {
        match byte {
            b'{' => depth += 1,
            b'}' if depth == 0 => return true,
            b'}' => depth -= 1,
            _ => {}
        }
    }
    false
}

pub(crate) fn arguments(body: &str) -> impl Iterator<Item = &str> {
    let mut depth = 0usize;
    let mut start = 0;
    code_positions(body).chain([(body.len(), b',')]).filter_map(move |(i, b)| {
        match b {
            b'(' | b'[' | b'{' => depth += 1,
            b')' | b']' | b'}' => depth = depth.saturating_sub(1),
            b',' if depth == 0 => {
                let argument = body[start..i].trim();
                start = i + 1;
                return Some(argument);
            }
            _ => {}
        }
        None
    })
}

pub(crate) fn python_source(text: &str) -> Cow<'_, str> {
    let bytes = text.as_bytes();
    let mut cleaned = String::new();
    let mut copied = 0;
    let mut i = 0;
    while let Some(&b) = bytes.get(i) {
        let end = match b {
            b'#' => text[i..].find('\n').map_or(bytes.len(), |n| i + n),
            b'\'' | b'"' if bytes[i..].starts_with(&[b; 3]) => {
                let delim = &text[i..i + 3];
                text[i + 3..].find(delim).map_or(bytes.len(), |n| i + n + 6)
            }
            b'\'' | b'"' => { i = quoted_end(bytes, i); continue; }
            _ => { i += 1; continue; }
        };
        cleaned.push_str(&text[copied..i]);
        cleaned.extend(bytes[i..end].iter().map(|&c| if c == b'\n' { '\n' } else { ' ' }));
        copied = end;
        i = end;
    }
    if copied == 0 { return Cow::Borrowed(text); }
    cleaned.push_str(&text[copied..]);
    Cow::Owned(cleaned)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn frontend_motion_100_quoted_calls_and_utf8_offsets() {
        let text = "é 'draw(0)'\ndraw(fn(\"a,)\"), `(`, 3)\ndraw('it\\'s )', 4)";
        let pattern = Regex::new(r"draw\(").unwrap();
        let lines = Lines::new(text);
        let calls: Vec<_> = call_bodies(text, &pattern)
            .map(|(pos, body)| (lines.line(pos), arguments(body).collect::<Vec<_>>())).collect();
        assert_eq!(calls, [(2, vec!["fn(\"a,)\")", "`(`", "3"]), (3, vec!["'it\\'s )'", "4"])]);
    }
}
