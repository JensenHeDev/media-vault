import { tr, count } from './i18n.js';
import { $, closeInspector, canClean, mediaLabel } from './view.js';
import { askCleanup, total } from './trash.js';

import { view } from './visual.js';

let query, fetching, skipped = 0;
const wall = $('wall');
const selected = new Map();
let active = false;
let anchor;

function file(button) { return button.mediaItem; }

export function setSelectionQuery(params) {
  if (!params) { query = null; $('selectMatches').disabled = true; return; }
  query = new URLSearchParams(params);
  query.delete('offset');
  $('selectMatches').disabled = false;
}
export function forgetSelection(paths) {
  for (const path of paths) selected.delete(path);
  return selected.size;
}
function toggle(value) {
  if (value && (!query || !canClean() || $('manage').hidden)) return false;
  if (value) closeInspector();
  active = value;
  if (!value) {
    anchor = null;
    skipped = 0;
    fetching?.abort();
    fetching = null;
    selected.clear();
  }
  wall.classList.toggle('selecting', value);
  $('multi').setAttribute('aria-pressed', value);
  $('batchBar').hidden = !value;
  syncSelection();
  return true;
}

export function exitSelection() {
  if (active) toggle(false);
}

export function syncSelection() {
  if (!active && !wall.querySelector('[aria-pressed]')) return;

  for (const b of wall.children) {
    const v = file(b);
    const old = selected.get(v.path);
    const picked = !!old && old.sha256 === v.sha256 && old.size === v.size && old.mtime_ns === v.mtime_ns;
    if (old && !picked) selected.delete(v.path);
    b.classList.toggle('picked', picked);
    if (active) b.setAttribute('aria-pressed', picked);
    else b.removeAttribute('aria-pressed');
    b.setAttribute('aria-label', (active ? tr('selectPrefix') : tr('viewPrefix')) + mediaLabel(v));
  }
  $('batchCount').textContent = selected.size ? count('selectedN', selected.size) + ' · ' + total([...selected.values()]) : tr('selectHelp');
  if (skipped) $('batchCount').textContent += count('skipPending', skipped);
  $('batchDelete').disabled = $('seeSelected').disabled = $('clearSelected').disabled = !selected.size || !!fetching;
  $('selectMatches').disabled = !query || !!fetching;
  if (fetching) $('batchCount').textContent = tr('loadingAll');

}

function selectAll() {
  if (fetching) return;
  for (const b of wall.children) if (b.dataset.digest) selected.set(b.dataset.path, file(b));
  syncSelection();
}

wall.addEventListener('click', e => {
  const b = e.target.closest('.tile');
  if (!b || $('manage').hidden || (!active && !e.target.closest('.quickPick') && !e.ctrlKey && !e.shiftKey && !e.metaKey)) return;
  e.preventDefault();
  e.stopPropagation();
  if (fetching) return;
  if (active && e.target.closest('.quickPeek')) return view([file(b)]);
  const previous = anchor || wall.querySelector('.selected');
  if (!active && !toggle(true)) return;
  if (!b.dataset.digest) {
    $('batchCount').textContent = tr('notReady');
    return;
  }
  if (e.shiftKey && previous && wall.contains(previous)) {
    const all = [...wall.children];
    const i = all.indexOf(previous), j = all.indexOf(b);
    for (const tile of all.slice(Math.min(i, j), Math.max(i, j) + 1)) {
      if (tile.dataset.digest) selected.set(tile.dataset.path, file(tile));
    }
  } else if (!selected.delete(b.dataset.path)) selected.set(b.dataset.path, file(b));
  anchor = b;
  syncSelection();
}, true);

$('clearSelected').onclick = () => { selected.clear(); skipped = 0; anchor = null; syncSelection(); };
$('invertLoaded').onclick = () => {
  if (fetching) return;
  for (const b of wall.children) {
    const v = file(b);
    if (v.sha256 && !selected.delete(v.path)) selected.set(v.path, v);
  }
  syncSelection();
};
$('seeSelected').onclick = () => view([...selected.values()], 0, (bar, v) => {
  const change = document.createElement('button');
  const update = () => { change.textContent = selected.has(v.path) ? tr('exclude') : tr('reselect'); };
  change.onclick = () => {
    if (!selected.delete(v.path)) selected.set(v.path, v);
    syncSelection();
    update();
  };
  update();
  bar.append(change);
});
$('selectMatches').onclick = async () => {
  if (fetching || !query) return;
  const controller = fetching = new AbortController();
  syncSelection();
  let issue;
  try {
    const res = await fetch('/api/selection?' + query, { signal: controller.signal });
    if (!res.ok) throw new Error(res.status === 413 ? tr('limit') : tr('indexChanged'));
    const data = await res.json();
    if (controller.signal.aborted) return;
    selected.clear();
    skipped = data.skipped;
    for (const v of data.items) selected.set(v.path, v);
  } catch (error) { issue = error.message; }
  finally {
    if (controller === fetching) {
      fetching = null;
      syncSelection();
      if (issue) $('batchCount').textContent = issue;
    }
  }
};
$('multi').onclick = () => toggle(!active);
$('selectLoaded').onclick = selectAll;
$('exitMulti').onclick = () => { exitSelection(); $('multi').focus(); };
$('batchDelete').onclick = () => askCleanup([...selected.values()]);
document.addEventListener('keydown', e => {
  if (!active || $('gallery').hidden || e.repeat || e.altKey || document.querySelector('dialog[open]') ||
      e.target.closest('input,select,textarea,video,[contenteditable]')) return;
  if (e.key === 'Escape') {
    e.preventDefault();
    $('exitMulti').click();
  } else if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'a') {
    e.preventDefault();
    selectAll();
  } else if (e.key === 'Delete' && !fetching && !e.ctrlKey && !e.metaKey) {
    e.preventDefault();
    askCleanup([...selected.values()], { permanent: e.shiftKey });
  }
});
