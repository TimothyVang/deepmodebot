use super::*;

fn skip_rust_nested_comment(bytes: &[u8], start: usize) -> (usize, usize) {
    let n = bytes.len();
    let mut depth = 1usize;
    let mut pos = start + 2;
    let mut added_lines = 0usize;
    while pos < n && depth > 0 {
        if bytes[pos] == b'\n' {
            added_lines += 1;
            pos += 1;
            continue;
        }
        if pos + 1 < n && bytes[pos] == b'/' && bytes[pos + 1] == b'*' {
            depth += 1;
            pos += 2;
            continue;
        }
        if pos + 1 < n && bytes[pos] == b'*' && bytes[pos + 1] == b'/' {
            depth -= 1;
            pos += 2;
            continue;
        }
        pos += 1;
    }
    (pos, added_lines)
}

fn skip_js_regex_literal(bytes: &[u8], start: usize) -> Option<usize> {
    let n = bytes.len();
    let mut pos = start + 1;
    let mut in_class = false;
    while pos < n {
        let ch = bytes[pos];
        if ch == b'\n' || ch == b'\r' {
            return None;
        }
        if ch == b'\\' {
            if pos + 1 >= n || bytes[pos + 1] == b'\n' || bytes[pos + 1] == b'\r' {
                return None;
            }
            pos += 2;
            continue;
        }
        if ch == b'[' {
            in_class = true;
        } else if ch == b']' {
            in_class = false;
        } else if ch == b'/' && !in_class {
            let mut end = pos + 1;
            while end < n && bytes[end].is_ascii_alphabetic() {
                end += 1;
            }
            return Some(end);
        }
        pos += 1;
    }
    None
}

fn try_scan_rust_raw_string(bytes: &[u8], start: usize) -> Option<(usize, usize)> {
    let n = bytes.len();
    if start >= n || bytes[start] != b'r' {
        return None;
    }
    let mut pos = start + 1;
    let mut hashes = 0usize;
    while pos < n && bytes[pos] == b'#' {
        hashes += 1;
        pos += 1;
    }
    if hashes == 0 || pos >= n || bytes[pos] != b'"' {
        return None;
    }
    pos += 1;
    let mut added_lines = 0usize;
    while pos < n {
        if bytes[pos] == b'\n' {
            added_lines += 1;
            pos += 1;
            continue;
        }
        if bytes[pos] == b'"' {
            let mut matched = 0usize;
            while matched < hashes && pos + 1 + matched < n && bytes[pos + 1 + matched] == b'#' {
                matched += 1;
            }
            if matched == hashes {
                return Some((pos + 1 + hashes, added_lines));
            }
        }
        pos += 1;
    }
    Some((n, added_lines))
}

fn try_scan_rust_char_literal(bytes: &[u8], start: usize) -> Option<usize> {
    let n = bytes.len();
    if start + 2 >= n || bytes[start] != b'\'' {
        return None;
    }
    let next = bytes[start + 1];
    if next == b'\n' || next == b'\r' || next == b'\'' {
        return None;
    }
    if next == b'\\' {
        let mut p = start + 2;
        while p < n && p < start + 14 {
            if bytes[p] == b'\n' || bytes[p] == b'\r' {
                return None;
            }
            if bytes[p] == b'\'' && p > start + 2 {
                return Some(p + 1);
            }
            p += 1;
        }
        return None;
    }
    // UTF-8 single character followed by closing `'`
    let rest = std::str::from_utf8(&bytes[start + 1..]).ok()?;
    let ch = rest.chars().next()?;
    let after = start + 1 + ch.len_utf8();
    if after < n && bytes[after] == b'\'' {
        Some(after + 1)
    } else {
        None
    }
}

fn track_bracket(
    val: &str,
    idx: usize,
    stack: &mut Vec<usize>,
    closes: &mut HashMap<usize, usize>,
    tokens: &[String],
) {
    match val {
        "{" | "(" | "[" => stack.push(idx),
        "}" | ")" | "]" => {
            let expected = match val {
                "}" => "{",
                ")" => "(",
                "]" => "[",
                _ => return,
            };
            if let Some(&top) = stack.last() {
                if tokens.get(top).map(String::as_str) == Some(expected) {
                    stack.pop();
                    closes.insert(top, idx);
                }
            }
        }
        _ => {}
    }
}

fn tokenize_brace(text: &str, ext: &str) -> (Vec<String>, Vec<usize>, HashMap<usize, usize>) {
    let bytes = text.as_bytes();
    let n = bytes.len();
    let mut tokens: Vec<String> = Vec::new();
    let mut lines: Vec<usize> = Vec::new();
    let mut closes: HashMap<usize, usize> = HashMap::new();
    let mut stack: Vec<usize> = Vec::new();
    let mut line = 1usize;
    let mut pos = 0usize;

    while pos < n {
        let b = bytes[pos];
        if b == b'\n' {
            line += 1;
            pos += 1;
            continue;
        }
        if b.is_ascii_whitespace() {
            pos += 1;
            continue;
        }

        // Line comment `//...`
        if b == b'/' && pos + 1 < n && bytes[pos + 1] == b'/' {
            pos += 2;
            while pos < n && bytes[pos] != b'\n' {
                pos += 1;
            }
            continue;
        }

        // Block comment `/* ... */` (nested in Rust)
        if b == b'/' && pos + 1 < n && bytes[pos + 1] == b'*' {
            if ext == ".rs" {
                let (next_pos, added) = skip_rust_nested_comment(bytes, pos);
                pos = next_pos;
                line += added;
            } else {
                pos += 2;
                while pos < n {
                    if bytes[pos] == b'\n' {
                        line += 1;
                        pos += 1;
                        continue;
                    }
                    if pos + 1 < n && bytes[pos] == b'*' && bytes[pos + 1] == b'/' {
                        pos += 2;
                        break;
                    }
                    pos += 1;
                }
            }
            continue;
        }

        // Rust raw strings `r#"..."#`
        if b == b'r' {
            if let Some((next_pos, added)) = try_scan_rust_raw_string(bytes, pos) {
                let tok_line = line;
                pos = next_pos;
                line += added;
                tokens.push("<lit>".to_string());
                lines.push(tok_line);
                continue;
            }
        }

        // Double-quoted string literal
        if b == b'"' {
            let tok_line = line;
            pos += 1;
            while pos < n {
                if bytes[pos] == b'\\' {
                    if pos + 1 < n {
                        if bytes[pos + 1] == b'\n' {
                            line += 1;
                        }
                        pos += 2;
                        continue;
                    }
                    pos += 1;
                    break;
                }
                if bytes[pos] == b'\n' {
                    line += 1;
                }
                if bytes[pos] == b'"' {
                    pos += 1;
                    break;
                }
                pos += 1;
            }
            tokens.push("<lit>".to_string());
            lines.push(tok_line);
            continue;
        }

        // Single-quoted literal (in Rust, distinguish char literals from `'lifetime`)
        if b == b'\'' {
            if ext == ".rs" {
                if let Some(next_pos) = try_scan_rust_char_literal(bytes, pos) {
                    tokens.push("<lit>".to_string());
                    lines.push(line);
                    pos = next_pos;
                    continue;
                }
                pos += 1;
                continue;
            }
            let tok_line = line;
            let mut scan = pos + 1;
            let mut closed = false;
            while scan < n {
                if bytes[scan] == b'\n' || bytes[scan] == b'\r' {
                    break;
                }
                if bytes[scan] == b'\\' {
                    if scan + 1 < n && bytes[scan + 1] != b'\n' {
                        scan += 2;
                        continue;
                    }
                    break;
                }
                if bytes[scan] == b'\'' {
                    scan += 1;
                    closed = true;
                    break;
                }
                scan += 1;
            }
            if closed {
                pos = scan;
                tokens.push("<lit>".to_string());
                lines.push(tok_line);
            } else {
                pos += 1;
            }
            continue;
        }

        // Backtick literal (Go raw string has no backslash escape; JS template literal does)
        if b == b'`' {
            let tok_line = line;
            pos += 1;
            while pos < n {
                if ext != ".go" && bytes[pos] == b'\\' {
                    if pos + 1 < n {
                        if bytes[pos + 1] == b'\n' {
                            line += 1;
                        }
                        pos += 2;
                        continue;
                    }
                    pos += 1;
                    break;
                }
                if bytes[pos] == b'\n' {
                    line += 1;
                }
                if bytes[pos] == b'`' {
                    pos += 1;
                    break;
                }
                pos += 1;
            }
            tokens.push("<lit>".to_string());
            lines.push(tok_line);
            continue;
        }

        // Numeric literal
        if b.is_ascii_digit() {
            let tok_line = line;
            if b == b'0'
                && pos + 1 < n
                && matches!(bytes[pos + 1], b'x' | b'X' | b'b' | b'B' | b'o' | b'O')
            {
                pos += 2;
                while pos < n && (bytes[pos].is_ascii_hexdigit() || bytes[pos] == b'_') {
                    pos += 1;
                }
            } else {
                pos += 1;
                while pos < n && (bytes[pos].is_ascii_digit() || bytes[pos] == b'_') {
                    pos += 1;
                }
                if pos + 1 < n && bytes[pos] == b'.' && bytes[pos + 1].is_ascii_digit() {
                    pos += 1;
                    while pos < n && (bytes[pos].is_ascii_digit() || bytes[pos] == b'_') {
                        pos += 1;
                    }
                }
            }
            tokens.push("<lit>".to_string());
            lines.push(tok_line);
            continue;
        }

        // Identifier / keyword
        if b.is_ascii_alphabetic() || b == b'_' || b == b'$' {
            let start = pos;
            let tok_line = line;
            pos += 1;
            while pos < n
                && (bytes[pos].is_ascii_alphanumeric() || bytes[pos] == b'_' || bytes[pos] == b'$')
            {
                pos += 1;
            }
            let val = text[start..pos].to_string();
            tokens.push(val);
            lines.push(tok_line);
            continue;
        }

        // JS/TS regex literal `/pattern/flags`
        if b == b'/'
            && JS_EXTS.contains(&ext)
            && (tokens.is_empty()
                || tokens
                    .last()
                    .is_some_and(|prev| JS_REGEX_PREV.contains(&prev.as_str())))
        {
            if let Some(end_re) = skip_js_regex_literal(bytes, pos) {
                tokens.push("<lit>".to_string());
                lines.push(line);
                pos = end_re;
                continue;
            }
        }

        // Multi-char operators
        let tok_line = line;
        let two_char = if pos + 1 < n {
            match &bytes[pos..pos + 2] {
                b"=>" => Some("=>"),
                b"->" => Some("->"),
                b"::" => Some("::"),
                b"??" => Some("??"),
                b"?." => Some("?."),
                b"&&" => Some("&&"),
                b"||" => Some("||"),
                b"==" => Some("=="),
                b"!=" => Some("!="),
                b"<=" => Some("<="),
                b">=" => Some(">="),
                _ => None,
            }
        } else {
            None
        };
        if let Some(op) = two_char {
            pos += 2;
            tokens.push(op.to_string());
            lines.push(tok_line);
            continue;
        }

        // Single-char operators & brackets matching BRACE_TOKEN_RE
        if matches!(
            b,
            b'{' | b'}'
                | b'('
                | b')'
                | b'['
                | b']'
                | b';'
                | b','
                | b'?'
                | b':'
                | b'='
                | b'.'
                | b'<'
                | b'>'
                | b'/'
        ) || (b == b'*' && JS_EXTS.contains(&ext) && tokens.last().is_some_and(|token| token == "function")) {
            let val = (b as char).to_string();
            let idx = tokens.len();
            track_bracket(&val, idx, &mut stack, &mut closes, &tokens);
            tokens.push(val);
            lines.push(tok_line);
            pos += 1;
            continue;
        }

        // Skip other punctuation (e.g. +, -, *, &, !, ~, ^, %, @, #) matching BRACE_TOKEN_RE
        pos += 1;
    }

    (tokens, lines, closes)
}

fn skip_generic_angles(tokens: &[String], idx: usize, limit: usize) -> usize {
    if idx >= limit || tokens[idx] != "<" {
        return idx;
    }
    let mut depth = 0usize;
    let mut cursor = idx;
    while cursor < limit {
        match tokens[cursor].as_str() {
            "<" => depth += 1,
            ">" => {
                depth = depth.saturating_sub(1);
                if depth == 0 {
                    return cursor + 1;
                }
            }
            "{" | "}" | ";" => return idx,
            _ => {}
        }
        cursor += 1;
    }
    idx
}

fn find_body_brace(
    tokens: &[String],
    closes: &HashMap<usize, usize>,
    start: usize,
    limit: usize,
) -> Option<usize> {
    let mut cursor = start;
    while cursor < limit {
        match tokens[cursor].as_str() {
            "{" => return closes.contains_key(&cursor).then_some(cursor),
            ";" | "}" => return None,
            "(" | "[" => {
                if let Some(&end) = closes.get(&cursor) {
                    cursor = end + 1;
                    continue;
                }
            }
            _ => {}
        }
        cursor += 1;
    }
    None
}

fn is_self_param(inner: &[String]) -> bool {
    let slices: Vec<&str> = inner.iter().map(String::as_str).collect();
    matches!(
        slices.as_slice(),
        ["void"] | ["self"] | ["&", "self"] | ["&", "mut", "self"] | ["mut", "self"]
    )
}

fn count_brace_params(
    tokens: &[String],
    closes: &HashMap<usize, usize>,
    open_paren: usize,
) -> usize {
    let close_paren = closes.get(&open_paren).copied().unwrap_or(open_paren);
    if close_paren <= open_paren + 1 {
        return 0;
    }
    let inner = &tokens[open_paren + 1..close_paren];
    if is_self_param(inner) {
        return 0;
    }
    let mut count = 1usize;
    let mut depth = 0usize;
    let first_is_self = inner.first().map(String::as_str) == Some("self")
        || (inner.len() >= 2 && inner[0] == "&" && inner[1] == "self")
        || (inner.len() >= 3 && inner[0] == "&" && inner[1] == "mut" && inner[2] == "self");
    for tok in inner {
        match tok.as_str() {
            "(" | "[" | "{" | "<" => depth += 1,
            ")" | "]" | "}" | ">" => depth = depth.saturating_sub(1),
            "," if depth == 0 => count += 1,
            _ => {}
        }
    }
    if inner.last().map(String::as_str) == Some(",") {
        count = count.saturating_sub(1);
    }
    if first_is_self {
        count = count.saturating_sub(1);
    }
    count
}

fn extract_param_ident(chunk: &[String]) -> Option<String> {
    let mut head: Vec<&str> = Vec::new();
    let mut depth = 0usize;
    for tok in chunk {
        match tok.as_str() {
            "(" | "[" | "{" | "<" => depth += 1,
            ")" | "]" | "}" | ">" => depth = depth.saturating_sub(1),
            ":" | "=" if depth == 0 => break,
            s if depth == 0 => head.push(s),
            _ => {}
        }
    }
    head.into_iter()
        .filter(|&t| {
            is_ident(t)
                && !MODIFIER_KEYWORDS.contains(&t)
                && !matches!(t, "self" | "this" | "mut" | "ref" | "in" | "out")
        })
        .next_back()
        .map(str::to_string)
}

fn brace_param_names(
    tokens: &[String],
    closes: &HashMap<usize, usize>,
    open_paren: usize,
) -> Vec<String> {
    let close_paren = closes.get(&open_paren).copied().unwrap_or(open_paren);
    if close_paren <= open_paren + 1 {
        return Vec::new();
    }
    let inner = &tokens[open_paren + 1..close_paren];
    if is_self_param(inner) {
        return Vec::new();
    }
    let mut chunks: Vec<Vec<String>> = vec![Vec::new()];
    let mut depth = 0usize;
    for tok in inner {
        match tok.as_str() {
            "(" | "[" | "{" | "<" => depth += 1,
            ")" | "]" | "}" | ">" => depth = depth.saturating_sub(1),
            "," if depth == 0 => {
                chunks.push(Vec::new());
                continue;
            }
            _ => {}
        }
        if let Some(last) = chunks.last_mut() {
            last.push(tok.clone());
        }
    }
    let mut names = Vec::new();
    for chunk in chunks {
        if chunk.is_empty() || is_self_param(&chunk) {
            continue;
        }
        if let Some(ident) = extract_param_ident(&chunk) {
            names.push(ident);
        }
    }
    names
}

fn is_function_keyword(tokens: &[String], i: usize) -> bool {
    tokens.get(i).is_some_and(|token| token == "function")
        && !matches!(tokens.get(i.wrapping_sub(1)).map(String::as_str), Some("." | "?."))
}

fn keyword_declaration(tokens: &[String], i: usize, ext: &str) -> bool {
    tokens[i] != "function" || !JS_EXTS.contains(&ext) || is_function_keyword(tokens, i)
}

fn generator_start(tokens: &[String], i: usize) -> bool {
    is_function_keyword(tokens, i) && tokens.get(i + 1).is_some_and(|token| token == "*")
}

fn match_keyword_func(
    tokens: &[String],
    closes: &HashMap<usize, usize>,
    i: usize,
    limit: usize,
    ext: &str,
) -> Option<(String, usize, usize, usize)> {
    let mut cursor = i + 1 + usize::from(JS_EXTS.contains(&ext) && generator_start(tokens, i));
    let mut receiver = String::new();
    if tokens[i] == "func" && cursor < limit && tokens[cursor] == "(" {
        if let Some(&recv_end) = closes.get(&cursor) {
            if let Some(last_word) = tokens[cursor + 1..recv_end]
                .iter()
                .filter(|t| is_rust_ident(t))
                .next_back()
            {
                receiver = last_word.clone();
            }
            cursor = recv_end + 1;
        }
    }
    if cursor >= limit || !is_ident(&tokens[cursor]) {
        return None;
    }
    let name = &tokens[cursor];
    if CONTROL_KEYWORDS.contains(&name.as_str()) {
        return None;
    }
    cursor = skip_generic_angles(tokens, cursor + 1, limit);
    if cursor >= limit || tokens[cursor] != "(" {
        return None;
    }
    let close_p = *closes.get(&cursor)?;
    let open_p = cursor;
    let body = find_body_brace(tokens, closes, close_p + 1, limit)?;
    let body_close = *closes.get(&body)?;
    let full_name = if receiver.is_empty() {
        name.clone()
    } else {
        format!("{receiver}.{name}")
    };
    Some((full_name, open_p, body, body_close))
}

fn match_arrow_func(
    tokens: &[String],
    closes: &HashMap<usize, usize>,
    i: usize,
    limit: usize,
) -> Option<(String, usize, usize, usize)> {
    if i + 3 >= limit || !matches!(tokens[i].as_str(), "const" | "let" | "var") {
        return None;
    }
    let name = &tokens[i + 1];
    if !is_ident(name) || CONTROL_KEYWORDS.contains(&name.as_str()) {
        return None;
    }
    let mut cursor = i + 2;
    while cursor < limit && !matches!(tokens[cursor].as_str(), "=" | ";" | "{" | "}") {
        cursor = closes.get(&cursor).copied().unwrap_or(cursor) + 1;
    }
    if cursor >= limit || tokens[cursor] != "=" {
        return None;
    }
    cursor += 1;
    if cursor < limit && tokens[cursor] == "async" {
        cursor += 1;
    }
    cursor = skip_generic_angles(tokens, cursor, limit);
    if cursor >= limit || tokens[cursor] != "(" {
        return None;
    }
    let open_p = cursor;
    let close_p = *closes.get(&open_p)?;
    let mut after = close_p + 1;
    while after < limit && !matches!(tokens[after].as_str(), "=>" | ";" | "{" | "}") {
        after = closes.get(&after).copied().unwrap_or(after) + 1;
    }
    if after >= limit || tokens[after] != "=>" || after + 1 >= limit || tokens[after + 1] != "{" {
        return None;
    }
    let body = after + 1;
    let body_close = *closes.get(&body)?;
    Some((name.clone(), open_p, body, body_close))
}

fn match_method_or_c_func(
    tokens: &[String],
    closes: &HashMap<usize, usize>,
    i: usize,
    limit: usize,
    ext: &str,
) -> Option<(String, usize, usize, usize)> {
    let name = &tokens[i];
    if !is_ident(name)
        || CONTROL_KEYWORDS.contains(&name.as_str())
        || MODIFIER_KEYWORDS.contains(&name.as_str())
    {
        return None;
    }
    if i > 0
        && matches!(
            tokens[i - 1].as_str(),
            "." | "::" | "->" | "return" | "throw" | "new" | "=" | ":" | "," | "("
        )
    {
        return None;
    }
    let cursor = skip_generic_angles(tokens, i + 1, limit);
    if cursor >= limit || tokens[cursor] != "(" {
        return None;
    }
    let open_p = cursor;
    let close_p = *closes.get(&open_p)?;
    let after_p = close_p + 1;
    if after_p >= limit {
        return None;
    }
    let body = if tokens[after_p] == "{" {
        Some(after_p)
    } else if matches!(
        tokens[after_p].as_str(),
        ":" | "->" | "throws" | "where" | "const" | "noexcept" | "override"
    ) {
        find_body_brace(tokens, closes, after_p, limit)
    } else {
        None
    }?;
    let body_close = *closes.get(&body)?;
    if JS_EXTS.contains(&ext) && i > 0 && matches!(tokens[i - 1].as_str(), "else" | "=>" | "*") {
        return None;
    }
    Some((name.clone(), open_p, body, body_close))
}

fn enter_type_scope(
    tokens: &[String],
    closes: &HashMap<usize, usize>,
    i: usize,
    hi: usize,
    scope: &str,
) -> Option<(String, usize, usize)> {
    let mut cursor = i + 1;
    let mut type_name = String::new();
    while cursor < hi && !matches!(tokens[cursor].as_str(), "{" | ";") {
        if tokens[cursor] == "<" {
            let nxt = skip_generic_angles(tokens, cursor, hi);
            cursor = if nxt > cursor { nxt } else { cursor + 1 };
            continue;
        }
        if tokens[cursor] == "for" && tokens[i] == "impl" {
            cursor += 1;
            if cursor < hi && is_rust_ident(&tokens[cursor]) {
                type_name = tokens[cursor].clone();
            }
            cursor += 1;
            continue;
        }
        if type_name.is_empty()
            && is_ident(&tokens[cursor])
            && !matches!(tokens[cursor].as_str(), "implements" | "extends")
        {
            type_name = tokens[cursor].clone();
        }
        cursor += 1;
    }
    if cursor >= hi || tokens[cursor] != "{" {
        return None;
    }
    let body_close = *closes.get(&cursor)?;
    let full = if !scope.is_empty() && !type_name.is_empty() {
        format!("{scope}.{type_name}")
    } else if !type_name.is_empty() {
        type_name
    } else {
        scope.to_string()
    };
    Some((full, cursor, body_close))
}

type BraceFunction = (String, usize, usize, usize, usize);

fn nested_generators(
    tokens: &[String], lines: &[usize], closes: &HashMap<usize, usize>,
    range: std::ops::Range<usize>, name: &str, out: &mut Vec<BraceFunction>,
) {
    let mut scopes = vec![(range.end, name.to_owned())];
    for i in range {
        if !is_function_keyword(tokens, i) { continue; }
        while scopes.last().is_some_and(|(end, _)| i >= *end) { scopes.pop(); }
        let Some((end, scope)) = scopes.last() else { break };
        if let Some((child, params, open, close)) = match_keyword_func(tokens, closes, i, *end, ".js") {
            let name = format!("{scope}.{child}");
            if generator_start(tokens, i) {
                out.push((name.clone(), lines[i], params, open, close));
            }
            scopes.push((close, name));
        }
    }
}

fn extract_brace_functions(
    tokens: &[String],
    lines: &[usize],
    closes: &HashMap<usize, usize>,
    ext: &str,
) -> Vec<(String, usize, usize, usize, usize)> {
    let mut found = Vec::new();
    let mut seen_bodies: HashSet<usize> = HashSet::new();

    fn scan_range(
        lo: usize,
        hi: usize,
        scope: &str,
        tokens: &[String],
        lines: &[usize],
        closes: &HashMap<usize, usize>,
        ext: &str,
        found: &mut Vec<(String, usize, usize, usize, usize)>,
        seen_bodies: &mut HashSet<usize>,
    ) {
        let mut i = lo;
        while i < hi {
            let tok = tokens[i].as_str();
            if matches!(
                tok,
                "class" | "struct" | "impl" | "interface" | "trait" | "namespace"
            ) && i + 1 < hi
            {
                if let Some((new_scope, body_open, body_close)) =
                    enter_type_scope(tokens, closes, i, hi, scope)
                {
                    scan_range(
                        body_open + 1,
                        body_close,
                        &new_scope,
                        tokens,
                        lines,
                        closes,
                        ext,
                        found,
                        seen_bodies,
                    );
                    i = body_close + 1;
                    continue;
                }
            }
            let matched = if FUNC_INTRO_KEYWORDS.contains(&tok) {
                keyword_declaration(tokens, i, ext).then(|| match_keyword_func(tokens, closes, i, hi, ext)).flatten()
            } else if matches!(tok, "const" | "let" | "var") && JS_EXTS.contains(&ext) {
                match_arrow_func(tokens, closes, i, hi)
            } else if !matches!(ext, ".rs" | ".go" | ".baml" | ".zig") {
                match_method_or_c_func(tokens, closes, i, hi, ext)
            } else {
                None
            };
            if let Some((name, open_p, body_open, body_close)) = matched {
                if seen_bodies.insert(body_open) {
                    let qname = if !scope.is_empty() && !name.contains('.') {
                        format!("{scope}.{name}")
                    } else {
                        name
                    };
                    found.push((qname, lines[i], open_p, body_open, body_close));
                }
                i = body_close + 1;
                continue;
            }
            i += 1;
        }
    }

    scan_range(
        0,
        tokens.len(),
        "",
        tokens,
        lines,
        closes,
        ext,
        &mut found,
        &mut seen_bodies,
    );
    found
}

struct BraceBodyAnalyzer<'a> {
    pub(crate) tokens: &'a [String],
    closes: &'a HashMap<usize, usize>,
    pub(crate) ext: &'a str,
    pub(crate) cognitive: usize,
    pub(crate) cyclomatic: usize,
    pub(crate) max_nesting: usize,
    pub(crate) explicit_exits: usize,
    pub(crate) callees: HashSet<String>,
}

impl<'a> BraceBodyAnalyzer<'a> {
    pub(crate) fn new(tokens: &'a [String], closes: &'a HashMap<usize, usize>, ext: &'a str) -> Self {
        Self {
            tokens,
            closes,
            ext,
            cognitive: 0,
            cyclomatic: 1,
            max_nesting: 0,
            explicit_exits: 0,
            callees: HashSet::new(),
        }
    }

    pub(crate) fn measure(
        mut self,
        body_open: usize,
        body_close: usize,
        param_names: &[String],
    ) -> (usize, usize, usize, u128, usize, usize, bool) {
        let npath = self.walk_block(body_open + 1, body_close, 0);
        let implicit_exit = usize::from(!self.ends_unconditionally(body_open + 1, body_close));
        let trivial = self.is_trivial_wrapper(body_open + 1, body_close, param_names);
        (
            self.cognitive,
            self.cyclomatic,
            self.max_nesting,
            npath,
            self.explicit_exits + implicit_exit,
            self.callees.len(),
            trivial,
        )
    }

    pub(crate) fn record_depth(&mut self, depth: usize) {
        if depth > self.max_nesting {
            self.max_nesting = depth;
        }
    }

    fn ends_unconditionally(&self, lo: usize, hi: usize) -> bool {
        if lo >= hi {
            return false;
        }
        let mut idx = hi;
        while idx > lo && self.tokens[idx - 1] == ";" {
            idx -= 1;
        }
        if idx <= lo {
            return false;
        }
        let mut scan = lo;
        let mut last_stmt = lo;
        while scan < hi {
            let tok = self.tokens[scan].as_str();
            if matches!(tok, "{" | "(" | "[") {
                if let Some(&end) = self.closes.get(&scan) {
                    scan = end + 1;
                    continue;
                }
            }
            if tok == ";" && scan + 1 < hi {
                last_stmt = scan + 1;
            }
            scan += 1;
        }
        last_stmt < hi && matches!(self.tokens[last_stmt].as_str(), "return" | "throw")
    }

    fn is_trivial_wrapper(&self, lo: usize, hi: usize, param_names: &[String]) -> bool {
        if self.cognitive > 0 || self.cyclomatic > 1 || self.max_nesting > 0 || param_names.is_empty()
        {
            return false;
        }
        let mut slice_toks: Vec<&str> = self.tokens[lo..hi]
            .iter()
            .map(String::as_str)
            .filter(|&t| t != ";")
            .collect();
        if slice_toks.is_empty() {
            return false;
        }
        if slice_toks[0] == "return" {
            slice_toks.remove(0);
        }
        if slice_toks.len() < 3 || slice_toks.last().copied() != Some(")") {
            return false;
        }
        let Some(paren_pos) = slice_toks.iter().position(|&t| t == "(") else {
            return false;
        };
        let head = &slice_toks[..paren_pos];
        if head.is_empty()
            || head
                .iter()
                .any(|&t| t != "." && t != "::" && !is_ident(t))
        {
            return false;
        }
        if BUILTIN_WRAPPER_CALLEES.contains(&head[0])
            || head
                .last()
                .is_some_and(|h| BUILTIN_WRAPPER_CALLEES.contains(h))
        {
            return false;
        }
        let inner = &slice_toks[paren_pos + 1..slice_toks.len() - 1];
        if inner.is_empty() {
            return false;
        }
        let args: Vec<&str> = inner.iter().copied().filter(|&t| t != ",").collect();
        if args.len() != param_names.len() {
            return false;
        }
        if inner.iter().any(|&t| t != "," && !is_ident(t)) {
            return false;
        }
        let param_set: HashSet<&str> = param_names.iter().map(String::as_str).collect();
        args.iter().all(|a| param_set.contains(a))
    }

    fn record_callee_before(&mut self, i: usize, lo: usize) {
        if i <= lo {
            return;
        }
        let prev = self.tokens[i - 1].as_str();
        if !CONTROL_KEYWORDS.contains(&prev) && is_ident(prev) {
            self.callees.insert(prev.to_string());
        }
    }

    fn scan_condition(&mut self, lo: usize, hi: usize) -> u128 {
        let mut last_logic = "";
        let mut bool_decisions = 0u128;
        for i in lo..hi {
            let tok = self.tokens[i].as_str();
            if tok == "&&" || tok == "||" {
                bool_decisions += 1;
                self.cyclomatic += 1;
                if tok != last_logic {
                    self.cognitive += 1;
                    last_logic = tok;
                }
                continue;
            }
            if tok == "??" || tok == "?." {
                self.cyclomatic += 1;
                continue;
            }
            if tok == "?" && (self.ext == ".rs" || (i + 1 < hi && self.tokens[i + 1] != ".")) {
                self.cyclomatic += 1;
                self.cognitive += usize::from(self.ext != ".rs");
                continue;
            }
            if tok == "(" {
                self.record_callee_before(i, lo);
                continue;
            }
            if tok == "{" || tok == "}" {
                last_logic = "";
            }
        }
        bool_decisions
    }

    fn next_stmt_end(&self, i: usize, hi: usize) -> usize {
        let mut cursor = i;
        while cursor < hi {
            let tok = self.tokens[cursor].as_str();
            if tok == ";" {
                return cursor + 1;
            }
            if tok == "{" {
                if let Some(&end) = self.closes.get(&cursor) {
                    return end + 1;
                }
            }
            if tok == "(" || tok == "[" {
                if let Some(&end) = self.closes.get(&cursor) {
                    cursor = end + 1;
                    continue;
                }
            }
            cursor += 1;
        }
        hi
    }

    fn walk_branch_body(&mut self, start: usize, hi: usize, depth: usize) -> (u128, usize) {
        if start < hi && self.tokens[start] == "{" {
            if let Some(&end) = self.closes.get(&start) {
                return (self.walk_block(start + 1, end, depth), end + 1);
            }
        }
        let stmt_end = self.next_stmt_end(start, hi);
        (self.walk_block(start, stmt_end, depth), stmt_end)
    }

    fn step_simple_token(
        &mut self,
        tok: &'a str,
        i: usize,
        lo: usize,
        depth: usize,
        last_logic: &'a str,
    ) -> &'a str {
        if tok == "return" || tok == "throw" {
            self.explicit_exits += 1;
            return "";
        }
        if tok == "&&" || tok == "||" {
            self.cyclomatic += 1;
            if tok != last_logic {
                self.cognitive += 1;
                return tok;
            }
            return last_logic;
        }
        if tok == "??" || tok == "?." {
            self.cyclomatic += 1;
            return last_logic;
        }
        if tok == "?" {
            self.cyclomatic += 1;
            if self.ext != ".rs" {
                self.cognitive += 1 + depth;
                self.record_depth(depth + 1);
                return "";
            }
            return last_logic;
        }
        if tok == "(" {
            self.record_callee_before(i, lo);
            return last_logic;
        }
        if tok == ";" || tok == "," {
            return "";
        }
        last_logic
    }

    fn nested_generator_end(&self, start: usize, end: usize) -> Option<usize> {
        if !JS_EXTS.contains(&self.ext) || !generator_start(self.tokens, start) { return None; }
        match_keyword_func(self.tokens, self.closes, start, end, self.ext).map(|(_, _, _, close)| close)
    }

    pub(crate) fn walk_block(&mut self, lo: usize, hi: usize, depth: usize) -> u128 {
        let mut paths = 1u128;
        let mut i = lo;
        let mut last_logic = "";
        while i < hi {
            let tok = self.tokens[i].as_str();
            if let Some(end) = self.nested_generator_end(i, hi) {
                i = end + 1;
                last_logic = "";
                continue;
            }
            if tok == "if" {
                let (branch_paths, next_i) = self.walk_if_chain(i, hi, depth, false);
                paths = npath_mul(paths, branch_paths);
                i = next_i;
                last_logic = "";
                continue;
            }
            if matches!(tok, "for" | "while" | "loop") {
                let (loop_paths, next_i) = self.walk_loop(i, hi, depth);
                paths = npath_mul(paths, loop_paths);
                i = next_i;
                last_logic = "";
                continue;
            }
            if tok == "do" {
                let (loop_paths, next_i) = self.walk_do_while(i, hi, depth);
                paths = npath_mul(paths, loop_paths);
                i = next_i;
                last_logic = "";
                continue;
            }
            if tok == "switch" || tok == "match" {
                let (sw_paths, next_i) = self.walk_switch_match(i, hi, depth);
                paths = npath_mul(paths, sw_paths);
                i = next_i;
                last_logic = "";
                continue;
            }
            if tok == "try" {
                let (try_paths, next_i) = self.walk_try(i, hi, depth);
                paths = npath_mul(paths, try_paths);
                i = next_i;
                last_logic = "";
                continue;
            }
            if tok == "=>" && i + 1 < hi && self.tokens[i + 1] == "{" {
                if let Some(&end) = self.closes.get(&(i + 1)) {
                    self.record_depth(depth + 1);
                    self.walk_block(i + 2, end, depth + 1);
                    i = end + 1;
                    last_logic = "";
                    continue;
                }
            }
            if tok == "{" {
                if let Some(&end) = self.closes.get(&i) {
                    let sub = self.walk_block(i + 1, end, depth);
                    paths = npath_mul(paths, sub);
                    i = end + 1;
                    continue;
                }
            }
            last_logic = self.step_simple_token(tok, i, lo, depth, last_logic);
            i += 1;
        }
        paths
    }

    fn walk_if_chain(&mut self, i: usize, hi: usize, depth: usize, is_elif: bool) -> (u128, usize) {
        self.cognitive += if is_elif { 1 } else { 1 + depth };
        self.cyclomatic += 1;
        self.record_depth(depth + 1);
        let mut cursor = i + 1;
        let mut cond_extra = 0u128;
        if cursor < hi && self.tokens[cursor] == "(" {
            if let Some(&end) = self.closes.get(&cursor) {
                cond_extra = self.scan_condition(cursor + 1, end);
                cursor = end + 1;
            }
        } else if let Some(body_start) = find_body_brace(self.tokens, self.closes, cursor, hi) {
            cond_extra = self.scan_condition(cursor, body_start);
            cursor = body_start;
        }
        let (body_paths, mut cursor) = self.walk_branch_body(cursor, hi, depth + 1);
        if cursor < hi && self.tokens[cursor] == "else" {
            if cursor + 1 < hi && self.tokens[cursor + 1] == "if" {
                let (else_paths, next_c) = self.walk_if_chain(cursor + 1, hi, depth, true);
                return (npath_add(npath_add(body_paths, else_paths), cond_extra), next_c);
            }
            self.cognitive += 1;
            let (else_paths, next_c) = self.walk_branch_body(cursor + 1, hi, depth + 1);
            cursor = next_c;
            return (npath_add(npath_add(body_paths, else_paths), cond_extra), cursor);
        }
        (npath_add(npath_add(body_paths, 1), cond_extra), cursor)
    }

    fn walk_loop(&mut self, i: usize, hi: usize, depth: usize) -> (u128, usize) {
        self.cognitive += 1 + depth;
        self.cyclomatic += 1;
        self.record_depth(depth + 1);
        let mut cursor = i + 1;
        let mut cond_extra = 0u128;
        if cursor < hi && self.tokens[cursor] == "(" {
            if let Some(&end) = self.closes.get(&cursor) {
                cond_extra = self.scan_condition(cursor + 1, end);
                cursor = end + 1;
            }
        } else if let Some(body_start) = find_body_brace(self.tokens, self.closes, cursor, hi) {
            cond_extra = self.scan_condition(cursor, body_start);
            cursor = body_start;
        }
        let (body_paths, cursor) = self.walk_branch_body(cursor, hi, depth + 1);
        (npath_add(npath_add(body_paths, 1), cond_extra), cursor)
    }

    fn walk_do_while(&mut self, i: usize, hi: usize, depth: usize) -> (u128, usize) {
        self.cognitive += 1 + depth;
        self.cyclomatic += 1;
        self.record_depth(depth + 1);
        let (body_paths, mut cursor) = self.walk_branch_body(i + 1, hi, depth + 1);
        let mut cond_extra = 0u128;
        if cursor < hi && self.tokens[cursor] == "while" {
            cursor += 1;
            if cursor < hi && self.tokens[cursor] == "(" {
                if let Some(&end) = self.closes.get(&cursor) {
                    cond_extra = self.scan_condition(cursor + 1, end);
                    cursor = end + 1;
                }
            }
            if cursor < hi && self.tokens[cursor] == ";" {
                cursor += 1;
            }
        }
        (npath_add(npath_add(body_paths, 1), cond_extra), cursor)
    }

    fn walk_switch_match(&mut self, i: usize, hi: usize, depth: usize) -> (u128, usize) {
        let is_match = self.tokens[i] == "match";
        self.cognitive += 1 + depth;
        self.record_depth(depth + 1);
        let mut cursor = i + 1;
        if cursor < hi && self.tokens[cursor] == "(" {
            if let Some(&end) = self.closes.get(&cursor) {
                self.scan_condition(cursor + 1, end);
                cursor = end + 1;
            }
        }
        let Some(body_start) = find_body_brace(self.tokens, self.closes, cursor, hi) else {
            return (1, cursor);
        };
        let Some(&body_end) = self.closes.get(&body_start) else {
            return (1, cursor);
        };
        let (arm_count, arm_paths) = self.walk_arms(body_start + 1, body_end, depth + 1, is_match);
        self.cyclomatic += if is_match {
            arm_count.saturating_sub(1)
        } else {
            arm_count
        };
        (arm_paths.max(1), body_end + 1)
    }

    fn walk_arms(&mut self, lo: usize, hi: usize, depth: usize, is_match: bool) -> (usize, u128) {
        let mut arm_count = 0usize;
        let mut total_paths = 0u128;
        let mut j = lo;
        while j < hi {
            let tok = self.tokens[j].as_str();
            if is_match && tok == "=>" {
                arm_count += 1;
                let (arm_p, next_j) = self.walk_match_arm_rhs(j + 1, hi, depth);
                total_paths = npath_add(total_paths, arm_p);
                j = next_j;
                continue;
            }
            if !is_match && (tok == "case" || tok == "default") {
                if tok == "case" {
                    arm_count += 1;
                }
                while j < hi && self.tokens[j] != ":" {
                    j += 1;
                }
                let arm_start = (j + 1).min(hi);
                let arm_end = next_switch_arm(self.tokens, self.closes, arm_start, hi);
                let ap = self.walk_block(arm_start, arm_end, depth);
                total_paths = npath_add(total_paths, ap);
                j = arm_end;
                continue;
            }
            if matches!(tok, "{" | "(" | "[") {
                if let Some(&end) = self.closes.get(&j) {
                    j = end + 1;
                    continue;
                }
            }
            j += 1;
        }
        (arm_count, total_paths)
    }

    fn walk_match_arm_rhs(&mut self, start: usize, hi: usize, depth: usize) -> (u128, usize) {
        if start < hi && self.tokens[start] == "{" {
            if let Some(&end) = self.closes.get(&start) {
                let p = self.walk_block(start + 1, end, depth);
                let mut nxt = end + 1;
                if nxt < hi && self.tokens[nxt] == "," {
                    nxt += 1;
                }
                return (p, nxt);
            }
        }
        let mut cursor = start;
        while cursor < hi && self.tokens[cursor] != "," {
            if matches!(self.tokens[cursor].as_str(), "{" | "(" | "[") {
                if let Some(&end) = self.closes.get(&cursor) {
                    cursor = end + 1;
                    continue;
                }
            }
            cursor += 1;
        }
        let p = self.walk_block(start, cursor, depth);
        let next = cursor + usize::from(cursor < hi && self.tokens[cursor] == ",");
        (p, next)
    }

    fn walk_try(&mut self, i: usize, hi: usize, depth: usize) -> (u128, usize) {
        let (body_paths, mut cursor) = self.walk_branch_body(i + 1, hi, depth);
        let mut catch_paths = 0u128;
        while cursor < hi && self.tokens[cursor] == "catch" {
            self.cognitive += 1 + depth;
            self.cyclomatic += 1;
            self.record_depth(depth + 1);
            cursor += 1;
            if cursor < hi && self.tokens[cursor] == "(" {
                if let Some(&end) = self.closes.get(&cursor) {
                    cursor = end + 1;
                }
            }
            let (cp, next_c) = self.walk_branch_body(cursor, hi, depth + 1);
            catch_paths = npath_add(catch_paths, cp);
            cursor = next_c;
        }
        let mut final_paths = 1u128;
        if cursor < hi && self.tokens[cursor] == "finally" {
            let (fp, next_c) = self.walk_branch_body(cursor + 1, hi, depth);
            final_paths = fp;
            cursor = next_c;
        }
        (npath_mul(npath_add(body_paths, catch_paths), final_paths), cursor)
    }
}

fn next_switch_arm(
    tokens: &[String],
    closes: &HashMap<usize, usize>,
    lo: usize,
    hi: usize,
) -> usize {
    let mut cursor = lo;
    while cursor < hi {
        let tok = tokens[cursor].as_str();
        if tok == "case" || tok == "default" {
            return cursor;
        }
        if matches!(tok, "{" | "(" | "[") {
            if let Some(&end) = closes.get(&cursor) {
                cursor = end + 1;
                continue;
            }
        }
        cursor += 1;
    }
    hi
}

/// Token ranges of Rust `impl From<..> for ..` bodies. The trait dictates that `from` takes one value
/// and returns the converted one, so a body that only wraps it has no caller to be inlined into.
fn from_impl_bodies(tokens: &[String], closes: &HashMap<usize, usize>, ext: &str) -> Vec<(usize, usize)> {
    if ext != ".rs" {
        return Vec::new();
    }
    let limit = tokens.len();
    let body_of = |impl_at: usize| {
        let from_at = skip_generic_angles(tokens, impl_at + 1, limit);
        if tokens.get(from_at)? != "From" {
            return None;
        }
        let for_at = skip_generic_angles(tokens, from_at + 1, limit);
        if tokens.get(for_at)? != "for" {
            return None;
        }
        let open = find_body_brace(tokens, closes, for_at, limit)?;
        Some((open, closes[&open]))
    };
    (0..limit).filter(|&i| tokens[i] == "impl").filter_map(body_of).collect()
}

fn encloses(ranges: &[(usize, usize)], position: usize) -> bool {
    ranges.iter().any(|&(open, close)| open < position && position < close)
}

pub fn analyze_brace(rel: &str, text: &str, ext: &str) -> Vec<FunctionMetrics> {
    let (tokens, tok_lines, closes) = tokenize_brace(text, ext);
    if tokens.is_empty() {
        return Vec::new();
    }
    let raw_lines: Vec<&str> = text.lines().collect();
    let from_impls = from_impl_bodies(&tokens, &closes, ext);
    let mut results = Vec::new();
    let mut functions = extract_brace_functions(&tokens, &tok_lines, &closes, ext);
    if JS_EXTS.contains(&ext) {
        let mut generators = Vec::new();
        for (name, _, params, _, close) in &functions {
            nested_generators(&tokens, &tok_lines, &closes, params + 1..*close, name, &mut generators);
        }
        functions.extend(generators);
    }
    for (qname, start_line, open_p, body_open, body_close) in functions {
        let end_line = tok_lines[body_close];
        let param_names = brace_param_names(&tokens, &closes, open_p);
        let analyzer = BraceBodyAnalyzer::new(&tokens, &closes, ext);
        let (cog, cyc, nest, npath_raw, exits, fan_out, trivial) =
            analyzer.measure(body_open, body_close, &param_names);
        let npath = npath_raw.max(1).min(NPATH_TEXT_CAP);
        let sloc = count_code_lines(&raw_lines, start_line, end_line, ext);
        results.push(FunctionMetrics {
            name: qname,
            file: rel.to_string(),
            line: start_line,
            end_line,
            cognitive: cog,
            cyclomatic: cyc,
            nesting: nest,
            npath: npath as u64,
            npath_str: (npath > NPATH_SAFE_JS_MAX).then(|| npath.to_string()),
            exits: exits.max(1),
            lines: sloc.max(1),
            params: count_brace_params(&tokens, &closes, open_p),
            fan_out,
            trivial_wrapper: trivial && !encloses(&from_impls, body_open),
        });
    }
    results
}

#[cfg(test)]
#[test]
fn named_js_generators_report_their_own_paths() {
    let functions = analyze_source("preview.js", r#"
        function mount(flag) {
            function* cues(items) {
                for (const item of items) { if (item.ready) yield item; }
            }
            if (flag) return cues([]);
        }
        async function* frames(ready) { if (ready) yield 1; }
        obj.function * topLevel()
        { if (ready) hit(); }
        function variants(g = function* start() { if (ready) yield 0; }) {
            function* branch() { function* leaf() { if (ready) yield 1; } }
            function helper() { return obj.function * function* inline() { if (ready) yield 2; }; }
            obj.function * ordinary()
            { if (ready) hit(); }
        }
    "#);
    let complexity = |name| functions.iter().find(|row| row.name == name).unwrap().cyclomatic;
    assert_eq!(complexity("mount"), 2);
    assert_eq!(complexity("mount.cues"), 3);
    assert_eq!(complexity("frames"), 2);
    assert_eq!(complexity("variants"), 2);
    assert_eq!(complexity("variants.start"), 2);
    assert_eq!(complexity("variants.branch"), 1);
    assert_eq!(complexity("variants.branch.leaf"), 2);
    assert_eq!(complexity("variants.helper.inline"), 2);
    assert_eq!(functions.len(), 8);
    assert!(!functions.iter().any(|row| row.name.ends_with("ordinary") || row.name == "topLevel"));
}

pub fn analyze_source(rel: &str, text: &str) -> Vec<FunctionMetrics> {
    let ext = file_ext_lower(rel);
    if PYTHON_EXTS.contains(&ext.as_str()) {
        return analyze_python(rel, text);
    }
    if BRACE_EXTS.contains(&ext.as_str()) {
        return analyze_brace(rel, text, &ext);
    }
    Vec::new()
}
