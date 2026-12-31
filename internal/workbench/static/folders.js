import { $, node, icon } from './view.js';

import { setSources } from './tree.js';
import { folderTiming, updateTimings } from './timing.js';

const dialog = $('manager');
const confirmation = $('confirmAction');
const choices = ['startup', 'watch'];
const states = { ready: '已同步', offline: '离线，保留上次索引', error: '扫描失败，请重试', scanning: '正在建立索引', enriching: '后台补全中', queued: '等待扫描' };
const problems = {
  root_missing: '根目录不存在或设备已断开', root_denied: '无权读取根目录',
  move_pending: '删除或恢复中断，请检查原路径与回收目录后重扫',
  root_unavailable: '根目录不可用', index_denied: '无权访问索引，请检查应用数据目录'
};
const reasons = {
  denied_dirs: '个无权限目录', denied_files: '个无权限文件',
  busy_dirs: '个被占用的目录', busy_files: '个被占用的文件'
};
function skippedText(report) {
  const parts = [];
  for (const [key, label] of Object.entries(reasons)) {
    if (report[key]) parts.push(report[key].toLocaleString() + ' ' + label);
  }
  return parts.length ? '跳过 ' + parts.join('、') : '';
}

const working = f => ['queued', 'scanning', 'enriching'].includes(f.state);
function progress(folders) {
  const active = folders.filter(working);
  const sum = key => active.reduce((n, f) => n + (f.state === 'queued' ? 0 : f[key] || 0), 0).toLocaleString();
  if (active.every(f => f.state === 'queued')) return '等待扫描';
  const indexing = active.some(f => f.state === 'scanning');
  const parts = [indexing ? '正在建立索引' : '', '已发现 ' + sum('discovered') + ' 项'];
  if (active.some(f => f.state === 'enriching' && f.total > 0)) {
    parts.push('后台生成封面与元数据 ' + sum('completed') + '/' + sum('total'));
  }
  return parts.filter(Boolean).join(' · ');
}

function describeFolder(row, f) {
  const info = row.querySelector('.folderInfo');
  const skipped = f.state === 'ready' && f.skipped;
  const note = skipped ? '（' + skippedText(skipped) + '）' : '';
  const reason = problems[f.problem] || states[f.state];
  info.querySelector('span').textContent = f.state === 'ready'
    ? '已同步 ' + (f.count - (skipped?.retained || 0)).toLocaleString() + ' 项' + note
    : working(f) ? progress([f]) : reason + ' · ' + (f.problem ? '保留索引 ' : '') + f.count.toLocaleString() + ' 项';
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
    const reason = w.reason === 'file_busy' ? '被占用' : '无读取权限';
    list.append(node('li', '', w.path + (w.directory ? '/' : '') + ' · ' + reason));
  }
  let label = total > skipped.warnings.length ? '查看前 ' + skipped.warnings.length + ' 条跳过记录' : '查看跳过记录';
  if (skipped.retained) label += ' · 另保留 ' + skipped.retained.toLocaleString() + ' 项旧索引';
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
  if (!res.ok) throw new Error((await res.text()).trim() || '操作失败，请重试。');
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
  const scan = node('button', 'link', '扫描');
  scan.setAttribute('aria-label', '扫描 ' + f.path);
  scan.onclick = () => change({ action: 'scan', path: f.path });
  const remove = node('button', 'link remove', '移除');
  remove.setAttribute('aria-label', '移除 ' + f.path);
  remove.onclick = () => confirmAction('移除这个媒体目录？',
    f.path + ' 将从素材库中隐藏。原文件和本机标注会保留。', '移除', () => change({ action: 'remove', path: f.path }));
  row.append(icon('folder'), info, scan, remove);
  return row;
}

function render({ first_page: firstPage, ...data }, moved = false) {
  const previous = current;
  current = data;
  const folders = data.folders;
  if (!data.defaults) return reload(false);
  updateTimings(data, data.addStart);
  const changed = !previous || data.version !== previous.version;
  const pathsChanged = !previous || previous.folders.length !== folders.length ||
    folders.some((f, i) => f.path !== previous.folders[i].path);
  if (pathsChanged) {
    $('folderList').replaceChildren(...folders.map(folderRow));
    if (!folders.length) $('folderList').append(node('p', 'explain', '还没有添加媒体目录。'));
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
      const reason = problems[f.problem] || states[f.state];
      failures.set(reason, (failures.get(reason) || 0) + 1);
    }
    if (!changed && !scanning && row.dataset.state === f.state && Number(row.dataset.count) === f.count &&
        previous.folders[i].timing?.finished_ms === f.timing?.finished_ms &&
        previous.folders[i].problem === f.problem && JSON.stringify(previous.folders[i].skipped) === JSON.stringify(f.skipped)) return;
    row.dataset.state = f.state;
    row.dataset.count = f.count;
    describeFolder(row, f);
    const button = row.querySelector('button');
    button.disabled = scanning;
    button.textContent = ['error', 'offline'].includes(f.state) ? '重试' : '扫描';
  });
  setSources(folders);
  $('manage').hidden = $('quickAdd').hidden = false;
  $('recent').hidden = !folders.length;
  const scan = $('scanState');
  const skippedLabel = skippedText(skipped);
  scan.dataset.state = warning ? 'error' : active ? 'scanning' : 'ready';
  const status = [
    active ? progress(folders) : !folders.length ? '等待添加目录' :
      data.preferences.watch ? '监控中' : '监控已关闭',
    skippedLabel && '已同步 ' + synced.toLocaleString() + ' 项（' + skippedLabel + '）',
    ...Array.from(failures, ([reason, count]) => count + ' 个目录' + ' · ' + reason)
  ].filter(Boolean).join(' · ');
  if (scan.textContent !== status) scan.textContent = status;
  scan.title = status;
  $('total').textContent = folders.reduce((sum, f) => sum + f.count, 0).toLocaleString();
  $('inventory').textContent = folders.length + ' 个目录 · ' + $('total').textContent + ' 项';
  $('manage').classList.toggle('busy', active);
  $('manage').classList.toggle('warning', warning);
  $('scanAll').disabled = active;
  for (const key of choices) $(key).checked = data.preferences[key];
  $('ruleCount').textContent = data.preferences.ignore.length + ' 条';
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
    $('scanState').textContent = '连接中断，正在重试…';
    $('scanState').dataset.state = 'error';
    $('manage').title = '连接中断，请重新打开程序';
    message('无法连接本机媒体库，请重新打开程序。');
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
  const buttons = [$('saveRules'), $('defaultRules'), rules, $('firstFolder'), $('addFolder'), $('pathForm').querySelector('button'), ...choices.map($)];
  for (const el of buttons) el.disabled = true;
  message(action.action === 'pick' ? '请在 Windows 窗口中选择文件夹，可按 Ctrl 多选。' : '');
  try {
    const data = await call(action);
    if (action.action === 'quit') {
      stopped = true;
      dialog.close();
      document.body.replaceChildren(node('p', 'stopped', '正在退出媒体库…'));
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
        $('ruleMessage').textContent = data.folders.length ? '规则已保存，正在更新媒体库。' : '规则已保存。';
      }
      render(data);
      if (action.action === 'add') $('folderPath').value = '';
    }
  } catch (error) {
    const reason = error instanceof TypeError ? '无法连接本机媒体库，请重新打开程序。' : error.message;
    if (updatingRules) {
      $('ruleMessage').classList.add('error');
      $('ruleMessage').textContent = reason;
    } else message(reason);
    for (const key of choices) $(key).checked = current.preferences[key];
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
  $('quit').onclick = () => confirmAction('退出媒体库？', '将停止扫描和目录监控。下次双击程序时会恢复已添加的目录。', '退出程序', () => change({ action: 'quit' }));
  for (const key of choices) $(key).onchange = () => change({
    action: 'preferences', preferences: Object.fromEntries(choices.map(k => [k, $(k).checked]))
  });
  check();
}
