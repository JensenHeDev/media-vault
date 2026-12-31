export const $ = id => document.getElementById(id);
export function node(tag, cls = '', text = '') {
  const el = document.createElement(tag);
  el.className = cls;
  el.textContent = text;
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
      400: '请检查查询长度和筛选条件。文件筛选可用 size:>10MB 或 date:2026-01-01。',
      404: '记录已移除，请刷新索引视图。',
      409: '文件已被替换，请刷新后重新打开。',
      423: '正在核对上次文件操作，请重扫目录后再保存标注。',
      422: '保存失败。每个标签最多 256 字节，最多 128 个标签，请检查输入和索引写入权限。'
    };
    throw Object.assign(new Error(messages[result.status] || '无法读取索引，请重新打开媒体库。'), { status: result.status });
  }
  return result.json();
}
export function bytes(n) {
  if (n < 1024) return n + ' B';
  const i = Math.min(4, Math.floor(Math.log(n) / Math.log(1024)));
  return (n / 1024 ** i).toFixed(1) + ' ' + ['B', 'KB', 'MB', 'GB', 'TB'][i];
}
function duration(ms) {
  if (!ms) return '视频';
  const sec = Math.floor(ms / 1000);
  return Math.floor(sec / 60) + ':' + String(sec % 60).padStart(2, '0');
}
function url(route, item) {
  const params = new URLSearchParams({ path: item.path, sha256: item.sha256 });
  if (!item.sha256) {
    params.set('mtime', item.mtime_ns);
    params.set('size', item.size);
  }
  return '/api/' + route + '?' + params;
}
function previewFailed(el) {
  const fallback = node('span', 'fallback', '暂无预览');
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
  button.dataset.stamp = item.mtime_ns || '';
  button.dataset.size = item.size;
  button.dataset.poster = !!item.poster;
  button.classList.toggle('waiting', !item.sha256);
  button.dataset.path = item.path;
  if (selection?.path === item.path && !drawer.hidden) button.classList.add('selected');
  button.setAttribute('aria-label', '查看 ' + item.path);
  const video = item.kind === 'video';
  const ratio = item.width && item.height ? item.width / item.height : video ? 16/9 : 1;
  button.dataset.ratio = Math.max(0.45, Math.min(2.6, ratio));
  const image = node('img');
  image.alt = '';
  image.decoding = 'async';
  image.onerror = () => {
    if (!image.hasAttribute('src')) return;
    previews.unobserve(image);
    previewFailed(image);
  };
  if (video && !item.sha256) {
    button.append(node('span', 'fallback', '正在生成封面'));
  } else {
    image.dataset.preview = url('preview', item);
    previews.observe(image);
    button.append(image);
  }
  if (video) {
    const badge = node('span', 'video', duration(item.duration_ms));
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
  const modified = item.mtime_ns && new Date(Number(BigInt(item.mtime_ns) / 1000000n)).toLocaleString();
  return [item.path, bytes(item.size), modified].filter(Boolean).join(' · ');
}

function discard(button) {
  const image = button.querySelector('img[data-preview]');
  if (image) previews.unobserve(image);
  button.remove();
}

export function removeTile(wall, path) {
  const button = [...wall.children].find(b => b.dataset.path === path);
  if (button) discard(button);
  return !!button;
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
      feedback('已复制到剪贴板');
    } catch {
      feedback('无法写入剪贴板，请手动选取文本复制。');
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
  const box = block('标签与评分');
  const label = node('label', 'field', '标签，每行一个');
  const tags = node('textarea');
  tags.rows = 2;
  tags.oninput = () => { dirty = true; };
  tags.placeholder = '添加标签';
  tags.value = item.tags.join('\n');
  label.append(tags);
  const actions = node('div', 'row');
  const stars = node('div', 'stars');
  const save = node('button', 'primary', '保存标注');
  let rating = item.rating;
  let base = { tags: item.tags, rating };
  const conflict = node('p', 'conflict', '标注已更新。你的修改尚未保存。');
  const discard = node('button', 'link', '放弃草稿，载入最新标注');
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
    button.title = i + ' 星，再次点击清除';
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
      feedback('标注已保存到本地索引');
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

export function deleteSelection() {
  if (drawer.hidden || $('deleteAsset').hidden || !selection?.sha256) return;
  if (dirty || saving) {
    feedback(saving ? '正在保存标注，请稍候。' : '还有未保存的标注，请先保存或关闭详情放弃草稿。');
    return;
  }
  return selection;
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
      feedback('已同步最新标注');
    }
  } catch (error) {
    if (ticket !== revision || selected !== selection || dirty || saving) return;
    if (error.status === 404) return closeInspector();
    if (error.status === 409) $('deleteAsset').hidden = true;
    feedback('记录不可用，请重新选择素材。');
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
  detail.textContent = '正在读取详情…';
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
    media.onerror = () => previewFailed(media.closest('.zoom') || media);
    media.src = url('media', item);
    if (video) detail.replaceChildren(media);
    else {
      const zoom = node('button', 'zoom');
      zoom.setAttribute('aria-label', '查看大图');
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
  else block('正在补全信息').append(node('p', 'explain', '可以先预览原文件，校验完成后即可添加标签和评分。'));
  block('原文件', copy('复制路径', item.full_path)).append(node('p', 'path', item.full_path));
  const prompt = block('Prompt', item.prompt && copy('复制 Prompt', item.prompt));
  prompt.append(node('p', 'prompt', item.prompt || (item.sha256 ? '未记录提示词' : '正在读取提示词…')));
  if (item.negative_prompt) {
    prompt.append(node('h4', '', '负面提示词'), node('p', 'prompt', item.negative_prompt));
  }
  let workflow;
  if (item.has_workflow) {
    workflow = node('button', 'copy', '导出 Workflow JSON');
    workflow.prepend(icon('save'));
    workflow.onclick = async () => {
      workflow.disabled = true;
      try {
        const res = await fetch(url('workflow', item));
        if (!res.ok) throw new Error();
        saveBlob(await res.blob(), item.path.split('/').pop() + '.workflow.json');
      } catch {
        feedback('无法导出工作流，请刷新素材后重试。');
      } finally {
        workflow.disabled = false;
      }
    };
  }
  const info = block('素材信息', workflow);
  const data = node('dl');
  for (const [key, value] of [
    ['分辨率', item.width && item.width + ' × ' + item.height], ['文件大小', bytes(item.size)],
    ['时长', item.duration_ms && duration(item.duration_ms)], ['帧率', item.fps && item.fps + ' fps'],
    ['模型', item.model], ['采样器', item.sampler], ['Seed', item.seed],
    ['修改时间', new Date(Number(BigInt(item.mtime_ns) / 1000000n)).toLocaleString()],
    ['SHA-256', item.sha256], ['索引提示', item.warnings?.join(', ')]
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
