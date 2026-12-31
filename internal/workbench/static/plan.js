import { tr, count as countLabel } from './i18n.js';
import { $, node } from './view.js';
import { meta, name, directory, dirs, choices, pages, thumb, view } from './visual.js';

// Recompute witnesses only among the explicitly excluded members of a
// whole group. Excluding a target cannot silently elect another target.
export function reducedPlan(input, excluded) {
  const saved = new Map();
  for (const v of excluded) if (v.whole) saved.set(v.whole, v);
  return input.filter(v => !excluded.has(v)).map(v => {
    const keep = saved.get(v.whole);
    return keep ? { ...v, whole: undefined, keep } : v;
  });
}

export function showPlan(input, changed, failures) {
  const one = input.length === 1;
  const excluded = new Set();
  const type = $('planType'), dir = $('planDir'), box = $('deleteList');
  const errors = new Map(failures?.map(f => [f.item, f.error]));
  $('deleteDialog').classList.toggle('singlePlan', one);
  $('deletePath').hidden = !one;
  $('deletePath').textContent = one ? name(input[0]) : '';
  $('planFilters').hidden = one;
  $('planNote').textContent = failures ? tr('incomplete') : tr('planNote');
  dirs(dir, input);
  const videos = input.filter(v => v.kind === 'video').length;
  choices(type, [['', tr('allN') + input.length], ['image', tr('imagesN') + (input.length - videos)], ['video', tr('videosN') + videos]]);
  let targets = input;
  function render(keepPosition = false) {
    const top = keepPosition ? box.scrollTop : 0;
    const visible = input.filter(v => (!dir.value || directory(v) === dir.value) && (!type.value || v.kind === type.value));
    const planned = new Map(targets.map(v => [v.path, v]));
    const count = keepPosition ? Math.max(48, box.childElementCount - 1) : 48;
    pages(box, visible, (v, i) => {
      const row = node('div', 'mediaCard');
      const photo = thumb(v, () => view(visible, i));
      const info = node('div', 'cardBody');
      const title = node('strong', '', name(v));
      title.title = name(v);
      info.append(title, node('small', '', meta(v)));
      row.append(photo, info);
      const t = planned.get(v.path);
      if (v.groupNo) info.prepend(node('small', t?.whole ? 'failure' : 'groupLabel',
        countLabel('group', v.groupNo) + (t?.whole ? tr('wholePlan') : '')));
      if (t?.keep && !excluded.has(v)) {
        const keeper = node('div', 'planKeep');
        keeper.append(thumb(t.keep), node('span', '', tr('kept') + name(t.keep)));
        info.append(keeper);
      }
      if (errors.has(v)) info.append(node('p', 'failure', errors.get(v)));
      if (!one && !failures) {
        const check = node('input', 'cornerCheck');
        check.type = 'checkbox';
        check.checked = !excluded.has(v);
        check.setAttribute('aria-label', tr('include') + name(v));
        check.onchange = () => {
          if (check.checked) excluded.delete(v); else excluded.add(v);
          targets = reducedPlan(input, excluded);
          changed(targets);
          if (v.whole) {
            render(true);
            box.querySelectorAll('.cornerCheck')[i]?.focus({ preventScroll: true });
          } else row.classList.toggle('excluded', !check.checked);
        };
        row.classList.toggle('excluded', !check.checked);
        row.append(check);
      }
      return row;
    }, count);
    if (!visible.length) box.append(node('p', 'explain', tr('planEmpty')));
    box.scrollTop = top;
  }
  type.onchange = dir.onchange = () => render();
  render();
}
