package dmb

import (
	"strings"
	"testing"
)

func Test_UIScan_UIScanPreservesCommentAndURLLinesAndExactEaseInTokens(t *testing.T) {
	source := "const a = 'https://example.com/*';\nconst b = `https://example.com/*`;\n/* cursor-none\ncursor-none */\n<section className=\"cursor-none\">Don't hide</section>\n"
	var hits []int
	for _, hit := range uiScan("Page.tsx", source) {
		if hit.Rule == "ui-cursor-none" {
			hits = append(hits, hit.Line)
		}
	}
	if !(len(hits) == 1 && hits[0] == 5) {
		t.Fatal("assert failed: !(len(hits) == 1 && hits[0] == 5)")
	}
	if uiEaseIn("<button classname=\"increase-indent release-info ease-in-out\">") {
		t.Fatal("assert failed: uiEaseIn(\"<button classname=\\\"increase-indent release-info ease-in-out\\\">\")")
	}
	if uiEaseIn("transition: opacity 200ms ease-in-out;") {
		t.Fatal("assert failed: uiEaseIn(\"transition: opacity 200ms ease-in-out;\")")
	}
	if !uiEaseIn("transition: opacity 200ms ease-in;") {
		t.Fatal("assert failed: !uiEaseIn(\"transition: opacity 200ms ease-in;\")")
	}
	if !uiEaseIn("<div classname=\"transition ease-in duration-150\">") {
		t.Fatal("assert failed: !uiEaseIn(\"<div classname=\\\"transition ease-in duration-150\\\">\")")
	}
	if !uiEaseIn("<div class=\"hover:ease-in\">") {
		t.Fatal("assert failed: !uiEaseIn(\"<div class=\\\"hover:ease-in\\\">\")")
	}
}

func Test_UIScan_UIScanHandlesJSXExpressionsVisibleLabelsAndPasteHandlers(t *testing.T) {
	source := "<button title=' '><svg><path/></svg></button>\n<input type='checkbox' class='rounded-full' onPaste={e => { e.preventDefault() }} />\n<span onClick={() => activate()}>open</span>\n<meta name='viewport' content='user-scalable = no'>"
	rules := uiTestRules("Fields.tsx", source)
	for _, name := range []string{"ui-icon-button-unlabeled", "ui-circular-checkbox", "ui-no-paste-block", "ui-clickable-div", "ui-no-zoom-disable"} {
		if !rules.Has(name) {
			t.Fatal("assert failed: !rules.Has(name)")
		}
	}
	if uiUnlabeled("<button aria-label={name}><svg/></button>") {
		t.Fatal("assert failed: uiUnlabeled(\"<button aria-label={name}><svg/></button>\")")
	}
	if uiUnlabeled("<button><i></i><span>submit</span></button>") {
		t.Fatal("assert failed: uiUnlabeled(\"<button><i></i><span>submit</span></button>\")")
	}
	if !uiTagViolation("<textarea onpaste='return false;'>", []string{"<textarea"}, true) {
		t.Fatal("assert failed: !uiTagViolation(\"<textarea onpaste='return false;'>\", []string{\"<textarea\"}, true)")
	}
	if uiTagViolation("<input onpaste={() => { return false }}/>", []string{"<input"}, true) {
		t.Fatal("assert failed: uiTagViolation(\"<input onpaste={() => { return false }}/>\", []string{\"<input\"}, true)")
	}
	if uiTagViolation("<span onclick={() => save()} role='button' tabindex={0}/>", []string{"<span"}, false) {
		t.Fatal("assert failed: uiTagViolation(\"<span onclick={() => save()} role='button' tabindex={0}/>\", []string{\"<span\"}, false)")
	}
}

func Test_UIScan_UIScanDetectsUtilityColorsMotionAndDecorativeStatusIndicators(t *testing.T) {
	source := `window.addEventListener('scroll', update);
ScrollTrigger.killAll();
<div className="bg-purple-500 blur-3xl" />
<h1 className='bg-clip-text text-transparent from-indigo-500'>Elevate your workflow</h1>
<span class='animate-pulse'/>Online
`
	rules := uiTestRules("Hero.tsx", source)
	for _, name := range []string{"ui-ai-slop-copy", "ui-gradient-text-slop", "ui-purple-slop-glow", "ui-scrolltrigger-killall", "ui-nonpassive-scroll", "ui-fake-live-pulse"} {
		if !rules.Has(name) {
			t.Fatal("assert failed: !rules.Has(name)")
		}
	}
	safe := "/* design-ok: gradient-text */\nwindow.addEventListener('wheel', fn, { passive: true });\n<h1 className='bg-clip-text text-transparent from-indigo-500'>Studio Archive</h1>"
	allowed := uiTestRules("Header.tsx", safe)
	if !(!allowed.Has("ui-nonpassive-scroll") && !allowed.Has("ui-gradient-text-slop")) {
		t.Fatal("assert failed: !(!allowed.Has(\"ui-nonpassive-scroll\") && !allowed.Has(\"ui-gradient-text-slop\"))")
	}
	if uiPulse("<span class='animate-pulse'/>live-action") {
		t.Fatal("assert failed: uiPulse(\"<span class='animate-pulse'/>live-action\")")
	}
}

func Test_UIScan_UIScanSeparatesCSSPropertiesAndHandlesKeyframeRegistrations(t *testing.T) {
	var source strings.Builder
	source.WriteString("body { cursor: none; background: #000; width: 100vw; }\n.orb { filter: blur(12px); transform: scale(0.00); }\n@keyframes shift { from { --glow: 0; } to { --glow: 1; } }\n")
	for range 6 {
		source.WriteString(".a { will-change: transform; transition: width 1s; }\n")
	}
	rules := uiTestRules("motion.css", source.String())
	for _, name := range []string{"ui-cursor-none", "ui-pure-black-surface", "ui-100vw-overflow", "ui-heavy-blur", "ui-scale-zero", "ui-keyframe-css-var", "ui-will-change-overuse", "ui-layout-transition", "ui-missing-reduced-motion"} {
		if !rules.Has(name) {
			t.Fatal("assert failed: !rules.Has(name)")
		}
	}
	if uiBlur("backdrop-filter: blur(24px); filter: blur(4px);") {
		t.Fatal("assert failed: uiBlur(\"backdrop-filter: blur(24px); filter: blur(4px);\")")
	}
	if uiKeyframeVariable("@property --v {} @keyframes shift { from { --v: 1; } }") {
		t.Fatal("assert failed: uiKeyframeVariable(\"@property --v {} @keyframes shift { from { --v: 1; } }\")")
	}
	if uiScaleZero("transform: scale(0.95)") {
		t.Fatal("assert failed: uiScaleZero(\"transform: scale(0.95)\")")
	}
	if uiBlack("background: #00000080") {
		t.Fatal("assert failed: uiBlack(\"background: #00000080\")")
	}
}

func Test_UIScan_UIScanCatchesRepeatedMotionBorderAndPalettePatterns(t *testing.T) {
	var css strings.Builder
	css.WriteString("body { font-family: 'Inter', system-ui; color:#111111; background:#f8fafc; }\n.a { color:#1e293b; background:#e2e8f0; border-color:#cbd5e1; }\n.b { color:#6366f1; }\n")
	for range 12 {
		css.WriteString(".item { border:1px solid #ccc; }\n")
	}
	rules := uiTestRules("theme.css", css.String())
	if !(rules.Has("ui-generic-inter-only") && rules.Has("ui-raw-hex-soup") && rules.Has("ui-border-budget")) {
		t.Fatal("assert failed: !(rules.Has(\"ui-generic-inter-only\") && rules.Has(\"ui-raw-hex-soup\") && rules.Has(\"ui-border-budget\"))")
	}
	var cards strings.Builder
	for range 4 {
		cards.WriteString("<motion.div initial={{ opacity: 0, y: 20 }}>a</motion.div>\n")
	}
	if !uiTestRules("Cards.tsx", cards.String()).Has("ui-uniform-fade-up-spam") {
		t.Fatal("assert failed: !uiTestRules(\"Cards.tsx\", cards.String()).Has(\"ui-uniform-fade-up-spam\")")
	}
}
