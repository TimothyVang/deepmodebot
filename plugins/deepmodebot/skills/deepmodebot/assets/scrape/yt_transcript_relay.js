// YouTube transcripts through a signed-in Chrome tab (omp browser relay), for when the IP is bot-walled.
// Load in an omp JS eval cell:
//   eval(await Bun.file(`${process.env.USERPROFILE ?? process.env.HOME}/.omp/agent/skills/deepmodebot/assets/scrape/yt_transcript_relay.js`).text());
//   await browser.open({ name: "ytr", url: "https://www.youtube.com", app: { relay: true } });
//   const res = await ytRunBatch(["<id>", ...], "out/transcripts");   // writes <dir>/<id>.json
// Status per id: ok:<items>:last=<timestamp> | no_transcript_button (no captions) | no_segments | cached | error:...
// Check "last" against the video duration; it should land within a few seconds of the end.
globalThis.ytFetchTranscript = async (id, dir, tabName = "ytr") => {
  const fsp = require("fs/promises");
  await fsp.mkdir(dir, { recursive: true });
  const out = `${dir}/${id}.json`;
  if (await fsp.access(out).then(() => true, () => false)) return "cached";
  const r = await browser.tab(tabName).run(async ({ page }, id) => {
    await page.goto(`https://www.youtube.com/watch?v=${id}`, { waitUntil: "domcontentloaded", timeout: 45000 });
    await page.waitForSelector("ytd-watch-metadata, #description", { timeout: 20000 }).catch(() => null);
    const expand = await page.$("tp-yt-paper-button#expand").catch(() => null);
    if (expand) await expand.evaluate((b) => b.click()).catch(() => {});
    const btn = await page.waitForSelector("ytd-video-description-transcript-section-renderer button", { timeout: 20000 }).catch(() => null);
    if (!btn) return { id, status: "no_transcript_button" };
    await btn.evaluate((b) => b.click());
    // YouTube renders classic segments or modern transcript-segment-view-model (target-id may be omitted when expanded).
    const ok = await page.waitForSelector(
      "ytd-transcript-segment-renderer, transcript-segment-view-model",
      { timeout: 25000 },
    ).catch(() => null);
    if (!ok) return { id, status: "no_segments" };
    await new Promise((r) => setTimeout(r, 1200));
    return await page.evaluate((id) => {
      const items = [];
      const expandedModern = [...document.querySelectorAll("ytd-engagement-panel-section-list-renderer")]
        .find((p) => p.getAttribute("visibility") === "ENGAGEMENT_PANEL_VISIBILITY_EXPANDED" && p.querySelector("transcript-segment-view-model"));
      const modern = expandedModern || document.querySelector("[target-id=PAmodern_transcript_view]");
      if (modern && modern.querySelector("transcript-segment-view-model")) {
        for (const el of modern.querySelectorAll("timeline-chapter-view-model, transcript-segment-view-model")) {
          if (el.tagName.toLowerCase() === "timeline-chapter-view-model") items.push({ chapter: el.innerText.trim().split("\n")[0] });
          else {
            const t = el.querySelector(".ytwTranscriptSegmentViewModelTimestamp")?.textContent?.trim() || "";
            const x = el.querySelector(".ytAttributedStringHost")?.textContent?.trim() || (el.innerText || "").replace(t, "").trim();
            items.push({ t, x });
          }
        }
        return { id, status: "ok", ui: "modern", items };
      }
      for (const el of document.querySelectorAll("ytd-transcript-section-header-renderer, ytd-transcript-segment-renderer")) {
        if (el.tagName.toLowerCase() === "ytd-transcript-section-header-renderer") items.push({ chapter: el.innerText.trim() });
        else items.push({ t: el.querySelector(".segment-timestamp")?.textContent.trim(), x: el.querySelector(".segment-text")?.textContent.trim() });
      }
      return { id, status: "ok", ui: "classic", items };
    }, id);
  }, { args: [id], timeout: 90 });
  if (r.status === "ok") await fsp.writeFile(out, JSON.stringify(r));
  return r.status + (r.items ? `:${r.items.length}:last=${r.items.filter((i) => i.t).at(-1)?.t}` : "");
};

// Sequential on purpose: one page load every 3-5 s keeps a signed-in account below abuse heuristics.
globalThis.ytRunBatch = (ids, dir, tabName = "ytr") => {
  const res = {};
  return ids.reduce(
    (chain, id) =>
      chain.then(async () => {
        try { res[id] = await ytFetchTranscript(id, dir, tabName); } catch (e) { res[id] = "error:" + e.message.slice(0, 80); }
        if (res[id] !== "cached") await new Promise((r) => setTimeout(r, 3000 + Math.random() * 2000));
      }),
    Promise.resolve(),
  ).then(() => res);
};
