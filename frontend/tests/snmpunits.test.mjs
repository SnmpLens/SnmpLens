// A duration is written in the interface's language.
//
// inferUnit labelled every TimeTicks axis 'durée' and wrote three days as
// '3j', whatever the locale: French in the English, German, Spanish and
// Chinese interfaces alike. Both now come from the locale files, through the
// `$_` each caller hands it, so this runs the real function against the real
// strings of every locale.
import { readFileSync, readdirSync } from 'node:fs';
import { join } from 'node:path';
import { inferUnit } from '../src/utils/snmpUnits.js';

const src = new URL('../src/', import.meta.url).pathname.replace(/^[/]([A-Za-z]:)/, '$1');

let failures = 0;
const check = (name, ok, extra = '') => {
  console.log(`${ok ? 'PASS' : 'FAIL'}  ${name}${extra ? ' — ' + extra : ''}`);
  if (!ok) failures++;
};

// svelte-i18n's `$_(key, { values })`, for the plain {name} placeholders these
// strings use. A key the locale lacks comes back as the key, as it does there.
function translator(locale) {
  const messages = JSON.parse(readFileSync(join(src, 'i18n', `${locale}.json`), 'utf8'));
  return (key, opts = {}) => {
    const message = key.split('.').reduce((acc, part) => (acc == null ? acc : acc[part]), messages);
    if (typeof message !== 'string') return key;
    return message.replace(/\{(\w+)\}/g, (all, name) => (name in (opts.values || {}) ? String(opts.values[name]) : all));
  };
}

const TICKS = 100; // TimeTicks are hundredths of a second
const threeDays = (3 * 86400 + 4 * 3600 + 5 * 60 + 6) * TICKS;
const fourHours = (4 * 3600 + 5 * 60 + 6) * TICKS;

{
  const unit = inferUnit('sysUpTime', 'TimeTicks', 'raw', translator('en'));
  check('English labels a duration "duration"', unit.label === 'duration', unit.label);
  check('English writes days as d', unit.format(threeDays) === '3d 4h 5m', unit.format(threeDays));
  check('under a day, no day is written', unit.format(fourHours) === '4h 5m 6s', unit.format(fourHours));
  check('a missing reading is a dash', unit.format(null) === '—');
}

{
  const unit = inferUnit('sysUpTime', 'TimeTicks', 'raw', translator('fr'));
  check('French labels a duration "durée"', unit.label === 'durée', unit.label);
  check('French writes days as j', unit.format(threeDays) === '3j 4h 5m', unit.format(threeDays));
}

const locales = readdirSync(join(src, 'i18n')).filter((f) => f.endsWith('.json')).map((f) => f.slice(0, -5));
for (const locale of locales) {
  const t = translator(locale);
  const unit = inferUnit('sysUpTime', 'TimeTicks', 'raw', t);
  const days = unit.format(threeDays);
  check(`${locale}: the label is the locale's own`,
    unit.label === t('monitor.unit.duration') && unit.label !== 'monitor.unit.duration', unit.label);
  check(`${locale}: the day count is written, in the locale's word`,
    days.startsWith(t('monitor.unit.days', { values: { count: 3 } })) && days.includes('3') && !days.includes('monitor.'), days);
  if (locale !== 'fr') check(`${locale}: nothing French`, unit.label !== 'durée' && !/\dj\b/.test(days), `${unit.label} ${days}`);
}

// Every caller hands its translator over. One that does not throws "t is not
// a function" the first time a TimeTicks reading is drawn, and on no other.
function callArguments(text, at) {
  let depth = 0;
  let args = 1;
  for (let i = at; i < text.length; i++) {
    const c = text[i];
    if (c === '(' || c === '[' || c === '{') depth++;
    else if (c === ')' || c === ']' || c === '}') {
      depth--;
      if (depth === 0) return args;
    } else if (c === ',' && depth === 1) args++;
  }
  return -1;
}

const calls = [];
const walk = (dir) => {
  for (const entry of readdirSync(dir, { withFileTypes: true })) {
    const path = join(dir, entry.name);
    if (entry.isDirectory()) walk(path);
    else if (/\.(svelte|js)$/.test(entry.name) && !path.endsWith('snmpUnits.js')) {
      const text = readFileSync(path, 'utf8');
      for (const m of text.matchAll(/\binferUnit\(/g)) {
        calls.push({ file: entry.name, args: callArguments(text, m.index + 'inferUnit'.length) });
      }
    }
  }
};
walk(src);
check('inferUnit is called somewhere', calls.length > 0);
const short = calls.filter((c) => c.args < 4);
check('every inferUnit call passes a translator', short.length === 0,
  short.map((c) => `${c.file} (${c.args} arguments)`).join(', '));

// Prove the counting can fail: nested calls and objects are one argument each.
check('the detector counts a call without its translator as short',
  callArguments("inferUnit(oidName(o, tree), (x || {}).snmpType || '', m)", 'inferUnit'.length) === 3);

process.exit(failures ? 1 : 0);
