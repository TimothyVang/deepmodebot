use super::outcome_freeze::Files;
use std::collections::{BTreeSet, HashMap};
use std::fmt::Write;
use std::ops::Range;

const CONTEXT: usize = 3;

fn lines(text: &str) -> impl Iterator<Item = &str> {
    let mut start = 0;
    let mut chars = text.char_indices().peekable();
    std::iter::from_fn(move || {
        while let Some((at, ch)) = chars.next() {
            if matches!(
                ch,
                '\n' | '\r'
                    | '\x0b'
                    | '\x0c'
                    | '\x1c'
                    | '\x1d'
                    | '\x1e'
                    | '\u{85}'
                    | '\u{2028}'
                    | '\u{2029}'
            ) {
                let mut end = at + ch.len_utf8();
                if ch == '\r' && chars.peek().is_some_and(|(_, ch)| *ch == '\n') {
                    chars.next();
                    end += 1;
                }
                let line = &text[start..end];
                start = end;
                return Some(line);
            }
        }
        if start < text.len() {
            let tail = &text[start..];
            start = text.len();
            return Some(tail);
        }
        None
    })
}

struct Matcher<'a> {
    old: &'a [&'a str],
    new: &'a [&'a str],
    positions: HashMap<&'a str, Vec<usize>>,
}

impl<'a> Matcher<'a> {
    fn new(old: &'a [&'a str], new: &'a [&'a str]) -> Self {
        let mut positions = HashMap::<_, Vec<_>>::new();
        for (index, line) in new.iter().enumerate() {
            positions.entry(*line).or_default().push(index);
        }
        if new.len() >= 200 {
            positions.retain(|_, indices| indices.len() <= new.len() / 100 + 1);
        }
        Self {
            old,
            new,
            positions,
        }
    }

    fn longest(&self, a: Range<usize>, b: Range<usize>) -> (usize, usize, usize) {
        let (mut x, mut y, mut len) = (a.start, b.start, 0);
        let mut previous = HashMap::<usize, usize>::new();
        let mut current = HashMap::new();
        for i in a.clone() {
            current.clear();
            if let Some(indices) = self.positions.get(self.old[i]) {
                let start = indices.partition_point(|j| *j < b.start);
                for &j in &indices[start..] {
                    if j >= b.end {
                        break;
                    }
                    let run = 1 + j
                        .checked_sub(1)
                        .and_then(|prev| previous.get(&prev))
                        .copied()
                        .unwrap_or(0);
                    current.insert(j, run);
                    if run > len {
                        (x, y, len) = (i + 1 - run, j + 1 - run, run);
                    }
                }
            }
            std::mem::swap(&mut previous, &mut current);
        }
        while x > a.start && y > b.start && self.old[x - 1] == self.new[y - 1] {
            x -= 1;
            y -= 1;
            len += 1;
        }
        while x + len < a.end && y + len < b.end && self.old[x + len] == self.new[y + len] {
            len += 1;
        }
        (x, y, len)
    }

    fn changes(&self) -> Vec<Change> {
        let mut pending = vec![(0..self.old.len(), 0..self.new.len())];
        let mut blocks = Vec::new();
        while let Some((a, b)) = pending.pop() {
            let (x, y, len) = self.longest(a.clone(), b.clone());
            if len == 0 {
                continue;
            }
            blocks.push((x, y, len));
            if a.start < x && b.start < y {
                pending.push((a.start..x, b.start..y));
            }
            if x + len < a.end && y + len < b.end {
                pending.push((x + len..a.end, y + len..b.end));
            }
        }
        blocks.sort_unstable();
        blocks.push((self.old.len(), self.new.len(), 0));
        let mut changes = Vec::new();
        let (mut a, mut b) = (0, 0);
        for (x, y, len) in blocks {
            if a != x || b != y {
                changes.push(Change {
                    old: a..x,
                    new: b..y,
                });
            }
            (a, b) = (x + len, y + len);
        }
        changes
    }
}

struct Change {
    old: Range<usize>,
    new: Range<usize>,
}

fn write_range(out: &mut String, start: usize, end: usize) {
    let count = end - start;
    let line = start + usize::from(count != 0);
    write!(out, "{line}").expect("write to String");
    if count != 1 {
        write!(out, ",{count}").expect("write to String");
    }
}

fn write_lines(out: &mut String, prefix: char, lines: &[&str]) {
    for line in lines {
        out.push(prefix);
        out.push_str(line);
        if !line.ends_with('\n') {
            out.push('\n');
        }
    }
}

fn write_hunk(out: &mut String, old: &[&str], new: &[&str], changes: &[Change]) {
    let first = &changes[0];
    let last = &changes[changes.len() - 1];
    let start = first.old.start.saturating_sub(CONTEXT);
    let end = (last.old.end + CONTEXT).min(old.len());
    out.push_str("@@ -");
    write_range(out, start, end);
    out.push_str(" +");
    write_range(
        out,
        first.new.start.saturating_sub(CONTEXT),
        (last.new.end + CONTEXT).min(new.len()),
    );
    out.push_str(" @@\n");
    let mut previous = start;
    for change in changes {
        write_lines(out, ' ', &old[previous..change.old.start]);
        write_lines(out, '-', &old[change.old.clone()]);
        write_lines(out, '+', &new[change.new.clone()]);
        previous = change.old.end;
    }
    write_lines(out, ' ', &old[previous..end]);
}

fn write_file(out: &mut String, name: &str, old: &str, new: &str) {
    let old = lines(old).collect::<Vec<_>>();
    let new = lines(new).collect::<Vec<_>>();
    let changes = Matcher::new(&old, &new).changes();
    if changes.is_empty() {
        return;
    }
    writeln!(out, "--- a/{name}\n+++ b/{name}").expect("write to String");
    for hunk in changes.chunk_by(|left, right| right.old.start - left.old.end <= CONTEXT * 2) {
        write_hunk(out, &old, &new, hunk);
    }
}

fn is_spec(name: &str) -> bool {
    matches!(name.split('/').next(), Some("spec" | "test" | "tests"))
        || name.contains(".spec.")
        || name.contains(".test.")
}

pub(super) struct Delta {
    pub(super) patch: String,
    pub(super) files_changed: Vec<String>,
    pub(super) specs: Vec<String>,
    pub(super) overlay_specs: Vec<String>,
    pub(super) diff_lines: usize,
}

pub(super) fn compare(before: &Files, after: &Files) -> Delta {
    let mut patch = String::new();
    let mut files_changed = Vec::new();
    let mut specs = Vec::new();
    let mut overlay_specs = Vec::new();
    for name in before.keys().chain(after.keys()).collect::<BTreeSet<_>>() {
        let old = before.get(name).map(String::as_str);
        let new = after.get(name).map(String::as_str);
        if old == new {
            continue;
        }
        files_changed.push(name.clone());
        if is_spec(name) {
            specs.push(name.clone());
            if new.is_some() {
                overlay_specs.push(name.clone());
            }
        }
        let (old, new) = (old.unwrap_or_default(), new.unwrap_or_default());
        if old != new {
            write_file(&mut patch, name, old, new);
        }
    }
    let diff_lines = lines(&patch)
        .filter(|line| {
            line.starts_with(['+', '-']) && !line.starts_with("+++") && !line.starts_with("---")
        })
        .count();
    Delta {
        patch,
        files_changed,
        specs,
        overlay_specs,
        diff_lines,
    }
}
