import { $, node, icon, bytes, closeInspector, deleteSelection, releaseVideo } from './view.js';

const confirm = $('deleteDialog');
const recent = $('trashDialog');
const notice = $('moveNotice');
let timer;
let busy = false;
let ticket = 0;
let changed;

async function move(route, body) {
  let response;
  try {
    response = await fetch('/api/' + route, {
      method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body)
    });
    if (response.ok) return await response.json();
    const message = (await response.text()).trim();
    throw Object.assign(new Error(message || '操作未完成，请重试。'), { status: response.status });
  } catch (error) {
    if (error.status) throw error;
    throw new Error('未收到操作结果。请刷新素材库并查看「最近删除」，确认文件状态。');
  }
}

function message(text, row) {
  clearTimeout(timer);
  $('moveResult').textContent = text;
  $('undoDelete').hidden = !row;
  $('undoDelete').onclick = row ? () => restore(row) : null;
  notice.hidden = false;
  timer = setTimeout(() => {
    if (!notice.contains(document.activeElement)) notice.hidden = true;
  }, 10000);
}

// Render directional controls explicitly so they cannot disguise the
// filename extension or the order of folders in a confirmation.
function readablePath(path) {
  return path.replace(/[\u061c\u200e\u200f\u202a-\u202e\u2066-\u2069]/gu,
    c => '[U+' + c.codePointAt(0).toString(16).toUpperCase().padStart(4, '0') + ']');
}

function ask(item) {
  const accept = $('confirmDelete');
  const cancel = $('cancelDelete');
  $('deletePath').textContent = readablePath(item.full_path) + ' · ' + bytes(item.size);
  $('deleteError').textContent = '';
  accept.onclick = async () => {
    if (busy) return;
    if (item !== deleteSelection()) {
      $('deleteError').textContent = '素材状态已变化，请取消后重新打开。';
      cancel.focus();
      return;
    }
    busy = cancel.disabled = accept.disabled = true;
    $('deleteError').textContent = '正在核对原文件，请稍候…';
    const resume = releaseVideo();
    let row;
    try {
      row = await move('trash', {
        path: item.path, sha256: item.sha256, size: item.size, mtime_ns: item.mtime_ns
      });
    } catch (error) {
      resume();
      $('deleteError').textContent = error.message;
      if (!error.status || error.status === 503) await changed(item.path, false);
    } finally {
      busy = cancel.disabled = accept.disabled = false;
    }
    if (!row) {
      cancel.focus();
      return;
    }
    const tiles = [...document.querySelectorAll('.tile')].filter(el => el.offsetWidth);
    const index = tiles.findIndex(el => el.dataset.path === item.path);
    const next = tiles[index + 1] || tiles[index - 1];
    confirm.close();
    closeInspector();
    message('已移到最近删除', row);
    await changed(row.path, true);
    if (document.activeElement === document.body && !document.querySelector('dialog[open]')) {
      (next?.isConnected && next.offsetWidth ? next : $('refresh')).focus({ preventScroll: true });
    }
  };
  confirm.showModal();
  cancel.focus();
}

function renderRows(rows) {
  $('trashList').replaceChildren(...rows.map(row => {
    const card = node('div', 'trashRow');
    const info = node('div', 'folderInfo');
    const path = readablePath(row.path);
    const name = path.split('/').pop();
    info.append(node('strong', '', name), node('p', 'path', path),
      node('span', '', new Date(row.deleted_ms).toLocaleString() + ' · ' + bytes(row.size)));
    if (row.pending) {
      info.append(node('span', 'conflict', '操作中断，请检查原文件和 .media-vault-trash/' + row.id + '.mvtrash 后重扫目录。'));
      card.append(info, node('span', 'explain', '待核对'));
      return card;
    }
    const button = node('button', 'link', '恢复');
    button.prepend(icon('undo'));
    button.setAttribute('aria-label', '恢复 ' + path);
    button.onclick = () => restore(row, card);
    card.append(info, button);
    return card;
  }));
  $('trashMessage').textContent = rows.length ? '' : '最近删除为空。';
}

async function showRecent() {
  if (busy) return;
  notice.hidden = true;
  $('trashList').replaceChildren();
  $('trashMessage').textContent = '正在读取…';
  recent.showModal();
  const id = ++ticket;
  try {
    const response = await fetch('/api/trash');
    if (!response.ok) throw new Error();
    const rows = await response.json();
    if (recent.open && id === ticket) renderRows(rows);
  } catch {
    if (id === ticket) $('trashMessage').textContent = '无法读取删除记录，请关闭后重试。';
  }
}

async function restore(row, card) {
  if (busy) return;
  busy = true;
  const status = card ? $('trashMessage') : $('moveResult');
  clearTimeout(timer);
  status.textContent = '正在核对并恢复文件…';
  const buttons = [...$('trashList').querySelectorAll('button'), $('closeTrash'), $('undoDelete'), $('dismissMove')];
  for (const button of buttons) button.disabled = true;
  let restored;
  try {
    restored = await move('restore', { folder: row.folder, id: row.id });
  } catch (error) {
    status.textContent = error.message;
    if (card) status.scrollIntoView({ block: 'center' });
    if (!error.status || error.status === 503) await changed(row.path, false);
  } finally {
    busy = false;
    for (const button of buttons) button.disabled = false;
  }
  if (!restored) return;
  if (card) {
    const next = card.nextElementSibling || card.previousElementSibling;
    card.remove();
    status.textContent = next ? '已恢复到原路径。' : '已恢复到原路径。最近删除为空。';
    (next?.querySelector('button') || $('closeTrash')).focus();
  } else message('已恢复到原路径');
  await changed(restored.path, false);
}

export function initTrash(onChange) {
  changed = onChange;
  $('deleteAsset').onclick = () => {
    if (busy) return;
    const item = deleteSelection();
    if (item) ask(item);
  };
  $('cancelDelete').onclick = () => confirm.close();
  $('recent').onclick = showRecent;
  $('closeTrash').onclick = () => recent.close();
  $('dismissMove').onclick = () => { notice.hidden = true; };
  for (const dialog of [recent, confirm]) {
    dialog.oncancel = e => { if (busy) e.preventDefault(); };
  }
  document.addEventListener('keydown', e => {
    if (e.key !== 'Delete' || e.repeat || e.ctrlKey || e.altKey || e.metaKey || e.shiftKey ||
        document.querySelector('dialog[open]') || e.target.closest('input,select,textarea,video,[contenteditable]')) return;
    if (!$('drawer').contains(e.target) && !e.target.closest('.tile.selected')) return;
    e.preventDefault();
    $('deleteAsset').click();
  });
}
