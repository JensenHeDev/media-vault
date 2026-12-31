import { tr, count } from './i18n.js';
import { $, node, bytes, duration, mediaLabel, url, previewFailed, request } from './view.js';

export function readablePath(path) {
  return path.replace(/[\u061c\u200e\u200f\u202a-\u202e\u2066-\u2069]/gu,
    c => '[U+' + c.codePointAt(0).toString(16).toUpperCase().padStart(4, '0') + ']');
}
export const directory = v => v.path.slice(0, v.path.lastIndexOf('/'));
export const shortDirectory = v => {
  const parts = directory(v).split('/');
  return readablePath(parts.length > 3 ? '…/' + parts.slice(-2).join('/') : parts.join('/'));
};
export const name = v => readablePath(v.path.split('/').pop());
export const label = v => readablePath(v.full_path || v.path);
export function meta(v) {
  return [v.kind === 'video' ? duration(v.duration_ms) : tr('singleImage'),
    v.width && v.height && v.width + ' × ' + v.height, bytes(v.size),
    v.rating && count('stars', v.rating), v.tags?.join(' · ')].filter(Boolean).join(' · ');
}
export function choices(select, options, previous = '') {
  select.replaceChildren(...options.map(([key, text]) => {
    const option = node('option', '', text);
    option.value = key;
    return option;
  }));
  select.value = options.some(([k]) => k === previous) ? previous : '';
}
export function dirs(select, list, previous) {
  choices(select, [['', tr('allDirs')], ...[...new Set(list.map(directory))].sort().map(p => [p, readablePath(p)])], previous);
}

// Each dialog has its own scroll container. Release distant images and
// cancel in-flight reads before a destructive operation acquires handles.
const observer = new IntersectionObserver(entries => {
  for (const { target, isIntersecting } of entries) {
    if (!target.isConnected || !target.dataset.source) continue;
    if (isIntersecting) target.src = target.dataset.source;
    else target.removeAttribute('src');
  }
}, { rootMargin: '180px' });
export function clearVisuals(box) {
  for (const img of box.querySelectorAll('img')) {
    observer.unobserve(img);
    img.onerror = null;
    delete img.dataset.source;
    img.removeAttribute('src');
  }
  box.replaceChildren();
}
export function thumb(v, open) {
  const b = node('button', 'thumb');
  b.setAttribute('aria-label', tr('previewPrefix') + mediaLabel(v));
  b.title = mediaLabel(v);
  const img = node('img');
  img.alt = '';
  img.decoding = 'async';
  img.dataset.source = url('preview', v);
  img.onerror = () => {
    if (!img.hasAttribute('src')) return;
    observer.unobserve(img);
    previewFailed(img, v.kind === 'video' ? tr('noPoster') : tr('thumbFailed'));
  };
  b.append(img);
  if (v.kind === 'video') b.append(node('span', 'clip', '▶ ' + duration(v.duration_ms)));
  b.onclick = open || (() => view([v]));
  observer.observe(img);
  return b;
}
export function pages(box, list, append, limit = 48) {
  clearVisuals(box);
  let count = 0;
  const more = node('button', 'visualMore');
  function next() {
    const end = Math.min(count + limit, list.length);
    for (; count < end; count++) box.append(append(list[count], count));
    if (count < list.length) {
      more.textContent = tr('moreN') + count + ' / ' + list.length;
      box.append(more);
    }
  }
  more.onclick = () => { more.remove(); next(); };
  next();
}
const viewer = $('viewer');
const stage = $('viewStage');
let seq = 0;
function stop() {
  seq++;
  const clip = stage.querySelector('video');
  if (clip) {
    clip.onerror = null;
    clip.pause();
    clip.removeAttribute('src');
    clip.load();
  }
  clearVisuals(stage);
  $('viewActions').replaceChildren();
}
viewer.onclose = () => {
  if (viewer.open) return;
  stop();
  viewer.onkeydown = $('prevView').onclick = $('nextView').onclick = null;
};
export function closeView() {
  if (viewer.open) { stop(); viewer.close(); }
}
$('closeView').onclick = closeView;

export function view(list, at = 0, actions) {
  if (!list.length) return;
  const show = i => {
    if (!list[i]) return;
    stop();
    const id = seq;
    const v = list[at = i];
    const video = v.kind === 'video';
    $('viewTitle').textContent = name(v);
    $('viewIndex').textContent = (i + 1) + ' / ' + list.length;
    $('prevView').disabled = i === 0;
    $('nextView').disabled = i + 1 >= list.length;
    const details = item => $('viewMeta').replaceChildren(node('strong', '', name(item)), node('p', '', meta(item)));
    details(v);
    if (v.id) request(url('info', v)).then(data => {
      if (seq === id) { Object.assign(v, data); details(v); }
    }).catch(() => {});
    stage.classList.remove('actual');
    const media = node(video ? 'video' : 'img');
    if (video) {
      media.controls = true;
      media.preload = 'metadata';
      media.poster = url('preview', v);
    } else {
      media.alt = name(v);
      media.title = tr('actualSize');
      media.onclick = () => stage.classList.toggle('actual');
    }
    media.onerror = async () => {
      if (id !== seq) return;
      const res = await fetch(url('media', v), { method: 'HEAD' }).catch(() => null);
      if (id !== seq) return;
      const why = { 404: tr('recordGone'), 409: tr('checkFailed'), 415: tr('unsupported') };
      previewFailed(media, why[res?.status] || (video ? tr('codec') : tr('imageFailed')));
    };
    media.src = url('media', v);
    stage.append(media);
    actions?.($('viewActions'), v, i);
  };
  $('prevView').onclick = () => show(at - 1);
  $('nextView').onclick = () => show(at + 1);
  viewer.onkeydown = e => {
    if (e.target.tagName === 'VIDEO' || e.altKey || e.ctrlKey) return;
    if (e.key === 'ArrowLeft' || e.key === 'ArrowRight') {
      e.preventDefault();
      show(at + (e.key === 'ArrowRight' ? 1 : -1));
    }
  };
  show(at);
  if (!viewer.open) viewer.showModal();
}

// An unavailable original must never be presented as the stored file.
export async function compareOriginal(row, button) {
  button.disabled = true;
  try {
    const current = await request('/api/asset?' + new URLSearchParams({ path: row.path }));
    if (!button.isConnected) return;
    view([row, current], 0, (bar, v) => bar.append(node('strong', '', v.id ? tr('trashed') : tr('replacement'))));
    button.disabled = false;
  } catch { button.textContent = tr('noOriginalIndex'); }
}
