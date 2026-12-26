use dmb_gate_base::util::{advance_c_like_scanner, json_escape, normalize_rel, parallel_map, walk_files, CScanState, SKIP_DIRS};
use std::fs;
use std::path::{Path, PathBuf};
use std::process::ExitCode;

pub const UI_EXTS: &[&str] = &["html", "htm", "css", "scss", "jsx", "tsx", "vue", "svelte", "astro"];

#[derive(Clone, Debug, PartialEq, Eq)]
pub struct UiFinding {
    pub severity: &'static str,
    pub rule: &'static str,
    pub file: String,
    pub line: usize,
    pub message: &'static str,
}

fn strip_comments_preserve_lines(text: &str, strip_line_comments: bool) -> String {
    let bytes = text.as_bytes();
    let mut out = Vec::with_capacity(bytes.len());
    let mut state = CScanState::Normal;
    let mut i = 0;
    while i < bytes.len() {
        i = advance_c_like_scanner(bytes, i, &mut state, strip_line_comments, false, &mut out);
    }
    String::from_utf8(out).unwrap_or_else(|e| String::from_utf8_lossy(e.as_bytes()).into_owned())
}

fn extract_css_decl_values<'a>(low: &'a str, props: &[&str]) -> Vec<&'a str> {
    let mut vals = Vec::new();
    let bytes = low.as_bytes();
    for prop in props {
        let mut search_from = 0;
        while let Some(rel_pos) = low[search_from..].find(prop) {
            let pos = search_from + rel_pos;
            let after_prop = pos + prop.len();
            search_from = after_prop;
            if pos > 0 {
                let prev = bytes[pos - 1];
                if prev.is_ascii_alphanumeric() || prev == b'-' || prev == b'_' {
                    continue;
                }
            }
            let rest = low[after_prop..].trim_start();
            if !rest.starts_with(':') || rest.starts_with("::") {
                continue;
            }
            let after_colon = rest[1..].trim_start();
            if let Some(q) = after_colon.as_bytes().first().copied().filter(|b| *b == b'"' || *b == b'\'') {
                let inner = &after_colon[1..];
                let end = inner.find(q as char).unwrap_or(inner.len());
                vals.push(&inner[..end]);
            } else {
                let end = after_colon
                    .find(|c: char| matches!(c, ';' | '}' | '{' | '"' | '\'' | '>'))
                    .unwrap_or(after_colon.len());
                vals.push(after_colon[..end].trim());
            }
        }
    }
    vals
}

fn has_raw_tw_gray(line: &str) -> bool {
    for prefix in ["bg-", "text-", "border-"] {
        for pal in ["zinc-", "slate-", "gray-", "neutral-", "stone-"] {
            let needle = format!("{}{}", prefix, pal);
            if let Some(pos) = line.find(&needle) {
                let tail = &line[pos + needle.len()..];
                if tail.bytes().take(2).all(|b| b.is_ascii_digit()) && tail.len() >= 2 {
                    return true;
                }
            }
        }
    }
    false
}

fn has_tw_bg_black(raw: &str) -> bool {
    let needle = "bg-black";
    let bytes = raw.as_bytes();
    let mut from = 0;
    while let Some(rel) = raw[from..].find(needle) {
        let pos = from + rel;
        let end = pos + needle.len();
        from = end;
        let left_ok = pos > 0 && matches!(bytes[pos - 1], b' ' | b'\t' | b'"' | b'\'' | b'`');
        let right_ok = end < bytes.len() && matches!(bytes[end], b' ' | b'\t' | b'"' | b'\'' | b'`');
        if left_ok && right_ok {
            return true;
        }
    }
    false
}

fn has_layout_transition(low: &str) -> bool {
    const LAYOUT_PROPS: &[&str] = &[
        "width", "height", "top", "left", "right", "bottom",
        "margin", "margin-top", "margin-right", "margin-bottom", "margin-left",
        "padding", "padding-top", "padding-right", "padding-bottom", "padding-left",
    ];
    for decl in extract_css_decl_values(low, &["transition", "transition-property"]) {
        for tok in decl.split(|c: char| !c.is_ascii_alphabetic() && c != '-') {
            if LAYOUT_PROPS.contains(&tok) {
                return true;
            }
        }
    }
    false
}

fn has_transition_all(low: &str) -> bool {
    for decl in extract_css_decl_values(low, &["transition", "transition-property"]) {
        for tok in decl.split(|c: char| !c.is_ascii_alphabetic() && c != '-') {
            if tok == "all" {
                return true;
            }
        }
    }
    false
}

fn has_pure_black_bg_css(low: &str) -> bool {
    for decl in extract_css_decl_values(low, &["background", "background-color"]) {
        let bytes = decl.as_bytes();
        let mut from = 0;
        while let Some(rel) = decl[from..].find('#') {
            let pos = from + rel;
            let hex = &bytes[pos + 1..];
            let hex_len = hex.iter().take_while(|b| b.is_ascii_hexdigit()).count();
            if (hex_len == 3 || hex_len == 6) && hex[..hex_len].iter().all(|b| *b == b'0') {
                return true;
            }
            from = pos + 1 + hex_len;
        }
    }
    false
}

fn has_scale_zero(low: &str) -> bool {
    for decl in extract_css_decl_values(low, &["transform"]) {
        let bytes = decl.as_bytes();
        let mut from = 0;
        while let Some(rel) = decl[from..].find("scale(") {
            let pos = from + rel;
            from = pos + "scale(".len();
            if pos > 0 {
                let prev = bytes[pos - 1];
                if prev.is_ascii_alphanumeric() || prev == b'-' || prev == b'_' {
                    continue;
                }
            }
            let args = decl[from..].trim_start();
            if let Some(close) = args.find(')') {
                let inner = args[..close].trim();
                if inner == "0" || (inner.starts_with("0.") && inner[2..].bytes().all(|b| b == b'0')) {
                    return true;
                }
            }
        }
    }
    false
}

fn has_circular_checkbox(low: &str) -> bool {
    let mut from = 0;
    while let Some(rel_lt) = low[from..].find('<') {
        let start = from + rel_lt;
        let Some(rel_gt) = low[start..].find('>') else {
            break;
        };
        let tag = &low[start..=start + rel_gt];
        from = start + rel_gt + 1;
        let is_cb = (tag.starts_with("<input")
            && (tag.contains("type=\"checkbox\"") || tag.contains("type='checkbox'")))
            || tag.contains("role=\"checkbox\"")
            || tag.contains("role='checkbox'");
        if is_cb
            && (tag.contains("rounded-full")
                || tag.contains("border-radius: 50%")
                || tag.contains("border-radius:50%")
                || tag.contains("9999px"))
        {
            return true;
        }
    }
    false
}

fn has_non_empty_a11y_attr(attrs: &str) -> bool {
    for attr in ["aria-label", "aria-labelledby", "title"] {
        let mut from = 0;
        while let Some(rel) = attrs[from..].find(attr) {
            let pos = from + rel;
            let after = pos + attr.len();
            from = after;
            if pos > 0 {
                let prev = attrs.as_bytes()[pos - 1];
                if prev.is_ascii_alphanumeric() || prev == b'-' || prev == b'_' {
                    continue;
                }
            }
            let rest = attrs[after..].trim_start();
            let Some(after_eq) = rest.strip_prefix('=') else {
                continue;
            };
            let val = after_eq.trim_start();
            if let Some(q) = val.as_bytes().first().copied().filter(|b| *b == b'"' || *b == b'\'') {
                let inner = &val[1..];
                if let Some(end) = inner.find(q as char) {
                    if !inner[..end].trim().is_empty() {
                        return true;
                    }
                }
            } else if let Some(inner) = val.strip_prefix('{') {
                if let Some(end) = inner.find('}') {
                    let expr = inner[..end].trim();
                    if !expr.is_empty() && expr != "\"\"" && expr != "''" {
                        return true;
                    }
                }
            }
        }
    }
    false
}

fn strip_tag_pair(mut s: String, tag: &str) -> String {
    let open_pat = format!("<{}", tag);
    let close_pat = format!("</{}>", tag);
    while let Some(start) = s.find(&open_pat) {
        let after_name = start + open_pat.len();
        if let Some(next_b) = s.as_bytes().get(after_name).copied() {
            if next_b.is_ascii_alphanumeric() || next_b == b'-' {
                s.replace_range(start..after_name, " ");
                continue;
            }
        }
        if let Some(rel_end) = s[start..].find(&close_pat) {
            s.replace_range(start..start + rel_end + close_pat.len(), "");
        } else if let Some(rel_self) = s[start..].find("/>") {
            s.replace_range(start..start + rel_self + 2, "");
        } else {
            break;
        }
    }
    s
}

fn strip_all_tags(s: &str) -> String {
    let mut out = String::with_capacity(s.len());
    let mut in_tag = false;
    for ch in s.chars() {
        if ch == '<' {
            in_tag = true;
        } else if ch == '>' {
            in_tag = false;
        } else if !in_tag {
            out.push(ch);
        }
    }
    out
}

fn has_icon_tag(inner: &str) -> bool {
    for pat in ["<svg", "<i"] {
        let mut from = 0;
        while let Some(rel) = inner[from..].find(pat) {
            let after = from + rel + pat.len();
            from = after;
            if matches!(inner.as_bytes().get(after), Some(b' ' | b'\t' | b'>' | b'/')) {
                return true;
            }
        }
    }
    false
}

fn has_unlabeled_icon_button(low: &str) -> bool {
    let mut from = 0;
    while let Some(rel_b) = low[from..].find("<button") {
        let b_start = from + rel_b;
        let after_kw = b_start + "<button".len();
        if matches!(low.as_bytes().get(after_kw), Some(b) if b.is_ascii_alphanumeric() || *b == b'-') {
            from = after_kw;
            continue;
        }
        let tail = &low[b_start..];
        let Some(open_end) = tail.find('>') else {
            break;
        };
        let attrs = &tail[..open_end];
        let after_open = &tail[open_end + 1..];
        let Some(close_pos) = after_open.find("</button>") else {
            break;
        };
        from = b_start + open_end + 1 + close_pos + "</button>".len();
        if has_non_empty_a11y_attr(attrs) {
            continue;
        }
        let inner = after_open[..close_pos].trim();
        if !has_icon_tag(inner) {
            continue;
        }
        let without_icons = strip_tag_pair(strip_tag_pair(inner.to_string(), "svg"), "i");
        let visible_text = strip_all_tags(&without_icons);
        if visible_text.trim().is_empty() {
            return true;
        }
    }
    false
}

fn has_viewport_zoom_lock(low: &str) -> bool {
    let mut from = 0;
    while let Some(rel_m) = low[from..].find("<meta") {
        let start = from + rel_m;
        let Some(rel_gt) = low[start..].find('>') else { break };
        let tag = &low[start..=start + rel_gt];
        from = start + rel_gt + 1;
        let compact: String = tag.chars().filter(|c| !c.is_ascii_whitespace()).collect();
        if !(compact.contains("name=\"viewport\"") || compact.contains("name='viewport'")) {
            continue;
        }
        let mut ufrom = 0;
        while let Some(urel) = compact[ufrom..].find("user-scalable=") {
            let after_eq = &compact[ufrom + urel + "user-scalable=".len()..];
            ufrom += urel + "user-scalable=".len();
            let unquoted = after_eq
                .strip_prefix('"')
                .or_else(|| after_eq.strip_prefix('\''))
                .unwrap_or(after_eq);
            for tok in ["no", "0"] {
                if let Some(tail) = unquoted.strip_prefix(tok) {
                    if !tail.bytes().next().map(|b| b.is_ascii_alphanumeric()).unwrap_or(false) {
                        return true;
                    }
                }
            }
        }
    }
    false
}

fn find_jsx_tag_close(s: &str) -> Option<usize> {
    let bytes = s.as_bytes();
    let mut quote: Option<u8> = None;
    let mut braces = 0usize;
    let mut i = 0;
    while i < bytes.len() {
        let b = bytes[i];
        if let Some(q) = quote {
            if b == b'\\' {
                i += 2;
                continue;
            }
            if b == q {
                quote = None;
            }
        } else {
            match b {
                b'"' | b'\'' => quote = Some(b),
                b'{' => braces += 1,
                b'}' => braces = braces.saturating_sub(1),
                b'>' if braces == 0 => return Some(i),
                _ => {}
            }
        }
        i += 1;
    }
    None
}

fn has_return_false(val: &str) -> bool {
    let bytes = val.as_bytes();
    let mut from = 0;
    while let Some(rel) = val[from..].find("return") {
        let pos = from + rel;
        let end = pos + "return".len();
        from = end;
        if pos > 0 && (bytes[pos - 1].is_ascii_alphanumeric() || bytes[pos - 1] == b'_') {
            continue;
        }
        let after = &val[end..];
        let trimmed = after.trim_start();
        if trimmed.len() == after.len() {
            continue;
        }
        if let Some(after_false) = trimmed.strip_prefix("false") {
            if !after_false
                .bytes()
                .next()
                .map(|b| b.is_ascii_alphanumeric() || b == b'_')
                .unwrap_or(false)
            {
                return true;
            }
        }
    }
    false
}

fn has_prevent_default_call(val: &str) -> bool {
    let mut from = 0;
    while let Some(rel) = val[from..].find("preventdefault") {
        let after = val[from + rel + "preventdefault".len()..].trim_start();
        from += rel + "preventdefault".len();
        if after.starts_with('(') {
            return true;
        }
    }
    false
}

fn has_paste_block_input(low: &str) -> bool {
    for pat in ["<input", "<textarea"] {
        let mut from = 0;
        while let Some(rel_i) = low[from..].find(pat) {
            let start = from + rel_i;
            let after_kw = start + pat.len();
            if matches!(low.as_bytes().get(after_kw), Some(b) if b.is_ascii_alphanumeric() || *b == b'-') {
                from = after_kw;
                continue;
            }
            let Some(rel_gt) = find_jsx_tag_close(&low[start..]) else { break };
            let tag = &low[start..=start + rel_gt];
            from = start + rel_gt + 1;
            let tbytes = tag.as_bytes();
            let mut op_from = 0;
            while let Some(op_rel) = tag[op_from..].find("onpaste") {
                let op = op_from + op_rel;
                let op_end = op + "onpaste".len();
                op_from = op_end;
                if op > 0 && (tbytes[op - 1].is_ascii_alphanumeric() || tbytes[op - 1] == b'-' || tbytes[op - 1] == b'_') {
                    continue;
                }
                let rest = tag[op_end..].trim_start();
                let Some(after_eq) = rest.strip_prefix('=') else { continue };
                let val = after_eq.trim_start();
                if let Some(q) = val.as_bytes().first().copied().filter(|b| *b == b'"' || *b == b'\'') {
                    let inner_s = &val[1..];
                    if let Some(end_q) = inner_s.find(q as char) {
                        let attr_val = &inner_s[..end_q];
                        if has_prevent_default_call(attr_val) || has_return_false(attr_val) {
                            return true;
                        }
                    }
                } else if val.starts_with('{') {
                    let vbytes = val.as_bytes();
                    let mut depth = 0usize;
                    let mut end_b = None;
                    for (idx, b) in vbytes.iter().copied().enumerate() {
                        if b == b'{' {
                            depth += 1;
                        } else if b == b'}' {
                            depth = depth.saturating_sub(1);
                            if depth == 0 {
                                end_b = Some(idx);
                                break;
                            }
                        }
                    }
                    if let Some(eb) = end_b {
                        let attr_val = &val[1..eb];
                        if has_prevent_default_call(attr_val) {
                            return true;
                        }
                    }
                }
            }
        }
    }
    false
}

fn has_ai_slop_copy(low: &str) -> bool {
    const PHRASES: &[&str] = &[
        "elevate your",
        "revolutionize your",
        "seamless experience",
        "unlock the power",
        "supercharge your",
        "cutting-edge solution",
        "cutting edge solution",
        "next-generation platform",
        "next generation platform",
        "crafting digital experiences",
        "lorem ipsum",
        "acme corp",
    ];
    for p in PHRASES {
        if let Some(pos) = low.find(p) {
            let left_ok = pos == 0 || !low.as_bytes()[pos - 1].is_ascii_alphanumeric();
            let end = pos + p.len();
            let right_ok = end >= low.len() || !low.as_bytes()[end].is_ascii_alphanumeric();
            if left_ok && right_ok {
                return true;
            }
        }
    }
    false
}

fn has_purple_palette_stop(low: &str) -> bool {
    for pref in ["from-", "via-", "to-"] {
        for hue in ["purple-", "indigo-", "violet-", "fuchsia-", "pink-"] {
            let needle = format!("{}{}", pref, hue);
            if let Some(pos) = low.find(&needle) {
                let tail = &low[pos + needle.len()..];
                if tail.len() >= 2 && tail.bytes().take(2).all(|b| b.is_ascii_digit()) {
                    return true;
                }
            }
        }
    }
    false
}

fn has_gradient_text_slop(low: &str) -> bool {
    low.contains("bg-clip-text") && low.contains("text-transparent") && has_purple_palette_stop(low)
}

fn has_purple_slop_glow(low: &str) -> bool {
    let has_hue = ["bg-purple-", "bg-indigo-", "bg-violet-", "bg-fuchsia-"]
        .iter()
        .any(|needle| {
            low.find(needle).map_or(false, |pos| {
                let tail = &low[pos + needle.len()..];
                tail.len() >= 2 && tail.bytes().take(2).all(|b| b.is_ascii_digit())
            })
        });
    has_hue && (low.contains("blur-2xl") || low.contains("blur-3xl") || low.contains("blur-["))
}

fn has_cursor_none_css(low: &str) -> bool {
    for decl in extract_css_decl_values(low, &["cursor"]) {
        if decl.split(|c: char| !c.is_ascii_alphanumeric() && c != '-').any(|t| t == "none") {
            return true;
        }
    }
    false
}

fn has_tw_cursor_none(raw: &str) -> bool {
    let needle = "cursor-none";
    let bytes = raw.as_bytes();
    let mut from = 0;
    while let Some(rel) = raw[from..].find(needle) {
        let pos = from + rel;
        let end = pos + needle.len();
        from = end;
        let left_ok = pos > 0 && matches!(bytes[pos - 1], b' ' | b'\t' | b'"' | b'\'' | b'`');
        let right_ok = end < bytes.len() && matches!(bytes[end], b' ' | b'\t' | b'"' | b'\'' | b'`');
        if left_ok && right_ok {
            return true;
        }
    }
    false
}

fn has_heavy_blur_css(low: &str) -> bool {
    for decl in extract_css_decl_values(low, &["filter"]) {
        let mut from = 0;
        while let Some(rel) = decl[from..].find("blur(") {
            let start = from + rel + "blur(".len();
            from = start;
            let rest = decl[start..].trim_start();
            if let Some(end) = rest.find(')') {
                let inner = rest[..end].trim();
                if let Some(px_str) = inner.strip_suffix("px") {
                    if let Ok(val) = px_str.trim().parse::<f64>() {
                        if val >= 12.0 {
                            return true;
                        }
                    }
                }
            }
        }
    }
    false
}

fn has_clickable_noninteractive_tag(low: &str) -> bool {
    for pat in ["<div", "<span"] {
        let mut from = 0;
        while let Some(rel) = low[from..].find(pat) {
            let start = from + rel;
            let after = start + pat.len();
            if matches!(low.as_bytes().get(after), Some(b) if b.is_ascii_alphanumeric() || *b == b'-') {
                from = after;
                continue;
            }
            let Some(rel_gt) = find_jsx_tag_close(&low[start..]) else {
                break;
            };
            let tag = &low[start..=start + rel_gt];
            from = start + rel_gt + 1;
            if tag.contains("onclick=") && !(tag.contains("role=") && tag.contains("tabindex=")) {
                return true;
            }
        }
    }
    false
}

fn has_keyframe_css_var(low_full: &str) -> bool {
    if !low_full.contains("@keyframes") || low_full.contains("@property") {
        return false;
    }
    let mut idx = 0;
    while let Some(rel) = low_full[idx..].find("@keyframes") {
        let pos = idx + rel;
        let Some(brace_rel) = low_full[pos..].find('{') else {
            return false;
        };
        let brace = pos + brace_rel;
        let mut depth = 0usize;
        let mut end = None;
        for (off, b) in low_full[brace..].bytes().enumerate() {
            if b == b'{' {
                depth += 1;
            } else if b == b'}' {
                depth = depth.saturating_sub(1);
                if depth == 0 {
                    end = Some(brace + off);
                    break;
                }
            }
        }
        let Some(end_idx) = end else {
            return false;
        };
        let block = &low_full[brace + 1..end_idx];
        let mut bfrom = 0;
        while let Some(drel) = block[bfrom..].find("--") {
            let dpos = bfrom + drel;
            bfrom = dpos + 2;
            let prev_ok = dpos == 0 || matches!(block.as_bytes()[dpos - 1], b' ' | b'\t' | b'\n' | b'\r' | b';' | b'{');
            if !prev_ok {
                continue;
            }
            let tail = &block[dpos + 2..];
            let name_len = tail.bytes().take_while(|b| b.is_ascii_alphanumeric() || *b == b'-' || *b == b'_').count();
            if name_len > 0 && tail[name_len..].trim_start().starts_with(':') {
                return true;
            }
        }
        idx = end_idx + 1;
    }
    false
}

fn find_nonpassive_scroll_lines(cleaned: &str, raw_low: &str) -> Vec<usize> {
    if raw_low.contains("design-ok: nonpassive-scroll") {
        return Vec::new();
    }
    let low = cleaned.to_ascii_lowercase();
    let mut out = Vec::new();
    let mut from = 0;
    while let Some(rel) = low[from..].find("addeventlistener") {
        let pos = from + rel;
        from = pos + "addeventlistener".len();
        if pos > 0 && (low.as_bytes()[pos - 1].is_ascii_alphanumeric() || low.as_bytes()[pos - 1] == b'_') {
            continue;
        }
        let after = low[from..].trim_start();
        let Some(inside) = after.strip_prefix('(') else {
            continue;
        };
        let arg0 = inside.trim_start();
        let is_scroll_ev = ["'scroll'", "\"scroll\"", "'wheel'", "\"wheel\"", "'touchmove'", "\"touchmove\""]
            .iter()
            .any(|ev| arg0.starts_with(ev));
        if !is_scroll_ev {
            continue;
        }
        let mut end = (pos + 260).min(low.len());
        while end > pos && !low.is_char_boundary(end) {
            end -= 1;
        }
        let win = &low[pos..end];
        let has_passive_true = win.find("passive").map_or(false, |p| {
            let rest = win[p + "passive".len()..].trim_start();
            rest.strip_prefix(':').map_or(false, |r| r.trim_start().starts_with("true"))
        });
        if !has_passive_true {
            let ln = low[..pos].bytes().filter(|b| *b == b'\n').count() + 1;
            out.push(ln);
        }
    }
    out
}

fn has_generic_inter_only_fonts(low_full: &str, raw_low: &str) -> bool {
    if raw_low.contains("design-ok: system-font")
        || raw_low.contains("@font-face")
        || raw_low.contains("fonts.googleapis.com")
    {
        return false;
    }
    let decls = extract_css_decl_values(low_full, &["font-family"]);
    if decls.is_empty() {
        return false;
    }
    const GENERIC: &[&str] = &[
        "inter", "roboto", "arial", "helvetica", "helvetica neue", "sans-serif",
        "system-ui", "-apple-system", "blinkmacsystemfont", "segoe ui", "ui-sans-serif",
    ];
    let mut saw_named = false;
    for val in decls {
        if val.contains("var(--") {
            return false;
        }
        for part in val.split(',') {
            let p = part.trim().trim_matches(|c| c == '"' || c == '\'');
            if p.is_empty() || matches!(p, "inherit" | "initial" | "unset") {
                continue;
            }
            if !GENERIC.contains(&p) {
                return false;
            }
            saw_named = true;
        }
    }
    saw_named
}

fn has_raw_hex_soup(low_full: &str) -> bool {
    if low_full.contains("oklch(") {
        return false;
    }
    let bytes = low_full.as_bytes();
    let mut from = 0;
    while let Some(rel) = low_full[from..].find("--") {
        let pos = from + rel;
        from = pos + 2;
        let prev_ok = pos == 0 || matches!(bytes[pos - 1], b' ' | b'\t' | b'\n' | b'\r' | b';' | b'{');
        if prev_ok {
            let tail = &low_full[from..];
            let nlen = tail.bytes().take_while(|b| b.is_ascii_alphanumeric() || *b == b'-' || *b == b'_').count();
            if nlen > 0 && tail.as_bytes()[0].is_ascii_alphabetic() && tail[nlen..].trim_start().starts_with(':') {
                return false;
            }
        }
    }
    let mut hexes = std::collections::BTreeSet::new();
    let mut i = 0;
    while i < bytes.len() {
        if bytes[i] == b'#' && i + 7 <= bytes.len() {
            let cand = &bytes[i + 1..i + 7];
            let next_hex = bytes.get(i + 7).map_or(false, |b| b.is_ascii_hexdigit());
            if !next_hex && cand.iter().all(|b| b.is_ascii_hexdigit()) {
                hexes.insert(&low_full[i..i + 7]);
                i += 7;
                continue;
            }
        }
        i += 1;
    }
    hexes.len() >= 6
}

fn has_ease_in_transition(low: &str) -> bool {
    let bytes = low.as_bytes();
    let has_timing_ctx = low.contains("transition")
        || low.contains("animation")
        || low.contains("timing-function")
        || low.contains("easing")
        || low.contains("ease:");
    let has_class_ctx = low.contains("class=")
        || low.contains("classname=")
        || low.contains("clsx(")
        || low.contains("cn(")
        || low.contains("cva(");
    let mut from = 0;
    while let Some(rel) = low[from..].find("ease-in") {
        let pos = from + rel;
        let end = pos + "ease-in".len();
        from = end;
        let prev_ok = pos == 0
            || matches!(
                bytes[pos - 1],
                b' ' | b'\t' | b':' | b'"' | b'\'' | b'`' | b',' | b'(' | b'{' | b';'
            );
        let next_ok = end == bytes.len()
            || matches!(
                bytes[end],
                b' ' | b'\t' | b'"' | b'\'' | b'`' | b',' | b')' | b'}' | b';'
            );
        if !prev_ok || !next_ok {
            continue;
        }
        let is_tailwind_variant = pos > 0 && bytes[pos - 1] == b':';
        let is_quoted_token = pos > 0
            && end < bytes.len()
            && bytes[pos - 1] == bytes[end]
            && matches!(bytes[pos - 1], b'"' | b'\'' | b'`');
        if has_timing_ctx || has_class_ctx || is_tailwind_variant || is_quoted_token {
            return true;
        }
    }
    false
}

fn count_uniform_fade_up_spam(low_full: &str) -> usize {
    let mut count = 0;
    let mut from = 0;
    while let Some(rel) = low_full[from..].find("initial") {
        let pos = from + rel;
        from = pos + "initial".len();
        let after = low_full[from..].trim_start();
        let Some(after_eq) = after.strip_prefix('=') else { continue };
        let after_brace = after_eq.trim_start();
        let Some(inner) = after_brace.strip_prefix("{{") else { continue };
        let Some(close) = inner.find("}}") else { continue };
        let body = &inner[..close];
        if (body.contains("opacity") && (body.contains(": 0") || body.contains(":0")))
            && (body.contains("y:") || body.contains("y :"))
        {
            count += 1;
        }
    }
    count
}

pub fn scan_ui(rel: &str, text: &str) -> Vec<UiFinding> {
    let mut out = Vec::new();
    let ext = Path::new(rel)
        .extension()
        .and_then(|e| e.to_str())
        .map(|s| s.to_ascii_lowercase())
        .unwrap_or_default();
    let is_markup = !matches!(ext.as_str(), "css" | "scss");
    let strip_line = matches!(ext.as_str(), "scss" | "jsx" | "tsx" | "astro");
    let raw_low = text.to_ascii_lowercase();
    let cleaned = strip_comments_preserve_lines(text, strip_line);
    let low_full = cleaned.to_ascii_lowercase();
    let allows_intrinsic = low_full.contains("interpolate-size");
    let allow_gradient_text = raw_low.contains("design-ok: gradient-text");
    let allow_purple_glow = raw_low.contains("design-ok: purple-glow");
    let allow_cursor_none = raw_low.contains("design-ok: cursor-none");
    let is_style = !is_markup || (matches!(ext.as_str(), "html" | "htm") && low_full.contains("<style"));

    for (idx, raw) in cleaned.lines().enumerate() {
        let ln = idx + 1;
        let low = raw.to_ascii_lowercase();
        if has_transition_all(&low) {
            out.push(UiFinding {
                severity: "P1",
                rule: "ui-transition-all",
                file: rel.to_string(),
                line: ln,
                message: "`transition: all` animates layout properties; list explicit properties.",
            });
        } else if !allows_intrinsic && has_layout_transition(&low) {
            out.push(UiFinding {
                severity: "P1",
                rule: "ui-layout-transition",
                file: rel.to_string(),
                line: ln,
                message: "Avoid animating layout box properties (width/height/margin/padding/top/left); use transform/opacity.",
            });
        }
        if has_ease_in_transition(&low) {
            out.push(UiFinding {
                severity: "P1",
                rule: "ui-ease-in",
                file: rel.to_string(),
                line: ln,
                message: "Avoid `ease-in` on UI transitions; use ease-out or spring curves.",
            });
        }
        if has_raw_tw_gray(raw) {
            out.push(UiFinding {
                severity: "P1",
                rule: "ui-raw-tailwind-gray",
                file: rel.to_string(),
                line: ln,
                message: "Raw Tailwind gray utility; use semantic surface/text/border tokens.",
            });
        }
        if is_markup {
            if has_circular_checkbox(&low) {
                out.push(UiFinding {
                    severity: "P1",
                    rule: "ui-circular-checkbox",
                    file: rel.to_string(),
                    line: ln,
                    message: "Checkboxes must stay rectangular/squircle; circular `rounded-full`/`50%` signifies single-select radios.",
                });
            }
            if has_unlabeled_icon_button(&low) {
                out.push(UiFinding {
                    severity: "P1",
                    rule: "ui-icon-button-unlabeled",
                    file: rel.to_string(),
                    line: ln,
                    message: "Icon-only `<button>` missing `aria-label`/`aria-labelledby` (and tooltip).",
                });
            }
            if has_viewport_zoom_lock(&low) {
                out.push(UiFinding {
                    severity: "P1",
                    rule: "ui-no-zoom-disable",
                    file: rel.to_string(),
                    line: ln,
                    message: "Never disable browser zoom (`user-scalable=no`); size mobile `<input>` text `>= 16px` instead.",
                });
            }
            if has_paste_block_input(&low) {
                out.push(UiFinding {
                    severity: "P1",
                    rule: "ui-no-paste-block",
                    file: rel.to_string(),
                    line: ln,
                    message: "Never disable paste (`onPaste` `preventDefault`/`return false`) on `<input>` or `<textarea>`.",
                });
            }
        }
        if has_pure_black_bg_css(&low) || (is_markup && has_tw_bg_black(raw)) {
            out.push(UiFinding {
                severity: "P1",
                rule: "ui-pure-black-surface",
                file: rel.to_string(),
                line: ln,
                message: "Avoid `#000000` / `bg-black` dark surfaces (OLED scroll smearing); use brand-tinted dark tokens.",
            });
        }
        if has_scale_zero(&low) {
            out.push(UiFinding {
                severity: "P1",
                rule: "ui-scale-zero",
                file: rel.to_string(),
                line: ln,
                message: "Avoid `scale(0)` UI entries; start popovers/menus at `scale(0.95)` from trigger origin.",
            });
        }
        if is_style && extract_css_decl_values(&low, &["width"]).iter().any(|v| *v == "100vw" || v.starts_with("100vw ")) {
            out.push(UiFinding {
                severity: "P2",
                rule: "ui-100vw-overflow",
                file: rel.to_string(),
                line: ln,
                message: "Avoid `width: 100vw` (causes horizontal scrollbar overflow); use `100%` with `overflow-x: clip`.",
            });
        }
        if is_markup
            && !low.contains("aria-live")
            && !low.contains("role=\"status\"")
            && !low.contains("role='status'")
            && {
                let mut matched = false;
                let mut from = 0;
                while let Some(rel_s) = low[from..].find("<span") {
                    let s_pos = from + rel_s;
                    let tail = &low[s_pos..];
                    let Some(gt) = tail.find('>') else { break };
                    let open_tag = &tail[..=gt];
                    let after_span = if open_tag.ends_with("/>") {
                        from = s_pos + gt + 1;
                        &tail[gt + 1..]
                    } else if let Some(close_sp) = tail[gt + 1..].find("</span>") {
                        from = s_pos + gt + 1 + close_sp + "</span>".len();
                        &tail[gt + 1 + close_sp + "</span>".len()..]
                    } else {
                        break;
                    };
                    if !open_tag.contains("animate-pulse") {
                        continue;
                    }
                    let trimmed = after_span.trim_start();
                    for kw in ["live", "online", "synced"] {
                        if let Some(rest_kw) = trimmed.strip_prefix(kw) {
                            if !rest_kw.bytes().next().map(|b| b.is_ascii_alphanumeric() || b == b'_' || b == b'-').unwrap_or(false) {
                                matched = true;
                                break;
                            }
                        }
                    }
                    if matched {
                        break;
                    }
                }
                matched
            }
        {
            out.push(UiFinding {
                severity: "P2",
                rule: "ui-fake-live-pulse",
                file: rel.to_string(),
                line: ln,
                message: "Avoid unwired `animate-pulse` decorative LIVE/ONLINE/SYNCED status dots; bind to real `role=\"status\"` state.",
            });
        }
        if low.contains("box-shadow:") && low.contains("rgba(0, 0, 0, 0.") {
            out.push(UiFinding {
                severity: "P2",
                rule: "ui-heavy-rgba-shadow",
                file: rel.to_string(),
                line: ln,
                message: "Heavy generic black shadow; prefer tinted layered elevation tokens.",
            });
        }
        if is_markup && low.contains("<img") && !low.contains("alt=") {
            out.push(UiFinding {
                severity: "P1",
                rule: "ui-img-missing-alt",
                file: rel.to_string(),
                line: ln,
                message: "`<img>` tag missing `alt` attribute.",
            });
        }
        if is_style && has_heavy_blur_css(&low) {
            out.push(UiFinding {
                severity: "P1",
                rule: "ui-heavy-blur",
                file: rel.to_string(),
                line: ln,
                message: "Avoid heavy element `filter: blur(>=12px)` (GPU perf bomb); use compositor transform/opacity.",
            });
        }
        if !allow_cursor_none && (has_cursor_none_css(&low) || (is_markup && has_tw_cursor_none(raw))) {
            out.push(UiFinding {
                severity: "P1",
                rule: "ui-cursor-none",
                file: rel.to_string(),
                line: ln,
                message: "Never hide the native OS cursor (`cursor: none`); use a non-blocking follower instead.",
            });
        }
        if is_markup {
            if has_ai_slop_copy(&low) {
                out.push(UiFinding {
                    severity: "P1",
                    rule: "ui-ai-slop-copy",
                    file: rel.to_string(),
                    line: ln,
                    message: "Generic AI-slop copy phrase detected; replace with concrete domain-specific copy.",
                });
            }
            if !allow_gradient_text && has_gradient_text_slop(&low) {
                out.push(UiFinding {
                    severity: "P1",
                    rule: "ui-gradient-text-slop",
                    file: rel.to_string(),
                    line: ln,
                    message: "Avoid purple/indigo `bg-clip-text text-transparent` hero slop; use high-contrast solid display type.",
                });
            }
            if !allow_purple_glow && has_purple_slop_glow(&low) {
                out.push(UiFinding {
                    severity: "P2",
                    rule: "ui-purple-slop-glow",
                    file: rel.to_string(),
                    line: ln,
                    message: "Avoid decorative purple/indigo blur glow blobs; use intentional OKLCH surface depth.",
                });
            }
            if has_clickable_noninteractive_tag(&low) {
                out.push(UiFinding {
                    severity: "P1",
                    rule: "ui-clickable-div",
                    file: rel.to_string(),
                    line: ln,
                    message: "Clickable `<div>`/`<span>` without both `role` and `tabIndex`; use native `<button>` or `<a>`.",
                });
            }
        }
        if raw.contains("ScrollTrigger.killAll(") {
            out.push(UiFinding {
                severity: "P1",
                rule: "ui-scrolltrigger-killall",
                file: rel.to_string(),
                line: ln,
                message: "Never call `ScrollTrigger.killAll()` globally; scope triggers to `gsap.context()` and `ctx.revert()`.",
            });
        }
    }
    for nl in find_nonpassive_scroll_lines(&cleaned, &raw_low) {
        out.push(UiFinding {
            severity: "P1",
            rule: "ui-nonpassive-scroll",
            file: rel.to_string(),
            line: nl,
            message: "Attach scroll/wheel/touchmove listeners with `{ passive: true }` to avoid main-thread scroll blocking.",
        });
    }
    if is_style && has_keyframe_css_var(&low_full) {
        out.push(UiFinding {
            severity: "P1",
            rule: "ui-keyframe-css-var",
            file: rel.to_string(),
            line: 1,
            message: "Animating CSS custom properties inside `@keyframes` without `@property` triggers subtree style recalcs.",
        });
    }
    if is_style && low_full.matches("will-change:").count() > 5 {
        out.push(UiFinding {
            severity: "P2",
            rule: "ui-will-change-overuse",
            file: rel.to_string(),
            line: 1,
            message: "Excessive static `will-change` declarations (>5); promote layers only during active scrub.",
        });
    }
    if is_style && has_generic_inter_only_fonts(&low_full, &raw_low) {
        out.push(UiFinding {
            severity: "P1",
            rule: "ui-generic-inter-only",
            file: rel.to_string(),
            line: 1,
            message: "Stylesheet relies exclusively on generic/Inter/system fonts; pair a distinct display/body typeface.",
        });
    }
    if is_style && has_raw_hex_soup(&low_full) {
        out.push(UiFinding {
            severity: "P2",
            rule: "ui-raw-hex-soup",
            file: rel.to_string(),
            line: 1,
            message: "6+ raw hex colors without CSS custom properties or OKLCH tokens; define semantic role tokens.",
        });
    }
    if is_markup && count_uniform_fade_up_spam(&low_full) >= 4 {
        out.push(UiFinding {
            severity: "P2",
            rule: "ui-uniform-fade-up-spam",
            file: rel.to_string(),
            line: 1,
            message: "4+ repeated `initial={{ opacity: 0, y: ... }}` fade-ups; use one intentional motion verb.",
        });
    }

    if matches!(ext.as_str(), "css" | "scss") && cleaned.len() > 200 {
        if (low_full.contains("@keyframes") || low_full.contains("transition:"))
            && !low_full.contains("prefers-reduced-motion")
        {
            out.push(UiFinding {
                severity: "P1",
                rule: "ui-missing-reduced-motion",
                file: rel.to_string(),
                line: 1,
                message: "Animated stylesheet has no `@media (prefers-reduced-motion: reduce)` rule.",
            });
        }
        if (low_full.contains("button") || low_full.contains(":hover"))
            && !low_full.contains(":focus-visible")
        {
            out.push(UiFinding {
                severity: "P1",
                rule: "ui-missing-focus-visible",
                file: rel.to_string(),
                line: 1,
                message: "Interactive stylesheet missing `:focus-visible` ring.",
            });
        }
    }
    if is_style {
        let solid_borders = low_full.matches("px solid").count();
        if solid_borders >= 12 {
            out.push(UiFinding {
                severity: "P2",
                rule: "ui-border-budget",
                file: rel.to_string(),
                line: 1,
                message: "High solid-border count (>= 12); prefer spacing, ground shifts, or hairlines.",
            });
        }
    }

    if matches!(ext.as_str(), "html" | "htm") && low_full.contains("<html") {
        if !low_full.contains("lang=") {
            out.push(UiFinding {
                severity: "P1",
                rule: "ui-missing-lang",
                file: rel.to_string(),
                line: 1,
                message: "HTML document missing `lang` attribute on `<html>`.",
            });
        }
        if !low_full.contains("name=\"viewport\"") && !low_full.contains("name='viewport'") {
            out.push(UiFinding {
                severity: "P1",
                rule: "ui-missing-viewport",
                file: rel.to_string(),
                line: 1,
                message: "HTML document missing `<meta name=\"viewport\">`.",
            });
        }
    }
    out.extend(crate::ui_craft::scan(rel, &ext, &cleaned, &low_full, is_markup));
    out
}

pub fn run(args: &[String]) -> ExitCode {
    if let Some(code) = dmb_gate_base::util::gate_args("ui", args, "dmb gate ui [PATH] [--root DIR] [--fail-on-p1] [--browser-snippet] [--json]", &["--fail-on-p1", "--warn-only", "--browser-snippet", "--json"], &["--root"], 1, false, true) { return code; }
    let mut target = PathBuf::from(".");
    let mut fail_on_p1 = true;
    let mut as_json = false;

    let mut i = 0;
    while i < args.len() {
        match args[i].as_str() {
            "--root" if i + 1 < args.len() => {
                target = PathBuf::from(&args[i + 1]);
                i += 2;
            }
            s if s.starts_with("--root=") => {
                target = PathBuf::from(&s["--root=".len()..]);
                i += 1;
            }
            "--fail-on-p1" => {
                fail_on_p1 = true;
                i += 1;
            }
            "--warn-only" => {
                eprintln!("dmb-gate ui error: --warn-only is forbidden (UI gate fails closed on P0/P1).");
                return ExitCode::from(2);
            }
            "--browser-snippet" => {
                println!(
                    "(() => {{ const vw = window.innerWidth; const overflowX = Math.max(0, document.documentElement.scrollWidth - vw); \
                     const h1 = document.querySelector('h1'); const bodySize = parseFloat(getComputedStyle(document.body).fontSize) || 16; \
                     const h1Size = h1 ? parseFloat(getComputedStyle(h1).fontSize) : 0; \
                     return {{ viewport: `${{vw}}x${{window.innerHeight}}`, overflowX, bodySizePx: bodySize, h1SizePx: h1Size, h1ToBodyRatio: h1Size ? Number((h1Size / bodySize).toFixed(2)) : null }}; }})()"
                );
                return ExitCode::SUCCESS;
            }
            "--json" => {
                as_json = true;
                i += 1;
            }
            s if !s.starts_with("--") => {
                target = PathBuf::from(s);
                i += 1;
            }
            _ => i += 1,
        }
    }

    let root = dmb_core::paths::real_path(&target);
    let files = if root.is_file() {
        vec![root.clone()]
    } else {
        walk_files(&root, Some(UI_EXTS), SKIP_DIRS)
    };
    let base = if root.is_file() {
        root.parent().unwrap_or(&root).to_path_buf()
    } else {
        root.clone()
    };

    let per_file = parallel_map(&files, |p| {
        let rel = normalize_rel(&base, p);
        let Ok(txt) = fs::read_to_string(p) else {
            return Vec::new();
        };
        scan_ui(&rel, &txt)
    });
    let mut findings: Vec<UiFinding> = per_file.into_iter().flatten().collect();
    if root.is_dir() {
        findings.extend(crate::ui_craft::scan_project(&root));
    }
    findings.sort_by(|a, b| a.file.cmp(&b.file).then_with(|| a.line.cmp(&b.line)));

    let p0 = findings.iter().filter(|f| f.severity == "P0").count();
    let p1 = findings.iter().filter(|f| f.severity == "P1").count();
    let p2 = findings.iter().filter(|f| f.severity == "P2").count();

    if as_json {
        let items: Vec<String> = findings
            .iter()
            .map(|f| {
                format!(
                    "{{\"severity\":{},\"rule\":{},\"file\":{},\"line\":{},\"message\":{}}}",
                    json_escape(f.severity),
                    json_escape(f.rule),
                    json_escape(&f.file),
                    f.line,
                    json_escape(f.message)
                )
            })
            .collect();
        println!(
            "{{\"engine\":\"rust-parallel\",\"files\":{},\"ok\":{},\"counts\":{{\"P0\":{},\"P1\":{},\"P2\":{}}},\"findings\":[{}]}}",
            files.len(),
            p0 == 0 && (!fail_on_p1 || p1 == 0),
            p0,
            p1,
            p2,
            items.join(",")
        );
    } else {
        println!(
            "dmb-gate ui: scanned {} files — P0:{} P1:{} P2:{}",
            files.len(),
            p0,
            p1,
            p2
        );
        for f in &findings {
            println!("  {}:{} [{}:{}] {}", f.file, f.line, f.severity, f.rule, f.message);
        }
    }

    if p0 > 0 || (fail_on_p1 && p1 > 0) {
        ExitCode::from(1)
    } else {
        ExitCode::SUCCESS
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn detects_all_10_awwwards_ai_slop_and_animation_perf_rules() {
        let tsx = r#"export function Hero() {
  window.addEventListener("scroll", onScroll);
  ScrollTrigger.killAll();
  return (
    <section className="cursor-none">
      <div className="bg-purple-500 blur-3xl" />
      <h1 className="bg-clip-text text-transparent from-indigo-500 to-purple-500">
        Elevate your workflow with a seamless experience
      </h1>
      <div onClick={openModal}>Launch</div>
    </section>
  );
}"#;
        let rules: Vec<&str> = scan_ui("Hero.tsx", tsx).into_iter().map(|f| f.rule).collect();
        for expected in [
            "ui-ai-slop-copy",
            "ui-gradient-text-slop",
            "ui-purple-slop-glow",
            "ui-cursor-none",
            "ui-clickable-div",
            "ui-nonpassive-scroll",
            "ui-scrolltrigger-killall",
        ] {
            assert!(rules.contains(&expected), "missing {expected} in {rules:?}");
        }

        let css = r#"body { cursor: none; }
.orb { filter: blur(24px); }
.a { will-change: transform; } .b { will-change: transform; }
.c { will-change: transform; } .d { will-change: transform; }
.e { will-change: transform; } .f { will-change: transform; }
@keyframes shift { from { --glow: 0; } to { --glow: 1; } }
:focus-visible { outline: 2px solid var(--accent); }
@media (prefers-reduced-motion: reduce) { .orb { animation: none; } }"#;
        let css_rules: Vec<&str> = scan_ui("slop.css", css).into_iter().map(|f| f.rule).collect();
        for expected in [
            "ui-cursor-none",
            "ui-heavy-blur",
            "ui-keyframe-css-var",
            "ui-will-change-overuse",
        ] {
            assert!(css_rules.contains(&expected), "missing {expected} in {css_rules:?}");
        }
    }

    #[test]
    fn allows_valid_frosted_backdrop_passive_scroll_property_keyframes_and_waivers() {
        let clean_tsx = r#"/* design-ok: gradient-text */
export function Header() {
  window.addEventListener("scroll", onScroll, { passive: true });
  return (
    <header>
      <h1 className="bg-clip-text text-transparent from-indigo-500 to-purple-500">Studio Archive</h1>
      <div role="button" tabIndex={0} onClick={openNav}>Menu</div>
    </header>
  );
}"#;
        assert!(scan_ui("Header.tsx", clean_tsx).is_empty());

        let clean_css = r#"@property --p { syntax: "<number>"; inherits: false; initial-value: 0; }
.frosted { backdrop-filter: blur(16px) saturate(1.5); filter: blur(4px); }
@keyframes prog { from { --p: 0; } to { --p: 1; } }
:focus-visible { outline: 2px solid var(--accent); }
@media (prefers-reduced-motion: reduce) { .frosted { animation: none; } }"#;
        assert!(scan_ui("clean.css", clean_css).is_empty());
    }

    #[test]
    fn detects_structural_ai_template_rules() {
        let css = r#"body { font-family: "Inter", system-ui, sans-serif; color: #111111; background: #f8fafc; }
.a { color: #1e293b; background: #e2e8f0; border-color: #cbd5e1; }
.b { color: #6366f1; }
:focus-visible { outline: 2px solid #6366f1; }"#;
        let rules: Vec<&str> = scan_ui("template.css", css).into_iter().map(|f| f.rule).collect();
        assert!(rules.contains(&"ui-generic-inter-only"), "missing ui-generic-inter-only in {rules:?}");
        assert!(rules.contains(&"ui-raw-hex-soup"), "missing ui-raw-hex-soup in {rules:?}");

        let tsx = "<motion.div initial={{ opacity: 0, y: 20 }}>a</motion.div>\n".repeat(4);
        let tsx_rules: Vec<&str> = scan_ui("Cards.tsx", &tsx).into_iter().map(|f| f.rule).collect();
        assert!(tsx_rules.contains(&"ui-uniform-fade-up-spam"), "missing ui-uniform-fade-up-spam in {tsx_rules:?}");
    }

    #[test]
    fn rejects_warn_only_and_enforces_border_budget_and_browser_snippet() {
        assert_eq!(run(&["--warn-only".into()]), ExitCode::from(2));
        assert_eq!(run(&["--browser-snippet".into()]), ExitCode::SUCCESS);
        let borders = ".c { border: 1px solid #ccc; }\n".repeat(12);
        let rules: Vec<&str> = scan_ui("soup.css", &borders).into_iter().map(|f| f.rule).collect();
        assert!(rules.contains(&"ui-border-budget"), "missing ui-border-budget in {rules:?}");
    }

    #[test]
    fn string_literal_url_with_slash_star_does_not_blind_ui_scanner() {
        let tsx = concat!(
            "const a = \"https://example.com/*\";\n",
            "const b = 'https://example.com/*';\n",
            "const c = `https://example.com/*`;\n",
            "const d = \"escaped \\\" quote https://example.com/*\";\n",
            "/* real comment: cursor-none */\n",
            "export function Page() { return <section className=\"cursor-none\">Don't hide</section>; }\n",
        );
        let findings = scan_ui("Page.tsx", tsx);
        let cursor_lines: Vec<usize> = findings
            .iter()
            .filter(|f| f.rule == "ui-cursor-none")
            .map(|f| f.line)
            .collect();
        assert_eq!(cursor_lines, vec![6], "string-embedded `/*` must not blind line 6: {findings:?}");
    }

    #[test]
    fn ui_ease_in_ignores_substrings_and_ease_in_out_while_flagging_css_and_tailwind() {
        let safe = concat!(
            "<button className=\"increase-indent release-info ease-in-out\">Ok</button>\n",
            ".box { transition: opacity 200ms ease-in-out; }\n",
        );
        assert!(
            !scan_ui("Safe.tsx", safe).iter().any(|f| f.rule == "ui-ease-in"),
            "increase-indent / release-info / ease-in-out must not trigger ui-ease-in"
        );

        let bad = concat!(
            ".a { transition: opacity 200ms ease-in; }\n",
            "<div className=\"transition ease-in duration-150\">hi</div>\n",
            "<div class=\"hover:ease-in\">hover</div>\n",
        );
        let lines: Vec<usize> = scan_ui("Bad.tsx", bad)
            .into_iter()
            .filter(|f| f.rule == "ui-ease-in")
            .map(|f| f.line)
            .collect();
        assert_eq!(lines, vec![1, 2, 3]);
    }
}
