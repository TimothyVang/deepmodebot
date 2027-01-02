package dmb

import (
	"math"
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_UICraft_UICraftRulesDetectEachProblematicFixtureAndSpareItsCorrection(t *testing.T) {
	fixtures := []rt.Tuple4[string, string, string, string]{rt.Tuple4[string, string, string, string]{A: "ui-positive-tabindex", B: "A.tsx", C: "<div tabIndex={2}>x</div>", D: "<div tabIndex={0}>x</div>"}, rt.Tuple4[string, string, string, string]{A: "ui-autofocus", B: "A.tsx", C: "<input autoFocus aria-label=\"q\" />", D: "<input aria-label=\"q\" />"}, rt.Tuple4[string, string, string, string]{A: "ui-aria-hidden-focusable", B: "a.html", C: "<button aria-hidden=\"true\">x</button>", D: "<span aria-hidden=\"true\">x</span>"}, rt.Tuple4[string, string, string, string]{A: "ui-invalid-anchor-href", B: "A.tsx", C: "<a href=\"#\">Open</a>", D: "<a href=\"#pricing\">Pricing</a>"}, rt.Tuple4[string, string, string, string]{A: "ui-input-missing-autocomplete", B: "A.tsx", C: `<input type="email" name="email" />`, D: `<input type="email" name="email" autoComplete="email" />`}, rt.Tuple4[string, string, string, string]{A: "ui-number-input-for-codes", B: "A.tsx", C: `<input type="number" name="otp-code" />`, D: `<input type="number" name="quantity" min="1" />`}, rt.Tuple4[string, string, string, string]{A: "ui-autoplay-media-unmuted", B: "a.html", C: "<video autoplay src=\"a.mp4\"></video>", D: "<video autoplay muted playsinline src=\"a.mp4\"></video>"}, rt.Tuple4[string, string, string, string]{A: "ui-autoplay-loop-animation-unguarded", B: "A.tsx", C: "import Lottie from \"lottie-react\";\n<Lottie animationData={d} loop autoplay />", D: `import Lottie from "lottie-react";
const calm = matchMedia("(prefers-reduced-motion: reduce)").matches;
<Lottie animationData={d} loop={!calm} autoplay={!calm} />`}, rt.Tuple4[string, string, string, string]{A: "ui-redundant-img-alt", B: "A.tsx", C: `<img src="a.webp" alt="Image of the dashboard" width="1" height="1" />`, D: `<img src="a.webp" alt="Revenue dashboard" width="1" height="1" />`}, rt.Tuple4[string, string, string, string]{A: "ui-inline-svg-unlabeled", B: "A.tsx", C: `<svg viewBox="0 0 1 1"><path d="M0" /></svg>`, D: `<svg aria-hidden="true" viewBox="0 0 1 1"><path d="M0" /></svg>`}, rt.Tuple4[string, string, string, string]{A: "ui-mixed-icon-sets", B: "A.tsx", C: "import { X } from \"lucide-react\";\nimport { FaBeer } from \"react-icons/fa\";", D: "import { X, Check } from \"lucide-react\";"}, rt.Tuple4[string, string, string, string]{A: "ui-dnd-no-keyboard-sensor", B: "A.tsx", C: "const sensors = useSensors(useSensor(PointerSensor));", D: "const sensors = useSensors(useSensor(PointerSensor), useSensor(KeyboardSensor));"}, rt.Tuple4[string, string, string, string]{A: "ui-floating-no-collision", B: "A.tsx", C: "const { refs } = useFloating({ placement: \"top\" });", D: "const { refs } = useFloating({ middleware: [flip(), shift()] });"}, rt.Tuple4[string, string, string, string]{A: "ui-hand-rolled-modal", B: "A.tsx", C: "<div className=\"fixed inset-0 bg-black/50\" onClick={close} />", D: `<div role="dialog" aria-modal="true" className="fixed inset-0"><button onClick={close}>Close</button></div>`}, rt.Tuple4[string, string, string, string]{A: "ui-testid-over-role", B: "Foo.test.tsx", C: `screen.getByTestId("a");
screen.getByTestId("b");
screen.getByTestId("c");`, D: "screen.getByRole(\"button\");\nscreen.getByTestId(\"a\");"}, rt.Tuple4[string, string, string, string]{A: "ui-static-low-contrast", B: "a.css", C: ".c { color: #777777; background-color: #888888; }", D: ".c { color: #111111; background-color: #ffffff; }"}, rt.Tuple4[string, string, string, string]{A: "ui-oklch-out-of-srgb-gamut", B: "a.css", C: ".a { color: oklch(70% 0.35 145); }", D: ".a { color: oklch(70% 0.1 145); }"}, rt.Tuple4[string, string, string, string]{A: "ui-color-scheme-missing", B: "a.css", C: "@media (prefers-color-scheme: dark) { :root { --bg: #111; } }", D: ":root { color-scheme: light dark; }\n@media (prefers-color-scheme: dark) { :root { --bg: #111; } }"}, rt.Tuple4[string, string, string, string]{A: "ui-theme-flash", B: "A.tsx", C: "useEffect(() => { const t = localStorage.getItem(\"theme\"); }, []);", D: "const { theme } = useTheme();"}, rt.Tuple4[string, string, string, string]{A: "ui-tailwind-conflicting-classes", B: "A.tsx", C: "<div className=\"p-2 p-4 text-sm\">x</div>", D: "<div className=\"p-2 md:p-4 text-sm\">x</div>"}, rt.Tuple4[string, string, string, string]{A: "ui-classname-template-concat", B: "A.tsx", C: "<div className={`btn ${active ? \"on\" : \"\"}`}>x</div>", D: `<div className={cn("btn", active && "on")}>x</div>`}, rt.Tuple4[string, string, string, string]{A: "ui-arbitrary-value-soup", B: "A.tsx", C: "<div className=\"w-[1px] h-[2px] p-[3px] m-[4px] gap-[5px] top-[6px] left-[7px] text-[8px]\">x</div>", D: "<div className=\"w-4 h-4 p-2 text-[13px]\">x</div>"}, rt.Tuple4[string, string, string, string]{A: "ui-z-index-arms-race", B: "a.css", C: ".m { z-index: 9999; }", D: ".m { z-index: 50; }"}, rt.Tuple4[string, string, string, string]{A: "ui-important-overuse", B: "a.css", C: ".a{color:red!important}.b{color:red!important}.c{color:red!important}.d{color:red!important}.e{color:red!important}", D: ".a{color:red!important}"}, rt.Tuple4[string, string, string, string]{A: "ui-slow-ui-transition", B: "a.css", C: ".a { transition: opacity 900ms ease-out; }", D: ".a { transition: opacity 200ms ease-out; }"}, rt.Tuple4[string, string, string, string]{A: "ui-motion-token-drift", B: "a.css", C: ".a{transition:opacity 1ms cubic-bezier(.1,0,0,1)}.b{transition:opacity 2ms cubic-bezier(.2,0,0,1)}.c{transition:opacity 3ms cubic-bezier(.3,0,0,1)}.d{transition:opacity 4ms cubic-bezier(.4,0,0,1)}", D: ":root{--ease-out:cubic-bezier(.2,0,0,1)}.a{transition:opacity 150ms var(--ease-out)}"}, rt.Tuple4[string, string, string, string]{A: "ui-overbouncy-spring", B: "A.tsx", C: "<motion.div transition={{ type: \"spring\", bounce: 0.6 }} />", D: "<motion.div transition={{ type: \"spring\", bounce: 0.2 }} />"}, rt.Tuple4[string, string, string, string]{A: "ui-setstate-on-pointermove", B: "A.tsx", C: "<div onMouseMove={(e) => setPos({ x: e.clientX })} />", D: "<div onMouseMove={(e) => el.current.style.setProperty(\"--x\", e.clientX)} />"}, rt.Tuple4[string, string, string, string]{A: "ui-motion-preference-override", B: "A.tsx", C: "<MotionConfig reducedMotion=\"never\">", D: "<MotionConfig reducedMotion=\"user\">"}, rt.Tuple4[string, string, string, string]{A: "ui-gsap-missing-cleanup", B: "A.tsx", C: "useEffect(() => { gsap.to(ref.current, { x: 10 }); }, []);", D: "useGSAP(() => { gsap.to(ref.current, { x: 10 }); });"}, rt.Tuple4[string, string, string, string]{A: "ui-lenis-dual-clock", B: "A.tsx", C: "const lenis = new Lenis();\ngsap.ticker.add((t) => lenis.raf(t * 1000));", D: "const lenis = new Lenis({ autoRaf: false });\ngsap.ticker.add((t) => lenis.raf(t * 1000));\ngsap.ticker.lagSmoothing(0);"}, rt.Tuple4[string, string, string, string]{A: "ui-scroll-handler-layout-read", B: "A.tsx", C: "window.addEventListener(\"scroll\", () => { const r = el.getBoundingClientRect(); }, { passive: true });", D: `const io = new IntersectionObserver(cb);
window.addEventListener("scroll", f, { passive: true });
el.getBoundingClientRect();`}, rt.Tuple4[string, string, string, string]{A: "ui-unguarded-newer-css", B: "a.css", C: ".a { animation-timeline: view(); }", D: "@supports (animation-timeline: view()) { .a { animation-timeline: view(); } }"}, rt.Tuple4[string, string, string, string]{A: "ui-view-transition-unguarded", B: "A.tsx", C: "document.startViewTransition(() => update());", D: "if (!document.startViewTransition) { update(); } else { document.startViewTransition(() => update()); }"}, rt.Tuple4[string, string, string, string]{A: "ui-hover-motion-on-touch", B: "a.css", C: ".card:hover { transform: translateY(-2px); }", D: "@media (hover: hover) { .card:hover { transform: translateY(-2px); } }"}, rt.Tuple4[string, string, string, string]{A: "ui-100vh-mobile-jump", B: "a.css", C: ".hero { min-height: 100vh; }", D: ".hero { min-height: 100vh; min-height: 100svh; }"}, rt.Tuple4[string, string, string, string]{A: "ui-animated-number-no-tabular", B: "A.tsx", C: "<NumberFlow value={n} />", D: "<NumberFlow value={n} className=\"tabular-nums\" />"}, rt.Tuple4[string, string, string, string]{A: "ui-tailwind-motion-no-safe-variant", B: "A.tsx", C: "<div className=\"animate-in fade-in\">x</div>", D: "<div className=\"motion-safe:animate-in fade-in\">x</div>"}, rt.Tuple4[string, string, string, string]{A: "ui-font-display-missing", B: "a.css", C: "@font-face { font-family: X; src: url(x.woff2); }", D: "@font-face { font-family: X; src: url(x.woff2); font-display: swap; }\n@font-face { font-family: X-fallback; src: local(Arial); font-display: swap; size-adjust: 104%; }"}, rt.Tuple4[string, string, string, string]{A: "ui-font-no-fallback-metrics", B: "a.css", C: "@font-face { font-family: X; src: url(x.woff2); font-display: swap; }", D: "@font-face { font-family: X; src: url(x.woff2); font-display: swap; }\n@font-face { font-family: X-fallback; src: local(Arial); font-display: swap; size-adjust: 104%; }"}, rt.Tuple4[string, string, string, string]{A: "ui-render-blocking-font-import", B: "a.css", C: "@import url(\"https://fonts.googleapis.com/css2?family=Inter\");", D: "@import url(\"./fonts.css\");"}, rt.Tuple4[string, string, string, string]{A: "ui-font-weight-bloat", B: "a.html", C: `<link href="https://fonts.googleapis.com/css2?family=Inter:wght@300;400;500;600;700&display=swap" rel="stylesheet">`, D: `<link href="https://fonts.googleapis.com/css2?family=Inter:wght@400;700&display=swap" rel="stylesheet">`}, rt.Tuple4[string, string, string, string]{A: "ui-img-missing-dimensions", B: "A.tsx", C: `<img src="a.webp" alt="Chart" />`, D: `<img src="a.webp" alt="Chart" width="640" height="480" />`}, rt.Tuple4[string, string, string, string]{A: "ui-img-no-modern-format", B: "A.tsx", C: `<img src="/hero.png" alt="Hero" width="1" height="1" />`, D: `<img src="/hero.png" srcSet="/hero.avif 1x" alt="Hero" width="1" height="1" />`}, rt.Tuple4[string, string, string, string]{A: "ui-next-raw-img", B: "A.tsx", C: "import Link from \"next/link\";\n<img src=\"/a.webp\" alt=\"A\" width=\"1\" height=\"1\" />", D: "import Image from \"next/image\";\n<Image src=\"/a.webp\" alt=\"A\" width={1} height={1} />"}, rt.Tuple4[string, string, string, string]{A: "ui-chart-default-palette", B: "A.tsx", C: `<Line dataKey="uv" stroke="#8884d8" />`, D: `<Line dataKey="uv" stroke="var(--chart-1)" />`}, rt.Tuple4[string, string, string, string]{A: "ui-chart-no-accessible-name", B: "A.tsx", C: "const chart = echarts.init(el);", D: "const chart = echarts.init(el);\nchart.setOption({ aria: { enabled: true } });"}, rt.Tuple4[string, string, string, string]{A: "ui-r3f-setstate-in-useframe", B: "A.tsx", C: "useFrame(() => {\n  setAngle((a) => a + 0.01);\n});", D: "useFrame((_, delta) => {\n  ref.current.rotation.y += delta;\n});"}, rt.Tuple4[string, string, string, string]{A: "ui-r3f-alloc-in-useframe", B: "A.tsx", C: "useFrame(() => {\n  ref.current.position.copy(new THREE.Vector3(1, 2, 3));\n});", D: "const target = new THREE.Vector3(1, 2, 3);\nuseFrame(() => {\n  ref.current.position.copy(target);\n});"}, rt.Tuple4[string, string, string, string]{A: "ui-webgl-uncapped-dpr", B: "A.tsx", C: "renderer.setPixelRatio(window.devicePixelRatio);", D: "renderer.setPixelRatio(Math.min(window.devicePixelRatio, 2));"}, rt.Tuple4[string, string, string, string]{A: "ui-framerate-dependent-lerp", B: "A.tsx", C: "useFrame(() => {\n  x = lerp(x, target, 0.1);\n});", D: "useFrame((_, delta) => {\n  x = damp(x, target, 4, delta);\n});"}, rt.Tuple4[string, string, string, string]{A: "ui-webgl-no-context-loss", B: "A.tsx", C: "const renderer = new THREE.WebGLRenderer({ canvas });", D: "const renderer = new THREE.WebGLRenderer({ canvas });\ncanvas.addEventListener(\"webglcontextlost\", onLost);"}, rt.Tuple4[string, string, string, string]{A: "ui-gpu-resource-leak", B: "A.tsx", C: "useEffect(() => { const geo = new THREE.BoxGeometry(); scene.add(new THREE.Mesh(geo)); }, []);", D: "useEffect(() => { const geo = new THREE.BoxGeometry(); return () => geo.dispose(); }, []);"}, rt.Tuple4[string, string, string, string]{A: "ui-svelte-transition-no-reduced-motion", B: "A.svelte", C: "<div transition:fade>hi</div>", D: "<script>import { prefersReducedMotion } from \"svelte/motion\";</script>\n<div transition:fade={{ duration: prefersReducedMotion.current ? 0 : 200 }}>hi</div>"}, rt.Tuple4[string, string, string, string]{A: "ui-astro-client-load-overuse", B: "A.astro", C: "<A client:load />\n<B client:load />\n<C client:load />", D: "<A client:load />\n<B client:visible />\n<C client:idle />"}, rt.Tuple4[string, string, string, string]{A: "ui-toast-without-live-region", B: "A.tsx", C: "<div className=\"toast\">Saved</div>", D: `<div className="toast" role="status">Saved</div>`}, rt.Tuple4[string, string, string, string]{A: "ui-animated-command-palette", B: "A.tsx", C: "<CommandDialog className=\"animate-in zoom-in-95\">", D: "<CommandDialog>"}, rt.Tuple4[string, string, string, string]{A: "ui-large-list-no-virtualization", B: "A.tsx", C: "<div className=\"overflow-y-auto\">{logs.map((l) => <Row key={l.id} />)}</div>", D: "import { Virtuoso } from \"react-virtuoso\";\n<Virtuoso data={logs} />"}}
	if len(fixtures) != ucProjectBudget {
		t.Fatal("assert failed: len(fixtures) != ucProjectBudget")
	}
	var ids rt.Set[string]
	for _, item := range fixtures {
		ids.Insert(item.A)
		if len(ucTestLines(item.B, item.C, item.A)) == 0 {
			t.Fatal("assert failed: (len(ucTestLines(item.B, item.C, item.A)) == 0)")
		}
		if len(ucTestLines(item.B, item.D, item.A)) != 0 {
			t.Fatal("assert failed: len(ucTestLines(item.B, item.D, item.A)) != 0")
		}
	}
	if ids.Len() != len(fixtures) {
		t.Fatal("assert failed: ids.Len() != len(fixtures)")
	}
	for _, rule := range uiCraftRules {
		if !(rule.Severity == "P1" && !(len(rule.Sources) == 0)) {
			t.Fatal("assert failed: !(rule.Severity == \"P1\" && !(len(rule.Sources) == 0))")
		}
	}
}

func Test_UICraft_UICraftScopesSVGLabelsMotionGuardsAndViewportFallbacks(t *testing.T) {
	svg := `<svg aria-hidden={true}/>
<svg aria-hidden={false}/>
<svg role="img"/>
<svg aria-label="  "/>
<svg/><svg><title>Chart</title></svg>
<svg aria-label="Chart"/>
<svg><title>  </title></svg>`
	if !rt.Equal(ucTestLines("a.tsx", svg, "ui-inline-svg-unlabeled"), []int{2, 3, 4, 5, 7}) {
		t.Fatal("assert failed: !rt.Equal(ucTestLines(\"a.tsx\", svg, \"ui-inline-svg-unlabeled\"), []int{2, 3, 4, 5, 7})")
	}
	jsx := "<input autoFocus={false}/>\n<input autoFocus={true}/>\n<input autoFocus/>"
	if !rt.Equal(ucTestLines("a.tsx", jsx, "ui-autofocus"), []int{2, 3}) {
		t.Fatal("assert failed: !rt.Equal(ucTestLines(\"a.tsx\", jsx, \"ui-autofocus\"), []int{2, 3})")
	}
	css := `@supports (animation-timeline: view()) { .safe { animation-timeline: view(); } }
@supports (display: grid) { .bad { animation-timeline: view(); } }
@media (hover: hover) { .safe:hover { transform: scale(2); } }
.bad:hover { transform: scale(2); }
.safe { height:100vh; height:100dvh; }
.bad { height:100vh; }
.other { height:100svh; }`
	if !rt.Equal(ucTestLines("a.css", css, "ui-unguarded-newer-css"), []int{2}) {
		t.Fatal("assert failed: !rt.Equal(ucTestLines(\"a.css\", css, \"ui-unguarded-newer-css\"), []int{2})")
	}
	if !rt.Equal(ucTestLines("a.css", css, "ui-hover-motion-on-touch"), []int{4}) {
		t.Fatal("assert failed: !rt.Equal(ucTestLines(\"a.css\", css, \"ui-hover-motion-on-touch\"), []int{4})")
	}
	if !rt.Equal(ucTestLines("a.css", css, "ui-100vh-mobile-jump"), []int{6}) {
		t.Fatal("assert failed: !rt.Equal(ucTestLines(\"a.css\", css, \"ui-100vh-mobile-jump\"), []int{6})")
	}
	if !rt.Equal(ucTestLines("a.vue", "<template>é</template>\n<style>\n"+css+"\n</style>", "ui-100vh-mobile-jump"), []int{8}) {
		t.Fatal("assert failed: !rt.Equal(ucTestLines(\"a.vue\", \"<template>é</template>\\n<style>\\n\" + css + \"\\n</style>\", \"ui-100vh-mobile-jump\"), []int{8})")
	}
}

func Test_UICraft_UICraftProjectChecksHonorScopedDependenciesAndBudgetFiles(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/repo"); err != nil {
		t.Fatal(err)
	}
	if len(uiCraftProject(h, "/repo")) != 0 {
		t.Fatal("assert failed: len(uiCraftProject(h, \"/repo\")) != 0")
	}
	if err := h.Fs.WriteText("/repo/package.json", `{"dependencies":{"react":"*"}} `); err != nil {
		t.Fatal(err)
	}
	findings := uiCraftProject(h, "/repo")
	if len(findings) != 4 {
		t.Fatal("assert failed: len(findings) != 4")
	}
	for i := range 4 {
		if findings[i].Rule != uiCraftRules[ucProjectBudget+i].ID {
			t.Fatal("assert failed: findings[i].Rule != uiCraftRules[ucProjectBudget + i].ID")
		}
	}
	if err := h.Fs.WriteText("/repo/budget.json", "{}"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/package.json", `{"peerDependencies":{"vue":"*"},"devDependencies":{"@axe-core/playwright":"*","@percy/cli":"*"},"optionalDependencies":{"@sentry/react":"*"}} `); err != nil {
		t.Fatal(err)
	}
	if len(uiCraftProject(h, "/repo")) != 0 {
		t.Fatal("assert failed: len(uiCraftProject(h, \"/repo\")) != 0")
	}
}

func Test_UICraft_UIMotionGuardsApplyOnlyToGuardedSiblingsAndRespectCSSPriority(t *testing.T) {
	text := `<div className="motion-safe:animate-in" />
<div className="animate-bounce" />
<div className="animate-in motion-reduce:animate-none" />`
	if !rt.Equal(ucTestLines("a.tsx", text, "ui-tailwind-motion-no-safe-variant"), []int{2}) {
		t.Fatal("assert failed: !rt.Equal(ucTestLines(\"a.tsx\", text, \"ui-tailwind-motion-no-safe-variant\"), []int{2})")
	}
	svelte := "<div transition:fade={{ duration: prefersReducedMotion.current ? 0 : 200 }} />\n<div transition:fade />"
	if !rt.Equal(ucTestLines("a.svelte", svelte, "ui-svelte-transition-no-reduced-motion"), []int{2}) {
		t.Fatal("assert failed: !rt.Equal(ucTestLines(\"a.svelte\", svelte, \"ui-svelte-transition-no-reduced-motion\"), []int{2})")
	}
	lottie := "import Lottie from 'lottie-react';\n<Lottie loop={prefersReducedMotion ? false : true} />\n<Lottie loop autoplay />"
	if !rt.Equal(ucTestLines("a.tsx", lottie, "ui-autoplay-loop-animation-unguarded"), []int{3}) {
		t.Fatal("assert failed: !rt.Equal(ucTestLines(\"a.tsx\", lottie, \"ui-autoplay-loop-animation-unguarded\"), []int{3})")
	}
	frame := `useFrame(
  () => { const s = ')';
    setCount(1);
  }
);`
	if !rt.Equal(ucTestLines("a.tsx", frame, "ui-r3f-setstate-in-useframe"), []int{3}) {
		t.Fatal("assert failed: !rt.Equal(ucTestLines(\"a.tsx\", frame, \"ui-r3f-setstate-in-useframe\"), []int{3})")
	}
	css := strings.Join([]string{"@media (prefers-reduced-motion: reduce) {\n", ".a:hover { transform: scale(2); transform: none !important; transition: none !important; }\n", ".b:hover { transform: none !important; transform: scale(2); transition: none !important; }\n", ".c:hover { transform: none !important; transform: scale(2) !important; transition: none !important; }\n", ".d:hover { transform: none !important; translate: 2px; transition: none !important; }\n", ".e:hover { transform-origin: 0 0; transform-origin: none !important; transition: none !important; }\n", ".f:hover { transition: transform 200ms !important; transition-property: 200ms !important; }\n", "}"}, "")
	if !rt.Equal(ucTestLines("a.css", css, "ui-hover-motion-on-touch"), []int{4, 5, 6, 7}) {
		t.Fatal("assert failed: !rt.Equal(ucTestLines(\"a.css\", css, \"ui-hover-motion-on-touch\"), []int{4, 5, 6, 7})")
	}
}

func Test_UICraft_UIContrastHandlesOpacityWCAGReferenceValuesAndLargeType(t *testing.T) {
	if ucLum(ucColor("#000")) != 0.0 {
		t.Fatal("assert failed: ucLum(ucColor(\"#000\")) != 0.0")
	}
	if !(math.Abs(ucLum(ucColor("white"))-1.0) < 1e-9) {
		t.Fatal("assert failed: !(math.Abs(ucLum(ucColor(\"white\")) - 1.0) < 1e-9)")
	}
	if !(math.Abs(1.05/(ucLum(ucColor("#767676"))+0.05)-4.54) < 0.01) {
		t.Fatal("assert failed: !(math.Abs(1.05 / (ucLum(ucColor(\"#767676\")) + 0.05) - 4.54) < 0.01)")
	}
	if !(math.Abs(ucLum(ucColor("oklch(100% 0 0)"))-1.0) < 0.001) {
		t.Fatalf("%s", "assert failed: !(math.Abs(ucLum(ucColor(\"oklch(100% 0 0)\")) - 1.0) < 0.001)")
	}
	if len(ucColor("rgba(0, 0, 0, 0.5)")) != 0 {
		t.Fatal("assert failed: len(ucColor(\"rgba(0, 0, 0, 0.5)\")) != 0")
	}
	if len(ucColor("rgb(0 0 0 / 100%)")) != 3 {
		t.Fatalf("%s", "assert failed: len(ucColor(\"rgb(0 0 0 / 100%)\")) != 3")
	}
	if ucLowContrast(ucDecls("color: #949494; background-color: #ffffff; font-size: 32px;")) {
		t.Fatal("assert failed: ucLowContrast(ucDecls(\"color: #949494; background-color: #ffffff; font-size: 32px;\"))")
	}
	if !ucLowContrast(ucDecls("color: #949494; background-color: #ffffff;")) {
		t.Fatal("assert failed: !ucLowContrast(ucDecls(\"color: #949494; background-color: #ffffff;\"))")
	}
}
