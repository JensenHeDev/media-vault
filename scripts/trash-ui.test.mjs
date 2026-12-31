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
const { initTrash } = await import('../internal/workbench/static/trash.js');
const item = {
  path: 'X:/fixtures/clip.mp4', full_path: 'X:\\fixtures\\clip.mp4', kind: 'video',
  mtime_ns: '1790000000123456700', sha256: 'a'.repeat(64), size: 123, rating: 0, tags: []
};
const row = { path: item.path, folder: 'X:/fixtures', id: 'b'.repeat(32), size: 123, deleted_ms: 1 };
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
  key($('drawer'), { repeat: true });
  assert.ok(!$('deleteDialog').open);
  tags.oninput();
  $('deleteAsset').click();
  assert.ok(!$('deleteDialog').open);
  closeInspector();
  await tile(item).click();
  key($('drawer'));
  assert.ok($('deleteDialog').open);
  assert.ok($('deletePath').textContent.includes(item.full_path));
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
  assert.deepEqual(requests[1], ['/api/trash', {
    path: item.path, sha256: item.sha256, size: item.size, mtime_ns: item.mtime_ns
  }]);
  finish(Response.json(row));
  await pending;
  assert.ok($('drawer').hidden && !$('deleteDialog').open && !$('moveNotice').hidden);
  assert.deepEqual(changes, [[item.path, true]]);
  submit = () => Response.json(row);
  await $('undoDelete').click();
  assert.deepEqual(requests[2], ['/api/restore', { folder: row.folder, id: row.id }]);
  assert.deepEqual(changes[1], [item.path, false]);
  assert.ok($('undoDelete').hidden);
  await $('recent').click();
  assert.ok($('trashDialog').open);
  assert.equal($('trashList').querySelector('button')['aria-label'], '恢复 ' + row.path);
  $('closeTrash').click();
  const disguised = { ...item, full_path: 'X:/fixtures/clip\u202emp4.mp4' };
  selected = disguised;
  await tile(disguised).click();
  $('deleteAsset').click();
  assert.ok($('deletePath').textContent.includes('[U+202E]'));
  $('cancelDelete').click();
  assert.ok(!$('trashDialog').open);
});
