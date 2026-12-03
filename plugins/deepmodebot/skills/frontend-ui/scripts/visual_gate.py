#!/usr/bin/env python3
"""Self-contained fail-closed Playwright visual, accessibility, and runtime perf gate.

    python -B visual_gate.py <url-or-local-path> [--mode operate|persuade] [--out-dir .scratch/ui-gate] [--json]

Verifies real rendered UI across 3 isolated contexts inside one Chromium instance:
1. Desktop 1440x900 (top + mid-scroll, LCP/CLS/LoAF, non-passive scroll listeners, keyboard Tab focus)
2. Mobile 390x844 (DPR 2, touch, horizontal overflow excluding scrollers, tap targets, small text)
3. Reduced-motion (emulated prefers-reduced-motion: reduce, hidden readable text check)

Emits screenshots + structured ui-gate-receipt.json and exits non-zero on any P0/P1 violation.
Zero external CDN dependencies; never writes bytecode caches.
"""

from __future__ import annotations

import argparse
import base64
import functools
import hashlib
import http.server
import json
import socketserver
import sys
import threading
import time
from pathlib import Path
from typing import Any

sys.dont_write_bytecode = True

RUNTIME_INIT_SCRIPT = r"""(() => {
  const perf = {
    lcpMs: null,
    cls: 0,
    longTaskCount: 0,
    longTaskMaxMs: 0,
    loafCount: 0,
    loafMaxBlockingMs: 0,
    nonPassiveScrollListeners: [],
  };
  window.__dmbPerf = perf;

  try {
    new PerformanceObserver((list) => {
      for (const e of list.getEntries()) {
        if (typeof e.startTime === "number") perf.lcpMs = Math.round(e.startTime);
      }
    }).observe({ type: "largest-contentful-paint", buffered: true });
  } catch {}

  try {
    new PerformanceObserver((list) => {
      for (const e of list.getEntries()) {
        if (!e.hadRecentInput && typeof e.value === "number") {
          perf.cls = Number((perf.cls + e.value).toFixed(4));
        }
      }
    }).observe({ type: "layout-shift", buffered: true });
  } catch {}

  try {
    new PerformanceObserver((list) => {
      for (const e of list.getEntries()) {
        perf.longTaskCount += 1;
        if (e.duration > perf.longTaskMaxMs) perf.longTaskMaxMs = Math.round(e.duration);
      }
    }).observe({ type: "longtask", buffered: true });
  } catch {}

  try {
    new PerformanceObserver((list) => {
      for (const e of list.getEntries()) {
        perf.loafCount += 1;
        const blk = typeof e.blockingDuration === "number" ? e.blockingDuration : 0;
        if (blk > perf.loafMaxBlockingMs) perf.loafMaxBlockingMs = Math.round(blk);
      }
    }).observe({ type: "long-animation-frame", buffered: true });
  } catch {}

  const origAdd = EventTarget.prototype.addEventListener;
  EventTarget.prototype.addEventListener = function(type, listener, options) {
    if (type === "scroll" || type === "wheel" || type === "touchmove") {
      const passive = typeof options === "object" && options !== null ? options.passive : undefined;
      if (passive !== true && perf.nonPassiveScrollListeners.length < 12) {
        const tag = this && this.tagName ? this.tagName.toLowerCase() : (this === window ? "window" : "target");
        perf.nonPassiveScrollListeners.push({ type, target: tag, passive: passive === undefined ? "unset" : passive });
      }
    }
    return origAdd.call(this, type, listener, options);
  };
})();"""

DOM_AUDIT_SCRIPT = r"""() => {
  const vw = window.innerWidth;
  const vh = window.innerHeight;
  const docEl = document.documentElement;
  const bodyCs = getComputedStyle(document.body);
  const bodySize = parseFloat(bodyCs.fontSize) || 16;
  const h1 = document.querySelector("h1");
  const h1Size = h1 ? parseFloat(getComputedStyle(h1).fontSize) : 0;
  const loadedFonts = document.fonts
    ? [...new Set([...document.fonts].filter(f => f.status === "loaded").map(f => f.family.replace(/['"]/g, "")))]
    : [];

  const cv = document.createElement("canvas");
  cv.width = 1; cv.height = 1;
  const ctx = cv.getContext("2d", { willReadFrequently: true });
  const toRgba = (color) => {
    if (!ctx || !color || color === "transparent") return [0, 0, 0, 0];
    ctx.clearRect(0, 0, 1, 1);
    ctx.fillStyle = "rgba(0,0,0,0)";
    ctx.fillStyle = color;
    ctx.fillRect(0, 0, 1, 1);
    const d = ctx.getImageData(0, 0, 1, 1).data;
    return [d[0], d[1], d[2], d[3] / 255];
  };
  const blend = (fg, bg) => {
    const a = fg[3];
    return [fg[0] * a + bg[0] * (1 - a), fg[1] * a + bg[1] * (1 - a), fg[2] * a + bg[2] * (1 - a), 1];
  };
  const lum = ([r, g, b]) => {
    const f = c => { const s = c / 255; return s <= 0.03928 ? s / 12.92 : ((s + 0.055) / 1.055) ** 2.4; };
    return 0.2126 * f(r) + 0.7152 * f(g) + 0.0722 * f(b);
  };
  const contrast = (c1, c2) => {
    const l1 = lum(c1), l2 = lum(c2);
    return (Math.max(l1, l2) + 0.05) / (Math.min(l1, l2) + 0.05);
  };
  const effectiveBg = (el) => {
    const chain = [];
    for (let n = el; n; n = n.parentElement) {
      const bg = toRgba(getComputedStyle(n).backgroundColor);
      if (bg[3] > 0) chain.push(bg);
      if (bg[3] >= 0.99) break;
    }
    const isDark = /dark/i.test(getComputedStyle(docEl).colorScheme || "") && !/^\s*light\b/i.test(getComputedStyle(docEl).colorScheme || "");
    let acc = isDark ? [18, 18, 18, 1] : [255, 255, 255, 1];
    for (let i = chain.length - 1; i >= 0; i--) acc = blend(chain[i], acc);
    return acc;
  };
  const isSrOnly = (el, cs) => {
    if (cs.clip === "rect(0px, 0px, 0px, 0px)" || cs.clipPath === "inset(50%)") return true;
    const r = el.getBoundingClientRect();
    return r.width <= 1 && r.height <= 1 && cs.overflow === "hidden";
  };
  const insideHorizontalScroller = (el) => {
    for (let p = el.parentElement; p && p !== document.body && p !== docEl; p = p.parentElement) {
      const pcs = getComputedStyle(p);
      if ((pcs.overflowX === "auto" || pcs.overflowX === "scroll" || pcs.overflowX === "hidden" || pcs.overflowX === "clip") && p.scrollWidth > p.clientWidth + 2) {
        return true;
      }
    }
    return false;
  };

  const fonts = new Set();
  const fontSizes = new Set();
  let maxBorderDepth = 0;
  let transitionAllCount = 0;
  const lowContrast = [];
  const smallMobileTargets = [];
  const tinyMobileTargets = [];
  const smallText = [];
  const unlabeledControls = [];
  const pureBlackSurfaces = [];
  const cursorNoneElements = [];
  const overflowOffenders = [];
  const aiSlopCopyHits = [];
  const depthMap = new WeakMap();
  const slopRe = /\b(?:elevate your|revolutionize your|seamless experience|unlock the power|supercharge your|cutting[- ]edge solution|next[- ]generation platform|crafting digital experiences|lorem ipsum|acme corp)\b/i;

  for (const el of document.querySelectorAll("body *")) {
    const cs = getComputedStyle(el);
    if (cs.display === "none" || cs.visibility === "hidden" || parseFloat(cs.opacity) === 0) continue;
    const r = el.getBoundingClientRect();
    if (r.width === 0 && r.height === 0) continue;

    fonts.add(cs.fontFamily.split(",")[0].replace(/['"]/g, "").trim());
    fontSizes.add(Math.round(parseFloat(cs.fontSize) || 16));

    if (cs.cursor === "none" && cursorNoneElements.length < 6) {
      cursorNoneElements.push(el.tagName.toLowerCase());
    }
    const hasDur = cs.transitionDuration.split(",").some(d => parseFloat(d) > 0);
    if (hasDur && cs.transitionProperty.split(",").some(p => p.trim() === "all")) transitionAllCount += 1;

    const hasBorder = ["Top", "Right", "Bottom", "Left"].some(
      s => parseFloat(cs[`border${s}Width`]) > 0 && cs[`border${s}Style`] !== "none" && toRgba(cs[`border${s}Color`])[3] > 0
    );
    const parentDepth = el.parentElement ? (depthMap.get(el.parentElement) || 0) : 0;
    const depth = parentDepth + (hasBorder ? 1 : 0);
    depthMap.set(el, depth);
    if (hasBorder && depth > maxBorderDepth) maxBorderDepth = depth;

    if (r.width >= 200 && r.height >= 120 && cs.backgroundColor === "rgb(0, 0, 0)" && pureBlackSurfaces.length < 6) {
      pureBlackSurfaces.push({ tag: el.tagName.toLowerCase(), w: Math.round(r.width), h: Math.round(r.height) });
    }
    if (r.right > vw + 2 && !insideHorizontalScroller(el) && overflowOffenders.length < 6) {
      overflowOffenders.push({ tag: el.tagName.toLowerCase(), right: Math.round(r.right), vw });
    }

    if (el.children.length === 0 && !isSrOnly(el, cs)) {
      const txt = (el.textContent || "").trim();
      if (txt) {
        if (slopRe.test(txt) && aiSlopCopyHits.length < 6) {
          aiSlopCopyHits.push(txt.slice(0, 80));
        }
        const fs = parseFloat(cs.fontSize) || 16;
        if (vw <= 500 && fs < 12 && smallText.length < 6) {
          smallText.push({ tag: el.tagName.toLowerCase(), fs: Number(fs.toFixed(1)), text: txt.slice(0, 28) });
        }
        if (r.top < vh * 2 && r.bottom > 0 && lowContrast.length < 8) {
          const bg = effectiveBg(el);
          const fg = blend(toRgba(cs.color), bg);
          const ratio = contrast(fg, bg);
          const bold = parseInt(cs.fontWeight, 10) >= 700;
          const floor = (fs >= 24 || (bold && fs >= 18.66)) ? 3.0 : 4.5;
          if (ratio < floor) {
            lowContrast.push({ tag: el.tagName.toLowerCase(), ratio: Number(ratio.toFixed(2)), floor, text: txt.slice(0, 32) });
          }
        }
      }
    }

    if (el.matches("button, a[href], input, select, textarea, [role='button']")) {
      if (vw <= 500 && !isSrOnly(el, cs)) {
        if ((r.width < 24 || r.height < 24) && tinyMobileTargets.length < 8) {
          tinyMobileTargets.push({ tag: el.tagName.toLowerCase(), w: Math.round(r.width), h: Math.round(r.height) });
        } else if ((r.width < 44 || r.height < 44) && smallMobileTargets.length < 8) {
          smallMobileTargets.push({ tag: el.tagName.toLowerCase(), w: Math.round(r.width), h: Math.round(r.height) });
        }
      }
      if (el.matches("button, a[href], [role='button']")) {
        const vis = (el.textContent || "").trim();
        const name = (el.getAttribute("aria-label") || vis).trim();
        if (!name && !el.getAttribute("aria-labelledby") && unlabeledControls.length < 8) {
          unlabeledControls.push(el.outerHTML.slice(0, 80));
        }
      }
    }
  }

  const cardGridSoup = [];
  for (const box of document.querySelectorAll("div, section, ul")) {
    const kids = [...box.children].filter(k => {
      const kr = k.getBoundingClientRect();
      return kr.width >= 160 && kr.height >= 120;
    });
    if (kids.length >= 3 && kids.length <= 6 && cardGridSoup.length < 4) {
      const rects = kids.map(k => k.getBoundingClientRect());
      const w0 = rects[0].width, h0 = rects[0].height;
      const sameSize = rects.every(rc => Math.abs(rc.width - w0) <= w0 * 0.08 && Math.abs(rc.height - h0) <= h0 * 0.12);
      const sameRow = rects.every(rc => Math.abs(rc.top - rects[0].top) <= 12);
      const allCardLike = kids.every(k => {
        const kcs = getComputedStyle(k);
        const hasBox = parseFloat(kcs.borderTopWidth) > 0 || toRgba(kcs.backgroundColor)[3] > 0.04;
        return hasBox && k.querySelector("svg") && k.querySelector("h2, h3, h4") && k.querySelector("p");
      });
      if (sameSize && sameRow && allCardLike) {
        cardGridSoup.push({ count: kids.length, cardW: Math.round(w0), cardH: Math.round(h0) });
      }
    }
  }

  let templatePillEyebrow = false;
  if (h1) {
    const prev = h1.previousElementSibling;
    if (prev && prev.children.length <= 2) {
      const pcs = getComputedStyle(prev);
      const pr = prev.getBoundingClientRect();
      const h1cs = getComputedStyle(h1);
      const rad = parseFloat(pcs.borderTopLeftRadius) || 0;
      if (rad >= 14 && pr.height <= 44 && (prev.textContent || "").trim().length <= 44 && h1cs.textAlign === "center") {
        templatePillEyebrow = true;
      }
    }
  }

  const brokenImages = [...document.images].filter(i => !i.complete || i.naturalWidth === 0).map(i => i.src).slice(0, 8);
  const overflowX = Math.max(0, docEl.scrollWidth - vw);
  const perf = window.__dmbPerf || {};

  return {
    viewport: `${vw}x${vh}`,
    overflowX,
    overflowOffenders,
    bodySizePx: bodySize,
    h1SizePx: h1Size,
    h1ToBodyRatio: h1Size ? Number((h1Size / bodySize).toFixed(2)) : null,
    fonts: [...fonts].slice(0, 10),
    loadedWebfonts: loadedFonts.slice(0, 10),
    uniqueFontSizes: fontSizes.size,
    maxNestedBorderDepth: maxBorderDepth,
    transitionAllCount,
    lowContrastSamples: lowContrast,
    tinyMobileTargets,
    smallMobileTargets,
    smallText,
    unlabeledControls,
    pureBlackSurfaces,
    cursorNoneElements,
    brokenImages,
    aiSlopCopyHits,
    cardGridSoup,
    templatePillEyebrow,
    lcpMs: perf.lcpMs ?? null,
    cls: perf.cls ?? 0,
    longTaskCount: perf.longTaskCount ?? 0,
    longTaskMaxMs: perf.longTaskMaxMs ?? 0,
    loafCount: perf.loafCount ?? 0,
    loafMaxBlockingMs: perf.loafMaxBlockingMs ?? 0,
    nonPassiveScrollListeners: perf.nonPassiveScrollListeners || [],
  };
}"""

REDUCED_MOTION_SCRIPT = r"""() => {
  const hiddenText = [];
  for (const el of document.querySelectorAll("h1, h2, h3, p, a, button")) {
    const r = el.getBoundingClientRect();
    const txt = (el.textContent || "").trim();
    if (!txt || r.height <= 0 || r.width <= 0) continue;
    let hidden = false;
    for (let n = el; n && n !== document.documentElement; n = n.parentElement) {
      const cs = getComputedStyle(n);
      if (cs.display === "none" || cs.visibility === "hidden" || parseFloat(cs.opacity) < 0.05) {
        hidden = true;
        break;
      }
    }
    if (hidden && hiddenText.length < 8) {
      hiddenText.push({ tag: el.tagName.toLowerCase(), text: txt.slice(0, 40) });
    }
  }
  return { hiddenTextCount: hiddenText.length, hiddenText };
}"""

GENERIC_FONTS = frozenset({
    "inter", "roboto", "arial", "helvetica", "helvetica neue", "sans-serif",
    "serif", "monospace", "system-ui", "-apple-system", "blinkmacsystemfont",
    "segoe ui", "times new roman", "times", "",
})


def _audit_viewport_findings(vp_name: str, data: dict[str, Any], add: Any) -> None:
    if (data.get("overflowX") or 0) > 1:
        add("P0", f"{vp_name}-horizontal-overflow",
            f"Horizontal overflow of {data['overflowX']}px at {data.get('viewport')}.",
            data.get("overflowOffenders"))
    if data.get("brokenImages"):
        add("P0", f"{vp_name}-broken-images",
            f"{len(data['brokenImages'])} broken image(s) failed to load.",
            data["brokenImages"])
    if data.get("unlabeledControls"):
        add("P1", f"{vp_name}-unlabeled-controls",
            f"{len(data['unlabeledControls'])} interactive control(s) lack accessible names.",
            data["unlabeledControls"])
    if data.get("lowContrastSamples"):
        add("P1", f"{vp_name}-low-contrast",
            f"{len(data['lowContrastSamples'])} text sample(s) fail WCAG AA contrast.",
            data["lowContrastSamples"][:4])
    if data.get("pureBlackSurfaces"):
        add("P1", f"{vp_name}-pure-black-surface",
            "Large pure #000000 surface detected; use tinted dark OKLCH surfaces.",
            data["pureBlackSurfaces"])
    if data.get("cursorNoneElements"):
        add("P1", f"{vp_name}-cursor-none",
            "Native OS cursor hidden via `cursor: none`.",
            data["cursorNoneElements"])
    if data.get("aiSlopCopyHits"):
        add("P1", f"{vp_name}-ai-slop-copy",
            "Generic AI-slop buzzword copy rendered on page.",
            data["aiSlopCopyHits"])
    if (data.get("transitionAllCount") or 0) > 0:
        add("P1", f"{vp_name}-transition-all",
            f"{data['transitionAllCount']} element(s) use `transition: all`.")
    if (data.get("maxNestedBorderDepth") or 0) >= 3:
        add("P1", f"{vp_name}-border-soup",
            f"Nested bordered container depth is {data['maxNestedBorderDepth']} (max 1–2).")
    elif (data.get("maxNestedBorderDepth") or 0) == 2:
        add("P2", f"{vp_name}-border-depth",
            "Nested bordered container depth is 2; prefer spacing or hairlines.")
    if data.get("cardGridSoup"):
        add("P2", f"{vp_name}-symmetrical-card-grid-soup",
            "Symmetrical 3+ bordered icon+heading+paragraph SaaS card grid detected; use asymmetric or distinct layout families.",
            data["cardGridSoup"])
    if data.get("templatePillEyebrow"):
        add("P2", f"{vp_name}-template-pill-eyebrow",
            "Centered rounded pill eyebrow above H1 (generic SaaS template chrome).")


def evaluate_metrics(
    desktop: dict[str, Any],
    mobile: dict[str, Any],
    reduced: dict[str, Any],
    *,
    mode: str = "persuade",
    console_errors: list[str] | None = None,
    page_errors: list[str] | None = None,
    invisible_focus_stops: int = 0,
    hover_probe: dict[str, Any] | None = None,
) -> dict[str, Any]:
    findings: list[dict[str, Any]] = []
    c_errs = list(console_errors or [])
    p_errs = list(page_errors or [])

    def add(sev: str, rule: str, msg: str, evidence: Any = None) -> None:
        item = {"severity": sev, "rule": rule, "message": msg}
        if evidence is not None:
            item["evidence"] = evidence
        findings.append(item)

    if p_errs:
        add("P0", "runtime-page-errors", f"{len(p_errs)} uncaught page error(s) in browser.", p_errs[:4])
    if c_errs:
        add("P1", "runtime-console-errors", f"{len(c_errs)} console error(s) in browser.", c_errs[:4])

    _audit_viewport_findings("desktop", desktop, add)
    _audit_viewport_findings("mobile", mobile, add)

    if mobile.get("tinyMobileTargets"):
        add("P1", "mobile-tiny-tap-targets",
            f"{len(mobile['tinyMobileTargets'])} mobile tap target(s) smaller than 24px.",
            mobile["tinyMobileTargets"])
    elif mobile.get("smallMobileTargets"):
        add("P2", "mobile-sub44-tap-targets",
            f"{len(mobile['smallMobileTargets'])} mobile tap target(s) smaller than 44px.",
            mobile["smallMobileTargets"])
    if mobile.get("smallText"):
        add("P2", "mobile-small-text",
            f"{len(mobile['smallText'])} text node(s) smaller than 12px on mobile.",
            mobile["smallText"])

    ratio = desktop.get("h1ToBodyRatio")
    min_ratio = 3.0 if mode == "persuade" else 1.5
    if desktop.get("h1SizePx", 0) <= 0:
        add("P1", "missing-visible-h1", "No visible `<h1>` found on desktop viewport.")
    elif ratio is not None and ratio < min_ratio:
        add("P1", "timid-type-hierarchy",
            f"Desktop h1/body ratio is {ratio}x (minimum {min_ratio}x for {mode} mode).")

    loaded = [f.strip().lower() for f in (desktop.get("loadedWebfonts") or []) if f.strip()]
    used = [f.strip().lower() for f in (desktop.get("fonts") or []) if f.strip()]
    if mode == "persuade" and not loaded and bool(used) and all(f in GENERIC_FONTS for f in used):
        add("P1", "generic-unloaded-typography",
            "Persuade page loaded 0 webfonts and fell back to generic/system/Inter fonts only.",
            {"fonts": desktop.get("fonts"), "loadedWebfonts": desktop.get("loadedWebfonts")})

    if (desktop.get("cls") or 0) >= 0.1:
        add("P1", "high-cls", f"Cumulative Layout Shift is {desktop['cls']} (must be < 0.05).")
    elif (desktop.get("cls") or 0) >= 0.05:
        add("P2", "elevated-cls", f"Cumulative Layout Shift is {desktop['cls']} (target < 0.05).")

    if desktop.get("nonPassiveScrollListeners"):
        add("P1", "runtime-nonpassive-scroll",
            "Non-passive scroll/wheel/touchmove listener attached at runtime.",
            desktop["nonPassiveScrollListeners"])
    if (desktop.get("loafMaxBlockingMs") or 0) > 150:
        add("P1", "long-animation-frame",
            f"Long Animation Frame blocking duration reached {desktop['loafMaxBlockingMs']}ms (> 150ms).")
    if (reduced.get("hiddenTextCount") or 0) > 0:
        add("P1", "reduced-motion-hidden-text",
            f"{reduced['hiddenTextCount']} readable text node(s) remain hidden under prefers-reduced-motion: reduce.",
            reduced.get("hiddenText"))
    if invisible_focus_stops > 0:
        add("P1", "invisible-keyboard-focus",
            f"{invisible_focus_stops} keyboard Tab stop(s) landed on hidden/0-size elements.")
    if hover_probe and (hover_probe.get("probed") or 0) >= 2 and (hover_probe.get("responsive") or 0) == 0:
        add("P1", "desktop-dead-hover-targets",
            f"0/{hover_probe['probed']} primary interactive controls showed any visual hover change.",
            hover_probe.get("targets"))

    counts = {"P0": 0, "P1": 0, "P2": 0}
    for f in findings:
        counts[f["severity"]] = counts.get(f["severity"], 0) + 1
    return {
        "mode": mode,
        "ok": counts["P0"] == 0 and counts["P1"] == 0,
        "counts": counts,
        "findings": findings,
    }


class _QuietHandler(http.server.SimpleHTTPRequestHandler):
    def log_message(self, format: str, *args: Any) -> None:
        return


def _start_local_server(target: Path) -> tuple[socketserver.TCPServer, str]:
    serve_dir = target if target.is_dir() else target.parent
    rel_file = "" if target.is_dir() else target.name
    handler = functools.partial(_QuietHandler, directory=str(serve_dir))
    httpd = socketserver.TCPServer(("127.0.0.1", 0), handler)
    port = httpd.server_address[1]
    thread = threading.Thread(target=httpd.serve_forever, daemon=True)
    thread.start()
    return httpd, f"http://127.0.0.1:{port}/{rel_file}"


def _launch_browser(p: Any):
    launch_args = ["--enable-unsafe-swiftshader", "--ignore-gpu-blocklist"]
    attempts: list[str] = []
    for channel in (None, "chrome", "msedge"):
        kwargs: dict[str, Any] = {"headless": True, "args": launch_args}
        if channel is not None:
            kwargs["channel"] = channel
        try:
            return p.chromium.launch(**kwargs)
        except (OSError, RuntimeError) as exc:
            attempts.append(f"{channel or 'chromium'}: {exc}")
    raise RuntimeError("Could not launch Chromium/Chrome/Edge: " + "; ".join(attempts))


HASH_EXTS = frozenset({".html", ".htm", ".css", ".scss", ".jsx", ".tsx", ".vue", ".svelte", ".astro"})
SKIP_HASH_DIRS = frozenset({".git", ".scratch", ".worktrees", "node_modules", "__pycache__", "dist", "build", ".next"})


def _compute_local_file_hashes(target: Path) -> tuple[dict[str, str], str]:
    files: list[Path] = []
    base = target.parent if target.is_file() else target
    if target.is_file():
        files.append(target)
    else:
        for p in sorted(target.rglob("*")):
            if p.is_file() and p.suffix.lower() in HASH_EXTS and not any(part in SKIP_HASH_DIRS for part in p.parts):
                files.append(p)
    file_hashes: dict[str, str] = {}
    agg = hashlib.sha256()
    for p in files[:200]:
        rel = p.relative_to(base).as_posix()
        digest = hashlib.sha256(p.read_bytes()).hexdigest()
        file_hashes[rel] = digest
        agg.update(f"{rel}:{digest}\n".encode("utf-8"))
    return file_hashes, agg.hexdigest()


def _probe_hover_interactivity(d_page: Any) -> dict[str, Any]:
    style_js = """el => {
      const cs = getComputedStyle(el);
      return [cs.transform, cs.backgroundColor, cs.color, cs.borderColor, cs.opacity,
              cs.boxShadow, cs.textDecorationColor, cs.letterSpacing, cs.scale, cs.outlineColor].join("|");
    }"""
    loc = d_page.locator("main button, main a[href], header a[href], button")
    total = min(loc.count(), 12)
    probed = 0
    responsive = 0
    targets: list[dict[str, Any]] = []
    for i in range(total):
        if probed >= 6:
            break
        item = loc.nth(i)
        box = item.bounding_box()
        if not box or box["width"] < 24 or box["height"] < 20 or box["y"] < 0 or box["y"] > 860:
            continue
        before = item.evaluate(style_js)
        item.hover(timeout=2000)
        d_page.wait_for_timeout(120)
        after = item.evaluate(style_js)
        changed = before != after
        probed += 1
        if changed:
            responsive += 1
        targets.append({"text": (item.inner_text() or "")[:28].strip(), "changed": changed})
    d_page.mouse.move(2, 2)
    return {"probed": probed, "responsive": responsive, "targets": targets}


def _build_contact_sheet(browser: Any, screenshots: dict[str, str], out_dir: Path | None) -> str | None:
    if out_dir is None:
        return None
    panels = [
        ("Desktop 1440x900 (Top)", screenshots.get("desktop_top")),
        ("Desktop 1440x900 (Mid)", screenshots.get("desktop_mid")),
        ("Mobile 390x844", screenshots.get("mobile_top")),
    ]
    encoded: list[tuple[str, str]] = []
    for label, pstr in panels:
        if pstr and Path(pstr).is_file():
            b64 = base64.b64encode(Path(pstr).read_bytes()).decode("ascii")
            encoded.append((label, f"data:image/png;base64,{b64}"))
    if len(encoded) < 2:
        return None
    cards = "".join(
        f'<figure><figcaption>{lbl}</figcaption><img src="{src}" /></figure>'
        for lbl, src in encoded
    )
    html = (
        "<!doctype html><html><head><style>"
        "body{margin:0;padding:24px;background:#111318;color:#eef2f7;font:600 14px/1.4 system-ui,sans-serif}"
        ".grid{display:grid;grid-template-columns:1.6fr 1.6fr 0.65fr;gap:18px;align-items:start}"
        "figure{margin:0;background:#1a1e26;padding:12px;border-radius:10px;border:1px solid #2b3240}"
        "figcaption{margin-bottom:8px;letter-spacing:.02em}img{width:100%;height:auto;display:block;border-radius:6px}"
        "</style></head><body><div class='grid'>" + cards + "</div></body></html>"
    )
    ctx = browser.new_context(viewport={"width": 1680, "height": 760}, device_scale_factor=1)
    page = ctx.new_page()
    page.set_content(html, wait_until="load")
    out_path = out_dir / "contact-sheet.png"
    page.screenshot(path=str(out_path), full_page=True)
    ctx.close()
    return str(out_path)

def _capture_desktop(
    browser: Any,
    url: str,
    out_dir: Path | None,
    wait_ms: int,
    console_errors: list[str],
    page_errors: list[str],
    screenshots: dict[str, str],
) -> tuple[dict[str, Any], int, dict[str, Any]]:
    d_ctx = browser.new_context(viewport={"width": 1440, "height": 900}, device_scale_factor=1)
    d_ctx.add_init_script(RUNTIME_INIT_SCRIPT)
    d_page = d_ctx.new_page()
    d_page.on("console", lambda msg: console_errors.append(msg.text) if msg.type == "error" else None)
    d_page.on("pageerror", lambda err: page_errors.append(str(err)))
    d_page.goto(url, wait_until="networkidle", timeout=25000)
    d_page.wait_for_timeout(wait_ms)
    if out_dir is not None:
        sp = out_dir / "desktop-top.png"
        d_page.screenshot(path=str(sp))
        screenshots["desktop_top"] = str(sp)

    invisible_focus = 0
    for _ in range(6):
        d_page.keyboard.press("Tab")
        ok_vis = d_page.evaluate("""() => {
          const a = document.activeElement;
          if (!a || a === document.body || a === document.documentElement) return true;
          const cs = getComputedStyle(a);
          const r = a.getBoundingClientRect();
          return cs.visibility !== "hidden" && parseFloat(cs.opacity) > 0.05 && r.width > 0 && r.height > 0;
        }""")
        if not ok_vis:
            invisible_focus += 1
    hover_probe = _probe_hover_interactivity(d_page)

    d_page.mouse.wheel(0, 900)
    d_page.wait_for_timeout(500)
    if out_dir is not None:
        sp_mid = out_dir / "desktop-mid.png"
        d_page.screenshot(path=str(sp_mid))
        screenshots["desktop_mid"] = str(sp_mid)

    desktop = d_page.evaluate(DOM_AUDIT_SCRIPT)
    d_ctx.close()
    return desktop, invisible_focus, hover_probe

def _capture_mobile_and_reduced(
    browser: Any,
    url: str,
    out_dir: Path | None,
    wait_ms: int,
    console_errors: list[str],
    page_errors: list[str],
    screenshots: dict[str, str],
) -> tuple[dict[str, Any], dict[str, Any]]:
    m_ctx = browser.new_context(
        viewport={"width": 390, "height": 844},
        device_scale_factor=2,
        has_touch=True,
        is_mobile=True,
    )
    m_ctx.add_init_script(RUNTIME_INIT_SCRIPT)
    m_page = m_ctx.new_page()
    m_page.on("console", lambda msg: console_errors.append(msg.text) if msg.type == "error" else None)
    m_page.on("pageerror", lambda err: page_errors.append(str(err)))
    m_page.goto(url, wait_until="networkidle", timeout=25000)
    m_page.wait_for_timeout(wait_ms)
    if out_dir is not None:
        sp_mob = out_dir / "mobile-top.png"
        m_page.screenshot(path=str(sp_mob))
        screenshots["mobile_top"] = str(sp_mob)
    mobile = m_page.evaluate(DOM_AUDIT_SCRIPT)
    m_ctx.close()

    r_ctx = browser.new_context(viewport={"width": 1440, "height": 900}, reduced_motion="reduce")
    r_page = r_ctx.new_page()
    r_page.goto(url, wait_until="networkidle", timeout=25000)
    r_page.wait_for_timeout(600)
    reduced = r_page.evaluate(REDUCED_MOTION_SCRIPT)
    r_ctx.close()
    return mobile, reduced


def run_visual_gate(target: str, *, mode: str = "persuade", out_dir: Path | None = None, wait_ms: int = 1200) -> dict[str, Any]:
    try:
        from playwright.sync_api import sync_playwright
    except ImportError as exc:
        raise RuntimeError("Playwright Python package is required for visual_gate.py (pip install playwright).") from exc

    httpd = None
    url = target
    file_hashes: dict[str, str] = {}
    source_sha256 = ""
    if not target.startswith(("http://", "https://")):
        p_target = Path(target).resolve()
        if not p_target.exists():
            raise FileNotFoundError(f"Target does not exist: {p_target}")
        file_hashes, source_sha256 = _compute_local_file_hashes(p_target)
        httpd, url = _start_local_server(p_target)

    if out_dir is not None:
        out_dir.mkdir(parents=True, exist_ok=True)

    console_errors: list[str] = []
    page_errors: list[str] = []
    screenshots: dict[str, str] = {}

    try:
        with sync_playwright() as p:
            browser = _launch_browser(p)
            try:
                desktop, invisible_focus, hover_probe = _capture_desktop(
                    browser, url, out_dir, wait_ms, console_errors, page_errors, screenshots
                )
                mobile, reduced = _capture_mobile_and_reduced(
                    browser, url, out_dir, wait_ms, console_errors, page_errors, screenshots
                )
                sheet = _build_contact_sheet(browser, screenshots, out_dir)
                if sheet:
                    screenshots["contact_sheet"] = sheet
            finally:
                browser.close()
    finally:
        if httpd is not None:
            httpd.shutdown()
            httpd.server_close()

    verdict = evaluate_metrics(
        desktop,
        mobile,
        reduced,
        mode=mode,
        console_errors=console_errors,
        page_errors=page_errors,
        invisible_focus_stops=invisible_focus,
        hover_probe=hover_probe,
    )
    receipt = {
        "schema": "deepmodebot.ui-gate-receipt.v1",
        "timestamp_utc": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()),
        "target": target,
        "mode": mode,
        "ok": verdict["ok"],
        "counts": verdict["counts"],
        "findings": verdict["findings"],
        "source_sha256": source_sha256,
        "file_hashes": file_hashes,
        "hover_probe": hover_probe,
        "desktop": desktop,
        "mobile": mobile,
        "reduced_motion": reduced,
        "console_errors": console_errors[:10],
        "page_errors": page_errors[:10],
        "invisible_focus_stops": invisible_focus,
        "screenshots": screenshots,
    }
    if out_dir is not None:
        receipt_path = out_dir / "ui-gate-receipt.json"
        receipt_path.write_text(json.dumps(receipt, indent=2), encoding="utf-8")
        receipt["receipt_path"] = str(receipt_path)
    return receipt


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Fail-closed Playwright visual, a11y, and runtime perf gate.")
    parser.add_argument("target", help="URL (http/https) or local HTML file/directory.")
    parser.add_argument("--mode", choices=("operate", "persuade"), default="persuade",
                        help="Evaluation bar: operate (apps/dashboards) or persuade (Awwwards landings/portfolios).")
    parser.add_argument("--out-dir", default=".scratch/ui-gate",
                        help="Directory for screenshots and ui-gate-receipt.json.")
    parser.add_argument("--wait-ms", type=int, default=1200, help="Settle wait after load in milliseconds.")
    parser.add_argument("--json", action="store_true", help="Print full JSON receipt.")
    args = parser.parse_args(argv)

    out_dir = Path(args.out_dir) if args.out_dir else None
    try:
        receipt = run_visual_gate(args.target, mode=args.mode, out_dir=out_dir, wait_ms=args.wait_ms)
    except Exception as exc:
        print(f"visual_gate error: {exc}", file=sys.stderr)
        return 2

    if args.json:
        print(json.dumps(receipt, indent=2))
    else:
        c = receipt["counts"]
        status = "PASS" if receipt["ok"] else "FAIL"
        print(f"visual_gate [{status}] ({args.mode}): P0:{c['P0']} P1:{c['P1']} P2:{c['P2']} | h1/body={receipt['desktop'].get('h1ToBodyRatio')}x | fonts={receipt['desktop'].get('loadedWebfonts')}")
        for f in receipt["findings"]:
            print(f"  [{f['severity']}] {f['rule']}: {f['message']}")
        if receipt.get("receipt_path"):
            print(f"  receipt: {receipt['receipt_path']}")
    return 0 if receipt["ok"] else 1


if __name__ == "__main__":
    raise SystemExit(main())
