// files: one cycle (about 3.6 s): every tile clears, then a wave runs across the grid: each tile lifts, a
// thin bar fills and a check appears, a few tiles reading at once; it holds on all read. The status line
// only ever shows the page's words: while the wave runs it reads data-reading on the root (or
// opts.reading), with {n} and {total} filled in; with neither, it keeps the words as written and only
// its first number counts up to the number as written (a line with no number is left alone).
import { loop, withLoop } from '../ui.js';

function observeLabelClipping(root) {
  const labels = root.querySelectorAll('.ui-file__name, .ui-file__kind');
  const clipBox = () => {
    for (let el = root.parentElement; el && el !== document.body; el = el.parentElement) {
      const { overflowX, overflowY } = getComputedStyle(el);
      if (overflowX !== 'visible' || overflowY !== 'visible') return el;
    }
    return null;
  };
  function trim() {
    frame = null;
    const box = clipBox();
    if (!box) return;
    const bounds = box.getBoundingClientRect();
    labels.forEach(label => label.classList.remove('is-cut'));
    for (const label of labels) {
      const { width, right, left, bottom } = label.getBoundingClientRect();
      if (width > 0 && (right > bounds.right - 1 || left < bounds.left + 1 || bottom > bounds.bottom - 1)) {
        cut.push(label);
      }
    }
    for (const label of cut) label.classList.add('is-cut');
    cut.length = 0;
  }
  const cut = [];
  let frame = null, stopped = false;
  const schedule = () => {
    if (!stopped) frame ??= requestAnimationFrame(trim);
  };
  const observer = typeof ResizeObserver === 'function' ? new ResizeObserver(schedule) : null;
  observer?.observe(root);
  const box = clipBox();
  if (box) observer?.observe(box);
  document.fonts?.ready.then(schedule, () => {});
  schedule();
  return () => {
    stopped = true;
    observer?.disconnect();
    if (frame !== null) cancelAnimationFrame(frame);
  };
}

export default function init(root, opts = {}) {
  const tiles = [...root.querySelectorAll('.ui-file')];
  if (!tiles.length) return null;
  const status = root.querySelector('[data-files-status]');
  const status0 = status ? status.textContent : '';
  const num = status0.match(/\d[\d,.]*/);
  const total = num ? parseInt(num[0].replace(/[,.]/g, ''), 10) || tiles.length : tiles.length;
  const reading = opts.reading || root.dataset.reading || '';
  const n = tiles.length;
  const say = i => {
    if (!status) return;
    let s = status0;
    if (i < n) {
      const k = Math.max(1, Math.round(total * (i + 1) / n));
      if (reading) s = reading.replace('{n}', k).replace('{total}', total);
      else if (num) s = status0.slice(0, num.index) + k + status0.slice(num.index + num[0].length);
    }
    if (status.textContent !== s) status.textContent = s;
  };
  const stopObserving = observeLabelClipping(root);
  const step = Math.max(70, Math.min(260, 1500 / n)), lag = Math.max(1, Math.round(460 / step));
  const still = () => { root.classList.remove('is-reset'); tiles.forEach(t => { t.classList.remove('is-reading'); t.classList.add('is-done'); }); say(n); };
  function* readFiles() {
    root.classList.add('is-reset');
    tiles.forEach(t => t.classList.remove('is-done', 'is-reading'));
    say(0);
    yield [320, () => root.classList.remove('is-reset')];
    for (let i = 0; i < n + lag; i++) {
      if (i < n) { tiles[i].classList.add('is-reading'); say(i); }
      const j = i - lag;
      if (j >= 0) { tiles[j].classList.remove('is-reading'); tiles[j].classList.add('is-done'); }
      yield [step];
    }
    say(n);
    yield [460];
  }
  const ctl = loop(root, api => api.cues(readFiles()), { still });
  return withLoop(ctl, () => { stopObserving(); ctl.destroy(); });
}
