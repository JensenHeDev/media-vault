import { tr, locale, problem, setLanguage, count } from './i18n.js';
import { $, node, icon } from './view.js';

import { setSources } from './tree.js';
import { folderTiming, updateTimings } from './timing.js';

const dialog = $('manager');
import { view } from './visual.js';
const confirmation = $('confirmAction');
const choices = ['startup', 'watch'];
const states = { ready: 'synced', offline: 'offline', error: 'scanFailed', scanning: 'indexing', enriching: 'enriching', queued: 'queued' };
const problems = {
  root_missing: 'missingRoot', root_denied: 'deniedRoot',
  move_pending: 'interrupted',
  root_unavailable: 'unavailableRoot', index_denied: 'indexDenied'
};
const reasons = {
  denied_dirs: 'deniedDirs', denied_files: 'deniedFiles',
  busy_dirs: 'busyDirs', busy_files: 'busyFiles'
};
function skippedText(report) {
  const parts = [];
  for (const [key, label] of Object.entries(reasons)) {
    if (report[key]) parts.push(count(label, report[key]));
  }
  return parts.length ? tr('skipped') + parts.join(locale() === 'en' ? ', ' : '、') : '';
}

const working = f => ['queued', 'scanning', 'enriching'].includes(f.state);
function progress(folders) {
  const active = folders.filter(working);
  const sum = key => active.reduce((n, f) => n + (f.state === 'queued' ? 0 : f[key] || 0), 0);
  if (active.every(f => f.state === 'queued')) return tr('queued');
  const indexing = active.some(f => f.state === 'scanning');
  const parts = [indexing ? tr('indexing') : '', tr('found') + count('items', sum('discovered'))];
  if (active.some(f => f.state === 'enriching' && f.total > 0)) {
    parts.push(tr('posters') + sum('completed') + '/' + sum('total'));
  }
  return parts.filter(Boolean).join(' · ');
}

function describeFolder(row, f) {
  const info = row.querySelector('.folderInfo');
  const skipped = f.state === 'ready' && f.skipped;
  const note = skipped ? ' (' + skippedText(skipped) + ')' : '';
  const reason = tr(problems[f.problem] || states[f.state]);
  info.querySelector('span').textContent = f.state === 'ready'
    ? tr('syncedN') + count('items', f.count - (skipped?.retained || 0)) + note
    : working(f) ? progress([f]) : reason + ' · ' + (f.problem ? tr('retained') : '') + count('items', f.count);
  const metric = info.querySelector('.folderTiming');
  metric.textContent = folderTiming(f);
  metric.hidden = !metric.textContent;
  row.classList.toggle('partial', !!skipped);
  const details = info.querySelector('details');
  if (!skipped) {
    details?.remove();
    return;
  }
  const box = details || node('details');
  const total = Object.keys(reasons).reduce((n, key) => n + skipped[key], 0);
  const list = node('ul');
  for (const w of skipped.warnings) {
    const reason = w.reason === 'file_busy' ? tr('busy') : tr('cannotRead');
    const entry = node('li', '', w.path + (w.directory ? '/' : '') + ' · ' + reason);
    if (!w.directory && skipped.retained) {
      const look = node('button', 'link', tr('verifyIndex'));
      look.onclick = async () => {
        try {
          const path = f.path.replaceAll('\\', '/').replace(/\/$/, '') + '/' + w.path;
          const res = await fetch('/api/asset?' + new URLSearchParams({ path }));
          if (!res.ok) throw new Error();
          const item = await res.json();
          if (look.isConnected) view([item]);
        } catch { look.textContent = tr('indexMissing'); }
      };
      entry.append(look);
    }
    list.append(entry);
  }
  let label = total > skipped.warnings.length ? count('firstSkipped', skipped.warnings.length) : tr('seeSkipped');
  if (skipped.retained) label += ' · ' + count('older', skipped.retained);
  if (!details) {
    box.append(node('summary'), list);
    info.append(box);
  } else box.querySelector('ul').replaceWith(list);
  box.firstElementChild.textContent = label;
}
let current;
let reload;
let poll;
let busy = false;
let stopped = false;
let generation = 0;
let editingRules = false;
const rules = $('ignoreRules');
function editRules() {
  editingRules = rules.value !== current.preferences.ignore.join('\n');
  $('saveRules').disabled = !editingRules || busy;
  $('ruleMessage').textContent = '';
}

async function call(action) {
  const addStart = action?.action === 'add' && !current?.folders.length ? performance.now() : undefined;
  const query = action ? '' : current ? '?since=' + current.version : '?initial=1';
  const res = await fetch('/api/folders' + query, action ? {
    method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(action)
  } : {});
  if (!res.ok) throw new Error(await problem(res));
  const data = await res.json();
  if (addStart != null) data.addStart = addStart;
  return data;
}

function message(text = '') {
  $('folderMessage').textContent = text;
  $('welcomeMessage').textContent = text;
}

function confirmAction(title, detail, yes, action) {
  $('confirmTitle').textContent = title;
  $('confirmText').textContent = detail;
  $('acceptAction').textContent = yes;
  $('acceptAction').onclick = () => {
    confirmation.close();
    action();
  };
  confirmation.showModal();
}

function folderRow(f) {
  const row = node('div', 'folderRow');
  const info = node('div', 'folderInfo');
  info.append(node('strong', '', f.path), node('span'), node('small', 'folderTiming'));
  const scan = node('button', 'link', tr('scan'));
  scan.setAttribute('aria-label', tr('scanPrefix') + f.path);
  scan.onclick = () => change({ action: 'scan', path: f.path });
  const remove = node('button', 'link remove', tr('remove'));
  remove.setAttribute('aria-label', tr('removePrefix') + f.path);
  remove.onclick = () => confirmAction(tr('detach'),
    f.path + tr('detachHelp'), tr('remove'), () => change({ action: 'remove', path: f.path }));
  row.append(icon('folder'), info, scan, remove);
  return row;
}

function render({ first_page: firstPage, ...data }, moved = false) {
  const previous = current;
  current = data;
  const folders = data.folders;
  if (!data.defaults) return reload(false);

  const changed = !previous || data.version !== previous.version;
  const languageChanged = setLanguage(data.preferences.language);
  if (languageChanged && !editingRules) $('ruleMessage').textContent = '';
  updateTimings(data, data.addStart);
  $('language').value = data.preferences.language || 'system';
  $('language').disabled = busy;
  const pathsChanged = languageChanged || !previous || previous.folders.length !== folders.length ||
    folders.some((f, i) => f.path !== previous.folders[i].path);
  if (pathsChanged) {
    $('folderList').replaceChildren(...folders.map(folderRow));
    if (!folders.length) $('folderList').append(node('p', 'explain', tr('noFolders')));
    $('folderCount').textContent = folders.length;
    $('scanAll').hidden = !folders.length;
  }
  let active = false;
  let warning = false;
  const skipped = { denied_dirs: 0, denied_files: 0, busy_dirs: 0, busy_files: 0 };
  const failures = new Map();
  let synced = 0;
  folders.forEach((f, i) => {
    const row = $('folderList').children[i];
    const scanning = working(f);
    active ||= scanning;
    if (f.state === 'ready') {
      synced += f.count - (f.skipped?.retained || 0);
      if (f.skipped) {
        warning = true;
        for (const key of Object.keys(skipped)) skipped[key] += f.skipped[key];
      }
    } else if (!scanning) {
      warning = true;
      const reason = tr(problems[f.problem] || states[f.state]);
      failures.set(reason, (failures.get(reason) || 0) + 1);
    }
    if (!languageChanged && !changed && !scanning && row.dataset.state === f.state && Number(row.dataset.count) === f.count &&
        previous.folders[i].timing?.finished_ms === f.timing?.finished_ms &&
        previous.folders[i].problem === f.problem && JSON.stringify(previous.folders[i].skipped) === JSON.stringify(f.skipped)) return;
    row.dataset.state = f.state;
    row.dataset.count = f.count;
    describeFolder(row, f);
    const button = row.querySelector('button');
    button.disabled = scanning;
    button.textContent = ['error', 'offline'].includes(f.state) ? tr('retry') : tr('scan');
  });
  setSources(folders);
  $('manage').hidden = $('quickAdd').hidden = false;
  $('recent').hidden = !folders.length;
  const scan = $('scanState');
  const skippedLabel = skippedText(skipped);
  scan.dataset.state = warning ? 'error' : active ? 'scanning' : 'ready';
  const status = [
    active ? progress(folders) : !folders.length ? tr('waiting') :
      data.preferences.watch ? tr('watching') : tr('watchOff'),
    skippedLabel && tr('syncedN') + count('items', synced) + ' (' + skippedLabel + ')',
    ...Array.from(failures, ([reason, n]) => count('rootCount', n) + ' · ' + reason)
  ].filter(Boolean).join(' · ');
  if (scan.textContent !== status) scan.textContent = status;
  scan.title = status;
  $('total').textContent = folders.reduce((sum, f) => sum + f.count, 0).toLocaleString(locale());
  $('inventory').textContent = count('rootCount', folders.length) + ' · ' + count('items', folders.reduce((n, f) => n + f.count, 0));
  $('manage').classList.toggle('busy', active);
  $('manage').classList.toggle('warning', warning);
  $('scanAll').disabled = active;
  for (const key of choices) $(key).checked = data.preferences[key];
  $('ruleCount').textContent = count('ruleCount', data.preferences.ignore.length);
  if (!editingRules && rules.value !== data.preferences.ignore.join('\n')) rules.value = data.preferences.ignore.join('\n');
  const finished = !active && previous?.folders.some(working);
  const annotated = previous && previous.annotations !== data.annotations;
  if (moved || changed || finished || annotated) {
    return reload(!folders.length, {
      tree: moved || pathsChanged || data.tree_version !== previous.tree_version,
      moved,
      updates: !annotated && changed ? data.updates : null,
      active, finished, annotated, firstPage: previous ? null : firstPage
    });
  }
}

function schedule() {
  if (stopped || !current) return;
  clearTimeout(poll);
  const active = current.folders.some(working);
  // During a fresh import the first batch may arrive just after the
  // initial empty page. Limit fast polls to the first second of discovery.
  const awaitingFirst = active && current.folders.every(f => !f.count) &&
    current.folders.some(f => f.state === 'scanning' && f.timing?.elapsed_ms < 1000);
  poll = setTimeout(check, awaitingFirst ? 75 : active ? 300 : dialog.open ? 1800 : 3500);
}

export function refreshFolders() {
  clearTimeout(poll);
  return check(true);
}

async function check(moved = false) {
  if (busy || stopped) return;
  const ticket = ++generation;
  try {
    const data = await call();
    if (ticket !== generation) return;
    if ($('manage').title) {
      // Retry the tree, previews and gallery even if the index is unchanged.
      current = undefined;
      $('manage').title = '';
      message();
    }
    await render(data, moved);
  } catch {
    if (ticket !== generation) return;
    if (!current) {
      reload(false);
      clearTimeout(poll);
      poll = setTimeout(check, 3500);
    }
    $('scanState').textContent = tr('retrying');
    $('scanState').dataset.state = 'error';
    $('manage').title = tr('lost');
    message(tr('reopen'));
  } finally {
    schedule();
  }
}

async function change(action) {
  if (busy || stopped) return;
  busy = true;
  generation++;
  clearTimeout(poll);
  const updatingRules = !!action.preferences?.ignore;
  const buttons = [$('language'), $('saveRules'), $('defaultRules'), rules, $('firstFolder'), $('addFolder'), $('pathForm').querySelector('button'), ...choices.map($)];
  for (const el of buttons) el.disabled = true;
  message(action.action === 'pick' ? tr('pickHelp') : '');
  try {
    const data = await call(action);
    if (action.action === 'quit') {
      stopped = true;
      dialog.close();
      document.body.replaceChildren(node('p', 'stopped', tr('quitting')));
      return;
    }
    if (action.action === 'pick') {
      const errors = [];
      for (const path of data.paths || []) {
        try { render(await call({ action: 'add', path })); }
        catch (error) { errors.push(path + ' · ' + error.message); }
      }
      message(errors.join('\n'));
      if (errors.length && !dialog.open) dialog.showModal();
    } else {
      if (updatingRules) {
        editingRules = false;
        $('ruleMessage').classList.remove('error');
        $('ruleMessage').textContent = data.folders.length ? tr('rulesUpdating') : tr('savedRules');
      }
      render(data);
      if (action.action === 'add') $('folderPath').value = '';
    }
  } catch (error) {
    const reason = error instanceof TypeError ? tr('reopen') : error.message;
    if (updatingRules) {
      $('ruleMessage').classList.add('error');
      $('ruleMessage').textContent = reason;
    } else message(reason);
    for (const key of choices) $(key).checked = current.preferences[key];
    $('language').value = current.preferences.language;
  } finally {
    busy = false;
    for (const el of buttons) el.disabled = false;
    $('saveRules').disabled = !editingRules;
    schedule();
  }
}

function manual(show) {
  $('pathForm').hidden = !show;
  $('manual').setAttribute('aria-expanded', show);
  if (show) $('folderPath').focus();
}

export function initFolders(onChange) {
  reload = onChange;
  $('manage').onclick = () => {
    message();
    dialog.showModal();
    check();
  };
  $('closeManager').onclick = () => dialog.close();
  $('cancelAction').onclick = () => confirmation.close();
  $('quickAdd').onclick = () => { dialog.showModal(); change({ action: 'pick' }); };
  $('background').onclick = async () => {
    try {
      await call({ action: 'background' });
      document.querySelector('video')?.pause();
      dialog.close();
    } catch (error) {
      message(error.message);
    }
  };
  $('firstFolder').onclick = $('addFolder').onclick = () => change({ action: 'pick' });
  $('firstPath').onclick = () => { dialog.showModal(); manual(true); };
  $('manual').onclick = () => manual($('pathForm').hidden);
  $('pathForm').onsubmit = e => {
    e.preventDefault();
    change({ action: 'add', path: $('folderPath').value });
  };
  $('language').onchange = () => change({ action: 'preferences', preferences: {
    startup: current.preferences.startup, watch: current.preferences.watch, language: $('language').value
  } });
  rules.oninput = editRules;
  $('defaultRules').onclick = () => {
    rules.value = current.defaults.join('\n');
    editRules();
    rules.focus();
  };
  $('saveRules').onclick = () => {
    const ignore = [...new Set(rules.value.split('\n').map(line => line.trim()).filter(Boolean))];
    change({ action: 'preferences', preferences: { ...current.preferences, ignore } });
  };
  $('scanAll').onclick = () => change({ action: 'scanAll' });
  $('quit').onclick = () => confirmAction(tr('quitTitle'), tr('quitHelp'), tr('quit'), () => change({ action: 'quit' }));
  for (const key of choices) $(key).onchange = () => change({
    action: 'preferences', preferences: Object.fromEntries(choices.map(k => [k, $(k).checked]))
  });
  check();
}
