import { $, request, node, setActive, tile, bytes, clearTiles, saveBlob } from './view.js';

const marks = new Map();
let mode = 'exact';
let report;
let shown;

function updateMarks() {
  $('marked').textContent = marks.size;
  $('export').disabled = !report || !marks.size;
  $('unmark').hidden = !marks.size;
}

function comparison(path) {
  const item = { ...report.members[path], path };
  const card = node('div', 'candidate');
  const label = node('label', 'mark');
  const check = node('input');
  check.type = 'checkbox';
  check.setAttribute('aria-label', '标记 ' + path);
  check.checked = marks.has(path);
  check.onchange = () => {
    if (check.checked) {
      marks.set(path, { ...item, match: mode, threshold: mode === 'similar' ? report.threshold : undefined });
    } else {
      marks.delete(path);
    }
    updateMarks();
  };
  label.append(check, '标记清理');
  const details = node('div', 'candidateInfo');
  details.append(node('strong', '', path), node('small', '', bytes(item.size) + ' · ' + item.sha256.slice(0, 12)));
  card.append(tile(item), details, label);
  return card;
}

function addGroups() {
  const groups = report[mode];
  const end = Math.min(shown + 10, groups.length);
  for (; shown < end; shown++) {
    const { paths, redundant_bytes } = groups[shown];
    const group = node('section', 'group');
    const title = node('h2', '', '第 ' + (shown + 1) + ' 组');
    title.append(node('span', '', paths.length + ' 项' + (redundant_bytes ? ' · 冗余 ' + bytes(redundant_bytes) : '')));
    const grid = node('div', 'grid');
    const more = node('button', 'more', '展开更多组内素材');
    const expand = () => {
      const start = grid.childElementCount;
      grid.append(...paths.slice(start, start + 24).map(comparison));
      more.hidden = grid.childElementCount === paths.length;
    };
    more.onclick = expand;
    expand();
    group.append(title, grid, more);
    $('groups').append(group);
  }
  $('moreGroups').hidden = shown === groups.length;
}

function display(next) {
  mode = next;
  setActive($('modes'), $(mode));
  $('thresholdBox').hidden = mode !== 'similar';
  if (!report) return;
  clearTiles($('groups'));
  shown = 0;
  $('notice').textContent = (mode === 'exact' ? '每组文件的 SHA-256 相同。' :
    '相似组由相邻的近似画面连接而成，首尾文件可能差异较大。') +
    '标记仅在本次运行中保留，导出清单不会移动或删除文件。';
  $('status').textContent = report[mode].length ? '' : '没有符合条件的重复组。';
  addGroups();
}

export function invalidateGroups(path) {
  marks.delete(path);
  report = null;
  clearTiles($('groups'));
  $('moreGroups').hidden = true;
  updateMarks();
}

export async function loadGroups(signal) {
  report = null;
  clearTiles($('groups'));
  $('moreGroups').hidden = true;
  $('notice').textContent = $('savings').textContent = '';
  $('status').textContent = '正在比对文件指纹…';
  updateMarks();
  try {
    const next = await request('/api/duplicates?threshold=' + encodeURIComponent($('threshold').value), { signal });
    if (signal.aborted) return;
    report = next;
    for (const [path, mark] of marks) {
      if (report.members[path]?.sha256 !== mark.sha256) marks.delete(path);
    }
    $('exact').textContent = '完全相同 ' + report.exact.length;
    $('similar').textContent = '视觉相似 ' + report.similar.length;
    $('savings').textContent = '精确副本冗余 ' + bytes(report.redundant_bytes);
    updateMarks();
    display(mode);
  } catch (error) {
    if (!signal.aborted) $('status').textContent = error.message;
  }
}

$('exact').onclick = () => display('exact');
$('similar').onclick = () => display('similar');
$('moreGroups').onclick = addGroups;
$('unmark').onclick = () => {
  marks.clear();
  for (const el of document.querySelectorAll('.mark input')) el.checked = false;
  updateMarks();
};
$('export').onclick = () => {
  const list = { action: 'review-only', files: [...marks.values()] };
  const blob = new Blob([JSON.stringify(list, null, 2)], { type: 'application/json' });
  saveBlob(blob, 'media-vault-review.json');
};
