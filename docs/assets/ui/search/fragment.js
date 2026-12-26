// search: one query per cycle (about 2.7 s): the old results dim, the query is cleared and typed letter by
// letter, results appear one by one, the selection steps down; hold. The queries are the page's own:
// the query and results as written in the markup come first, then opts.queries [{q, rows: [[icon,
// title, meta]]}] if any; with none, it types its own query again.
import { loop } from '../ui.js';

function buildRow(doc, [icon, title, meta]) {
  const row = doc.createElement('li');
  row.className = 'ui-search__row';
  for (const [suffix, text] of [['ico', icon], ['t', title], ['m', meta]]) {
    const cell = doc.createElement('span');
    cell.className = `ui-search__${suffix}`;
    cell.textContent = String(text);
    row.append(cell);
  }
  return row;
}

function revealResults(list, templates) {
  list.replaceChildren(...templates.map(node => node.cloneNode(true)));
  const rows = [...list.children];
  rows.forEach(row => { row.classList.remove('is-sel', 'is-stale'); row.classList.add('is-hidden'); });
  rows.forEach((row, i) => setTimeout(() => row.classList.remove('is-hidden'), 30 + i * 80));
  return rows;
}

function* typeQuery(input, list, item) {
  const previous = input.textContent;
  const eraseDelay = Math.min(14, 260 / Math.max(1, previous.length));
  const keyDelay = Math.min(58, 900 / Math.max(1, item.q.length));
  for (const row of list.children) row.classList.add('is-stale');
  for (let i = previous.length; i >= 0; i--) {
    input.textContent = input.textContent.slice(0, i);
    yield [eraseDelay];
  }
  yield [160];
  let rows;
  const replaceAt = Math.min(3, item.q.length);
  for (let i = 1; i <= item.q.length; i++) {
    input.textContent = item.q.slice(0, i);
    yield [Math.round(keyDelay * (0.7 + (i % 3) * 0.3))];
    if (i === replaceAt) rows = revealResults(list, item.rows);
  }
  return rows ?? revealResults(list, item.rows);
}

function* searchCycle(input, list, item) {
  const rows = yield* typeQuery(input, list, item);
  if (!rows.length) {
    yield [1600];
    return;
  }
  for (const [i, row] of rows.entries()) {
    rows[i - 1]?.classList.remove('is-sel');
    row.classList.add('is-sel');
    yield [i === 0 ? 520 : 340];
  }
  yield [400];
}

export default function init(root, opts = {}) {
  const q = root.querySelector('[data-search-q]');
  const list = root.querySelector('[data-search-list]');
  if (!q || !list) return null;
  // the finished picture is the markup as written (its query and its results)
  const q0 = q.textContent;
  const list0 = [...list.childNodes];
  const extra = (opts.queries || [])
    .filter(it => it.q !== q0)
    .map(it => ({ q: it.q, rows: (it.rows || []).map(row => buildRow(list.ownerDocument, row)) }));
  const all = [{ q: q0, rows: list0 }, ...extra];
  let k = 0;
  const still = () => {
    k = 0;
    q.textContent = q0;
    list.replaceChildren(...list0.map(node => node.cloneNode(true)));
  };
  return loop(root, api => api.cues(searchCycle(q, list, all[++k % all.length])), { still });
}
