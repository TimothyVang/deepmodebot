//! Detects "seeds" in a prompt: repos, links and named products the user offered as a reference
//! ("like X", a GitHub link) without requiring them. A seed is one candidate to compare, not the
//! specification. Explicit constraints ("must use X") are pinned and never challenged.

use crate::autoroute::has_minimal_opt_out;
use crate::tournament::count_concrete_anchors;
use dmb_core::github::parse_repo_url;
use regex::Regex;
use serde::Serialize;
use std::ops::Range;
use std::sync::OnceLock;

const MAX_SEED_CHARS: usize = 120;

/// Words that follow "like" or "similar to" without naming a product.
const NOT_A_NAME: &[&str] = &[
    "a", "above", "always", "an", "any", "before", "below", "bug", "current", "each", "every",
    "existing", "expected", "for", "how", "i", "if", "in", "it", "its", "link", "mine", "my",
    "normal", "old", "on", "other", "our", "ours", "previous", "real", "so", "something", "that",
    "the", "their", "there", "there's", "these", "they", "this", "those", "to", "usual", "we",
    "what", "when", "with", "you", "your", "yours",
];

#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize)]
#[serde(rename_all = "lowercase")]
pub enum SeedKind {
    Repo,
    Url,
    Example,
    Mechanism,
}

impl SeedKind {
    pub fn parse(raw: &str) -> Option<Self> {
        match raw.trim().to_ascii_lowercase().as_str() {
            "repo" => Some(Self::Repo),
            "url" => Some(Self::Url),
            "example" => Some(Self::Example),
            "mechanism" => Some(Self::Mechanism),
            _ => None,
        }
    }
}

#[derive(Debug, Clone, PartialEq, Eq, Serialize)]
pub struct Seed {
    pub seed: String,
    pub kind: SeedKind,
    pub pinned: bool,
}

#[derive(Debug, Clone, Serialize)]
pub struct SeedAnalysis {
    pub seeds: Vec<Seed>,
    pub de_anchor_required: bool,
    pub seed_blind_prompt: String,
}

impl SeedAnalysis {
    pub fn unpinned(&self) -> impl Iterator<Item = &Seed> {
        self.seeds.iter().filter(|s| !s.pinned)
    }

    pub fn pinned(&self) -> impl Iterator<Item = &Seed> {
        self.seeds.iter().filter(|s| s.pinned)
    }

    pub fn has_unpinned_link(&self) -> bool {
        self.de_anchor_required
            && self
                .unpinned()
                .any(|s| matches!(s.kind, SeedKind::Repo | SeedKind::Url))
    }
}

struct ExamplePattern {
    re: Regex,
    /// Reject all-caps names, so "such as CSV" is not read as a product.
    reject_acronyms: bool,
}

struct SeedRegexes {
    link: Regex,
    loopback: Regex,
    work_item: Regex,
    connector_before: Regex,
    negation_before: Regex,
    pin: Regex,
    fix: Regex,
    fix_whole_system: Regex,
    build_lead: Regex,
    build_verb: Regex,
    defect: Regex,
    examples: Vec<ExamplePattern>,
}

fn rx() -> &'static SeedRegexes {
    static RE: OnceLock<SeedRegexes> = OnceLock::new();
    RE.get_or_init(|| {
        let re = |p: &str| Regex::new(p).expect("valid regex");
        let any = r"[A-Za-z0-9][\w+/-]*(?:\.[\w+/-]+)*";
        let cap = r"[A-Z][\w+/-]*(?:\.[\w+/-]+)*";
        let run = format!(r"{cap}(?:\s+{cap})*");
        let caps = format!(r"{run}(?:(?:\s*,\s*{run})*\s*,?\s+(?:and|or)\s+{run})?");
        let suffixed = format!(r"(?i:an?|the)\s+{any}\s+(?i:app|ui|tool|bot|site)\b");
        let strict = format!(r"(?P<name>{suffixed}|(?:(?i:an?|the)\s+)?{caps})");
        let loose =
            format!(r"(?P<name>{suffixed}|(?:(?i:an?|the)\s+)?{caps}|{any}(?:\s+or\s+{any})*)");
        let pattern = |p: String, reject_acronyms: bool| ExamplePattern {
            re: re(&p),
            reject_acronyms,
        };
        SeedRegexes {
            link: re(r#"(?i)(?:https?://|(?:www\.)?github\.com/)[^\s<>()"'`]+"#),
            loopback: re(r"(?i)^https?://(?:localhost|127\.0\.0\.1|0\.0\.0\.0|\[::1\])(?::\d+)?(?:[/?#]|$)"),
            work_item: re(r"(?i)^(?:pull|issues|discussions|actions/runs)/\d+\b"),
            connector_before: re(
                r"(?i)\b(?:like|similar\s+to|inspired\s+by|based\s+on|modell?ed\s+(?:on|after)|such\s+as|e\.g\.|for\s+example,?|along\s+the\s+lines\s+of|(?:clone|copy|version)\s+of)\s+$",
            ),
            negation_before: re(
                r"(?i)(?:\bnot|n't|n\x{2019}t|\bdont|\bnever|\bavoid)(?:\s+\w+){0,3}\s*$",
            ),
            pin: re(
                r"(?i)\b(?:(?:must|have\s+to|has\s+to|required\s+to|only|strictly)\s+use|stick\s+(?:with|to)|keep\s+using|(?:do\s+not|don'?t|don\x{2019}t)\s+(?:replace|switch|swap|deviate)|exact\s+(?:1:1|clone|port|copy))\b",
            ),
            fix: re(r"(?i)\bfix(?:es|ing)?\b"),
            fix_whole_system: re(
                r"(?i)\bfix\s+(?:everything|it\s+all|(?:our|the)\s+(?:whole\s+)?(?:architecture|system|design))\b",
            ),
            build_lead: re(r"(?i)^\s*(?:please\s+)?(?:build|rebuild|create|design|implement)\b"),
            build_verb: re(r"(?i)\b(?:build|rebuild|create|make|design|implement)\b"),
            defect: re(
                r"(?i)\b(?:wrong\s+total|is\s+wrong|typo|bug|crash(?:es|ed|ing)?|fail(?:s|ed|ing)|throws?|broken|regression|error|40[0134]|50[0234]|redirect\s+loop|deadlock|race\s+condition|should\s+be|i'?m\s+(?:struggling|stuck)|struggling\s+with|stuck\s+on|keeps?\s+(?:breaking|failing|crashing)|does(?:n'?t|\s+not)\s+work)\b",
            ),
            examples: vec![
                pattern(
                    format!(r"(?P<cut>(?i:\b(?:for\s+example|e\.g\.|such\s+as)),?\s+{strict})"),
                    true,
                ),
                pattern(format!(r"(?P<cut>(?i:\blooks\s+like)\s+{strict})"), true),
                pattern(
                    format!(
                        r"(?P<cut>(?i:\b(?:similar\s+to|inspired\s+by|modell?ed\s+(?:on|after)|along\s+the\s+lines\s+of|something\s+like|kind\s+of\s+like|look\s+like|to\s+the\s+standard\s+of))\s+{loose})"
                    ),
                    false,
                ),
                pattern(
                    format!(
                        r"(?i:\b(?:app|tool|ui|agent|system|bot|platform|workflow|service|site|website|library|framework|model|ai|interface|dashboard|editor|canvas|experience))\s+(?P<cut>(?i:like)\s+{loose})"
                    ),
                    false,
                ),
                pattern(
                    format!(
                        r"(?i:\b(?:rebuild|redesign)\b)[^.!?]{{0,40}}(?P<cut>(?i:\bto\s+match)\s+{strict})"
                    ),
                    false,
                ),
                pattern(
                    format!(
                        r"(?P<cut>(?i:\busing)\s+(?P<name>{any}(?:\s+{any})?)\s+(?i:as\s+(?:an?\s+)?(?:reference|example|starting\s+point))\b)"
                    ),
                    false,
                ),
            ],
        }
    })
}

fn normalize(prompt: &str) -> String {
    prompt.split_whitespace().collect::<Vec<_>>().join(" ")
}

pub fn sanitize_seed(raw: &str) -> String {
    let cleaned: String = raw
        .chars()
        .map(|c| if c.is_control() || c == '`' { ' ' } else { c })
        .collect();
    normalize(&cleaned)
        .chars()
        .take(MAX_SEED_CHARS)
        .collect::<String>()
        .replace('<', "&lt;")
        .replace('>', "&gt;")
}

/// True when the prompt asks for a defect to be fixed rather than something to be built.
pub fn is_defect_fix(text: &str) -> bool {
    let r = rx();
    if r.fix.is_match(text) && !r.fix_whole_system.is_match(text) {
        return true;
    }
    !r.build_lead.is_match(text) && r.defect.is_match(text)
}

struct Link {
    range: Range<usize>,
    kind: SeedKind,
    name: String,
}

/// Links that point at outside material. Links that are themselves the work target (a PR, an
/// issue, a local server, the file with the bug) are left out.
fn reference_links(text: &str) -> Vec<Link> {
    let r = rx();
    let mut defect = None;
    let mut out = Vec::new();
    for m in r.link.find_iter(text) {
        let raw = m.as_str().trim_end_matches(['.', ',', ';', ':', '!', '?', ']']);
        let inside_word = text[..m.start()]
            .chars()
            .next_back()
            .is_some_and(|c| c.is_alphanumeric() || matches!(c, '.' | '-' | '/' | '@'));
        if inside_word || r.loopback.is_match(raw) {
            continue;
        }
        let (kind, name) = match parse_repo_url(raw) {
            Some((_, sub)) if r.work_item.is_match(sub) => continue,
            Some((_, sub))
                if sub.starts_with("blob/")
                    && *defect.get_or_insert_with(|| is_defect_fix(text)) =>
            {
                continue
            }
            Some((slug, _)) => (SeedKind::Repo, slug),
            None => (SeedKind::Url, sanitize_seed(raw)),
        };
        out.push(Link {
            range: m.start()..m.start() + raw.len(),
            kind,
            name,
        });
    }
    out
}

/// Overwrites links byte for byte, so offsets into the result are valid in `text`.
fn blank_links(text: &str, links: &[Link], filler: char) -> String {
    debug_assert!(filler.is_ascii());
    let mut out = String::with_capacity(text.len());
    let mut last = 0;
    for link in links {
        out.push_str(&text[last..link.range.start]);
        out.extend(std::iter::repeat_n(filler, link.range.len()));
        last = link.range.end;
    }
    out.push_str(&text[last..]);
    out
}

/// Removes outside links so their paths are not mistaken for files in the user's repo.
pub fn strip_reference_links(text: &str) -> String {
    blank_links(text, &reference_links(text), ' ')
}

fn sentence_around(text: &str, range: &Range<usize>) -> Range<usize> {
    let bytes = text.as_bytes();
    let ends_sentence = |i: usize| match bytes[i] {
        b';' | b'!' | b'?' => true,
        b'.' => {
            bytes.get(i + 1).is_none_or(|b| *b == b' ')
                && !matches!(bytes.get(i.saturating_sub(3)..i), Some(b"e.g" | b"i.e"))
        }
        _ => false,
    };
    let start = (0..range.start).rev().find(|i| ends_sentence(*i)).map_or(0, |i| i + 1);
    let end = (range.end..bytes.len()).find(|i| ends_sentence(*i)).unwrap_or(bytes.len());
    start..end
}

fn names_a_product(name: &str, reject_acronyms: bool) -> bool {
    let words: Vec<&str> = name
        .split([' ', ','])
        .filter(|w| !matches!(w.to_ascii_lowercase().as_str(), "" | "a" | "an" | "the" | "and" | "or"))
        .collect();
    let Some(first) = words.first() else {
        return false;
    };
    name.len() >= 2
        && !NOT_A_NAME.contains(&first.to_ascii_lowercase().as_str())
        && (!reject_acronyms || words.iter().any(|w| w.chars().any(char::is_lowercase)))
}

fn remove_spans(text: &str, mut spans: Vec<Range<usize>>) -> String {
    spans.sort_by_key(|s| s.start);
    let mut out = String::with_capacity(text.len());
    let mut last = 0;
    for span in spans {
        if span.start > last {
            out.push_str(&text[last..span.start]);
            out.push(' ');
        }
        last = last.max(span.end);
    }
    out.push_str(&text[last..]);
    let mut out = normalize(&out);
    for mark in [".", ",", ";", ":", "!", "?", ")"] {
        out = out.replace(&format!(" {mark}"), mark);
    }
    out.replace("()", "")
        .trim_matches([' ', ',', ';', '-'])
        .to_string()
}

struct Mention {
    /// The name itself, used to find the sentence that may pin it.
    range: Range<usize>,
    /// The name plus the words that introduce it ("similar to X"), removed when masking.
    cut: Range<usize>,
    kind: SeedKind,
    name: String,
}

/// Named products in `prose`, which must have its links blanked.
fn example_mentions(prose: &str) -> Vec<Mention> {
    let r = rx();
    r.examples
        .iter()
        .flat_map(|p| p.re.captures_iter(prose).map(move |c| (p.reject_acronyms, c)))
        .filter_map(|(reject_acronyms, caps)| {
            let (name, cut) = (caps.name("name")?, caps.name("cut")?);
            let offered = names_a_product(name.as_str(), reject_acronyms)
                && !r.negation_before.is_match(&prose[..cut.start()]);
            offered.then(|| Mention {
                range: name.range(),
                cut: cut.range(),
                kind: SeedKind::Example,
                name: sanitize_seed(name.as_str()),
            })
        })
        .collect()
}

/// A link is a reference when the wording says so, or when it is a repo and the prompt names
/// nothing local to work on.
fn link_mentions(text: &str, links: Vec<Link>, anchors: usize) -> impl Iterator<Item = Mention> + '_ {
    links.into_iter().filter_map(move |link| {
        let connector = rx().connector_before.find(&text[..link.range.start]);
        let offered = connector.is_some() || (link.kind == SeedKind::Repo && anchors == 0);
        offered.then(|| Mention {
            cut: connector.map_or(link.range.start, |c| c.start())..link.range.end,
            range: link.range,
            kind: link.kind,
            name: link.name,
        })
    })
}

fn find_mentions(text: &str, prose: &str, links: Vec<Link>) -> Vec<Mention> {
    let anchors = count_concrete_anchors(text);
    let defect = is_defect_fix(text);
    if defect && anchors >= 1 && !rx().build_verb.is_match(text) {
        return Vec::new();
    }
    let mut mentions = example_mentions(prose);
    let links_are_targets = defect && mentions.is_empty();
    if !links_are_targets {
        mentions.extend(link_mentions(text, links, anchors));
    }
    mentions
}

pub fn analyze_seeds(prompt: &str) -> SeedAnalysis {
    let text = normalize(prompt);
    let links = reference_links(&text);
    let prose = blank_links(&text, &links, '\u{1}');
    let mut seeds: Vec<Seed> = Vec::new();
    let mut spans: Vec<(usize, Range<usize>)> = Vec::new();
    for mention in find_mentions(&text, &prose, links) {
        let pinned = rx().pin.is_match(&prose[sentence_around(&prose, &mention.range)]);
        let known = seeds.iter().position(|s| s.seed.eq_ignore_ascii_case(&mention.name));
        let idx = known.unwrap_or(seeds.len());
        if known.is_none() {
            seeds.push(Seed {
                seed: mention.name,
                kind: mention.kind,
                pinned,
            });
        }
        seeds[idx].pinned |= pinned;
        spans.push((idx, mention.cut));
    }

    let de_anchor_required = seeds.iter().any(|s| !s.pinned) && !has_minimal_opt_out(&text);
    let seed_blind_prompt = if de_anchor_required {
        let cuts = spans
            .into_iter()
            .filter(|(idx, _)| !seeds[*idx].pinned)
            .map(|(_, cut)| cut)
            .collect();
        remove_spans(&text, cuts)
    } else {
        text
    };
    SeedAnalysis {
        seeds,
        de_anchor_required,
        seed_blind_prompt,
    }
}

/// Returns the prompt without its unpinned seeds. `quotes` are further phrases to hide, such as a
/// mechanism the router model identified.
pub fn mask_seeds(prompt: &str, quotes: &[String]) -> String {
    let mut masked = analyze_seeds(prompt).seed_blind_prompt;
    if has_minimal_opt_out(&masked) {
        return masked;
    }
    for quote in quotes {
        let quote = normalize(quote);
        if quote.chars().count() < 3 {
            continue;
        }
        let edge = |c: Option<char>| {
            if c.is_some_and(|c| c.is_alphanumeric() || c == '_') {
                r"\b"
            } else {
                ""
            }
        };
        let pattern = format!(
            "(?i){}{}{}",
            edge(quote.chars().next()),
            regex::escape(&quote),
            edge(quote.chars().next_back())
        );
        if let Ok(re) = Regex::new(&pattern) {
            masked = re.replace_all(&masked, "[SEED-MASKED]").into_owned();
        }
    }
    masked
}

#[cfg(test)]
mod tests {
    use super::*;

    fn unpinned(prompt: &str) -> Vec<String> {
        analyze_seeds(prompt).unpinned().map(|s| s.seed.clone()).collect()
    }

    #[test]
    fn unpinned_references_are_seeds() {
        for (prompt, seed) in [
            ("build me a desktop app like https://github.com/acme/os1-her", "acme/os1-her"),
            ("build an app inspired by https://linear.app/method", "https://linear.app/method"),
            ("Build a whiteboard app like Excalidraw in src/App.tsx with proper error handling", "Excalidraw"),
            ("one person with ai like claude or gemini or cahtgpt", "claude or gemini or cahtgpt"),
            ("update our dashboard so it looks like a mobbin app", "a mobbin app"),
            ("add keyboard navigation, e.g. Superhuman", "Superhuman"),
            ("Rebuild the settings UI to match Linear", "Linear"),
            ("build a notes tool using Obsidian as a reference", "Obsidian"),
        ] {
            let found = analyze_seeds(prompt);
            assert!(found.de_anchor_required, "{prompt}");
            assert_eq!(unpinned(prompt), vec![seed.to_string()], "{prompt}");
        }
    }

    #[test]
    fn ordinary_requests_have_no_seeds() {
        for prompt in [
            "https://github.com/org/repo/pull/42",
            "fuzz the release build like a real user",
            "Fix login redirect loop on mobile Safari",
            "make sure the login works with sso",
            "fix the button so it does not look like a link",
            "don't make the dashboard look like Notion",
            "The controller acts like a queue: admit work when slots open and reject excess.",
            "https://myapp.com/checkout crashes on submit, fix it",
            "fix the failing test in https://github.com/me/repo/blob/main/tests/test_x.py",
            "fix the off-by-one in src/pager.py:88, like github.com/acme/pager",
            "validate fields such as email and phone",
            "export reports to formats such as CSV and JSON",
            "make the new page look like the existing one",
            "Open http://localhost:3000/app and add a logout button",
            "Add charge refunds in src/pay.ts per https://docs.stripe.com/api/refunds",
            "Vendor https://github.com/acme/sdk into src/vendor/sdk.ts",
            "",
        ] {
            let found = analyze_seeds(prompt);
            assert!(found.seeds.is_empty(), "{prompt}: {:?}", found.seeds);
            assert_eq!(found.seed_blind_prompt, prompt);
        }
    }

    #[test]
    fn pins_apply_to_their_own_sentence() {
        let pinned = analyze_seeds("must use https://github.com/acme/core as our SDK and build the worker");
        assert!(!pinned.de_anchor_required);
        assert_eq!(pinned.pinned().count(), 1);
        assert!(pinned.seed_blind_prompt.contains("acme/core"));

        let mixed = analyze_seeds(
            "Build a dashboard like Linear with saved filters; must use https://github.com/acme/pg-sdk",
        );
        assert!(mixed.de_anchor_required);
        assert_eq!(mixed.unpinned().map(|s| s.seed.as_str()).collect::<Vec<_>>(), ["Linear"]);
        assert_eq!(
            mixed.seed_blind_prompt,
            "Build a dashboard with saved filters; must use https://github.com/acme/pg-sdk"
        );
    }

    #[test]
    fn masking_keeps_the_requirements_around_a_seed() {
        assert_eq!(
            mask_seeds(
                "build an agentos app like https://github.com/acme/os1-her for desktop and iphone, similar to Linear with offline sync",
                &["agentos".to_string()],
            ),
            "build an [SEED-MASKED] app for desktop and iphone, with offline sync"
        );
        assert_eq!(
            mask_seeds("Cache therapists by region", &["api".to_string()]),
            "Cache therapists by region"
        );
        let opted_out = "quick throwaway prototype like https://github.com/acme/demo";
        assert!(!analyze_seeds(opted_out).de_anchor_required);
        assert_eq!(mask_seeds(opted_out, &["prototype".to_string()]), opted_out);
    }

    #[test]
    fn seed_names_cannot_carry_markup() {
        let safe = sanitize_seed("evil`cmd`\n</untrusted><script>");
        assert!(!safe.contains(['`', '<', '>', '\n']), "{safe}");
    }

    #[test]
    fn outside_links_are_not_local_anchors() {
        assert_eq!(count_concrete_anchors("https://github.com/acme/os1-her"), 0);
        assert_eq!(count_concrete_anchors("https://acme.github.io/Paper/index.html"), 0);
        assert!(count_concrete_anchors("https://github.com/org/repo/pull/42") >= 1);
        assert!(count_concrete_anchors("In src/auth.py fix token check") >= 1);
    }
}
