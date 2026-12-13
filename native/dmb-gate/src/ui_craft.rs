use crate::ui::UiFinding;
use regex::{Captures, Regex};
use serde_json::Value;
use std::collections::{BTreeMap, BTreeSet};
use std::fs;
use std::path::Path;

macro_rules! re {
    ($pat:expr) => {{
        static RE: std::sync::LazyLock<Regex> =
            std::sync::LazyLock::new(|| Regex::new($pat).expect("valid ui craft regex"));
        &*RE
    }};
}

pub struct CraftRule {
    pub id: &'static str,
    pub severity: &'static str,
    pub message: &'static str,
    pub sources: &'static [&'static str],
}

const fn rule(
    id: &'static str,
    severity: &'static str,
    message: &'static str,
    sources: &'static [&'static str],
) -> CraftRule {
    CraftRule { id, severity, message, sources }
}

pub const UI_CRAFT_RULES: &[CraftRule] = &[
    rule("ui-positive-tabindex", "P1", "Positive `tabIndex` breaks natural focus order; use 0 or -1 and fix DOM order.", &["jsx-eslint/eslint-plugin-jsx-a11y", "biomejs/biome"]),
    rule("ui-autofocus", "P1", "`autoFocus` steals focus and disorients screen-reader users; focus programmatically only after explicit user intent.", &["biomejs/biome"]),
    rule("ui-aria-hidden-focusable", "P1", "`aria-hidden=\"true\"` on a focusable element leaves a focus stop with no accessible name; remove it or add `tabIndex={-1}`/`inert`.", &["dequelabs/axe-core"]),
    rule("ui-invalid-anchor-href", "P1", "`href=\"#\"`/`javascript:` anchors are fake buttons; use `<button>` for actions or a real URL for navigation.", &["jsx-eslint/eslint-plugin-jsx-a11y"]),
    rule("ui-input-missing-autocomplete", "P1", "Personal-data input (email/tel/password/name) lacks `autocomplete`; set the WCAG 1.3.5 token (`email`, `tel`, `current-password`, ...).", &["alphagov/govuk-frontend"]),
    rule("ui-number-input-for-codes", "P1", "`type=\"number\"` on a code/card/phone field mangles leading zeros and scroll-wheels values; use `type=\"text\" inputmode=\"numeric\"`.", &["alphagov/govuk-frontend"]),
    rule("ui-autoplay-media-unmuted", "P1", "Media requests unmuted autoplay without native controls. Mute it or provide playback controls; confirm the actual audio track and duration at runtime.", &["w3c/wcag"]),
    rule("ui-autoplay-loop-animation-unguarded", "P1", "Looping animation with no local reduced-motion check. Verify the runtime pause control or gate playback on the user's preference.", &["airbnb/lottie-web", "LottieFiles/dotlottie-web", "rive-app/rive-wasm", "juliangarnier/anime", "animate-css/animate.css"]),
    rule("ui-redundant-img-alt", "P1", "`alt` repeats \"image/picture/photo\"; screen readers already announce images, describe the content instead.", &["jsx-eslint/eslint-plugin-jsx-a11y", "oxc-project/oxc"]),
    rule("ui-inline-svg-unlabeled", "P1", "Inline `<svg>` has neither `aria-hidden=\"true\"` (decorative) nor `role=\"img\"` + label/`<title>` (meaningful).", &["lucide-icons/lucide"]),
    rule("ui-mixed-icon-sets", "P1", "One file mixes icon families; stroke weights, grids and optical sizes clash. Standardize on one set.", &["phosphor-icons/core"]),
    rule("ui-dnd-no-keyboard-sensor", "P1", "Custom drag sensor setup appears pointer-only; keep keyboard support in the active sensor list or supply an equivalent keyboard action.", &["clauderic/dnd-kit"]),
    rule("ui-floating-no-collision", "P1", "Floating element positioned without `flip()`/`shift()`/`autoPlacement()` middleware clips at viewport edges.", &["floating-ui/floating-ui", "radix-ui/primitives"]),
    rule("ui-hand-rolled-modal", "P1", "Check whether this full-screen overlay is a modal. If so, provide dialog semantics, focus containment and Escape dismissal.", &["adobe/react-spectrum", "tailwindlabs/headlessui", "ariakit/ariakit", "chakra-ui/zag"]),
    rule("ui-static-low-contrast", "P1", "Declared text/background color pair is below WCAG contrast (4.5:1 body, 3:1 large text).", &["color-js/color.js", "adobe/leonardo", "material-foundation/material-color-utilities"]),
    rule("ui-oklch-out-of-srgb-gamut", "P1", "`oklch()` color outside the sRGB gamut with no `@media (color-gamut: p3)` split clips unpredictably on sRGB screens; keep the base value in sRGB and put wide-gamut values behind the media query.", &["evilmartians/oklch-picker"]),
    rule("ui-testid-over-role", "P1", "Test queries lean on `getByTestId` with no `getByRole`; query like a user so tests also guard accessibility.", &["testing-library/testing-library-docs"]),
    rule("ui-color-scheme-missing", "P1", "Dark theme defined without `color-scheme`; native scrollbars, form controls and autofill stay light.", &["primer/react"]),
    rule("ui-theme-flash", "P1", "Theme read from `localStorage` inside an effect paints the wrong theme first; apply it in a blocking inline script (next-themes pattern).", &["shadcn-ui/ui"]),
    rule("ui-tailwind-conflicting-classes", "P1", "Conflicting Tailwind utilities in one class list (e.g. `p-2 p-4`); the winner depends on CSS order, not on your intent. Merge with `tailwind-merge`/`cn()`.", &["dcastil/tailwind-merge"]),
    rule("ui-classname-template-concat", "P1", "Conditional classes built with template strings; use `cva` variants plus `tailwind-merge` so conflicts resolve deterministically.", &["joe-bell/cva"]),
    rule("ui-arbitrary-value-soup", "P1", "8+ Tailwind arbitrary values (`w-[347px]`) in one file; promote repeated values to theme tokens.", &["style-dictionary/style-dictionary"]),
    rule("ui-z-index-arms-race", "P1", "`z-index` >= 999; define a layered z-index token scale instead of escalating literals.", &["microsoft/fluentui"]),
    rule("ui-important-overuse", "P1", "5+ `!important` declarations in one stylesheet; fix specificity/cascade layers instead.", &["stylelint/stylelint"]),
    rule("ui-slow-ui-transition", "P1", "UI transition longer than 700 ms (slower than the slowest design-system token); product UI motion stays roughly 100-400 ms.", &["carbon-design-system/carbon"]),
    rule("ui-motion-token-drift", "P1", "Many ad-hoc easing/duration literals and no motion tokens; define `--ease-*`/`--duration-*` tokens and reuse them.", &["argyleink/open-props", "design-tokens/community-group"]),
    rule("ui-overbouncy-spring", "P1", "Over-bouncy spring (bounce >= 0.5, dampingRatio < 0.5, or wobbly preset) reads as a toy in product UI; keep bounce <= 0.4.", &["pmndrs/react-spring", "software-mansion/react-native-reanimated"]),
    rule("ui-setstate-on-pointermove", "P1", "React state set on every pointer/mouse move re-renders at input rate; write to motion values/refs/`style.setProperty` instead.", &["motiondivision/motion", "pmndrs/use-gesture", "emilkowalski/vaul"]),
    rule("ui-motion-preference-override", "P1", "Code explicitly ignores the user's reduced-motion preference; remove the override.", &["motiondivision/motion", "formkit/auto-animate"]),
    rule("ui-gsap-missing-cleanup", "P1", "GSAP animations created in a component effect without `useGSAP`/`gsap.context().revert()` leak tweens and ScrollTriggers on unmount.", &["greensock/GSAP"]),
    rule("ui-lenis-dual-clock", "P1", "Lenis + GSAP ticker without a single clock (`autoRaf: false`, no separate rAF loop, `gsap.ticker.lagSmoothing(0)`) desyncs smooth scroll and ScrollTrigger.", &["darkroomengineering/lenis", "darkroomengineering/tempus"]),
    rule("ui-scroll-handler-layout-read", "P1", "Scroll handler reads layout (`getBoundingClientRect`/`offset*`) on every event; use IntersectionObserver or CSS scroll-driven animations.", &["locomotivemtl/locomotive-scroll"]),
    rule("ui-unguarded-newer-css", "P1", "Scroll-driven animation or anchor-positioning CSS (Baseline newly available, not widely available) used without an `@supports` fallback; older browsers run the animation on the document timeline or mis-place the element.", &["flackr/scroll-timeline", "web-platform-dx/web-features", "mdn/browser-compat-data"]),
    rule("ui-view-transition-unguarded", "P1", "`document.startViewTransition()` called without feature detection throws in unsupported browsers; guard it and fall back to an instant update.", &["shuding/next-view-transitions", "hotwired/turbo", "swup/swup"]),
    rule("ui-hover-motion-on-touch", "P1", "`:hover` transform motion outside `@media (hover: hover)` sticks after taps on touch devices.", &["tailwindlabs/tailwindcss"]),
    rule("ui-100vh-mobile-jump", "P1", "`100vh` jumps under mobile browser chrome; use `100svh`/`100dvh` (with a `100vh` fallback).", &["tailwindlabs/tailwindcss"]),
    rule("ui-animated-number-no-tabular", "P1", "Animated/ticking number without `tabular-nums`; digits change width and the layout jitters.", &["magicuidesign/magicui", "ibelick/motion-primitives"]),
    rule("ui-tailwind-motion-no-safe-variant", "P1", "Tailwind enter/attention animations with no `motion-safe:`/`motion-reduce:` variant or reduced-motion handling.", &["tailwindlabs/tailwindcss", "romboHQ/tailwindcss-motion"]),
    rule("ui-font-display-missing", "P1", "`@font-face` without `font-display` hides text while the font loads (FOIT); set `font-display: swap` (or `optional`).", &["fontsource/fontsource", "rsms/inter"]),
    rule("ui-font-no-fallback-metrics", "P1", "Custom web font without a metric-matched fallback (`size-adjust`/`ascent-override`); the swap shifts layout (CLS).", &["made-in-common/fontaine", "seek-oss/capsize"]),
    rule("ui-render-blocking-font-import", "P1", "CSS `@import` of Google Fonts chains a render-blocking request; self-host or `<link rel=preconnect>` + `<link rel=stylesheet>`.", &["GoogleChrome/lighthouse"]),
    rule("ui-font-weight-bloat", "P1", "Google Fonts request pulls more than 4 static weights; load only the weights you use or one variable axis range.", &["fontsource/fontsource"]),
    rule("ui-img-missing-dimensions", "P1", "`<img>` without `width` and `height` (or aspect-ratio) reserves no space and causes layout shift.", &["GoogleChrome/lighthouse"]),
    rule("ui-img-no-modern-format", "P1", "PNG/JPEG `<img>` without `srcset`/`<picture>` AVIF/WebP sources ships oversized bytes.", &["lovell/sharp", "GoogleChromeLabs/squoosh"]),
    rule("ui-next-raw-img", "P1", "Raw `<img>` in a Next.js file; use `next/image` for sizing, lazy loading and modern formats.", &["vercel/next.js"]),
    rule("ui-chart-default-palette", "P1", "Chart ships a library demo/default palette (`#8884d8`, `#82ca9d`, `#5470c6`, `#5070dd`); map series to brand data tokens.", &["recharts/recharts", "apache/echarts"]),
    rule("ui-chart-no-accessible-name", "P1", "Chart has no accessible description (ECharts `aria`, Plot `ariaLabel`, Recharts `accessibilityLayer`).", &["apache/echarts", "observablehq/plot"]),
    rule("ui-r3f-setstate-in-useframe", "P1", "React state set inside `useFrame` re-renders 60+ times per second; mutate refs instead.", &["pmndrs/react-three-fiber"]),
    rule("ui-r3f-alloc-in-useframe", "P1", "`new Vector3()`/`Color()`/... allocated inside `useFrame` churns the GC every frame; hoist and reuse objects.", &["pmndrs/react-three-fiber"]),
    rule("ui-webgl-uncapped-dpr", "P1", "Renderer pixel ratio follows raw `devicePixelRatio`; cap it (`Math.min(devicePixelRatio, 2)` or `dpr={[1, 2]}`).", &["pmndrs/drei"]),
    rule("ui-framerate-dependent-lerp", "P1", "Constant-factor `lerp(a, b, 0.1)` per frame runs faster on 120 Hz screens; use delta-based damping (`damp(current, target, lambda, delta)`).", &["pmndrs/math"]),
    rule("ui-webgl-no-context-loss", "P1", "Raw WebGL renderer without a `webglcontextlost` handler goes blank permanently after GPU resets.", &["pixijs/pixijs"]),
    rule("ui-gpu-resource-leak", "P1", "GPU geometries/materials/textures/renderers created in a component effect are never `dispose()`d/`destroy()`ed.", &["pixijs/pixijs"]),
    rule("ui-svelte-transition-no-reduced-motion", "P1", "Svelte transitions run without checking `prefersReducedMotion`.", &["sveltejs/svelte"]),
    rule("ui-astro-client-load-overuse", "P1", "3+ `client:load` islands in one Astro file; hydrate below-the-fold islands with `client:visible`/`client:idle`.", &["withastro/docs"]),
    rule("ui-toast-without-live-region", "P1", "Hand-rolled toast without `aria-live`/`role=\"status\"`; screen readers never announce it.", &["emilkowalski/sonner"]),
    rule("ui-animated-command-palette", "P1", "Command palette animates on open; keyboard-invoked, many-times-a-day surfaces should appear instantly.", &["dip/cmdk"]),
    rule("ui-large-list-no-virtualization", "P1", "Unbounded rows/logs/messages list rendered in a scroll container without virtualization.", &["TanStack/virtual", "petyosi/react-virtuoso"]),
];

pub const UI_PROJECT_RULES: &[CraftRule] = &[
    rule("ui-no-perf-budget", "P1", "UI project has no bundle/performance budget (size-limit, Lighthouse CI assertions, bundlewatch).", &["ai/size-limit", "GoogleChrome/lighthouse-ci"]),
    rule("ui-no-automated-a11y-check", "P1", "UI project has no automated accessibility check (axe-core, pa11y, Storybook a11y addon, jsx-a11y).", &["pa11y/pa11y", "storybookjs/storybook"]),
    rule("ui-no-visual-regression", "P1", "UI project has no visual regression tooling (Playwright screenshots, BackstopJS, Argos, Chromatic).", &["microsoft/playwright", "argos-ci/argos", "garris/BackstopJS"]),
    rule("ui-web-vitals-unmeasured", "P1", "UI project does not measure field Core Web Vitals (web-vitals, Speed Insights, RUM).", &["GoogleChrome/web-vitals"]),
];

pub fn craft_rule(id: &str) -> Option<&'static CraftRule> {
    UI_CRAFT_RULES.iter().chain(UI_PROJECT_RULES).find(|r| r.id == id)
}

struct Ctx<'a> {
    rel_low: String,
    ext: &'a str,
    text: &'a str,
    low: &'a str,
    css: std::borrow::Cow<'a, str>,
    starts: Vec<usize>,
    markup: bool,
}

const COMPONENT_EXTS: &[&str] = &["jsx", "tsx", "vue", "svelte", "astro"];
const STYLE_BLOCK_EXTS: &[&str] = &["html", "htm", "vue", "svelte", "astro"];
const REDUCED_MOTION_GUARDS: &[&str] = &["reduced-motion", "reducedmotion", "reduce-motion", "prefers-reduced"];
const EFFECT_HOOKS: &[&str] = &["useeffect(", "uselayouteffect(", "onmounted(", "onmount("];

fn style_view<'a>(ext: &str, low: &'a str) -> std::borrow::Cow<'a, str> {
    use std::borrow::Cow;
    if matches!(ext, "css" | "scss") { return Cow::Borrowed(low); }
    if !STYLE_BLOCK_EXTS.contains(&ext) || !low.contains("<style") {
        return Cow::Borrowed("");
    }
    let mut out: Vec<u8> = low.bytes().map(|b| if b == b'\n' { b'\n' } else { b' ' }).collect();
    let mut from = 0;
    while let Some(rel_open) = low[from..].find("<style") {
        let open = from + rel_open;
        let Some(gt) = low[open..].find('>') else { break };
        let body_start = open + gt + 1;
        let body_end = low[body_start..].find("</style").map_or(low.len(), |e| body_start + e);
        out[body_start..body_end].copy_from_slice(&low.as_bytes()[body_start..body_end]);
        from = body_end;
    }
    Cow::Owned(String::from_utf8(out).expect("complete UTF-8 style sections"))
}

impl<'a> Ctx<'a> {
    fn new(rel: &str, ext: &'a str, text: &'a str, low: &'a str, markup: bool) -> Self {
        let css = style_view(ext, low);
        let mut starts = vec![0];
        starts.extend(text.match_indices('\n').map(|(i, _)| i + 1));
        Ctx { rel_low: rel.replace('\\', "/").to_ascii_lowercase(), ext, text, low, css, starts, markup }
    }

    fn line(&self, off: usize) -> usize {
        match self.starts.binary_search(&off) {
            Ok(i) => i + 1,
            Err(i) => i,
        }
    }

    fn has_any(&self, needles: &[&str]) -> bool {
        needles.iter().any(|n| self.low.contains(n))
    }

    fn first(&self, needle: &str) -> Vec<usize> {
        self.low.find(needle).map(|o| vec![self.line(o)]).unwrap_or_default()
    }

    fn component(&self) -> bool {
        COMPONENT_EXTS.contains(&self.ext)
    }

    fn reduced_motion_aware(&self) -> bool {
        self.has_any(REDUCED_MOTION_GUARDS)
    }

    fn lines_matching(&self, hay: &str, re: &Regex) -> Vec<usize> {
        let mut v: Vec<usize> = re.find_iter(hay).map(|m| self.line(m.start())).collect();
        v.dedup();
        v
    }

    fn capture_line(&self, c: &Captures) -> usize {
        self.line(c.get(0).map_or(0, |m| m.start()))
    }
}

struct Tag<'a> {
    line: usize,
    attrs: &'a str,
    end: usize,
}

fn tag_end(bytes: &[u8], mut i: usize) -> usize {
    let mut depth = 0i32;
    let mut quote: Option<u8> = None;
    while i < bytes.len() {
        let b = bytes[i];
        match quote {
            Some(q) if b == q => quote = None,
            Some(_) => {}
            None => match b {
                b'"' | b'\'' | b'`' => quote = Some(b),
                b'{' => depth += 1,
                b'}' => depth -= 1,
                b'>' if depth <= 0 => return i,
                _ => {}
            },
        }
        i += 1;
    }
    bytes.len()
}

fn tags<'a>(ctx: &Ctx<'a>, name: &str) -> Vec<Tag<'a>> {
    if !ctx.markup {
        return Vec::new();
    }
    let needle = format!("<{name}");
    let bytes = ctx.text.as_bytes();
    let mut out = Vec::new();
    let mut from = 0;
    while let Some(rel) = ctx.text[from..].find(&needle) {
        let start = from + rel;
        let after = start + needle.len();
        from = after;
        if bytes.get(after).is_some_and(|b| b.is_ascii_alphanumeric() || *b == b'-' || *b == b'.') {
            continue;
        }
        let end = tag_end(bytes, after);
        out.push(Tag { line: ctx.line(start), attrs: &ctx.low[after..end], end });
    }
    out
}

struct CssBlock<'a> {
    selector: &'a str,
    body: &'a str,
    line: usize,
}

fn css_blocks<'a>(ctx: &'a Ctx<'_>) -> Vec<CssBlock<'a>> {
    let css = &ctx.css;
    let mut stack: Vec<usize> = Vec::new();
    let mut out = Vec::new();
    for (i, b) in css.bytes().enumerate() {
        if b == b'{' {
            stack.push(i);
            continue;
        }
        if b != b'}' {
            continue;
        }
        let Some(open) = stack.pop() else { continue };
        let body = &css[open + 1..i];
        if body.contains('{') {
            continue;
        }
        let sel_start = css[..open].rfind(['}', '{', ';']).map_or(0, |p| p + 1);
        out.push(CssBlock { selector: css[sel_start..open].trim(), body, line: ctx.line(open) });
    }
    out
}

fn decls(body: &str) -> Vec<(&str, &str)> {
    body.split(';')
        .filter_map(|d| d.split_once(':'))
        .map(|(p, v)| (p.trim(), v.trim()))
        .collect()
}

fn markup_re(ctx: &Ctx, re: &Regex) -> Vec<usize> {
    if ctx.markup { ctx.lines_matching(&ctx.low, re) } else { Vec::new() }
}

fn positive_tabindex(ctx: &Ctx) -> Vec<usize> {
    markup_re(ctx, re!(r#"tabindex\s*=\s*\{?\s*["']?\s*\+?[1-9][0-9]*"#))
}

fn autofocus(ctx: &Ctx) -> Vec<usize> {
    markup_re(ctx, re!(r#"(?:^|\s)autofocus(?:\s*=|[\s/>]|$)"#))
}

fn aria_hidden_focusable(ctx: &Ctx) -> Vec<usize> {
    let hidden = re!(r#"(?i)(?:^|\s)aria-hidden\s*=\s*(?:["']true["']|\{\s*true\s*\})(?:\s|/|$)"#);
    let excluded = re!(r#"(?:^|\s)(?:tabindex\s*=\s*(?:["']-\d+["']|\{-\d+\})|(?:inert|disabled|hidden)(?:=\{true\})?|type\s*=\s*["']hidden["'])(?:\s|/|$)"#);
    let href = re!(r"(?:^|\s)href\s*=");
    ["button", "input", "select", "textarea", "summary", "a"].into_iter()
        .flat_map(|name| tags(ctx, name).into_iter().filter(move |t| name != "a" || href.is_match(&t.attrs)))
        .filter(|t| hidden.is_match(&t.attrs) && !excluded.is_match(&t.attrs))
        .map(|t| t.line).collect()
}

fn invalid_anchor_href(ctx: &Ctx) -> Vec<usize> {
    markup_re(ctx, re!(r#"<a\b[^<>]*\bhref\s*=\s*\{?\s*["'](?:#|javascript:[^"']*)["']"#))
}

fn input_missing_autocomplete(ctx: &Ctx) -> Vec<usize> {
    let personal = re!(r#"type\s*=\s*\{?\s*["'](?:email|tel|password)["']|name\s*=\s*\{?\s*["'](?:email|phone|tel|username|password|first-?name|last-?name|full-?name|postcode|postal-?code|address)["']"#);
    tags(ctx, "input")
        .into_iter()
        .filter(|t| personal.is_match(&t.attrs) && !t.attrs.contains("autocomplete") && !t.attrs.contains("{..."))
        .map(|t| t.line)
        .collect()
}

fn number_input_for_codes(ctx: &Ctx) -> Vec<usize> {
    let number = re!(r#"type\s*=\s*\{?\s*["']number["']"#);
    let codey = re!(r#"(?:name|id|placeholder|aria-label|autocomplete)\s*=\s*\{?\s*["'][^"']*(?:code|otp|pin|zip|postal|card|cvc|cvv|account|phone|tel|ssn|iban|routing)"#);
    tags(ctx, "input")
        .into_iter()
        .filter(|t| number.is_match(&t.attrs) && codey.is_match(&t.attrs))
        .map(|t| t.line)
        .collect()
}

fn autoplay_media_unmuted(ctx: &Ctx) -> Vec<usize> {
    let automatic = re!(r#"(?:^|\s)autoplay(?:\s*=\s*(?:\{true\}|["'](?:autoplay)?["']))?(?:\s|/|$)"#);
    let safe = re!(r#"(?:^|\s)(?:muted|controls)(?:\s*=\s*(?:\{true\}|["'][^"']*["']))?(?:\s|/|$)"#);
    tags(ctx, "video").into_iter().chain(tags(ctx, "audio"))
        .filter(|t| automatic.is_match(&t.attrs) && !safe.is_match(&t.attrs))
        .map(|t| t.line).collect()
}

fn autoplay_loop_animation_unguarded(ctx: &Ctx) -> Vec<usize> {
    let default_on = ctx.has_any(&["lottie-web", "lottie-react", "animejs"]);
    let opt_in = ctx.has_any(&["dotlottie", "@rive-app"]);
    if !ctx.markup || !(default_on || opt_in) || ctx.reduced_motion_aware() {
        return Vec::new();
    }
    let looped = re!(r#"\bloop\b(?:\s*[:=]\s*\{?\s*(?:true|-1|infinity|["']?[1-9])|\s*/?>|\s+[a-z])"#);
    let autoplay = re!(r#"\bautoplay\b(?:\s*[:=]\s*\{?\s*true|\s*/?>|\s+[a-z])"#);
    let loop_hits = ctx.lines_matching(&ctx.low, looped);
    let stopped = re!(r#"\bautoplay\s*[:=]\s*\{?\s*false\b"#).is_match(&ctx.low);
    let running = !stopped && (default_on || autoplay.is_match(&ctx.low));
    if running { loop_hits.into_iter().take(1).collect() } else { Vec::new() }
}

fn redundant_img_alt(ctx: &Ctx) -> Vec<usize> {
    let alt = re!(r#"alt\s*=\s*\{?\s*["']([^"']*)["']"#);
    let word = re!(r"\b(?:image|picture|photo)s?\b");
    tags(ctx, "img")
        .into_iter()
        .filter(|t| alt.captures(&t.attrs).is_some_and(|c| word.is_match(&c[1])))
        .map(|t| t.line)
        .collect()
}

fn inline_svg_unlabeled(ctx: &Ctx) -> Vec<usize> {
    tags(ctx, "svg")
        .into_iter()
        .filter(|t| {
            let labeled = ["aria-hidden", "role=", "aria-label", "{..."].iter().any(|k| t.attrs.contains(k));
            let body_end = ctx.low[t.end..].find("</svg").map_or(ctx.low.len(), |e| t.end + e);
            !labeled && !ctx.low[t.end..body_end].contains("<title")
        })
        .map(|t| t.line)
        .collect()
}

const ICON_FAMILIES: &[&[&str]] = &[
    &["\"lucide-react", "'lucide-react", "\"lucide-vue", "'lucide-vue", "\"lucide-svelte", "'lucide-svelte", "\"@lucide/", "'@lucide/"],
    &["\"@phosphor-icons/", "'@phosphor-icons/", "\"phosphor-react", "'phosphor-react"],
    &["\"react-icons/", "'react-icons/"],
    &["\"@heroicons/", "'@heroicons/"],
    &["\"@tabler/icons", "'@tabler/icons"],
    &["\"@radix-ui/react-icons", "'@radix-ui/react-icons"],
    &["\"@mui/icons-material", "'@mui/icons-material"],
    &["\"react-feather", "'react-feather"],
    &["\"@fortawesome/", "'@fortawesome/"],
    &["\"@iconify/", "'@iconify/"],
];

fn mixed_icon_sets(ctx: &Ctx) -> Vec<usize> {
    let mut hits: Vec<usize> = ICON_FAMILIES
        .iter()
        .filter_map(|needles| needles.iter().filter_map(|n| ctx.low.find(n)).min())
        .collect();
    if hits.len() < 2 {
        return Vec::new();
    }
    hits.sort_unstable();
    vec![ctx.line(hits[1])]
}

fn dnd_no_keyboard_sensor(ctx: &Ctx) -> Vec<usize> {
    let pointer = ctx.has_any(&["pointersensor", "mousesensor", "touchsensor"]);
    if pointer && ctx.low.contains("usesensor(") && !ctx.low.contains("keyboardsensor") {
        return ctx.first("usesensor(");
    }
    Vec::new()
}

fn floating_no_collision(ctx: &Ctx) -> Vec<usize> {
    if ctx.has_any(&["flip(", "shift(", "autoplacement("]) {
        return Vec::new();
    }
    let anchor = ["usefloating(", "computeposition("].into_iter().find(|n| ctx.low.contains(n));
    anchor.map(|n| ctx.first(n)).unwrap_or_default()
}

fn hand_rolled_modal(ctx: &Ctx) -> Vec<usize> {
    if !ctx.markup || !ctx.low.contains("onclick") || ctx.has_any(&["dialog", "aria-modal", "drawer", "sheet", "popover"]) {
        return Vec::new();
    }
    let overlay = re!(r#"\bfixed\b[^"'`\n]*\binset-0\b|\binset-0\b[^"'`\n]*\bfixed\b"#);
    ctx.lines_matching(&ctx.low, overlay).into_iter().take(1).collect()
}

fn testid_over_role(ctx: &Ctx) -> Vec<usize> {
    let test_file = [".test.", ".spec.", "__tests__/"].iter().any(|k| ctx.rel_low.contains(k));
    if test_file && ctx.low.matches("bytestid(").count() >= 3 && !ctx.low.contains("byrole(") {
        return ctx.first("bytestid(");
    }
    Vec::new()
}

fn srgb_to_linear(c: f64) -> f64 {
    if c <= 0.04045 { c / 12.92 } else { ((c + 0.055) / 1.055).powf(2.4) }
}

fn hex_bytes(h: &str) -> Option<Vec<u8>> {
    match h.len() {
        3 | 4 => h.chars().map(|c| u8::from_str_radix(&format!("{c}{c}"), 16).ok()).collect(),
        6 | 8 => (0..h.len()).step_by(2).map(|i| u8::from_str_radix(h.get(i..i + 2)?, 16).ok()).collect(),
        _ => None,
    }
}

fn hex_color(v: &str) -> Option<[f64; 3]> {
    let bytes = hex_bytes(v.strip_prefix('#')?)?;
    if bytes.len() == 4 && bytes[3] != 255 {
        return None;
    }
    Some([0usize, 1, 2].map(|i| srgb_to_linear(f64::from(bytes[i]) / 255.0)))
}

fn opaque_alpha(a: &str) -> bool {
    let a = a.trim();
    let val = match a.strip_suffix('%') {
        Some(p) => p.parse::<f64>().ok().map(|x| x / 100.0),
        None => a.parse::<f64>().ok(),
    };
    val.is_some_and(|x| x >= 1.0)
}

fn channels<'a>(v: &'a str, name: &str) -> Option<impl Iterator<Item = &'a str>> {
    let inner = v.strip_prefix(name)?.strip_prefix('(')?.strip_suffix(')')?;
    let (main, alpha) = inner.split_once('/').map_or((inner, None), |(m, a)| (m, Some(a)));
    if alpha.is_some_and(|a| !opaque_alpha(a)) { return None; }
    Some(main.split(|c: char| c == ',' || c.is_ascii_whitespace()).filter(|x| !x.is_empty()))
}

fn number_or_percent(token: &str, unit: f64) -> Option<f64> {
    let (value, scale) = token.strip_suffix('%').map_or((token, 1.0), |n| (n, unit / 100.0));
    let n = value.parse::<f64>().ok()? * scale;
    n.is_finite().then_some(n)
}

fn rgb_color(v: &str) -> Option<[f64; 3]> {
    let name = if v.starts_with("rgba(") { "rgba" } else { "rgb" };
    let mut args = channels(v, name)?;
    let mut rgb = [0.0; 3];
    for c in &mut rgb {
        *c = srgb_to_linear(number_or_percent(args.next()?, 255.0)?.clamp(0.0, 255.0) / 255.0);
    }
    if args.next().is_some_and(|a| !opaque_alpha(a)) || args.next().is_some() { return None; }
    Some(rgb)
}

fn oklch_linear_srgb(v: &str) -> Option<[f64; 3]> {
    let mut args = channels(v, "oklch")?;
    let l = number_or_percent(args.next()?, 1.0)?.clamp(0.0, 1.0);
    let c = number_or_percent(args.next()?, 0.4)?.max(0.0);
    let h = args.next()?.trim_end_matches("deg").parse::<f64>().ok()?;
    if !h.is_finite() || args.next().is_some() { return None; }
    let (a, b) = (c * h.to_radians().cos(), c * h.to_radians().sin());
    let l_ = (l + 0.396_337_777_4 * a + 0.215_803_757_3 * b).powi(3);
    let m_ = (l - 0.105_561_345_8 * a - 0.063_854_172_8 * b).powi(3);
    let s_ = (l - 0.089_484_177_5 * a - 1.291_485_548_0 * b).powi(3);
    Some([
        4.076_741_662_1 * l_ - 3.307_711_591_3 * m_ + 0.230_969_929_2 * s_,
        -1.268_438_004_6 * l_ + 2.609_757_401_1 * m_ - 0.341_319_396_5 * s_,
        -0.004_196_086_3 * l_ - 0.703_418_614_7 * m_ + 1.707_614_701_0 * s_,
    ])
}

fn oklch_color(v: &str) -> Option<[f64; 3]> {
    oklch_linear_srgb(v).map(|rgb| rgb.map(|x| x.clamp(0.0, 1.0)))
}

fn oklch_out_of_srgb_gamut(ctx: &Ctx) -> Vec<usize> {
    if ctx.css.contains("color-gamut") {
        return Vec::new();
    }
    let outside = |m: &regex::Match| oklch_linear_srgb(m.as_str()).is_some_and(|rgb| rgb.iter().any(|x| !(-0.001..=1.001).contains(x)));
    let mut v: Vec<usize> = re!(r"oklch\([^)]*\)").find_iter(&ctx.css).filter(outside).map(|m| ctx.line(m.start())).collect();
    v.dedup();
    v
}

pub fn parse_color(v: &str) -> Option<[f64; 3]> {
    let v = v.trim().trim_end_matches("!important").trim();
    match v {
        "white" => Some([1.0; 3]),
        "black" => Some([0.0; 3]),
        _ => hex_color(v).or_else(|| rgb_color(v)).or_else(|| oklch_color(v)),
    }
}

pub fn contrast_ratio(a: [f64; 3], b: [f64; 3]) -> f64 {
    let lum = |c: [f64; 3]| 0.2126 * c[0] + 0.7152 * c[1] + 0.0722 * c[2];
    let (la, lb) = (lum(a), lum(b));
    (la.max(lb) + 0.05) / (la.min(lb) + 0.05)
}

fn decl<'b>(ds: &[(&str, &'b str)], props: &[&str]) -> Option<&'b str> {
    ds.iter().rev().find(|(p, _)| props.contains(p)).map(|(_, v)| *v)
}

fn large_text(ds: &[(&str, &str)]) -> bool {
    let px = decl(ds, &["font-size"])
        .and_then(|v| v.strip_suffix("px")?.trim().parse::<f64>().ok())
        .unwrap_or(16.0);
    let bold = decl(ds, &["font-weight"]).is_some_and(|v| v.starts_with("bold") || v.parse::<u32>().is_ok_and(|w| w >= 700));
    px >= 24.0 || (bold && px >= 18.66)
}

fn block_low_contrast(body: &str) -> bool {
    let ds = decls(body);
    let fg = decl(&ds, &["color"]).and_then(parse_color);
    let bg = decl(&ds, &["background-color", "background"]).and_then(parse_color);
    let floor = if large_text(&ds) { 3.0 } else { 4.5 };
    matches!((fg, bg), (Some(f), Some(b)) if contrast_ratio(f, b) < floor)
}

fn static_low_contrast(ctx: &Ctx) -> Vec<usize> {
    css_blocks(ctx).into_iter().filter(|b| block_low_contrast(&b.body)).map(|b| b.line).collect()
}

fn color_scheme_missing(ctx: &Ctx) -> Vec<usize> {
    let dark = re!(r#"prefers-color-scheme:\s*dark|\.dark\s*[{,]|\[data-theme=["']?dark"#);
    let declared = re!(r"(?:^|[^-\w])color-scheme\s*:").is_match(&ctx.css);
    match dark.find(&ctx.css) {
        Some(m) if !declared => vec![ctx.line(m.start())],
        _ => Vec::new(),
    }
}

fn theme_flash(ctx: &Ctx) -> Vec<usize> {
    if !ctx.component() || !ctx.has_any(EFFECT_HOOKS) {
        return Vec::new();
    }
    ctx.lines_matching(&ctx.low, re!(r"localstorage\.getitem\([^)]*(?:theme|color-?mode|dark)"))
}

fn tw_group(token: &str) -> Option<String> {
    let scaled = re!(r"^-?(p|px|py|pt|pr|pb|pl|ps|pe|m|mx|my|mt|mr|mb|ml|ms|me|gap|gap-x|gap-y|w|h|min-w|min-h|max-w|max-h|size|leading|tracking|opacity|z|inset|top|right|bottom|left)-[^-\s]");
    if let Some(c) = scaled.captures(token) {
        return Some(c[1].to_string());
    }
    let fixed: [(&str, &Regex); 5] = [
        ("text-size", re!(r"^text-(?:xs|sm|base|lg|xl|[2-9]xl)$")),
        ("font-weight", re!(r"^font-(?:thin|extralight|light|normal|medium|semibold|bold|extrabold|black)$")),
        ("rounded", re!(r"^rounded(?:-(?:none|xs|sm|md|lg|xl|2xl|3xl|4xl|full))?$")),
        ("display", re!(r"^(?:block|inline-block|inline|flex|inline-flex|grid|inline-grid|hidden|contents|table)$")),
        ("position", re!(r"^(?:static|fixed|absolute|relative|sticky)$")),
    ];
    fixed.iter().find(|(_, r)| r.is_match(token)).map(|(g, _)| (*g).to_string())
}

fn class_list_conflicts(list: &str) -> bool {
    let mut seen: BTreeMap<String, &str> = BTreeMap::new();
    for tok in list.split_whitespace().filter(|t| !t.contains(':') && !t.starts_with('!')) {
        let Some(g) = tw_group(tok) else { continue };
        if seen.get(&g).is_some_and(|prev| *prev != tok) {
            return true;
        }
        seen.insert(g, tok);
    }
    false
}

fn tailwind_conflicting_classes(ctx: &Ctx) -> Vec<usize> {
    if !ctx.markup {
        return Vec::new();
    }
    let attr = re!(r#"\bclass(?:name)?\s*=\s*(?:\{\s*)?["'`]([^"'`{}$]*)["'`]"#);
    let mut v: Vec<usize> = attr
        .captures_iter(&ctx.low)
        .filter(|c| class_list_conflicts(&c[1]))
        .map(|c| ctx.capture_line(&c))
        .collect();
    v.dedup();
    v
}

fn classname_template_concat(ctx: &Ctx) -> Vec<usize> {
    markup_re(ctx, re!(r"classname\s*=\s*\{\s*`[^`]*\$\{[^`]*(?:\?|&&)"))
}

fn arbitrary_value_soup(ctx: &Ctx) -> Vec<usize> {
    if !ctx.markup {
        return Vec::new();
    }
    let arb = re!(r#"(?:^|[\s"'`:])-?[a-z][a-z0-9-]*-\[[^\]\s"'`]+\]"#);
    let all: Vec<usize> = arb.find_iter(&ctx.low).map(|m| m.start()).collect();
    if all.len() >= 8 { vec![ctx.line(all[0])] } else { Vec::new() }
}

fn big_z(ctx: &Ctx, hay: &str, re: &Regex) -> Vec<usize> {
    re.captures_iter(hay)
        .filter(|c| c[1].parse::<u64>().is_ok_and(|n| n >= 999))
        .map(|c| ctx.capture_line(&c))
        .collect()
}

fn z_index_arms_race(ctx: &Ctx) -> Vec<usize> {
    let mut v = big_z(ctx, &ctx.css, re!(r"z-index\s*:\s*(\d+)"));
    if ctx.markup {
        v.extend(big_z(ctx, &ctx.low, re!(r"\bz-\[(\d+)\]")));
    }
    v.sort_unstable();
    v.dedup();
    v
}

fn important_overuse(ctx: &Ctx) -> Vec<usize> {
    if ctx.css.matches("!important").count() < 5 {
        return Vec::new();
    }
    ctx.css.find("!important").map(|o| vec![ctx.line(o)]).unwrap_or_default()
}

fn duration_ms(tok: &str) -> Option<f64> {
    let c = re!(r"^(\d*\.?\d+)(ms|s)$").captures(tok)?;
    let n: f64 = c[1].parse().ok()?;
    Some(if &c[2] == "s" { n * 1000.0 } else { n })
}

fn first_duration(group: &str) -> Option<f64> {
    group.split_whitespace().find_map(duration_ms)
}

fn tailwind_slow_lines(ctx: &Ctx) -> Vec<usize> {
    let tw = re!(r"\bduration-(\d+)\b");
    ctx.low
        .lines()
        .enumerate()
        .filter(|(_, l)| l.contains("transition") && tw.captures_iter(l).any(|c| c[1].parse::<u32>().is_ok_and(|n| n > 700)))
        .map(|(i, _)| i + 1)
        .collect()
}

fn slow_ui_transition(ctx: &Ctx) -> Vec<usize> {
    let decl_re = re!(r"(?:^|[\s;{])transition(?:-duration)?\s*:([^;}]*)");
    let mut v: Vec<usize> = decl_re
        .captures_iter(&ctx.css)
        .filter(|c| c[1].split(',').filter_map(first_duration).any(|ms| ms > 700.0))
        .map(|c| ctx.capture_line(&c))
        .collect();
    if ctx.markup {
        v.extend(tailwind_slow_lines(ctx));
    }
    v.sort_unstable();
    v.dedup();
    v
}

fn motion_token_drift(ctx: &Ctx) -> Vec<usize> {
    let tokens = ["--ease", "--duration", "--motion", "--transition"];
    if ctx.css.trim().is_empty() || tokens.iter().any(|t| ctx.css.contains(t)) {
        return Vec::new();
    }
    let beziers: BTreeSet<String> = re!(r"cubic-bezier\([^)]*\)")
        .find_iter(&ctx.css)
        .map(|m| m.as_str().split_whitespace().collect())
        .collect();
    let durations: BTreeSet<String> = re!(r"(?:transition|animation)(?:-duration)?\s*:([^;}]*)")
        .captures_iter(&ctx.css)
        .flat_map(|c| c[1].split(',').filter_map(first_duration).map(|d| d.to_string()).collect::<Vec<_>>())
        .collect();
    if beziers.len() < 4 && durations.len() < 6 {
        return Vec::new();
    }
    let anchor = ctx.css.find("cubic-bezier(").or_else(|| ctx.css.find("transition")).unwrap_or(0);
    vec![ctx.line(anchor)]
}

fn spring_line_hot(line: &str) -> bool {
    let num = |re: &Regex| re.captures(line).and_then(|c| c[1].parse::<f64>().ok());
    num(re!(r"\bbounce\s*:\s*(\d*\.?\d+)")).is_some_and(|b| b >= 0.5)
        || num(re!(r"dampingratio\s*:\s*(\d*\.?\d+)")).is_some_and(|d| d < 0.5)
        || line.contains("config.wobbly")
}

fn overbouncy_spring(ctx: &Ctx) -> Vec<usize> {
    ctx.low.lines().enumerate().filter(|(_, l)| spring_line_hot(l)).map(|(i, _)| i + 1).collect()
}

const SETTER_ALLOW: &[&str] = &["setProperty", "setAttribute", "setPointerCapture", "setTimeout", "setInterval", "setSelectionRange"];

fn calls_react_setter(line: &str) -> bool {
    re!(r"(?:^|[^.\w])(set[A-Z]\w*)\(")
        .captures_iter(line)
        .any(|c| !SETTER_ALLOW.contains(&&c[1]))
}

fn setstate_on_pointermove(ctx: &Ctx) -> Vec<usize> {
    if !ctx.component() {
        return Vec::new();
    }
    let handler = re!(r#"onmousemove|onpointermove|["']mousemove["']|["']pointermove["']"#);
    let raw: Vec<&str> = ctx.text.lines().collect();
    ctx.low
        .lines()
        .enumerate()
        .filter(|(i, l)| handler.is_match(l) && raw[*i..raw.len().min(i + 4)].iter().any(|r| calls_react_setter(r)))
        .map(|(i, _)| i + 1)
        .collect()
}

fn motion_preference_override(ctx: &Ctx) -> Vec<usize> {
    let re = re!(r#"reducedmotion\s*[=:]\s*\{?\s*["']never["']|disrespectusermotionpreference\s*:\s*true|reducemotion\.never"#);
    ctx.lines_matching(&ctx.low, re)
}

fn gsap_missing_cleanup(ctx: &Ctx) -> Vec<usize> {
    let cleanup = ["usegsap", "gsap.context(", ".revert()", ".kill()", "gsap.matchmedia("];
    if ctx.component() && ctx.low.contains("gsap.") && ctx.has_any(EFFECT_HOOKS) && !ctx.has_any(&cleanup) {
        return ctx.first("gsap.");
    }
    Vec::new()
}

fn lenis_dual_clock(ctx: &Ctx) -> Vec<usize> {
    if !ctx.low.contains("new lenis(") || !ctx.low.contains("gsap.ticker.add(") {
        return Vec::new();
    }
    let autoraf_on = re!(r"autoraf\s*:\s*true").is_match(&ctx.low);
    if autoraf_on || ctx.low.contains("requestanimationframe(") || !ctx.low.contains("lagsmoothing(0)") {
        return ctx.first("new lenis(");
    }
    Vec::new()
}

fn scroll_handler_layout_read(ctx: &Ctx) -> Vec<usize> {
    let listener = ["addeventlistener(\"scroll\"", "addeventlistener('scroll'", "onscroll=", "window.onscroll"];
    if !ctx.markup || !ctx.has_any(&listener) || ctx.low.contains("intersectionobserver") {
        return Vec::new();
    }
    ctx.lines_matching(&ctx.low, re!(r"getboundingclientrect\(|\.offset(?:top|left|height|width)\b"))
        .into_iter()
        .take(1)
        .collect()
}

fn unguarded_newer_css(ctx: &Ctx) -> Vec<usize> {
    if ctx.css.contains("@supports") {
        return Vec::new();
    }
    let feat = re!(r"(?:^|[\s;{])(?:animation-timeline|animation-range|view-timeline(?:-name)?|scroll-timeline(?:-name)?|timeline-scope|anchor-name|position-anchor|position-try(?:-fallbacks)?)\s*:");
    ctx.lines_matching(&ctx.css, feat)
}

fn view_transition_unguarded(ctx: &Ctx) -> Vec<usize> {
    let guards = [
        "!document.startviewtransition",
        "\"startviewtransition\" in document",
        "'startviewtransition' in document",
        "document.startviewtransition?.",
        "typeof document.startviewtransition",
        "if (document.startviewtransition)",
        "document.startviewtransition &&",
    ];
    if ctx.low.contains("document.startviewtransition(") && !ctx.has_any(&guards) {
        return ctx.first("document.startviewtransition(");
    }
    Vec::new()
}

fn hover_motion_on_touch(ctx: &Ctx) -> Vec<usize> {
    if ["(hover: hover)", "(hover:hover)", "any-hover"].iter().any(|g| ctx.css.contains(g)) {
        return Vec::new();
    }
    css_blocks(ctx)
        .into_iter()
        .filter(|b| b.selector.contains(":hover") && ["transform", "translate", "scale"].iter().any(|k| b.body.contains(k)))
        .map(|b| b.line)
        .collect()
}

fn vh_mobile_jump(ctx: &Ctx) -> Vec<usize> {
    if ["dvh", "svh", "lvh", "fill-available"].iter().any(|k| ctx.css.contains(k)) {
        return Vec::new();
    }
    ctx.lines_matching(&ctx.css, re!(r"(?:^|[\s;{])(?:min-|max-)?height\s*:\s*100vh"))
}

fn animated_number_no_tabular(ctx: &Ctx) -> Vec<usize> {
    let tickers = ["<numberflow", "numberticker", "countup", "animatednumber", "usecountup", "slidingnumber"];
    if !ctx.markup || ctx.has_any(&["tabular-nums", "font-variant-numeric", "tnum"]) {
        return Vec::new();
    }
    tickers.into_iter().find(|&t| ctx.low.contains(t)).map(|t| ctx.first(t)).unwrap_or_default()
}

fn tailwind_motion_no_safe_variant(ctx: &Ctx) -> Vec<usize> {
    if !ctx.markup || ctx.has_any(&["motion-safe:", "motion-reduce:"]) || ctx.reduced_motion_aware() {
        return Vec::new();
    }
    let anim = re!(r#"(?:^|[\s"'`:])(?:animate-in|animate-out|motion-preset-[a-z-]+|animate-\[|animate-bounce|animate-ping)"#);
    ctx.lines_matching(&ctx.low, anim).into_iter().take(1).collect()
}

fn font_face_blocks<'a>(ctx: &'a Ctx<'_>) -> Vec<CssBlock<'a>> {
    css_blocks(ctx).into_iter().filter(|b| b.selector.ends_with("@font-face")).collect()
}

fn font_display_missing(ctx: &Ctx) -> Vec<usize> {
    font_face_blocks(ctx).into_iter().filter(|b| !b.body.contains("font-display")).map(|b| b.line).collect()
}

fn font_no_fallback_metrics(ctx: &Ctx) -> Vec<usize> {
    if ["size-adjust", "ascent-override"].iter().any(|k| ctx.css.contains(k)) {
        return Vec::new();
    }
    font_face_blocks(ctx).into_iter().find(|b| b.body.contains("url(")).map(|b| vec![b.line]).unwrap_or_default()
}

fn render_blocking_font_import(ctx: &Ctx) -> Vec<usize> {
    ctx.lines_matching(&ctx.css, re!(r#"@import\s+(?:url\()?\s*["']?https?://fonts\.googleapis\.com"#))
}

fn weights_in_family(family: &str) -> usize {
    let spec = family.split_once('@').or_else(|| family.split_once(':')).map(|(_, s)| s);
    let Some(spec) = spec else { return 0 };
    if spec.contains("..") {
        return 0;
    }
    spec.split([';', ','])
        .filter(|w| w.len() == 3 && w.bytes().all(|b| b.is_ascii_digit()))
        .collect::<BTreeSet<_>>()
        .len()
}

fn url_has_weight_bloat(url: &str) -> bool {
    url.split(['?', '&'])
        .filter_map(|p| p.strip_prefix("family="))
        .any(|f| weights_in_family(&f.replace("%3b", ";").replace("%2c", ",")) > 4)
}

fn font_weight_bloat(ctx: &Ctx) -> Vec<usize> {
    let url = re!(r#"fonts\.googleapis\.com/css2?\?[^"'\s)<>]*"#);
    let mut v: Vec<usize> = url.find_iter(&ctx.low).filter(|m| url_has_weight_bloat(m.as_str())).map(|m| ctx.line(m.start())).collect();
    v.dedup();
    v
}

fn img_missing_dimensions(ctx: &Ctx) -> Vec<usize> {
    let width = re!(r"(?:^|\s)width\s*=");
    let height = re!(r"(?:^|\s)height\s*=");
    tags(ctx, "img")
        .into_iter()
        .filter(|t| {
            let sized = width.is_match(&t.attrs) && height.is_match(&t.attrs);
            !sized && !t.attrs.contains("aspect-") && !t.attrs.contains("{...")
        })
        .map(|t| t.line)
        .collect()
}

fn img_no_modern_format(ctx: &Ctx) -> Vec<usize> {
    if ctx.low.contains("<picture") {
        return Vec::new();
    }
    let raster = re!(r#"src\s*=\s*\{?\s*["'][^"']+\.(?:png|jpe?g)["']"#);
    tags(ctx, "img")
        .into_iter()
        .filter(|t| raster.is_match(&t.attrs) && !t.attrs.contains("srcset"))
        .map(|t| t.line)
        .collect()
}

fn next_raw_img(ctx: &Ctx) -> Vec<usize> {
    if !ctx.has_any(&["from \"next/", "from 'next/"]) {
        return Vec::new();
    }
    tags(ctx, "img").into_iter().map(|t| t.line).collect()
}

fn chart_default_palette(ctx: &Ctx) -> Vec<usize> {
    markup_re(ctx, re!(r"#8884d8\b|#82ca9d\b|#ffc658\b|#5470c6\b|#91cc75\b|#fac858\b|#5070dd\b|#b6d634\b"))
}

fn chart_no_accessible_name(ctx: &Ctx) -> Vec<usize> {
    if ctx.has_any(&["echarts.init(", "echarts-for-react", "<reactecharts"]) && !ctx.low.contains("aria") {
        return ctx.first("echarts");
    }
    if ctx.low.contains("plot.plot(") && !ctx.has_any(&["arialabel", "ariadescription", "aria-label"]) {
        return ctx.first("plot.plot(");
    }
    ctx.first("accessibilitylayer={false}")
}

fn call_bodies<'t>(text: &'t str, open_token: &str) -> Vec<(usize, &'t str)> {
    let bytes = text.as_bytes();
    let mut out = Vec::new();
    let mut from = 0;
    while let Some(rel) = text[from..].find(open_token) {
        let start = from + rel + open_token.len();
        let mut depth = 1i32;
        let mut i = start;
        while i < bytes.len() && depth > 0 {
            match bytes[i] {
                b'(' => depth += 1,
                b')' => depth -= 1,
                _ => {}
            }
            i += 1;
        }
        out.push((start, &text[start..i.max(start)]));
        from = i.max(start);
    }
    out
}

fn useframe_lines(ctx: &Ctx, pred: impl Fn(&str) -> bool) -> Vec<usize> {
    if !ctx.component() {
        return Vec::new();
    }
    let mut v = Vec::new();
    for (start, body) in call_bodies(ctx.text, "useFrame(") {
        let mut off = start;
        for l in body.split_inclusive('\n') {
            if pred(l) {
                v.push(ctx.line(off));
            }
            off += l.len();
        }
    }
    v
}

fn r3f_setstate_in_useframe(ctx: &Ctx) -> Vec<usize> {
    useframe_lines(ctx, calls_react_setter)
}

fn r3f_alloc_in_useframe(ctx: &Ctx) -> Vec<usize> {
    let alloc = re!(r"new\s+(?:THREE\.)?(?:Vector[234]|Quaternion|Euler|Matrix[34]|Color|Box3|Sphere|Raycaster|Object3D)\(");
    useframe_lines(ctx, |l| alloc.is_match(l))
}

fn webgl_uncapped_dpr(ctx: &Ctx) -> Vec<usize> {
    let re = re!(r"setpixelratio\(\s*window\.devicepixelratio\s*\)|dpr\s*=\s*\{\s*window\.devicepixelratio\s*\}|resolution\s*:\s*window\.devicepixelratio\b");
    ctx.lines_matching(&ctx.low, re)
}

fn framerate_dependent_lerp(ctx: &Ctx) -> Vec<usize> {
    if !ctx.has_any(&["useframe(", "requestanimationframe(", "ticker.add("]) {
        return Vec::new();
    }
    let lerp = re!(r"lerp\w*\([^()\n]*,\s*0?\.\d+\s*\)");
    ctx.low
        .lines()
        .enumerate()
        .filter(|(_, l)| lerp.is_match(l) && !["delta", "dt", "elapsed", "damp"].iter().any(|k| l.contains(k)))
        .map(|(i, _)| i + 1)
        .collect()
}

fn webgl_no_context_loss(ctx: &Ctx) -> Vec<usize> {
    if ctx.low.contains("webglcontextlost") {
        return Vec::new();
    }
    let creators = ["new three.webglrenderer(", "new webglrenderer(", "getcontext(\"webgl", "getcontext('webgl"];
    creators.into_iter().find(|&c| ctx.low.contains(c)).map(|c| ctx.first(c)).unwrap_or_default()
}

fn gpu_resource_leak(ctx: &Ctx) -> Vec<usize> {
    if !ctx.component() || !ctx.has_any(EFFECT_HOOKS) || ctx.has_any(&[".dispose(", ".destroy("]) {
        return Vec::new();
    }
    let gpu = re!(r"new\s+(?:three\.)?\w*(?:geometry|material|texture|webglrenderer|webglrendertarget)\(|new\s+(?:pixi\.)?application\(");
    gpu.find(&ctx.low).map(|m| vec![ctx.line(m.start())]).unwrap_or_default()
}

fn svelte_transition_no_reduced_motion(ctx: &Ctx) -> Vec<usize> {
    if ctx.ext != "svelte" || ctx.reduced_motion_aware() {
        return Vec::new();
    }
    ctx.lines_matching(&ctx.low, re!(r"\s(?:transition|in|out|animate):[a-z]")).into_iter().take(1).collect()
}

fn astro_client_load_overuse(ctx: &Ctx) -> Vec<usize> {
    if ctx.ext != "astro" {
        return Vec::new();
    }
    let offs: Vec<usize> = ctx.low.match_indices("client:load").map(|(i, _)| i).collect();
    if offs.len() >= 3 { vec![ctx.line(offs[2])] } else { Vec::new() }
}

fn toast_without_live_region(ctx: &Ctx) -> Vec<usize> {
    let announced = ["aria-live", "role=\"status\"", "role='status'", "role=\"alert\"", "role='alert'", "sonner", "react-hot-toast", "usetoast"];
    if !ctx.markup || ctx.has_any(&announced) {
        return Vec::new();
    }
    ctx.lines_matching(&ctx.low, re!(r#"\bclass(?:name)?\s*=\s*\{?\s*["'`][^"'`]*\btoast\b"#)).into_iter().take(1).collect()
}

fn animated_command_palette(ctx: &Ctx) -> Vec<usize> {
    if !ctx.has_any(&["cmdk", "commanddialog", "command.dialog"]) {
        return Vec::new();
    }
    let motion = ["animate-in", "zoom-in", "slide-in", "fade-in", "<motion.", "motion("];
    motion.into_iter().find(|&t| ctx.low.contains(t)).map(|t| ctx.first(t)).unwrap_or_default()
}

fn large_list_no_virtualization(ctx: &Ctx) -> Vec<usize> {
    let scroller = ["overflow-y-auto", "overflow-auto", "overflow-y-scroll", "overflow: auto", "overflow-y: auto"];
    let virt = ["react-virtuoso", "@tanstack/react-virtual", "@tanstack/virtual", "react-window", "virtua", "usevirtualizer", "<virtuoso"];
    if !ctx.markup || !ctx.has_any(&scroller) || ctx.has_any(&virt) || ctx.low.contains(".slice(") {
        return Vec::new();
    }
    ctx.lines_matching(&ctx.low, re!(r"\b(?:rows|logs|messages|events|items|entries|records|lines|results)\??\.map\("))
        .into_iter()
        .take(1)
        .collect()
}

type Detect = fn(&Ctx) -> Vec<usize>;

const DETECTORS: &[(&str, Detect)] = &[
    ("ui-positive-tabindex", positive_tabindex),
    ("ui-autofocus", autofocus),
    ("ui-aria-hidden-focusable", aria_hidden_focusable),
    ("ui-invalid-anchor-href", invalid_anchor_href),
    ("ui-input-missing-autocomplete", input_missing_autocomplete),
    ("ui-number-input-for-codes", number_input_for_codes),
    ("ui-autoplay-media-unmuted", autoplay_media_unmuted),
    ("ui-autoplay-loop-animation-unguarded", autoplay_loop_animation_unguarded),
    ("ui-redundant-img-alt", redundant_img_alt),
    ("ui-inline-svg-unlabeled", inline_svg_unlabeled),
    ("ui-mixed-icon-sets", mixed_icon_sets),
    ("ui-dnd-no-keyboard-sensor", dnd_no_keyboard_sensor),
    ("ui-floating-no-collision", floating_no_collision),
    ("ui-hand-rolled-modal", hand_rolled_modal),
    ("ui-testid-over-role", testid_over_role),
    ("ui-static-low-contrast", static_low_contrast),
    ("ui-oklch-out-of-srgb-gamut", oklch_out_of_srgb_gamut),
    ("ui-color-scheme-missing", color_scheme_missing),
    ("ui-theme-flash", theme_flash),
    ("ui-tailwind-conflicting-classes", tailwind_conflicting_classes),
    ("ui-classname-template-concat", classname_template_concat),
    ("ui-arbitrary-value-soup", arbitrary_value_soup),
    ("ui-z-index-arms-race", z_index_arms_race),
    ("ui-important-overuse", important_overuse),
    ("ui-slow-ui-transition", slow_ui_transition),
    ("ui-motion-token-drift", motion_token_drift),
    ("ui-overbouncy-spring", overbouncy_spring),
    ("ui-setstate-on-pointermove", setstate_on_pointermove),
    ("ui-motion-preference-override", motion_preference_override),
    ("ui-gsap-missing-cleanup", gsap_missing_cleanup),
    ("ui-lenis-dual-clock", lenis_dual_clock),
    ("ui-scroll-handler-layout-read", scroll_handler_layout_read),
    ("ui-unguarded-newer-css", unguarded_newer_css),
    ("ui-view-transition-unguarded", view_transition_unguarded),
    ("ui-hover-motion-on-touch", hover_motion_on_touch),
    ("ui-100vh-mobile-jump", vh_mobile_jump),
    ("ui-animated-number-no-tabular", animated_number_no_tabular),
    ("ui-tailwind-motion-no-safe-variant", tailwind_motion_no_safe_variant),
    ("ui-font-display-missing", font_display_missing),
    ("ui-font-no-fallback-metrics", font_no_fallback_metrics),
    ("ui-render-blocking-font-import", render_blocking_font_import),
    ("ui-font-weight-bloat", font_weight_bloat),
    ("ui-img-missing-dimensions", img_missing_dimensions),
    ("ui-img-no-modern-format", img_no_modern_format),
    ("ui-next-raw-img", next_raw_img),
    ("ui-chart-default-palette", chart_default_palette),
    ("ui-chart-no-accessible-name", chart_no_accessible_name),
    ("ui-r3f-setstate-in-useframe", r3f_setstate_in_useframe),
    ("ui-r3f-alloc-in-useframe", r3f_alloc_in_useframe),
    ("ui-webgl-uncapped-dpr", webgl_uncapped_dpr),
    ("ui-framerate-dependent-lerp", framerate_dependent_lerp),
    ("ui-webgl-no-context-loss", webgl_no_context_loss),
    ("ui-gpu-resource-leak", gpu_resource_leak),
    ("ui-svelte-transition-no-reduced-motion", svelte_transition_no_reduced_motion),
    ("ui-astro-client-load-overuse", astro_client_load_overuse),
    ("ui-toast-without-live-region", toast_without_live_region),
    ("ui-animated-command-palette", animated_command_palette),
    ("ui-large-list-no-virtualization", large_list_no_virtualization),
];

pub fn detector_ids() -> impl Iterator<Item = &'static str> {
    DETECTORS.iter().map(|(id, _)| *id)
}

fn finding(rule: &'static CraftRule, file: &str, line: usize) -> UiFinding {
    UiFinding { severity: rule.severity, rule: rule.id, file: file.to_string(), line, message: rule.message }
}

pub(crate) fn scan(rel: &str, ext: &str, cleaned: &str, low: &str, markup: bool) -> Vec<UiFinding> {
    let ctx = Ctx::new(rel, ext, cleaned, low, markup);
    let mut out = Vec::new();
    for (id, detect) in DETECTORS {
        let Some(rule) = craft_rule(id) else { continue };
        out.extend(detect(&ctx).into_iter().map(|ln| finding(rule, rel, ln)));
    }
    out
}

const UI_FRAMEWORKS: &[&str] = &["react", "vue", "svelte", "astro", "next", "solid-js", "preact", "@angular/core", "lit", "nuxt", "@sveltejs/kit"];
const BUDGET_DEPS: &[&str] = &["size-limit", "@size-limit/", "bundlesize", "bundlewatch", "@lhci/cli", "lighthouse"];
const BUDGET_FILES: &[&str] = &[".size-limit.json", ".size-limit.js", ".size-limit.cjs", "lighthouserc.json", "lighthouserc.js", "lighthouserc.cjs", ".lighthouserc.json", ".lighthouserc.js", "lighthouserc.yml", ".lighthouserc.yml", "budget.json"];
const A11Y_DEPS: &[&str] = &["axe-core", "@axe-core/", "jest-axe", "vitest-axe", "pa11y", "pa11y-ci", "@storybook/addon-a11y", "eslint-plugin-jsx-a11y", "eslint-plugin-vuejs-accessibility", "@biomejs/biome", "oxlint"];
const VISUAL_DEPS: &[&str] = &["@playwright/test", "playwright", "backstopjs", "@argos-ci/", "chromatic", "reg-suit", "loki", "@percy/", "lost-pixel"];
const VITALS_DEPS: &[&str] = &["web-vitals", "@vercel/speed-insights", "@sentry/", "@datadog/browser-rum", "@newrelic/"];

fn dep_names(pkg: &Value) -> BTreeSet<String> {
    ["dependencies", "devDependencies", "peerDependencies", "optionalDependencies"]
        .iter()
        .filter_map(|k| pkg.get(*k).and_then(Value::as_object))
        .flat_map(|m| m.keys().cloned())
        .collect()
}

fn any_dep(deps: &BTreeSet<String>, wanted: &[&str]) -> bool {
    deps.iter().any(|d| wanted.iter().any(|w| if w.ends_with('/') { d.starts_with(w) } else { d == w }))
}

pub fn scan_project(root: &Path) -> Vec<UiFinding> {
    let Ok(raw) = fs::read_to_string(root.join("package.json")) else { return Vec::new() };
    let Ok(pkg) = serde_json::from_str::<Value>(&raw) else { return Vec::new() };
    let deps = dep_names(&pkg);
    if !any_dep(&deps, UI_FRAMEWORKS) {
        return Vec::new();
    }
    let has_budget = any_dep(&deps, BUDGET_DEPS) || pkg.get("size-limit").is_some() || BUDGET_FILES.iter().any(|f| root.join(f).is_file());
    let checks = [
        ("ui-no-perf-budget", has_budget),
        ("ui-no-automated-a11y-check", any_dep(&deps, A11Y_DEPS)),
        ("ui-no-visual-regression", any_dep(&deps, VISUAL_DEPS)),
        ("ui-web-vitals-unmeasured", any_dep(&deps, VITALS_DEPS)),
    ];
    checks
        .into_iter()
        .filter(|(_, present)| !present)
        .filter_map(|(id, _)| craft_rule(id))
        .map(|r| finding(r, "package.json", 1))
        .collect()
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::ui::scan_ui;

    use crate::craft_fixtures::{self as fixtures, UI_FIXTURES as FIXTURES};

    fn rules_for(rel: &str, text: &str) -> Vec<&'static str> {
        scan_ui(rel, text).into_iter().map(|f| f.rule).collect()
    }

    #[test]
    fn frontend_motion_100_every_ui_rule_fires_on_bad_and_spares_good_fixture() {
        for (id, rel, bad, good) in FIXTURES {
            assert!(rules_for(rel, bad).contains(id), "{id} must fire on {bad:?}: {:?}", rules_for(rel, bad));
            assert!(!rules_for(rel, good).contains(id), "{id} must not fire on {good:?}");
        }
    }

    #[test]
    fn frontend_motion_100_rule_tables_detectors_and_fixtures_match_one_to_one() {
        let rules: BTreeSet<&str> = UI_CRAFT_RULES.iter().map(|r| r.id).collect();
        let detectors: BTreeSet<&str> = detector_ids().collect();
        let fixtures: BTreeSet<&str> = FIXTURES.iter().map(|f| f.0).collect();
        assert_eq!(rules, detectors);
        assert_eq!(rules, fixtures);
        assert_eq!(rules.len(), UI_CRAFT_RULES.len(), "duplicate rule ids");
        assert_eq!(fixtures.len(), FIXTURES.len(), "duplicate fixture ids");
        let project_rules: BTreeSet<&str> = UI_PROJECT_RULES.iter().map(|r| r.id).collect();
        let project_fixtures: BTreeSet<&str> = fixtures::UI_PROJECT_FIXTURES.iter().map(|f| f.0).collect();
        assert_eq!(project_rules, project_fixtures);
        assert_eq!(project_rules.len(), UI_PROJECT_RULES.len(), "duplicate project rule ids");
        assert_eq!(project_fixtures.len(), fixtures::UI_PROJECT_FIXTURES.len(), "duplicate project fixture ids");
        for r in UI_CRAFT_RULES.iter().chain(UI_PROJECT_RULES) {
            assert!(!r.sources.is_empty() && r.severity == "P1", "{} needs sources and blocking priority", r.id);
        }
    }

    #[test]
    fn frontend_motion_100_contrast_math_matches_wcag_reference_values() {
        let black = parse_color("#000").expect("hex");
        let white = parse_color("white").expect("named");
        assert!((contrast_ratio(black, white) - 21.0).abs() < 1e-9);
        let gray = parse_color("#767676").expect("hex");
        assert!((contrast_ratio(gray, white) - 4.54).abs() < 0.01);
        let ok_white = parse_color("oklch(100% 0 0)").expect("oklch");
        assert!(ok_white.iter().all(|c| (c - 1.0).abs() < 1e-3));
        assert_eq!(parse_color("rgba(0, 0, 0, 0.5)"), None);
        assert!(parse_color("rgb(0 0 0 / 100%)").is_some());
    }

    #[test]
    fn frontend_motion_100_large_text_uses_three_to_one_floor() {
        let large = ".h { color: #949494; background-color: #ffffff; font-size: 32px; }";
        assert!(!rules_for("a.css", large).contains(&"ui-static-low-contrast"));
        let body = ".p { color: #949494; background-color: #ffffff; }";
        assert!(rules_for("a.css", body).contains(&"ui-static-low-contrast"));
    }

    #[test]
    fn frontend_motion_100_project_rules_follow_package_json() {
        for (id, bad, good) in fixtures::UI_PROJECT_FIXTURES {
            let repo = crate::tests::TestRepo::new("fm100-project-rule");
            fs::write(repo.0.join("package.json"), bad).expect("write bad package");
            assert!(scan_project(&repo.0).iter().any(|f| f.rule == *id), "{id} must fire");
            fs::write(repo.0.join("package.json"), good).expect("write good package");
            assert!(!scan_project(&repo.0).iter().any(|f| f.rule == *id), "{id} must not fire");
        }
        let bare = crate::tests::TestRepo::new("fm100-project-bare");
        fs::write(bare.0.join("package.json"), r#"{"dependencies":{"react":"19.0.0"}}"#).expect("write");
        let ids: BTreeSet<&str> = scan_project(&bare.0).into_iter().map(|f| f.rule).collect();
        let expected: BTreeSet<&str> = UI_PROJECT_RULES.iter().map(|r| r.id).collect();
        assert_eq!(ids, expected);

        let tooled = crate::tests::TestRepo::new("fm100-project-tooled");
        fs::write(
            tooled.0.join("package.json"),
            r#"{"dependencies":{"react":"19.0.0","web-vitals":"5"},"devDependencies":{"size-limit":"11","@axe-core/playwright":"4","@playwright/test":"1"}}"#,
        )
        .expect("write");
        assert!(scan_project(&tooled.0).is_empty());

        let backend = crate::tests::TestRepo::new("fm100-project-backend");
        fs::write(backend.0.join("package.json"), r#"{"dependencies":{"express":"5"}}"#).expect("write");
        assert!(scan_project(&backend.0).is_empty());
    }

    #[test]
    fn frontend_motion_100_tailwind_conflicts_respect_variants_and_groups() {
        assert!(class_list_conflicts("text-sm text-lg"));
        assert!(class_list_conflicts("flex hidden"));
        assert!(!class_list_conflicts("text-sm text-slate-900"));
        assert!(!class_list_conflicts("px-2 py-4"));
        assert!(!class_list_conflicts("hidden md:flex"));
    }
}
