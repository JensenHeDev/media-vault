import { $ } from './view.js';

const wall = $('wall');
const screen = $('screenMetrics');
const summary = $('scanMetrics');
const details = $('screenDetails');
let origin;
let fromAdd = false;
let gridMS;
let previewMS;
let measuring = false;

function duration(ms) {
  if (ms < 1) return '<1 ms';
  if (ms < 1000) return Math.round(ms) + ' ms';
  if (ms < 60000) return (ms / 1000).toFixed(2) + ' 秒';
  return Math.floor(ms / 60000) + ' 分 ' + Math.floor(ms / 1000) % 60 + ' 秒';
}

function speed(rate) {
  if (rate > 0 && rate < 0.01) return '<0.01 项/秒';
  return rate.toLocaleString('zh-CN', { maximumFractionDigits: rate < 10 ? 2 : 0 }) + ' 项/秒';
}

function show(el, text) {
  if (el.textContent !== text) {
    el.textContent = text;
    el.setAttribute('aria-label', text);
  }
  el.hidden = !text;
}

function showScreen() {
  const grid = gridMS == null ? '' : '首屏 ' + duration(gridMS);
  const preview = previewMS == null ? '' : '首张预览 ' + duration(previewMS);
  show(screen, grid);
  const text = [grid, preview].filter(Boolean).join(' · ');
  show(details, text && (fromAdd ? '首次添加后 · ' : '本次启动 · ') + text);
  screen.title = details.textContent;
}

// Wait for a paint opportunity after the gallery layout. A navigation shell,
// hidden window, empty result, off-screen prefetch or failed image cannot win.
function visibleTile(requireImage) {
  if (document.hidden || $('gallery').hidden || document.querySelector('dialog[open]')) return false;
  const scroll = $('scroll').getBoundingClientRect();
  const toolbar = $('gallery').querySelector('.toolbar').getBoundingClientRect();
  const top = Math.max(scroll.top, toolbar.bottom);
  for (const tile of wall.children) {
    const rect = tile.getBoundingClientRect();
    if (rect.top >= scroll.bottom) break;
    if (!rect.width || !rect.height || rect.bottom <= top || rect.left >= scroll.right || rect.right <= scroll.left) continue;
    if (!requireImage) return true;
    const img = tile.querySelector('img');
    if (img?.complete && img.naturalWidth && img.hasAttribute('src')) return true;
  }
  return false;
}

export function measureScreen() {
  if (origin == null || measuring || previewMS != null || !wall.childElementCount) return;
  measuring = true;
  requestAnimationFrame(() => {
    const grid = visibleTile(false);
    const image = grid && visibleTile(true);
    requestAnimationFrame(() => {
      measuring = false;
      if (origin == null || !visibleTile(false)) return;
      if (!grid) { measureScreen(); return; }
      const elapsed = performance.now() - origin;
      if (elapsed < 0) return;
      gridMS ??= elapsed;
      if (image && visibleTile(true)) previewMS = elapsed;
      showScreen();
      // A load can arrive between these frames while measuring is true.
      if (previewMS == null && visibleTile(true)) measureScreen();
    });
  });
}
wall.addEventListener('load', measureScreen, true);
document.addEventListener('visibilitychange', measureScreen);
document.addEventListener('close', measureScreen, true);

export function folderTiming(f) {
  const t = f.timing;
  if (!t || f.state === 'queued') return '';
  if (f.state === 'error' || f.state === 'offline') return '本次中止 · ' + duration(t.elapsed_ms);
  const parts = ['扫描 ' + duration(t.elapsed_ms), '平均 ' + speed(t.rate)];
  if (t.first_batch_ms) parts.push('首批 ' + duration(t.first_batch_ms));
  if (t.discovery_ms != null) {
    parts.push('发现 ' + duration(t.discovery_ms) + '（' + speed(t.discovery_rate) + '）');
    if (f.total) parts.push('补全 ' + duration(Math.max(0, t.elapsed_ms - t.discovery_ms)));
  }
  return parts.join(' · ');
}

export function updateTimings(data, addStart) {
  if (!data.folders.length) {
    origin = gridMS = previewMS = undefined;
    showScreen();
  } else if (origin == null) {
    // Compare against WebView2's epoch once, then use its monotonic clock.
    // Time spent on an empty welcome screen does not count as loading.
    fromAdd = addStart != null;
    origin = addStart ?? (data.launch_ms ? data.launch_ms - performance.timeOrigin : 0);
  }
  const measured = data.folders.filter(f => f.timing && ['scanning', 'enriching', 'ready'].includes(f.state));
  const active = measured.filter(f => f.state !== 'ready');
  const latest = measured.reduce((last, f) => (!last || f.timing.finished_ms > last.timing.finished_ms) ? f : last, null);
  const focus = active[0] || latest;
  if (!focus || active.length > 1) {
    show(summary, active.length > 1 ? active.length + ' 个目录扫描中' : '');
    summary.title = '';
    return;
  }
  const label = data.folders.length === 1 ? '扫描' : active.length ? '当前目录扫描' : '最近单库扫描';
  show(summary, label + ' ' + duration(focus.timing.elapsed_ms) + ' · ' + speed(focus.timing.rate));
  summary.title = folderTiming(focus);
}
