// notify: one cycle (about 3 s): a notification slides in at the top and the oldest fades out at the
// bottom (FLIP for the shift); hold. What slides in is the page's own: opts.items [[icon, title, body]]
// (icon Node or plain text, title, body) when given, else the oldest notification of the stack comes
// round to the top again. The times stay with their places ("now" at the top), and only the top one
// keeps its button.
import { loop } from '../ui.js';

function buildNotificationItem([ico, title, body]) {
  const li = document.createElement('li');
  li.className = 'ui-note';
  if (ico instanceof Node) {
    li.append(ico.cloneNode(true));
  } else if (ico != null && String(ico) !== '') {
    const icoEl = document.createElement('span');
    icoEl.className = 'ui-note__ico';
    icoEl.textContent = String(ico);
    li.append(icoEl);
  }
  const textEl = document.createElement('span');
  textEl.className = 'ui-note__text';
  const titleEl = document.createElement('span');
  titleEl.className = 'ui-note__title';
  titleEl.textContent = title == null ? '' : String(title);
  const timeEl = document.createElement('time');
  titleEl.append(timeEl);
  const bodyEl = document.createElement('span');
  bodyEl.className = 'ui-note__body';
  bodyEl.textContent = body == null ? '' : String(body);
  textEl.append(titleEl, bodyEl);
  li.append(textEl);
  return li;
}

function* insertNotice(list, li, times) {
  const old = list.lastElementChild;
  const survivors = [...list.children].slice(0, -1);
  const before = survivors.map(node => node.getBoundingClientRect().top);
  li.classList.remove('is-leave');
  li.classList.add('is-enter');
  li.querySelector('.ui-note__btn')?.remove();
  old.classList.add('is-leave');
  yield [260];
  old.style.position = 'absolute';
  old.style.visibility = 'hidden';
  list.prepend(li);
  const offsets = survivors.map((node, index) => before[index] - node.getBoundingClientRect().top);
  survivors.forEach((node, index) => {
    node.style.transition = 'none';
    node.style.transform = `translateY(${offsets[index]}px)`;
  });
  li.getBoundingClientRect();
  for (const node of survivors) {
    node.style.transition = '';
    node.style.transform = '';
  }
  li.classList.remove('is-enter');
  old.remove();
  while (list.children.length > times.length) list.lastElementChild.remove();
  [...list.children].forEach((node, index) => {
    const time = node.querySelector('time');
    if (time && times[index] != null) time.textContent = times[index];
    if (index) node.querySelector('.ui-note__btn')?.remove();
  });
}

export default function init(root, opts = {}) {
  const list = root.querySelector('[data-notify-list]');
  if (!list || !list.children.length) return null;
  const initialNodes = [...list.children].map(li => li.cloneNode(true));
  const times = [...list.children].map(li => li.querySelector('time')?.textContent ?? null);
  const fresh = opts.items ? opts.items.map(buildNotificationItem) : null;
  // the finished picture is the stack as written
  let n = 0;
  let dirty = false;
  const still = () => {
    n = 0;
    if (dirty) {
      list.replaceChildren(...initialNodes.map(li => li.cloneNode(true)));
      dirty = false;
    }
  };
  // one cycle (2.82 s): three notifications slide in in turn, the oldest leaving; the third is held 0.4 s
  function* deliver() {
    for (const rest of [820, 820, 400]) {
      const source = fresh ? fresh[n++ % fresh.length] : list.lastElementChild;
      dirty = true;
      yield* insertNotice(list, source.cloneNode(true), times);
      yield [rest];
    }
  }
  return loop(root, api => api.cues(deliver()), { still });
}
