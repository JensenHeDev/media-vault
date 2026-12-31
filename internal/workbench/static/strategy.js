import { tr, count } from './i18n.js';
import { $, node, bytes } from './view.js';
import { libraryRoots } from './tree.js';
import { choices, directory, readablePath, pages, thumb, clearVisuals } from './visual.js';

const within = (path, folder) => path.startsWith(folder + '/');
export function recommend(paths, members, { rules, only, tie }) {
  const matches = role => path => rules.some(r => r.role === role && within(path, r.dir));
  const remove = matches('remove');
  const fixed = paths.filter(p => matches('protect')(p) || (only && !remove(p)));
  const fixedSet = new Set(fixed);
  const choices = paths.filter(p => !fixedSet.has(p));
  if (fixed.length) return { keep: fixed, targets: choices };
  const priority = rules.filter(r => r.role === 'prefer');
  const rank = p => {
    const i = priority.findIndex(r => within(p, r.dir));
    return i < 0 ? priority.length + Number(remove(p)) : i;
  };
  const best = paths.reduce((n, p) => Math.min(n, rank(p)), Infinity);
  let pool = paths.filter(p => rank(p) === best);
  if (pool.length > 1 && !tie) return null;
  if (pool.length > 1 && tie !== 'path') {
    const time = p => BigInt(members[p].mtime_ns);
    pool.sort((a, b) => Number(time(a) - time(b)) * (tie === 'new' ? -1 : 1));
    if (time(pool[0]) === time(pool[1])) return null;
  }
  return { keep: [pool[0]], targets: paths.filter(p => p !== pool[0]) };
}
const rules = [];
export function strategy(report, manual, apply) {
  const roleNames = { prefer: tr('prefer'), protect: tr('protect'), remove: tr('removeFirst') };
  const modal = $('strategy');
  const folders = new Set();
  const roots = new Set(libraryRoots());
  for (const group of report.exact) for (const path of group.paths) {
    let dir = directory({ path });
    while (dir.includes('/') && !folders.has(dir)) {
      folders.add(dir);
      if (roots.has(dir)) break;
      dir = dir.slice(0, dir.lastIndexOf('/'));
    }
  }
  const paths = [...folders].sort().map(p => [p, readablePath(p)]);
  choices($('ruleDir'), paths);
  choices($('strategyScope'), [['', tr('allExact')], ...paths]);
  for (let i = rules.length - 1; i >= 0; i--) if (!folders.has(rules[i].dir)) rules.splice(i, 1);
  let plans, considered, protectedPaths;
  const item = path => ({ ...report.members[path], path });
  function preview() {
    plans = [];
    considered = [];
    protectedPaths = new Set();
    let pending = 0, skipped = 0, size = 0, n = 0;
    const scope = $('strategyScope').value;
    const opts = { rules, only: $('onlyRemove').checked, tie: $('tieBreak').value };
    for (const g of report.exact) {
      if ((scope && !g.paths.some(p => within(p, scope))) || ($('skipManual').checked && manual.has(g))) {
        skipped++;
        continue;
      }
      considered.push(g);
      for (const path of g.paths) {
        if (rules.some(r => r.role === 'protect' && within(path, r.dir))) protectedPaths.add(path);
      }
      const plan = recommend(g.paths, report.members, opts);
      if (!plan?.targets.length) { pending++; continue; }
      plans.push({ g, ...plan });
      n += plan.targets.length;
      for (const p of plan.targets) size += report.members[p].size;
    }
    $('strategyStats').textContent = tr('stats', { ready: plans.length, pending,
      skipped, n, size: bytes(size) });
    const applyButton = $('applyStrategy');
    applyButton.disabled = !n;
    $('strategyHint').textContent = !rules.length && !opts.tie ?
      tr('strategyEmpty') :
      tr('strategyApply');
    applyButton.textContent = count('applyN', n);
    pages($('strategyList'), plans, ({ g, keep, targets }) => {
      const row = node('div', 'proposed');
      const info = node('div');
      info.append(node('strong', '', count('group', g.number) + ' · ' + count('markedN', targets.length)));
      const lines = node('details');
      lines.append(node('summary', '', tr('showPaths')));
      const retained = new Set(keep);
      for (const p of [...keep, ...targets]) {
        lines.append(node('p', retained.has(p) ? 'keeperPath' : '', (retained.has(p) ? tr('keepPrefix') : tr('clean')) + readablePath(p)));
      }
      info.append(node('p', 'keeperPath', tr('keepPrefix') + readablePath(keep[0]) + (keep.length > 1 ? count('keepN', keep.length) : '')), lines);
      row.append(thumb(item(keep[0])), info);
      return row;
    }, 12);
  }
  function renderRules() {
    $('rules').replaceChildren(...rules.map(({ dir, role }, i) => {
      const row = node('div', 'rule');
      row.append(node('span', role === 'protect' ? 'keeperPath' : '', roleNames[role] + ' · ' + readablePath(dir)));
      for (const [label, delta] of [[tr('up'), -1], [tr('down'), 1], [tr('remove'), 0]]) {
        const b = node('button', 'link', label);
        b.disabled = !rules[i + delta];
        b.onclick = () => {
          const [rule] = rules.splice(i, 1);
          if (delta) rules.splice(i + delta, 0, rule);
          renderRules();
        };
        row.append(b);
      }
      return row;
    }));
    preview();
  }
  $('addRule').onclick = () => {
    const dir = $('ruleDir').value;
    if (!dir) return;
    const role = $('ruleRole').value;
    const existing = rules.find(r => r.dir === dir);
    if (existing) existing.role = role;
    else rules.push({ dir, role });
    renderRules();
  };
  const options = ['strategyScope', 'onlyRemove', 'tieBreak', 'skipManual'];
  for (const id of options) $(id).onchange = preview;
  $('closeStrategy').onclick = () => modal.close();
  modal.onclose = () => {
    if (modal.open) return;
    clearVisuals($('strategyList'));
    $('rules').replaceChildren();
    for (const id of options) $(id).onchange = null;
    $('applyStrategy').onclick = $('addRule').onclick = null;
  };
  $('applyStrategy').onclick = () => { modal.close(); apply(plans, considered, protectedPaths); };
  renderRules();
  modal.showModal();
}
