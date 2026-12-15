// What is written on a filled colour is the colour made to be written on it,
// and the pairs the theme declares meet WCAG's 4.5:1 in both themes.
//
// The dark theme's accent and status colours are LIGHT, so that a link, an OID
// or an error message reads on its dark background. White text on them does
// not: white on the dark theme's green is 2:1. So a filled control has colours
// of its own — `--accent-fill` with `--text-on-accent`, and a status colour with
// `--text-on-status` — and a rule that fills with the accent itself is an
// indicator (a bar, a dot, a handle) that carries no text.
//
// Before, 33 filled controls wrote `color: white` on `--accent-color` and nine
// wrote it on a status colour. That held while every theme's accent was dark
// enough, and it is the first thing a palette change breaks without a word: the
// build, svelte-check and every other test pass on a button nobody can read.
import { readFileSync, readdirSync, statSync } from 'node:fs';
import { join } from 'node:path';

const root = new URL('../src/', import.meta.url).pathname.replace(/^[/]([A-Za-z]:)/, '$1');

let failures = 0;
const check = (name, ok, extra = '') => {
  console.log(`${ok ? 'PASS' : 'FAIL'}  ${name}${extra ? ' — ' + extra : ''}`);
  if (!ok) failures++;
};

function walk(dir, out = []) {
  for (const entry of readdirSync(dir)) {
    const full = join(dir, entry);
    if (statSync(full).isDirectory()) walk(full, out);
    else if (/\.(svelte|css)$/.test(entry)) out.push(full);
  }
  return out;
}

/* --- the rules ------------------------------------------------------------ */

const fills = [
  // [what fills, what may be written on it, what it should be instead]
  // The whole value: a tint mixed from a colour (`color-mix(…12%…)`) is a wash
  // under the text, not a fill, and the colour itself is what reads on it.
  [/^var\(--accent-(hover-)?color\)$/, null, 'fill with --accent-fill, which carries --text-on-accent'],
  [/^var\(--accent-fill(-hover)?\)$/, 'var(--text-on-accent)', ''],
  [/^var\(--(success|error|warning)-color\)$/, 'var(--text-on-status)', ''],
];

let rules = 0;
for (const file of walk(root)) {
  const src = readFileSync(file, 'utf8');
  const short = file.slice(root.length).replace(/\\/g, '/');
  for (const m of src.matchAll(/([^{}]*)\{([^{}]*)\}/g)) {
    const body = m[2].replace(/\/\*[\s\S]*?\*\//g, '');
    const bg = body.match(/(?:^|[;\s])background(?:-color)?\s*:\s*([^;]+)/);
    if (!bg) continue;
    const text = body.match(/(?:^|[;\s])color\s*:\s*([^;]+)/);
    for (const [fill, allowed, instead] of fills) {
      if (!fill.test(bg[1].replace(/\s*!important\s*$/, '').trim())) continue;
      rules++;
      if (!text) break;
      const selector = m[1].trim().split('\n').pop().trim();
      const ok = allowed !== null && text[1].trim() === allowed;
      if (!ok) {
        check(
          `${short}: ${selector}`,
          false,
          `writes ${text[1].trim()} on ${bg[1].trim()}; ${allowed ? `write ${allowed}` : instead}`,
        );
      }
      break;
    }
  }
}
check('the components fill with the accent and the status colours', rules > 30, `${rules} rules`);

/* --- the pairs ------------------------------------------------------------ */

const css = readFileSync(join(root, 'style.css'), 'utf8');
function block(selector) {
  const start = css.indexOf(`${selector} {`);
  const body = css.slice(start, css.indexOf('\n}', start));
  const vars = {};
  for (const m of body.matchAll(/(--[a-z0-9-]+)\s*:\s*(#[0-9a-f]{3,6})\s*;/gi)) vars[m[1]] = m[2];
  return vars;
}
const dark = block(':root');
// The light theme overrides; what it does not override is the dark one's.
const themes = { dark, light: { ...dark, ...block('[data-theme="light"]') } };

function luminance(hex) {
  let h = hex.slice(1);
  if (h.length === 3) h = [...h].map((c) => c + c).join('');
  const [r, g, b] = [0, 2, 4].map((i) => {
    const c = parseInt(h.slice(i, i + 2), 16) / 255;
    return c <= 0.03928 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4;
  });
  return 0.2126 * r + 0.7152 * g + 0.0722 * b;
}
function contrast(a, b) {
  const [x, y] = [luminance(a), luminance(b)].sort((p, q) => q - p);
  return (x + 0.05) / (y + 0.05);
}

const grounds = ['--bg-color', '--bg-light-color', '--bg-lighter-color'];
const pairs = [
  ...['--text-color', '--text-light', '--text-dimmed', '--text-muted', '--accent-color', '--oid-color', '--name-color',
    '--success-color', '--error-color', '--warning-color'].flatMap((fg) => grounds.map((bg) => [fg, bg])),
  ['--text-on-accent', '--accent-fill'],
  ['--text-on-accent', '--accent-fill-hover'],
  ['--text-on-status', '--success-color'],
  ['--text-on-status', '--error-color'],
  ['--text-on-status', '--warning-color'],
  // `.btn-danger` and `.btn.danger`: a filled button, white like every `.btn`.
  ['--text-on-accent', '--error-dark'],
  ['--text-on-accent', '--error-hover'],
];

for (const [name, vars] of Object.entries(themes)) {
  const before = failures;
  for (const [fg, bg] of pairs) {
    if (!vars[fg] || !vars[bg]) {
      check(`${name}: ${fg} on ${bg}`, false, 'not declared as a colour');
      continue;
    }
    const ratio = contrast(vars[fg], vars[bg]);
    if (ratio < 4.5) check(`${name}: ${fg} on ${bg}`, false, `${ratio.toFixed(2)}:1, under 4.5:1`);
  }
  if (failures === before) check(`${name}: every pair reads at 4.5:1 or more`, true, `${pairs.length} pairs`);
}

console.log(failures === 0 ? '\ncontrast: all checks passed' : `\ncontrast: ${failures} failure(s)`);
process.exit(failures === 0 ? 0 : 1);
