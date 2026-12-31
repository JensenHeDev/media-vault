// Run with Node 22+. Exercise the embedded modules without a browser,
// WebView2, local server, native picker, user profile or media files.
import test from 'node:test';
import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';

const html = await readFile(new URL('../internal/workbench/static/index.html', import.meta.url), 'utf8');
const ids = new Map();
const listeners = {};
class Element {
  constructor(tag) {
    this.tag = tag;
    this.children = [];
    this.dataset = {};
    this.classList = { toggle() {}, add() {} };
    this.isConnected = true;
    this.offsetWidth = 100;
  }
  append(...nodes) { this.children.push(...nodes); }
  prepend(...nodes) { this.children.unshift(...nodes); }
  replaceChildren(...nodes) { this.children = nodes; }
  setAttribute(name, value) { this[name] = value; }
  removeAttribute(name) { delete this[name]; }
  addEventListener() {}
  dispatchEvent() {}
  focus() { document.activeElement = this; }
  showModal() { this.open = true; }
  close() { this.open = false; }
  click() { if (!this.disabled) return this.onclick(); }
  contains(el) { return this === el; }
  closest(selector) { return selector.includes(this.tag) ? this : null; }
  querySelectorAll(tag) {
    return this.children.filter(c => c instanceof Element).flatMap(c =>
      [...(c.tag === tag ? [c] : []), ...c.querySelectorAll(tag)]);
  }
  querySelector(tag) { return this.querySelectorAll(tag)[0]; }
  pause() { this.paused = true; }
  load() { this.released = !this.src; }
}

for (const [, tag, id, props] of html.matchAll(/<(\w+)[^>]*?\bid="([^"]+)"([^>]*)>/g)) {
  assert.ok(!ids.has(id), 'duplicate id ' + id);
  const el = new Element(tag);
  el.hidden = props.includes('hidden');
  ids.set(id, el);
}
globalThis.document = {
  body: new Element('body'),
  getElementById(id) { assert.ok(ids.has(id), 'missing #' + id); return ids.get(id); },
  addEventListener(type, fn) { listeners[type] = fn; },
  createElement: tag => new Element(tag),
  createElementNS: (_, tag) => new Element(tag),
  querySelectorAll: () => [],
  querySelector: () => [...ids.values()].find(el => el.open)
};
globalThis.IntersectionObserver = class { observe() {} unobserve() {} };
globalThis.matchMedia = () => ({ matches: false });
const { $, tile, closeInspector } = await import('../internal/workbench/static/view.js');
const { setLanguage } = await import('../internal/workbench/static/i18n.js');
const { initTrash, askCleanup } = await import('../internal/workbench/static/trash.js');
const item = {
  path: 'X:/fixtures/clip.mp4', full_path: 'X:\\fixtures\\clip.mp4', kind: 'video',
  mtime_ns: '1790000000123456700', sha256: 'a'.repeat(64), size: 123, rating: 0, tags: []
};
const row = { path: item.path, folder: 'X:/fixtures', id: 'b'.repeat(32), size: 123, deleted_ms: 1, kind: 'video', duration_ms: 2000 };
const stream = (...results) => new Response(results.map((outcome, index) => JSON.stringify({ index, ...outcome }) + '\n').join(''));
const requests = [], changes = [];
let selected = item;
let submit;
globalThis.fetch = async (url, options) => {
  if (url.startsWith('/api/asset?')) return Response.json(selected);
  if (url === '/api/trash' && !options) return Response.json([row]);
  requests.push([url, JSON.parse(options.body)]);
  return submit();
};
const key = (target, fields) => listeners.keydown({ key: 'Delete', target, preventDefault() {}, ...fields });

test('confirmation, selection safety, retry and undo', async t => {
  t.mock.method(globalThis, 'setTimeout', () => 1);
  $('manage').hidden = false;
  initTrash((path, deleted) => changes.push([path, deleted]));
  selected = { ...item, sha256: '' };
  await tile(selected).click();
  assert.equal($('deleteAsset').hidden, true);
  selected = item;
  await tile(item).click();
  const tags = $('detail').querySelector('textarea');
  key(tags);
  key($('drawer'), { shiftKey: true });
  assert.ok($('deleteDialog').open && $('confirmDelete').hidden && !$('permanent').hidden);
  assert.equal(requests.length, 0);
  $('cancelDelete').click();
  key($('drawer'), { repeat: true });
  assert.ok(!$('deleteDialog').open);
  tags.oninput();
  $('deleteAsset').click();
  assert.ok(!$('deleteDialog').open);
  closeInspector();
  await tile(item).click();
  key($('drawer'));
  assert.ok($('deleteDialog').open);
  assert.equal($('deletePath').textContent, 'clip.mp4');
  assert.equal(document.activeElement, $('cancelDelete'));
  $('cancelDelete').click();
  assert.equal(requests.length, 0);
  $('deleteAsset').click();
  const video = $('detail').querySelector('video');
  const src = video.src;
  submit = () => new Response('文件占用', { status: 423 });
  await $('confirmDelete').click();
  assert.ok(video.paused && video.released);
  assert.equal(video.src, src);
  assert.equal($('deleteError').textContent, '文件占用');
  assert.ok($('deleteDialog').open && !changes.length);
  let finish;
  submit = () => new Promise(resolve => { finish = resolve; });
  const pending = $('confirmDelete').click();
  $('confirmDelete').click();
  assert.equal(requests.length, 2);
  assert.deepEqual(requests[1], ['/api/cleanup', { action: 'trash', items: [{ file: {
    path: item.path, sha256: item.sha256, size: item.size, mtime_ns: item.mtime_ns
  } }] }]);
  finish(stream({ row }));
  await pending;
  assert.ok($('drawer').hidden && !$('deleteDialog').open && !$('moveNotice').hidden);
  assert.deepEqual(changes, [[[item.path], true]]);
  const undo = $('undoDelete').onclick;
  setLanguage('en');
  assert.match($('moveResult').textContent, /Moved to recently deleted: 1 item/);
  assert.equal($('undoDelete').onclick, undo);
  setLanguage('zh-CN');
  assert.match($('moveResult').textContent, /最近删除/);
  submit = () => stream({ row });
  await $('undoDelete').click();
  assert.deepEqual(requests[2], ['/api/cleanup', { action: 'restore', items: [{ stored: { folder: row.folder, id: row.id } }] }]);
  assert.deepEqual(changes[1], [[item.path], false]);
  assert.ok($('undoDelete').hidden);
  await $('recent').click();
  assert.ok($('trashDialog').open);
  const buttons = $('trashList').querySelectorAll('button');
  assert.equal(buttons[0]['aria-label'], '预览 clip.mp4 · 0:02 · 123 B');
  assert.equal(buttons[1]['aria-label'], '恢复 clip.mp4');
  assert.match($('trashList').querySelector('img').dataset.source, /^\/api\/trash\/preview\?folder=.*&id=/);
  $('closeTrash').click();
  const disguised = { ...item, path: 'X:/fixtures/clip\u202emp4.mp4', full_path: 'X:/fixtures/clip\u202emp4.mp4' };
  selected = disguised;
  await tile(disguised).click();
  $('deleteAsset').click();
  assert.ok($('deletePath').textContent.includes('[U+202E]'));
  $('cancelDelete').click();
  assert.ok(!$('trashDialog').open);
  closeInspector();
});

test('permanent batch confirms once, retries only failures and never offers undo', async t => {
  t.mock.method(globalThis, 'setTimeout', () => 1);
  const other = { ...item, path: 'X:/fixtures/second.mp4' };
  askCleanup([item, other]);
  assert.ok(!$('permanent').disabled && $('riskCheck').hidden);
  submit = () => stream({ row }, { error: '文件占用' });
  await $('permanent').click();
  assert.ok($('deleteDialog').open && $('confirmDelete').hidden);
  assert.equal($('deleteError').textContent, '文件占用');
  assert.equal(requests.at(-1)[1].items.length, 2);
  submit = () => stream({ row: { ...row, path: other.path } });
  await $('permanent').click();
  assert.equal(requests.at(-1)[1].items.length, 1);
  assert.equal(requests.at(-1)[1].items[0].file.path, other.path);
  assert.ok(!$('deleteDialog').open && $('undoDelete').hidden);
  assert.ok($('moveResult').textContent.includes('永久删除'));
});

test('clear is bound to listed IDs and needs explicit acknowledgement', async t => {
  t.mock.method(globalThis, 'setTimeout', () => 1);
  await $('recent').click();
  $('emptyTrash').click();
  const n = requests.length;
  assert.ok($('permanent').disabled && $('confirmDelete').hidden);
  await $('permanent').click();
  assert.equal(requests.length, n);
  $('acknowledge').checked = true;
  $('acknowledge').onchange();
  submit = () => stream({ row });
  await $('permanent').click();
  assert.deepEqual(requests.at(-1)[1], { action: 'purge', items: [{ stored: { folder: row.folder, id: row.id } }] });
  $('closeTrash').click();
});

test('large selection adds one inline safeguard only for permanent deletion', () => {
  const large = Array.from({ length: 50 }, (_, i) => ({ ...item, path: 'X:/fixtures/' + i + '.png' }));
  askCleanup(large);
  assert.ok(!$('riskCheck').hidden && $('permanent').disabled && !$('confirmDelete').disabled);
  $('cancelDelete').click();
  askCleanup(large.slice(0, 49));
  assert.ok($('riskCheck').hidden && !$('permanent').disabled);
  $('cancelDelete').click();
});

test('interrupted response never offers blind retry', async t => {
  t.mock.method(globalThis, 'setTimeout', () => 1);
  askCleanup([item]);
  submit = () => new Response('');
  await $('permanent').click();
  assert.ok($('deleteDialog').open && $('permanent').hidden && $('confirmDelete').hidden);
  assert.match($('deleteError').textContent, /核对/);
  $('cancelDelete').click();
});

const { recommend } = await import('../internal/workbench/static/strategy.js');
const { reducedPlan } = await import('../internal/workbench/static/plan.js');

test('directory priorities, protection, ties and scope never pick a whole set', () => {
  const paths = ['X:/A/tmp.png', 'X:/A-extra/good.png', 'X:/B/final/0.png'];
  const members = Object.fromEntries(paths.map((p, i) => [p, { mtime_ns: String(1700000000000000000n + BigInt(i)) }]));
  const pick = (rules, tie = '', only = false) => recommend(paths, members, { rules, tie, only });
  const rule = (role, sub) => ({ role, dir: 'X:/' + sub });
  assert.equal(pick([]), null);
  assert.deepEqual(pick([rule('prefer', 'B'), rule('prefer', 'A')]).keep, [paths[2]]);
  assert.deepEqual(pick([rule('remove', 'A')], '', true).targets, [paths[0]]);
  assert.deepEqual(pick([rule('protect', 'A')], 'path').targets, paths.slice(1));
  assert.deepEqual(pick([rule('protect', 'B'), rule('protect', 'A')]).targets, [paths[1]]);
  assert.deepEqual(pick([], 'new').keep, [paths[2]]);
  assert.deepEqual(pick([], 'old').keep, [paths[0]]);
  assert.deepEqual(pick([], 'path').keep, [paths[0]]);
  members[paths[1]].mtime_ns = members[paths[2]].mtime_ns;
  assert.equal(pick([], 'new'), null);
  for (let i = 0; i < 300; i++) {
    const group = paths.map(p => p + i);
    const result = recommend(group, {}, { rules: [rule('prefer', 'B')] });
    assert.deepEqual(result.keep, [group[2]]);
    assert.equal(result.targets.length, 2);
  }
});

test('excluding a member converts only that whole group to witnessed cleanup', () => {
  const list = ['a', 'a', 'b', 'b'].map((whole, i) => ({ ...item, whole, path: 'X:/' + i }));
  const subset = reducedPlan(list, new Set([list[1]]));
  assert.equal(subset.length, 3);
  assert.equal(subset[0].whole, undefined);
  assert.equal(subset[0].keep, list[1]);
  assert.equal(subset[1].whole, 'b');
  assert.equal(list[0].whole, 'a');
});

test('whole group consent is independent of permanent deletion gate', async t => {
  t.mock.method(globalThis, 'setTimeout', () => 1);
  const items = Array.from({ length: 50 }, (_, i) => ({ ...item, path: 'X:/' + i, whole: 'X:/0' }));
  askCleanup(items, { mode: 'exact' });
  assert.ok($('confirmDelete').disabled && $('permanent').disabled);
  $('acknowledge').checked = true;
  $('acknowledge').onchange();
  assert.ok($('confirmDelete').disabled && $('permanent').disabled);
  $('wholeAck').checked = true;
  $('wholeAck').onchange();
  assert.ok(!$('confirmDelete').disabled && !$('permanent').disabled);
  submit = () => stream(...items.map((v, i) => i === 10 ? { error: '文件占用' } : { row }));
  await $('permanent').click();
  const sent = requests.at(-1)[1];
  assert.equal(sent.confirm_whole, true);
  assert.equal(sent.items[0].whole, 'X:/0');
  assert.ok($('permanent').hidden && $('confirmDelete').hidden);
  $('cancelDelete').click();
});

test('only the final checked list is sent, including clearing a frozen trash selection', async t => {
  t.mock.method(globalThis, 'setTimeout', () => 1);
  const other = { ...row, id: 'c'.repeat(32) };
  askCleanup([row, other], { purge: true, empty: true });
  const check = $('deleteList').querySelector('input');
  check.checked = false;
  check.onchange();
  assert.ok($('permanent').disabled);
  $('acknowledge').checked = true;
  $('acknowledge').onchange();
  submit = () => stream({ row: other });
  await $('permanent').click();
  assert.deepEqual(requests.at(-1)[1].items, [{ stored: { folder: row.folder, id: other.id } }]);
});
