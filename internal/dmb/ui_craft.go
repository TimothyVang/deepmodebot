package dmb

import (
	"math"
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type UiCraftRule struct {
	ID       string
	Severity string
	Message  string
	Sources  []string
}

var uiCraftRules []UiCraftRule = []UiCraftRule{UiCraftRule{
	ID:       "ui-positive-tabindex",
	Severity: "P1",
	Message:  "Positive `tabIndex` breaks natural focus order; use 0 or -1 and fix DOM order.",
	Sources:  []string{"jsx-eslint/eslint-plugin-jsx-a11y", "biomejs/biome"},
}, UiCraftRule{
	ID:       "ui-autofocus",
	Severity: "P1",
	Message:  "`autoFocus` steals focus and disorients screen-reader users; focus programmatically only after explicit user intent.",
	Sources:  []string{"biomejs/biome"},
}, UiCraftRule{
	ID:       "ui-aria-hidden-focusable",
	Severity: "P1",
	Message:  "`aria-hidden=\"true\"` on a focusable element leaves a focus stop with no accessible name; remove it or add `tabIndex={-1}`/`inert`.",
	Sources:  []string{"dequelabs/axe-core"},
}, UiCraftRule{
	ID:       "ui-invalid-anchor-href",
	Severity: "P1",
	Message:  "`href=\"#\"`/`javascript:` anchors are fake buttons; use `<button>` for actions or a real URL for navigation.",
	Sources:  []string{"jsx-eslint/eslint-plugin-jsx-a11y"},
}, UiCraftRule{
	ID:       "ui-input-missing-autocomplete",
	Severity: "P1",
	Message:  "Personal-data input (email/tel/password/name) lacks `autocomplete`; set the WCAG 1.3.5 token (`email`, `tel`, `current-password`, ...).",
	Sources:  []string{"alphagov/govuk-frontend"},
}, UiCraftRule{
	ID:       "ui-number-input-for-codes",
	Severity: "P1",
	Message:  "`type=\"number\"` on a code/card/phone field mangles leading zeros and scroll-wheels values; use `type=\"text\" inputmode=\"numeric\"`.",
	Sources:  []string{"alphagov/govuk-frontend"},
}, UiCraftRule{
	ID:       "ui-autoplay-media-unmuted",
	Severity: "P1",
	Message:  "Media requests unmuted autoplay without native controls. Mute it or provide playback controls; confirm the actual audio track and duration at runtime.",
	Sources:  []string{"w3c/wcag"},
}, UiCraftRule{
	ID:       "ui-autoplay-loop-animation-unguarded",
	Severity: "P1",
	Message:  "Looping animation with no local reduced-motion check. Verify the runtime pause control or gate playback on the user's preference.",
	Sources:  []string{"airbnb/lottie-web", "LottieFiles/dotlottie-web", "rive-app/rive-wasm", "juliangarnier/anime", "animate-css/animate.css"},
}, UiCraftRule{
	ID:       "ui-redundant-img-alt",
	Severity: "P1",
	Message:  "`alt` repeats \"image/picture/photo\"; screen readers already announce images, describe the content instead.",
	Sources:  []string{"jsx-eslint/eslint-plugin-jsx-a11y", "oxc-project/oxc"},
}, UiCraftRule{
	ID:       "ui-inline-svg-unlabeled",
	Severity: "P1",
	Message:  "Inline `<svg>` needs a nonempty accessible name or `aria-hidden=\"true\"` when decorative.",
	Sources:  []string{"lucide-icons/lucide"},
}, UiCraftRule{
	ID:       "ui-mixed-icon-sets",
	Severity: "P1",
	Message:  "One file mixes icon families; stroke weights, grids and optical sizes clash. Standardize on one set.",
	Sources:  []string{"phosphor-icons/core"},
}, UiCraftRule{
	ID:       "ui-dnd-no-keyboard-sensor",
	Severity: "P1",
	Message:  "Custom drag sensor setup appears pointer-only; keep keyboard support in the active sensor list or supply an equivalent keyboard action.",
	Sources:  []string{"clauderic/dnd-kit"},
}, UiCraftRule{
	ID:       "ui-floating-no-collision",
	Severity: "P1",
	Message:  "Floating element positioned without `flip()`/`shift()`/`autoPlacement()` middleware clips at viewport edges.",
	Sources:  []string{"floating-ui/floating-ui", "radix-ui/primitives"},
}, UiCraftRule{
	ID:       "ui-hand-rolled-modal",
	Severity: "P1",
	Message:  "Check whether this full-screen overlay is a modal. If so, provide dialog semantics, focus containment and Escape dismissal.",
	Sources:  []string{"adobe/react-spectrum", "tailwindlabs/headlessui", "ariakit/ariakit", "chakra-ui/zag"},
}, UiCraftRule{
	ID:       "ui-static-low-contrast",
	Severity: "P1",
	Message:  "Declared text/background color pair is below WCAG contrast (4.5:1 body, 3:1 large text).",
	Sources:  []string{"color-js/color.js", "adobe/leonardo", "material-foundation/material-color-utilities"},
}, UiCraftRule{
	ID:       "ui-oklch-out-of-srgb-gamut",
	Severity: "P1",
	Message:  "`oklch()` color outside the sRGB gamut with no `@media (color-gamut: p3)` split clips unpredictably on sRGB screens; keep the base value in sRGB and put wide-gamut values behind the media query.",
	Sources:  []string{"evilmartians/oklch-picker"},
}, UiCraftRule{
	ID:       "ui-testid-over-role",
	Severity: "P1",
	Message:  "Test queries lean on `getByTestId` with no `getByRole`; query like a user so tests also guard accessibility.",
	Sources:  []string{"testing-library/testing-library-docs"},
}, UiCraftRule{
	ID:       "ui-color-scheme-missing",
	Severity: "P1",
	Message:  "Dark theme defined without `color-scheme`; native scrollbars, form controls and autofill stay light.",
	Sources:  []string{"primer/react"},
}, UiCraftRule{
	ID:       "ui-theme-flash",
	Severity: "P1",
	Message:  "Theme read from `localStorage` inside an effect paints the wrong theme first; apply it in a blocking inline script (next-themes pattern).",
	Sources:  []string{"shadcn-ui/ui"},
}, UiCraftRule{
	ID:       "ui-tailwind-conflicting-classes",
	Severity: "P1",
	Message:  "Conflicting Tailwind utilities in one class list (e.g. `p-2 p-4`); the winner depends on CSS order, not on your intent. Merge with `tailwind-merge`/`cn()`.",
	Sources:  []string{"dcastil/tailwind-merge"},
}, UiCraftRule{
	ID:       "ui-classname-template-concat",
	Severity: "P1",
	Message:  "Conditional classes built with template strings; use `cva` variants plus `tailwind-merge` so conflicts resolve deterministically.",
	Sources:  []string{"joe-bell/cva"},
}, UiCraftRule{
	ID:       "ui-arbitrary-value-soup",
	Severity: "P1",
	Message:  "8+ Tailwind arbitrary values (`w-[347px]`) in one file; promote repeated values to theme tokens.",
	Sources:  []string{"style-dictionary/style-dictionary"},
}, UiCraftRule{
	ID:       "ui-z-index-arms-race",
	Severity: "P1",
	Message:  "`z-index` >= 999; define a layered z-index token scale instead of escalating literals.",
	Sources:  []string{"microsoft/fluentui"},
}, UiCraftRule{
	ID:       "ui-important-overuse",
	Severity: "P1",
	Message:  "5+ `!important` declarations in one stylesheet; fix specificity/cascade layers instead.",
	Sources:  []string{"stylelint/stylelint"},
}, UiCraftRule{
	ID:       "ui-slow-ui-transition",
	Severity: "P1",
	Message:  "UI transition longer than 700 ms (slower than the slowest design-system token); product UI motion stays roughly 100-400 ms.",
	Sources:  []string{"carbon-design-system/carbon"},
}, UiCraftRule{
	ID:       "ui-motion-token-drift",
	Severity: "P1",
	Message:  "Many ad-hoc easing/duration literals and no motion tokens; define `--ease-*`/`--duration-*` tokens and reuse them.",
	Sources:  []string{"argyleink/open-props", "design-tokens/community-group"},
}, UiCraftRule{
	ID:       "ui-overbouncy-spring",
	Severity: "P1",
	Message:  "Over-bouncy spring (bounce >= 0.5, dampingRatio < 0.5, or wobbly preset) reads as a toy in product UI; keep bounce <= 0.4.",
	Sources:  []string{"pmndrs/react-spring", "software-mansion/react-native-reanimated"},
}, UiCraftRule{
	ID:       "ui-setstate-on-pointermove",
	Severity: "P1",
	Message:  "React state set on every pointer/mouse move re-renders at input rate; write to motion values/refs/`style.setProperty` instead.",
	Sources:  []string{"motiondivision/motion", "pmndrs/use-gesture", "emilkowalski/vaul"},
}, UiCraftRule{
	ID:       "ui-motion-preference-override",
	Severity: "P1",
	Message:  "Code explicitly ignores the user's reduced-motion preference; remove the override.",
	Sources:  []string{"motiondivision/motion", "formkit/auto-animate"},
}, UiCraftRule{
	ID:       "ui-gsap-missing-cleanup",
	Severity: "P1",
	Message:  "GSAP animations created in a component effect without `useGSAP`/`gsap.context().revert()` leak tweens and ScrollTriggers on unmount.",
	Sources:  []string{"greensock/GSAP"},
}, UiCraftRule{
	ID:       "ui-lenis-dual-clock",
	Severity: "P1",
	Message:  "Lenis + GSAP ticker without a single clock (`autoRaf: false`, no separate rAF loop, `gsap.ticker.lagSmoothing(0)`) desyncs smooth scroll and ScrollTrigger.",
	Sources:  []string{"darkroomengineering/lenis", "darkroomengineering/tempus"},
}, UiCraftRule{
	ID:       "ui-scroll-handler-layout-read",
	Severity: "P1",
	Message:  "Scroll handler reads layout (`getBoundingClientRect`/`offset*`) on every event; use IntersectionObserver or CSS scroll-driven animations.",
	Sources:  []string{"locomotivemtl/locomotive-scroll"},
}, UiCraftRule{
	ID:       "ui-unguarded-newer-css",
	Severity: "P1",
	Message:  "Scroll-driven animation or anchor-positioning CSS (Baseline newly available, not widely available) used without an `@supports` fallback; older browsers run the animation on the document timeline or mis-place the element.",
	Sources:  []string{"flackr/scroll-timeline", "web-platform-dx/web-features", "mdn/browser-compat-data"},
}, UiCraftRule{
	ID:       "ui-view-transition-unguarded",
	Severity: "P1",
	Message:  "`document.startViewTransition()` called without feature detection throws in unsupported browsers; guard it and fall back to an instant update.",
	Sources:  []string{"shuding/next-view-transitions", "hotwired/turbo", "swup/swup"},
}, UiCraftRule{
	ID:       "ui-hover-motion-on-touch",
	Severity: "P1",
	Message:  "`:hover` transform motion outside `@media (hover: hover)` sticks after taps on touch devices.",
	Sources:  []string{"tailwindlabs/tailwindcss"},
}, UiCraftRule{
	ID:       "ui-100vh-mobile-jump",
	Severity: "P1",
	Message:  "`100vh` jumps under mobile browser chrome; use `100svh`/`100dvh` (with a `100vh` fallback).",
	Sources:  []string{"tailwindlabs/tailwindcss"},
}, UiCraftRule{
	ID:       "ui-animated-number-no-tabular",
	Severity: "P1",
	Message:  "Animated/ticking number without `tabular-nums`; digits change width and the layout jitters.",
	Sources:  []string{"magicuidesign/magicui", "ibelick/motion-primitives"},
}, UiCraftRule{
	ID:       "ui-tailwind-motion-no-safe-variant",
	Severity: "P1",
	Message:  "Tailwind enter/attention animations with no `motion-safe:`/`motion-reduce:` variant or reduced-motion handling.",
	Sources:  []string{"tailwindlabs/tailwindcss", "romboHQ/tailwindcss-motion"},
}, UiCraftRule{
	ID:       "ui-font-display-missing",
	Severity: "P1",
	Message:  "`@font-face` without `font-display` hides text while the font loads (FOIT); set `font-display: swap` (or `optional`).",
	Sources:  []string{"fontsource/fontsource", "rsms/inter"},
}, UiCraftRule{
	ID:       "ui-font-no-fallback-metrics",
	Severity: "P1",
	Message:  "Custom web font without a metric-matched fallback (`size-adjust`/`ascent-override`); the swap shifts layout (CLS).",
	Sources:  []string{"made-in-common/fontaine", "seek-oss/capsize"},
}, UiCraftRule{
	ID:       "ui-render-blocking-font-import",
	Severity: "P1",
	Message:  "CSS `@import` of Google Fonts chains a render-blocking request; self-host or `<link rel=preconnect>` + `<link rel=stylesheet>`.",
	Sources:  []string{"GoogleChrome/lighthouse"},
}, UiCraftRule{
	ID:       "ui-font-weight-bloat",
	Severity: "P1",
	Message:  "Google Fonts request pulls more than 4 static weights; load only the weights you use or one variable axis range.",
	Sources:  []string{"fontsource/fontsource"},
}, UiCraftRule{
	ID:       "ui-img-missing-dimensions",
	Severity: "P1",
	Message:  "`<img>` without `width` and `height` (or aspect-ratio) reserves no space and causes layout shift.",
	Sources:  []string{"GoogleChrome/lighthouse"},
}, UiCraftRule{
	ID:       "ui-img-no-modern-format",
	Severity: "P1",
	Message:  "PNG/JPEG `<img>` without `srcset`/`<picture>` AVIF/WebP sources ships oversized bytes.",
	Sources:  []string{"lovell/sharp", "GoogleChromeLabs/squoosh"},
}, UiCraftRule{
	ID:       "ui-next-raw-img",
	Severity: "P1",
	Message:  "Raw `<img>` in a Next.js file; use `next/image` for sizing, lazy loading and modern formats.",
	Sources:  []string{"vercel/next.js"},
}, UiCraftRule{
	ID:       "ui-chart-default-palette",
	Severity: "P1",
	Message:  "Chart ships a library demo/default palette (`#8884d8`, `#82ca9d`, `#5470c6`, `#5070dd`); map series to brand data tokens.",
	Sources:  []string{"recharts/recharts", "apache/echarts"},
}, UiCraftRule{
	ID:       "ui-chart-no-accessible-name",
	Severity: "P1",
	Message:  "Chart has no accessible description (ECharts `aria`, Plot `ariaLabel`, Recharts `accessibilityLayer`).",
	Sources:  []string{"apache/echarts", "observablehq/plot"},
}, UiCraftRule{
	ID:       "ui-r3f-setstate-in-useframe",
	Severity: "P1",
	Message:  "React state set inside `useFrame` re-renders 60+ times per second; mutate refs instead.",
	Sources:  []string{"pmndrs/react-three-fiber"},
}, UiCraftRule{
	ID:       "ui-r3f-alloc-in-useframe",
	Severity: "P1",
	Message:  "`new Vector3()`/`Color()`/... allocated inside `useFrame` churns the GC every frame; hoist and reuse objects.",
	Sources:  []string{"pmndrs/react-three-fiber"},
}, UiCraftRule{
	ID:       "ui-webgl-uncapped-dpr",
	Severity: "P1",
	Message:  "Renderer pixel ratio follows raw `devicePixelRatio`; cap it (`Math.min(devicePixelRatio, 2)` or `dpr={[1, 2]}`).",
	Sources:  []string{"pmndrs/drei"},
}, UiCraftRule{
	ID:       "ui-framerate-dependent-lerp",
	Severity: "P1",
	Message:  "Constant-factor `lerp(a, b, 0.1)` per frame runs faster on 120 Hz screens; use delta-based damping (`damp(current, target, lambda, delta)`).",
	Sources:  []string{"pmndrs/math"},
}, UiCraftRule{
	ID:       "ui-webgl-no-context-loss",
	Severity: "P1",
	Message:  "Raw WebGL renderer without a `webglcontextlost` handler goes blank permanently after GPU resets.",
	Sources:  []string{"pixijs/pixijs"},
}, UiCraftRule{
	ID:       "ui-gpu-resource-leak",
	Severity: "P1",
	Message:  "GPU geometries/materials/textures/renderers created in a component effect are never `dispose()`d/`destroy()`ed.",
	Sources:  []string{"pixijs/pixijs"},
}, UiCraftRule{
	ID:       "ui-svelte-transition-no-reduced-motion",
	Severity: "P1",
	Message:  "Svelte transitions run without checking `prefersReducedMotion`.",
	Sources:  []string{"sveltejs/svelte"},
}, UiCraftRule{
	ID:       "ui-astro-client-load-overuse",
	Severity: "P1",
	Message:  "3+ `client:load` islands in one Astro file; hydrate below-the-fold islands with `client:visible`/`client:idle`.",
	Sources:  []string{"withastro/docs"},
}, UiCraftRule{
	ID:       "ui-toast-without-live-region",
	Severity: "P1",
	Message:  "Hand-rolled toast without `aria-live`/`role=\"status\"`; screen readers never announce it.",
	Sources:  []string{"emilkowalski/sonner"},
}, UiCraftRule{
	ID:       "ui-animated-command-palette",
	Severity: "P1",
	Message:  "Command palette animates on open; keyboard-invoked, many-times-a-day surfaces should appear instantly.",
	Sources:  []string{"dip/cmdk"},
}, UiCraftRule{
	ID:       "ui-large-list-no-virtualization",
	Severity: "P1",
	Message:  "Unbounded rows/logs/messages list rendered in a scroll container without virtualization.",
	Sources:  []string{"TanStack/virtual", "petyosi/react-virtuoso"},
}, UiCraftRule{
	ID:       "ui-no-perf-budget",
	Severity: "P1",
	Message:  "No recognized bundle/performance budget marker found in package.json or known configuration files; verify the project budget.",
	Sources:  []string{"ai/size-limit", "GoogleChrome/lighthouse-ci"},
}, UiCraftRule{
	ID:       "ui-no-automated-a11y-check",
	Severity: "P1",
	Message:  "No recognized automated accessibility tooling dependency found in package.json; verify the project's accessibility checks.",
	Sources:  []string{"pa11y/pa11y", "storybookjs/storybook"},
}, UiCraftRule{
	ID:       "ui-no-visual-regression",
	Severity: "P1",
	Message:  "No recognized visual regression tooling dependency found in package.json; verify the project's visual checks.",
	Sources:  []string{"microsoft/playwright", "argos-ci/argos", "garris/BackstopJS"},
}, UiCraftRule{
	ID:       "ui-web-vitals-unmeasured",
	Severity: "P1",
	Message:  "No recognized Core Web Vitals or RUM dependency found in package.json; verify field measurement.",
	Sources:  []string{"GoogleChrome/web-vitals"},
}}

const ucPositiveTabindex int = 0

const ucAutofocus int = 1

const ucAriaHiddenFocusable int = 2

const ucInvalidAnchorHref int = 3

const ucInputMissingAutocomplete int = 4

const ucNumberInputForCodes int = 5

const ucAutoplayMediaUnmuted int = 6

const ucAutoplayLoopAnimationUnguarded int = 7

const ucRedundantImgAlt int = 8

const ucInlineSvgUnlabeled int = 9

const ucMixedIconSets int = 10

const ucDndNoKeyboardSensor int = 11

const ucFloatingNoCollision int = 12

const ucHandRolledModal int = 13

const ucStaticLowContrast int = 14

const ucOklchOutOfSrgbGamut int = 15

const ucTestidOverRole int = 16

const ucColorSchemeMissing int = 17

const ucThemeFlash int = 18

const ucTailwindConflictingClasses int = 19

const ucClassnameTemplateConcat int = 20

const ucArbitraryValueSoup int = 21

const ucZIndexArmsRace int = 22

const ucImportantOveruse int = 23

const ucSlowUITransition int = 24

const ucMotionTokenDrift int = 25

const ucOverbouncySpring int = 26

const ucSetstateOnPointermove int = 27

const ucMotionPreferenceOverride int = 28

const ucGsapMissingCleanup int = 29

const ucLenisDualClock int = 30

const ucScrollHandlerLayoutRead int = 31

const ucUnguardedNewerCSS int = 32

const ucViewTransitionUnguarded int = 33

const ucHoverMotionOnTouch int = 34

const ucVhMobileJump int = 35

const ucAnimatedNumberNoTabular int = 36

const ucTailwindMotionNoSafeVariant int = 37

const ucFontDisplayMissing int = 38

const ucFontNoFallbackMetrics int = 39

const ucRenderBlockingFontImport int = 40

const ucFontWeightBloat int = 41

const ucImgMissingDimensions int = 42

const ucImgNoModernFormat int = 43

const ucNextRawImg int = 44

const ucChartDefaultPalette int = 45

const ucChartNoAccessibleName int = 46

const ucR3fSetstateInUseframe int = 47

const ucR3fAllocInUseframe int = 48

const ucWebglUncappedDpr int = 49

const ucFramerateDependentLerp int = 50

const ucWebglNoContextLoss int = 51

const ucGpuResourceLeak int = 52

const ucSvelteTransitionNoReducedMotion int = 53

const ucAstroClientLoadOveruse int = 54

const ucToastWithoutLiveRegion int = 55

const ucAnimatedCommandPalette int = 56

const ucLargeListNoVirtualization int = 57

const ucProjectBudget int = 58

const ucProjectA11y int = 59

const ucProjectVisual int = 60

const ucProjectVitals int = 61

var ucComponentExts []string = []string{"jsx", "tsx", "vue", "svelte", "astro"}

var ucStyleBlockExts []string = []string{"html", "htm", "vue", "svelte", "astro"}

var ucReducedMotionGuards []string = []string{"reduced-motion", "reducedmotion", "reduce-motion", "prefers-reduced"}

var ucEffectHooks []string = []string{"useeffect(", "uselayouteffect(", "onmounted(", "onmount("}

var ucSetterAllow []string = []string{"setProperty", "setAttribute", "setPointerCapture", "setTimeout", "setInterval", "setSelectionRange"}

var ucUIFrameworks []string = []string{"react", "vue", "svelte", "astro", "next", "solid-js", "preact", "@angular/core", "lit", "nuxt", "@sveltejs/kit"}

var ucBudgetDeps []string = []string{"size-limit", "@size-limit/", "bundlesize", "bundlewatch", "@lhci/cli", "lighthouse"}

var ucBudgetFiles []string = []string{".size-limit.json", ".size-limit.js", ".size-limit.cjs", "lighthouserc.json", "lighthouserc.js", "lighthouserc.cjs", ".lighthouserc.json", ".lighthouserc.js", "lighthouserc.yml", ".lighthouserc.yml", "budget.json"}

var ucA11yDeps []string = []string{"axe-core", "@axe-core/", "jest-axe", "vitest-axe", "pa11y", "pa11y-ci", "@storybook/addon-a11y", "eslint-plugin-jsx-a11y", "eslint-plugin-vuejs-accessibility", "@biomejs/biome", "oxlint"}

var ucVisualDeps []string = []string{"@playwright/test", "playwright", "backstopjs", "@argos-ci/", "chromatic", "reg-suit", "loki", "@percy/", "lost-pixel"}

var ucVitalsDeps []string = []string{"web-vitals", "@vercel/speed-insights", "@sentry/", "@datadog/browser-rum", "@newrelic/"}

var ucIcons [][]string = [][]string{[]string{"\"lucide-react", "'lucide-react", "\"lucide-vue", "'lucide-vue", "\"lucide-svelte", "'lucide-svelte", "\"@lucide/", "'@lucide/"}, []string{"\"@phosphor-icons/", "'@phosphor-icons/", "\"phosphor-react", "'phosphor-react"}, []string{"\"react-icons/", "'react-icons/"}, []string{"\"@heroicons/", "'@heroicons/"}, []string{"\"@tabler/icons", "'@tabler/icons"}, []string{"\"@radix-ui/react-icons", "'@radix-ui/react-icons"}, []string{"\"@mui/icons-material", "'@mui/icons-material"}, []string{"\"react-feather", "'react-feather"}, []string{"\"@fortawesome/", "'@fortawesome/"}, []string{"\"@iconify/", "'@iconify/"}}

type UcCtx struct {
	Low       string
	Text      string
	CSS       string
	Ext       string
	Lines     []int
	Markup    bool
	Component bool
}

func ucAny(text string, needles []string) bool {
	for _, needle := range needles {
		if strings.Contains(text, needle) {
			return true
		}
	}
	return false
}

func ucFirst(c UcCtx, needles []string) []int {
	for _, needle := range needles {
		v, v2 := rt.Find(c.Low, needle)
		if result := rt.TryOK(v, v2, rt.NotFound{}); result.Err == nil {
			return []int{craftLine(c.Lines, result.Value)}
		}
	}
	return []int{}
}

func ucMatch(text string, re Pattern) bool {
	return findRule(re, text, 0) != nil
}

func ucFirstRe(c UcCtx, text string, re Pattern) []int {
	if found := findRule(re, text, 0); found != nil {
		return []int{craftLine(c.Lines, found.Start)}
	}
	return []int{}
}

func ucUnique(rows *[]int, n int) {
	if len(*rows) == 0 || (*rows)[len(*rows)-1] != n {
		*rows = append(*rows, n)
	}
}

func ucSorted(rows []int) []int {
	sorted := slices.Clone(rows)
	rt.Sort(sorted)
	var result []int
	for _, n := range sorted {
		ucUnique(&result, n)
	}
	return result
}

// Blank non-style bytes while preserving UTF-8 offsets and newlines.
func ucCSS(ext, low string) string {
	if ext == "css" || ext == "scss" {
		return low
	}
	if !slices.Contains(ucStyleBlockExts, ext) || !strings.Contains(low, "<style") {
		return ""
	}
	buf := []byte(low)
	insideValue := false
	opening := false
	for i := range len(low) {
		if low[i] == 60 {
			if insideValue && strings.HasPrefix(low[i:], "</style") {
				insideValue = false
			}
			if !insideValue && strings.HasPrefix(low[i:], "<style") {
				opening = true
			}
		}
		if !insideValue && low[i] != 10 {
			buf[i] = 32
		}
		if opening && low[i] == 62 {
			insideValue = true
			opening = false
		}
	}
	return rt.Lossy(buf)
}

type UcTag struct {
	Attrs string
	Line  int
	End   int
}

func ucTagEnd(text string, start int) int {
	var depth int64
	var quote byte
	end := len(text)
	for i := start; i < end; i++ {
		b := text[i]
		if quote != 0 {
			if b == quote {
				quote = 0
			}
		} else if slopQuote(b) {
			quote = b
		} else if b == 123 {
			depth++
		} else if b == 125 {
			depth--
		} else if b == 62 && depth <= 0 {
			return i
		}
	}
	return len(text)
}

func ucTags(c UcCtx, name string) []UcTag {
	needle := "<" + name
	var tags []UcTag
	pos := 0
	for pos < len(c.Text) {
		v, ok := rt.Find(c.Text[pos:], needle)
		if !ok {
			break
		}
		start := pos + v
		pos = start + len(needle)
		if pos < len(c.Text) {
			b := c.Text[pos]
			if rt.IsASCIIAlnum(b) || b == 45 || b == 46 {
				continue
			}
		}
		end := ucTagEnd(c.Text, pos)
		tags = append(tags, UcTag{Attrs: c.Low[pos:end], End: end, Line: craftLine(c.Lines, start)})
	}
	return tags
}

func ucFocus(c UcCtx, rows *[][]int) {
	(*rows)[ucPositiveTabindex] = craftLinesMatching(c.Lines, c.Low, compileRule(`tabindex\s*=\s*\{?\s*["']?\s*\+?[1-9][0-9]*`))
	off := compileRule(`=\s*\{\s*false\s*\}$`)
	for _, hValue := range craftHits(c.Low, compileRule(`(?:^|\s)autofocus\b(?:\s*=\s*(?:\{[^}]*\}|["'][^"']*["']|[^\s/>]+))?`)) {
		if (c.Ext == "jsx" || c.Ext == "tsx") && ucMatch(hValue.Groups[0], off) {
			continue
		}
		v, _ := rt.Find(hValue.Groups[0], "autofocus")
		(*rows)[ucAutofocus] = append((*rows)[ucAutofocus], craftLine(c.Lines, hValue.Start+v))
	}
	hidden := compileRule(`(?i)(?:^|\s)aria-hidden\s*=\s*(?:["']true["']|\{\s*true\s*\})(?:\s|/|$)`)
	excluded := compileRule(`(?:^|\s)(?:tabindex\s*=\s*(?:["']-\d+["']|\{-\d+\})|(?:inert|disabled|hidden)(?:=\{true\})?|type\s*=\s*["']hidden["'])(?:\s|/|$)`)
	href := compileRule("(?:^|\\s)href\\s*=")
	for _, name := range []string{"button", "input", "select", "textarea", "summary", "a"} {
		for _, tag := range ucTags(c, name) {
			if (name != "a" || ucMatch(tag.Attrs, href)) && ucMatch(tag.Attrs, hidden) && !ucMatch(tag.Attrs, excluded) {
				(*rows)[ucAriaHiddenFocusable] = append((*rows)[ucAriaHiddenFocusable], tag.Line)
			}
		}
	}
	(*rows)[ucInvalidAnchorHref] = craftLinesMatching(c.Lines, c.Low, compileRule(`<a\b[^<>]*\bhref\s*=\s*\{?\s*["'](?:#|javascript:[^"']*)["']`))
	personal := compileRule(`type\s*=\s*\{?\s*["'](?:email|tel|password)["']|name\s*=\s*\{?\s*["'](?:email|phone|tel|username|password|first-?name|last-?name|full-?name|postcode|postal-?code|address)["']`)
	number := compileRule(`type\s*=\s*\{?\s*["']number["']`)
	codes := compileRule(`(?:name|id|placeholder|aria-label|autocomplete)\s*=\s*\{?\s*["'][^"']*(?:code|otp|pin|zip|postal|card|cvc|cvv|account|phone|tel|ssn|iban|routing)`)
	for _, tValue := range ucTags(c, "input") {
		if ucMatch(tValue.Attrs, personal) && !ucAny(tValue.Attrs, []string{"autocomplete", "{..."}) {
			(*rows)[ucInputMissingAutocomplete] = append((*rows)[ucInputMissingAutocomplete], tValue.Line)
		}
		if ucMatch(tValue.Attrs, number) && ucMatch(tValue.Attrs, codes) {
			(*rows)[ucNumberInputForCodes] = append((*rows)[ucNumberInputForCodes], tValue.Line)
		}
	}
}

func ucMedia(c UcCtx, rows *[][]int) {
	autoplay := compileRule(`(?:^|\s)autoplay(?:\s*=\s*(?:\{true\}|["'](?:autoplay)?["']))?(?:\s|/|$)`)
	safe := compileRule(`(?:^|\s)(?:muted|controls)(?:\s*=\s*(?:\{true\}|["'][^"']*["']))?(?:\s|/|$)`)
	for _, name := range []string{"video", "audio"} {
		for _, tValue := range ucTags(c, name) {
			if ucMatch(tValue.Attrs, autoplay) && !ucMatch(tValue.Attrs, safe) {
				(*rows)[ucAutoplayMediaUnmuted] = append((*rows)[ucAutoplayMediaUnmuted], tValue.Line)
			}
		}
	}
	ucAnimationTags(c, rows)
}

func ucAnimationTags(c UcCtx, rows *[][]int) {
	defaultOn := ucAny(c.Low, []string{"lottie-web", "lottie-react", "animejs"})
	if defaultOn || ucAny(c.Low, []string{"dotlottie", "@rive-app"}) {
		looped := compileRule(`\bloop\b(?:\s*[:=]\s*\{?\s*(?:true|-1|infinity|["']?[1-9])|\s*/?$|\s+[a-z])`)
		auto := compileRule(`\bautoplay\b(?:\s*[:=]\s*\{?\s*true|\s*/?$|\s+[a-z])`)
		stopped := compileRule(`\bautoplay\s*[:=]\s*\{?\s*false\b`)
		for _, hValue := range craftHits(c.Low, compileRule("<[a-z][a-z0-9.:-]*\\b")) {
			attrs := c.Low[hValue.End:ucTagEnd(c.Low, hValue.End)]
			if ucMatch(attrs, looped) && !ucMatch(attrs, stopped) && (defaultOn || ucMatch(attrs, auto)) && !ucAny(attrs, ucReducedMotionGuards) {
				(*rows)[ucAutoplayLoopAnimationUnguarded] = append((*rows)[ucAutoplayLoopAnimationUnguarded], craftLine(c.Lines, hValue.Start))
			}
		}
	}
	ucImages(c, rows)
}

func ucImages(c UcCtx, rows *[][]int) {
	alt := compileRule(`alt\s*=\s*\{?\s*["']([^"']*)["']`)
	word := compileRule("\\b(?:image|picture|photo)s?\\b")
	width := compileRule("(?:^|\\s)width\\s*=")
	height := compileRule("(?:^|\\s)height\\s*=")
	raster := compileRule(`src\s*=\s*\{?\s*["'][^"']+\.(?:png|jpe?g)["']`)
	next := ucAny(c.Low, []string{"from \"next/", "from 'next/"})
	picture := strings.Contains(c.Low, "<picture")
	for _, tValue := range ucTags(c, "img") {
		if found := findRule(alt, tValue.Attrs, 0); found != nil && ucMatch(found.Groups[1], word) {
			(*rows)[ucRedundantImgAlt] = append((*rows)[ucRedundantImgAlt], tValue.Line)
		}
		if !(ucMatch(tValue.Attrs, width) && ucMatch(tValue.Attrs, height)) && !ucAny(tValue.Attrs, []string{"aspect-", "{..."}) {
			(*rows)[ucImgMissingDimensions] = append((*rows)[ucImgMissingDimensions], tValue.Line)
		}
		if !picture && ucMatch(tValue.Attrs, raster) && !strings.Contains(tValue.Attrs, "srcset") {
			(*rows)[ucImgNoModernFormat] = append((*rows)[ucImgNoModernFormat], tValue.Line)
		}
		if next {
			(*rows)[ucNextRawImg] = append((*rows)[ucNextRawImg], tValue.Line)
		}
	}
	ucSvgLabels(c, rows)
}

func ucSvgLabels(c UcCtx, rows *[][]int) {
	hidden := compileRule(`(?:^|\s)aria-hidden\s*=\s*(?:["']true["']|\{\s*true\s*\})(?:\s|/|$)`)
	label := compileRule(`(?:^|\s)aria-(?:label|labelledby)\s*=\s*(?:["']\s*[^"'\s][^"']*["']|\{\s*["']\s*[^"'\s][^"']*["']\s*\})`)
	title := compileRule(`<title(?:\s[^>]*)?>\s*[^<\s][^<]*</title\s*>`)
	for _, tValue := range ucTags(c, "svg") {
		if ucMatch(tValue.Attrs, hidden) || ucMatch(tValue.Attrs, label) {
			continue
		}
		start := min(tValue.End+1, len(c.Low))
		v, ok := rt.Find(c.Low[start:], "</svg")
		if !ok {
			v = len(c.Low) - start
		}
		end := start + v
		if strings.HasSuffix(rt.Trim(tValue.Attrs), "/") || !ucMatch(c.Low[start:end], title) {
			(*rows)[ucInlineSvgUnlabeled] = append((*rows)[ucInlineSvgUnlabeled], tValue.Line)
		}
	}
}

func ucLinear(x float64) float64 {
	if x <= 0.04045 {
		return x / 12.92
	}
	return math.Exp(2.4 * math.Log((x+0.055)/1.055))
}

func ucNumber(token string, unit float64) *float64 {
	pct := strings.HasSuffix(token, "%")
	var value string
	if pct {
		value = token[:len(token)-1]
	} else {
		value = token
	}
	v, err := rt.ParseFloat(value)
	if err != nil {
		return nil
	}
	var v2 float64
	if pct {
		v2 = unit / 100.0
	} else {
		v2 = 1.0
	}
	n := v * v2
	if rt.IsFinite(n) {
		return new(n)
	}
	return nil
}

func ucChannels(v string) []string {
	if !strings.HasSuffix(v, ")") {
		return []string{}
	}
	v2, ok := rt.Find(v, "(")
	if !ok {
		return []string{}
	}
	start := v2 + 1
	parts := rt.Split(v[start:len(v)-1], "/")
	if len(parts) > 2 || len(parts) == 2 && rt.Or(ucNumber(rt.Trim(parts[1]), 1.0), 0.0) < 1.0 {
		return []string{}
	}
	return rt.Fields(rt.Replace(parts[0], ",", " "))
}

func ucClamp(x float64) float64 {
	if x < 0.0 {
		return 0.0
	}
	if x > 1.0 {
		return 1.0
	}
	return x
}

func ucCube(x float64) float64 {
	return x * x * x
}

func ucOklch(v string) []float64 {
	parts := ucChannels(v)
	if len(parts) != 3 {
		return []float64{}
	}
	found := ucNumber(parts[0], 1.0)
	if found == nil {
		return []float64{}
	}
	l := ucClamp(*found)
	found2 := ucNumber(parts[1], 0.4)
	if found2 == nil {
		return []float64{}
	}
	chroma := *found2
	var c float64
	if chroma < 0.0 {
		c = 0.0
	} else {
		c = chroma
	}
	hue := parts[2]
	for strings.HasSuffix(hue, "deg") {
		hue = hue[:len(hue)-3]
	}
	hValue, err := rt.ParseFloat(hue)
	if err != nil {
		return []float64{}
	}
	if !rt.IsFinite(hValue) {
		return []float64{}
	}
	radians := hValue * 0.017453292519943295
	a := c * math.Cos(radians)
	b := c * math.Sin(radians)
	ll := ucCube(l + 0.3963377774*a + 0.2158037573*b)
	mm := ucCube(l - 0.1055613458*a - 0.0638541728*b)
	ss := ucCube(l - 0.0894841775*a - 1.2914855480*b)
	return []float64{4.0767416621*ll - 3.3077115913*mm + 0.2309699292*ss, -1.2684380046*ll + 2.6097574011*mm - 0.3413193965*ss, -0.0041960863*ll - 0.7034186147*mm + 1.7076147010*ss}
}

func ucHex(b byte) *int {
	if b >= 48 && b <= 57 {
		return new(int(b) - 48)
	}
	if b >= 97 && b <= 102 {
		return new(int(b) - 87)
	}
	if b >= 65 && b <= 70 {
		return new(int(b) - 55)
	}
	return nil
}

func ucHexColor(v string) []float64 {
	var rgb []float64
	short := len(v) == 4 || len(v) == 5
	if !short && len(v) != 7 && len(v) != 9 {
		return []float64{}
	}
	i := 1
	for i < len(v) {
		found := ucHex(v[i])
		if found == nil {
			return []float64{}
		}
		a := *found
		if !short {
			i++
		}
		found2 := ucHex(v[i])
		if found2 == nil {
			return []float64{}
		}
		b := *found2
		n := a*16 + b
		if len(rgb) == 3 {
			if n != 255 {
				return []float64{}
			}
		} else {
			rgb = append(rgb, ucLinear(float64(n)/255.0))
		}
		i++
	}
	return rgb
}

func ucColor(value string) []float64 {
	v := rt.Trim(value)
	for strings.HasSuffix(v, "!important") {
		v = v[:len(v)-10]
	}
	v = rt.Trim(v)
	if v == "white" {
		return []float64{1.0, 1.0, 1.0}
	}
	if v == "black" {
		return []float64{0.0, 0.0, 0.0}
	}
	var rgb []float64
	if strings.HasPrefix(v, "#") {
		return ucHexColor(v)
	}
	if strings.HasPrefix(v, "rgb(") || strings.HasPrefix(v, "rgba(") {
		parts := ucChannels(v)
		if len(parts) < 3 || len(parts) > 4 || len(parts) == 4 && rt.Or(ucNumber(parts[3], 1.0), 0.0) < 1.0 {
			return []float64{}
		}
		for i := range 3 {
			found := ucNumber(parts[i], 255.0)
			if found == nil {
				return []float64{}
			}
			rgb = append(rgb, ucLinear(ucClamp(*found/255.0)))
		}
	} else if strings.HasPrefix(v, "oklch(") {
		for _, n := range ucOklch(v) {
			rgb = append(rgb, ucClamp(n))
		}
	}
	return rgb
}

func ucLum(rgb []float64) float64 {
	return 0.2126*rgb[0] + 0.7152*rgb[1] + 0.0722*rgb[2]
}

type UcDecl struct {
	Name      string
	Val       string
	Clean     string
	Important bool
}

func ucDecls(body string) []UcDecl {
	var ds []UcDecl
	for _, d := range rt.Split(body, ";") {
		i, ok := rt.Find(d, ":")
		if !ok {
			continue
		}
		val := rt.Trim(d[i+1:])
		bang, ok2 := rt.Find(val, "!")
		if !ok2 {
			bang = len(val)
		}
		ds = append(ds, UcDecl{
			Name:      rt.Trim(d[:i]),
			Val:       val,
			Clean:     rt.Trim(val[:bang]),
			Important: bang < len(val) && rt.Trim(val[bang+1:]) == "important",
		})
	}
	return ds
}

func ucLowContrast(ds []UcDecl) bool {
	fg := ""
	bg := ""
	size := ""
	weight := ""
	for _, d := range ds {
		if d.Name == "color" {
			fg = d.Val
		}
		if d.Name == "background" || d.Name == "background-color" {
			bg = d.Val
		}
		if d.Name == "font-size" {
			size = d.Val
		}
		if d.Name == "font-weight" {
			weight = d.Val
		}
	}
	a := ucColor(fg)
	b := ucColor(bg)
	if len(a) != 3 || len(b) != 3 {
		return false
	}
	var px float64
	if strings.HasSuffix(size, "px") {
		v, err := rt.ParseFloat(rt.Trim(size[:len(size)-2]))
		if err != nil {
			v = 16.0
		}
		px = v
	} else {
		px = 16.0
	}
	ok := strings.HasPrefix(weight, "bold")
	if !ok {
		v, _ := rt.ParseUint(weight, uint32(math.MaxUint32))
		ok = v >= 700
	}
	bold := ok
	var floor float64
	if px >= 24.0 || bold && px >= 18.66 {
		floor = 3.0
	} else {
		floor = 4.5
	}
	x := ucLum(a) + 0.05
	y := ucLum(b) + 0.05
	if x > y {
		return x/y < floor
	}
	return y/x < floor
}

func ucParts(s string, alternatives bool) []string {
	var out []string
	depth := 0
	start := 0
	for _, hValue := range craftHits(s, compileRule(`\(|\)|,|\b(?:or|and)\b`)) {
		tok := hValue.Groups[0]
		if tok == "(" {
			depth++
		} else if tok == ")" {
			if depth > 0 {
				depth--
			}
		} else if depth == 0 && tok != "and" == alternatives {
			out = append(out, rt.Trim(s[start:hValue.Start]))
			start = hValue.End
		}
	}
	if start > 0 {
		out = append(out, rt.Trim(s[start:]))
	}
	return out
}

func ucRequires(condition string, name, value string, depth int) bool {
	s := rt.Trim(condition)
	if depth == 0 || strings.HasPrefix(s, "not ") || strings.HasPrefix(s, "not(") {
		return false
	}
	for _, alternatives := range []bool{true, false} {
		parts := ucParts(s, alternatives)
		if !(len(parts) == 0) {
			for _, part := range parts {
				if ucRequires(part, name, value, depth-1) != alternatives {
					return !alternatives
				}
			}
			return alternatives
		}
	}
	if !strings.HasPrefix(s, "(") || !strings.HasSuffix(s, ")") {
		return false
	}
	body := rt.Trim(s[1 : len(s)-1])
	if strings.HasPrefix(body, "(") {
		return ucRequires(body, name, value, depth-1)
	}
	i, ok := rt.Find(body, ":")
	if !ok {
		return false
	}
	val := rt.Trim(body[i+1:])
	return rt.Trim(body[:i]) == name && !(val == "") && (value == "" || val == value)
}

func ucGuard(guards []string, prefixValue string, name, value string) bool {
	for _, guard := range guards {
		if strings.HasPrefix(guard, prefixValue) && ucRequires(guard[len(prefixValue):], name, value, 32) {
			return true
		}
	}
	return false
}

func ucReset(ds []UcDecl, names []string, fallback bool) bool {
	none := fallback
	priority := false
	for _, d := range ds {
		if slices.Contains(names, d.Name) && (!priority || d.Important) {
			none = d.Important && d.Clean == "none"
			priority = d.Important
		}
	}
	return none
}

func ucTransform(ds []UcDecl, guards []string) bool {
	props := []string{"transform", "-webkit-transform", "transform-origin", "-webkit-transform-origin", "translate", "scale", "rotate"}
	standard := []string{"transition", "transition-property"}
	vendor := []string{"-webkit-transition", "-webkit-transition-property"}
	reset := ucReset(ds, standard, false) && ucReset(ds, vendor, true) && ucGuard(guards, "@media", "prefers-reduced-motion", "reduce")
	for _, d := range ds {
		if slices.Contains(props, d.Name) {
			if !reset || strings.HasSuffix(d.Name, "-origin") || !ucReset(ds, []string{d.Name}, false) {
				return true
			}
		} else if !reset && (slices.Contains(standard, d.Name) || slices.Contains(vendor, d.Name)) {
			for _, token := range rt.Fields(rt.Replace(d.Clean, ",", " ")) {
				if slices.Contains(props, token) {
					return true
				}
			}
		}
	}
	return false
}

func ucHeight(ds []UcDecl, prop string) bool {
	for _, d := range ds {
		if d.Name == prop && ucAny(d.Val, []string{"dvh", "svh", "lvh", "fill-available"}) {
			return false
		}
	}
	return true
}

func ucBlockRules(c UcCtx, body string, open int, selector string, selectors []string, feat Pattern, metrics bool, rows *[][]int) {
	ds := ucDecls(body)
	n := craftLine(c.Lines, open)
	if ucLowContrast(ds) {
		(*rows)[ucStaticLowContrast] = append((*rows)[ucStaticLowContrast], n)
	}
	for _, hValue := range craftHits(body, feat) {
		if !ucGuard(selectors, "@supports", hValue.Groups[1], "") {
			ucUnique(&(*rows)[ucUnguardedNewerCSS], craftLine(c.Lines, open+1+hValue.Offsets[1]))
		}
	}
	if strings.Contains(selector, ":hover") && !ucGuard(selectors, "@media", "hover", "hover") && ucTransform(ds, selectors) {
		(*rows)[ucHoverMotionOnTouch] = append((*rows)[ucHoverMotionOnTouch], n)
	}
	for _, d := range ds {
		if ciIn([]string{"height", "min-height", "max-height"}, d.Name) && strings.HasPrefix(d.Val, "100vh") && ucHeight(ds, d.Name) {
			(*rows)[ucVhMobileJump] = append((*rows)[ucVhMobileJump], n)
		}
	}
	if strings.HasSuffix(selector, "@font-face") {
		if !strings.Contains(body, "font-display") {
			(*rows)[ucFontDisplayMissing] = append((*rows)[ucFontDisplayMissing], n)
		}
		if !metrics && len((*rows)[ucFontNoFallbackMetrics]) == 0 && strings.Contains(body, "url(") {
			(*rows)[ucFontNoFallbackMetrics] = append((*rows)[ucFontNoFallbackMetrics], n)
		}
	}
}

func ucBlocks(c UcCtx, rows *[][]int) {
	css := c.CSS
	var starts []int
	var selectors []string
	pos := 0
	feat := compileRule("(?:^|[\\s;{])((?:animation-timeline|animation-range|view-timeline(?:-name)?|scroll-timeline(?:-name)?|timeline-scope|anchor-name|position-anchor|position-try(?:-fallbacks)?))\\s*:")
	metrics := ucAny(css, []string{"size-adjust", "ascent-override"})
	for i := range len(css) {
		b := css[i]
		if b == 123 {
			starts = append(starts, i)
			selectors = append(selectors, rt.Trim(css[pos:i]))
			pos = i + 1
		} else if b == 59 {
			pos = i + 1
		} else if b == 125 {
			pos = i + 1
			open, ok := rt.Pop(&starts)
			if !ok {
				continue
			}
			selector, ok2 := rt.Pop(&selectors)
			if !ok2 {
				continue
			}
			body := css[open+1 : i]
			if strings.Contains(body, "{") {
				continue
			}
			ucBlockRules(c, body, open, selector, selectors, feat, metrics, rows)
		}
	}
}

func ucConflictGroup(tok string, groups []Pattern) *string {
	names := []string{"", "text-size", "font-weight", "rounded", "display", "position"}
	for i := range len(groups) {
		if found := findRule(groups[i], tok, 0); found != nil {
			if i == 0 {
				return new(found.Groups[1])
			}
			return new(names[i])
		}
	}
	return nil
}

func ucConflict(list string, groups []Pattern) bool {
	var seen rt.Map[string, string]
	for _, tok := range rt.Fields(list) {
		if strings.Contains(tok, ":") || strings.HasPrefix(tok, "!") {
			continue
		}
		found := ucConflictGroup(tok, groups)
		if found == nil {
			continue
		}
		name := *found
		v, v2 := seen.Get(name)
		if result := rt.TryOK(v, v2, rt.NotFound{}); result.Err == nil && result.Value != tok {
			return true
		}
		seen.Insert(name, tok)
	}
	return false
}

func ucUnsafeMotion(list string, anim Pattern) bool {
	unsafeMotion := false
	for _, tok := range rt.Fields(list) {
		parts := rt.Split(tok, ":")
		if slices.Contains(parts, "motion-reduce") {
			return false
		}
		if !slices.Contains(parts, "motion-safe") && ucMatch(parts[len(parts)-1], anim) {
			unsafeMotion = true
		}
	}
	return unsafeMotion
}

func ucTailwind(c UcCtx, rows *[][]int) {
	groups := []Pattern{compileRule("^-?(p|px|py|pt|pr|pb|pl|ps|pe|m|mx|my|mt|mr|mb|ml|ms|me|gap|gap-x|gap-y|w|h|min-w|min-h|max-w|max-h|size|leading|tracking|opacity|z|inset|top|right|bottom|left)-[^-\\s]"), compileRule("^text-(?:xs|sm|base|lg|xl|[2-9]xl)$"), compileRule("^font-(?:thin|extralight|light|normal|medium|semibold|bold|extrabold|black)$"), compileRule("^rounded(?:-(?:none|xs|sm|md|lg|xl|2xl|3xl|4xl|full))?$"), compileRule("^(?:block|inline-block|inline|flex|inline-flex|grid|inline-grid|hidden|contents|table)$"), compileRule("^(?:static|fixed|absolute|relative|sticky)$")}
	for _, hValue := range craftHits(c.Low, compileRule("\\bclass(?:name)?\\s*=\\s*(?:\\{\\s*)?[\"'`]([^\"'`{}$]*)[\"'`]")) {
		if ucConflict(hValue.Groups[1], groups) {
			ucUnique(&(*rows)[ucTailwindConflictingClasses], craftLine(c.Lines, hValue.Start))
		}
	}
	(*rows)[ucClassnameTemplateConcat] = craftLinesMatching(c.Lines, c.Low, compileRule("classname\\s*=\\s*\\{\\s*`[^`]*\\$\\{[^`]*(?:\\?|&&)"))
	arbitrary := craftHits(c.Low, compileRule("(?:^|[\\s\"'`:])-?[a-z][a-z0-9-]*-\\[[^\\]\\s\"'`]+\\]"))
	if len(arbitrary) >= 8 {
		(*rows)[ucArbitraryValueSoup] = append((*rows)[ucArbitraryValueSoup], craftLine(c.Lines, arbitrary[0].Start))
	}
	for _, hValue2 := range craftHits(c.Low, compileRule(`\bz-\[(\d+)\]`)) {
		v, _ := rt.ParseCount(hValue2.Groups[1])
		if v >= 999 {
			(*rows)[ucZIndexArmsRace] = append((*rows)[ucZIndexArmsRace], craftLine(c.Lines, hValue2.Start))
		}
	}
	anim := compileRule("^(?:animate-in|animate-out|motion-preset-[a-z-]+|animate-\\[|animate-bounce|animate-ping)")
	for _, hValue3 := range craftHits(c.Low, compileRule("\\bclass(?:name)?\\s*=\\s*(?:\\{\\s*)?[\"'`]([^\"'`]*)[\"'`]")) {
		if ucUnsafeMotion(hValue3.Groups[1], anim) {
			(*rows)[ucTailwindMotionNoSafeVariant] = append((*rows)[ucTailwindMotionNoSafeVariant], craftLine(c.Lines, hValue3.Start))
		}
	}
}

func ucDuration(s string, duration Pattern) *float64 {
	for _, token := range rt.Fields(s) {
		if found := findRule(duration, token, 0); found != nil {
			n, err := rt.ParseFloat(found.Groups[1])
			if err != nil {
				continue
			}
			var v float64
			if found.Groups[2] == "s" {
				v = n * 1000.0
			} else {
				v = n
			}
			return new(v)
		}
	}
	return nil
}

func ucStyles(c UcCtx, rows *[][]int) {
	if !strings.Contains(c.CSS, "color-gamut") {
		for _, hValue := range craftHits(c.CSS, compileRule("oklch\\([^)]*\\)")) {
			for _, n := range ucOklch(hValue.Groups[0]) {
				if n < -0.001 || n > 1.001 {
					ucUnique(&(*rows)[ucOklchOutOfSrgbGamut], craftLine(c.Lines, hValue.Start))
					break
				}
			}
		}
	}
	if !ucMatch(c.CSS, compileRule("(?:^|[^-\\w])color-scheme\\s*:")) {
		(*rows)[ucColorSchemeMissing] = ucFirstRe(c, c.CSS, compileRule(`prefers-color-scheme:\s*dark|\.dark\s*[{,]|\[data-theme=["']?dark`))
	}
	for _, hValue := range craftHits(c.CSS, compileRule(`z-index\s*:\s*(\d+)`)) {
		v, _ := rt.ParseCount(hValue.Groups[1])
		if v >= 999 {
			(*rows)[ucZIndexArmsRace] = append((*rows)[ucZIndexArmsRace], craftLine(c.Lines, hValue.Start))
		}
	}
	if len(rt.Split(c.CSS, "!important")) > 5 {
		v, _ := rt.Find(c.CSS, "!important")
		(*rows)[ucImportantOveruse] = append((*rows)[ucImportantOveruse], craftLine(c.Lines, v))
	}
	(*rows)[ucRenderBlockingFontImport] = craftLinesMatching(c.Lines, c.CSS, compileRule(`@import\s+(?:url\()?\s*["']?https?://fonts\.googleapis\.com`))
	ucMotionStyles(c, rows)
}

func ucMotionStyles(c UcCtx, rows *[][]int) {
	duration := compileRule(`^(\d*\.?\d+)(ms|s)$`)
	for _, hValue := range craftHits(c.CSS, compileRule("(?:^|[\\s;{])transition(?:-duration)?\\s*:([^;}]*)")) {
		for _, part := range rt.Split(hValue.Groups[1], ",") {
			if rt.Or(ucDuration(part, duration), 0.0) > 700.0 {
				(*rows)[ucSlowUITransition] = append((*rows)[ucSlowUITransition], craftLine(c.Lines, hValue.Start))
				break
			}
		}
	}
	if ucAny(c.CSS, []string{"--ease", "--duration", "--motion", "--transition"}) {
		return
	}
	var beziers rt.Set[string]
	var durations rt.Set[string]
	for _, hValue2 := range craftHits(c.CSS, compileRule("cubic-bezier\\([^)]*\\)")) {
		beziers.Insert(strings.Join(rt.Fields(hValue2.Groups[0]), ""))
	}
	for _, hValue3 := range craftHits(c.CSS, compileRule("(?:transition|animation)(?:-duration)?\\s*:([^;}]*)")) {
		for _, part := range rt.Split(hValue3.Groups[1], ",") {
			if found := ucDuration(part, duration); found != nil {
				durations.Insert(rt.ShowFloat(*found))
			}
		}
	}
	if beziers.Len() >= 4 || durations.Len() >= 6 {
		anchor, ok := rt.Find(c.CSS, "cubic-bezier(")
		if !ok {
			v, _ := rt.Find(c.CSS, "transition")
			anchor = v
		}
		(*rows)[ucMotionTokenDrift] = append((*rows)[ucMotionTokenDrift], craftLine(c.Lines, anchor))
	}
}

func ucSetter(text string, setter Pattern) bool {
	for _, hValue := range craftHits(text, setter) {
		if !slices.Contains(ucSetterAllow, hValue.Groups[1]) {
			return true
		}
	}
	return false
}

func ucNum(text string, re Pattern, fallback float64) float64 {
	if found := findRule(re, text, 0); found != nil {
		v, err := rt.ParseFloat(found.Groups[1])
		if err != nil {
			v = fallback
		}
		return v
	}
	return fallback
}

func ucSlowTransition(line string, duration Pattern) bool {
	if !strings.Contains(line, "transition") {
		return false
	}
	for _, hValue := range craftHits(line, duration) {
		v, _ := rt.ParseUint(hValue.Groups[1], uint32(math.MaxUint32))
		if v > 700 {
			return true
		}
	}
	return false
}

func ucLineChecks(c UcCtx, rows *[][]int) {
	duration := compileRule(`\bduration-(\d+)\b`)
	bounce := compileRule(`\bbounce\s*:\s*(\d*\.?\d+)`)
	damping := compileRule(`dampingratio\s*:\s*(\d*\.?\d+)`)
	setter := compileRule(`(?:^|[^.\w])(set[A-Z]\w*)\(`)
	handler := compileRule(`onmousemove|onpointermove|["']mousemove["']|["']pointermove["']`)
	lerp := compileRule(`lerp\w*\([^()\n]*,\s*0?\.\d+\s*\)`)
	frame := ucAny(c.Low, []string{"useframe(", "requestanimationframe(", "ticker.add("})
	raw := rt.Split(c.Text, "\n")
	lines := rt.Split(c.Low, "\n")
	for i := range len(lines) {
		l := lines[i]
		if c.Markup && ucSlowTransition(l, duration) {
			(*rows)[ucSlowUITransition] = append((*rows)[ucSlowUITransition], i+1)
		}
		if strings.Contains(l, "config.wobbly") || strings.Contains(l, "bounce") && ucNum(l, bounce, 0.0) >= 0.5 || strings.Contains(l, "dampingratio") && ucNum(l, damping, 1.0) < 0.5 {
			(*rows)[ucOverbouncySpring] = append((*rows)[ucOverbouncySpring], i+1)
		}
		if c.Component && strings.Contains(l, "move") && ucMatch(l, handler) {
			end := min(len(raw), i+4)
			for j := i; j < end; j++ {
				if ucSetter(raw[j], setter) {
					(*rows)[ucSetstateOnPointermove] = append((*rows)[ucSetstateOnPointermove], i+1)
					break
				}
			}
		}
		if frame && strings.Contains(l, "lerp") && ucMatch(l, lerp) && !ucAny(l, []string{"delta", "dt", "elapsed", "damp"}) {
			(*rows)[ucFramerateDependentLerp] = append((*rows)[ucFramerateDependentLerp], i+1)
		}
	}
	ucFrameCallbacks(c, setter, rows)
}

func ucFrameCallbacks(c UcCtx, setter Pattern, rows *[][]int) {
	if !c.Component || !strings.Contains(c.Text, "useFrame(") {
		return
	}
	alloc := compileRule(`new\s+(?:THREE\.)?(?:Vector[234]|Quaternion|Euler|Matrix[34]|Color|Box3|Sphere|Raycaster|Object3D)\(`)
	for _, call := range craftCallBodies(c.Text, compileRule("\\buseFrame\\(")) {
		off := call.Offset + 9
		for _, line := range rt.Split(call.Body, "\n") {
			if ucSetter(line, setter) {
				(*rows)[ucR3fSetstateInUseframe] = append((*rows)[ucR3fSetstateInUseframe], craftLine(c.Lines, off))
			}
			if ucMatch(line, alloc) {
				(*rows)[ucR3fAllocInUseframe] = append((*rows)[ucR3fAllocInUseframe], craftLine(c.Lines, off))
			}
			off += len(line) + 1
		}
	}
}

func ucFontBloat(url string) bool {
	for _, part := range rt.Split(rt.Replace(url, "?", "&"), "&") {
		if !strings.HasPrefix(part, "family=") {
			continue
		}
		f := rt.Replace(rt.Replace(part[7:], "%3b", ";"), "%2c", ",")
		i, ok := rt.Find(f, "@")
		if !ok {
			v, ok2 := rt.Find(f, ":")
			if !ok2 {
				continue
			}
			i = v
		}
		spec := f[i+1:]
		if strings.Contains(spec, "..") {
			continue
		}
		var weights rt.Set[string]
		for _, w := range rt.Split(rt.Replace(spec, ",", ";"), ";") {
			if len(w) == 3 && rgDigits(w) {
				weights.Insert(w)
			}
		}
		if weights.Len() > 4 {
			return true
		}
	}
	return false
}

func ucMarkup(c UcCtx, rows *[][]int) {
	if strings.Contains(c.Low, "onclick") && !ucAny(c.Low, []string{"dialog", "aria-modal", "drawer", "sheet", "popover"}) {
		(*rows)[ucHandRolledModal] = ucFirstRe(c, c.Low, compileRule("\\bfixed\\b[^\"'`\\n]*\\binset-0\\b|\\binset-0\\b[^\"'`\\n]*\\bfixed\\b"))
	}
	if ucAny(c.Low, []string{"addeventlistener(\"scroll\"", "addeventlistener('scroll'", "onscroll=", "window.onscroll"}) && !strings.Contains(c.Low, "intersectionobserver") {
		(*rows)[ucScrollHandlerLayoutRead] = ucFirstRe(c, c.Low, compileRule(`getboundingclientrect\(|\.offset(?:top|left|height|width)\b`))
	}
	if !ucAny(c.Low, []string{"tabular-nums", "font-variant-numeric", "tnum"}) {
		(*rows)[ucAnimatedNumberNoTabular] = ucFirst(c, []string{"<numberflow", "numberticker", "countup", "animatednumber", "usecountup", "slidingnumber"})
	}
	(*rows)[ucChartDefaultPalette] = craftLinesMatching(c.Lines, c.Low, compileRule(`#8884d8\b|#82ca9d\b|#ffc658\b|#5470c6\b|#91cc75\b|#fac858\b|#5070dd\b|#b6d634\b`))
	if !ucAny(c.Low, []string{"aria-live", "role=\"status\"", "role='status'", "role=\"alert\"", "role='alert'", "sonner", "react-hot-toast", "usetoast"}) {
		(*rows)[ucToastWithoutLiveRegion] = ucFirstRe(c, c.Low, compileRule("\\bclass(?:name)?\\s*=\\s*\\{?\\s*[\"'`][^\"'`]*\\btoast\\b"))
	}
	scroll := ucAny(c.Low, []string{"overflow-y-auto", "overflow-auto", "overflow-y-scroll", "overflow: auto", "overflow-y: auto"})
	if scroll && !ucAny(c.Low, []string{"react-virtuoso", "@tanstack/react-virtual", "@tanstack/virtual", "react-window", "virtua", "usevirtualizer", "<virtuoso", ".slice("}) {
		(*rows)[ucLargeListNoVirtualization] = ucFirstRe(c, c.Low, compileRule(`\b(?:rows|logs|messages|events|items|entries|records|lines|results)\??\.map\(`))
	}
}

func ucLibraries(c UcCtx, rel string, rows *[][]int) {
	var icons []int
	for _, family := range ucIcons {
		first := len(c.Low)
		for _, needle := range family {
			v, ok := rt.Find(c.Low, needle)
			if !ok {
				v = first
			}
			first = min(first, v)
		}
		if first < len(c.Low) {
			icons = append(icons, first)
		}
	}
	if len(icons) >= 2 {
		rt.Sort(icons)
		(*rows)[ucMixedIconSets] = append((*rows)[ucMixedIconSets], craftLine(c.Lines, icons[1]))
	}
	if ucAny(c.Low, []string{"pointersensor", "mousesensor", "touchsensor"}) && !strings.Contains(c.Low, "keyboardsensor") {
		(*rows)[ucDndNoKeyboardSensor] = ucFirst(c, []string{"usesensor("})
	}
	if !ucAny(c.Low, []string{"flip(", "shift(", "autoplacement("}) {
		(*rows)[ucFloatingNoCollision] = ucFirst(c, []string{"usefloating(", "computeposition("})
	}
	if ucAny(rt.AsciiLower(rt.Replace(rel, "\\", "/")), []string{".test.", ".spec.", "__tests__/"}) && len(rt.Split(c.Low, "bytestid(")) > 3 && !strings.Contains(c.Low, "byrole(") {
		(*rows)[ucTestidOverRole] = ucFirst(c, []string{"bytestid("})
	}
	ucLibraryEffects(c, rows)
}

func ucLibraryEffects(c UcCtx, rows *[][]int) {
	if c.Component && ucAny(c.Low, ucEffectHooks) {
		(*rows)[ucThemeFlash] = craftLinesMatching(c.Lines, c.Low, compileRule("localstorage\\.getitem\\([^)]*(?:theme|color-?mode|dark)"))
		if !ucAny(c.Low, []string{"usegsap", "gsap.context(", ".revert()", ".kill()", "gsap.matchmedia("}) {
			(*rows)[ucGsapMissingCleanup] = ucFirst(c, []string{"gsap."})
		}
		if !ucAny(c.Low, []string{".dispose(", ".destroy("}) {
			(*rows)[ucGpuResourceLeak] = ucFirstRe(c, c.Low, compileRule(`new\s+(?:three\.)?\w*(?:geometry|material|texture|webglrenderer|webglrendertarget)\(|new\s+(?:pixi\.)?application\(`))
		}
	}
	(*rows)[ucMotionPreferenceOverride] = craftLinesMatching(c.Lines, c.Low, compileRule(`reducedmotion\s*[=:]\s*\{?\s*["']never["']|disrespectusermotionpreference\s*:\s*true|reducemotion\.never`))
	if strings.Contains(c.Low, "gsap.ticker.add(") && (ucMatch(c.Low, compileRule("autoraf\\s*:\\s*true")) || strings.Contains(c.Low, "requestanimationframe(") || !strings.Contains(c.Low, "lagsmoothing(0)")) {
		(*rows)[ucLenisDualClock] = ucFirst(c, []string{"new lenis("})
	}
	if !ucAny(c.Low, []string{"!document.startviewtransition", "\"startviewtransition\" in document", "'startviewtransition' in document", "document.startviewtransition?.", "typeof document.startviewtransition", "if (document.startviewtransition)", "document.startviewtransition &&"}) {
		(*rows)[ucViewTransitionUnguarded] = ucFirst(c, []string{"document.startviewtransition("})
	}
	for _, hValue := range craftHits(c.Low, compileRule(`fonts\.googleapis\.com/css2?\?[^"'\s)<>]*`)) {
		if ucFontBloat(hValue.Groups[0]) {
			ucUnique(&(*rows)[ucFontWeightBloat], craftLine(c.Lines, hValue.Start))
		}
	}
	ucCharts(c, rows)
}

func ucCharts(c UcCtx, rows *[][]int) {
	if ucAny(c.Low, []string{"echarts.init(", "echarts-for-react", "<reactecharts"}) && !strings.Contains(c.Low, "aria") {
		(*rows)[ucChartNoAccessibleName] = ucFirst(c, []string{"echarts"})
	} else if strings.Contains(c.Low, "plot.plot(") && !ucAny(c.Low, []string{"arialabel", "ariadescription", "aria-label"}) {
		(*rows)[ucChartNoAccessibleName] = ucFirst(c, []string{"plot.plot("})
	} else {
		(*rows)[ucChartNoAccessibleName] = ucFirst(c, []string{"accessibilitylayer={false}"})
	}
	(*rows)[ucWebglUncappedDpr] = craftLinesMatching(c.Lines, c.Low, compileRule(`setpixelratio\(\s*window\.devicepixelratio\s*\)|dpr\s*=\s*\{\s*window\.devicepixelratio\s*\}|resolution\s*:\s*window\.devicepixelratio\b`))
	if !strings.Contains(c.Low, "webglcontextlost") {
		(*rows)[ucWebglNoContextLoss] = ucFirst(c, []string{"new three.webglrenderer(", "new webglrenderer(", "getcontext(\"webgl", "getcontext('webgl"})
	}
	ucFrameworks(c, rows)
}

func ucFrameworks(c UcCtx, rows *[][]int) {
	if c.Ext == "svelte" {
		for _, hValue := range craftHits(c.Low, compileRule(`\s(?:transition|in|out|animate):[a-z][a-z0-9_-]*(?:\s*=\s*\{[^>]*\})?`)) {
			if !ucAny(hValue.Groups[0], ucReducedMotionGuards) {
				(*rows)[ucSvelteTransitionNoReducedMotion] = append((*rows)[ucSvelteTransitionNoReducedMotion], craftLine(c.Lines, hValue.Start))
			}
		}
	}
	if c.Ext == "astro" {
		hits := craftHits(c.Low, compileRule("client:load"))
		if len(hits) >= 3 {
			(*rows)[ucAstroClientLoadOveruse] = append((*rows)[ucAstroClientLoadOveruse], craftLine(c.Lines, hits[2].Start))
		}
	}
	if ucAny(c.Low, []string{"cmdk", "commanddialog", "command.dialog"}) {
		(*rows)[ucAnimatedCommandPalette] = ucFirst(c, []string{"animate-in", "zoom-in", "slide-in", "fade-in", "<motion.", "motion("})
	}
}

func ucFinding(i int, file string, n int) UiFinding {
	rule := uiCraftRules[i]
	return UiFinding{File: file, Line: n, Severity: rule.Severity, Rule: rule.ID, Message: rule.Message}
}

func uiCraftScan(ctx UiScanContext, ext string, cleaned, low string) []UiFinding {
	rel := ctx.Rel
	markup := ctx.Markup
	c := UcCtx{
		Low:       low,
		Text:      cleaned,
		CSS:       ucCSS(ext, low),
		Ext:       ext,
		Lines:     craftLines(cleaned),
		Markup:    markup,
		Component: slices.Contains(ucComponentExts, ext),
	}
	var rows [][]int
	for range ucProjectBudget {
		rows = append(rows, []int{})
	}
	if markup {
		ucFocus(c, &rows)
		ucMedia(c, &rows)
		ucTailwind(c, &rows)
		ucMarkup(c, &rows)
	}
	if !(c.CSS == "") {
		ucBlocks(c, &rows)
		ucStyles(c, &rows)
	}
	ucLineChecks(c, &rows)
	ucLibraries(c, rel, &rows)
	rows[ucZIndexArmsRace] = ucSorted(rows[ucZIndexArmsRace])
	rows[ucSlowUITransition] = ucSorted(rows[ucSlowUITransition])
	var findings []UiFinding
	for i := range len(rows) {
		for _, n := range rows[i] {
			findings = append(findings, ucFinding(i, rel, n))
		}
	}
	return findings
}

func ucDeps(deps, wanted []string) bool {
	for _, dep := range deps {
		for _, name := range wanted {
			if dep == name || strings.HasSuffix(name, "/") && strings.HasPrefix(dep, name) {
				return true
			}
		}
	}
	return false
}

func uiCraftProject(h *Host, root string) []UiFinding {
	raw, err := h.Fs.ReadText(nativeJoin(root, "package.json"))
	if err != nil {
		return []UiFinding{}
	}
	pkg, err := jsonx.Parse(raw)
	if err != nil {
		return []UiFinding{}
	}
	var deps []string
	for _, k := range []string{"dependencies", "devDependencies", "peerDependencies", "optionalDependencies"} {
		v, _ := pkg.Get(k)
		if v.IsObject() {
			keys := v.Keys()
			for i := range len(keys) {
				deps = append(deps, keys[i])
			}
		}
	}
	if !ucDeps(deps, ucUIFrameworks) {
		return []UiFinding{}
	}
	budget := ucDeps(deps, ucBudgetDeps) || pkg.Lookup("size-limit") != nil
	if !budget {
		for _, file := range ucBudgetFiles {
			if fileExists(h, nativeJoin(root, file)) {
				budget = true
				break
			}
		}
	}
	var out []UiFinding
	if !budget {
		out = append(out, ucFinding(ucProjectBudget, "package.json", 1))
	}
	if !ucDeps(deps, ucA11yDeps) {
		out = append(out, ucFinding(ucProjectA11y, "package.json", 1))
	}
	if !ucDeps(deps, ucVisualDeps) {
		out = append(out, ucFinding(ucProjectVisual, "package.json", 1))
	}
	if !ucDeps(deps, ucVitalsDeps) {
		out = append(out, ucFinding(ucProjectVitals, "package.json", 1))
	}
	return out
}

func ucTestLines(rel string, input, rule string) []int {
	var lines []int
	for _, finding := range uiScan(rel, input) {
		if finding.Rule == rule {
			lines = append(lines, finding.Line)
		}
	}
	return lines
}
