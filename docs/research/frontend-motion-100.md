# Frontend and motion craft references

The cohort contains the 100 distinct repository identities named by the UI and motion craft rule registries, excluding `Vincentwei1021/video-shotcraft`, which already exists in the reference catalog. Links below point to the inspected upstream material; a rule association means Deepmode cites the repository, not that upstream endorses the detector. GitHub identities and license labels were taken from the verified repository inventory; the three replacement repositories were checked through the GitHub API. `NONE` and `NOASSERTION` are not license grants. Licenses and archive status can change.

## Interpretation limits

Upstream facts below are observations of the cited sources. Deepmode rule severities, static pattern matching and numeric cutoffs are local inferences, not upstream requirements. For example, 700 ms transitions, five `!important` declarations, eight arbitrary values, three Astro islands, and 40 px motion text are Deepmode heuristics, not established limits from these sources. A static scan cannot establish runtime accessibility, visual quality, frame pacing or compliance. Negative or qualified verification remains visible below; examples, implementation details and defaults do not prove a universal rule.

## Repository evidence

### adobe/leonardo

@adobe/leonardo-contrast-colors exports createScale and contrast (packages/contrast-colors/index.js L15 and L26), and its README describes palettes generated for a desired contrast ratio (README.md L12). Upstream fact; detector implications are inferred.

[source 1](https://github.com/adobe/leonardo/blob/main/packages/contrast-colors/index.js#L15);
[source 2](https://github.com/adobe/leonardo/blob/main/packages/contrast-colors/index.js#L26);
[source 3](https://github.com/adobe/leonardo/blob/main/README.md#L12)

Deepmode associations: `ui-static-low-contrast`. GitHub license label: `Apache-2.0`.

### adobe/react-spectrum

React Aria useDialog returns role='dialog' with tabIndex -1 and deliberately does not set aria-modal; modal behavior comes from useModalOverlay (usePreventScroll, useOverlayFocusContain for focus containment, ariaHideOutside with shouldUseInert to inert sibling content) and useOverlay (isDismissable, Escape and onClose handling). Upstream evidence qualified; proposed rule not confirmed.

[source 1](https://github.com/adobe/react-spectrum/blob/main/packages/react-aria/src/dialog/useDialog.ts#L122);
[source 2](https://github.com/adobe/react-spectrum/blob/main/packages/react-aria/src/dialog/useDialog.ts#L131);
[source 3](https://github.com/adobe/react-spectrum/blob/main/packages/react-aria/src/overlays/useModalOverlay.ts#L78);
[source 4](https://github.com/adobe/react-spectrum/blob/main/packages/react-aria/src/overlays/useModalOverlay.ts#L83);
[source 5](https://github.com/adobe/react-spectrum/blob/main/packages/react-aria/src/overlays/useModalOverlay.ts#L92);
[source 6](https://github.com/adobe/react-spectrum/blob/main/packages/react-aria/src/overlays/useOverlay.ts#L33);
[source 7](https://github.com/adobe/react-spectrum/blob/main/packages/react-aria/src/overlays/useOverlay.ts#L168)

Deepmode associations: `ui-hand-rolled-modal`. GitHub license label: `Apache-2.0`.

### ai/size-limit

Size Limit runs on CI and throws an error if the JS cost exceeds the configured limit; the package.json size-limit section sets it, e.g. limit 35 kB with a path glob. Upstream fact; detector implications are inferred.

[source 1](https://github.com/ai/size-limit/blob/main/README.md#L6);
[source 2](https://github.com/ai/size-limit/blob/main/README.md#L138)

Deepmode associations: `ui-no-perf-budget`. GitHub license label: `MIT`.

### airbnb/lottie-web

AnimationItem defaults loop to true (AnimationItem.js#L43) and autoplay to true when the param is absent (AnimationItem.js#L91), and goToAndStop(value, isFrame) sets the raw frame or time and then calls pause(). Upstream fact; detector implications are inferred.

[source 1](https://github.com/airbnb/lottie-web/blob/master/player/js/animation/AnimationItem.js#L43);
[source 2](https://github.com/airbnb/lottie-web/blob/master/player/js/animation/AnimationItem.js#L89);
[source 3](https://github.com/airbnb/lottie-web/blob/master/player/js/animation/AnimationItem.js#L91);
[source 4](https://github.com/airbnb/lottie-web/blob/master/player/js/animation/AnimationItem.js#L454);
[source 5](https://github.com/airbnb/lottie-web/blob/master/README.md#L126);
[source 6](https://github.com/airbnb/lottie-web/blob/master/README.md#L139)

Deepmode associations: `ui-autoplay-loop-animation-unguarded`. GitHub license label: `MIT`.

### alphagov/govuk-frontend

The govuk input component exposes an autocomplete param rendered as the autocomplete HTML attribute, and its input.yaml documents it as 'Attribute to meet WCAG success criterion 1.3.5: Identify input purpose' with example postal-code. Upstream fact; detector implications are inferred.

[source 1](https://github.com/alphagov/govuk-frontend/blob/main/packages/govuk-frontend/src/govuk/components/input/input.yaml#L130);
[source 2](https://github.com/alphagov/govuk-frontend/blob/main/packages/govuk-frontend/src/govuk/components/input/input.yaml#L133);
[source 3](https://github.com/alphagov/govuk-frontend/blob/main/packages/govuk-frontend/src/govuk/components/input/template.njk#L52)

Deepmode associations: `ui-input-missing-autocomplete`, `ui-number-input-for-codes`. GitHub license label: `MIT`.

### animate-css/animate.css

The built stylesheet defines .animate__animated.animate__infinite (iteration-count infinite) and a print or prefers-reduced-motion block that forces animation-duration and transition-duration to 1ms and animation-iteration-count to 1 on .animate__animated. Upstream fact; detector implications are inferred.

[source 1](https://github.com/animate-css/animate.css/blob/main/animate.css#L23);
[source 2](https://github.com/animate-css/animate.css/blob/main/animate.css#L99);
[source 3](https://github.com/animate-css/animate.css/blob/main/animate.css#L106);
[source 4](https://github.com/animate-css/animate.css/blob/main/source/_base.css#L6);
[source 5](https://github.com/animate-css/animate.css/blob/main/source/_base.css#L58);
[source 6](https://github.com/animate-css/animate.css/blob/main/README.md)

Deepmode associations: `ui-autoplay-loop-animation-unguarded`. GitHub license label: `NOASSERTION`.

### apache/echarts

ECharts' aria component maps aria.description, general, series and data text into aria.label (src/component/aria/preprocessor.ts L34-L38), and the visual stage builds the description only when the top-level aria.enabled is true (src/visual/aria.ts L52). Upstream fact; detector implications are inferred.

[source 1](https://github.com/apache/echarts/blob/master/src/component/aria/preprocessor.ts#L23-L38);
[source 2](https://github.com/apache/echarts/blob/master/src/visual/aria.ts#L52);
[source 3](https://github.com/apache/echarts/blob/master/src/component/aria.ts)

Deepmode associations: `ui-chart-default-palette`, `ui-chart-no-accessible-name`. GitHub license label: `Apache-2.0`.

### argos-ci/argos

Argos describes itself as the open source visual testing platform and its backend stores screenshot diffs with review records (ScreenshotDiff and ScreenshotDiffReview models, diff-job media pipeline). Upstream fact; detector implications are inferred.

[source 1](https://github.com/argos-ci/argos/blob/main/README.md#L10);
[source 2](https://github.com/argos-ci/argos/blob/main/apps/backend/src/database/models/ScreenshotDiffReview.ts);
[source 3](https://github.com/argos-ci/argos/blob/main/apps/backend/src/media/diff-job.ts)

Deepmode associations: `ui-no-visual-regression`. GitHub license label: `MIT`.

### argyleink/open-props

Open Props defines easing tokens --ease-3 as cubic-bezier(.25, 0, .3, 1) and --ease-spring-1 through --ease-spring-5 as linear() functions, and animation tokens such as --animation-fade-in are composed from them. Upstream fact; detector implications are inferred.

[source 1](https://github.com/argyleink/open-props/blob/main/src/props.easing.css#L4);
[source 2](https://github.com/argyleink/open-props/blob/main/src/props.easing.css#L52);
[source 3](https://github.com/argyleink/open-props/blob/main/src/props.animations.css#L4)

Deepmode associations: `ui-motion-token-drift`. GitHub license label: `MIT`.

### ariakit/ariakit

Ariakit useDialog defaults modal = true and preventBodyScroll = modal, applies usePreventBodyScroll to the content element while open, and renders through usePortal; modal dialogs skip tab-order sentinels to match native dialog behavior. Upstream fact; detector implications are inferred.

[source 1](https://github.com/ariakit/ariakit/blob/main/packages/ariakit-react-components/src/dialog/dialog.tsx#L53);
[source 2](https://github.com/ariakit/ariakit/blob/main/packages/ariakit-react-components/src/dialog/dialog.tsx#L209);
[source 3](https://github.com/ariakit/ariakit/blob/main/packages/ariakit-react-components/src/dialog/dialog.tsx#L215);
[source 4](https://github.com/ariakit/ariakit/blob/main/packages/ariakit-react-components/src/dialog/dialog.tsx#L303);
[source 5](https://github.com/ariakit/ariakit/blob/main/packages/ariakit-react-components/src/dialog/dialog.tsx#L318)

Deepmode associations: `ui-hand-rolled-modal`. GitHub license label: `NONE`.

### biomejs/biome

Biome lint a11y/noAutofocus ('Enforce that autoFocus prop is not used on elements') and a11y/noPositiveTabindex ('Disallow positive values for the tabIndex property'), with WCAG 2.4.3 cited for the latter. Upstream fact; detector implications are inferred.

[source 1](https://github.com/biomejs/biome/blob/main/crates/biome_js_analyze/src/lint/a11y/no_autofocus.rs#L17);
[source 2](https://github.com/biomejs/biome/blob/main/crates/biome_js_analyze/src/lint/a11y/no_autofocus.rs#L36);
[source 3](https://github.com/biomejs/biome/blob/main/crates/biome_js_analyze/src/lint/a11y/no_positive_tabindex.rs#L23);
[source 4](https://github.com/biomejs/biome/blob/main/crates/biome_js_analyze/src/lint/a11y/no_positive_tabindex.rs#L37)

Deepmode associations: `ui-positive-tabindex`, `ui-autofocus`. GitHub license label: `Apache-2.0`.

### carbon-design-system/carbon

Carbon motion tokens define duration.fast.01 = 70 ms and duration.slow.02 = 700 ms, and separate productive and expressive easing tokens. Upstream fact; detector implications are inferred.

[source 1](https://github.com/carbon-design-system/carbon/blob/main/packages/motion/tokens/motion.tokens.json#L8);
[source 2](https://github.com/carbon-design-system/carbon/blob/main/packages/motion/tokens/motion.tokens.json#L32);
[source 3](https://github.com/carbon-design-system/carbon/blob/main/packages/motion/tokens/motion.tokens.json#L37);
[source 4](https://github.com/carbon-design-system/carbon/blob/main/packages/motion/tokens/motion.tokens.json#L44)

Deepmode associations: `ui-slow-ui-transition`. GitHub license label: `Apache-2.0`.

### chakra-ui/zag

Zag dialog machine sets modal = true by default (non-boolean prop means true) and derives trapFocus, preventScroll, closeOnInteractOutside (modal and not alertdialog), closeOnEscape = true and restoreFocus = true from it; its connect layer sets aria-modal from the modal prop. Upstream fact; detector implications are inferred.

[source 1](https://github.com/chakra-ui/zag/blob/main/packages/machines/dialog/src/dialog.machine.ts#L14);
[source 2](https://github.com/chakra-ui/zag/blob/main/packages/machines/dialog/src/dialog.machine.ts#L18);
[source 3](https://github.com/chakra-ui/zag/blob/main/packages/machines/dialog/src/dialog.machine.ts#L66);
[source 4](https://github.com/chakra-ui/zag/blob/main/packages/machines/dialog/src/dialog.connect.ts#L84)

Deepmode associations: `ui-hand-rolled-modal`. GitHub license label: `MIT`.

### clauderic/dnd-kit

The default branch is dnd-kit v2 (@dnd-kit/dom, @dnd-kit/react): defaultPreset sets sensors to [PointerSensor, KeyboardSensor]; KeyboardSensor defaults start keys ['Space','Enter'] and end keys ['Space','Enter','Tab'] with arrow-key movement, and SortableKeyboardPlugin disables the scroller during keyboard drags. Upstream evidence qualified; proposed rule not confirmed.

[source 1](https://github.com/clauderic/dnd-kit/blob/main/packages/dom/src/core/manager/manager.ts#L34);
[source 2](https://github.com/clauderic/dnd-kit/blob/main/packages/dom/src/core/sensors/keyboard/KeyboardSensor.ts#L60);
[source 3](https://github.com/clauderic/dnd-kit/blob/main/packages/dom/src/core/sensors/keyboard/KeyboardSensor.ts#L62);
[source 4](https://github.com/clauderic/dnd-kit/blob/main/packages/dom/src/sortable/plugins/SortableKeyboardPlugin.ts#L22);
[source 5](https://github.com/clauderic/dnd-kit/blob/main/apps/templates/react-sortable/src/App.jsx)

Deepmode associations: `ui-dnd-no-keyboard-sensor`. GitHub license label: `MIT`.

### color-js/color.js

contrast(background, foreground, options) dispatches on a required algorithm option to contrastWCAG21 (src/contrast/WCAG21.js L13-L24, computed as (Y1 + 0.05) / (Y2 + 0.05)) or contrastAPCA, and throws when no algorithm is named (src/contrast.js L20-L45). Upstream fact; detector implications are inferred.

[source 1](https://github.com/color-js/color.js/blob/main/src/contrast.js#L20-L45);
[source 2](https://github.com/color-js/color.js/blob/main/src/contrast/WCAG21.js#L13-L24);
[source 3](https://github.com/color-js/color.js/blob/main/src/contrast/index.js#L1-L2)

Deepmode associations: `ui-static-low-contrast`. GitHub license label: `MIT`.

### darkroomengineering/lenis

Lenis's README documents the GSAP integration: lenis.on('scroll', ScrollTrigger.update); gsap.ticker.add(time => lenis.raf(time * 1000)); gsap.ticker.lagSmoothing(0), so the GSAP ticker is the single clock driving Lenis. Upstream fact; detector implications are inferred.

[source 1](https://github.com/darkroomengineering/lenis/blob/main/README.md#L145);
[source 2](https://github.com/darkroomengineering/lenis/blob/main/README.md#L151);
[source 3](https://github.com/darkroomengineering/lenis/blob/main/README.md#L155);
[source 4](https://github.com/darkroomengineering/lenis/blob/main/README.md#L160);
[source 5](https://github.com/darkroomengineering/lenis/blob/main/README.md#L119)

Deepmode associations: `ui-lenis-dual-clock`. GitHub license label: `MIT`.

### darkroomengineering/tempus

Tempus runs one shared requestAnimationFrame loop (TempusImpl.rafId) that dispatches add() callbacks ordered by a numeric order value (priority is a deprecated alias), per framerate bucket, and absorbs patched loops via Tempus.patch with the same per-frame sampling. Upstream fact; detector implications are inferred.

[source 1](https://github.com/darkroomengineering/tempus/blob/main/packages/core/src/tempus.ts#L37);
[source 2](https://github.com/darkroomengineering/tempus/blob/main/packages/core/src/tempus.ts#L164);
[source 3](https://github.com/darkroomengineering/tempus/blob/main/packages/core/src/tempus.ts#L169);
[source 4](https://github.com/darkroomengineering/tempus/blob/main/packages/core/src/tempus.ts#L253);
[source 5](https://github.com/darkroomengineering/tempus/blob/main/packages/core/src/tempus.ts#L264)

Deepmode associations: `ui-lenis-dual-clock`. GitHub license label: `MIT`.

### dcastil/tailwind-merge

twMerge('px-2 py-1 bg-red hover:bg-dark-red', 'p-3 bg-[#B91C1C]') returns 'hover:bg-dark-red p-3 bg-[#B91C1C]': later p-3 removes px-2 and py-1, later bg-[#B91C1C] removes bg-red, and hover-variant classes are kept distinct. Upstream fact; detector implications are inferred.

[source 1](https://github.com/dcastil/tailwind-merge/blob/main/README.md#L19);
[source 2](https://github.com/dcastil/tailwind-merge/blob/main/README.md#L20)

Deepmode associations: `ui-tailwind-conflicting-classes`. GitHub license label: `MIT`.

### dequelabs/axe-core

axe rule id aria-hidden-focus has selector [aria-hidden="true"] and its all-checks are focusable-modal-open, focusable-disabled, focusable-not-tabbable, i.e. it fails when an aria-hidden=true subtree contains a focusable element. Upstream fact; detector implications are inferred.

[source 1](https://github.com/dequelabs/axe-core/blob/develop/lib/rules/aria-hidden-focus.json#L4);
[source 2](https://github.com/dequelabs/axe-core/blob/develop/lib/rules/aria-hidden-focus.json#L23)

Deepmode associations: `ui-aria-hidden-focusable`. GitHub license label: `MPL-2.0`.

### design-tokens/community-group

The DTCG 2025.10 schemas define a duration token value type (title 'Duration Value', described as milliseconds) and a cubicBezier token value type, with test fixtures for both. Upstream fact; detector implications are inferred.

[source 1](https://github.com/design-tokens/community-group/blob/main/schemas/src/2025.10/format/values/duration.json#L4);
[source 2](https://github.com/design-tokens/community-group/blob/main/schemas/src/2025.10/format/values/duration.json#L5)

Deepmode associations: `ui-motion-token-drift`. GitHub license label: `NOASSERTION`.

### dip/cmdk

cmdk is an accessible combobox command menu with no built-in enter animation; the only animation hook it documents is the --cmdk-list-height CSS variable for consumers to animate list height, and its website framer demo imports only cmdk and React. Upstream evidence qualified; proposed rule not confirmed.

[source 1](https://github.com/dip/cmdk/blob/main/README.md#L7);
[source 2](https://github.com/dip/cmdk/blob/main/README.md#L192);
[source 3](https://github.com/dip/cmdk/blob/main/README.md#L432);
[source 4](https://github.com/dip/cmdk/blob/main/cmdk/src/index.tsx#L831);
[source 5](https://github.com/dip/cmdk/blob/main/website/components/cmdk/framer.tsx#L1)

Deepmode associations: `ui-animated-command-palette`. GitHub license label: `MIT`.

### emilkowalski/sonner

Sonner's toaster renders a <section> whose aria-label defaults to 'Notifications' plus the hotkey label, with tabIndex -1, aria-live='polite', aria-relevant='additions text' and aria-atomic='false'. Upstream fact; detector implications are inferred.

[source 1](https://github.com/emilkowalski/sonner/blob/main/src/index.tsx#L625);
[source 2](https://github.com/emilkowalski/sonner/blob/main/src/index.tsx#L786);
[source 3](https://github.com/emilkowalski/sonner/blob/main/src/index.tsx#L790)

Deepmode associations: `ui-toast-without-live-region`. GitHub license label: `MIT`.

### emilkowalski/vaul

Drawer dragging updates DOM styles through set on refs. Upstream fact; detector implications are inferred.

[source 1](https://github.com/emilkowalski/vaul/blob/main/src/index.tsx#L398)

Deepmode associations: `ui-setstate-on-pointermove`. GitHub license label: `MIT`.

### evilmartians/oklch-picker

The picker's gamut handling uses the @colordx/core p3 and rec2020 plugins and a Space enum of Out, P3, Rec2020 and sRGB (lib/colors.ts L13-L14, L18, L36-L38), and the repo has no WCAG or APCA contrast computation. Upstream evidence qualified; proposed rule not confirmed.

[source 1](https://github.com/evilmartians/oklch-picker/blob/main/lib/colors.ts#L13-L18);
[source 2](https://github.com/evilmartians/oklch-picker/blob/main/lib/colors.ts#L36-L38);
[source 3](https://github.com/evilmartians/oklch-picker/blob/main/README.md#L12-L14)

Deepmode associations: `ui-oklch-out-of-srgb-gamut`. GitHub license label: `NOASSERTION`.

### excalidraw/excalidraw

Each Excalidraw element stores a numeric seed set to rest.seed ?? randomInteger() at creation, and generateRoughOptions and the RoughGenerator call both pass element.seed as options.seed, keeping roughjs shapes stable across renders. Upstream fact; detector implications are inferred.

[source 1](https://github.com/excalidraw/excalidraw/blob/master/packages/element/src/types.ts#L71);
[source 2](https://github.com/excalidraw/excalidraw/blob/master/packages/element/src/types.ts#L73);
[source 3](https://github.com/excalidraw/excalidraw/blob/master/packages/element/src/newElement.ts#L162);
[source 4](https://github.com/excalidraw/excalidraw/blob/master/packages/element/src/shape.ts#L205);
[source 5](https://github.com/excalidraw/excalidraw/blob/master/packages/element/src/shape.ts#L687)

Deepmode associations: `motion-rough-unseeded`. GitHub license label: `MIT`.

### ffmpegwasm/ffmpeg.wasm

The documented in-browser transcode runs ffmpeg.exec(['-i', 'input.webm', 'output.mp4']) with no -pix_fmt yuv420p argument, and the docs contain no yuv420p string. Upstream fact; detector implications are inferred.

[source 1](https://github.com/ffmpegwasm/ffmpeg.wasm/blob/main/apps/website/docs/getting-started/usage.md#L45);
[source 2](https://github.com/ffmpegwasm/ffmpeg.wasm/blob/main/apps/website/docs/getting-started/usage.md#L103)

Deepmode associations: `motion-encode-missing-yuv420p`. GitHub license label: `MIT`.

### flackr/scroll-timeline

The polyfill's init-polyfill.js returns early when window.ViewTimeline is already defined, while the README's CSS example uses animation-timeline: scroll(block root) with no @supports guard. Upstream fact; detector implications are inferred.

[source 1](https://github.com/flackr/scroll-timeline/blob/master/src/init-polyfill.js#L30);
[source 2](https://github.com/flackr/scroll-timeline/blob/master/README.md#L37)

Deepmode associations: `ui-unguarded-newer-css`. GitHub license label: `Apache-2.0`.

### floating-ui/floating-ui

@floating-ui/dom exports offset, autoPlacement, shift, flip and size middleware as separate exports: shift at packages/dom/src/middleware.ts#L71-L73, flip at #L81-L83, size at #L91-L93. Upstream fact; detector implications are inferred.

[source 1](https://github.com/floating-ui/floating-ui/blob/master/packages/dom/src/middleware.ts#L54);
[source 2](https://github.com/floating-ui/floating-ui/blob/master/packages/dom/src/middleware.ts#L62);
[source 3](https://github.com/floating-ui/floating-ui/blob/master/packages/dom/src/middleware.ts#L71);
[source 4](https://github.com/floating-ui/floating-ui/blob/master/packages/dom/src/middleware.ts#L81);
[source 5](https://github.com/floating-ui/floating-ui/blob/master/packages/dom/src/middleware.ts#L91)

Deepmode associations: `ui-floating-no-collision`. GitHub license label: `MIT`.

### fontsource/fontsource

packages/core/src/css/face-rule.ts defaults the display option to 'swap' (L34) and always emits font-display:<display>; into the generated @font-face (L49). Upstream fact; detector implications are inferred.

[source 1](https://github.com/fontsource/fontsource/blob/main/packages/core/src/css/face-rule.ts#L34);
[source 2](https://github.com/fontsource/fontsource/blob/main/packages/core/src/css/face-rule.ts#L49)

Deepmode associations: `ui-font-display-missing`, `ui-font-weight-bloat`. GitHub license label: `MIT`.

### formkit/auto-animate

autoAnimate skips an element when matchMedia('(prefers-reduced-motion: reduce)') matches unless config.disrespectUserMotionPreference is true, and this check is bypassed entirely when the config is a plugin. Upstream fact; detector implications are inferred.

[source 1](https://github.com/formkit/auto-animate/blob/master/src/index.ts#L1108);
[source 2](https://github.com/formkit/auto-animate/blob/master/src/index.ts#L1167);
[source 3](https://github.com/formkit/auto-animate/blob/master/src/index.ts#L1170);
[source 4](https://github.com/formkit/auto-animate/blob/master/src/index.ts#L1171)

Deepmode associations: `ui-motion-preference-override`. GitHub license label: `MIT`.

### garris/BackstopJS

BackstopJS automates visual regression testing by comparing screenshots over time; backstop test captures test screenshots and diffs them against reference screenshots. Upstream fact; detector implications are inferred.

[source 1](https://github.com/garris/BackstopJS/blob/master/README.md#L9);
[source 2](https://github.com/garris/BackstopJS/blob/master/README.md#L69)

Deepmode associations: `ui-no-visual-regression`. GitHub license label: `MIT`.

### GoogleChrome/lighthouse

Audit unsized-images treats an image as sized only if its width and height attributes are both set, or its CSS width and height are explicitly set (not auto, initial, unset, or inherit); isSizedImage reads attributeWidth/attributeHeight and isCssPropExplicitlySet filters the CSS values. Upstream fact; detector implications are inferred.

[source 1](https://github.com/GoogleChrome/lighthouse/blob/main/core/audits/unsized-images.js#L49);
[source 2](https://github.com/GoogleChrome/lighthouse/blob/main/core/audits/unsized-images.js#L59);
[source 3](https://github.com/GoogleChrome/lighthouse/blob/main/core/audits/unsized-images.js#L76)

Deepmode associations: `ui-render-blocking-font-import`, `ui-img-missing-dimensions`. GitHub license label: `Apache-2.0`.

### GoogleChrome/lighthouse-ci

lhci assert config accepts eslint-style assertions keyed by audit or category, for example categories:performance with level warn and minScore 0.9, and numeric budgets via maxNumericValue on audit ids. Upstream fact; detector implications are inferred.

[source 1](https://github.com/GoogleChrome/lighthouse-ci/blob/main/docs/configuration.md#L703);
[source 2](https://github.com/GoogleChrome/lighthouse-ci/blob/main/docs/configuration.md#L728);
[source 3](https://github.com/GoogleChrome/lighthouse-ci/blob/main/docs/configuration.md#L753)

Deepmode associations: `ui-no-perf-budget`. GitHub license label: `Apache-2.0`.

### GoogleChrome/web-vitals

The package's public entry exports onCLS, onFCP, onINP, onLCP and onTTFB with their threshold constants, and no onFID export. Upstream fact; detector implications are inferred.

[source 1](https://github.com/GoogleChrome/web-vitals/blob/main/src/index.ts#L17);
[source 2](https://github.com/GoogleChrome/web-vitals/blob/main/src/index.ts#L19);
[source 3](https://github.com/GoogleChrome/web-vitals/blob/main/src/index.ts#L20)

Deepmode associations: `ui-web-vitals-unmeasured`. GitHub license label: `Apache-2.0`.

### GoogleChromeLabs/squoosh

The repository contains AVIF encoder and decoder directories. Upstream fact; detector implications are inferred.

[source 1](https://github.com/GoogleChromeLabs/squoosh/tree/dev/codecs/avif)

Deepmode associations: `ui-img-no-modern-format`. GitHub license label: `Apache-2.0`.

### greensock/GSAP

GSAP core exposes gsap.context(func, scope), which returns a Context that collects the tweens and timelines created inside func; Context.kill(revert) reverts and removes them through each tween's revert path. Upstream fact; detector implications are inferred.

[source 1](https://github.com/greensock/GSAP/blob/master/src/gsap-core.js#L2886);
[source 2](https://github.com/greensock/GSAP/blob/master/src/gsap-core.js#L2938);
[source 3](https://github.com/greensock/GSAP/blob/master/src/gsap-core.js#L3142)

Deepmode associations: `ui-gsap-missing-cleanup`. GitHub license label: `NONE`.

### heygen-com/hyperframes

HyperFrames compositions create GSAP timelines with gsap.timeline({ paused: true }), register them on window.__timelines, and the renderer seeks each frame in headless Chrome instead of letting timelines autoplay. Upstream fact; detector implications are inferred.

[source 1](https://github.com/heygen-com/hyperframes/blob/main/README.md#L242);
[source 2](https://github.com/heygen-com/hyperframes/blob/main/README.md#L244);
[source 3](https://github.com/heygen-com/hyperframes/blob/main/README.md#L250);
[source 4](https://github.com/heygen-com/hyperframes/blob/main/packages/core/src/runtime/adapters/seek-dispatch.ts#L5)

Deepmode associations: `motion-autoplay-timeline`. GitHub license label: `Apache-2.0`.

### hotwired/turbo

Turbo enables view transitions only when the view-transition setting or meta is set and window.matchMedia('(prefers-reduced-motion: reduce)') does not match (src/core/drive/page_snapshot.js L85-L87, combined in src/core/drive/page_view.js L109-L110), and ViewTransitioner calls document.startViewTransition only when it is available (src/core/drive/view_transitioner.js L6 and the getter at L21). Upstream fact; detector implications are inferred.

[source 1](https://github.com/hotwired/turbo/blob/main/src/core/drive/page_snapshot.js#L85-L87);
[source 2](https://github.com/hotwired/turbo/blob/main/src/core/drive/page_view.js#L109-L110);
[source 3](https://github.com/hotwired/turbo/blob/main/src/core/drive/view_transitioner.js#L6);
[source 4](https://github.com/hotwired/turbo/blob/main/src/core/drive/view_transitioner.js#L21);
[source 5](https://github.com/hotwired/turbo/blob/main/src/core/drive/visit.js#L461)

Deepmode associations: `ui-view-transition-unguarded`. GitHub license label: `MIT`.

### ibelick/motion-primitives

Sliding-number uses tabular-nums and a one-character digit width. Upstream fact; detector implications are inferred.

[source 1](https://github.com/ibelick/motion-primitives/blob/main/components/core/sliding-number.tsx#L29)

Deepmode associations: `ui-animated-number-no-tabular`. GitHub license label: `MIT`.

### joe-bell/cva

The cva package exports cva and cx (cx is clsx-backed) from packages/cva/src/index.ts, giving a variant API as an alternative to string-template className branching. Upstream fact; detector implications are inferred.

[source 1](https://github.com/joe-bell/cva/blob/main/packages/cva/src/index.ts#L38)

Deepmode associations: `ui-classname-template-concat`. GitHub license label: `Apache-2.0`.

### jsx-eslint/eslint-plugin-jsx-a11y

Rule tabindex-no-positive reports a JSX tabIndex attribute whose literal value Number(...) is greater than 0 (returns early when NaN or <= 0), message 'Avoid positive integer values for tabIndex.' Upstream fact; detector implications are inferred.

[source 1](https://github.com/jsx-eslint/eslint-plugin-jsx-a11y/blob/main/src/rules/tabindex-no-positive.js#L13);
[source 2](https://github.com/jsx-eslint/eslint-plugin-jsx-a11y/blob/main/src/rules/tabindex-no-positive.js#L36);
[source 3](https://github.com/jsx-eslint/eslint-plugin-jsx-a11y/blob/main/src/rules/tabindex-no-positive.js#L39)

Deepmode associations: `ui-positive-tabindex`, `ui-invalid-anchor-href`, `ui-redundant-img-alt`. GitHub license label: `MIT`.

### juliangarnier/anime

anime.js global defaults set autoplay to true and loop to 0 (no repeat), so every animation starts immediately, and only loops when loop is true or a positive count. Upstream fact; detector implications are inferred.

[source 1](https://github.com/juliangarnier/anime/blob/master/src/core/globals.js#L45);
[source 2](https://github.com/juliangarnier/anime/blob/master/src/core/globals.js#L48);
[source 3](https://github.com/juliangarnier/anime/blob/master/README.md#L132)

Deepmode associations: `ui-autoplay-loop-animation-unguarded`. GitHub license label: `MIT`.

### locomotivemtl/locomotive-scroll

Locomotive Scroll v5 (packages/lib/package.json version 5.1.2) depends on lenis 1.3.27, uses an IntersectionObserver in core/IO.ts to track in-view elements, and calls getBoundingClientRect only inside ScrollElement._resize (a resize path); the core files I opened contain no window scroll listener. Upstream evidence qualified; proposed rule not confirmed.

[source 1](https://github.com/locomotivemtl/locomotive-scroll/blob/main/packages/lib/package.json#L3);
[source 2](https://github.com/locomotivemtl/locomotive-scroll/blob/main/packages/lib/package.json#L58);
[source 3](https://github.com/locomotivemtl/locomotive-scroll/blob/main/packages/lib/core/IO.ts#L24);
[source 4](https://github.com/locomotivemtl/locomotive-scroll/blob/main/packages/lib/core/IO.ts#L74);
[source 5](https://github.com/locomotivemtl/locomotive-scroll/blob/main/packages/lib/core/Core.ts#L5);
[source 6](https://github.com/locomotivemtl/locomotive-scroll/blob/main/packages/lib/core/ScrollElement.ts#L611)

Deepmode associations: `ui-scroll-handler-layout-read`. GitHub license label: `MIT`.

### LottieFiles/dotlottie-web

DotLottie applies autoplay and loop from config with defaults false (set_autoplay(config.autoplay ?? false), set_loop(config.loop ?? false)), and setFrame(frame) is the explicit seek method. Upstream fact; detector implications are inferred.

[source 1](https://github.com/LottieFiles/dotlottie-web/blob/main/packages/web/src/dotlottie.ts#L238);
[source 2](https://github.com/LottieFiles/dotlottie-web/blob/main/packages/web/src/dotlottie.ts#L239);
[source 3](https://github.com/LottieFiles/dotlottie-web/blob/main/packages/web/src/dotlottie.ts#L1346);
[source 4](https://github.com/LottieFiles/dotlottie-web/blob/main/README.md#L60);
[source 5](https://github.com/LottieFiles/dotlottie-web/blob/main/README.md#L61)

Deepmode associations: `ui-autoplay-loop-animation-unguarded`. GitHub license label: `MIT`.

### lovell/sharp

sharp exposes .avif() (lib/output.mjs L1232) and .webp() (lib/output.mjs L809) as output methods, documented in docs/src/content/docs/api-output.md at L584 (webp) and L780 (avif). Upstream fact; detector implications are inferred.

[source 1](https://github.com/lovell/sharp/blob/main/lib/output.mjs#L809);
[source 2](https://github.com/lovell/sharp/blob/main/lib/output.mjs#L1232);
[source 3](https://github.com/lovell/sharp/blob/main/docs/src/content/docs/api-output.md#L584);
[source 4](https://github.com/lovell/sharp/blob/main/docs/src/content/docs/api-output.md#L780)

Deepmode associations: `ui-img-no-modern-format`. GitHub license label: `Apache-2.0`.

### lucide-icons/lucide

lucide-react sets aria-hidden='true' on each icon SVG unless the props include an accessibility prop, where hasA11yProp returns true only for a non-null aria-* attribute, role, or title. Upstream fact; detector implications are inferred.

[source 1](https://github.com/lucide-icons/lucide/blob/main/packages/shared/src/build/buildLucideIconNode.ts#L73);
[source 2](https://github.com/lucide-icons/lucide/blob/main/packages/shared/src/utils/hasA11yProp.ts#L7);
[source 3](https://github.com/lucide-icons/lucide/blob/main/packages/lucide-react/src/Icon.ts#L67);
[source 4](https://github.com/lucide-icons/lucide/blob/main/packages/lucide-react/src/Icon.ts#L77)

Deepmode associations: `ui-inline-svg-unlabeled`. GitHub license label: `NOASSERTION`.

### made-in-common/fontaine

fontaine's css.ts emits size-adjust, ascent-override, descent-override and line-gap-override percentages into a generated fallback @font-face (L315-L320), and the README states this reduces CLS with crafted metrics (L15). Upstream fact; detector implications are inferred.

[source 1](https://github.com/made-in-common/fontaine/blob/main/packages/fontaine/src/css.ts#L315-L320);
[source 2](https://github.com/made-in-common/fontaine/blob/main/README.md#L15)

Deepmode associations: `ui-font-no-fallback-metrics`. GitHub license label: `MIT`.

### magicuidesign/magicui

Magic UI NumberTicker (apps/www/registry/magicui/number-ticker.tsx) drives a motion useSpring from useMotionValue and applies className 'inline-block tracking-wider text-black tabular-nums dark:text-white' via cn(). Upstream fact; detector implications are inferred.

[source 1](https://github.com/magicuidesign/magicui/blob/main/apps/www/registry/magicui/number-ticker.tsx#L4);
[source 2](https://github.com/magicuidesign/magicui/blob/main/apps/www/registry/magicui/number-ticker.tsx#L26);
[source 3](https://github.com/magicuidesign/magicui/blob/main/apps/www/registry/magicui/number-ticker.tsx#L27);
[source 4](https://github.com/magicuidesign/magicui/blob/main/apps/www/registry/magicui/number-ticker.tsx#L66)

Deepmode associations: `ui-animated-number-no-tabular`. GitHub license label: `MIT`.

### ManimCommunity/manim

Manim config property seed (manim/_config/utils.py#L1815-L1817) feeds Scene.random_seed (scene.py#L201), and Scene seeds Python random and NumPy's global RNG (scene.py#L298-L299). Upstream fact; detector implications are inferred.

[source 1](https://github.com/ManimCommunity/manim/blob/main/manim/_config/utils.py#L1815);
[source 2](https://github.com/ManimCommunity/manim/blob/main/manim/_config/utils.py#L1817);
[source 3](https://github.com/ManimCommunity/manim/blob/main/manim/scene/scene.py#L201);
[source 4](https://github.com/ManimCommunity/manim/blob/main/manim/scene/scene.py#L298);
[source 5](https://github.com/ManimCommunity/manim/blob/main/manim/scene/scene.py#L299)

Deepmode associations: `motion-python-unseeded-random`. GitHub license label: `MIT`.

### material-foundation/material-color-utilities

concepts/contrast_for_accessibility.md states that a tone difference of 40 guarantees a WCAG contrast ratio of at least 3.0 and 50 guarantees at least 4.5 (L40-L41), and typescript/contrast/contrast.ts L46 defines ratioOfTones. Upstream fact; detector implications are inferred.

[source 1](https://github.com/material-foundation/material-color-utilities/blob/main/concepts/contrast_for_accessibility.md#L40-L41);
[source 2](https://github.com/material-foundation/material-color-utilities/blob/main/typescript/contrast/contrast.ts#L46)

Deepmode associations: `ui-static-low-contrast`. GitHub license label: `Apache-2.0`.

### mattdesl/canvas-sketch-util

setSeed makes random values deterministic and reproducible. Upstream fact; detector implications are inferred.

[source 1](https://github.com/mattdesl/canvas-sketch-util/blob/master/docs/random.md#L9)

Deepmode associations: `motion-unseeded-noise`. GitHub license label: `MIT`.

### mdn/browser-compat-data

Compatibility data records browser support for animation-timeline. Upstream fact; detector implications are inferred.

[source 1](https://github.com/mdn/browser-compat-data/blob/main/css/properties/animation-timeline.json)

Deepmode associations: `ui-unguarded-newer-css`. GitHub license label: `CC0-1.0`.

### microsoft/fluentui

Fluent defines a named duration token scale in packages/tokens/src/global/durations.ts (durationUltraFast '50ms' through durationUltraSlow) and a named z-index scale in packages/style-utilities/src/styles/zIndexes.ts (ZIndexes.Coachmark = 1000, ZIndexes.Layer = 1000000), with a numeric duration mirror in motionTokens.ts (durationUltraFast: 50 ... durationUltraSlow: 500). Upstream fact; detector implications are inferred.

[source 1](https://github.com/microsoft/fluentui/blob/master/packages/tokens/src/global/durations.ts#L4);
[source 2](https://github.com/microsoft/fluentui/blob/master/packages/style-utilities/src/styles/zIndexes.ts#L8);
[source 3](https://github.com/microsoft/fluentui/blob/master/packages/react-components/react-motion/library/src/motions/motionTokens.ts#L4)

Deepmode associations: `ui-z-index-arms-race`. GitHub license label: `NOASSERTION`.

### microsoft/playwright

expect(page).toHaveScreenshot() compares screenshots against committed reference images, and its animations option defaults to disabled. Upstream fact; detector implications are inferred.

[source 1](https://github.com/microsoft/playwright/blob/main/docs/src/test-snapshots-js.md#L15);
[source 2](https://github.com/microsoft/playwright/blob/main/docs/src/api/class-pageassertions.md#L264)

Deepmode associations: `ui-no-visual-regression`. GitHub license label: `Apache-2.0`.

### midrender/revideo

Revideo flow waitFor(seconds = 0) documents its argument as relative seconds and sets targetTime = thread.time() + seconds, so frame-count literals passed to waitFor are interpreted as seconds. Upstream fact; detector implications are inferred.

[source 1](https://github.com/midrender/revideo/blob/main/packages/core/src/flow/scheduling.ts#L18);
[source 2](https://github.com/midrender/revideo/blob/main/packages/core/src/flow/scheduling.ts#L21);
[source 3](https://github.com/midrender/revideo/blob/main/packages/core/src/flow/scheduling.ts#L22)

Deepmode associations: `motion-hardcoded-frame-numbers`. GitHub license label: `MIT`.

### mojs/mojs

mojs Tweenable exposes play() delegating to timeline.play and setProgress(p) delegating to timeline.setProgress, which calls the timeline _setProgress(p, time), so a timeline can be pinned to a progress value without wall-clock playback. Upstream fact; detector implications are inferred.

[source 1](https://github.com/mojs/mojs/blob/main/src/tween/tweenable.babel.js#L20);
[source 2](https://github.com/mojs/mojs/blob/main/src/tween/tweenable.babel.js#L106);
[source 3](https://github.com/mojs/mojs/blob/main/src/tween/timeline.babel.js#L169)

Deepmode associations: `motion-autoplay-timeline`. GitHub license label: `MIT`.

### motion-canvas/motion-canvas

Motion Canvas flow timing is in seconds: waitFor(seconds) is documented in seconds, and useRandom(seed, fixed = true) returns a seeded Random for the given seed. Upstream fact; detector implications are inferred.

[source 1](https://github.com/motion-canvas/motion-canvas/blob/main/packages/core/src/flow/scheduling.ts#L45);
[source 2](https://github.com/motion-canvas/motion-canvas/blob/main/packages/core/src/flow/scheduling.ts#L48);
[source 3](https://github.com/motion-canvas/motion-canvas/blob/main/packages/core/src/utils/useRandom.ts#L15);
[source 4](https://github.com/motion-canvas/motion-canvas/blob/main/packages/core/src/utils/useRandom.ts#L16)

Deepmode associations: `motion-hardcoded-frame-numbers`. GitHub license label: `MIT`.

### motiondivision/motion

framer-motion's ReducedMotionConfig is 'always' | 'never' | 'user' (MotionConfigContext.tsx#L7) and the default MotionConfigContext value sets reducedMotion: 'never' (#L73); useMotionValue stores its MotionValue in useConstant, so updating a motion value does not re-render the component. Upstream fact; detector implications are inferred.

[source 1](https://github.com/motiondivision/motion/blob/main/packages/framer-motion/src/context/MotionConfigContext.tsx#L7);
[source 2](https://github.com/motiondivision/motion/blob/main/packages/framer-motion/src/context/MotionConfigContext.tsx#L38);
[source 3](https://github.com/motiondivision/motion/blob/main/packages/framer-motion/src/context/MotionConfigContext.tsx#L73);
[source 4](https://github.com/motiondivision/motion/blob/main/packages/framer-motion/src/value/use-motion-value.ts#L25)

Deepmode associations: `ui-setstate-on-pointermove`, `ui-motion-preference-override`. GitHub license label: `MIT`.

### observablehq/plot

Plot marks accept ariaLabel and ariaDescription options (src/mark.js L23), which are written as aria-label and aria-description attributes on the mark (src/mark.js L260-L261). Upstream fact; detector implications are inferred.

[source 1](https://github.com/observablehq/plot/blob/main/src/mark.js#L23);
[source 2](https://github.com/observablehq/plot/blob/main/src/mark.js#L260-L261)

Deepmode associations: `ui-chart-no-accessible-name`. GitHub license label: `ISC`.

### oxc-project/oxc

The redundant-alt lint identifies image, photo and picture as default redundant words. Upstream fact; detector implications are inferred.

[source 1](https://github.com/oxc-project/oxc/blob/main/crates/oxc_linter/src/rules/jsx_a11y/img_redundant_alt.rs)

Deepmode associations: `ui-redundant-img-alt`. GitHub license label: `MIT`.

### pa11y/pa11y

pa11y is a CLI/CI accessibility runner with HTML_CodeSniffer as default runner and axe selectable via --runner axe, which can also run both in one pass. Upstream fact; detector implications are inferred.

[source 1](https://github.com/pa11y/pa11y/blob/main/README.md#L65);
[source 2](https://github.com/pa11y/pa11y/blob/main/README.md#L91);
[source 3](https://github.com/pa11y/pa11y/blob/main/README.md#L94)

Deepmode associations: `ui-no-automated-a11y-check`. GitHub license label: `LGPL-3.0`.

### petyosi/react-virtuoso

Virtuoso's listSystem wires minOverscanItemCount, domIO.viewportHeight and per-index sizeRanges and itemSize from measured sizes (trackItemSizes), so it renders only the visible window with variable item heights. Upstream fact; detector implications are inferred.

[source 1](https://github.com/petyosi/react-virtuoso/blob/main/packages/react-virtuoso/src/listSystem.ts#L15);
[source 2](https://github.com/petyosi/react-virtuoso/blob/main/packages/react-virtuoso/src/listSystem.ts#L96);
[source 3](https://github.com/petyosi/react-virtuoso/blob/main/packages/react-virtuoso/src/listSystem.ts#L105);
[source 4](https://github.com/petyosi/react-virtuoso/blob/main/packages/react-virtuoso/src/listSystem.ts#L120);
[source 5](https://github.com/petyosi/react-virtuoso/blob/main/packages/react-virtuoso/src/Virtuoso.tsx#L86);
[source 6](https://github.com/petyosi/react-virtuoso/blob/main/packages/react-virtuoso/src/Virtuoso.tsx#L171)

Deepmode associations: `ui-large-list-no-virtualization`. GitHub license label: `NONE`.

### phosphor-icons/core

Phosphor ships one icon family in six weights (thin, light, regular, bold, fill, duotone) as assets/<weight>/<name>-<weight>.svg, and the README import pattern is @phosphor-icons/core/<weight>/<name>-<weight>.svg. Upstream fact; detector implications are inferred.

[source 1](https://github.com/phosphor-icons/core/blob/main/README.md#L25);
[source 2](https://github.com/phosphor-icons/core/blob/main/README.md#L30);
[source 3](https://github.com/phosphor-icons/core/blob/main/README.md#L62);
[source 4](https://github.com/phosphor-icons/core/blob/main/package.json#L3)

Deepmode associations: `ui-mixed-icon-sets`. GitHub license label: `MIT`.

### pixijs/pixijs

GlContextSystem.destroy() removes the webglcontextlost and webglcontextrestored listeners and calls WEBGL_lose_context.loseContext(), GlTextureSystem.destroy() destroys all managed textures, and handleContextLost calls event.preventDefault() so the context can be restored. Upstream fact; detector implications are inferred.

[source 1](https://github.com/pixijs/pixijs/blob/dev/src/rendering/renderers/gl/context/GlContextSystem.ts#L399);
[source 2](https://github.com/pixijs/pixijs/blob/dev/src/rendering/renderers/gl/context/GlContextSystem.ts#L425);
[source 3](https://github.com/pixijs/pixijs/blob/dev/src/rendering/renderers/gl/texture/GlTextureSystem.ts#L721)

Deepmode associations: `ui-webgl-no-context-loss`, `ui-gpu-resource-leak`, `motion-engine-ticker`. GitHub license label: `MIT`.

### pmndrs/drei

AdaptiveDpr sets DPR to current * initialDpr (src/core/AdaptiveDpr.tsx L20), where current is the PerformanceMonitor factor documented as between 0 and 1 (src/core/PerformanceMonitor.tsx L15), so the adaptive DPR never exceeds the initial value. Upstream fact; detector implications are inferred.

[source 1](https://github.com/pmndrs/drei/blob/master/src/core/AdaptiveDpr.tsx#L20);
[source 2](https://github.com/pmndrs/drei/blob/master/src/core/PerformanceMonitor.tsx#L15)

Deepmode associations: `ui-webgl-uncapped-dpr`. GitHub license label: `MIT`.

### pmndrs/math

The frame-rate-independent damping function is spring.damp(state, target, smoothTime, delta) in src/time/spring.ts (L47-L48), whose delta parameter is documented as 'frame delta, for refresh-rate independence' (L25), exported from math/time as the spring namespace. Upstream fact; detector implications are inferred.

[source 1](https://github.com/pmndrs/math/blob/main/src/time/spring.ts#L5);
[source 2](https://github.com/pmndrs/math/blob/main/src/time/spring.ts#L25);
[source 3](https://github.com/pmndrs/math/blob/main/src/time/spring.ts#L47-L48);
[source 4](https://github.com/pmndrs/math/blob/main/src/time/easing.ts)

Deepmode associations: `ui-framerate-dependent-lerp`. GitHub license label: `MIT`.

### pmndrs/react-spring

react-spring's presets in packages/core/src/constants.ts are default {tension:170, friction:26}, gentle {tension:120, friction:14}, wobbly {tension:180, friction:12}, stiff {tension:210, friction:20}, slow {tension:280, friction:60} and molasses {tension:280, friction:120}; the AnimationConfig docs state that higher friction slows the spring faster, so low friction means more oscillation. Upstream fact; detector implications are inferred.

[source 1](https://github.com/pmndrs/react-spring/blob/next/packages/core/src/constants.ts#L3);
[source 2](https://github.com/pmndrs/react-spring/blob/next/packages/core/src/constants.ts#L5);
[source 3](https://github.com/pmndrs/react-spring/blob/next/packages/core/src/AnimationConfig.ts#L19);
[source 4](https://github.com/pmndrs/react-spring/blob/next/packages/core/src/AnimationConfig.ts#L28);
[source 5](https://github.com/pmndrs/react-spring/blob/next/packages/core/src/AnimationConfig.ts#L123)

Deepmode associations: `ui-overbouncy-spring`. GitHub license label: `MIT`.

### pmndrs/react-three-fiber

docs/advanced/pitfalls.mdx says 'TLDR, don't, mutate inside useFrame' (L23) and gives a setState-in-useFrame bad example (L44), and it warns that new vectors created per frame allocate and force GC (L192-L196). Upstream fact; detector implications are inferred.

[source 1](https://github.com/pmndrs/react-three-fiber/blob/master/docs/advanced/pitfalls.mdx#L21-L29);
[source 2](https://github.com/pmndrs/react-three-fiber/blob/master/docs/advanced/pitfalls.mdx#L44);
[source 3](https://github.com/pmndrs/react-three-fiber/blob/master/docs/advanced/pitfalls.mdx#L192-L206)

Deepmode associations: `ui-r3f-setstate-in-useframe`, `ui-r3f-alloc-in-useframe`, `motion-engine-wall-clock`. GitHub license label: `MIT`.

### pmndrs/use-gesture

use-gesture's README pattern feeds react-spring without React state: a useDrag handler reads movement and calls api.start({ x, y }) from useSpring, with no setState on pointer events. Upstream fact; detector implications are inferred.

[source 1](https://github.com/pmndrs/use-gesture/blob/main/README.md#L59);
[source 2](https://github.com/pmndrs/use-gesture/blob/main/README.md#L63);
[source 3](https://github.com/pmndrs/use-gesture/blob/main/README.md#L67);
[source 4](https://github.com/pmndrs/use-gesture/blob/main/packages/react/src/useDrag.ts)

Deepmode associations: `ui-setstate-on-pointermove`. GitHub license label: `MIT`.

### primer/react

packages/react/src/BaseStyles.module.css sets color-scheme: dark on [data-color-mode='dark'] input and color-scheme: light on [data-color-mode='light'] input, plus @media (prefers-color-scheme) rules for [data-color-mode='auto'], while ThemeProviderBase sets data-color-mode to 'dark' or 'light' from the resolved colorScheme. Upstream fact; detector implications are inferred.

[source 1](https://github.com/primer/react/blob/main/packages/react/src/BaseStyles.module.css#L20);
[source 2](https://github.com/primer/react/blob/main/packages/react/src/BaseStyles.module.css#L24);
[source 3](https://github.com/primer/react/blob/main/packages/react/src/BaseStyles.module.css#L28);
[source 4](https://github.com/primer/react/blob/main/packages/react/src/internal/components/ThemeProviderBase.tsx#L17)

Deepmode associations: `ui-color-scheme-missing`. GitHub license label: `MIT`.

### processing/p5.js

p5 randomSeed(seed) installs an LCG state so random() is deterministic, noiseSeed(seed) reseeds the perlin table, and without a seed random() falls back to Math.random() while the lazily built noise table is filled from Math.random(). Upstream fact; detector implications are inferred.

[source 1](https://github.com/processing/p5.js/blob/main/src/math/random.js#L32);
[source 2](https://github.com/processing/p5.js/blob/main/src/math/random.js#L75);
[source 3](https://github.com/processing/p5.js/blob/main/src/math/random.js#L278);
[source 4](https://github.com/processing/p5.js/blob/main/src/math/random.js#L281);
[source 5](https://github.com/processing/p5.js/blob/main/src/math/noise.js#L271);
[source 6](https://github.com/processing/p5.js/blob/main/src/math/noise.js#L466)

Deepmode associations: `motion-engine-wall-clock`, `motion-unseeded-noise`. GitHub license label: `LGPL-2.1`.

### radix-ui/primitives

Radix Popper defaults avoidCollisions = true, collisionStrategy = CollisionStrategy.Flip and sticky = Sticky.Partial, and wires shift() (mainAxis) when avoidCollisions is on and flip() when the strategy is Flip into useFloating; Popover renders its Content through PopperPrimitive.Root. Upstream fact; detector implications are inferred.

[source 1](https://github.com/radix-ui/primitives/blob/main/packages/react/popper/src/popper.tsx#L197);
[source 2](https://github.com/radix-ui/primitives/blob/main/packages/react/popper/src/popper.tsx#L200);
[source 3](https://github.com/radix-ui/primitives/blob/main/packages/react/popper/src/popper.tsx#L250);
[source 4](https://github.com/radix-ui/primitives/blob/main/packages/react/popper/src/popper.tsx#L259);
[source 5](https://github.com/radix-ui/primitives/blob/main/packages/react/popover/src/popover.tsx#L91)

Deepmode associations: `ui-floating-no-collision`. GitHub license label: `MIT`.

### recharts/recharts

Recharts library defaults are #3182bd (src/cartesian/Area.tsx L477 and L479, src/cartesian/Line.tsx L498), while #8884d8 and #82ca9d appear only as literal props in storybook examples (storybook/stories/Examples/AreaChart.stories.tsx L35-L36 and storybook/stories/API/cartesian/Bar.stories.tsx L167). Upstream evidence qualified; proposed rule not confirmed.

[source 1](https://github.com/recharts/recharts/blob/main/src/cartesian/Area.tsx#L477-L479);
[source 2](https://github.com/recharts/recharts/blob/main/src/cartesian/Line.tsx#L498);
[source 3](https://github.com/recharts/recharts/blob/main/storybook/stories/Examples/AreaChart.stories.tsx#L35-L36);
[source 4](https://github.com/recharts/recharts/blob/main/storybook/stories/API/cartesian/Bar.stories.tsx#L167)

Deepmode associations: `ui-chart-default-palette`. GitHub license label: `MIT`.

### remotion-dev/remotion

The @remotion/eslint-plugin rule warn-native-media-tag flags JSX img, iframe, audio and video and recommends Img from remotion, Audio and Video from @remotion/media; rule even-dimensions flags numeric Composition width or height literals not divisible by 2; interpolate() defaults extrapolateLeft and extrapolateRight to extend, not clamp. Upstream fact; detector implications are inferred.

[source 1](https://github.com/remotion-dev/remotion/blob/main/packages/eslint-plugin/src/rules/warn-native-media-tag.ts#L45);
[source 2](https://github.com/remotion-dev/remotion/blob/main/packages/eslint-plugin/src/rules/warn-native-media-tag.ts#L57);
[source 3](https://github.com/remotion-dev/remotion/blob/main/packages/eslint-plugin/src/rules/even-dimensions.ts#L65);
[source 4](https://github.com/remotion-dev/remotion/blob/main/packages/eslint-plugin/src/rules/even-dimensions.ts#L68);
[source 5](https://github.com/remotion-dev/remotion/blob/main/packages/docs/docs/interpolate.mdx#L251);
[source 6](https://github.com/remotion-dev/remotion/blob/main/packages/docs/docs/interpolate.mdx#L262);
[source 7](https://github.com/remotion-dev/remotion/blob/main/packages/core/src/interpolate.ts#L600);
[source 8](https://github.com/remotion-dev/remotion/blob/main/packages/docs/docs/offthreadvideo.mdx#L14);
[source 9](https://github.com/remotion-dev/remotion/blob/main/packages/docs/docs/delay-render.mdx#L12)

Deepmode associations: `motion-remotion-native-media`, `motion-remotion-font-unloaded`, `motion-delayrender-unbalanced`, `motion-interpolate-unclamped`, `motion-odd-dimensions`, `motion-text-below-floor`. GitHub license label: `NOASSERTION`.

### rive-app/rive-wasm

Rive's init destructures autoplay with default false (rive.ts#L2865), and the state-machine advance(time) method takes time in seconds (rive.ts#L441-L443) and forwards it to this.instance.advance(time) (rive.ts#L444). Upstream fact; detector implications are inferred.

[source 1](https://github.com/rive-app/rive-wasm/blob/master/js/src/rive.ts#L2857);
[source 2](https://github.com/rive-app/rive-wasm/blob/master/js/src/rive.ts#L2865);
[source 3](https://github.com/rive-app/rive-wasm/blob/master/js/src/rive.ts#L441);
[source 4](https://github.com/rive-app/rive-wasm/blob/master/js/src/rive.ts#L444)

Deepmode associations: `ui-autoplay-loop-animation-unguarded`. GitHub license label: `MIT`.

### romboHQ/tailwindcss-motion

Plugin utilities such as motion-translate-x-in-25 and motion-preset-fade are documented without any motion-safe or motion-reduce wrapper, while src/presets.ts wraps some presets in @media screen and (prefers-reduced-motion: no-preference) and keyframes.ts defines motion-translate-in unguarded. Upstream evidence qualified; proposed rule not confirmed.

[source 1](https://github.com/romboHQ/tailwindcss-motion/blob/main/README.md#L75);
[source 2](https://github.com/romboHQ/tailwindcss-motion/blob/main/src/presets.ts#L666);
[source 3](https://github.com/romboHQ/tailwindcss-motion/blob/main/src/keyframes.ts#L40)

Deepmode associations: `ui-tailwind-motion-no-safe-variant`. GitHub license label: `MIT`.

### rough-stuff/rough

rough.js options.seed defaults to 0 and its Random class returns Math.random() whenever the stored seed is falsy, so shapes are stable only when options.seed is set to a non-zero value. Upstream fact; detector implications are inferred.

[source 1](https://github.com/rough-stuff/rough/blob/master/src/generator.ts#L30);
[source 2](https://github.com/rough-stuff/rough/blob/master/src/math.ts#L1);
[source 3](https://github.com/rough-stuff/rough/blob/master/src/math.ts#L13);
[source 4](https://github.com/rough-stuff/rough/blob/master/src/math.ts#L16);
[source 5](https://github.com/rough-stuff/rough/blob/master/src/core.ts#L33)

Deepmode associations: `motion-rough-unseeded`. GitHub license label: `MIT`.

### rsms/inter

Inter's generated CSS sets font-display: swap in every @font-face block, in misc/dist/inter.css (L10 and L17) and docs/inter.css (L22 and L29). Upstream fact; detector implications are inferred.

[source 1](https://github.com/rsms/inter/blob/master/misc/dist/inter.css#L10);
[source 2](https://github.com/rsms/inter/blob/master/misc/dist/inter.css#L17);
[source 3](https://github.com/rsms/inter/blob/master/docs/inter.css#L22)

Deepmode associations: `ui-font-display-missing`. GitHub license label: `OFL-1.1`.

### seek-oss/capsize

createFontStack derives sizeAdjust (L98-L99) and ascent, descent and line-gap overrides (L102-L105) from font metrics to build a fallback font stack. Upstream fact; detector implications are inferred.

[source 1](https://github.com/seek-oss/capsize/blob/master/packages/core/src/createFontStack.ts#L79);
[source 2](https://github.com/seek-oss/capsize/blob/master/packages/core/src/createFontStack.ts#L98-L105)

Deepmode associations: `ui-font-no-fallback-metrics`. GitHub license label: `MIT`.

### shadcn-ui/ui

apps/v4 wraps the app in next-themes ThemeProvider with attribute='class' and defaultTheme='system', and the root layout sets suppressHydrationWarning, the standard pairing used to avoid theme flash. Upstream fact; detector implications are inferred.

[source 1](https://github.com/shadcn-ui/ui/blob/main/apps/v4/components/theme-provider.tsx#L4);
[source 2](https://github.com/shadcn-ui/ui/blob/main/apps/v4/components/theme-provider.tsx#L44);
[source 3](https://github.com/shadcn-ui/ui/blob/main/apps/v4/app/layout.tsx#L79)

Deepmode associations: `ui-theme-flash`. GitHub license label: `MIT`.

### shuding/next-view-transitions

Every document.startViewTransition use is gated by the check 'startViewTransition' in document, and the unsupported branch skips the transition (src/browser-native-events.ts L25-L26 returns early; src/use-transition-router.ts L25 and src/link.tsx L53 branch on the same check). Upstream fact; detector implications are inferred.

[source 1](https://github.com/shuding/next-view-transitions/blob/main/src/browser-native-events.ts#L25-L26);
[source 2](https://github.com/shuding/next-view-transitions/blob/main/src/use-transition-router.ts#L25);
[source 3](https://github.com/shuding/next-view-transitions/blob/main/src/link.tsx#L53)

Deepmode associations: `ui-view-transition-unguarded`. GitHub license label: `MIT`.

### software-mansion/react-native-reanimated

Reanimated spring presets set dampingRatio: WigglySpringConfigWithDuration 0.75, Reanimated3DefaultSpringConfigWithDuration 0.5, GentleSpringConfigWithDuration 1, SnappySpringConfigWithDuration 0.92; spring.ts passes config.reduceMotion through getReduceMotionForAnimation. Upstream fact; detector implications are inferred.

[source 1](https://github.com/software-mansion/react-native-reanimated/blob/main/packages/react-native-reanimated/src/animation/spring/springConfigs.ts#L14);
[source 2](https://github.com/software-mansion/react-native-reanimated/blob/main/packages/react-native-reanimated/src/animation/spring/springConfigs.ts#L25);
[source 3](https://github.com/software-mansion/react-native-reanimated/blob/main/packages/react-native-reanimated/src/animation/spring/springConfigs.ts#L36);
[source 4](https://github.com/software-mansion/react-native-reanimated/blob/main/packages/react-native-reanimated/src/animation/spring/springConfigs.ts#L48);
[source 5](https://github.com/software-mansion/react-native-reanimated/blob/main/packages/react-native-reanimated/src/animation/spring/spring.ts#L264)

Deepmode associations: `ui-overbouncy-spring`. GitHub license label: `MIT`.

### spite/ccapture.js

CCapture drives a TimeWarp virtual clock that replaces performance.now, Date.now (gated by hookDate), requestAnimationFrame, setTimeout and setInterval during capture, and advances it by a fixed step per captured frame via step(). Upstream fact; detector implications are inferred.

[source 1](https://github.com/spite/ccapture.js/blob/master/src/TimeWarp.js#L14);
[source 2](https://github.com/spite/ccapture.js/blob/master/src/TimeWarp.js#L137);
[source 3](https://github.com/spite/ccapture.js/blob/master/src/TimeWarp.js#L146);
[source 4](https://github.com/spite/ccapture.js/blob/master/src/TimeWarp.js#L160);
[source 5](https://github.com/spite/ccapture.js/blob/master/src/TimeWarp.js#L188);
[source 6](https://github.com/spite/ccapture.js/blob/master/src/CCapture.js#L125);
[source 7](https://github.com/spite/ccapture.js/blob/master/src/CCapture.js#L130);
[source 8](https://github.com/spite/ccapture.js/blob/master/README.md#L59)

Deepmode associations: `motion-realtime-capture`. GitHub license label: `MIT`.

### storybookjs/storybook

@storybook/addon-a11y provides accessibility testing for Storybook stories and uses axe-core to run the tests. Upstream fact; detector implications are inferred.

[source 1](https://github.com/storybookjs/storybook/blob/next/code/addons/a11y/README.md#L3);
[source 2](https://github.com/storybookjs/storybook/blob/next/docs/_snippets/addon-a11y-add.md#L2)

Deepmode associations: `ui-no-automated-a11y-check`. GitHub license label: `MIT`.

### style-dictionary/style-dictionary

The README describes defining styles once as design tokens and exporting them to every platform, including CSS and JS, so token output replaces hand-written literals. Upstream fact; detector implications are inferred.

[source 1](https://github.com/style-dictionary/style-dictionary/blob/main/README.md#L19)

Deepmode associations: `ui-arbitrary-value-soup`. GitHub license label: `Apache-2.0`.

### stylelint/stylelint

Rule declaration-no-important reports any declaration whose decl.important is true, with message 'Disallowed !important'. Upstream fact; detector implications are inferred.

[source 1](https://github.com/stylelint/stylelint/blob/main/lib/rules/declaration-no-important/index.mjs#L7);
[source 2](https://github.com/stylelint/stylelint/blob/main/lib/rules/declaration-no-important/index.mjs#L10);
[source 3](https://github.com/stylelint/stylelint/blob/main/lib/rules/declaration-no-important/index.mjs#L27)

Deepmode associations: `ui-important-overuse`. GitHub license label: `MIT`.

### sveltejs/svelte

svelte/motion exports prefersReducedMotion, a MediaQuery for '(prefers-reduced-motion: reduce)' meant to be used inside transition parameters, while the built-in svelte/transition functions (fade at L73 and others) do not check the preference themselves. Upstream fact; detector implications are inferred.

[source 1](https://github.com/sveltejs/svelte/blob/main/packages/svelte/src/motion/index.js#L7-L31);
[source 2](https://github.com/sveltejs/svelte/blob/main/packages/svelte/src/transition/index.js#L73)

Deepmode associations: `ui-svelte-transition-no-reduced-motion`. GitHub license label: `MIT`.

### swup/swup

Swup's native option is sanitized to this.options.native && !!document.startViewTransition (src/Swup.ts L189), so unsupported browsers fall back to class-based transitions; the Visit animation type documents native as the native ViewTransition API (src/modules/Visit.ts L33). Upstream fact; detector implications are inferred.

[source 1](https://github.com/swup/swup/blob/main/src/Swup.ts#L189);
[source 2](https://github.com/swup/swup/blob/main/src/modules/Visit.ts#L33);
[source 3](https://github.com/swup/swup/blob/main/README.md#L64-L72)

Deepmode associations: `ui-view-transition-unguarded`. GitHub license label: `MIT`.

### tailwindlabs/headlessui

Headless UI Dialog calls useInertOthers (sibling inert), useOutsideClick, useEscape and useScrollLock, renders a FocusTrap with TabLock, RestoreFocus and InitialFocus features, and sets aria-modal='true' only while dialogState is Open. Upstream fact; detector implications are inferred.

[source 1](https://github.com/tailwindlabs/headlessui/blob/main/packages/@headlessui-react/src/components/dialog/dialog.tsx#L24);
[source 2](https://github.com/tailwindlabs/headlessui/blob/main/packages/@headlessui-react/src/components/dialog/dialog.tsx#L208);
[source 3](https://github.com/tailwindlabs/headlessui/blob/main/packages/@headlessui-react/src/components/dialog/dialog.tsx#L240);
[source 4](https://github.com/tailwindlabs/headlessui/blob/main/packages/@headlessui-react/src/components/dialog/dialog.tsx#L246);
[source 5](https://github.com/tailwindlabs/headlessui/blob/main/packages/@headlessui-react/src/components/dialog/dialog.tsx#L269);
[source 6](https://github.com/tailwindlabs/headlessui/blob/main/packages/@headlessui-react/src/components/dialog/dialog.tsx#L288);
[source 7](https://github.com/tailwindlabs/headlessui/blob/main/packages/@headlessui-react/src/components/dialog/dialog.tsx#L295)

Deepmode associations: `ui-hand-rolled-modal`. GitHub license label: `MIT`.

### tailwindlabs/tailwindcss

Tailwind's variants register motion-safe as @media (prefers-reduced-motion: no-preference), motion-reduce as @media (prefers-reduced-motion: reduce), and hover as &:hover wrapped in @media (hover: hover). Upstream fact; detector implications are inferred.

[source 1](https://github.com/tailwindlabs/tailwindcss/blob/main/packages/tailwindcss/src/variants.ts#L787);
[source 2](https://github.com/tailwindlabs/tailwindcss/blob/main/packages/tailwindcss/src/variants.ts#L1003);
[source 3](https://github.com/tailwindlabs/tailwindcss/blob/main/packages/tailwindcss/src/variants.ts#L1004)

Deepmode associations: `ui-hover-motion-on-touch`, `ui-100vh-mobile-jump`, `ui-tailwind-motion-no-safe-variant`. GitHub license label: `MIT`.

### TanStack/virtual

TanStack's defaultRangeExtractor renders only indices from startIndex minus overscan through endIndex plus overscan (overscan multiplied by lanes), Virtualizer.getVirtualItems() exposes that window, and @tanstack/react-virtual exports useVirtualizer. Upstream fact; detector implications are inferred.

[source 1](https://github.com/TanStack/virtual/blob/main/packages/virtual-core/src/index.ts#L103);
[source 2](https://github.com/TanStack/virtual/blob/main/packages/virtual-core/src/index.ts#L108);
[source 3](https://github.com/TanStack/virtual/blob/main/packages/virtual-core/src/index.ts#L526);
[source 4](https://github.com/TanStack/virtual/blob/main/packages/virtual-core/src/index.ts#L2035);
[source 5](https://github.com/TanStack/virtual/blob/main/packages/react-virtual/src/index.tsx#L290)

Deepmode associations: `ui-large-list-no-virtualization`. GitHub license label: `MIT`.

### testing-library/testing-library-docs

The query priority recommends accessible queries such as getByRole. Upstream fact; detector implications are inferred.

[source 1](https://github.com/testing-library/testing-library-docs/blob/main/docs/queries/about.mdx#L94)

Deepmode associations: `ui-testid-over-role`. GitHub license label: `MIT`.

### theatre-js/theatre

TheatreSequence.play() starts playback on the core ticker unless conf.rafDriver is supplied, while the position getter and setter (set position(position: number)) let code set sequence time explicitly. Upstream fact; detector implications are inferred.

[source 1](https://github.com/theatre-js/theatre/blob/main/packages/core/src/sequences/TheatreSequence.ts#L29);
[source 2](https://github.com/theatre-js/theatre/blob/main/packages/core/src/sequences/TheatreSequence.ts#L40);
[source 3](https://github.com/theatre-js/theatre/blob/main/packages/core/src/sequences/TheatreSequence.ts#L77);
[source 4](https://github.com/theatre-js/theatre/blob/main/packages/core/src/sequences/TheatreSequence.ts#L81)

Deepmode associations: `motion-autoplay-timeline`. GitHub license label: `Apache-2.0`.

### thi-ng/umbrella

@thi.ng/random exposes ISeedable PRNGs such as SFC32 whose constructor takes a seed and whose seed(n) method reseeds, while the exported SYSTEM constant is new WrappedRandom(Math.random), which is unseeded. Upstream fact; detector implications are inferred.

[source 1](https://github.com/thi-ng/umbrella/blob/develop/packages/random/src/sfc32.ts#L14);
[source 2](https://github.com/thi-ng/umbrella/blob/develop/packages/random/src/sfc32.ts#L23);
[source 3](https://github.com/thi-ng/umbrella/blob/develop/packages/random/src/api.ts#L93);
[source 4](https://github.com/thi-ng/umbrella/blob/develop/packages/random/src/system.ts#L8);
[source 5](https://github.com/thi-ng/umbrella/blob/develop/packages/random/src/constants.ts#L4)

Deepmode associations: `motion-unseeded-noise`. GitHub license label: `Apache-2.0`.

### tweenjs/tween.js

Group.update(time) defaults its time argument to now(), which is performance.now() unless setNow() replaces it, so a bare update() call reads the wall clock. Upstream fact; detector implications are inferred.

[source 1](https://github.com/tweenjs/tween.js/blob/main/src/Group.ts#L60);
[source 2](https://github.com/tweenjs/tween.js/blob/main/src/Now.ts#L1);
[source 3](https://github.com/tweenjs/tween.js/blob/main/README.md#L43)

Deepmode associations: `motion-tween-wallclock-update`. GitHub license label: `NOASSERTION`.

### Vanilagy/mediabunny

CanvasSource.add(timestamp, duration = 0, encodeOptions) captures the canvas as a video sample at a caller-supplied timestamp in seconds, so frame times come from the caller rather than the wall clock. Upstream fact; detector implications are inferred.

[source 1](https://github.com/Vanilagy/mediabunny/blob/main/src/media-source.ts#L1540);
[source 2](https://github.com/Vanilagy/mediabunny/blob/main/src/media-source.ts#L1567);
[source 3](https://github.com/Vanilagy/mediabunny/blob/main/src/media-source.ts#L1573)

Deepmode associations: `motion-realtime-capture`. GitHub license label: `MPL-2.0`.

### vercel/next.js

@next/next/no-img-element reports every JSX img opening element except when its grandparent is a picture element (eslint-plugin-next src/rules/no-img-element.ts L28-L37), with a message recommending next/image (L51), and next/image requires a width for non-static src (packages/next/src/shared/lib/get-img-props.ts L499). Upstream fact; detector implications are inferred.

[source 1](https://github.com/vercel/next.js/blob/canary/packages/eslint-plugin-next/src/rules/no-img-element.ts#L28-L37);
[source 2](https://github.com/vercel/next.js/blob/canary/packages/eslint-plugin-next/src/rules/no-img-element.ts#L51);
[source 3](https://github.com/vercel/next.js/blob/canary/packages/next/src/shared/lib/get-img-props.ts#L499)

Deepmode associations: `ui-next-raw-img`. GitHub license label: `MIT`.

### w3c/wcag

SC 1.4.2 Audio Control: if any audio plays automatically for more than 3 seconds, either a mechanism to pause or stop it must be available, or a mechanism to control audio volume independently from the overall system volume must be available. Upstream fact; detector implications are inferred.

[source 1](https://github.com/w3c/wcag/blob/main/guidelines/sc/20/audio-control.html#L7);
[source 2](https://github.com/w3c/wcag/blob/main/understanding/20/audio-control.html#L36)

Deepmode associations: `ui-autoplay-media-unmuted`. GitHub license label: `NOASSERTION`.

### web-platform-dx/web-features

Each feature's Baseline status is computed from compat keys: features/scroll-driven-animations.yml sets status.compute_from to css.properties.animation-timeline, scroll-timeline and view-timeline, and compute-baseline types BaselineStatus as 'low' | 'high' | false. Upstream fact; detector implications are inferred.

[source 1](https://github.com/web-platform-dx/web-features/blob/main/features/scroll-driven-animations.yml#L9);
[source 2](https://github.com/web-platform-dx/web-features/blob/main/features/scroll-driven-animations.yml#L11);
[source 3](https://github.com/web-platform-dx/web-features/blob/main/packages/compute-baseline/src/baseline/index.ts#L43)

Deepmode associations: `ui-unguarded-newer-css`. GitHub license label: `Apache-2.0`.

### withastro/docs

client:load immediately hydrates high-priority interactive components. Upstream fact; detector implications are inferred.

[source 1](https://github.com/withastro/docs/blob/main/src/content/docs/en/reference/directives-reference.mdx#L116)

Deepmode associations: `ui-astro-client-load-overuse`. GitHub license label: `MIT`.
