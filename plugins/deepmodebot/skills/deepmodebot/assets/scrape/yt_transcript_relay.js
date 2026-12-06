// YouTube Multimodal Scraper v5 (Transcript + Storyboard Full-Timeline Diagram Discovery + 1080p HD Keyframes + Contact Sheet)
// Marker: yt_transcript_relay_v5_storyboard_hd_diagrams
//
// How it works (zero video downloading, zero audio/autoplay, signed-in Chrome relay):
//   1. Navigates to watch?v=<id>, immediately mutes/pauses <video> and blocks play/autoplay.
//   2. Reads ytInitialPlayerResponse (metadata, primary paper/repo links, storyboard spec) & requests hd1080 quality.
//   3. Extracts complete timestamped transcript + chapters from YouTube's populated expanded transcript panel.
//   4. Fetches Level-2 (160x90) storyboard sprite sheets covering 100% of the video timeline in ~1-2s (CORS-clean canvas).
//   5. Runs deterministic CV scoring on every tile across the entire video:
//        - flat background dominance (slides, charts, terminals, paper figures)
//        - axis-aligned Sobel edge density (diagrams, boxes, arrows, bar charts, tables, code)
//        - high-contrast stroke density & skin-tone talking-head penalty
//        - temporal clustering keeping the LAST frame of each slide (captures completed incremental builds!)
//        - 16x9 perceptual hash deduplication across the whole talk + visual-cue transcript boosting
//   6. Seeks muted/paused 1080p <video> ONLY to the top unique diagram/slide timestamps -> saves full-HD (up to 1920x1080)
//      JPEGs + builds a single labeled contact_sheet.jpg + manifest.json + chapter-aligned digest.md!
//
// Status per id: ok:<segments>:last=<ts>:frames=<n>:sb=<scanned> | no_transcript_button | no_segments | cached | error:...

globalThis.ytFetchTranscript = async (id, dir, tabName = "ytr", framesRoot = null, maxFrames = 12) => {
  const fsp = require("fs/promises");
  await fsp.mkdir(dir, { recursive: true });
  const out = `${dir}/${id}.json`;
  const frameDir = framesRoot ? `${framesRoot}/${id}` : null;
  const manifestPath = frameDir ? `${frameDir}/manifest.json` : null;
  const contactPath = frameDir ? `${frameDir}/contact_sheet.jpg` : null;
  const digestPath = frameDir ? `${frameDir}/digest.md` : null;

  const hasTranscript = await fsp.access(out).then(() => true, () => false);
  const hasManifest = !manifestPath || (await fsp.access(manifestPath).then(() => true, () => false));
  const hasContact = !contactPath || (await fsp.access(contactPath).then(() => true, () => false));
  if (hasTranscript && hasManifest && hasContact) return "cached";

  const r = await browser.tab(tabName).run(async ({ page }, id, wantFrames, maxFrames) => {
    const muteAndPause = () => {
      const silence = () => {
        for (const v of document.querySelectorAll("video, audio")) {
          try {
            v.muted = true;
            v.volume = 0;
            if (!v.paused) v.pause();
          } catch {}
        }
      };
      silence();
      if (!window.__dmbNoAutoplayInstalled) {
        window.__dmbNoAutoplayInstalled = true;
        document.addEventListener("play", silence, true);
        document.addEventListener("playing", silence, true);
        document.addEventListener("loadeddata", silence, true);
      }
      const ap = document.querySelector(".ytp-autonav-toggle-button[aria-checked='true']");
      if (ap) {
        try { ap.click(); } catch {}
      }
    };

    await page.goto(`https://www.youtube.com/watch?v=${id}`, { waitUntil: "domcontentloaded", timeout: 45000 });
    await page.waitForSelector("video", { timeout: 15000 }).catch(() => null);
    await page.evaluate(muteAndPause);

    // Request highest HD quality (1080p/720p) before any seeking so diagrams & chart text are razor sharp.
    await page.evaluate(() => {
      const mp = document.getElementById("movie_player");
      if (mp && typeof mp.setPlaybackQualityRange === "function") {
        try {
          const avail = mp.getAvailableQualityLevels?.() || [];
          const best = avail.find((q) => q === "hd1080") || avail.find((q) => q === "hd720") || avail[0];
          if (best) mp.setPlaybackQualityRange(best, best);
        } catch {}
      }
    });

    // Extract structured metadata, primary research/repo links, and storyboard spec from ytInitialPlayerResponse.
    const meta = await page.evaluate(() => {
      const pr = window.ytInitialPlayerResponse || {};
      const vd = pr.videoDetails || {};
      const mf = pr.microformat?.playerMicroformatRenderer || {};
      const desc = String(vd.shortDescription || "");
      const urlRe = /https?:\/\/[^\s<>"')\]]+/g;
      const rawUrls = [...new Set(desc.match(urlRe) || [])];
      const IGNORE_HOST_RE = /(youtube\.com|youtu\.be|twitter\.com|x\.com|linkedin\.com|instagram\.com|tiktok\.com|discord\.gg|ko-fi\.com|patreon\.com|amzn\.to|amazon\.com|bit\.ly|tinyurl\.com|higgsfield\.ai|lumalabs\.ai)/i;
      const primary_links = rawUrls
        .map((u) => u.replace(/[.,;:!?]+$/, ""))
        .filter((u) => !IGNORE_HOST_RE.test(u))
        .slice(0, 20);
      return {
        title: String(vd.title || document.title || "").replace(/\s*-\s*YouTube$/, ""),
        author: String(vd.author || ""),
        channel_id: String(vd.channelId || ""),
        length_seconds: Number.parseInt(vd.lengthSeconds || "0", 10) || 0,
        publish_date: String(mf.publishDate || mf.uploadDate || ""),
        primary_links,
        storyboard_spec: pr?.storyboards?.playerStoryboardSpecRenderer?.spec || null,
      };
    });

    const btn = await page
      .waitForSelector(
        "ytd-video-description-transcript-section-renderer button, button[aria-label*='transcript' i]",
        { timeout: 20000 },
      )
      .catch(() => null);
    await page.evaluate(muteAndPause);
    if (!btn) return { id, status: "no_transcript_button", meta };

    await btn.evaluate((b) => b.click());
    const ok = await page
      .waitForSelector("ytd-transcript-segment-renderer, transcript-segment-view-model", { timeout: 25000 })
      .catch(() => null);
    if (!ok) return { id, status: "no_segments", meta };
    await new Promise((r) => setTimeout(r, 1500));
    await page.evaluate(muteAndPause);

    const extracted = await page.evaluate((id) => {
      const items = [];
      const panels = [...document.querySelectorAll("ytd-engagement-panel-section-list-renderer")].filter((p) =>
        p.querySelector("transcript-segment-view-model"),
      );
      const modern =
        panels.find((p) => p.getAttribute("visibility") === "ENGAGEMENT_PANEL_VISIBILITY_EXPANDED") || panels[0];
      if (modern) {
        for (const el of modern.querySelectorAll("timeline-chapter-view-model, transcript-segment-view-model")) {
          if (el.tagName.toLowerCase() === "timeline-chapter-view-model") {
            const chapter = el.innerText.trim().split("\n")[0];
            if (chapter) items.push({ chapter });
          } else {
            const t = el.querySelector(".ytwTranscriptSegmentViewModelTimestamp")?.textContent?.trim() || "";
            const x = el.querySelector(".ytAttributedStringHost")?.textContent?.trim() || "";
            if (t || x) items.push({ t, x });
          }
        }
        if (items.some((i) => i.t)) return { id, status: "ok", ui: "modern", items };
      }

      for (const el of document.querySelectorAll(
        "ytd-transcript-section-header-renderer, ytd-transcript-segment-renderer",
      )) {
        if (el.tagName.toLowerCase() === "ytd-transcript-section-header-renderer") {
          const chapter = el.innerText.trim();
          if (chapter) items.push({ chapter });
        } else {
          const t = el.querySelector(".segment-timestamp")?.textContent?.trim() || "";
          const x = el.querySelector(".segment-text")?.textContent?.trim() || "";
          if (t || x) items.push({ t, x });
        }
      }
      if (!items.some((i) => i.t)) return { id, status: "no_segments", ui: "empty", items: [] };
      return { id, status: "ok", ui: "classic", items };
    }, id);

    if (extracted.status !== "ok" || !wantFrames) return { ...extracted, meta };

    await page
      .waitForFunction(() => {
        const v = document.querySelector("video");
        return v && v.readyState >= 1 && v.videoWidth > 0 && Number.isFinite(v.duration) && v.duration > 0;
      }, { timeout: 12000 })
      .catch(() => null);

    // ---- Storyboard Full-Timeline Vision Scanner + 1080p HD Diagram Capture + Contact Sheet ----
    const visual = await page.evaluate(async (items, sbSpec, maxFrames) => {
      const v = document.querySelector("video");
      if (!v || !Number.isFinite(v.duration) || v.duration < 60 || v.duration > 7200 || !v.videoWidth) {
        return { duration_s: v && Number.isFinite(v.duration) ? Math.round(v.duration) : 0, scanned_tiles: 0, frames: [], contact_b64: null };
      }
      v.muted = true;
      v.volume = 0;
      v.pause();
      const duration = v.duration;

      const parseTs = (ts) => {
        if (!ts) return null;
        const parts = ts.split(":").map((n) => Number.parseInt(n, 10));
        if (parts.some((n) => !Number.isFinite(n))) return null;
        if (parts.length === 2) return parts[0] * 60 + parts[1];
        if (parts.length === 3) return parts[0] * 3600 + parts[1] * 60 + parts[2];
        return null;
      };
      const fmtTs = (sec) => {
        const s = Math.max(0, Math.round(sec));
        const h = Math.floor(s / 3600);
        const m = Math.floor((s % 3600) / 60);
        const r = s % 60;
        const pad = (n) => String(n).padStart(2, "0");
        return h > 0 ? `${h}:${pad(m)}:${pad(r)}` : `${m}:${pad(r)}`;
      };

      // Build transcript lookup by timestamp + visual cue windows + sponsor chapter exclusions
      const VISUAL_CUE_RE =
        /\b(diagram|architecture|chart|graph|table|figure|plot|ablation|benchmark|pipeline|workflow|flowchart|topology|matrix|slide|screen|visual|compare|versus|vs\.?|latency|throughput|accuracy|score|harness|memory|evals|evaluation|router|orchestrat|sandbox|state machine|loop|here(?:'s| is) how|as you can see|on the (?:left|right|screen))\b/i;
      const SKIP_CHAPTER_RE = /\b(sponsor|subscribe|equipment|higgsfield|luma|ad read|merch|outro)\b/i;
      const QA_CHAPTER_RE = /\b(q\s*&\s*a|questions?\s*(?:&|and)?\s*answers?|audience\s+questions?)\b/i;

      const timedSegs = [];
      let curChapter = "";
      const sponsorRanges = [];
      let curSponsorStart = null;

      for (const it of items) {
        if (it.chapter) {
          curChapter = it.chapter;
          continue;
        }
        const sec = parseTs(it.t);
        if (sec === null) continue;
        const isSponsor = SKIP_CHAPTER_RE.test(curChapter);
        if (isSponsor && curSponsorStart === null) curSponsorStart = sec;
        if (!isSponsor && curSponsorStart !== null) {
          sponsorRanges.push([curSponsorStart, sec]);
          curSponsorStart = null;
        }
        timedSegs.push({ sec, chapter: curChapter, text: String(it.x || "") });
      }
      if (curSponsorStart !== null) sponsorRanges.push([curSponsorStart, duration]);

      const inSponsor = (sec) => sponsorRanges.some(([a, b]) => sec >= a && sec <= b);
      const contextAt = (sec) => {
        let bestIdx = 0;
        let bestDist = Infinity;
        for (let i = 0; i < timedSegs.length; i++) {
          const d = Math.abs(timedSegs[i].sec - sec);
          if (d < bestDist) {
            bestDist = d;
            bestIdx = i;
          }
        }
        const slice = timedSegs.slice(Math.max(0, bestIdx - 1), Math.min(timedSegs.length, bestIdx + 3));
        const nearby = slice.map((s) => s.text).join(" ").replace(/\s+/g, " ").trim().slice(0, 340);
        const cueMatch = nearby.match(VISUAL_CUE_RE);
        return {
          chapter: timedSegs[bestIdx]?.chapter || "",
          nearby,
          cue: cueMatch ? cueMatch[0].toLowerCase() : null,
        };
      };

      // Deterministic CV analyzer on a small RGB canvas tile (works identically on storyboard tiles and 1080p frames)
      const analyzeTile = (rgba, w, h) => {
        const n = w * h;
        const lum = new Float32Array(n);
        const isSkin = new Uint8Array(n);
        const colorBuckets = new Uint32Array(4096); // 4-bit quantized RGB (16x16x16)
        let skinPx = 0;
        let lumaSum = 0;
        let darkPx = 0;
        let lightPx = 0;

        for (let i = 0; i < n; i++) {
          const r = rgba[i * 4];
          const g = rgba[i * 4 + 1];
          const b = rgba[i * 4 + 2];
          const y = 0.299 * r + 0.587 * g + 0.114 * b;
          lum[i] = y;
          lumaSum += y;
          if (y < 45) darkPx++;
          else if (y > 210) lightPx++;
          const q = ((r >> 4) << 8) | ((g >> 4) << 4) | (b >> 4);
          colorBuckets[q]++;

          // YCbCr skin-tone detector
          const cb = 128 - 0.168736 * r - 0.331264 * g + 0.5 * b;
          const cr = 128 + 0.5 * r - 0.418688 * g - 0.081312 * b;
          if (y > 55 && cb >= 77 && cb <= 127 && cr >= 133 && cr <= 173) {
            isSkin[i] = 1;
            skinPx++;
          }
        }

        const mean = lumaSum / n;
        let madSum = 0;
        for (let i = 0; i < n; i++) madSum += Math.abs(lum[i] - mean);
        const mad = madSum / n;

        let top1 = 0, top2 = 0, top3 = 0, top4 = 0;
        for (let k = 0; k < 4096; k++) {
          const c = colorBuckets[k];
          if (c > top1) { top4 = top3; top3 = top2; top2 = top1; top1 = c; }
          else if (c > top2) { top4 = top3; top3 = top2; top2 = c; }
          else if (c > top3) { top4 = top3; top3 = c; }
          else if (c > top4) { top4 = c; }
        }
        const bgDominance = (top1 + top2 + top3 + top4) / n;

        // Separate crisp non-skin digital slide/diagram strokes, chromatic diagram boxes/charts,
        // and slide-body content fill from sparse title slides and camera talking heads.
        let strongEdges = 0;
        let nonSkinCrispEdges = 0;
        let skinAdjEdges = 0;
        let axisAlignedNonSkin = 0;
        let digitalFlatPx = 0;
        let interiorCount = 0;
        let slideZoneCrisp = 0;
        let slideZonePx = 0;
        let bodyNonBgPx = 0;
        let bodyChromaticPx = 0;
        let bodyPx = 0;
        const bodyHueBuckets = new Uint8Array(24);

        const rightZoneX = Math.floor(w * 0.25);
        const bodyTopY = Math.floor(h * 0.08);
        const bodyBotY = Math.floor(h * 0.78);
        const bgIsDark = darkPx >= lightPx;

        for (let y = 1; y < h - 1; y++) {
          const row = y * w;
          for (let x = 1; x < w - 1; x++) {
            const idx = row + x;
            if (Math.abs(lum[idx] - lum[idx + 1]) <= 1.5 && Math.abs(lum[idx] - lum[idx + w]) <= 1.5) {
              digitalFlatPx++;
            }
            const gx =
              -lum[idx - w - 1] + lum[idx - w + 1]
              - 2 * lum[idx - 1] + 2 * lum[idx + 1]
              - lum[idx + w - 1] + lum[idx + w + 1];
            const gy =
              -lum[idx - w - 1] - 2 * lum[idx - w] - lum[idx - w + 1]
              + lum[idx + w - 1] + 2 * lum[idx + w] + lum[idx + w + 1];
            const ax = Math.abs(gx);
            const ay = Math.abs(gy);
            const mag = ax + ay;
            interiorCount++;
            if (x >= rightZoneX) slideZonePx++;

            if (x >= rightZoneX && y >= bodyTopY && y <= bodyBotY) {
              bodyPx++;
              const yy = lum[idx];
              const isFg = bgIsDark ? yy > 36 : yy < 215;
              if (isFg && !isSkin[idx]) {
                bodyNonBgPx++;
                const r = rgba[idx * 4], g = rgba[idx * 4 + 1], b = rgba[idx * 4 + 2];
                const mx = Math.max(r, g, b), mn = Math.min(r, g, b);
                const sat = mx > 25 ? (mx - mn) / mx : 0;
                if (sat > 0.10 && mx > 45) {
                  bodyChromaticPx++;
                  let hue = 0;
                  const d = mx - mn;
                  if (d > 0) {
                    if (mx === r) hue = ((g - b) / d) % 6;
                    else if (mx === g) hue = (b - r) / d + 2;
                    else hue = (r - g) / d + 4;
                    if (hue < 0) hue += 6;
                  }
                  bodyHueBuckets[Math.min(23, Math.floor(hue * 4))] = 1;
                }
              }
            }

            if (mag > 140) {
              strongEdges++;
              const nearSkin =
                isSkin[idx] || isSkin[idx - 1] || isSkin[idx + 1] || isSkin[idx - w] || isSkin[idx + w];
              if (nearSkin) {
                skinAdjEdges++;
              } else {
                nonSkinCrispEdges++;
                if (ax > ay * 2.2 || ay > ax * 2.2) axisAlignedNonSkin++;
                if (x >= rightZoneX && y <= bodyBotY) slideZoneCrisp++;
              }
            }
          }
        }
        let distinctHues = 0;
        for (let hIdx = 0; hIdx < 24; hIdx++) distinctHues += bodyHueBuckets[hIdx];

        const edgeDensity = strongEdges / Math.max(1, interiorCount);
        const nonSkinEdgeDensity = nonSkinCrispEdges / Math.max(1, interiorCount);
        const slideZoneEdgeDensity = slideZoneCrisp / Math.max(1, slideZonePx);
        const bodyFillRatio = bodyNonBgPx / Math.max(1, bodyPx);
        const bodyChromaRatio = bodyChromaticPx / Math.max(1, bodyPx);
        const skinEdgeFrac = strongEdges > 10 ? skinAdjEdges / strongEdges : 0;
        const axisRatio = nonSkinCrispEdges > 10 ? axisAlignedNonSkin / nonSkinCrispEdges : 0;
        const digitalFlatRatio = digitalFlatPx / Math.max(1, interiorCount);
        const skinRatio = skinPx / n;
        const extremeBg = Math.max(darkPx, lightPx) / n;

        // 16x9 block-averaged luminance signature (resistant to single-pixel noise & crisp on dark slides)
        const sig = new Float32Array(144);
        const bw = w / 16;
        const bh = h / 9;
        for (let sy = 0; sy < 9; sy++) {
          const y0 = Math.floor(sy * bh);
          const y1 = Math.max(y0 + 1, Math.floor((sy + 1) * bh));
          for (let sx = 0; sx < 16; sx++) {
            const x0 = Math.floor(sx * bw);
            const x1 = Math.max(x0 + 1, Math.floor((sx + 1) * bw));
            let sum = 0, cnt = 0;
            for (let py = y0; py < y1; py++) {
              const rOff = py * w;
              for (let px = x0; px < x1; px++) { sum += lum[rOff + px]; cnt++; }
            }
            sig[sy * 16 + sx] = sum / Math.max(1, cnt);
          }
        }

        const isBlank = mad < 7 || edgeDensity < 0.008;
        const isCameraTalkingHead =
          !isBlank && (
            skinEdgeFrac > 0.34 ||
            (nonSkinEdgeDensity < 0.016 && slideZoneEdgeDensity < 0.014) ||
            (skinRatio > 0.13 && digitalFlatRatio < 0.45) ||
            (digitalFlatRatio < 0.28 && nonSkinEdgeDensity < 0.035)
          );

        // Smooth complexity score (0..0.99) that ranks multi-box diagrams, charts, and dense tables
        // (0.78..0.97) ABOVE sparse 1-line title/hiring slides (0.42..0.64) — never tie-clamping at 1.00!
        const densityRichness = Math.min(1, slideZoneEdgeDensity / 0.11);
        const fillSweetSpot = bodyFillRatio < 0.03
          ? (bodyFillRatio / 0.03) * 0.35
          : bodyFillRatio <= 0.55
            ? 0.35 + 0.65 * Math.min(1, (bodyFillRatio - 0.03) / 0.28)
            : Math.max(0.4, 1.0 - (bodyFillRatio - 0.55) * 1.1);
        const colorDiagramBonus = Math.min(1, (bodyChromaRatio / 0.14) * 0.65 + (Math.min(distinctHues, 6) / 6) * 0.35);

        let score = 0;
        if (!isBlank && !isCameraTalkingHead) {
          score =
            0.26 * fillSweetSpot +
            0.22 * densityRichness +
            0.18 * colorDiagramBonus +
            0.16 * Math.min(1, digitalFlatRatio / 0.68) +
            0.10 * Math.min(1, axisRatio / 0.68) +
            0.08 * Math.min(1, bgDominance / 0.72) -
            0.35 * Math.min(1, Math.max(0, (skinEdgeFrac - 0.12) / 0.25));
          score = Math.max(0, Math.min(0.99, score));
        }

        let kind = "scene";
        if (isBlank) kind = "blank";
        else if (isCameraTalkingHead) kind = "talking_head";
        else if (bodyChromaRatio >= 0.025 && bodyFillRatio >= 0.06 && axisRatio >= 0.36) kind = "diagram_or_chart";
        else if (digitalFlatRatio >= 0.42 && slideZoneEdgeDensity >= 0.035 && bodyFillRatio >= 0.06) kind = "dense_slide";
        else if (bgDominance >= 0.38 && nonSkinEdgeDensity >= 0.018) kind = "slide_or_ui";

        return {
          score: Number(score.toFixed(3)),
          kind,
          isBlank,
          mad: Number(mad.toFixed(1)),
          bgDominance: Number(bgDominance.toFixed(3)),
          digitalFlatRatio: Number(digitalFlatRatio.toFixed(3)),
          edgeDensity: Number(nonSkinEdgeDensity.toFixed(3)),
          bodyFillRatio: Number(bodyFillRatio.toFixed(3)),
          bodyChromaRatio: Number(bodyChromaRatio.toFixed(3)),
          distinctHues,
          skinEdgeFrac: Number(skinEdgeFrac.toFixed(3)),
          axisRatio: Number(axisRatio.toFixed(3)),
          skinRatio: Number(skinRatio.toFixed(3)),
          sig,
        };
      };

      // Dark-mode-aware & conference-chrome-agnostic slide difference:
      // Ignores bottom conference footer (row >= 7) and left PiP/branding column (col <= 3) so rotating footers
      // ("Fighting Slop" <-> "AI Engineer") or speaker gestures never create duplicate slides!
      const slideDiff = (a, b) => {
        let allSum = 0;
        let activeSum = 0;
        let activeCount = 0;
        let changedCells = 0;
        let totalBodyCells = 0;
        for (let row = 0; row <= 6; row++) {
          for (let col = 4; col < 16; col++) {
            const i = row * 16 + col;
            totalBodyCells++;
            const diff = Math.abs(a[i] - b[i]);
            allSum += diff;
            if (a[i] > 16 || b[i] > 16) {
              activeSum += diff;
              activeCount++;
            }
            if (diff > 9) changedCells++;
          }
        }
        const meanAll = allSum / Math.max(1, totalBodyCells);
        const meanActive = activeCount > 3 ? activeSum / activeCount : meanAll;
        return { meanAll, meanActive, changedCells };
      };
      const isSameSlide = (a, b, strict = false) => {
        const d = slideDiff(a, b);
        if (strict) return d.changedCells <= 2 && d.meanActive < 9;
        return d.changedCells <= 4 && d.meanActive < 13 && d.meanAll < 5.5;
      };
      const candidates = [];
      let scannedTiles = 0;

      if (sbSpec) {
        try {
          const parts = sbSpec.split("|");
          const base = parts[0];
          const levels = parts.slice(1).map((p, idx) => {
            const [w, h, count, cols, rows, interval, namePattern, sigh] = p.split("#");
            return {
              idx,
              w: Number(w),
              h: Number(h),
              count: Number(count),
              cols: Number(cols),
              rows: Number(rows),
              interval: Number(interval),
              namePattern,
              sigh,
            };
          });
          // Prefer Level 2 (~160x90, 25 tiles/sheet: fast & sharp enough for Sobel edges), else highest <= 240px wide
          const chosen =
            levels.find((l) => l.w >= 140 && l.w <= 220 && l.count > 0) ||
            levels.filter((l) => l.w >= 80 && l.count > 0).at(-1) ||
            levels.at(-1);

          if (chosen && chosen.count > 0 && chosen.cols > 0 && chosen.rows > 0) {
            const perSheet = chosen.cols * chosen.rows;
            const numSheets = Math.min(24, Math.ceil(chosen.count / perSheet));
            const stepSec = chosen.interval > 0 ? chosen.interval / 1000 : duration / Math.max(1, chosen.count);

            const tileCanvas = document.createElement("canvas");
            tileCanvas.width = chosen.w;
            tileCanvas.height = chosen.h;
            const tileCtx = tileCanvas.getContext("2d", { willReadFrequently: true });

            const sheetUrls = Array.from({ length: numSheets }, (_, m) =>
              base.replace("$L", String(chosen.idx)).replace("$N", chosen.namePattern.replace("$M", String(m))) +
              `&sigh=${chosen.sigh}`,
            );
            const loadImg = (url) =>
              new Promise((resolve) => {
                const im = new Image();
                im.crossOrigin = "anonymous";
                im.onload = () => resolve(im);
                im.onerror = () => resolve(null);
                im.src = url;
              });
            const sheetImgs = await Promise.all(sheetUrls.map(loadImg));

            const rawTiles = [];
            for (let m = 0; m < sheetImgs.length; m++) {
              const img = sheetImgs[m];
              if (!img) continue;

              const actualCols = Math.min(chosen.cols, Math.floor(img.naturalWidth / chosen.w));
              const actualRows = Math.min(chosen.rows, Math.floor(img.naturalHeight / chosen.h));
              for (let ry = 0; ry < actualRows; ry++) {
                for (let rx = 0; rx < actualCols; rx++) {
                  const tileIdx = m * perSheet + ry * chosen.cols + rx;
                  if (tileIdx >= chosen.count) break;
                  const sec = Math.min(duration - 5, Math.round(tileIdx * stepSec + stepSec * 0.5));
                  if (sec < 12 || sec > duration - 12 || inSponsor(sec)) continue;
                  tileCtx.drawImage(img, rx * chosen.w, ry * chosen.h, chosen.w, chosen.h, 0, 0, chosen.w, chosen.h);
                  const rgba = tileCtx.getImageData(0, 0, chosen.w, chosen.h).data;
                  const stats = analyzeTile(rgba, chosen.w, chosen.h);
                  scannedTiles++;
                  if (stats.isBlank) continue;
                  rawTiles.push({ tileIdx, sec, ...stats });
                }
              }
            }

            // Group consecutive visually similar tiles into slide clusters and pick the LAST (most complete) frame of each build!
            const clusters = [];
            for (const t of rawTiles) {
              const prevCluster = clusters[clusters.length - 1];
              if (
                prevCluster &&
                t.sec - prevCluster.endSec <= Math.max(15, stepSec * 1.8) &&
                isSameSlide(t.sig, prevCluster.last.sig, true)
              ) {
                prevCluster.tiles.push(t);
                prevCluster.endSec = t.sec;
                prevCluster.last = t;
                if (t.score >= prevCluster.best.score - 0.04) prevCluster.best = t; // prefer later frame (completed build)
              } else {
                clusters.push({ startSec: t.sec, endSec: t.sec, tiles: [t], last: t, best: t });
              }
            }

            // Rank slide clusters: visual diagram/slide score + transcript visual-cue boost + duration-on-screen boost
            for (const cl of clusters) {
              const rep = cl.best;
              if (rep.kind === "talking_head" || rep.score < 0.42) continue;
              const ctx = contextAt(rep.sec);
              if (QA_CHAPTER_RE.test(ctx.chapter)) continue;
              const dwellBoost = Math.min(0.08, (cl.tiles.length - 1) * 0.02);
              const cueBoost = ctx.cue ? 0.10 : 0;
              const finalScore = Number(Math.min(1, rep.score + dwellBoost + cueBoost).toFixed(3));
              candidates.push({
                sec: rep.sec,
                score: finalScore,
                kind: rep.kind,
                reason: ctx.cue ? `sb:${rep.kind}+cue:${ctx.cue}` : `sb:${rep.kind}`,
                signals: {
                  bg_dominance: rep.bgDominance,
                  digital_flat: rep.digitalFlatRatio,
                  non_skin_edges: rep.edgeDensity,
                  skin_edge_frac: rep.skinEdgeFrac,
                  axis_ratio: rep.axisRatio,
                  skin_ratio: rep.skinRatio,
                },
                sig: rep.sig,
                chapter: ctx.chapter,
                nearby: ctx.nearby,
              });
            }
          }
        } catch {
          // Storyboard failed; fallback below handles it cleanly.
        }
      }

      // ---- Diagram-First + Stratified Whole-Talk Selection ----
      // Pass 1: Always capture EVERY unique chromatic diagram / chart / architecture figure across the whole talk first!
      // Pass 2: Partition the talk into temporal buckets and take the richest substantive slide (score >= 0.48) per bucket.
      // Pass 3: Fill any remaining slots with the highest-scoring unique slides anywhere in the talk.
      const selected = [];
      const tryAdd = (c) => {
        if (selected.length >= maxFrames + 3) return false;
        const tooClose = selected.some((s) => Math.abs(s.sec - c.sec) < 12);
        const visualDup = selected.some((s) => isSameSlide(s.sig, c.sig, false));
        if (tooClose || visualDup) return false;
        selected.push(c);
        return true;
      };

      // Pass 1: Diagrams & charts first (never let a sparse 1-line title card displace a real diagram!)
      const diagramsFirst = candidates
        .filter((c) => c.kind === "diagram_or_chart" && c.score >= 0.48)
        .sort((a, b) => b.score - a.score || b.sec - a.sec);
      for (const c of diagramsFirst) tryAdd(c);

      // Pass 2: Whole-talk temporal coverage for substantive slides (score >= 0.48)
      const numBuckets = Math.max(4, Math.min(maxFrames, Math.ceil(duration / 90)));
      const bucketDur = duration / numBuckets;
      for (let b = 0; b < numBuckets; b++) {
        const t0 = b * bucketDur;
        const t1 = (b + 1) * bucketDur;
        const inBucket = candidates
          .filter((c) => c.sec >= t0 && c.sec < t1 && c.score >= 0.48)
          .sort((a, b) => b.score - a.score || b.sec - a.sec);
        for (const c of inBucket) {
          if (tryAdd(c)) break;
        }
      }

      // Pass 3: Fill remaining slots with top substantive slides anywhere
      candidates
        .filter((c) => c.score >= 0.46)
        .sort((a, b) => b.score - a.score || b.sec - a.sec)
        .forEach((c) => tryAdd(c));
      // Fallback to transcript visual cues / evenly spaced samples if storyboard yielded < 4 frames (e.g., brand-new live stream)
      if (selected.length < Math.min(4, maxFrames)) {
        const minGap = Math.max(25, Math.floor(duration / (maxFrames * 1.5)));
        for (const s of timedSegs) {
          if (selected.length >= maxFrames) break;
          if (s.sec < 20 || s.sec > duration - 15 || inSponsor(s.sec)) continue;
          const m = s.text.match(VISUAL_CUE_RE);
          if (m && selected.every((p) => Math.abs(p.sec - s.sec) >= minGap)) {
            const ctx = contextAt(s.sec);
            selected.push({
              sec: Math.min(duration - 10, s.sec + 2),
              score: 0.5,
              kind: "cue_fallback",
              reason: `cue:${m[0].toLowerCase()}`,
              signals: {},
              sig: null,
              chapter: ctx.chapter,
              nearby: ctx.nearby,
            });
          }
        }
        for (const frac of [0.15, 0.32, 0.5, 0.68, 0.84]) {
          if (selected.length >= Math.min(5, maxFrames)) break;
          const sec = Math.round(duration * frac);
          if (!inSponsor(sec) && selected.every((p) => Math.abs(p.sec - sec) >= minGap)) {
            const ctx = contextAt(sec);
            selected.push({ sec, score: 0.35, kind: "sample_fallback", reason: "sample", signals: {}, sig: null, chapter: ctx.chapter, nearby: ctx.nearby });
          }
        }
      }

      // Sort chronologically for smooth sequential seeking and coherent narrative order!
      selected.sort((a, b) => a.sec - b.sec);

      // ---- Phase 2: Full-HD (up to 1920x1080) Capture on Verified Slide Timestamps ----
      const w = Math.min(v.videoWidth || 1920, 1920);
      const h = Math.max(240, Math.round(w * ((v.videoHeight || 1080) / (v.videoWidth || 1920))));
      const hdCanvas = document.createElement("canvas");
      hdCanvas.width = w;
      hdCanvas.height = h;
      const hdCtx = hdCanvas.getContext("2d");

      const probeCanvas = document.createElement("canvas");
      probeCanvas.width = 160;
      probeCanvas.height = 90;
      const probeCtx = probeCanvas.getContext("2d", { willReadFrequently: true });

      const seekTo = async (sec) => {
        v.muted = true;
        v.pause();
        const ok = await new Promise((resolve) => {
          const done = () => {
            v.removeEventListener("seeked", done);
            resolve(true);
          };
          v.addEventListener("seeked", done, { once: true });
          setTimeout(() => {
            v.removeEventListener("seeked", done);
            resolve(false);
          }, 4000);
          v.currentTime = Math.max(0, Math.min(duration - 2, sec));
        });
        if (!ok) return false;
        await new Promise((r) => setTimeout(r, 420));
        v.pause();
        return true;
      };

      const keptSigs = [];
      const captured = [];

      for (const p of selected) {
        if (captured.length >= maxFrames) break;
        let actualSec = p.sec;
        if (!(await seekTo(actualSec))) continue;

        try {
          probeCtx.drawImage(v, 0, 0, 160, 90);
          let hdStats = analyzeTile(probeCtx.getImageData(0, 0, 160, 90).data, 160, 90);

          // If storyboard timestamp landed right on a cut/talking head, nudge +2.5s once to catch the slide cleanly.
          if ((hdStats.isBlank || hdStats.kind === "talking_head") && actualSec + 3 < duration - 5) {
            if (await seekTo(actualSec + 2.5)) {
              probeCtx.drawImage(v, 0, 0, 160, 90);
              const nudged = analyzeTile(probeCtx.getImageData(0, 0, 160, 90).data, 160, 90);
              if (nudged.score > hdStats.score) {
                hdStats = nudged;
                actualSec = Math.round(actualSec + 2.5);
              }
            }
          }

          if (hdStats.isBlank) continue;
          if (scannedTiles > 0 && hdStats.kind === "talking_head") continue;
          if (keptSigs.some((prev) => isSameSlide(hdStats.sig, prev, false))) continue;

          // Recompute final HD dimensions in case quality upgraded to 1080p after seeking
          const cw = Math.min(v.videoWidth || w, 1920);
          const ch = Math.max(240, Math.round(cw * ((v.videoHeight || h) / (v.videoWidth || w))));
          if (hdCanvas.width !== cw || hdCanvas.height !== ch) {
            hdCanvas.width = cw;
            hdCanvas.height = ch;
          }
          hdCtx.drawImage(v, 0, 0, cw, ch);
          const dataUrl = hdCanvas.toDataURL("image/jpeg", 0.88);
          const b64 = dataUrl.split(",")[1];
          if (!b64) continue;

          keptSigs.push(hdStats.sig);
          captured.push({
            index: captured.length + 1,
            timestamp_s: Math.round(actualSec),
            timestamp: fmtTs(actualSec),
            slide_score: hdStats.score,
            kind: hdStats.kind,
            reason: p.reason,
            signals: {
              bg_dominance: hdStats.bgDominance,
              edge_density: hdStats.edgeDensity,
              axis_ratio: hdStats.axisRatio,
              skin_ratio: hdStats.skinRatio,
            },
            chapter: p.chapter,
            nearby_transcript: p.nearby,
            width: cw,
            height: ch,
            b64,
          });
        } catch {
          // Skip safely on frame decode error
        }
      }

      // ---- Phase 3: Render a Single Labeled Contact Sheet (4 columns) for Instant 1-Call Multimodal Triage ----
      let contact_b64 = null;
      if (captured.length > 0) {
        const cols = Math.min(4, captured.length);
        const rows = Math.ceil(captured.length / cols);
        const tw = 480;
        const th = 270;
        const headerH = 26;
        const pad = 8;
        const sheet = document.createElement("canvas");
        sheet.width = cols * (tw + pad) + pad;
        sheet.height = rows * (th + headerH + pad) + pad;
        const sctx = sheet.getContext("2d");
        sctx.fillStyle = "#111318";
        sctx.fillRect(0, 0, sheet.width, sheet.height);

        const tileImgs = await Promise.all(
          captured.map(
            (f) =>
              new Promise((resolve) => {
                const im = new Image();
                im.onload = () => resolve(im);
                im.onerror = () => resolve(null);
                im.src = "data:image/jpeg;base64," + f.b64;
              }),
          ),
        );
        for (let i = 0; i < captured.length; i++) {
          const f = captured[i];
          const col = i % cols;
          const row = Math.floor(i / cols);
          const x = pad + col * (tw + pad);
          const y = pad + row * (th + headerH + pad);

          sctx.fillStyle = "#1d222c";
          sctx.fillRect(x, y, tw, headerH);
          sctx.fillStyle = "#f4f7fb";
          sctx.font = "bold 14px ui-monospace, Consolas, monospace";
          const label = `#${String(f.index).padStart(2, "0")}  ${f.timestamp}  [${f.kind} ${f.slide_score.toFixed(2)}]`;
          sctx.fillText(label.slice(0, 52), x + 8, y + 18);
          if (tileImgs[i]) sctx.drawImage(tileImgs[i], x, y + headerH, tw, th);
        }
        const sheetUrl = sheet.toDataURL("image/jpeg", 0.86);
        contact_b64 = sheetUrl.split(",")[1] || null;
      }

      return {
        duration_s: Math.round(duration),
        scanned_tiles: scannedTiles,
        frames: captured,
        contact_b64,
      };
    }, extracted.items, meta.storyboard_spec, maxFrames);

    return {
      ...extracted,
      meta: {
        title: meta.title,
        author: meta.author,
        channel_id: meta.channel_id,
        length_seconds: meta.length_seconds,
        publish_date: meta.publish_date,
        primary_links: meta.primary_links,
      },
      duration_s: visual.duration_s,
      scanned_tiles: visual.scanned_tiles,
      captured_frames: visual.frames,
      contact_b64: visual.contact_b64,
    };
  }, { args: [id, Boolean(frameDir), maxFrames], timeout: 180 });

  if (r.status === "ok" && Array.isArray(r.items) && r.items.some((i) => i.t)) {
    const { captured_frames, contact_b64, ...transcriptPayload } = r;
    await fsp.writeFile(out, JSON.stringify(transcriptPayload));

    let savedFrames = 0;
    if (frameDir && Array.isArray(captured_frames)) {
      await fsp.mkdir(frameDir, { recursive: true });
      const manifestFrames = captured_frames.map((f) => ({
        index: f.index,
        file: `${String(f.index).padStart(2, "0")}_${String(f.timestamp_s).padStart(5, "0")}s.jpg`,
        timestamp_s: f.timestamp_s,
        timestamp: f.timestamp,
        slide_score: f.slide_score,
        kind: f.kind,
        reason: f.reason,
        signals: f.signals,
        chapter: f.chapter,
        nearby_transcript: f.nearby_transcript,
        width: f.width,
        height: f.height,
      }));
      await Promise.all(
        captured_frames.map((f, idx) =>
          fsp.writeFile(`${frameDir}/${manifestFrames[idx].file}`, Buffer.from(f.b64, "base64")),
        ),
      );
      savedFrames = manifestFrames.length;
      let contactFile = null;
      if (contact_b64 && contactPath) {
        await fsp.writeFile(contactPath, Buffer.from(contact_b64, "base64"));
        contactFile = "contact_sheet.jpg";
      }
      await fsp.writeFile(
        manifestPath,
        JSON.stringify(
          {
            video_id: id,
            title: r.meta?.title || "",
            author: r.meta?.author || "",
            publish_date: r.meta?.publish_date || "",
            duration_s: r.duration_s || 0,
            scanned_storyboard_tiles: r.scanned_tiles || 0,
            primary_links: r.meta?.primary_links || [],
            contact_sheet: contactFile,
            frames: manifestFrames,
          },
          null,
          1,
        ) + "\n",
      );

      // Write chapter-aligned digest.md interleaving transcript paragraphs with captured diagram frames
      if (digestPath) {
        const parseTs = (ts) => {
          if (!ts) return null;
          const p = ts.split(":").map((n) => Number.parseInt(n, 10));
          return p.length === 2 ? p[0] * 60 + p[1] : p.length === 3 ? p[0] * 3600 + p[1] * 60 + p[2] : null;
        };
        const lines = [
          `# ${r.meta?.title || id}`,
          "",
          `- **URL:** https://www.youtube.com/watch?v=${id}`,
          `- **Channel:** ${r.meta?.author || "unknown"} | **Published:** ${r.meta?.publish_date || "unknown"} | **Duration:** ${r.duration_s || 0}s`,
          `- **Storyboard tiles scanned:** ${r.scanned_tiles || 0} | **Unique diagram/slide frames:** ${savedFrames}${contactFile ? ` | **Contact sheet:** \`${contactFile}\`` : ""}`,
        ];
        if (r.meta?.primary_links?.length) {
          lines.push("", "## Primary Links from Description");
          for (const u of r.meta.primary_links) lines.push(`- ${u}`);
        }
        if (manifestFrames.length) {
          lines.push("", "## Captured Visuals Index", "");
          lines.push("| # | Time | Type | Score | File | Chapter |");
          lines.push("|---:|---|---|---:|---|---|");
          for (const mf of manifestFrames) {
            lines.push(`| ${mf.index} | ${mf.timestamp} | ${mf.kind} | ${mf.slide_score} | \`${mf.file}\` | ${mf.chapter || ""} |`);
          }
        }
        lines.push("", "## Chapter-Aligned Transcript & Diagrams", "");
        let nextFrameIdx = 0;
        let para = [];
        let paraStart = "";
        const flushPara = () => {
          if (!para.length) return;
          lines.push(`**[${paraStart}]** ${para.join(" ").replace(/\s+/g, " ").trim()}`, "");
          para = [];
          paraStart = "";
        };
        for (const it of r.items) {
          if (it.chapter) {
            flushPara();
            lines.push(`### ${it.chapter}`, "");
            continue;
          }
          const sec = parseTs(it.t);
          while (nextFrameIdx < manifestFrames.length && sec !== null && manifestFrames[nextFrameIdx].timestamp_s <= sec) {
            flushPara();
            const mf = manifestFrames[nextFrameIdx++];
            lines.push(`> **[DIAGRAM #${mf.index} @ ${mf.timestamp}]** \`${mf.file}\` (${mf.kind}, score=${mf.slide_score})`, "");
          }
          if (!paraStart) paraStart = it.t || "0:00";
          para.push(String(it.x || ""));
          if (para.join(" ").length >= 420) flushPara();
        }
        flushPara();
        while (nextFrameIdx < manifestFrames.length) {
          const mf = manifestFrames[nextFrameIdx++];
          lines.push(`> **[DIAGRAM #${mf.index} @ ${mf.timestamp}]** \`${mf.file}\` (${mf.kind}, score=${mf.slide_score})`, "");
        }
        await fsp.writeFile(digestPath, lines.join("\n") + "\n");
      }
    }

    const lastTs = r.items.filter((i) => i.t).at(-1)?.t;
    return `ok:${r.items.length}:last=${lastTs}:frames=${savedFrames}:sb=${r.scanned_tiles || 0}`;
  }
  return r.status === "ok" ? "no_segments" : r.status;
};

// Sequential on purpose: one page load every 3-5 s keeps a signed-in account below abuse heuristics.
globalThis.ytRunBatch = (ids, dir, tabName = "ytr", framesRoot = null, maxFrames = 12) => {
  const res = {};
  return ids.reduce(
    (chain, id) =>
      chain.then(async () => {
        try {
          res[id] = await ytFetchTranscript(id, dir, tabName, framesRoot, maxFrames);
        } catch (e) {
          res[id] = "error:" + String(e?.message || e).slice(0, 80);
        }
        if (res[id] !== "cached") {
          await new Promise((r) => setTimeout(r, 3000 + Math.random() * 2000));
        }
      }),
    Promise.resolve(),
  ).then(() => res);
};
