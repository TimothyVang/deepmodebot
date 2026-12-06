use serde::de::{DeserializeOwned, Error as DeError};
use serde::Serialize;
use serde_json::Value;

pub const MAX_JSON_DEPTH: usize = 256;

/// Iterative O(N) JSON nesting-depth pre-scan.
/// Guarantees bounded recursion before handing untrusted JSON to `serde_json`.
pub fn check_json_depth(input: &str, max_depth: usize) -> Result<(), serde_json::Error> {
    let mut depth = 0usize;
    let mut in_string = false;
    let mut escaped = false;
    for b in input.bytes() {
        if in_string {
            if escaped {
                escaped = false;
            } else if b == b'\\' {
                escaped = true;
            } else if b == b'"' {
                in_string = false;
            }
            continue;
        }
        match b {
            b'"' => in_string = true,
            b'{' | b'[' => {
                depth += 1;
                if depth > max_depth {
                    return Err(serde_json::Error::custom(format!(
                        "json nesting depth exceeds limit ({max_depth})"
                    )));
                }
            }
            b'}' | b']' => {
                depth = depth.saturating_sub(1);
            }
            _ => {}
        }
    }
    Ok(())
}

pub fn parse_json_bounded<T: DeserializeOwned>(
    input: &str,
    max_depth: usize,
) -> Result<T, serde_json::Error> {
    let limit = max_depth.min(MAX_JSON_DEPTH);
    check_json_depth(input, limit)?;
    let mut de = serde_json::Deserializer::from_str(input);
    if limit > 128 {
        // Safe: `check_json_depth` above already verified nesting <= `limit` <= 256.
        de.disable_recursion_limit();
    }
    let val = T::deserialize(&mut de)?;
    de.end()?;
    Ok(val)
}

pub fn parse_json_unbounded<T: DeserializeOwned>(input: &str) -> Result<T, serde_json::Error> {
    parse_json_bounded(input, MAX_JSON_DEPTH)
}

pub fn parse_value(input: &str) -> Option<Value> {
    let trimmed = input.trim();
    if trimmed.is_empty() {
        return None;
    }
    parse_json_bounded::<Value>(trimmed, MAX_JSON_DEPTH).ok()
}

pub fn to_pretty<T: Serialize>(v: &T) -> String {
    serde_json::to_string_pretty(v).unwrap_or_else(|_| "{}".to_string())
}

pub fn to_compact<T: Serialize>(v: &T) -> String {
    serde_json::to_string(v).unwrap_or_else(|_| "{}".to_string())
}

#[cfg(test)]
mod tests {
    use super::*;

    fn nested_objects(depth: usize) -> String {
        let mut s = String::with_capacity(depth * 6 + 1);
        for _ in 0..depth {
            s.push_str("{\"a\":");
        }
        s.push('1');
        for _ in 0..depth {
            s.push('}');
        }
        s
    }

    #[test]
    fn parses_deeply_nested_json_past_128_depth() {
        let ok_json = nested_objects(200);
        let val: Value = parse_json_unbounded(&ok_json).expect("depth 200 should parse");
        assert!(val.is_object());

        let too_deep = nested_objects(500);
        let err = parse_json_unbounded::<Value>(&too_deep)
            .expect_err("depth 500 must fail cleanly without stack overflow");
        assert!(
            err.to_string().contains("json nesting depth exceeds limit (256)"),
            "unexpected error: {err}"
        );
        assert!(parse_value(&too_deep).is_none());
    }

    #[test]
    fn depth_scanner_ignores_braces_inside_strings_and_rejects_extreme_depth() {
        let lots_of_braces_in_str = format!("{{\"s\":\"{}\"}}", "{[".repeat(400));
        let val = parse_value(&lots_of_braces_in_str).expect("braces in string are not nesting");
        assert!(val.is_object());

        let escaped_quote = format!("{{\"s\":\"foo\\\\\\\"{}\"}}", "{".repeat(400));
        assert!(parse_value(&escaped_quote).is_some());

        let hostile = nested_objects(10_000);
        let err = parse_json_unbounded::<Value>(&hostile).expect_err("10k nesting must error");
        assert!(err.to_string().contains("256"));
    }
}
