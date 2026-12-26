use super::*;

#[derive(Debug, Clone, PartialEq, Eq)]
enum PyTokKind {
    Ident(String),
    StringLit,
    FString(Vec<Vec<PyTok>>),
    NumberLit,
    Op(String),
    Newline,
    Indent,
    Dedent,
}

#[derive(Debug, Clone, PartialEq, Eq)]
struct PyTok {
    pub(crate) kind: PyTokKind,
    pub(crate) line: usize,
}

impl PyTok {
    pub(crate) fn is_ident(&self, expected: &str) -> bool {
        matches!(&self.kind, PyTokKind::Ident(s) if s == expected)
    }

    fn is_op(&self, expected: &str) -> bool {
        matches!(&self.kind, PyTokKind::Op(s) if s == expected)
    }

    fn as_ident(&self) -> Option<&str> {
        match &self.kind {
            PyTokKind::Ident(s) => Some(s.as_str()),
            _ => None,
        }
    }

    fn as_op(&self) -> Option<&str> {
        match &self.kind {
            PyTokKind::Op(s) => Some(s.as_str()),
            _ => None,
        }
    }
}

const PY_NON_CALL_KEYWORDS: &[&str] = &[
    "if", "elif", "else", "for", "while", "return", "yield", "raise", "assert", "del", "and",
    "or", "not", "in", "is", "lambda", "with", "except", "finally", "try", "class", "def",
    "async", "await", "import", "from", "as", "global", "nonlocal", "pass", "break", "continue",
];

fn is_py_string_prefix(s: &str) -> bool {
    if s.is_empty() || s.len() > 2 {
        return false;
    }
    let lower = s.to_ascii_lowercase();
    matches!(
        lower.as_str(),
        "r" | "u" | "b" | "f" | "rb" | "br" | "rf" | "fr"
    )
}

fn tokenize_python(text: &str) -> Option<Vec<PyTok>> {
    tokenize_python_depth(text, 0)
}

fn tokenize_python_depth(text: &str, fstr_depth: usize) -> Option<Vec<PyTok>> {
    let text = text.strip_prefix('\u{FEFF}').unwrap_or(text);
    let bytes = text.as_bytes();
    let n = bytes.len();
    let mut pos = 0usize;
    let mut line = 1usize;
    let mut tokens: Vec<PyTok> = Vec::new();
    let mut indent_stack: Vec<usize> = vec![0];
    let mut bracket_depth: usize = 0;
    let mut at_line_start = true;

    while pos < n {
        if at_line_start && bracket_depth == 0 {
            let mut col = 0usize;
            let mut scan = pos;
            while scan < n {
                match bytes[scan] {
                    b' ' => {
                        col += 1;
                        scan += 1;
                    }
                    b'\t' => {
                        col = ((col / 8) + 1) * 8;
                        scan += 1;
                    }
                    b'\x0c' => {
                        scan += 1;
                    }
                    _ => break,
                }
            }
            if scan >= n {
                break;
            }
            if bytes[scan] == b'#' {
                pos = scan;
                while pos < n && bytes[pos] != b'\n' {
                    pos += 1;
                }
                if pos < n && bytes[pos] == b'\n' {
                    pos += 1;
                    line += 1;
                }
                continue;
            }
            if bytes[scan] == b'\r' || bytes[scan] == b'\n' {
                if bytes[scan] == b'\r' && scan + 1 < n && bytes[scan + 1] == b'\n' {
                    pos = scan + 2;
                } else {
                    pos = scan + 1;
                }
                line += 1;
                continue;
            }
            pos = scan;
            at_line_start = false;
            let top = *indent_stack.last().unwrap_or(&0);
            if col > top {
                indent_stack.push(col);
                tokens.push(PyTok {
                    kind: PyTokKind::Indent,
                    line,
                });
            } else if col < top {
                while let Some(&cur) = indent_stack.last() {
                    if cur <= col {
                        break;
                    }
                    indent_stack.pop();
                    tokens.push(PyTok {
                        kind: PyTokKind::Dedent,
                        line,
                    });
                }
                if *indent_stack.last().unwrap_or(&0) != col {
                    return None;
                }
            }
            continue;
        }

        let b = bytes[pos];
        if b == b' ' || b == b'\t' || b == b'\x0c' {
            pos += 1;
            continue;
        }
        if b == b'#' {
            while pos < n && bytes[pos] != b'\n' {
                pos += 1;
            }
            continue;
        }
        if b == b'\\' {
            let mut next = pos + 1;
            if next < n && bytes[next] == b'\r' {
                next += 1;
            }
            if next < n && bytes[next] == b'\n' {
                pos = next + 1;
                line += 1;
                continue;
            }
            pos += 1;
            continue;
        }
        if b == b'\r' || b == b'\n' {
            let tok_line = line;
            if b == b'\r' && pos + 1 < n && bytes[pos + 1] == b'\n' {
                pos += 2;
            } else {
                pos += 1;
            }
            line += 1;
            if bracket_depth == 0 {
                if !matches!(tokens.last().map(|t| &t.kind), None | Some(PyTokKind::Newline)) {
                    tokens.push(PyTok {
                        kind: PyTokKind::Newline,
                        line: tok_line,
                    });
                }
                at_line_start = true;
            }
            continue;
        }

        // String literal (with optional prefix like r, f, b, rf, br)
        if b == b'"' || b == b'\'' {
            let tok_line = line;
            let Some((next_pos, added_lines)) = scan_py_string(bytes, pos) else {
                return None;
            };
            pos = next_pos;
            line += added_lines;
            tokens.push(PyTok {
                kind: PyTokKind::StringLit,
                line: tok_line,
            });
            continue;
        }

        if b.is_ascii_alphabetic() || b == b'_' || b >= 0x80 {
            let start = pos;
            let tok_line = line;
            let ch_slice = &text[start..];
            let mut end = start;
            for ch in ch_slice.chars() {
                if ch.is_alphanumeric() || ch == '_' {
                    end += ch.len_utf8();
                } else {
                    break;
                }
            }
            if end == start {
                let step = ch_slice.chars().next().map_or(1, char::len_utf8);
                pos += step;
                continue;
            }
            let word = &text[start..end];
            if end < n && (bytes[end] == b'"' || bytes[end] == b'\'') && is_py_string_prefix(word)
            {
                let Some((next_pos, added_lines)) = scan_py_string(bytes, end) else {
                    return None;
                };
                let is_fstr = word.bytes().any(|c| c == b'f' || c == b'F');
                let kind = if is_fstr {
                    let raw_lit = &text[end..next_pos];
                    let exprs = extract_py_fstring_exprs(raw_lit, fstr_depth);
                    if exprs.is_empty() {
                        PyTokKind::StringLit
                    } else {
                        PyTokKind::FString(exprs)
                    }
                } else {
                    PyTokKind::StringLit
                };
                pos = next_pos;
                line += added_lines;
                tokens.push(PyTok {
                    kind,
                    line: tok_line,
                });
                continue;
            }
            pos = end;
            tokens.push(PyTok {
                kind: PyTokKind::Ident(word.to_string()),
                line: tok_line,
            });
            continue;
        }

        if b.is_ascii_digit()
            || (b == b'.' && pos + 1 < n && bytes[pos + 1].is_ascii_digit())
        {
            let tok_line = line;
            pos += 1;
            while pos < n {
                let c = bytes[pos];
                let is_num_char = c.is_ascii_alphanumeric()
                    || c == b'_'
                    || c == b'.'
                    || ((c == b'+' || c == b'-')
                        && pos > 0
                        && matches!(bytes[pos - 1], b'e' | b'E'));
                if is_num_char {
                    pos += 1;
                } else {
                    break;
                }
            }
            tokens.push(PyTok {
                kind: PyTokKind::NumberLit,
                line: tok_line,
            });
            continue;
        }

        // Operators and punctuation
        let tok_line = line;
        if matches!(b, b'(' | b'[' | b'{') {
            bracket_depth += 1;
            pos += 1;
            tokens.push(PyTok {
                kind: PyTokKind::Op((b as char).to_string()),
                line: tok_line,
            });
            continue;
        }
        if matches!(b, b')' | b']' | b'}') {
            bracket_depth = bracket_depth.saturating_sub(1);
            pos += 1;
            tokens.push(PyTok {
                kind: PyTokKind::Op((b as char).to_string()),
                line: tok_line,
            });
            continue;
        }

        let op = if pos + 2 < n {
            match &bytes[pos..pos + 3] {
                b"**=" | b"//=" | b"<<=" | b">>=" | b"..." => {
                    pos += 3;
                    Some(String::from_utf8_lossy(&bytes[pos - 3..pos]).into_owned())
                }
                _ => None,
            }
        } else {
            None
        };
        let op = match op {
            Some(s) => s,
            None => {
                if pos + 1 < n {
                    match &bytes[pos..pos + 2] {
                        b"==" | b"!=" | b"<=" | b">=" | b"**" | b"//" | b"<<" | b">>" | b"->"
                        | b":=" | b"+=" | b"-=" | b"*=" | b"/=" | b"%=" | b"&=" | b"|=" | b"^="
                        | b"@=" => {
                            pos += 2;
                            String::from_utf8_lossy(&bytes[pos - 2..pos]).into_owned()
                        }
                        _ => {
                            pos += 1;
                            (b as char).to_string()
                        }
                    }
                } else {
                    pos += 1;
                    (b as char).to_string()
                }
            }
        };
        tokens.push(PyTok {
            kind: PyTokKind::Op(op),
            line: tok_line,
        });
    }

    if bracket_depth != 0 {
        return None;
    }

    if !matches!(tokens.last().map(|t| &t.kind), None | Some(PyTokKind::Newline)) {
        tokens.push(PyTok {
            kind: PyTokKind::Newline,
            line,
        });
    }
    while indent_stack.len() > 1 {
        indent_stack.pop();
        tokens.push(PyTok {
            kind: PyTokKind::Dedent,
            line,
        });
    }
    Some(tokens)
}

fn scan_py_string(bytes: &[u8], start: usize) -> Option<(usize, usize)> {
    let n = bytes.len();
    let quote = bytes[start];
    let triple = start + 2 < n && bytes[start + 1] == quote && bytes[start + 2] == quote;
    let mut pos = start + if triple { 3 } else { 1 };
    let mut added_lines = 0usize;
    while pos < n {
        let c = bytes[pos];
        if c == b'\\' {
            if pos + 1 < n {
                if bytes[pos + 1] == b'\n' {
                    added_lines += 1;
                } else if bytes[pos + 1] == b'\r' && pos + 2 < n && bytes[pos + 2] == b'\n' {
                    added_lines += 1;
                    pos += 3;
                    continue;
                }
                pos += 2;
                continue;
            }
            return None;
        }
        if c == b'\n' {
            if !triple {
                return None;
            }
            added_lines += 1;
            pos += 1;
            continue;
        }
        if c == quote {
            if triple {
                if pos + 2 < n && bytes[pos + 1] == quote && bytes[pos + 2] == quote {
                    return Some((pos + 3, added_lines));
                }
                pos += 1;
                continue;
            }
            return Some((pos + 1, added_lines));
        }
        pos += 1;
    }
    None
}

fn extract_py_fstring_exprs(raw_lit: &str, depth: usize) -> Vec<Vec<PyTok>> {
    if depth >= 8 || raw_lit.len() < 2 {
        return Vec::new();
    }
    let bytes = raw_lit.as_bytes();
    let quote = bytes[0];
    let triple = bytes.len() >= 6 && bytes[1] == quote && bytes[2] == quote;
    let delim = if triple { 3 } else { 1 };
    if raw_lit.len() < delim * 2 {
        return Vec::new();
    }
    let inner = &raw_lit[delim..raw_lit.len() - delim];
    let ib = inner.as_bytes();
    let n = ib.len();
    let mut exprs: Vec<Vec<PyTok>> = Vec::new();
    let mut i = 0usize;
    while i < n {
        if ib[i] == b'{' {
            if i + 1 < n && ib[i + 1] == b'{' {
                i += 2;
                continue;
            }
            let expr_start = i + 1;
            let mut cur = expr_start;
            let mut expr_end: Option<usize> = None;
            let mut brace_depth = 0usize;
            while cur < n {
                let c = ib[cur];
                if c == b'"' || c == b'\'' {
                    if let Some((next_p, _)) = scan_py_string(ib, cur) {
                        cur = next_p;
                        continue;
                    }
                    cur += 1;
                    continue;
                }
                if c == b'(' || c == b'[' || c == b'{' {
                    brace_depth += 1;
                    cur += 1;
                    continue;
                }
                if c == b')' || c == b']' {
                    brace_depth = brace_depth.saturating_sub(1);
                    cur += 1;
                    continue;
                }
                if c == b'}' {
                    if brace_depth == 0 {
                        if expr_end.is_none() {
                            expr_end = Some(cur);
                        }
                        cur += 1;
                        break;
                    }
                    brace_depth = brace_depth.saturating_sub(1);
                    cur += 1;
                    continue;
                }
                if brace_depth == 0
                    && expr_end.is_none()
                    && (c == b':' || (c == b'!' && cur + 1 < n && ib[cur + 1] != b'='))
                {
                    expr_end = Some(cur);
                }
                cur += 1;
            }
            if let Some(end_idx) = expr_end {
                let mut src = inner[expr_start..end_idx].trim();
                if let Some(stripped) = src.strip_suffix('=') {
                    if !src.ends_with("==")
                        && !src.ends_with("!=")
                        && !src.ends_with("<=")
                        && !src.ends_with(">=")
                        && !src.ends_with(":=")
                    {
                        src = stripped.trim();
                    }
                }
                if !src.is_empty() {
                    if let Some(toks) = tokenize_python_depth(src, depth + 1) {
                        let cleaned: Vec<PyTok> = toks
                            .into_iter()
                            .filter(|t| {
                                !matches!(
                                    t.kind,
                                    PyTokKind::Newline | PyTokKind::Indent | PyTokKind::Dedent
                                )
                            })
                            .collect();
                        if !cleaned.is_empty() {
                            exprs.push(cleaned);
                        }
                    }
                }
            }
            i = cur;
            continue;
        }
        if ib[i] == b'}' && i + 1 < n && ib[i + 1] == b'}' {
            i += 2;
            continue;
        }
        i += 1;
    }
    exprs
}

#[derive(Debug, Clone)]
struct PyParams {
    pos_args: Vec<String>,
    kwonly_args: Vec<String>,
    has_vararg: bool,
    has_kwarg: bool,
}

impl PyParams {
    fn param_count(&self, is_method: bool) -> usize {
        let mut pos_len = self.pos_args.len();
        if is_method && self.pos_args.first().map(String::as_str).is_some_and(|s| s == "self" || s == "cls") {
            pos_len = pos_len.saturating_sub(1);
        }
        pos_len + self.kwonly_args.len() + usize::from(self.has_vararg) + usize::from(self.has_kwarg)
    }

    fn wrapper_params(&self) -> Vec<String> {
        self.pos_args
            .iter()
            .chain(self.kwonly_args.iter())
            .filter(|a| a.as_str() != "self" && a.as_str() != "cls")
            .cloned()
            .collect()
    }
}

#[derive(Debug, Clone)]
struct PyMatchCase {
    is_wildcard: bool,
    pub(crate) guard: Vec<PyTok>,
    pub(crate) body: Vec<PyStmt>,
}

#[derive(Debug, Clone)]
enum PyStmt {
    Class {
        name: String,
        body: Vec<PyStmt>,
    },
    Func {
        name: String,
        decorators: Vec<String>,
        params: PyParams,
        line: usize,
        end_line: usize,
        body: Vec<PyStmt>,
    },
    If {
        test: Vec<PyTok>,
        body: Vec<PyStmt>,
        orelse: Vec<PyStmt>,
    },
    Loop {
        cond_or_iter: Vec<PyTok>,
        body: Vec<PyStmt>,
        orelse: Vec<PyStmt>,
    },
    Try {
        body: Vec<PyStmt>,
        handlers: Vec<Vec<PyStmt>>,
        orelse: Vec<PyStmt>,
        finalbody: Vec<PyStmt>,
    },
    Match {
        subject: Vec<PyTok>,
        cases: Vec<PyMatchCase>,
    },
    With {
        items_expr: Vec<PyTok>,
        body: Vec<PyStmt>,
    },
    Return {
        expr: Vec<PyTok>,
    },
    Raise {
        expr: Vec<PyTok>,
    },
    Pass,
    Docstring,
    Simple {
        expr: Vec<PyTok>,
    },
}

struct PyParser<'a> {
    toks: &'a [PyTok],
    pub(crate) pos: usize,
}

impl<'a> PyParser<'a> {
    pub(crate) fn new(toks: &'a [PyTok]) -> Self {
        Self { toks, pos: 0 }
    }

    fn peek(&self) -> Option<&'a PyTok> {
        self.toks.get(self.pos)
    }

    fn peek_n(&self, offset: usize) -> Option<&'a PyTok> {
        self.toks.get(self.pos + offset)
    }

    fn skip_newlines(&mut self) {
        while let Some(tok) = self.peek() {
            if matches!(tok.kind, PyTokKind::Newline) {
                self.pos += 1;
            } else {
                break;
            }
        }
    }

    fn find_line_end(&self, start: usize) -> usize {
        let mut i = start;
        while i < self.toks.len() {
            if matches!(
                self.toks[i].kind,
                PyTokKind::Newline | PyTokKind::Indent | PyTokKind::Dedent
            ) {
                break;
            }
            i += 1;
        }
        i
    }

    fn find_top_colon(&self, start: usize, end: usize) -> Option<usize> {
        let mut depth = 0usize;
        let mut i = start;
        while i < end {
            match self.toks[i].as_op() {
                Some("(" | "[" | "{") => depth += 1,
                Some(")" | "]" | "}") => depth = depth.saturating_sub(1),
                Some(":") if depth == 0 => return Some(i),
                _ => {}
            }
            i += 1;
        }
        None
    }

    fn parse_block(&mut self) -> (Vec<PyStmt>, usize) {
        let mut stmts = Vec::new();
        let mut last_line = 0usize;
        let mut pending_decorators: Vec<String> = Vec::new();
        loop {
            self.skip_newlines();
            let Some(tok) = self.peek() else {
                break;
            };
            if matches!(tok.kind, PyTokKind::Dedent) {
                self.pos += 1;
                break;
            }
            if matches!(tok.kind, PyTokKind::Indent) {
                self.pos += 1;
                continue;
            }
            if tok.is_op("@") {
                let line_end = self.find_line_end(self.pos);
                if let Some(dname) = extract_py_decorator_name(&self.toks[self.pos + 1..line_end]) {
                    pending_decorators.push(dname);
                }
                if line_end > self.pos {
                    last_line = last_line.max(self.toks[line_end - 1].line);
                }
                self.pos = line_end;
                continue;
            }
            let decs = std::mem::take(&mut pending_decorators);
            let (mut parsed, stmt_end_line) = self.parse_stmt(decs);
            last_line = last_line.max(stmt_end_line);
            stmts.append(&mut parsed);
        }
        (stmts, last_line)
    }

    fn parse_suite(&mut self, after_colon: usize, line_end: usize) -> (Vec<PyStmt>, usize) {
        if after_colon < line_end {
            let inline = &self.toks[after_colon..line_end];
            let end_line = inline.last().map(|t| t.line).unwrap_or(0);
            self.pos = line_end;
            return (parse_py_simple_line(inline), end_line);
        }
        self.pos = line_end;
        self.skip_newlines();
        if matches!(self.peek().map(|t| &t.kind), Some(PyTokKind::Indent)) {
            self.pos += 1;
            return self.parse_block();
        }
        (Vec::new(), 0)
    }

    fn parse_stmt(&mut self, decorators: Vec<String>) -> (Vec<PyStmt>, usize) {
        let Some(tok) = self.peek() else {
            return (Vec::new(), 0);
        };
        let is_async = tok.is_ident("async");
        let kw_tok = if is_async {
            self.peek_n(1)
        } else {
            Some(tok)
        };
        if let Some(kw) = kw_tok {
            if kw.is_ident("def") {
                return self.parse_func(is_async, decorators);
            }
            if !is_async && kw.is_ident("class") {
                return self.parse_class();
            }
            if !is_async && kw.is_ident("if") {
                return self.parse_if();
            }
            if kw.is_ident("for") || (!is_async && kw.is_ident("while")) {
                return self.parse_loop(is_async);
            }
            if !is_async && kw.is_ident("try") {
                return self.parse_try();
            }
            if kw.is_ident("with") {
                return self.parse_with(is_async);
            }
            if !is_async && kw.is_ident("match") && self.looks_like_match_stmt() {
                return self.parse_match();
            }
        }
        let line_end = self.find_line_end(self.pos);
        let slice = &self.toks[self.pos..line_end];
        let end_line = slice.last().map(|t| t.line).unwrap_or(tok.line);
        self.pos = line_end;
        (parse_py_simple_line(slice), end_line)
    }

    fn looks_like_match_stmt(&self) -> bool {
        let line_end = self.find_line_end(self.pos);
        let Some(colon) = self.find_top_colon(self.pos + 1, line_end) else {
            return false;
        };
        if colon <= self.pos + 1 {
            return false;
        }
        // Check that after newline there is an Indent followed by `case`.
        let mut scan = line_end;
        while scan < self.toks.len() && matches!(self.toks[scan].kind, PyTokKind::Newline) {
            scan += 1;
        }
        if scan >= self.toks.len() || !matches!(self.toks[scan].kind, PyTokKind::Indent) {
            return false;
        }
        scan += 1;
        while scan < self.toks.len() && matches!(self.toks[scan].kind, PyTokKind::Newline) {
            scan += 1;
        }
        scan < self.toks.len() && self.toks[scan].is_ident("case")
    }

    fn parse_func(&mut self, is_async: bool, decorators: Vec<String>) -> (Vec<PyStmt>, usize) {
        let start_line = self.toks[self.pos].line;
        let kw_pos = if is_async { self.pos + 1 } else { self.pos };
        let line_end = self.find_line_end(self.pos);
        let Some(name) = self
            .toks
            .get(kw_pos + 1)
            .and_then(PyTok::as_ident)
            .map(str::to_string)
        else {
            self.pos = line_end;
            return (Vec::new(), start_line);
        };
        let open_p = kw_pos + 2;
        let mut params = PyParams {
            pos_args: Vec::new(),
            kwonly_args: Vec::new(),
            has_vararg: false,
            has_kwarg: false,
        };
        let mut search_colon_from = open_p;
        if open_p < line_end && self.toks[open_p].is_op("(") {
            let mut depth = 0usize;
            let mut close_p = open_p;
            for idx in open_p..line_end {
                match self.toks[idx].as_op() {
                    Some("(") => depth += 1,
                    Some(")") => {
                        depth = depth.saturating_sub(1);
                        if depth == 0 {
                            close_p = idx;
                            break;
                        }
                    }
                    _ => {}
                }
            }
            if close_p > open_p {
                params = parse_py_params(&self.toks[open_p + 1..close_p]);
                search_colon_from = close_p + 1;
            }
        }
        let Some(colon) = self.find_top_colon(search_colon_from, line_end) else {
            self.pos = line_end;
            return (Vec::new(), start_line);
        };
        let header_end_line = self.toks[colon].line;
        let (body, body_end) = self.parse_suite(colon + 1, line_end);
        let end_line = body_end.max(header_end_line).max(start_line);
        (
            vec![PyStmt::Func {
                name,
                decorators,
                params,
                line: start_line,
                end_line,
                body,
            }],
            end_line,
        )
    }

    fn parse_class(&mut self) -> (Vec<PyStmt>, usize) {
        let start_line = self.toks[self.pos].line;
        let line_end = self.find_line_end(self.pos);
        let Some(name) = self
            .toks
            .get(self.pos + 1)
            .and_then(PyTok::as_ident)
            .map(str::to_string)
        else {
            self.pos = line_end;
            return (Vec::new(), start_line);
        };
        let Some(colon) = self.find_top_colon(self.pos + 2, line_end) else {
            self.pos = line_end;
            return (Vec::new(), start_line);
        };
        let header_end = self.toks[colon].line;
        let (body, body_end) = self.parse_suite(colon + 1, line_end);
        let end_line = body_end.max(header_end).max(start_line);
        (vec![PyStmt::Class { name, body }], end_line)
    }

    fn parse_if(&mut self) -> (Vec<PyStmt>, usize) {
        let start_line = self.toks[self.pos].line;
        let line_end = self.find_line_end(self.pos);
        let Some(colon) = self.find_top_colon(self.pos + 1, line_end) else {
            self.pos = line_end;
            return (Vec::new(), start_line);
        };
        let test = self.toks[self.pos + 1..colon].to_vec();
        let (body, mut end_line) = self.parse_suite(colon + 1, line_end);
        end_line = end_line.max(start_line);
        let mut orelse = Vec::new();
        self.skip_newlines();
        if let Some(next) = self.peek() {
            if next.is_ident("elif") {
                let (elif_stmts, elif_end) = self.parse_if();
                end_line = end_line.max(elif_end);
                orelse = elif_stmts;
            } else if next.is_ident("else") {
                let e_line_end = self.find_line_end(self.pos);
                if let Some(e_colon) = self.find_top_colon(self.pos + 1, e_line_end) {
                    let (else_body, else_end) = self.parse_suite(e_colon + 1, e_line_end);
                    end_line = end_line.max(else_end);
                    orelse = else_body;
                } else {
                    self.pos = e_line_end;
                }
            }
        }
        (vec![PyStmt::If { test, body, orelse }], end_line)
    }

    fn parse_loop(&mut self, is_async: bool) -> (Vec<PyStmt>, usize) {
        let start_line = self.toks[self.pos].line;
        let kw_pos = if is_async { self.pos + 1 } else { self.pos };
        let is_for = self.toks[kw_pos].is_ident("for");
        let line_end = self.find_line_end(self.pos);
        let Some(colon) = self.find_top_colon(kw_pos + 1, line_end) else {
            self.pos = line_end;
            return (Vec::new(), start_line);
        };
        let header = &self.toks[kw_pos + 1..colon];
        let cond_or_iter = if is_for {
            let mut depth = 0usize;
            let mut in_idx = None;
            for (i, t) in header.iter().enumerate() {
                match t.as_op() {
                    Some("(" | "[" | "{") => depth += 1,
                    Some(")" | "]" | "}") => depth = depth.saturating_sub(1),
                    _ if depth == 0 && t.is_ident("in") => {
                        in_idx = Some(i);
                        break;
                    }
                    _ => {}
                }
            }
            match in_idx {
                Some(idx) => header[idx + 1..].to_vec(),
                None => header.to_vec(),
            }
        } else {
            header.to_vec()
        };
        let (body, mut end_line) = self.parse_suite(colon + 1, line_end);
        end_line = end_line.max(start_line);
        let mut orelse = Vec::new();
        self.skip_newlines();
        if self.peek().is_some_and(|t| t.is_ident("else")) {
            let e_line_end = self.find_line_end(self.pos);
            if let Some(e_colon) = self.find_top_colon(self.pos + 1, e_line_end) {
                let (else_body, else_end) = self.parse_suite(e_colon + 1, e_line_end);
                end_line = end_line.max(else_end);
                orelse = else_body;
            } else {
                self.pos = e_line_end;
            }
        }
        (
            vec![PyStmt::Loop {
                cond_or_iter,
                body,
                orelse,
            }],
            end_line,
        )
    }

    fn parse_try(&mut self) -> (Vec<PyStmt>, usize) {
        let start_line = self.toks[self.pos].line;
        let line_end = self.find_line_end(self.pos);
        let Some(colon) = self.find_top_colon(self.pos + 1, line_end) else {
            self.pos = line_end;
            return (Vec::new(), start_line);
        };
        let (body, mut end_line) = self.parse_suite(colon + 1, line_end);
        end_line = end_line.max(start_line);
        let mut handlers = Vec::new();
        let mut orelse = Vec::new();
        let mut finalbody = Vec::new();
        loop {
            self.skip_newlines();
            let Some(next) = self.peek() else {
                break;
            };
            if next.is_ident("except") {
                let h_end = self.find_line_end(self.pos);
                if let Some(h_colon) = self.find_top_colon(self.pos + 1, h_end) {
                    let (h_body, he) = self.parse_suite(h_colon + 1, h_end);
                    end_line = end_line.max(he);
                    handlers.push(h_body);
                } else {
                    self.pos = h_end;
                }
            } else if next.is_ident("else") {
                let e_end = self.find_line_end(self.pos);
                if let Some(e_colon) = self.find_top_colon(self.pos + 1, e_end) {
                    let (e_body, ee) = self.parse_suite(e_colon + 1, e_end);
                    end_line = end_line.max(ee);
                    orelse = e_body;
                } else {
                    self.pos = e_end;
                }
            } else if next.is_ident("finally") {
                let f_end = self.find_line_end(self.pos);
                if let Some(f_colon) = self.find_top_colon(self.pos + 1, f_end) {
                    let (f_body, fe) = self.parse_suite(f_colon + 1, f_end);
                    end_line = end_line.max(fe);
                    finalbody = f_body;
                } else {
                    self.pos = f_end;
                }
            } else {
                break;
            }
        }
        (
            vec![PyStmt::Try {
                body,
                handlers,
                orelse,
                finalbody,
            }],
            end_line,
        )
    }

    fn parse_with(&mut self, is_async: bool) -> (Vec<PyStmt>, usize) {
        let start_line = self.toks[self.pos].line;
        let kw_pos = if is_async { self.pos + 1 } else { self.pos };
        let line_end = self.find_line_end(self.pos);
        let Some(colon) = self.find_top_colon(kw_pos + 1, line_end) else {
            self.pos = line_end;
            return (Vec::new(), start_line);
        };
        let items_expr = self.toks[kw_pos + 1..colon].to_vec();
        let (body, body_end) = self.parse_suite(colon + 1, line_end);
        let end_line = body_end.max(start_line);
        (vec![PyStmt::With { items_expr, body }], end_line)
    }

    fn parse_match(&mut self) -> (Vec<PyStmt>, usize) {
        let start_line = self.toks[self.pos].line;
        let line_end = self.find_line_end(self.pos);
        let Some(colon) = self.find_top_colon(self.pos + 1, line_end) else {
            self.pos = line_end.max(self.pos + 1);
            return (Vec::new(), start_line);
        };
        let subject = self.toks[self.pos + 1..colon].to_vec();
        self.pos = line_end;
        self.skip_newlines();
        let mut cases = Vec::new();
        let mut end_line = start_line;
        if matches!(self.peek().map(|t| &t.kind), Some(PyTokKind::Indent)) {
            self.pos += 1;
            loop {
                self.skip_newlines();
                let Some(tok) = self.peek() else {
                    break;
                };
                if matches!(tok.kind, PyTokKind::Dedent) {
                    self.pos += 1;
                    break;
                }
                if matches!(tok.kind, PyTokKind::Indent) {
                    self.pos += 1;
                    continue;
                }
                if tok.is_ident("case") {
                    let c_end = self.find_line_end(self.pos);
                    if let Some(c_colon) = self.find_top_colon(self.pos + 1, c_end) {
                        let header = &self.toks[self.pos + 1..c_colon];
                        let (pat_slice, guard_slice) = split_py_case_guard(header);
                        let is_wildcard = guard_slice.is_empty()
                            && pat_slice.len() == 1
                            && pat_slice[0].as_ident().is_some_and(|name| {
                                name != "True" && name != "False" && name != "None"
                            });
                        let (c_body, ce) = self.parse_suite(c_colon + 1, c_end);
                        end_line = end_line.max(ce);
                        cases.push(PyMatchCase {
                            is_wildcard,
                            guard: guard_slice.to_vec(),
                            body: c_body,
                        });
                        continue;
                    }
                }
                let skip_end = self.find_line_end(self.pos);
                self.pos = skip_end.max(self.pos + 1);
            }
        }
        (vec![PyStmt::Match { subject, cases }], end_line)
    }
}

fn split_py_case_guard(header: &[PyTok]) -> (&[PyTok], &[PyTok]) {
    let mut depth = 0usize;
    for (i, tok) in header.iter().enumerate() {
        match tok.as_op() {
            Some("(" | "[" | "{") => depth += 1,
            Some(")" | "]" | "}") => depth = depth.saturating_sub(1),
            _ if depth == 0 && tok.is_ident("if") => {
                return (&header[..i], &header[i + 1..]);
            }
            _ => {}
        }
    }
    (header, &[])
}

fn extract_py_decorator_name(slice: &[PyTok]) -> Option<String> {
    let mut last_ident: Option<String> = None;
    for tok in slice {
        if tok.is_op("(") {
            break;
        }
        if let Some(name) = tok.as_ident() {
            last_ident = Some(name.to_string());
        } else if !tok.is_op(".") {
            break;
        }
    }
    last_ident
}

fn parse_py_params(inner: &[PyTok]) -> PyParams {
    let mut pos_args = Vec::new();
    let mut kwonly_args = Vec::new();
    let mut has_vararg = false;
    let mut has_kwarg = false;
    let mut after_star = false;

    let mut chunks: Vec<&[PyTok]> = Vec::new();
    let mut start = 0usize;
    let mut depth = 0usize;
    for (i, tok) in inner.iter().enumerate() {
        match tok.as_op() {
            Some("(" | "[" | "{") => depth += 1,
            Some(")" | "]" | "}") => depth = depth.saturating_sub(1),
            Some(",") if depth == 0 => {
                chunks.push(&inner[start..i]);
                start = i + 1;
            }
            _ => {}
        }
    }
    if start < inner.len() {
        chunks.push(&inner[start..]);
    }

    for chunk in chunks {
        if chunk.is_empty() {
            continue;
        }
        if chunk.len() == 1 && chunk[0].is_op("/") {
            continue;
        }
        if chunk.len() == 1 && chunk[0].is_op("*") {
            after_star = true;
            continue;
        }
        if chunk[0].is_op("**") {
            has_kwarg = true;
            continue;
        }
        if chunk[0].is_op("*") {
            has_vararg = true;
            after_star = true;
            continue;
        }
        if let Some(name) = chunk[0].as_ident() {
            if after_star {
                kwonly_args.push(name.to_string());
            } else {
                pos_args.push(name.to_string());
            }
        }
    }

    PyParams {
        pos_args,
        kwonly_args,
        has_vararg,
        has_kwarg,
    }
}

fn parse_py_simple_line(slice: &[PyTok]) -> Vec<PyStmt> {
    let mut out = Vec::new();
    let mut start = 0usize;
    let mut depth = 0usize;
    for (i, tok) in slice.iter().enumerate() {
        match tok.as_op() {
            Some("(" | "[" | "{") => depth += 1,
            Some(")" | "]" | "}") => depth = depth.saturating_sub(1),
            Some(";") if depth == 0 => {
                if let Some(stmt) = parse_py_one_simple(&slice[start..i]) {
                    out.push(stmt);
                }
                start = i + 1;
            }
            _ => {}
        }
    }
    if start < slice.len() {
        if let Some(stmt) = parse_py_one_simple(&slice[start..]) {
            out.push(stmt);
        }
    }
    out
}

fn parse_py_one_simple(slice: &[PyTok]) -> Option<PyStmt> {
    if slice.is_empty() {
        return None;
    }
    if slice.len() == 1 && slice[0].is_ident("pass") {
        return Some(PyStmt::Pass);
    }
    if slice.len() == 1 && matches!(slice[0].kind, PyTokKind::StringLit) {
        return Some(PyStmt::Docstring);
    }
    if slice[0].is_ident("return") {
        return Some(PyStmt::Return {
            expr: slice[1..].to_vec(),
        });
    }
    if slice[0].is_ident("raise") {
        return Some(PyStmt::Raise {
            expr: slice[1..].to_vec(),
        });
    }
    Some(PyStmt::Simple {
        expr: slice.to_vec(),
    })
}

fn find_matching_py_close(toks: &[PyTok], open_idx: usize) -> Option<usize> {
    let open = toks.get(open_idx)?.as_op()?;
    let close = match open {
        "(" => ")",
        "[" => "]",
        "{" => "}",
        _ => return None,
    };
    let mut depth = 0usize;
    for (i, tok) in toks.iter().enumerate().skip(open_idx) {
        if tok.is_op(open) {
            depth += 1;
        } else if tok.is_op(close) {
            depth = depth.saturating_sub(1);
            if depth == 0 {
                return Some(i);
            }
        }
    }
    None
}

fn unwrap_outer_parens(mut slice: &[PyTok]) -> &[PyTok] {
    while slice.len() >= 2 && slice[0].is_op("(") {
        if find_matching_py_close(slice, 0) == Some(slice.len() - 1) {
            let inner = &slice[1..slice.len() - 1];
            // Do not unwrap tuple or generator expression
            let mut depth = 0usize;
            let mut is_tuple_or_gen = false;
            for tok in inner {
                match tok.as_op() {
                    Some("(" | "[" | "{") => depth += 1,
                    Some(")" | "]" | "}") => depth = depth.saturating_sub(1),
                    Some(",") if depth == 0 => {
                        is_tuple_or_gen = true;
                        break;
                    }
                    _ if depth == 0 && tok.is_ident("for") => {
                        is_tuple_or_gen = true;
                        break;
                    }
                    _ => {}
                }
            }
            if is_tuple_or_gen {
                break;
            }
            slice = inner;
        } else {
            break;
        }
    }
    slice
}

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
enum PyBoolOp {
    And,
    Or,
}

fn split_top_level_keyword<'a>(toks: &'a [PyTok], kw: &str) -> Vec<&'a [PyTok]> {
    let mut parts = Vec::new();
    let mut start = 0usize;
    let mut depth = 0usize;
    let mut i = 0usize;
    while i < toks.len() {
        let tok = &toks[i];
        match tok.as_op() {
            Some("(" | "[" | "{") => depth += 1,
            Some(")" | "]" | "}") => depth = depth.saturating_sub(1),
            _ if depth == 0 && tok.is_ident("lambda") => {
                // Lambda runs until end of this slice (at depth 0)
                break;
            }
            _ if depth == 0 && tok.is_ident(kw) => {
                parts.push(&toks[start..i]);
                start = i + 1;
            }
            _ => {}
        }
        i += 1;
    }
    parts.push(&toks[start..]);
    parts
}

fn find_top_ternary(toks: &[PyTok]) -> Option<(usize, usize)> {
    let mut depth = 0usize;
    let mut if_pos: Option<usize> = None;
    let mut nested_if = 0usize;
    for (i, tok) in toks.iter().enumerate() {
        match tok.as_op() {
            Some("(" | "[" | "{") => depth += 1,
            Some(")" | "]" | "}") => depth = depth.saturating_sub(1),
            _ if depth == 0 && tok.is_ident("lambda") => break,
            _ if depth == 0 && tok.is_ident("for") => return None,
            _ if depth == 0 && tok.is_ident("if") => {
                if if_pos.is_none() {
                    if_pos = Some(i);
                } else {
                    nested_if += 1;
                }
            }
            _ if depth == 0 && tok.is_ident("else") => {
                if let Some(ip) = if_pos {
                    if nested_if == 0 {
                        return Some((ip, i));
                    }
                    nested_if = nested_if.saturating_sub(1);
                }
            }
            _ => {}
        }
    }
    None
}

fn py_bool_stats(expr: &[PyTok], parent_op: Option<PyBoolOp>) -> (usize, usize) {
    let slice = unwrap_outer_parens(expr);
    if slice.is_empty() || slice[0].is_ident("lambda") {
        return (0, 0);
    }

    // Split on top-level `if ... else ...` first so ternary branches don't merge boolean runs
    if let Some((if_idx, else_idx)) = find_top_ternary(slice) {
        let (r1, d1) = py_bool_stats(&slice[..if_idx], None);
        let (r2, d2) = py_bool_stats(&slice[if_idx + 1..else_idx], None);
        let (r3, d3) = py_bool_stats(&slice[else_idx + 1..], None);
        return (r1 + r2 + r3, d1 + d2 + d3);
    }

    // Check top-level `or` (lower precedence than `and`)
    let or_parts = split_top_level_keyword(slice, "or");
    if or_parts.len() > 1 {
        let mut runs = usize::from(parent_op != Some(PyBoolOp::Or));
        let mut decisions = or_parts.len() - 1;
        for part in or_parts {
            let (r, d) = py_bool_stats(part, Some(PyBoolOp::Or));
            runs += r;
            decisions += d;
        }
        return (runs, decisions);
    }

    // Check top-level `and`
    let and_parts = split_top_level_keyword(slice, "and");
    if and_parts.len() > 1 {
        let mut runs = usize::from(parent_op != Some(PyBoolOp::And));
        let mut decisions = and_parts.len() - 1;
        for part in and_parts {
            let (r, d) = py_bool_stats(part, Some(PyBoolOp::And));
            runs += r;
            decisions += d;
        }
        return (runs, decisions);
    }

    // Recurse into bracketed groups and comma-separated sub-expressions (skipping lambda bodies)
    let mut runs = 0usize;
    let mut decisions = 0usize;
    let mut i = 0usize;
    while i < slice.len() {
        if slice[i].is_ident("lambda") {
            break;
        }
        if let PyTokKind::FString(exprs) = &slice[i].kind {
            for sub in exprs {
                let (r, d) = py_bool_stats(sub, None);
                runs += r;
                decisions += d;
            }
            i += 1;
            continue;
        }
        if matches!(slice[i].as_op(), Some("(" | "[" | "{")) {
            if let Some(close) = find_matching_py_close(slice, i) {
                let inner = &slice[i + 1..close];
                for part in split_py_top_commas(inner) {
                    let (r, d) = py_bool_stats(part, None);
                    runs += r;
                    decisions += d;
                }
                i = close + 1;
                continue;
            }
        }
        i += 1;
    }
    (runs, decisions)
}

fn split_py_top_commas(slice: &[PyTok]) -> Vec<&[PyTok]> {
    let mut parts = Vec::new();
    let mut start = 0usize;
    let mut depth = 0usize;
    for (i, tok) in slice.iter().enumerate() {
        match tok.as_op() {
            Some("(" | "[" | "{") => depth += 1,
            Some(")" | "]" | "}") => depth = depth.saturating_sub(1),
            Some(",") if depth == 0 => {
                parts.push(&slice[start..i]);
                start = i + 1;
            }
            _ => {}
        }
    }
    if start < slice.len() {
        parts.push(&slice[start..]);
    }
    parts
}

fn find_first_top_for(slice: &[PyTok]) -> Option<usize> {
    let mut depth = 0usize;
    for (i, tok) in slice.iter().enumerate() {
        match tok.as_op() {
            Some("(" | "[" | "{") => depth += 1,
            Some(")" | "]" | "}") => depth = depth.saturating_sub(1),
            _ if depth == 0 && tok.is_ident("lambda") => return None,
            _ if depth == 0 && tok.is_ident("for") => return Some(i),
            _ if depth == 0 && tok.is_ident("async") => {
                if slice.get(i + 1).is_some_and(|t| t.is_ident("for")) {
                    return Some(i);
                }
            }
            _ => {}
        }
    }
    None
}

struct PyComprehension<'a> {
    elem: &'a [PyTok],
    pub(crate) generators: Vec<(&'a [PyTok], Vec<&'a [PyTok]>)>,
}

fn parse_py_comprehension<'a>(inner: &'a [PyTok]) -> Option<PyComprehension<'a>> {
    let first_for = find_first_top_for(inner)?;
    let elem = &inner[..first_for];
    let mut generators: Vec<(&'a [PyTok], Vec<&'a [PyTok]>)> = Vec::new();
    let mut pos = first_for;
    let n = inner.len();
    while pos < n {
        if inner[pos].is_ident("async") && pos + 1 < n && inner[pos + 1].is_ident("for") {
            pos += 2;
        } else if inner[pos].is_ident("for") {
            pos += 1;
        } else {
            break;
        }
        // Skip target up to `in` at depth 0
        let mut depth = 0usize;
        while pos < n {
            match inner[pos].as_op() {
                Some("(" | "[" | "{") => depth += 1,
                Some(")" | "]" | "}") => depth = depth.saturating_sub(1),
                _ if depth == 0 && inner[pos].is_ident("in") => {
                    pos += 1;
                    break;
                }
                _ => {}
            }
            pos += 1;
        }
        let iter_start = pos;
        let iter_end = find_comp_clause_end(inner, pos);
        let iter_expr = &inner[iter_start..iter_end];
        pos = iter_end;

        let mut ifs: Vec<&'a [PyTok]> = Vec::new();
        while pos < n && inner[pos].is_ident("if") {
            pos += 1;
            let f_start = pos;
            let f_end = find_comp_clause_end(inner, pos);
            ifs.push(&inner[f_start..f_end]);
            pos = f_end;
        }
        generators.push((iter_expr, ifs));
    }
    Some(PyComprehension { elem, generators })
}

fn find_comp_clause_end(inner: &[PyTok], start: usize) -> usize {
    let mut depth = 0usize;
    let mut i = start;
    while i < inner.len() {
        match inner[i].as_op() {
            Some("(" | "[" | "{") => depth += 1,
            Some(")" | "]" | "}") => depth = depth.saturating_sub(1),
            _ if depth == 0 && inner[i].is_ident("for") => return i,
            _ if depth == 0
                && inner[i].is_ident("async")
                && inner.get(i + 1).is_some_and(|t| t.is_ident("for")) =>
            {
                return i;
            }
            _ if depth == 0 && inner[i].is_ident("if") => {
                // Distinguish comprehension filter `if` vs ternary `if ... else ...`:
                // if there is a top-level `else` before the next `for` or end, it's ternary.
                if !has_top_else_before_for(inner, i + 1) {
                    return i;
                }
            }
            _ => {}
        }
        i += 1;
    }
    inner.len()
}

fn has_top_else_before_for(inner: &[PyTok], start: usize) -> bool {
    let mut depth = 0usize;
    for (offset, tok) in inner[start..].iter().enumerate() {
        let idx = start + offset;
        match tok.as_op() {
            Some("(" | "[" | "{") => depth += 1,
            Some(")" | "]" | "}") => depth = depth.saturating_sub(1),
            _ if depth == 0 && tok.is_ident("else") => return true,
            _ if depth == 0 && tok.is_ident("for") => return false,
            _ if depth == 0
                && tok.is_ident("async")
                && inner.get(idx + 1).is_some_and(|t| t.is_ident("for")) =>
            {
                return false;
            }
            _ => {}
        }
    }
    false
}

struct PyFunctionAnalyzer {
    pub(crate) cognitive: usize,
    pub(crate) cyclomatic: usize,
    pub(crate) max_nesting: usize,
    pub(crate) explicit_exits: usize,
    pub(crate) callees: HashSet<String>,
}

impl PyFunctionAnalyzer {
    pub(crate) fn new() -> Self {
        Self {
            cognitive: 0,
            cyclomatic: 1,
            max_nesting: 0,
            explicit_exits: 0,
            callees: HashSet::new(),
        }
    }

    pub(crate) fn measure(mut self, body: &[PyStmt]) -> (usize, usize, usize, u128, usize, usize) {
        let npath = self.walk_block(body, 0);
        let implicit_exit = usize::from(!matches!(
            body.last(),
            Some(PyStmt::Return { .. } | PyStmt::Raise { .. })
        ));
        let exits = self.explicit_exits + implicit_exit;
        (
            self.cognitive,
            self.cyclomatic,
            self.max_nesting,
            npath,
            exits,
            self.callees.len(),
        )
    }

    pub(crate) fn record_depth(&mut self, depth: usize) {
        if depth > self.max_nesting {
            self.max_nesting = depth;
        }
    }

    pub(crate) fn walk_block(&mut self, stmts: &[PyStmt], depth: usize) -> u128 {
        let mut paths = 1u128;
        for stmt in stmts {
            let sp = self.walk_stmt(stmt, depth);
            paths = npath_mul(paths, sp);
        }
        paths
    }

    fn walk_expr(&mut self, expr: &[PyTok], depth: usize) -> u128 {
        if expr.is_empty() {
            return 0;
        }
        let (runs, decisions) = py_bool_stats(expr, None);
        self.cognitive += runs;
        self.cyclomatic += decisions;
        self.scan_expr_nodes(expr, depth);
        decisions as u128
    }

    fn scan_expr_nodes(&mut self, expr: &[PyTok], depth: usize) {
        let slice = unwrap_outer_parens(expr);
        if slice.is_empty() {
            return;
        }

        // Check lambda at top level
        if slice[0].is_ident("lambda") {
            let mut l_depth = 0usize;
            for (i, tok) in slice.iter().enumerate().skip(1) {
                match tok.as_op() {
                    Some("(" | "[" | "{") => l_depth += 1,
                    Some(")" | "]" | "}") => l_depth = l_depth.saturating_sub(1),
                    Some(":") if l_depth == 0 => {
                        self.record_depth(depth + 1);
                        self.scan_expr_nodes(&slice[i + 1..], depth + 1);
                        return;
                    }
                    _ => {}
                }
            }
            return;
        }

        // Check ternary `a if cond else b` at top level
        if let Some((if_idx, else_idx)) = find_top_ternary(slice) {
            self.cognitive += 1 + depth;
            self.cyclomatic += 1;
            self.record_depth(depth + 1);
            self.scan_expr_nodes(&slice[..if_idx], depth + 1);
            self.scan_expr_nodes(&slice[if_idx + 1..else_idx], depth + 1);
            self.scan_expr_nodes(&slice[else_idx + 1..], depth + 1);
            return;
        }

        // Scan linear tokens for nested lambdas, calls, and bracket groups/comprehensions
        let mut i = 0usize;
        while i < slice.len() {
            if slice[i].is_ident("lambda") {
                self.scan_expr_nodes(&slice[i..], depth);
                return;
            }
            if let PyTokKind::FString(exprs) = &slice[i].kind {
                for sub in exprs {
                    self.scan_expr_nodes(sub, depth);
                }
                i += 1;
                continue;
            }
            if let Some(op) = slice[i].as_op() {
                if op == "(" || op == "[" || op == "{" {
                    if op == "(" && i > 0 {
                        if let Some(callee) = slice[i - 1].as_ident() {
                            let is_attr = i >= 2 && slice[i - 2].is_op(".");
                            if is_attr || !PY_NON_CALL_KEYWORDS.contains(&callee) {
                                self.callees.insert(callee.to_string());
                            }
                        }
                    }
                    if let Some(close) = find_matching_py_close(slice, i) {
                        let inner = &slice[i + 1..close];
                        if let Some(comp) = parse_py_comprehension(inner) {
                            let mut comp_depth = depth;
                            for (idx, (iter_expr, ifs)) in comp.generators.iter().enumerate() {
                                if idx > 0 {
                                    self.cognitive += 1 + comp_depth;
                                    self.cyclomatic += 1;
                                    comp_depth += 1;
                                    self.record_depth(comp_depth);
                                }
                                self.scan_expr_nodes(iter_expr, comp_depth);
                                for flt in ifs {
                                    if idx > 0 {
                                        self.cognitive += 1 + comp_depth;
                                        self.cyclomatic += 1;
                                    }
                                    self.scan_expr_nodes(flt, comp_depth);
                                }
                            }
                            self.scan_expr_nodes(comp.elem, comp_depth);
                        } else {
                            for part in split_py_top_commas(inner) {
                                self.scan_expr_nodes(part, depth);
                            }
                        }
                        i = close + 1;
                        continue;
                    }
                }
            }
            i += 1;
        }
    }

    fn walk_stmt(&mut self, stmt: &PyStmt, depth: usize) -> u128 {
        match stmt {
            PyStmt::If { test, body, orelse } => self.walk_if(test, body, orelse, depth, false),
            PyStmt::Loop {
                cond_or_iter,
                body,
                orelse,
            } => {
                self.cognitive += 1 + depth;
                self.cyclomatic += 1;
                self.record_depth(depth + 1);
                let cond_extra = self.walk_expr(cond_or_iter, depth);
                let body_paths = self.walk_block(body, depth + 1);
                let else_paths = if !orelse.is_empty() {
                    self.cognitive += 1;
                    self.walk_block(orelse, depth + 1)
                } else {
                    0
                };
                npath_add(npath_add(npath_add(body_paths, 1), cond_extra), else_paths)
            }
            PyStmt::Try {
                body,
                handlers,
                orelse,
                finalbody,
            } => {
                let body_paths = self.walk_block(body, depth);
                let mut handler_paths = 0u128;
                for h in handlers {
                    self.cognitive += 1 + depth;
                    self.cyclomatic += 1;
                    self.record_depth(depth + 1);
                    let hp = self.walk_block(h, depth + 1);
                    handler_paths = npath_add(handler_paths, hp);
                }
                let else_paths = if orelse.is_empty() {
                    1
                } else {
                    self.walk_block(orelse, depth)
                };
                let final_paths = if finalbody.is_empty() {
                    1
                } else {
                    self.walk_block(finalbody, depth)
                };
                npath_mul(
                    npath_add(npath_mul(body_paths, else_paths), handler_paths),
                    final_paths,
                )
            }
            PyStmt::Match { subject, cases } => {
                self.cognitive += 1 + depth;
                self.record_depth(depth + 1);
                self.walk_expr(subject, depth);
                self.cyclomatic += cases.len().saturating_sub(1);
                let mut has_wildcard = false;
                let mut case_paths = 0u128;
                for c in cases {
                    if c.is_wildcard {
                        has_wildcard = true;
                    }
                    let guard_extra = if !c.guard.is_empty() {
                        self.cyclomatic += 1;
                        self.walk_expr(&c.guard, depth + 1)
                    } else {
                        0
                    };
                    let cp = self.walk_block(&c.body, depth + 1);
                    case_paths = npath_add(case_paths, npath_add(cp, guard_extra));
                }
                npath_add(case_paths, if has_wildcard { 0 } else { 1 })
            }
            PyStmt::With { items_expr, body } => {
                self.walk_expr(items_expr, depth);
                self.walk_block(body, depth)
            }
            PyStmt::Return { expr } | PyStmt::Raise { expr } => {
                self.explicit_exits += 1;
                self.walk_expr(expr, depth);
                1
            }
            PyStmt::Func { .. } | PyStmt::Class { .. } | PyStmt::Pass | PyStmt::Docstring => 1,
            PyStmt::Simple { expr } => {
                self.walk_expr(expr, depth);
                1
            }
        }
    }

    fn walk_if(
        &mut self,
        test: &[PyTok],
        body: &[PyStmt],
        orelse: &[PyStmt],
        depth: usize,
        is_elif: bool,
    ) -> u128 {
        self.cognitive += if is_elif { 1 } else { 1 + depth };
        self.cyclomatic += 1;
        self.record_depth(depth + 1);
        let cond_extra = self.walk_expr(test, depth);
        let body_paths = self.walk_block(body, depth + 1);
        if orelse.is_empty() {
            return npath_add(npath_add(body_paths, 1), cond_extra);
        }
        if orelse.len() == 1 {
            if let PyStmt::If {
                test: e_test,
                body: e_body,
                orelse: e_orelse,
            } = &orelse[0]
            {
                let else_paths = self.walk_if(e_test, e_body, e_orelse, depth, true);
                return npath_add(npath_add(body_paths, else_paths), cond_extra);
            }
        }
        self.cognitive += 1;
        let else_paths = self.walk_block(orelse, depth + 1);
        npath_add(npath_add(body_paths, else_paths), cond_extra)
    }
}

fn py_is_exempt_wrapper_fn(name: &str, decorators: &[String]) -> bool {
    if name.starts_with("__") && name.ends_with("__") {
        return true;
    }
    decorators
        .iter()
        .any(|d| matches!(d.as_str(), "abstractmethod" | "overload" | "property"))
}

fn py_is_trivial_wrapper(
    name: &str,
    decorators: &[String],
    params: &PyParams,
    body: &[PyStmt],
) -> bool {
    if py_is_exempt_wrapper_fn(name, decorators) {
        return false;
    }
    let mut slice = body;
    if matches!(slice.first(), Some(PyStmt::Docstring)) {
        slice = &slice[1..];
    }
    let stmts: Vec<&PyStmt> = slice
        .iter()
        .filter(|s| !matches!(s, PyStmt::Pass))
        .collect();
    if stmts.len() != 1 {
        return false;
    }
    let expr = match stmts[0] {
        PyStmt::Return { expr } | PyStmt::Simple { expr } => expr,
        _ => return false,
    };
    if expr.len() < 3 || !expr.last().is_some_and(|t| t.is_op(")")) {
        return false;
    }
    // Must be `<ident (. ident)*> ( <args> )` with zero extra calls or operators
    let Some(open_p) = expr.iter().position(|t| t.is_op("(")) else {
        return false;
    };
    if find_matching_py_close(expr, open_p) != Some(expr.len() - 1) {
        return false;
    }
    let head = &expr[..open_p];
    if head.is_empty() {
        return false;
    }
    let mut callee_name = "";
    for (idx, tok) in head.iter().enumerate() {
        if idx % 2 == 0 {
            let Some(ident) = tok.as_ident() else {
                return false;
            };
            if PY_NON_CALL_KEYWORDS.contains(&ident) {
                return false;
            }
            callee_name = ident;
        } else if !tok.is_op(".") {
            return false;
        }
    }
    if head.len() % 2 == 0
        || callee_name.is_empty()
        || BUILTIN_WRAPPER_CALLEES.contains(&callee_name)
    {
        return false;
    }

    let fn_params = params.wrapper_params();
    if fn_params.is_empty() {
        return false;
    }
    let param_set: HashSet<&str> = fn_params.iter().map(String::as_str).collect();
    let inner = &expr[open_p + 1..expr.len() - 1];
    if inner.is_empty() {
        return false;
    }
    let mut call_args: Vec<&str> = Vec::new();
    for chunk in split_py_top_commas(inner) {
        if chunk.is_empty() {
            continue;
        }
        if chunk.len() == 1 {
            let Some(ident) = chunk[0].as_ident() else {
                return false;
            };
            call_args.push(ident);
        } else if chunk.len() == 3 && chunk[1].is_op("=") {
            if chunk[0].as_ident().is_none() {
                return false;
            }
            let Some(val_ident) = chunk[2].as_ident() else {
                return false;
            };
            call_args.push(val_ident);
        } else {
            return false;
        }
    }
    if call_args.len() != fn_params.len() {
        return false;
    }
    call_args.iter().all(|a| param_set.contains(a))
}

pub fn analyze_python(rel: &str, text: &str) -> Vec<FunctionMetrics> {
    let Some(toks) = tokenize_python(text) else {
        return Vec::new();
    };
    let mut parser = PyParser::new(&toks);
    let (body, _) = parser.parse_block();
    let raw_lines: Vec<&str> = text.lines().collect();
    let mut results = Vec::new();

    fn visit(
        stmts: &[PyStmt],
        prefix: &str,
        in_class: bool,
        rel: &str,
        raw_lines: &[&str],
        results: &mut Vec<FunctionMetrics>,
    ) {
        for stmt in stmts {
            match stmt {
                PyStmt::Class { name, body } => {
                    let cls_prefix = if prefix.is_empty() {
                        name.clone()
                    } else {
                        format!("{prefix}.{name}")
                    };
                    visit(body, &cls_prefix, true, rel, raw_lines, results);
                }
                PyStmt::Func {
                    name,
                    decorators,
                    params,
                    line,
                    end_line,
                    body,
                } => {
                    let qname = if prefix.is_empty() {
                        name.clone()
                    } else {
                        format!("{prefix}.{name}")
                    };
                    let analyzer = PyFunctionAnalyzer::new();
                    let (cog, cyc, nest, npath_raw, exits, fan_out) = analyzer.measure(body);
                    let npath = npath_raw.max(1).min(NPATH_TEXT_CAP);
                    let sloc = count_code_lines(raw_lines, *line, *end_line, ".py");
                    let trivial = py_is_trivial_wrapper(name, decorators, params, body);
                    results.push(FunctionMetrics {
                        name: qname.clone(),
                        file: rel.to_string(),
                        line: *line,
                        end_line: *end_line,
                        cognitive: cog,
                        cyclomatic: cyc,
                        nesting: nest,
                        npath: npath as u64,
                        npath_str: (npath > NPATH_SAFE_JS_MAX).then(|| npath.to_string()),
                        exits: exits.max(1),
                        lines: sloc.max(1),
                        params: params.param_count(in_class),
                        fan_out,
                        trivial_wrapper: trivial,
                    });
                    visit(body, &qname, false, rel, raw_lines, results);
                }
                PyStmt::If { body, orelse, .. } => {
                    visit(body, prefix, in_class, rel, raw_lines, results);
                    visit(orelse, prefix, in_class, rel, raw_lines, results);
                }
                PyStmt::Loop { body, orelse, .. } => {
                    visit(body, prefix, in_class, rel, raw_lines, results);
                    visit(orelse, prefix, in_class, rel, raw_lines, results);
                }
                PyStmt::Try {
                    body,
                    handlers,
                    orelse,
                    finalbody,
                } => {
                    visit(body, prefix, in_class, rel, raw_lines, results);
                    for h in handlers {
                        visit(h, prefix, in_class, rel, raw_lines, results);
                    }
                    visit(orelse, prefix, in_class, rel, raw_lines, results);
                    visit(finalbody, prefix, in_class, rel, raw_lines, results);
                }
                PyStmt::With { body, .. } => {
                    visit(body, prefix, in_class, rel, raw_lines, results);
                }
                PyStmt::Match { cases, .. } => {
                    for c in cases {
                        visit(&c.body, prefix, in_class, rel, raw_lines, results);
                    }
                }
                _ => {}
            }
        }
    }

    visit(&body, "", false, rel, &raw_lines, &mut results);
    results
}
