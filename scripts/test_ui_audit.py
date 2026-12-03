"""Unit tests for plugins/deepmodebot/skills/frontend-ui/scripts/ui_audit.py."""

import importlib.util
import sys
import tempfile
import unittest
from pathlib import Path

sys.dont_write_bytecode = True

ROOT = Path(__file__).resolve().parent.parent
AUDIT_PATH = ROOT / "plugins/deepmodebot/skills/frontend-ui/scripts/ui_audit.py"
SPEC = importlib.util.spec_from_file_location("ui_audit_mod", AUDIT_PATH)
ui_audit = importlib.util.module_from_spec(SPEC)
sys.modules[SPEC.name] = ui_audit
SPEC.loader.exec_module(ui_audit)


class UiAuditTests(unittest.TestCase):
    def test_flags_transition_all_missing_focus_reduced_motion_and_alt(self):
        bad_html = """<!doctype html>
<html>
<head><style>
.btn { transition: all 200ms ease-in; box-shadow: 0 4px 12px rgba(0, 0, 0, 0.15); }
</style></head>
<body><button class="btn bg-zinc-900">Go</button><img src="a.png"></body>
</html>"""
        findings = ui_audit.audit_source(bad_html, "index.html", ".html")
        rules = {f["rule"] for f in findings}
        self.assertIn("no-transition-all", rules)
        self.assertIn("no-ease-in-ui", rules)
        self.assertIn("semantic-color-tokens", rules)
        self.assertIn("img-alt", rules)
        self.assertIn("html-lang", rules)
        self.assertIn("meta-viewport", rules)
        self.assertIn("focus-visible", rules)
        self.assertIn("reduced-motion", rules)
        self.assertIn("oklch-ambient-shadow", rules)

    def test_flags_layout_transition_circular_checkbox_unlabeled_icon_btn_and_pure_black(self):
        bad_tsx = """export function Toolbar() {
  return (
    <div className="bg-black">
      <input type="checkbox" className="w-4 h-4 rounded-full" />
      <button className="icon-btn"><svg viewBox="0 0 16 16"><path d="M0 0h16v16H0z"/></svg></button>
      <meta name="viewport" content="width=device-width, initial-scale=1, user-scalable=no" />
      <input type="password" onPaste={(e) => { const x = {}; e.preventDefault(); }} />
      <div><span className="w-2 h-2 rounded-full animate-pulse"></span> LIVE</div>
    </div>
  );
}"""
        findings = ui_audit.audit_source(bad_tsx, "Toolbar.tsx", ".tsx")
        by_rule = {f["rule"]: f["severity"] for f in findings}
        self.assertEqual(by_rule.get("no-pure-black-surface"), "P1")
        self.assertEqual(by_rule.get("checkbox-not-circular"), "P1")
        self.assertEqual(by_rule.get("icon-button-label"), "P1")
        self.assertEqual(by_rule.get("no-zoom-disable"), "P1")
        self.assertEqual(by_rule.get("no-paste-block"), "P1")
        self.assertEqual(by_rule.get("no-fake-live-pulse"), "P2")
        bad_css = """.drawer { width: 100vw; transition: width 220ms ease-out; background: #000000; transform: scale(0); }
:focus-visible { outline: 2px solid var(--accent); }
@media (prefers-reduced-motion: reduce) { .drawer { transition: none; } }"""
        css_findings = ui_audit.audit_source(bad_css, "drawer.css", ".css")
        css_by_rule = {f["rule"]: f["severity"] for f in css_findings}
        self.assertEqual(css_by_rule.get("no-layout-transition"), "P1")
        self.assertEqual(css_by_rule.get("no-pure-black-surface"), "P1")
        self.assertEqual(css_by_rule.get("no-scale-zero-entry"), "P1")
        self.assertEqual(css_by_rule.get("no-100vw-overflow"), "P2")
        self.assertIn("trackedCapsEyebrows", ui_audit.BROWSER_AUDIT_SNIPPET)
        self.assertIn("overflowHiddenBreaksSticky", ui_audit.BROWSER_AUDIT_SNIPPET)

    def test_legitimate_buttons_styles_and_comments_do_not_false_positive(self):
        legit_tsx = """/* never use transition: width 200ms; background: #000000; transform: scale(0); */
export function SelectRow({ x, y }: { x: number; y: number }) {
  return (
    <div>
      <button type="button"><svg viewBox="0 0 16 16"></svg> English (US) <svg viewBox="0 0 12 12"></svg></button>
      <label><input type="checkbox" className="rounded-sm" /><span className="rounded-full">12</span></label>
      <input type="text" onPaste={handleOtpPaste} placeholder="preventDefault" />
      <div style={{ transition: "transform 150ms ease-out", width: 260, top: y, left: x }}>Menu</div>
    </div>
  );
}"""
        self.assertEqual(ui_audit.audit_source(legit_tsx, "SelectRow.tsx", ".tsx"), [])

        legit_css = """.badge-light { background: #ffffff; color: #000000; }
.avatar:hover { filter: grayscale(0); transform: scale(0.98); }
.btn { transition: transform 150ms ease-out } .card { padding: 16px; }
:focus-visible { outline: 2px solid var(--accent); }
@media (prefers-reduced-motion: reduce) { .btn { transition: none; } }"""
        self.assertEqual(ui_audit.audit_source(legit_css, "legit.css", ".css"), [])

    def test_clean_oklch_document_passes(self):
        good_html = """<!doctype html>
<html lang="en">
<head>
<meta name="viewport" content="width=device-width, initial-scale=1">
<style>
.btn { transition: transform 120ms ease-out; box-shadow: 0 1px 2px oklch(0 0 0 / 0.04); }
:focus-visible { outline: 2px solid var(--accent); }
@media (prefers-reduced-motion: reduce) { .btn { transition: none; } }
</style></head>
<body><button class="btn">Save changes</button><img src="a.png" alt="Preview"></body>
</html>"""
        with tempfile.TemporaryDirectory() as td:
            p = Path(td) / "clean.html"
            p.write_text(good_html, encoding="utf-8")
            report = ui_audit.audit_path(p)
            self.assertTrue(report["ok"], report)
            self.assertEqual(report["findings"], [])

    def test_flags_all_10_awwwards_ai_slop_and_animation_perf_rules(self):
        slop_tsx = """export function Hero() {
  window.addEventListener("scroll", onScroll);
  ScrollTrigger.killAll();
  return (
    <section className="cursor-none">
      <div className="bg-purple-500 blur-3xl" />
      <h1 className="bg-clip-text text-transparent bg-gradient-to-r from-indigo-500 to-purple-500">
        Elevate your workflow with a seamless experience
      </h1>
      <div onClick={openModal}>Launch</div>
    </section>
  );
}"""
        rules = {f["rule"] for f in ui_audit.audit_source(slop_tsx, "Hero.tsx", ".tsx")}
        for expected in (
            "no-ai-slop-copy",
            "no-gradient-text-slop",
            "no-purple-slop-glow",
            "no-cursor-none",
            "no-clickable-div",
            "no-nonpassive-scroll",
            "no-scrolltrigger-killall",
        ):
            self.assertIn(expected, rules, f"missing {expected} in {rules}")

        slop_css = """
body { cursor: none; }
.orb { filter: blur(24px); }
.a { will-change: transform; }
.b { will-change: transform; }
.c { will-change: transform; }
.d { will-change: transform; }
.e { will-change: transform; }
.f { will-change: transform; }
@keyframes shift { from { --glow: 0; } to { --glow: 1; } }
:focus-visible { outline: 2px solid var(--accent); }
@media (prefers-reduced-motion: reduce) { .orb { animation: none; } }
"""
        css_rules = {f["rule"] for f in ui_audit.audit_source(slop_css, "slop.css", ".css")}
        for expected in ("no-cursor-none", "no-heavy-blur", "no-keyframe-css-var", "no-will-change-overuse"):
            self.assertIn(expected, css_rules, f"missing {expected} in {css_rules}")

    def test_valid_frosted_backdrop_passive_scroll_property_keyframes_and_waivers_pass(self):
        clean_tsx = """/* design-ok: gradient-text */
export function Header() {
  window.addEventListener("scroll", onScroll, { passive: true });
  return (
    <header>
      <h1 className="bg-clip-text text-transparent from-indigo-500 to-purple-500">Studio Archive</h1>
      <div role="button" tabIndex={0} onClick={openNav}>Menu</div>
    </header>
  );
}"""
        self.assertEqual(ui_audit.audit_source(clean_tsx, "Header.tsx", ".tsx"), [])

        clean_css = """@property --p { syntax: "<number>"; inherits: false; initial-value: 0; }
.frosted { backdrop-filter: blur(16px) saturate(1.5); filter: blur(4px); }
@keyframes prog { from { --p: 0; } to { --p: 1; } }
:focus-visible { outline: 2px solid var(--accent); }
@media (prefers-reduced-motion: reduce) { .frosted { animation: none; } }"""
        self.assertEqual(ui_audit.audit_source(clean_css, "clean.css", ".css"), [])

    def test_visual_gate_evaluate_metrics_rejects_slop_and_accepts_awwwards_metrics(self):
        vg_path = ROOT / "plugins/deepmodebot/skills/frontend-ui/scripts/visual_gate.py"
        vg_spec = importlib.util.spec_from_file_location("visual_gate_mod", vg_path)
        vg = importlib.util.module_from_spec(vg_spec)
        sys.modules[vg_spec.name] = vg
        vg_spec.loader.exec_module(vg)

        slop_desktop = {
            "viewport": "1440x900", "overflowX": 24, "h1SizePx": 28, "bodySizePx": 16,
            "h1ToBodyRatio": 1.75, "fonts": ["Inter"], "loadedWebfonts": [],
            "maxNestedBorderDepth": 3, "transitionAllCount": 2,
            "lowContrastSamples": [{"tag": "p", "ratio": 2.1, "floor": 4.5}],
            "pureBlackSurfaces": [{"tag": "section", "w": 1200, "h": 600}],
            "cursorNoneElements": ["body"], "aiSlopCopyHits": ["Elevate your workflow"],
            "brokenImages": [], "unlabeledControls": [], "cls": 0.14,
            "nonPassiveScrollListeners": [{"type": "scroll", "target": "window", "passive": "unset"}],
            "loafMaxBlockingMs": 220,
        }
        slop_mobile = {
            "viewport": "390x844", "overflowX": 18, "tinyMobileTargets": [{"tag": "button", "w": 16, "h": 16}],
            "brokenImages": [], "unlabeledControls": [], "lowContrastSamples": [],
            "pureBlackSurfaces": [], "cursorNoneElements": [], "aiSlopCopyHits": [],
            "transitionAllCount": 0, "maxNestedBorderDepth": 1,
        }
        slop_res = vg.evaluate_metrics(slop_desktop, slop_mobile, {"hiddenTextCount": 3}, mode="persuade")
        self.assertFalse(slop_res["ok"])
        slop_rules = {f["rule"] for f in slop_res["findings"]}
        for req in (
            "desktop-horizontal-overflow", "mobile-horizontal-overflow", "timid-type-hierarchy",
            "generic-unloaded-typography", "desktop-cursor-none", "desktop-ai-slop-copy",
            "runtime-nonpassive-scroll", "reduced-motion-hidden-text", "mobile-tiny-tap-targets",
        ):
            self.assertIn(req, slop_rules)

        good_desktop = {
            "viewport": "1440x900", "overflowX": 0, "h1SizePx": 88, "bodySizePx": 16,
            "h1ToBodyRatio": 5.5, "fonts": ["Syne", "Plus Jakarta Sans"],
            "loadedWebfonts": ["Syne", "Plus Jakarta Sans"], "maxNestedBorderDepth": 1,
            "transitionAllCount": 0, "lowContrastSamples": [], "pureBlackSurfaces": [],
            "cursorNoneElements": [], "aiSlopCopyHits": [], "brokenImages": [],
            "unlabeledControls": [], "cls": 0.01, "nonPassiveScrollListeners": [],
            "loafMaxBlockingMs": 12,
        }
        good_mobile = {
            "viewport": "390x844", "overflowX": 0, "tinyMobileTargets": [], "smallMobileTargets": [],
            "smallText": [], "brokenImages": [], "unlabeledControls": [], "lowContrastSamples": [],
            "pureBlackSurfaces": [], "cursorNoneElements": [], "aiSlopCopyHits": [],
            "transitionAllCount": 0, "maxNestedBorderDepth": 1,
        }
        good_res = vg.evaluate_metrics(good_desktop, good_mobile, {"hiddenTextCount": 0}, mode="persuade")
        self.assertTrue(good_res["ok"], good_res)
        self.assertEqual(good_res["findings"], [])

    def test_structural_ai_template_static_rules_and_hover_contact_metrics(self):
        inter_hex_css = """
body { font-family: "Inter", system-ui, sans-serif; color: #111111; background: #f8fafc; }
.a { color: #1e293b; background: #e2e8f0; border-color: #cbd5e1; }
.b { color: #6366f1; }
:focus-visible { outline: 2px solid #6366f1; }
"""
        rules = {f["rule"] for f in ui_audit.audit_source(inter_hex_css, "template.css", ".css")}
        self.assertIn("no-generic-inter-only", rules)
        self.assertIn("no-raw-hex-soup", rules)

        fade_tsx = "\n".join(
            f'<motion.div initial={{{{ opacity: 0, y: 20 }}}} animate={{{{ opacity: 1, y: 0 }}}}>Item {i}</motion.div>'
            for i in range(4)
        )
        fade_rules = {f["rule"] for f in ui_audit.audit_source(fade_tsx, "Cards.tsx", ".tsx")}
        self.assertIn("no-uniform-fade-up-spam", fade_rules)

        vg_path = ROOT / "plugins/deepmodebot/skills/frontend-ui/scripts/visual_gate.py"
        vg_spec = importlib.util.spec_from_file_location("visual_gate_mod2", vg_path)
        vg = importlib.util.module_from_spec(vg_spec)
        sys.modules[vg_spec.name] = vg
        vg_spec.loader.exec_module(vg)
        res = vg.evaluate_metrics(
            {
                "viewport": "1440x900", "overflowX": 0, "h1SizePx": 80, "bodySizePx": 16,
                "h1ToBodyRatio": 5.0, "fonts": ["Syne"], "loadedWebfonts": ["Syne"],
                "maxNestedBorderDepth": 1, "transitionAllCount": 0, "lowContrastSamples": [],
                "pureBlackSurfaces": [], "cursorNoneElements": [], "aiSlopCopyHits": [],
                "brokenImages": [], "unlabeledControls": [], "cls": 0.0,
                "nonPassiveScrollListeners": [], "loafMaxBlockingMs": 10,
                "cardGridSoup": [{"count": 3, "cardW": 320, "cardH": 220}],
                "templatePillEyebrow": True,
            },
            {
                "viewport": "390x844", "overflowX": 0, "tinyMobileTargets": [], "smallMobileTargets": [],
                "smallText": [], "brokenImages": [], "unlabeledControls": [], "lowContrastSamples": [],
                "pureBlackSurfaces": [], "cursorNoneElements": [], "aiSlopCopyHits": [],
                "transitionAllCount": 0, "maxNestedBorderDepth": 1,
            },
            {"hiddenTextCount": 0},
            mode="persuade",
            hover_probe={"probed": 3, "responsive": 0, "targets": [{"text": "Start", "changed": False}]},
        )
        self.assertFalse(res["ok"])
        found = {f["rule"] for f in res["findings"]}
        self.assertIn("desktop-dead-hover-targets", found)
        self.assertIn("desktop-symmetrical-card-grid-soup", found)
        self.assertIn("desktop-template-pill-eyebrow", found)

    def test_taste_init_locks_web_and_mobile_preferences_and_150_ux_rules(self):
        import json
        import subprocess
        import tempfile

        script = ROOT / "plugins/deepmodebot/skills/frontend-ui/scripts/taste_init.py"
        listed = subprocess.run(
            [sys.executable, "-B", str(script), "--list-presets", "--json"],
            capture_output=True, text=True, encoding="utf-8", check=True,
        )
        presets = json.loads(listed.stdout)
        self.assertIn("hardware", presets["web_presets"])
        self.assertIn("topo", presets["web_presets"])
        self.assertIn("bottom-tabs", presets["mobile_patterns"])
        self.assertIn("sheet-drawer", presets["mobile_patterns"])

        with tempfile.TemporaryDirectory() as td:
            root = Path(td)
            fail_check = subprocess.run(
                [sys.executable, "-B", str(script), "check", "--root", str(root)],
                capture_output=True, text=True, encoding="utf-8",
            )
            self.assertEqual(fail_check.returncode, 1)

            init_run = subprocess.run(
                [
                    sys.executable, "-B", str(script), "--root", str(root),
                    "--project", "Orbit Console", "--mode", "operate",
                    "--web-preset", "hardware", "--mobile-pattern", "bottom-tabs",
                    "--pov", "Machined telemetry console with hairline hierarchy.",
                ],
                capture_output=True, text=True, encoding="utf-8",
            )
            self.assertEqual(init_run.returncode, 0, init_run.stderr)
            taste = (root / "TASTE.md").read_text(encoding="utf-8")
            ux = (root / "UX_RULES.md").read_text(encoding="utf-8")
            self.assertIn("Orbit Console", taste)
            self.assertIn("1440×900", taste)
            self.assertIn("390×844", taste)
            self.assertIn("OPAL HARDWARE", taste)
            self.assertIn("Bottom Tab Bar", taste)
            self.assertIn("150. **Verify every UI change visually", ux)

            ok_check = subprocess.run(
                [sys.executable, "-B", str(script), "check", "--root", str(root)],
                capture_output=True, text=True, encoding="utf-8",
            )
            self.assertEqual(ok_check.returncode, 0, ok_check.stdout + ok_check.stderr)


if __name__ == "__main__":
    unittest.main()
