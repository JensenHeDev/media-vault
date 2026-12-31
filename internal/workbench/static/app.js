import { tr, locale, breakdown, bindDocument, onLanguageChange, count } from './i18n.js';
import { $, request, icon, tile, clearTiles, reconcile, setActive, closeInspector, syncInspector, removeTile } from './view.js';
import { loadGroups, invalidateGroups, reviewTarget } from './review.js';
import { exitSelection, syncSelection, setSelectionQuery, forgetSelection } from './selection.js';
import { initFolders, refreshFolders } from './folders.js';
import { initTrash } from './trash.js';
import { measureScreen } from './timing.js';

import { scope, choose, highlight, loadTree } from './tree.js';

bindDocument(document);
const side = $('sidebar');
const drawer = $('drawer');
const narrow = matchMedia('(max-width: 960px)');
const scroll = $('scroll');
function panels(open) {
  side.hidden = !open;
  $('toggleSide').setAttribute('aria-expanded', open);
  const overlay = narrow.matches && (open || !drawer.hidden);
  $('shade').hidden = !overlay;
  document.querySelector('main').inert = overlay;
}
function dismissSide() {
  panels(false);
  $('toggleSide').focus();
}
$('toggleSide').onclick = () => {
  panels(side.hidden);
  if (narrow.matches && !side.hidden) $('closeSide').focus();
};
$('closeSide').onclick = dismissSide;
$('shade').onclick = () => drawer.hidden ? dismissSide() : closeInspector(true);
narrow.onchange = () => {
  panels(!narrow.matches);
  if (narrow.matches && !drawer.hidden && !drawer.contains(document.activeElement)) $('closeDrawer').focus();
};
panels(!narrow.matches);
drawer.addEventListener('opened', () => panels(!narrow.matches && !side.hidden));
drawer.addEventListener('closed', () => panels(!side.hidden));

const wall = $('wall');
const duration = $('duration');
const durationCustom = $('durationCustom');
const durationValue = $('durationValue');
const durationUnit = $('durationUnit');
const filters = [$('tags'), $('rating'), $('models'), duration];
const query = $('query');
let kind = '';
let large = false;
let pending;
let timer;
let facets;
let refreshLibrary = true;
let lastFacets = 0;
let lastBrowse;
let hasMore = false;
let loadedRange = 0;
let customDurationMS = 0;

function activeDurationMS() {
  return duration.value === 'custom' ? customDurationMS : Number(duration.value) || 0;
}

// An invalid draft must not obscure the bound used by pagination and selection.
function durationError(invalid) {
  const hint = $('durationError');
  hint.hidden = !invalid;
  durationValue.setAttribute('aria-invalid', String(invalid));
  hint.textContent = invalid ? tr('durationRange') + ' ' + (customDurationMS ?
    tr('durationApplied', { n: customDurationMS / 1000 }) : tr('durationUnfiltered')) : '';
}

function showDurationCustom(show) {
  durationError(false);
  durationCustom.hidden = !show;
  if (!show) {
    customDurationMS = 0;
    durationValue.value = '';
  }
}

function applyCustomDuration() {
  const value = Number(durationValue.value);
  const unit = durationUnit.value === 'm' ? 60000 : 1000;
  const ms = value * unit;
  const invalid = !Number.isFinite(ms) || ms < 1 || ms > 365 * 24 * 60 * 60 * 1000;
  durationError(invalid);
  if (invalid) return false;
  customDurationMS = Math.round(ms);
  kind = 'video';
  setActive($('kinds'), [...$('kinds').children].find(button => button.dataset.kind === 'video'));
  browse();
  return true;
}

for (const el of document.querySelectorAll('[data-icon]')) el.prepend(icon(el.dataset.icon));
for (const label of document.querySelectorAll('.filters label')) label.append(icon('down'));

function options(select, names) {
  const previous = select.selectedIndex > 0 ? select.value : null;
  select.replaceChildren(select.options[0], ...names.map(name => new Option(name, name)));
  if (previous && !names.includes(previous)) select.add(new Option(previous, previous));
  if (previous !== null) select.value = previous;
}

// Lay out in reading order, always starting the next tile in the shortest
// column. The image dimensions come from the index, not network completion.
function layout() {
  const width = wall.clientWidth;
  if (!width) return;
  const gap = width < 600 ? 7 : 10;
  const count = Math.max(large ? 1 : 2, Math.round(width / (large ? 310 : 186)));
  const col = (width - gap * (count - 1)) / count;
  const heights = Array(count).fill(0);
  for (const node of wall.children) {
    const i = heights.indexOf(Math.min(...heights));
    const h = Math.round(col / Number(node.dataset.ratio));
    Object.assign(node.style, {
      left: (col + gap) * i + 'px', top: heights[i] + 'px',
      width: col + 'px', height: h + 'px'
    });
    heights[i] += h + gap;
  }
  wall.style.height = Math.max(0, ...heights.map(h => h - gap)) + 'px';
  measureScreen();
}
let previousWidth;
new ResizeObserver(([entry]) => {
  if (entry.contentRect.width === previousWidth) return;
  previousWidth = entry.contentRect.width;
  requestAnimationFrame(layout);
}).observe(wall);

function describe(more) {
  const { images, videos } = scope.stats || facets;
  const totals = { '': images + videos, image: images, video: videos };
  const filtered = query.value.trim() || filters.some(el => el.selectedIndex > 0);
  $('heading').textContent = scope.name || (filtered ? tr('results') : ({ image: tr('image'), video: tr('video') }[kind] || tr('allMedia')));
  $('heading').title = [scope.folder, scope.dir].filter(Boolean).join(' / ');
  $('count').textContent = filtered || (scope.name && !scope.stats) ?
    tr('items', { n: more ? wall.childElementCount.toLocaleString(locale()) + '+' : wall.childElementCount }) : count('items', totals[kind]);
  for (const button of $('kinds').children) {
    const badge = button.querySelector('small');
    badge.hidden = !scope.stats || !!filtered;
    badge.textContent = badge.hidden ? '' : totals[button.dataset.kind].toLocaleString(locale());
  }
  $('total').textContent = (facets.images + facets.videos).toLocaleString(locale());
  if ($('manage').hidden) $('inventory').textContent = breakdown(facets.images, facets.videos);
  $('reset').hidden = !filtered && !kind;
  for (const el of filters) el.parentElement.classList.toggle('selected', el.selectedIndex > 0);
}

function browse(...args) {
  lastBrowse = loadPage(...args);
  return lastBrowse;
}

async function loadFacets(signal) {
  const data = await request('/api/library', { signal });
  if (signal.aborted) return;
  facets = data;
  options($('tags'), facets.tags);
  options($('models'), facets.models);
  refreshLibrary = false;
  lastFacets = performance.now();
}

async function loadPage(append = false, preserve = false, updates = null, firstPage = null) {
  if (!append && !preserve) {
    setSelectionQuery(null);
    exitSelection();
    loadedRange = 0;
    scroll.scrollTop = 0;
  }
  clearTimeout(timer);
  pending?.abort();
  pending = new AbortController();
  const { signal } = pending;
  if (!preserve) $('more').hidden = true;
  if (!wall.childElementCount && !preserve) $('status').textContent = tr('reading');
  try {
    if (refreshLibrary && !firstPage) await loadFacets(signal);
    if (signal.aborted) return;
    const params = new URLSearchParams({
      q: query.value.trim(), folder: scope.folder, dir: scope.dir, kind, tag: $('tags').value, model: $('models').value,
      sort: $('sort').value, rating: $('rating').value, offset: append ? wall.childElementCount : 0
    });
    const durationMS = activeDurationMS();
    if (durationMS) params.set('duration_max_ms', durationMS);
    const partial = updates && !$('sort').value.startsWith('duration_') && wall.childElementCount && !query.value.trim() && !filters.some(el => el.selectedIndex > 0);
    let page = firstPage;
    if (partial) {
      const offsets = new Set();
      [...wall.children].forEach((b, i) => {
        if (updates.has(b.dataset.path)) offsets.add(i - i % 48);
      });
      if (!offsets.size) {
        describe(hasMore);
        return;
      }
      page = { items: [], more: hasMore };
      for (const offset of offsets) {
        params.set('offset', offset);
        const batch = await request('/api/assets?' + params, { signal });
        page.items.push(...batch.items);
      }
    } else if (!page) {
      page = await request('/api/assets?' + params, { signal });
      while (preserve && page.more && page.items.length < Math.max(loadedRange, wall.childElementCount)) {
        params.set('offset', page.items.length);
        const next = await request('/api/assets?' + params, { signal });
        if (!next.items.length) { page.more = false; break; }
        page.items.push(...next.items);
        page.more = next.more;
      }
    }
    if (signal.aborted) return;
    const focus = document.activeElement?.closest('#wall .tile')?.dataset.path;
    const top = preserve && scroll.scrollTop > 0 ? scroll.getBoundingClientRect().top : null;
    const anchor = top != null && [...wall.children].find(b => b.getBoundingClientRect().top >= top);
    const before = anchor && anchor.getBoundingClientRect().top;
    if (append) {
      const present = new Set([...wall.children].map(b => b.dataset.path));
      wall.append(...page.items.filter(item => !present.has(item.path)).map(tile));
    } else reconcile(wall, page.items, partial);
    if (firstPage) {
      // Request one leading thumbnail before IntersectionObserver's first
      // delivery. All other images retain the normal viewport budget.
      const lead = wall.firstElementChild?.querySelector('img[data-preview]');
      if (lead) {
        lead.fetchPriority = 'high';
        lead.src = lead.dataset.preview;
      }
      $('heading').textContent = tr('allMedia');
    }
    setSelectionQuery(params);
    loadedRange = Math.max(loadedRange, wall.childElementCount);
    syncSelection();
    layout();
    if (anchor?.isConnected) scroll.scrollTop += anchor.getBoundingClientRect().top - before;
    if (focus) [...wall.children].find(b => b.dataset.path === focus)?.focus({ preventScroll: true });
    hasMore = page.more;
    $('more').hidden = !page.more;
    if (firstPage) {
      await loadFacets(signal);
      if (signal.aborted) return;
    }
    describe(page.more);
    showGalleryStatus();
  } catch (error) {
    if (signal.aborted) return;
    if (!append && !preserve) {
      clearTiles(wall);
      layout();
      $('count').textContent = '';
    }
    $('more').hidden = preserve ? !hasMore : !append;
    $('reset').hidden = false;
    $('status').textContent = error.message;
  }
}

function showGalleryStatus() {
  $('status').textContent = wall.childElementCount ? '' : facets.images + facets.videos ?
    tr('noMatches') : $('manage').classList.contains('busy') ? tr('finding') : tr('noMedia');
}

function switchView(compare, preserve = false, firstPage = null) {
  if (!preserve) {
    exitSelection();
    closeInspector();
    if (narrow.matches) {
      const fromSide = side.contains(document.activeElement);
      panels(false);
      if (fromSide) $('toggleSide').focus();
    }
    scroll.scrollTop = 0;
  }
  $('searchBox').hidden = compare;
  highlight(compare);
  clearTimeout(timer);
  pending?.abort();
  $('gallery').hidden = compare;
  $('duplicates').hidden = !compare;
  if (!compare) $('reviewBar').hidden = true;
  if (compare) {
    $('heading').textContent = tr('compare');
    $('heading').title = $('count').textContent = '';
  }
  $('status').textContent = '';
  if (compare) {
    pending = new AbortController();
    loadGroups(pending.signal, preserve);
  } else {
    browse(false, preserve, null, firstPage);
  }
}

function openDirectory() {
  resetFilters();
  switchView(false);
}
$('browse').onclick = () => { choose(); openDirectory(); };
$('compare').onclick = () => switchView(true);
$('threshold').onchange = () => {
  if (!$('threshold').value || !$('threshold').checkValidity()) $('threshold').value = '6';
  switchView(true);
};
$('refresh').onclick = () => reload(!$('welcome').hidden);
function resetFilters() {
  query.value = kind = '';
  filters.forEach(el => { el.selectedIndex = 0; });
  showDurationCustom(false);
  setActive($('kinds'), $('kinds').firstElementChild);
}
$('reset').onclick = () => {
  resetFilters();
  browse();
};
$('more').onclick = () => browse(true);
$('sort').onchange = () => browse();
for (const el of filters) if (el !== duration) el.onchange = () => browse();
duration.onchange = () => {
  if (duration.value === 'custom') {
    showDurationCustom(true);
    if (customDurationMS) {
      durationUnit.value = 's';
      durationValue.value = customDurationMS / 1000;
      durationValue.select();
    }
    durationValue.focus();
    return;
  }
  showDurationCustom(false);
  customDurationMS = activeDurationMS();
  if (duration.value) {
    kind = 'video';
    setActive($('kinds'), [...$('kinds').children].find(button => button.dataset.kind === 'video'));
  }
  browse();
};
// Keep the applied threshold while a new value is still being typed.
durationValue.oninput = () => durationError(false);
durationValue.onchange = applyCustomDuration;
durationUnit.onchange = () => { if (duration.value === 'custom' && durationValue.value) applyCustomDuration(); };
for (const button of $('kinds').children) {
  button.onclick = () => {
    if (button.dataset.kind !== 'video' && duration.value) {
      duration.value = '';
      showDurationCustom(false);
    }
    kind = button.dataset.kind;
    setActive($('kinds'), button);
    browse();
  };
}
for (const button of $('density').children) {
  button.onclick = () => {
    large = button.dataset.icon === 'large';
    setActive($('density'), button);
    layout();
  };
}
query.oninput = () => {
  setSelectionQuery(null);
  exitSelection();
  clearTimeout(timer);
  pending?.abort();
  $('more').hidden = true;
  timer = setTimeout(browse, 220);
};
document.addEventListener('keydown', e => {
  if (document.querySelector('dialog[open]') || e.ctrlKey || e.metaKey || e.altKey) return;
  if (e.key === 'Escape') {
    if (!drawer.hidden) closeInspector(true);
    else if (narrow.matches && !side.hidden) dismissSide();
    return;
  }
  if (e.target.matches('input,select,textarea,video')) return;
  if (e.key === '/' && !$('gallery').hidden && !document.querySelector('main').inert) {
    e.preventDefault();
    query.focus();
    return;
  }
  const tile = e.target.closest('.tile');
  if (!tile || !['ArrowLeft', 'ArrowRight', 'ArrowUp', 'ArrowDown'].includes(e.key)) return;
  e.preventDefault();
  const choices = [...tile.closest('section').querySelectorAll('.tile')];
  const forward = ['ArrowRight', 'ArrowDown'].includes(e.key);
  const current = tile.getBoundingClientRect();
  const horizontal = ['ArrowLeft', 'ArrowRight'].includes(e.key);
  let nearest;
  let distance = Infinity;
  for (const b of choices) {
    if (b === tile) continue;
    const r = b.getBoundingClientRect();
    const dx = r.left - current.left;
    const dy = r.top + r.height / 2 - current.top - current.height / 2;
    const along = horizontal ? dx : dy;
    const across = horizontal ? dy : dx;
    if ((forward ? along : -along) < 1) continue;
    const d = Math.abs(along) + 3 * Math.abs(across);
    if (d < distance) { distance = d; nearest = b; }
  }
  if (nearest) {
    nearest.focus();
    if (!drawer.hidden && !narrow.matches) nearest.click();
  }
});

drawer.addEventListener('saved', () => {
  refreshLibrary = true;
  if (!$('gallery').hidden) browse(false, true);
});

async function reload(empty, { tree = true, updates, active, finished, annotated, firstPage, moved } = {}) {
  const wasComparing = !$('duplicates').hidden;
  $('welcome').hidden = !empty;
  document.querySelector('nav').hidden = empty;
  refreshLibrary ||= tree || annotated || finished || performance.now() - lastFacets > 2000;
  // The startup page is for the untouched default view only. Render it
  // synchronously, then fetch the sidebar and filter choices concurrently.
  if (!empty && firstPage?.items.length && !wasComparing && $('gallery').hidden &&
      !wall.childElementCount && !scope.name && !kind && !query.value && !$('sort').value &&
      filters.every(el => el.selectedIndex === 0)) {
    switchView(false, true, firstPage);
    await Promise.all([lastBrowse, loadTree(openDirectory)]);
    return;
  }
  const folder = scope.folder;
  if (tree && !(await loadTree(openDirectory))) return;
  if (folder && folder !== scope.folder && !wasComparing) closeInspector();
  if (empty) {
    exitSelection();
    loadedRange = 0;
    clearTimeout(timer);
    pending?.abort();
    closeInspector();
    choose();
    $('heading').textContent = tr('library');
    $('heading').title = $('count').textContent = '';
    clearTiles(wall);
    clearTiles($('groups'));
    $('unmark').click();
    $('searchBox').hidden = $('gallery').hidden = $('duplicates').hidden = true;
    $('status').textContent = '';
    return;
  }
  const paths = updates && !tree ? new Set(updates) : null;
  syncInspector(finished ? null : paths);
  if (!$('duplicates').hidden) {
    // Keep a comparison stable during ingestion. Recompute once it settles.
    if (moved || (!active && !annotated)) switchView(true, true);
    return;
  }
  if ($('gallery').hidden) {
    switchView(false, true);
    return lastBrowse;
  }
  // Never interrupt a user-initiated search or "load more" with a poll.
  const previous = lastBrowse;
  await previous;
  if (lastBrowse !== previous || $('gallery').hidden) return;
  return browse(false, true, paths);
}
initTrash(async (paths, deleted) => {
  // Invalidate outstanding pages and reports before the next folder poll.
  pending?.abort();
  clearTimeout(timer);
  if (deleted && paths.length) {
    const removed = new Set(paths);
    for (const tile of [...wall.children]) {
      if (removed.has(tile.dataset.path)) removeTile(tile);
    }
    layout();
    if (!forgetSelection(paths)) exitSelection();
    else syncSelection();
  }
  invalidateGroups(paths, !$('duplicates').hidden);
  refreshLibrary = true;
  // Force one full reconciliation, even if a poll already saw the commit.
  await refreshFolders();
}, reviewTarget);
onLanguageChange(() => {
  if (!$('durationError').hidden) durationError(true);
  if (!$('duplicates').hidden) $('heading').textContent = tr('compare');
  else if (!$('welcome').hidden) $('heading').textContent = tr('library');
  else if (facets) {
    describe(hasMore);
    showGalleryStatus();
    syncSelection();
    layout();
  }
});
initFolders(reload);
