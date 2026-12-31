import { tr, locale, breakdown, problem, onLanguageChange, count as countLabel } from './i18n.js';
import { $, node, icon, bytes, closeInspector, deleteSelection, releaseVideo, canClean } from './view.js';

import { readablePath, thumb, clearVisuals, view, closeView, name, meta, dirs, directory, pages, compareOriginal } from './visual.js';
import { showPlan } from './plan.js';
export { readablePath };

const dialog = $('deleteDialog');
const recent = $('trashDialog');
const notice = $('moveNotice');
const cancel = $('cancelDelete');
const soft = $('confirmDelete');
const hard = $('permanent');
let busy = false;
let ticket = 0;
let timer;
let changed;
let rows = [];
const selected = new Set();

export function total(items) {
  return bytes(items.reduce((sum, item) => sum + item.size, 0));
}

let formatNotice;
onLanguageChange(() => {
  if (formatNotice && !notice.hidden && !busy) $('moveResult').textContent = formatNotice();
});

function message(format, undo = [], warning = false) {
  clearTimeout(timer);
  formatNotice = format;
  $('moveResult').textContent = format();
  clearVisuals($('moveThumbs'));
  $('seeRecent').hidden = !undo.length;
  undo.slice(0, 3).forEach((v, i) => $('moveThumbs').append(thumb(v, () => view(undo, i))));
  $('undoDelete').hidden = !undo.length;
  $('undoDelete').onclick = () => restore(undo);
  notice.classList.toggle('warning', warning);
  notice.hidden = false;
  if (!warning) timer = setTimeout(() => {
    if (!notice.contains(document.activeElement)) dismiss();
  }, 9000);
}

function dismiss() {
  clearTimeout(timer);
  formatNotice = null;
  notice.hidden = true;
  clearVisuals($('moveThumbs'));
  $('undoDelete').onclick = null;
}

function version({ path, sha256, size, mtime_ns }) {
  return { path, sha256, size, mtime_ns };
}

// Only submit the frozen selection, never a query or a "clear all" flag.
// Stream individual outcomes so an interrupted request cannot look complete.
async function execute(items, action, options, progress) {
  const targets = items.map(item => action === 'purge' || action === 'restore'
    ? { stored: { folder: item.folder, id: item.id } }
    : { file: version(item), keep: item.keep && version(item.keep), whole: item.whole });
  const done = [], failed = [];
  let unknown = false;
  try {
    const body = JSON.stringify({ action, mode: options.mode, threshold: options.threshold, items: targets,
      confirm_whole: items.some(item => item.whole) || undefined });
    if (items.length > 20000 || new TextEncoder().encode(body).length > 16 << 20) {
      return { done, failed: items.map(item => ({ item, error: tr('batchLimit') })) };
    }
    const response = await fetch('/api/cleanup', {
      method: 'POST', headers: { 'Content-Type': 'application/json' },
      body
    });
    if (!response.ok) {
      const error = await problem(response);
      if (response.status >= 500) throw new Error();
      return { done, failed: items.map(item => ({ item, error: error.trim() || tr('refreshRetry') })) };
    }
    const reader = response.body.pipeThrough(new TextDecoderStream()).getReader();
    let buffer = '', index = 0;
    while (true) {
      const chunk = await reader.read();
      if (chunk.done) break;
      const lines = (buffer + chunk.value).split('\n');
      buffer = lines.pop();
      for (const line of lines) {
        const result = JSON.parse(line);
        if (result.index !== index || index >= items.length) throw new Error();
        if (result.row) done.push(result.row);
        else failed.push({ item: items[index], code: result.code, error: result.code ? tr('cleanup.' + result.code) : result.error, pending: result.pending });
        index++;
      }
      progress(index);
    }
    if (index !== items.length || buffer.trim()) throw new Error();
  } catch {
    unknown = true;
    for (const item of items.slice(done.length + failed.length)) {
      failed.push({ item, error: tr('incompleteResponse'), pending: true });
    }
  }
  return { done, failed, unknown };
}

function lock(value) {
  busy = cancel.disabled = soft.disabled = hard.disabled = $('acknowledge').disabled = $('wholeAck').disabled = value;
  $('planFilters').inert = $('deleteList').inert = value;
  if (!value && !$('riskCheck').hidden && !$('acknowledge').checked) hard.disabled = true;
  if (!value && !$('wholeGate').hidden && !$('wholeAck').checked) soft.disabled = hard.disabled = true;
}

function progress(n, count) {
  $('cleanupProgress').hidden = false;
  $('cleanupProgress').max = count;
  $('cleanupProgress').value = n;
  $('progressText').textContent = n === count ? tr('updating') : tr('processing') + n + ' / ' + count;
}

// Both actions are explicit in one dialog. No persistent destructive default.
export function askCleanup(input, options = {}) {
  if (!input.length || busy || dialog.open || (!options.purge && !canClean())) return;
  let items = [...input];
  const { purge, empty, permanent, single, mode } = options;
  const checked = $('acknowledge');
  const gate = $('riskCheck');
  const error = $('deleteError');
  dismiss();
  const ack = $('wholeAck');
  const wholeGate = $('wholeGate');
  function update(next) {
    items = next;
    const all = items.filter(v => v.whole);
    const count = new Set(all.map(v => v.whole)).size;
    const videos = items.filter(v => v.kind === 'video').length;
    $('deleteTitle').textContent = empty && items.length === input.length ? tr('emptyConfirm') :
      countLabel(purge || permanent ? 'eraseN' : 'deleteN', items.length);
    $('deleteSize').textContent = breakdown(items.length - videos, videos) + tr('total') + total(items);
    wholeGate.hidden = !count;
    $('wholeText').textContent = tr('ackWhole', { count, n: all.length });
    gate.hidden = !empty && items.length < 50;
    ack.checked = checked.checked = false;
    lock(false);
    if (!items.length || items.length > 20000) soft.disabled = hard.disabled = true;
    error.textContent = items.length > 20000 ? tr('tooMany') : '';
  }
  $('riskIcon').replaceChildren(icon('eraseIcon'));
  showPlan(input, update);
  const repeated = !mode && !purge && new Set(input.map(v => v.sha256)).size < input.length;
  const hint = mode === 'similar' ? tr('similarRisk') :
    repeated ? tr('duplicateRisk') : '';
  soft.hidden = !!(permanent || purge);
  hard.hidden = false;
  soft.replaceChildren(icon('bin'), tr('moveTrash'));
  hard.replaceChildren(icon('eraseIcon'), tr('erase'));
  $('deleteHelp').textContent = hint + (soft.hidden ? '' : tr('recoverable')) +
    tr('irreversible');
  checked.onchange = ack.onchange = () => { if (!busy && items.length && items.length <= 20000) lock(false); };
  $('progressText').textContent = '';
  $('cleanupProgress').hidden = true;
  cancel.textContent = tr('cancel');
  update(items);
  const completed = [];
  async function submit(action) {
    if (busy || !items.length || items.length > 20000 || (!wholeGate.hidden && !ack.checked) || (action !== 'trash' && !gate.hidden && !checked.checked)) return;
    if (single && single !== deleteSelection()) {
      error.textContent = tr('changed');
      cancel.focus();
      return;
    }
    if (!purge && !canClean()) return;
    lock(true);
    closeView();
    clearVisuals($('deleteList'));
    if (purge) releaseRecent();
    error.textContent = '';
    progress(0, items.length);
    const resume = purge ? () => {} : releaseVideo();
    const { done, failed, unknown } = await execute(items, action, options, n => progress(n, items.length));
    const uncertain = unknown || failed.some(f => f.pending);
    const paths = done.map(row => row.path);
    const current = !purge && deleteSelection();
    const closed = current && paths.includes(current.path);
    const tiles = closed ? [...document.querySelectorAll('.tile')].filter(el => el.offsetWidth) : [];
    const index = tiles.findIndex(el => el.dataset.path === current?.path);
    const next = tiles[index + 1] || tiles[index - 1];
    if (closed) closeInspector();
    else resume();
    completed.push(...done);
    const outcome = () => (action === 'trash' ? tr('moved') : tr('erased')) + countLabel('items', completed.length) + ' · ' + total(completed);
    if (done.length || uncertain || purge) {
      if (purge) await loadRecent(uncertain ? tr('pendingOps') : outcome());
      else await changed(paths, true);
    }
    $('cleanupProgress').hidden = true;
    $('progressText').textContent = '';
    if (failed.length) {
      items = failed.map(f => f.item);
      $('deleteTitle').textContent = countLabel('failedN', failed.length);
      const retry = action === 'trash' ? soft : hard;
      retry.replaceChildren(icon(action === 'trash' ? 'bin' : 'eraseIcon'), action === 'trash' ? tr('retryTrash') : tr('retryErase'));
      $('deleteSize').textContent = done.length ? outcome() : tr('unfinished') + total(items);
      showPlan(items, null, failed);
      const changedGroup = items.some(v => v.whole);
      wholeGate.hidden = true;
      error.textContent = failed.length === 1 ? failed[0].error : tr('seeErrors');
      $('deleteHelp').textContent = changedGroup ? tr('changedGroup') : uncertain ? tr('uncertain') :
        (action === 'trash' ? tr('tryAgain') : tr('retryWarning'));
      cancel.textContent = tr('close');
      if (completed.length && action === 'trash') message(outcome, completed);
      soft.hidden = changedGroup || uncertain || action !== 'trash';
      hard.hidden = changedGroup || uncertain || action === 'trash';
      gate.hidden ||= hard.hidden;
      checked.checked = false;
      lock(false);
      cancel.focus();
      return;
    }
    lock(false);
    dialog.close();
    if (!purge) {
      message(outcome, action === 'trash' ? completed : []);
      if (document.activeElement === document.body) {
        (next?.isConnected && next.offsetWidth ? next : $('refresh')).focus({ preventScroll: true });
      }
    } else $('closeTrash').focus();
  }
  soft.onclick = () => submit('trash');
  hard.onclick = () => submit(purge ? 'purge' : 'erase');
  dialog.showModal();
  dialog.scrollTop = 0;
  cancel.focus();
}

let allRows = [];
let errors = new Map();
let savedTop = 0, savedCount = 48;
function updateRecent() {
  const count = selected.size;
  $('allTrash').checked = count > 0 && count === rows.length;
  $('allTrash').indeterminate = count > 0 && count < rows.length;
  $('trashCount').textContent = count ? countLabel('items', count) + ' · ' + total([...selected]) : tr('selectable') + countLabel('items', rows.length);
  $('restoreSelected').disabled = $('purgeSelected').disabled = !count || count > 20000;
  if (count > 20000) $('trashCount').textContent += tr('shrink');
}

function recentActions(bar, v) {
  const restoreButton = node('button', 'link', tr('restore'));
  restoreButton.prepend(icon('undo'));
  restoreButton.setAttribute('aria-label', tr('restorePrefix') + name(v));
  restoreButton.onclick = () => { closeView(); return restore([v]); };
  const erase = node('button', 'dangerOutline', tr('erase'));
  erase.setAttribute('aria-label', tr('erasePrefix') + name(v));
  erase.onclick = () => { closeView(); askCleanup([v], { purge: true }); };
  bar.append(restoreButton, erase);
}
function recentCard(row, i) {
  const card = node('div', 'mediaCard');
  const info = node('div', 'cardBody');
  const title = node('strong', '', name(row));
  title.title = name(row);
  info.append(title, node('small', '', meta(row)), node('small', '', new Date(row.deleted_ms).toLocaleString(locale())));
  if (row.pending) {
    const where = row.operation === 'erase' ? tr('originalPath') : tr('bothPaths') + row.id + '.mvtrash';
    info.append(node('p', 'failure', tr('pendingCheck', { where })));
    card.append(info);
    return card;
  }
  const check = node('input', 'cornerCheck');
  check.type = 'checkbox';
  check.checked = selected.has(row);
  const error = errors.get(row.folder + '/' + row.id);
  if (error) {
    info.append(node('p', 'failure', error.error));
    if (error.code === 'conflict') {
      const compare = node('button', 'link', tr('compareOriginal'));
      compare.onclick = () => compareOriginal(row, compare);
      info.append(compare);
    }
  }
  check.setAttribute('aria-label', tr('selectPrefix') + name(row));
  check.onchange = () => {
    if (check.checked) selected.add(row); else selected.delete(row);
    updateRecent();
  };
  const bar = node('div', 'rowActions');
  recentActions(bar, row);
  card.append(thumb(row, () => view(rows, i, recentActions)), check, info, bar);
  return card;
}
function renderRows(keep = false) {
  const type = $('trashType').value, dir = $('trashDir').value;
  const sort = $('trashOrder').value;
  rows = allRows.filter(v => !v.pending && (!type || v.kind === type) && (!dir || directory(v) === dir));
  if (sort === 'size') rows.sort((a, b) => b.size - a.size);
  if (sort === 'old') rows.reverse();
  const pending = allRows.filter(v => v.pending);
  selected.clear();
  for (const v of rows) if (errors.has(v.folder + '/' + v.id)) selected.add(v);
  $('trashSize').textContent = total(rows);
  $('trashTotal').textContent = tr('trashTotal', { shown: rows.length, n: allRows.length - pending.length }) +
    (pending.length ? ' · ' + countLabel('pendingN', pending.length) : '');
  $('trashActions').hidden = !rows.length;
  $('emptyTrash').disabled = !rows.length || !!type || !!dir || rows.length > 20000;
  $('emptyTrash').title = type || dir ? tr('resetTrash') : tr('emptyHint');
  const list = $('trashList');
  pages(list, [...rows, ...pending], recentCard, keep ? savedCount : 48);
  if (!rows.length && allRows.length) list.prepend(node('p', 'explain', tr('trashNoMatches')));
  updateRecent();
  recent.scrollTop = keep ? savedTop : 0;
}
function releaseRecent() {
  savedTop = recent.scrollTop;
  savedCount = Math.max(48, $('trashList').childElementCount);
  clearVisuals($('trashList'));
}
async function loadRecent(result = '', failures = []) {
  const id = ++ticket;
  allRows = rows = [];
  selected.clear();
  $('emptyTrash').disabled = true;
  $('trashActions').hidden = true;
  $('trashMessage').textContent = tr('loading');
  try {
    const response = await fetch('/api/trash');
    if (!response.ok) throw new Error();
    const all = await response.json();
    if (!recent.open || id !== ticket) return;
    allRows = all;
    errors = new Map(failures.map(f => [f.item.folder + '/' + f.item.id, f]));
    dirs($('trashDir'), all.filter(v => !v.pending), $('trashDir').value);
    renderRows(true);
    $('trashMessage').classList.toggle('warning', !!failures.length);
    $('trashMessage').textContent = result || (all.length ? '' : tr('trashEmpty'));
  } catch {
    if (id === ticket) $('trashMessage').textContent = result + tr('trashError');
  }
}

async function restore(input) {
  if (busy || !input.length) return;
  busy = true;
  clearTimeout(timer);
  closeView();
  clearVisuals($('moveThumbs'));
  if (recent.open) releaseRecent();
  const status = recent.open ? $('trashMessage') : $('moveResult');
  const controls = [...recent.querySelectorAll('button'), ...recent.querySelectorAll('input'), ...recent.querySelectorAll('select'), $('seeRecent'), $('undoDelete'), $('dismissMove')];
  for (const el of controls) el.disabled = true;
  const show = n => { status.textContent = tr('restoring') + n + ' / ' + input.length; };
  show(0);
  const { done, failed, unknown } = await execute(input, 'restore', {}, show);
  const text = () => {
    const summary = tr('restored') + countLabel('items', done.length);
    if (!failed.length) return summary;
    const first = failed[0];
    const reason = first.code ? tr('cleanup.' + first.code) : first.pending ? tr('incompleteResponse') : first.error;
    return summary + ' · ' + countLabel('failedN', failed.length) + ' · ' + reason;
  };
  if (done.length || unknown || failed.some(f => f.pending)) await changed(done.map(x => x.path), false);
  for (const el of controls) el.disabled = false;
  if (recent.open) {
    await loadRecent(text(), failed);
    $('closeTrash').focus();
  } else message(text, [], !!failed.length);
  busy = false;
}

export function initTrash(onChange, review) {
  changed = onChange;
  function detail(permanent) {
    const item = deleteSelection();
    if (!item) return;
    const plan = review?.(item);
    if (plan === false) {
      message(() => tr('refreshGroups'), [], true);
      return;
    }
    askCleanup([plan?.item || item], { single: item, permanent, mode: plan?.mode, threshold: plan?.threshold });
  }
  $('deleteAsset').onclick = () => detail(false);
  cancel.onclick = () => dialog.close();
  dialog.onclose = () => {
    if (dialog.open) return;
    clearVisuals($('deleteList'));
    $('planDir').onchange = $('planType').onchange = hard.onclick = soft.onclick = null;
    $('acknowledge').onchange = $('wholeAck').onchange = null;
  };
  recent.onclose = () => {
    if (recent.open) return;
    ticket++;
    clearVisuals($('trashList'));
    rows = allRows = [];
    selected.clear();
    errors.clear();
  };
  for (const el of [$('trashType'), $('trashDir'), $('trashOrder')]) el.onchange = () => renderRows();
  $('seeRecent').onclick = () => $('recent').click();
  $('recent').onclick = () => {
    if (busy) return;
    dismiss();
    savedTop = 0;
    savedCount = 48;
    $('trashType').value = $('trashDir').value = $('trashOrder').value = '';
    recent.showModal();
    return loadRecent();
  };
  $('closeTrash').onclick = () => recent.close();
  $('allTrash').onchange = () => {
    const all = $('allTrash').checked;
    selected.clear();
    if (all) rows.forEach(row => selected.add(row));
    for (const check of $('trashList').querySelectorAll('input')) check.checked = all;
    updateRecent();
  };
  $('emptyTrash').onclick = () => askCleanup(rows, { purge: true, empty: true });
  $('purgeSelected').onclick = () => askCleanup([...selected], { purge: true });
  $('restoreSelected').onclick = () => restore([...selected]);
  $('dismissMove').onclick = dismiss;
  for (const modal of [recent, dialog]) modal.oncancel = e => { if (busy) e.preventDefault(); };
  document.addEventListener('keydown', e => {
    if (e.key !== 'Delete' || e.repeat || e.ctrlKey || e.altKey || e.metaKey || e.defaultPrevented ||
        document.querySelector('dialog[open]') || e.target.closest('input,select,textarea,video,[contenteditable]')) return;
    if (!$('drawer').contains(e.target) && !e.target.closest('.tile.selected')) return;
    e.preventDefault();
    detail(e.shiftKey);
  });
}
