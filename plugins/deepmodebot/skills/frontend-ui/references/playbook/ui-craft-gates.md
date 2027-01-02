# UI craft detector reference

Run `dmb gate ui <target>`. Every finding in this catalog is P1 and makes the command exit 1, including project-level findings. No flag is required. Other UI checks retain their own priorities.

These are static project requirements, not proof of runtime behavior or WCAG conformance. Check rendered content, controls, contrast and keyboard behavior in context. Upstream sources illustrate techniques, not endorsement of Deepmode's thresholds.

Each row is a distinct finding; prefix each ID with `ui-`. Sources link to the catalog's repository identities.

| ID | Check or action | Sources |
| --- | --- | --- |
| positive-tabindex | Restore natural focus order. | [jsx-a11y](https://github.com/jsx-eslint/eslint-plugin-jsx-a11y), [Biome](https://github.com/biomejs/biome) |
| autofocus | Check unexpected focus theft. | [Biome](https://github.com/biomejs/biome) |
| aria-hidden-focusable | Remove hidden focus stops. | [axe-core](https://github.com/dequelabs/axe-core) |
| invalid-anchor-href | Use a button for actions or a real URL. | [jsx-a11y](https://github.com/jsx-eslint/eslint-plugin-jsx-a11y) |
| input-missing-autocomplete | Identify personal-data inputs with appropriate tokens. | [GOV.UK](https://github.com/alphagov/govuk-frontend) |
| number-input-for-codes | Preserve leading zeroes using text and numeric input mode. | [GOV.UK](https://github.com/alphagov/govuk-frontend) |
| autoplay-media-unmuted | Check sound and playback controls at runtime. | [WCAG](https://github.com/w3c/wcag) |
| autoplay-loop-animation-unguarded | Check pause controls and motion preference in context. | [Lottie](https://github.com/airbnb/lottie-web), [dotLottie](https://github.com/LottieFiles/dotlottie-web), [Rive](https://github.com/rive-app/rive-wasm), [anime](https://github.com/juliangarnier/anime), [animate.css](https://github.com/animate-css/animate.css) |
| redundant-img-alt | Describe content without redundant image nouns. | [jsx-a11y](https://github.com/jsx-eslint/eslint-plugin-jsx-a11y), [Oxc](https://github.com/oxc-project/oxc) |
| inline-svg-unlabeled | Label meaningful SVGs; hide decorative ones. | [Lucide](https://github.com/lucide-icons/lucide) |
| mixed-icon-sets | Review icon consistency. | [Phosphor](https://github.com/phosphor-icons/core) |
| dnd-no-keyboard-sensor | Verify keyboard drag or an equivalent action. | [dnd-kit](https://github.com/clauderic/dnd-kit) |
| floating-no-collision | Check viewport collision handling. | [Floating UI](https://github.com/floating-ui/floating-ui), [Radix](https://github.com/radix-ui/primitives) |
| hand-rolled-modal | Verify modal semantics, focus and dismissal if applicable. | [React Spectrum](https://github.com/adobe/react-spectrum), [Headless UI](https://github.com/tailwindlabs/headlessui), [Ariakit](https://github.com/ariakit/ariakit), [Zag](https://github.com/chakra-ui/zag) |
| static-low-contrast | Check rendered text contrast, including backgrounds and states. | [Color.js](https://github.com/color-js/color.js), [Leonardo](https://github.com/adobe/leonardo), [Material Color Utilities](https://github.com/material-foundation/material-color-utilities) |
| oklch-out-of-srgb-gamut | Review gamut mapping and fallback. | [OKLCH picker](https://github.com/evilmartians/oklch-picker) |
| testid-over-role | Prefer user-facing role queries where appropriate. | [Testing Library](https://github.com/testing-library/testing-library-docs) |
| color-scheme-missing | Align native controls with the theme. | [Primer](https://github.com/primer/react) |
| theme-flash | Set the initial theme before paint. | [shadcn/ui](https://github.com/shadcn-ui/ui) |
| tailwind-conflicting-classes | Resolve competing utility classes. | [tailwind-merge](https://github.com/dcastil/tailwind-merge) |
| classname-template-concat | Review conditional class conflict handling. | [CVA](https://github.com/joe-bell/cva) |
| arbitrary-value-soup | Consolidate repeated arbitrary values into tokens. | [Style Dictionary](https://github.com/style-dictionary/style-dictionary) |
| z-index-arms-race | Use a deliberate stacking scale. | [Fluent UI](https://github.com/microsoft/fluentui) |
| important-overuse | Simplify cascade and specificity. | [Stylelint](https://github.com/stylelint/stylelint) |
| slow-ui-transition | Review transitions over 700 ms against the interaction. | [Carbon](https://github.com/carbon-design-system/carbon) |
| motion-token-drift | Consolidate recurring motion values. | [Open Props](https://github.com/argyleink/open-props), [Design Tokens](https://github.com/design-tokens/community-group) |
| overbouncy-spring | Review spring bounce and damping. | [react-spring](https://github.com/pmndrs/react-spring), [Reanimated](https://github.com/software-mansion/react-native-reanimated) |
| setstate-on-pointermove | Avoid per-event React renders on pointer movement. | [Motion](https://github.com/motiondivision/motion), [use-gesture](https://github.com/pmndrs/use-gesture), [Vaul](https://github.com/emilkowalski/vaul) |
| motion-preference-override | Respect reduced-motion preference. | [Motion](https://github.com/motiondivision/motion), [AutoAnimate](https://github.com/formkit/auto-animate) |
| gsap-missing-cleanup | Revert component-scoped animations. | [GSAP](https://github.com/greensock/GSAP) |
| lenis-dual-clock | Drive smooth scroll and animation from one clock. | [Lenis](https://github.com/darkroomengineering/lenis), [Tempus](https://github.com/darkroomengineering/tempus) |
| scroll-handler-layout-read | Avoid repeated layout reads during scroll. | [Locomotive Scroll](https://github.com/locomotivemtl/locomotive-scroll) |
| unguarded-newer-css | Provide feature-detected fallback for newer CSS. | [scroll-timeline](https://github.com/flackr/scroll-timeline), [web-features](https://github.com/web-platform-dx/web-features), [BCD](https://github.com/mdn/browser-compat-data) |
| view-transition-unguarded | Feature-detect view transitions. | [next-view-transitions](https://github.com/shuding/next-view-transitions), [Turbo](https://github.com/hotwired/turbo), [Swup](https://github.com/swup/swup) |
| hover-motion-on-touch | Scope hover motion to hover-capable devices. | [Tailwind](https://github.com/tailwindlabs/tailwindcss) |
| 100vh-mobile-jump | Review dynamic viewport height and fallback. | [Tailwind](https://github.com/tailwindlabs/tailwindcss) |
| animated-number-no-tabular | Use tabular figures for changing numbers. | [Magic UI](https://github.com/magicuidesign/magicui), [Motion Primitives](https://github.com/ibelick/motion-primitives) |
| tailwind-motion-no-safe-variant | Handle reduced motion in utility animations. | [Tailwind](https://github.com/tailwindlabs/tailwindcss), [tailwindcss-motion](https://github.com/romboHQ/tailwindcss-motion) |
| font-display-missing | Set font-display for web fonts. | [Fontsource](https://github.com/fontsource/fontsource), [Inter](https://github.com/rsms/inter) |
| font-no-fallback-metrics | Review fallback font metrics and layout shift. | [Fontaine](https://github.com/made-in-common/fontaine), [Capsize](https://github.com/seek-oss/capsize) |
| render-blocking-font-import | Avoid chained Google Fonts CSS imports. | [Lighthouse](https://github.com/GoogleChrome/lighthouse) |
| font-weight-bloat | Load only needed font weights. | [Fontsource](https://github.com/fontsource/fontsource) |
| img-missing-dimensions | Reserve image space. | [Lighthouse](https://github.com/GoogleChrome/lighthouse) |
| img-no-modern-format | Review responsive and modern image formats. | [Sharp](https://github.com/lovell/sharp), [Squoosh](https://github.com/GoogleChromeLabs/squoosh) |
| next-raw-img | Review raw images in Next.js. | [Next.js](https://github.com/vercel/next.js) |
| chart-default-palette | Replace demo colors with appropriate data tokens. | [Recharts](https://github.com/recharts/recharts), [ECharts](https://github.com/apache/echarts) |
| chart-no-accessible-name | Provide a chart description. | [ECharts](https://github.com/apache/echarts), [Plot](https://github.com/observablehq/plot) |
| r3f-setstate-in-useframe | Avoid per-frame React state updates. | [R3F](https://github.com/pmndrs/react-three-fiber) |
| r3f-alloc-in-useframe | Reuse per-frame objects. | [R3F](https://github.com/pmndrs/react-three-fiber) |
| webgl-uncapped-dpr | Bound device pixel ratio where appropriate. | [drei](https://github.com/pmndrs/drei) |
| framerate-dependent-lerp | Use frame-rate-independent damping. | [maath](https://github.com/pmndrs/math) |
| webgl-no-context-loss | Handle WebGL context loss. | [PixiJS](https://github.com/pixijs/pixijs) |
| gpu-resource-leak | Dispose component-owned GPU resources. | [PixiJS](https://github.com/pixijs/pixijs) |
| svelte-transition-no-reduced-motion | Respect motion preference in transitions. | [Svelte](https://github.com/sveltejs/svelte) |
| astro-client-load-overuse | Review eager island hydration. | [Astro docs](https://github.com/withastro/docs) |
| toast-without-live-region | Announce status changes accessibly. | [Sonner](https://github.com/emilkowalski/sonner) |
| animated-command-palette | Review latency on frequent keyboard actions. | [cmdk](https://github.com/dip/cmdk) |
| large-list-no-virtualization | Consider virtualization for unbounded lists. | [TanStack Virtual](https://github.com/TanStack/virtual), [Virtuoso](https://github.com/petyosi/react-virtuoso) |
| streaming-item-live-region | Use one global live region instead of per-item live announcements. | [agentic-ui-patterns](https://github.com/vinayagrw/agentic-ui-patterns) |
| unsandboxed-genui-iframe | Sandbox srcdoc iframes without combining allow-scripts and allow-same-origin. | [agentic-ui-patterns](https://github.com/vinayagrw/agentic-ui-patterns), [ext-apps](https://github.com/modelcontextprotocol/ext-apps) |

## Project-level checks

These blocking checks run when a readable root `package.json` declares a recognized UI framework. They detect dependency or configuration markers; verify separately that budgets, visual tests, accessibility checks and field measurements actually run.

| ID | Required marker category | Sources |
| --- | --- | --- |
| ui-no-perf-budget | Bundle/performance budget | [size-limit](https://github.com/ai/size-limit), [Lighthouse CI](https://github.com/GoogleChrome/lighthouse-ci) |
| ui-no-automated-a11y-check | Automated accessibility checks | [Pa11y](https://github.com/pa11y/pa11y), [Storybook](https://github.com/storybookjs/storybook) |
| ui-no-visual-regression | Visual regression tooling | [Playwright](https://github.com/microsoft/playwright), [Argos](https://github.com/argos-ci/argos), [BackstopJS](https://github.com/garris/BackstopJS) |
| ui-web-vitals-unmeasured | Field vitals instrumentation | [web-vitals](https://github.com/GoogleChrome/web-vitals) |
