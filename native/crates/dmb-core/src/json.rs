use serde::de::DeserializeOwned;
use serde::Serialize;
use serde_json::Value;

pub fn parse_json_unbounded<T: DeserializeOwned>(input: &str) -> Result<T, serde_json::Error> {
    let mut de = serde_json::Deserializer::from_str(input);
    de.disable_recursion_limit();
    let de = serde_stacker_free(&mut de);
    T::deserialize(de)
}

fn serde_stacker_free<'a, 'de>(
    de: &'a mut serde_json::Deserializer<serde_json::de::StrRead<'de>>,
) -> &'a mut serde_json::Deserializer<serde_json::de::StrRead<'de>> {
    de
}

pub fn parse_value(input: &str) -> Option<Value> {
    let trimmed = input.trim();
    if trimmed.is_empty() {
        return None;
    }
    parse_json_unbounded::<Value>(trimmed).ok()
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

    #[test]
    fn parses_deeply_nested_json_past_128_depth() {
        let depth = 160;
        let mut s = String::new();
        for _ in 0..depth {
            s.push_str("{\"a\":");
        }
        s.push('1');
        for _ in 0..depth {
            s.push('}');
        }
        let val: Value = parse_json_unbounded(&s).expect("unbounded json parse");
        assert!(val.is_object());
    }
}
