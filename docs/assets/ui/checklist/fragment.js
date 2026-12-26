// checklist: one cycle (about 3.2 s): back to the page's own state, then the open items tick in turn
// (check draws, label strikes), the bar fills; it holds on all done, then starts again. The count keeps
// the page's words: only its first figure follows ("2 of 5" reads "3 of 5").
import { loop } from '../ui.js';

function bindItem(el) {
  const mark = el.querySelector('.ui-check__box svg');
  return {
    el,
    initiallyDone: el.classList.contains('is-done'),
    setDone(done) {
      el.classList.toggle('is-done', done);
      mark?.setAttribute('aria-hidden', String(!done));
    },
  };
}

function bindProgress(root, total, start) {
  const bar = root.querySelector('[data-checks-bar]');
  const count = root.querySelector('[data-checks-count]');
  const label = count?.textContent ?? '';
  return n => {
    bar?.style.setProperty('--k', n / total);
    if (count) count.textContent = n === start ? label : label.replace(/\d+/, String(n));
  };
}

async function playPending(api, pending, step, complete) {
  if (!pending.length) return;
  let shown = 0;
  let current;
  await api.tween(step * pending.length, progress => {
    const target = Math.min(pending.length, Math.floor(progress * pending.length) + 1);
    if (target === shown) return;
    current?.classList.remove('is-now');
    while (shown < target) pending[shown++].setDone(true);
    current = pending[shown - 1].el;
    current.classList.add('is-now');
    complete(shown);
  }, progress => progress);
}

export default function init(root) {
  const items = Array.from(root.querySelectorAll('.ui-check'), bindItem);
  if (!items.length) return null;
  const pending = items.filter(item => !item.initiallyDone);
  const start = items.length - pending.length;
  const showProgress = bindProgress(root, items.length, start);
  for (const item of items) {
    item.el.classList.remove('is-now');
    item.setDone(item.initiallyDone);
  }
  showProgress(start);
  const reset = () => {
    for (const item of pending) {
      item.el.classList.remove('is-now');
      item.setDone(false);
    }
    showProgress(start);
  };
  const step = Math.max(320, Math.min(900, 2000 / Math.max(1, pending.length)));
  return loop(root, async api => {
    root.classList.add('is-reset');
    reset();
    await api.wait(300);
    root.classList.remove('is-reset');
    await playPending(api, pending, step, shown => showProgress(start + shown));
    await api.wait(390);
    pending.at(-1)?.el.classList.remove('is-now');
  }, { still: () => { root.classList.remove('is-reset'); reset(); } });
}
