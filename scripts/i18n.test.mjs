import assert from 'node:assert/strict';
import { readFile, readdir } from 'node:fs/promises';
import test from 'node:test';
import en from '../internal/workbench/static/locales/en.js';
import zh from '../internal/workbench/static/locales/zh-CN.js';
import { bindDocument, count, locale, problem, resolveLanguage, setLanguage, tr } from '../internal/workbench/static/i18n.js';

const root = new URL('../internal/workbench/static/', import.meta.url);
const read = file => readFile(new URL(file, root), 'utf8');
const names = s => [...new Set([...s.matchAll(/\{(\w+)(?::[^}]+)?\}/g)].map(m => m[1]))].sort();

test('catalogs cover the same messages, placeholders and source keys', async () => {
  assert.deepEqual(Object.keys(en).sort(), Object.keys(zh).sort());
  for (const key of Object.keys(en)) {
    assert.ok(en[key].trim() && zh[key].trim(), key);
    assert.doesNotMatch(en[key], /\p{Script=Han}/u, key);
    assert.deepEqual(names(en[key]), names(zh[key]), key);
  }
  const html = await read('index.html');
  for (const [, key] of html.matchAll(/data-i18n(?:-[a-z-]+)?="([^"]+)"/g)) assert.ok(zh[key], key);
  for (const path of (await readdir(root)).filter(path => path.endsWith('.js'))) {
    const js = await read(path);
    assert.doesNotMatch(js, /\p{Script=Han}/u, path);
    for (const [, key] of js.matchAll(/\b(?:tr|count|countLabel)\('([\w.]+)'(?!\s*\+)/g)) {
      assert.ok(Object.hasOwn(en, key), path + ' ' + key);
    }
  }
});

test('cleanup failures have localized messages, including per-file conflicts', async () => {
  const go = await read('../cleanup.go');
  const codes = [...go.slice(go.indexOf('func cleanupFailure(')).matchAll(/return "(\w+)",/g)].map(m => m[1]);
  assert.ok(codes.includes('conflict') && codes.includes('pending'));
  for (const code of codes) {
    const key = 'cleanup.' + code;
    assert.ok(en[key] && zh[key], key);
    for (const [language, table] of [['en', en], ['zh-CN', zh]]) {
      setLanguage(language);
      const response = new Response('fallback', { status: 409, headers: { 'X-Media-Error': key } });
      assert.equal(await problem(response), table[key]);
    }
  }
});

test('system fallback, plurals and opaque user data', async () => {
  assert.equal(resolveLanguage('system', 'zh-TW'), 'zh-CN');
  assert.equal(resolveLanguage('system', 'fr'), 'en');
  assert.equal(resolveLanguage('en', 'zh-CN'), 'en');
  assert.equal(resolveLanguage('zh-CN', 'en'), 'zh-CN');
  setLanguage('en');
  assert.equal(count('items', 1), '1 item');
  assert.equal(count('items', 2000), '2,000 items');
  assert.equal(tr('pendingCheck', { where: '文件{n}' }), 'Interrupted operation. Check 文件{n}, then rescan.');
  const response = new Response('legacy', { headers: { 'X-Media-Error': 'folder.pattern', 'X-Media-Rule': '7' } });
  assert.match(await problem(response), /rule 7/);
  setLanguage('zh-CN');
  assert.equal(count('items', 2), '2 项');
});

test('switching only updates bound text nodes and attributes', () => {
  const node = { nodeType: 3, data: ' 保存标注 ' };
  const input = { nodeType: 1, value: '保存标注' };
  const el = { childNodes: [input, node], dataset: { i18n: 'save' },
    getAttribute: () => 'closeDetails', setAttribute(k, v) { this[k] = v; } };
  const doc = { documentElement: {}, querySelectorAll: q => ['[data-i18n]', '[data-i18n-aria-label]'].includes(q) ? [el] : [] };
  bindDocument(doc);
  setLanguage('en');
  assert.equal(doc.documentElement.lang, locale());
  assert.equal(node.data, ' Save annotations ');
  assert.equal(el['aria-label'], 'Close details');
  assert.equal(input.value, '保存标注');
  setLanguage('zh-CN');
  assert.equal(node.data, ' 保存标注 ');
});
