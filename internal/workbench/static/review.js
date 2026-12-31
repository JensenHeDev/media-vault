import { tr, onLanguageChange, count } from './i18n.js';
import { $, request, node, setActive, tile, bytes, clearTiles, saveBlob, icon } from './view.js';
import { askCleanup, total } from './trash.js';

import { strategy } from './strategy.js';
import { meta, directory, name, shortDirectory, view } from './visual.js';

const manual = new Set(), whole = new Set(), protectedPaths = new Set();
let previousMarks, visible = [];
const marks = new Map();
const groupsByPath = new Map();
let mode = 'exact';
let report;
let shown = 0;
let previousThreshold;
let savedScroll;

function itemFor(path) {
  return { ...report.members[path], path };
}

function duplicateLabel(path) {
  const item = itemFor(path);
  return name(item) + ' · ' + shortDirectory(item);
}

function updateMarks() {
  $('undoStrategy').hidden = !previousMarks;
  $('marked').textContent = marks.size;
  $('markedBytes').textContent = tr('total') + total([...marks.values()]);
  $('export').disabled = !report || !marks.size;
  $('reviewBar').hidden = $('duplicates').hidden || !report || !marks.size;
  $('recommend').hidden = mode !== 'exact';
  $('recommend').disabled = !report?.exact.length;
}

function comparison(path, group) {
  const item = itemFor(path);
  const card = node('div', 'candidate');
  const label = node('label', 'mark');
  const check = node('input');
  check.type = 'checkbox';
  check.setAttribute('aria-label', tr('mark') + duplicateLabel(path));
  check.onchange = () => {
    if (check.checked) marks.set(path, item);
    else marks.delete(path);
    edited(group);
  };
  const state = node('span');
  label.append(check, state);
  const details = node('div', 'candidateInfo');
  details.append(node('strong', '', duplicateLabel(path)), node('small', '', meta(item) + ' · ' + item.sha256.slice(0, 10)));
  const keep = node('button', 'link keepChoice', tr('keepThis'));
  keep.prepend(icon('shieldCheck'));
  keep.hidden = mode !== 'exact';
  keep.setAttribute('aria-label', tr('keepPrefix') + duplicateLabel(path) + tr('markOther'));
  keep.title = tr('keepHelp');
  keep.onclick = () => { markOthers(group, path); edited(group); };
  const actions = node('div', 'candidateActions');
  actions.append(label, keep);
  const peek = node('button', 'link', tr('sequence'));
  peek.onclick = () => view(group.paths.map(itemFor), group.paths.indexOf(path));
  actions.append(peek);
  if (mode === 'similar') {
    const copies = report.copies.get(path);
    if (copies) {
      const more = node('button', 'link', count('otherCopies', copies.length - 1));
      more.onclick = () => view(copies.filter(p => p !== path).map(itemFor));
      details.append(more);
    }
  }
  card.append(tile(item), details, actions);
  group.cards.set(path, { check, state, card, keep });
  return card;
}

function markOthers(group, survivor) {
  for (const path of group.paths) {
    if (path === survivor) marks.delete(path);
    else marks.set(path, itemFor(path));
  }
}

function edited(group) {
  previousMarks = null;
  manual.add(group);
  if (group.paths.every(p => marks.has(p))) whole.add(group.key);
  else whole.delete(group.key);
  syncGroup(group);
  updateMarks();
}
function syncGroup(group) {
  if (!group.cards) return;
  const left = group.paths.reduce((n, path) => n + Number(!marks.has(path)), 0);
  group.wholeButton.textContent = left ? tr('markWhole') : tr('unmarkWhole');
  group.el.classList.toggle('whole', !left);
  group.status.textContent = left ? tr('keepPrefix') + count('items', left) : tr('noneKept');
  group.clear.disabled = left === group.paths.length;
  for (const [path, { check, state, card, keep }] of group.cards) {
    check.checked = marks.has(path);
    const last = left === 1 && !check.checked;
    check.disabled = false;
    keep.hidden = mode !== 'exact' || last;
    card.classList.toggle('keeper', last);
    state.textContent = check.checked ? tr('toRemove') : protectedPaths.has(path) ? tr('protected') : last ? tr('keep') : tr('markCleanup');
  }
}

function addGroups(limit = 10) {
  const groups = visible;
  const end = Math.min(shown + limit, groups.length);
  for (; shown < end; shown++) {
    const data = groups[shown];
    const { paths, redundant_bytes } = data;
    data.cards = new Map();
    const group = node('section', 'group');
    const title = node('h2', '', count('group', data.number));
    title.append(node('span', '', count('items', paths.length) + (redundant_bytes ? tr('redundant') + bytes(redundant_bytes) : '')));
    const header = node('div', 'groupTools');
    data.el = group;
    data.status = node('span', 'keeperPath');
    data.clear = node('button', 'link', tr('unmarkGroup'));
    data.clear.onclick = () => { paths.forEach(p => marks.delete(p)); edited(data); };
    data.wholeButton = node('button', 'dangerOutline');
    data.wholeButton.onclick = () => {
      const all = paths.every(p => marks.has(p));
      for (const p of paths) {
        if (all) marks.delete(p);
        else marks.set(p, itemFor(p));
      }
      edited(data);
    };
    header.append(title, data.status, data.clear, data.wholeButton);
    const grid = node('div', 'grid');
    const more = node('button', 'more', tr('moreInGroup'));
    const expand = () => {
      const start = grid.childElementCount;
      grid.append(...paths.slice(start, start + 24).map(p => comparison(p, data)));
      syncGroup(data);
      more.hidden = grid.childElementCount === paths.length;
    };
    more.onclick = expand;
    expand();
    group.append(header);
    const annotations = new Set(paths.map(p => JSON.stringify([report.members[p].rating, report.members[p].tags])));
    if (mode === 'exact' && annotations.size > 1) group.append(node('p', 'failure', tr('differentTags')));
    group.append(grid, more);
    $('groups').append(group);
  }
  $('moreGroups').hidden = shown === groups.length;
}

function display(next, limit = 10) {
  if (next !== mode) {
    clearState();
    $('groupFilter').value = '';
    $('scroll').scrollTop = 0;
  }
  mode = next;
  setActive($('modes'), $(mode));
  $('thresholdBox').hidden = mode !== 'similar';
  groupsByPath.clear();
  if (!report) { updateMarks(); return; }
  clearTiles($('groups'));
  const previousManual = new Set([...manual].map(g => g.key));
  manual.clear();
  report[mode].forEach((group, i) => {
    group.key = JSON.stringify(group.paths.map(p => [p, report.members[p].sha256, report.members[p].mtime_ns]));
    group.number = i + 1;
    group.cards = group.el = group.status = group.clear = group.wholeButton = null;
    if (previousManual.has(group.key)) manual.add(group);
    for (const path of group.paths) groupsByPath.set(path, group);
    if (group.paths.every(p => marks.has(p)) && !whole.has(group.key)) group.paths.forEach(p => marks.delete(p));
  });
  for (const [path, mark] of marks) {
    const file = report.members[path];
    if (!groupsByPath.has(path) || file?.sha256 !== mark.sha256 || file.mtime_ns !== mark.mtime_ns || file.size !== mark.size) marks.delete(path);
  }
  shown = 0;
  const exact = mode === 'exact';
  $('savings').textContent = exact ? tr('savings') + bytes(report.redundant_bytes) : tr('manualOnly');
  $('notice').textContent = exact ? tr('exactHelp') :
    tr('similarHelp');
  const filter = $('groupFilter').value;
  visible = report[mode].filter(g => {
    if (filter === 'cross') return new Set(g.paths.map(path => directory({ path }))).size > 1;
    if (filter === 'whole') return whole.has(g.key);
    if (filter === 'pending') return !g.paths.some(p => marks.has(p));
    if (filter === 'marked') return g.paths.some(p => marks.has(p));
    return true;
  });
  $('groupCount').textContent = tr('groupCount', { shown: visible.length, n: report[mode].length });
  $('status').textContent = visible.length ? '' : tr('noGroups');
  addGroups(limit);
  updateMarks();
}

function clearState() {
  marks.clear();
  whole.clear();
  manual.clear();
  protectedPaths.clear();
  previousMarks = null;
}

export function invalidateGroups(paths = [], save = false) {
  if (save) savedScroll = $('scroll').scrollTop;
  for (const path of paths) marks.delete(path);
  if ($('strategy').open) $('strategy').close();
  previousMarks = null;
  if (report) {
    // Do not transfer whole-group consent across a regenerated report.
    for (const g of report[mode]) if (whole.has(g.key)) g.paths.forEach(p => marks.delete(p));
    whole.clear();
    for (const g of manual) g.cards = g.el = g.status = g.clear = g.wholeButton = null;
  }
  visible = [];
  report = null;
  groupsByPath.clear();
  clearTiles($('groups'));
  $('moreGroups').hidden = true;
  updateMarks();
}

export async function loadGroups(signal, preserve) {
  const limit = preserve ? Math.max(shown, 10) : 10;
  const top = preserve ? savedScroll ?? $('scroll').scrollTop : 0;
  savedScroll = undefined;
  invalidateGroups();
  $('notice').textContent = $('savings').textContent = '';
  $('status').textContent = tr('comparing');
  try {
    const next = await request('/api/duplicates?threshold=' + encodeURIComponent($('threshold').value), { signal });
    if (signal.aborted) return;
    report = next;
    report.copies = new Map();
    for (const g of report.exact) for (const p of g.paths) report.copies.set(p, g.paths);
    if (mode === 'similar' && previousThreshold !== next.threshold) clearState();
    previousThreshold = next.threshold;
    $('exact').textContent = tr('exactN') + report.exact.length;
    $('similar').textContent = tr('similarN') + report.similar.length;
    display(mode, limit);
    $('scroll').scrollTop = top;
  } catch (error) {
    if (!signal.aborted) $('status').textContent = error.message;
  }
}

export function reviewTarget(item) {
  if ($('duplicates').hidden) return;
  const group = groupsByPath.get(item.path);
  const path = group?.paths.find(p => p !== item.path && !marks.has(p));
  if (!path || report.members[item.path].sha256 !== item.sha256) return false;
  return { item: { ...item, keep: itemFor(path) }, mode, threshold: report.threshold };
}

$('exact').onclick = () => display('exact');
$('similar').onclick = () => display('similar');
$('moreGroups').onclick = () => addGroups();
$('unmark').onclick = () => {
  clearState();
  if (report) display(mode, Math.max(10, shown));
};
$('groupFilter').onchange = () => {
  if (report) { display(mode); $('scroll').scrollTop = 0; }
};
$('recommend').onclick = () => {
  const current = report;
  strategy(report, manual, (plans, considered, protectedSet) => {
    if (current !== report || mode !== 'exact') return;
    previousMarks = { marks: new Map(marks), whole: new Set(whole), manual: new Set(manual), protected: new Set(protectedPaths) };
    for (const g of considered) {
      manual.delete(g);
      whole.delete(g.key);
      for (const p of g.paths) { marks.delete(p); protectedPaths.delete(p); }
    }
    for (const p of protectedSet) protectedPaths.add(p);
    for (const { targets } of plans) {
      for (const p of targets) marks.set(p, itemFor(p));
    }
    $('groupFilter').value = 'marked';
    display(mode);
    $('scroll').scrollTop = 0;
  });
};
$('undoStrategy').onclick = () => {
  const before = previousMarks;
  if (!before) return;
  clearState();
  for (const [p, v] of before.marks) marks.set(p, v);
  for (const key of before.whole) whole.add(key);
  for (const g of before.manual) manual.add(g);
  for (const p of before.protected) protectedPaths.add(p);
  $('groupFilter').value = '';
  display(mode);
};
$('cleanMarks').onclick = () => {
  if (!report || !marks.size) return;
  const items = [];
  for (const group of report[mode]) {
    const survivor = group.paths.find(p => !marks.has(p));
    if (!survivor && !whole.has(group.key)) return;
    const keep = survivor ? itemFor(survivor) : undefined;
    for (const path of group.paths) {
      if (marks.has(path)) items.push({ ...marks.get(path), keep, groupNo: group.number, whole: survivor ? undefined : group.paths[0] });
    }
  }
  askCleanup(items, { mode, threshold: report.threshold });
};
$('export').onclick = () => {
  const files = [...marks.values()].map(item => ({ ...item, match: mode, threshold: mode === 'similar' ? report.threshold : undefined }));
  const blob = new Blob([JSON.stringify({ action: 'review-only', files }, null, 2)], { type: 'application/json' });
  saveBlob(blob, 'media-vault-review.json');
};

onLanguageChange(() => {
  if (!report || $('duplicates').hidden) return;
  const top = $('scroll').scrollTop;
  const expanded = visible.slice(0, shown).map(group => group.cards.size);
  $('exact').textContent = tr('exactN') + report.exact.length;
  $('similar').textContent = tr('similarN') + report.similar.length;
  display(mode, shown);
  for (const [i, n] of expanded.entries()) {
    const group = visible[i];
    if (!group) continue;
    for (let j = 24; j < n; j += 24) group.el.querySelector('.more').click();
  }
  $('scroll').scrollTop = top;
});
