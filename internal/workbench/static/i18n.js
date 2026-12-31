import en from './locales/en.js';
import zh from './locales/zh-CN.js';

let language = 'zh-CN';
const listeners = new Set();
const bindings = [];
export const locale = () => language;
export const onLanguageChange = fn => listeners.add(fn);

export function resolveLanguage(choice, system = globalThis.navigator?.language || 'en') {
  if (choice === 'zh-CN' || choice === 'en') return choice;
  return /^zh(?:-|$)/i.test(system) ? 'zh-CN' : 'en';
}

// Only substitute named arguments in trusted messages, never in user content.
export function tr(key, values = {}) {
  const table = language === 'en' ? en : zh;
  const message = Object.hasOwn(table, key) ? table[key] : Object.hasOwn(en, key) ? en[key] : String(key);
  return message.replace(/\{(\w+)(?::([^:}]+):([^}]+))?\}/g, (_, name, one, other) => {
    const value = values[name];
    if (one) return Number(value) === 1 ? one : other;
    return typeof value === 'number' ? value.toLocaleString(language) : value ?? '';
  });
}

export const count = (key, n) => tr(key, { n });
export const breakdown = (images, videos) => count('images', images) + ' · ' + count('videos', videos);
export function warning(code) {
  const key = 'warn.' + code;
  return Object.hasOwn(en, key) ? tr(key) : code;
}
export async function problem(response) {
  const code = response.headers.get('X-Media-Error');
  if (code && Object.hasOwn(en, code)) return tr(code, { n: response.headers.get('X-Media-Rule') });
  return language === 'zh-CN' && response.status < 500 ? (await response.text()).trim() || tr('retryAction') : tr('retryAction');
}

// Capture only authored text nodes. Icons, values, filenames and edited inputs
// remain untouched, even when they happen to match a translated label.
export function bindDocument(doc) {
  bindings.length = 0;
  for (const el of doc.querySelectorAll('[data-i18n]')) {
    const node = [...el.childNodes].find(n => n.nodeType === 3 && n.data.trim());
    if (!node) continue;
    const [, before, after] = node.data.match(/^(\s*)[\s\S]*?(\s*)$/);
    bindings.push(() => { node.data = before + tr(el.dataset.i18n) + after; });
  }
  for (const attr of ['aria-label', 'title', 'placeholder']) {
    const marker = 'data-i18n-' + attr;
    for (const el of doc.querySelectorAll('[' + marker + ']')) {
      bindings.push(() => el.setAttribute(attr, tr(el.getAttribute(marker))));
    }
  }
  bindings.push(() => { doc.documentElement.lang = language; });
  for (const update of bindings) update();
}

export function setLanguage(choice) {
  const next = resolveLanguage(choice);
  if (language === next) return false;
  language = next;
  for (const update of bindings) update();
  for (const refresh of listeners) refresh();
  return true;
}
