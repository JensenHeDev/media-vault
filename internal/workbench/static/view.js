import { warning, tr, locale, onLanguageChange, count } from './i18n.js';
export const $ = id => document.getElementById(id);
export function node(tag, cls = '', text = '') {
  const el = document.createElement(tag);
  el.className = cls;
  if (typeof text === 'function') {
    el.textContent = text();
    el.localizeText = text;
  } else el.textContent = text;
  return el;
}
export function icon(name) {
  const svg = document.createElementNS('http://www.w3.org/2000/svg', 'svg');
  const use = document.createElementNS(svg.namespaceURI, 'use');
  svg.setAttribute('aria-hidden', 'true');
  use.setAttribute('href', '#' + name);
  svg.append(use);
  return svg;
}
export function setActive(group, active) {
  for (const button of group.children) button.setAttribute('aria-pressed', button === active);
}
export async function request(url, options) {
  const result = await fetch(url, options);
  if (!result.ok) {
    const messages = {
      400: tr('badQuery'),
      404: tr('gone'),
      409: tr('replaced'),
      423: tr('checking'),
      422: tr('invalidTags')
    };
    throw Object.assign(new Error(messages[result.status] || tr('unreadable')), { status: result.status });
  }
  return result.json();
}
export function bytes(n) {
  if (n < 1024) return n + ' B';
  const i = Math.min(4, Math.floor(Math.log(n) / Math.log(1024)));
  return (n / 1024 ** i).toLocaleString(locale(), { minimumFractionDigits: 1, maximumFractionDigits: 1 }) + ' ' + ['B', 'KB', 'MB', 'GB', 'TB'][i];
}
export function duration(ms) {
  if (!ms) return tr('singleVideo');
  const sec = Math.floor(ms / 1000);
  return Math.floor(sec / 60) + ':' + String(sec % 60).padStart(2, '0');
}
function readableName(path) {
  return (path || '').split('/').pop().replace(/[\u061c\u200e\u200f\u202a-\u202e\u2066-\u2069]/gu,
    c => '[U+' + c.codePointAt(0).toString(16).toUpperCase().padStart(4, '0') + ']');
}
export function mediaLabel(item) {
  const info = [item.kind === 'video' ? duration(item.duration_ms) : tr('singleImage'),
    item.width && item.height && item.width + ' × ' + item.height,
    item.size != null && bytes(item.size)].filter(Boolean).join(' · ');
  return [readableName(item.path), info].filter(Boolean).join(' · ');
}
export function url(route, item) {
  if (item.id) return '/api/trash/' + route + '?' + new URLSearchParams({ folder: item.folder, id: item.id });
  const params = new URLSearchParams({ path: item.path, sha256: item.sha256 || '' });
  if (item.mtime_ns) {
    params.set('mtime', item.mtime_ns);
    params.set('size', item.size);
  }
  return '/api/' + route + '?' + params;
}
export function previewFailed(el, reason = tr('noPreview')) {
  const fallback = node('span', 'fallback', reason);
  fallback.prepend(icon('photo'));
  el.replaceWith(fallback);
}
// Native lazy loading delays the first decode but keeps images attached
// after scrolling away. Drop distant sources, including full-size WebP/AVIF.
const previews = new IntersectionObserver(entries => {
  for (const { target, isIntersecting } of entries) {
    if (!target.isConnected) continue;
    if (!isIntersecting) target.removeAttribute('src');
    else if (target.getAttribute('src') !== target.dataset.preview) target.src = target.dataset.preview;
  }
}, { root: $('scroll'), rootMargin: '600px 0px' });

export function clearTiles(container) {
  for (const img of container.querySelectorAll('img[data-preview]')) previews.unobserve(img);
  container.replaceChildren();
}

export function tile(item) {
  const button = node('button', 'tile');
  button.title = tileTitle(item);
  button.mediaItem = item;
  const pick = node('span', 'quickPick');
  pick.title = tr('quickPick');
  const peek = node('span', 'quickPeek', () => tr('preview'));
  button.append(pick, peek);
  button.dataset.stamp = item.mtime_ns || '';
  button.dataset.size = item.size;
  button.dataset.poster = !!item.poster;
  button.classList.toggle('waiting', !item.sha256);
  button.dataset.path = item.path;
  if (selection?.path === item.path && !drawer.hidden) button.classList.add('selected');
  button.setAttribute('aria-label', tr('viewPrefix') + mediaLabel(item));
  const video = item.kind === 'video';
  const ratio = item.width && item.height ? item.width / item.height : video ? 16/9 : 1;
  button.dataset.ratio = Math.max(0.45, Math.min(2.6, ratio));
  const image = node('img');
  image.alt = '';
  image.decoding = 'async';
  image.onerror = () => {
    if (!image.hasAttribute('src')) return;
    previews.unobserve(image);
    previewFailed(image, () => video ? tr('posterMissing') : tr('thumbMissing'));
  };
  if (video && !item.sha256) {
    button.append(node('span', 'fallback', () => tr('posterPending')));
  } else {
    image.dataset.preview = url('preview', item);
    previews.observe(image);
    button.append(image);
  }
  if (video) {
    const badge = node('span', 'video', () => duration(item.duration_ms));
    badge.prepend(icon('play'));
    button.append(badge);
  }
  updateRating(button, item.rating);
  button.dataset.digest = item.sha256;
  const caption = node('span', 'caption', item.path.split('/').pop());
  button.append(caption);
  button.onclick = () => inspect(item, button);
  return button;
}

function tileTitle(item) {
  const modified = item.mtime_ns && new Date(Number(BigInt(item.mtime_ns) / 1000000n)).toLocaleString(locale());
  return [mediaLabel(item), modified].filter(Boolean).join(' · ');
}

function discard(button) {
  const image = button.querySelector('img[data-preview]');
  if (image) previews.unobserve(image);
  button.remove();
}

export function removeTile(button) {
  discard(button);
}

// Preserve existing nodes, focus and decoded images across short commits.
// A pending image may already have a perfectly usable preview on screen.
export function reconcile(wall, items, partial = false) {
  const existing = new Map([...wall.children].map(b => [b.dataset.path, b]));
  const seen = new Set();
  for (const item of items) {
    if (seen.has(item.path)) continue;
    const b = existing.get(item.path);
    if (partial && !b) continue;
    existing.delete(item.path);
    const same = b && b.dataset.stamp === item.mtime_ns && Number(b.dataset.size) === item.size;
    const promoted = same && !b.dataset.digest && item.sha256 && item.kind === 'image' && b.querySelector('img');
    let next = b;
    if (promoted) {
      b.classList.remove('waiting');
      b.dataset.digest = item.sha256;
      b.querySelector('img').dataset.preview = url('preview', item);
      if (item.width && item.height) b.dataset.ratio = Math.max(0.45, Math.min(2.6, item.width / item.height));
      b.onclick = () => inspect(item, b);
    } else if (!same || b.dataset.digest !== item.sha256 || b.dataset.poster !== String(!!item.poster)) {
      next = tile(item);
      if (b) {
        b.before(next);
        discard(b);
      }
    }
    next.mediaItem = item;
    updateRating(next, item.rating);
    if (!partial && wall.children[seen.size] !== next) wall.insertBefore(next, wall.children[seen.size] || null);
    seen.add(item.path);
  }
  if (!partial) for (const b of existing.values()) discard(b);
}

export function updateRating(button, rating) {
  const score = button.querySelector('.score');
  if (Number(score?.textContent || 0) === (rating || 0)) return;
  score?.remove();
  if (rating) {
    const badge = node('span', 'score', rating);
    badge.prepend(icon('star'));
    button.append(badge);
  }
}

const drawer = $('drawer');
const detail = $('detail');
let loading;
let selection;
let trigger;
let dirty = false;
let saving = false;
let feedbackTimer;
let revision = 0;
function feedback(message) {
  clearTimeout(feedbackTimer);
  $('feedback').textContent = message;
  feedbackTimer = setTimeout(() => { $('feedback').textContent = ''; }, 4000);
}
export function saveBlob(blob, filename) {
  const link = node('a');
  link.download = filename;
  link.href = URL.createObjectURL(blob);
  link.click();
  setTimeout(() => URL.revokeObjectURL(link.href), 10000);
}
function copy(label, text) {
  const button = node('button', 'copy', label);
  button.prepend(icon('stack'));
  button.onclick = async () => {
    try {
      await navigator.clipboard.writeText(text);
      feedback(tr('copied'));
    } catch {
      feedback(tr('copyFailed'));
    }
  };
  return button;
}
function block(title, action) {
  const section = node('section', 'block');
  const heading = node('div', 'row');
  heading.append(node('h3', '', title));
  if (action) heading.append(action);
  section.append(heading);
  detail.append(section);
  return section;
}
function editor(item) {
  const box = block(() => tr('annotations'));
  const label = node('label', 'field', () => tr('tagsLabel'));
  const tags = node('textarea');
  tags.rows = 2;
  tags.oninput = () => { dirty = true; };
  tags.placeholder = tr('newTags');
  tags.value = item.tags.join('\n');
  label.append(tags);
  const actions = node('div', 'row');
  const stars = node('div', 'stars');
  const save = node('button', 'primary', () => tr('save'));
  let rating = item.rating;
  let base = { tags: item.tags, rating };
  const conflict = node('p', 'conflict', () => tr('conflict'));
  const discard = node('button', 'link', () => tr('discard'));
  conflict.setAttribute('role', 'alert');
  conflict.hidden = true;
  discard.onclick = async () => {
    discard.disabled = true;
    try {
      const latest = await request(url('asset', item));
      if (tags.isConnected && !saving) apply(latest);
    } catch (error) {
      feedback(error.message);
    } finally {
      discard.disabled = false;
    }
  };
  conflict.append(discard);
  function apply(latest) {
    base = { tags: latest.tags, rating: latest.rating };
    tags.value = latest.tags.join('\n');
    rating = latest.rating;
    dirty = false;
    conflict.hidden = true;
    paint();
  }
  tags.addEventListener('sync', e => apply(e.detail));
  function paint() {
    tags.dataset.rating = rating;
    [...stars.children].forEach((button, i) => {
      button.classList.toggle('on', i < rating);
      button.setAttribute('aria-pressed', i + 1 === rating);
    });
  }
  for (let i = 1; i <= 5; i++) {
    const button = node('button', 'icon');
    button.append(icon('star'));
    button.title = count('starHelp', i);
    button.setAttribute('aria-label', button.title);
    button.onclick = () => {
      dirty = true;
      rating = i === rating ? 0 : i;
      paint();
    };
    stars.append(button);
  }
  paint();
  save.onclick = async () => {
    revision++;
    saving = true;
    save.disabled = true;
    tags.disabled = true;
    for (const button of stars.children) button.disabled = true;
    const values = tags.value.split('\n').map(t => t.trim()).filter(Boolean);
    const update = { path: item.path, sha256: item.sha256, tags: values, rating, base };
    try {
      const result = await request('/api/asset', {
        method: 'PATCH', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(update)
      });
      if (!tags.isConnected) return;
      apply(result);
      drawer.dispatchEvent(new Event('saved'));
      feedback(tr('saved'));
    } catch (error) {
      if (tags.isConnected) {
        if (error.status === 412) conflict.hidden = false;
        else feedback(error.message);
      }
    } finally {
      saving = false;
      save.disabled = false;
      tags.disabled = false;
      for (const button of stars.children) button.disabled = false;
    }
  };
  actions.append(stars, save);
  box.append(label, actions, conflict);
}

function markSelection() {
  for (const b of document.querySelectorAll('.tile')) b.classList.toggle('selected', b.dataset.path === selection?.path);
}

export function canClean() {
  if (drawer.hidden || (!dirty && !saving)) return true;
  feedback(saving ? tr('saving') : tr('unsaved'));
  return false;
}

export function deleteSelection() {
  if (drawer.hidden || $('deleteAsset').hidden || !selection?.sha256) return;
  if (canClean()) return selection;
}

// A range request may still hold a Windows read handle after pause().
export function releaseVideo() {
  const video = detail.querySelector('video');
  if (!video) return () => {};
  const src = video.src;
  const onerror = video.onerror;
  video.onerror = null;
  video.pause();
  video.removeAttribute('src');
  video.load();
  return () => {
    if (!video.isConnected) return;
    video.onerror = onerror;
    video.src = src;
  };
}

export async function syncInspector(updates) {
  if (!selection || dirty || saving || drawer.hidden || (updates && !updates.has(selection.path))) return;
  const selected = selection;
  const ticket = ++revision;
  try {
    const item = await request(url('asset', selected));
    if (ticket !== revision || selected !== selection || dirty || saving) return;
    if (!selected.sha256 && item.sha256 && detail.querySelector('.mediaInfo')) {
      selection = item;
      const media = detail.querySelector('video');
      if (media && item.poster) media.poster = url('preview', item);
      for (const section of detail.querySelectorAll('.mediaInfo, .block')) section.remove();
      renderInfo(item);
      return;
    }
    const tags = detail.querySelector('textarea');
    if (tags && (tags.value !== item.tags.join('\n') || item.rating !== Number(tags.dataset.rating))) {
      tags.dispatchEvent(new CustomEvent('sync', { detail: item }));
      feedback(tr('updated'));
    }
  } catch (error) {
    if (ticket !== revision || selected !== selection || dirty || saving) return;
    if (error.status === 404) return closeInspector();
    if (error.status === 409) $('deleteAsset').hidden = true;
    feedback(tr('unavailable'));
  }
}

async function inspect(selected, button) {
  if (saving) return;
  revision++;
  loading?.abort();
  detail.querySelector('video')?.pause();
  dirty = false;
  selection = selected;
  $('deleteAsset').hidden = true;
  trigger = button;
  markSelection();
  feedback('');
  loading = new AbortController();
  const { signal } = loading;
  $('filename').textContent = selected.path.split('/').pop();
  detail.textContent = tr('loadingDetails');
  drawer.hidden = false;
  drawer.dispatchEvent(new Event('opened'));
  if (matchMedia('(max-width: 960px)').matches) $('closeDrawer').focus();
  drawer.scrollTop = 0;
  try {
    const item = await request(url('asset', selected), { signal });
    if (signal.aborted) return;
    const video = item.kind === 'video';
    const media = node(video ? 'video' : 'img', 'original');
    if (video) {
      media.controls = true;
      media.preload = 'metadata';
      if (item.poster) media.poster = url('preview', item);
    } else {
      media.alt = item.path;
    }
    media.onerror = () => previewFailed(media.closest('.zoom') || media, () => video ? tr('videoFailed') : tr('decodeFailed'));
    media.src = url('media', item);
    if (video) detail.replaceChildren(media);
    else {
      const zoom = node('button', 'zoom');
      zoom.setAttribute('aria-label', tr('zoom'));
      zoom.append(media);
      zoom.onclick = () => {
        const image = $('lightbox').querySelector('img');
        image.src = media.src;
        image.alt = media.alt;
        $('lightbox').showModal();
      };
      detail.replaceChildren(zoom);
    }
    selection = item;
    renderInfo(item);
  } catch (error) {
    if (!signal.aborted) detail.textContent = error.message;
  }
}
function renderInfo(item) {
  $('deleteAsset').hidden = $('manage').hidden || !item.sha256;
  const summary = [item.width && item.width + ' × ' + item.height, bytes(item.size), item.duration_ms && duration(item.duration_ms)].filter(Boolean);
  detail.append(node('p', 'mediaInfo', summary.join('  ·  ')));
  if (item.sha256) editor(item);
  else block(() => tr('analyzing')).append(node('p', 'explain', () => tr('pendingHelp')));
  block(() => tr('source'), copy(() => tr('copyPath'), item.full_path)).append(node('p', 'path', item.full_path));
  const prompt = block('Prompt', item.prompt && copy(() => tr('copyPrompt'), item.prompt));
  prompt.append(node('p', 'prompt', item.prompt || (() => item.sha256 ? tr('noPrompt') : tr('loadingPrompt'))));
  if (item.negative_prompt) {
    prompt.append(node('h4', '', () => tr('negative')), node('p', 'prompt', item.negative_prompt));
  }
  let workflow;
  if (item.has_workflow) {
    workflow = node('button', 'copy', () => tr('exportJSON'));
    workflow.prepend(icon('save'));
    workflow.onclick = async () => {
      workflow.disabled = true;
      try {
        const res = await fetch(url('workflow', item));
        if (!res.ok) throw new Error();
        saveBlob(await res.blob(), item.path.split('/').pop() + '.workflow.json');
      } catch {
        feedback(tr('exportFailed'));
      } finally {
        workflow.disabled = false;
      }
    };
  }
  const info = block(() => tr('info'), workflow);
  const data = node('dl');
  for (const [key, value] of [
    [() => tr('resolution'), item.width && item.width + ' × ' + item.height], [() => tr('size'), bytes(item.size)],
    [() => tr('duration'), item.duration_ms && duration(item.duration_ms)], [() => tr('fps'), item.fps && item.fps + ' fps'],
    [() => tr('model'), item.model], [() => tr('sampler'), item.sampler], ['Seed', item.seed],
    [() => tr('modified'), () => new Date(Number(BigInt(item.mtime_ns) / 1000000n)).toLocaleString(locale())],
    ['SHA-256', item.sha256], [() => tr('warnings'), item.warnings?.length && (() => item.warnings.map(warning).join(', '))]
  ]) {
    if (value) data.append(node('dt', '', key), node('dd', '', value));
  }
  info.append(data);
}

export function closeInspector(restore = false) {
  if (drawer.hidden) return;
  loading?.abort();
  detail.querySelector('video')?.pause();
  detail.replaceChildren();
  drawer.hidden = true;
  selection = null;
  $('deleteAsset').hidden = true;
  markSelection();
  drawer.dispatchEvent(new Event('closed'));
  if (restore) {
    const next = trigger?.isConnected && trigger.offsetWidth ? trigger :
      [...document.querySelectorAll('.tile')].find(b => b.offsetWidth && b.dataset.path === trigger?.dataset.path);
    (next || $('toggleSide')).focus({ preventScroll: true });
  }
  trigger = null;
}

$('closeDrawer').onclick = () => closeInspector(true);
$('closeImage').onclick = () => $('lightbox').close();
$('lightbox').onclick = () => $('lightbox').close();
$('lightbox').onclose = () => $('lightbox').querySelector('img').removeAttribute('src');

// Keep the original media, editor closures and unsaved drafts alive on a switch.
onLanguageChange(() => {
  for (const el of document.querySelectorAll('#detail *, .tile *')) {
    if (!el.localizeText) continue;
    const text = [...el.childNodes].find(n => n.nodeType === 3);
    if (text) text.data = el.localizeText();
  }
  for (const tile of document.querySelectorAll('.tile')) {
    tile.title = tileTitle(tile.mediaItem);
    tile.querySelector('.quickPick').title = tr('quickPick');
    tile.setAttribute('aria-label', tr('viewPrefix') + mediaLabel(tile.mediaItem));
  }
  const tags = detail.querySelector('textarea');
  if (tags) tags.placeholder = tr('newTags');
  detail.querySelector('.zoom')?.setAttribute('aria-label', tr('zoom'));
  detail.querySelectorAll('.stars button').forEach((star, i) => {
    star.title = count('starHelp', i + 1);
    star.setAttribute('aria-label', star.title);
  });
});
