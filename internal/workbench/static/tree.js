import { tr, locale, onLanguageChange, count as countLabel } from './i18n.js';
import { $, icon, node, request } from './view.js';

const tree = $('tree');
const folded = new Set();
const expanded = new Set();
const pageSize = 120;
const shown = new Map();
export const scope = { folder: '', dir: '', name: '', stats: null };
let refresh;
let roots;
let sources = [];

export function choose(folder = '', dir = '', name = '') {
  const stats = name && roots?.get(folder)?.counts[dir];
  Object.assign(scope, { folder, dir, name, stats: stats || null });
  highlight(false);
}

export function highlight(comparing) {
  $('browse').setAttribute('aria-pressed', !comparing && !scope.name);
  $('compare').setAttribute('aria-pressed', comparing);
  tree.querySelector('[aria-current]')?.removeAttribute('aria-current');
  if (!comparing && scope.name) {
    const current = [...tree.querySelectorAll('.branch')].find(b =>
      b.dataset.folder === scope.folder && b.dataset.dir === scope.dir);
    current?.setAttribute('aria-current', 'true');
  }
}

let order = new Intl.Collator(locale(), { numeric: true });
function updateCount(pick, root, dir) {
  const stats = root.counts[dir];
  const folder = root.folder;
  const name = pick.querySelector('span').textContent;
  const count = stats.total.toLocaleString(locale());
  pick.querySelector('small').textContent = count;
  const breakdown = stats.images == null ? '' :
    ' · ' + countLabel('images', stats.images) + ' · ' + countLabel('videos', stats.videos);
  pick.title = [folder || root.name, dir].filter(Boolean).join(' / ') + '\n' + countLabel('items', stats.total) + breakdown;
  pick.setAttribute('aria-label', name + ', ' + countLabel('items', stats.total) + breakdown);
}

function branch(root, dir, descendants) {
  const folder = root.folder;
  const name = dir ? dir.slice(dir.lastIndexOf('/') + 1) : root.name;
  const key = folder + '\n' + dir;
  const container = node('div', 'subtree');
  const row = node('div', 'treeRow');
  const children = node('div', 'branches');
  const toggle = node('button', 'twist');
  toggle.append(icon('down'));
  toggle.setAttribute('aria-label', tr('expand') + name);
  const dirs = descendants.get(dir);
  toggle.hidden = !dirs;
  // Keep the initial DOM small even if the root has thousands of siblings.
  function appendPage(start, end) {
    const fragment = document.createDocumentFragment();
    for (let i = start; i < end; i++) fragment.append(branch(root, dirs[i], descendants));
    const first = fragment.querySelector('.branch');
    if (end < dirs.length) {
      const more = node('button', 'moreDirs', countLabel('moreFolders', dirs.length - end));
      more.onclick = () => {
        const next = Math.min(end + pageSize, dirs.length);
        shown.set(key, next);
        more.remove();
        appendPage(end, next)?.focus();
      };
      fragment.append(more);
    }
    children.append(fragment);
    return first;
  }
  function reveal(open) {
    toggle.setAttribute('aria-expanded', open);
    children.hidden = !open;
    if (dirs && open && !children.childElementCount) {
      dirs.sort(order.compare);
      appendPage(0, Math.min(shown.get(key) || pageSize, dirs.length));
    } else if (!open) children.replaceChildren();
    if (dir) open ? expanded.add(key) : expanded.delete(key);
    else open ? folded.delete(key) : folded.add(key);
  }
  reveal(dir ? expanded.has(key) : !folded.has(key));
  toggle.onclick = () => reveal(children.hidden);
  const pick = node('button', 'branch');
  pick.dataset.folder = folder;
  pick.dataset.dir = dir;
  if ($('duplicates').hidden && scope.name && scope.folder === folder && scope.dir === dir) {
    pick.setAttribute('aria-current', 'true');
  }
  pick.append(icon('folder'), node('span', '', name), node('small'));
  updateCount(pick, root, dir);
  pick.onclick = () => { choose(folder, dir, name); refresh(); };
  pick.onkeydown = e => {
    if (e.key === 'ArrowRight' && !toggle.hidden) {
      e.preventDefault();
      if (!children.hidden) children.querySelector('.branch')?.focus();
      reveal(true);
    } else if (e.key === 'ArrowLeft') {
      e.preventDefault();
      if (!toggle.hidden && !children.hidden) reveal(false);
      else container.parentElement.closest('.subtree')?.querySelector('.branch').focus();
    }
  };
  row.append(toggle, pick);
  container.append(row, children);
  return container;
}

let rendered = [];
function render() {
  const list = sources.length ? sources.map(f => {
    const root = roots.get(f.path);
    return { folder: f.path, name: f.path.split(/[\\/]/).pop() || f.path, state: f.state,
      counts: root?.counts || { '': { total: f.count } } };
  }) : [...roots.values()];
  const fragment = document.createDocumentFragment();
  const focused = document.activeElement;
  const row = focused.closest('.treeRow')?.querySelector('.branch');
  let restore;
  if (scope.name) {
    const selected = list.find(r => r.folder === scope.folder);
    if (!selected) choose();
    else if (!Object.hasOwn(selected.counts, scope.dir)) choose(selected.folder, '', selected.name);
    else scope.stats = roots.get(scope.folder)?.counts[scope.dir] || null;
  }
  // If only totals changed, keep expanded branches, keyboard focus and
  // scroll position. Existing lazy branch closures use the updated counts.
  if (list.length && list.length === rendered.length && tree.firstElementChild?.classList.contains('subtree') &&
      list.every((r, i) => {
        const old = rendered[i];
        const keys = Object.keys(r.counts);
        return old.folder === r.folder && keys.length === Object.keys(old.counts).length &&
          keys.every(dir => Object.hasOwn(old.counts, dir));
      })) {
    list.forEach((r, i) => {
      rendered[i].counts = r.counts;
      const top = tree.children[i];
      top.dataset.state = r.state || 'ready';
      for (const pick of top.querySelectorAll('.branch')) updateCount(pick, r, pick.dataset.dir);
    });
    return;
  }
  rendered = list;
  for (const root of list) {
    // Build only the open branches. A folded directory keeps paths, not DOM nodes.
    const descendants = new Map();
    for (const dir of Object.keys(root.counts)) {
      if (!dir) continue;
      const parent = dir.slice(0, Math.max(0, dir.lastIndexOf('/')));
      if (!descendants.has(parent)) descendants.set(parent, []);
      descendants.get(parent).push(dir);
    }
    const top = branch(root, '', descendants);
    top.dataset.state = root.state || 'ready';
    fragment.append(top);
    if (row?.dataset.folder === root.folder) {
      const match = [...top.querySelectorAll('.branch')].find(b => b.dataset.dir === row.dataset.dir) || top.querySelector('.branch');
      const toggle = match.previousElementSibling;
      restore = focused.matches('.twist') && !toggle.hidden ? toggle : match;
    }
  }
  if (!list.length) fragment.append(node('p', 'emptyTree', tr('noRoots')));
  tree.replaceChildren(fragment);
  if (row) (restore || $('browse')).focus({ preventScroll: true });
  highlight(!$('duplicates').hidden);
}

export function libraryRoots() {
  return sources.map(f => f.path.replaceAll('\\', '/').replace(/\/$/, ''));
}
export function setSources(folders) {
  sources = folders;
  folders.forEach((f, i) => {
    if (rendered[i]?.folder === f.path && tree.children[i]) tree.children[i].dataset.state = f.state;
  });
}

export async function loadTree(onChoose) {
  refresh = onChoose;
  const ticket = new AbortController();
  loadTree.pending?.abort();
  loadTree.pending = ticket;
  try {
    const list = await request('/api/tree', { signal: ticket.signal });
    roots = new Map(list.map(root => [root.folder, root]));
    // Drop expansion history for removed directories.
    for (const keys of [folded, expanded, shown]) {
      for (const key of keys.keys()) {
        const i = key.indexOf('\n');
        const root = roots.get(key.slice(0, i));
        if (!root || !Object.hasOwn(root.counts, key.slice(i + 1))) keys.delete(key);
      }
    }
    render();
  } catch {
    if (ticket.signal.aborted) return false;
    const retry = node('button', 'link', tr('retryTree'));
    retry.onclick = () => $('refresh').click();
    tree.replaceChildren(retry);
  }
  return true;
}

tree.onkeydown = e => {
  if (!['ArrowUp', 'ArrowDown'].includes(e.key)) return;
  const choices = [...tree.querySelectorAll('.branch, .moreDirs')];
  const index = choices.indexOf(e.target);
  if (index < 0) return;
  e.preventDefault();
  choices[index + (e.key === 'ArrowUp' ? -1 : 1)]?.focus();
};

onLanguageChange(() => {
  order = new Intl.Collator(locale(), { numeric: true });
  if (roots) {
    const top = tree.scrollTop;
    rendered = [];
    render();
    tree.scrollTop = top;
  }
});
