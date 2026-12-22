// The syntax highlighter's load-bearing invariant.
//
// The editor is a transparent <textarea> over a <pre> holding highlighted
// markup. The two layers only stay aligned if the markup renders exactly the
// same characters as the text — one added space, one collapsed run, one lost
// newline, and every line below it drifts. That is invisible in a screenshot of
// line 1 and maddening on line 400, so it is checked here rather than by eye.
import { readFileSync } from 'node:fs';
import { join } from 'node:path';
import { highlight, SNIPPETS, stringStateAt } from '../src/mibeditor/tokenize.js';

let failures = 0;
const check = (name, ok, extra = '') => {
  console.log(`${ok ? 'PASS' : 'FAIL'}  ${name}${extra ? ' — ' + extra : ''}`);
  if (!ok) failures++;
};

/**
 * Recover the text a browser would render from the generated markup.
 *
 * ONE pass, not a chain of replaces. Tags and entities are recognised together,
 * so a decoded `<` is never looked at again — which is what the chain was
 * relying on its own ordering to avoid: `&amp;` had to come LAST, or
 * `&amp;lt;` would decode to `<` instead of to `&lt;`. An inversion that is
 * correct only in one order is a trap for whoever adds the next entity, and it
 * is what CodeQL's js/incomplete-multi-character-sanitization is about.
 */
const ENTITIES = { lt: '<', gt: '>', quot: '"', amp: '&', '#39': "'" };

function textOf(html) {
  return html.replace(/<[^>]+>|&(lt|gt|quot|amp|#39);/g,
    (whole, entity) => (entity === undefined ? '' : ENTITIES[entity]));
}

const SAMPLES = {
  'a whole module': `TEST-MIB DEFINITIONS ::= BEGIN

IMPORTS
    MODULE-IDENTITY, OBJECT-TYPE, Counter32
        FROM SNMPv2-SMI;

ifInOctets OBJECT-TYPE
    SYNTAX      Counter32
    MAX-ACCESS  read-only
    STATUS      current
    DESCRIPTION
        "The total number of octets received."
    ::= { ifEntry 10 }

END
`,
  'comments': '-- a comment --\nfoo -- trailing\nbar --x-- baz\n',
  'a multi-line string': 'DESCRIPTION\n    "line one\n     line two with -- not a comment\n     and OBJECT-TYPE which is not a keyword"\n',
  'markup characters': 'a < b & c > d "quoted" <span>\n',
  'tabs and trailing spaces': '\tindented   \n  \t mixed\t\n',
  'empty': '',
  'only newlines': '\n\n\n',
  'no trailing newline': 'END',
  'unicode': 'DESCRIPTION "Seuil dépassé — 数値が高すぎる"\n',
  'an unterminated string': 'DESCRIPTION "never closed\nSTATUS current\n',
};

for (const [name, src] of Object.entries(SAMPLES)) {
  const html = highlight(src);
  const back = textOf(html);
  check(`round trip: ${name}`, back === src,
    back === src ? '' : `got ${JSON.stringify(back.slice(0, 60))} want ${JSON.stringify(src.slice(0, 60))}`);
}

// Line count must match exactly, or the gutter numbers point at the wrong rows.
for (const [name, src] of Object.entries(SAMPLES)) {
  const lines = (s) => s.split('\n').length;
  check(`line count: ${name}`, lines(textOf(highlight(src))) === lines(src));
}

// Markup must be escaped, or a MIB containing "<" would inject tags into the
// mirror layer.
const injected = highlight('DESCRIPTION "<img src=x onerror=alert(1)>"\n');
check('markup in the source is escaped',
  !injected.includes('<img') && injected.includes('&lt;img'));

// Comments must win over keywords: a commented-out OBJECT-TYPE is not a
// definition.
const commented = highlight('-- OBJECT-TYPE is mentioned here\n');
check('a keyword inside a comment is not highlighted as one',
  commented.includes('class="com"') && !commented.includes('class="mac"'));

// A string must win too, or the first quote in a DESCRIPTION would repaint the
// rest of the file.
const stringy = highlight('"SYNTAX Counter32 STATUS current"\n');
check('keywords inside a string are not highlighted',
  !stringy.includes('class="kw"') && !stringy.includes('class="ty"'));

// The categories that actually help: a macro, a clause, a type, a closed value.
const real = highlight('x OBJECT-TYPE\n SYNTAX Counter32\n MAX-ACCESS read-only\n');
for (const [label, cls] of [['macro', 'mac'], ['clause', 'kw'], ['type', 'ty'], ['enum value', 'val']]) {
  check(`${label} is classified`, real.includes(`class="${cls}"`));
}

// A typo must NOT be classified — that is the whole point of colouring a
// closed vocabulary.
const typo = highlight(' MAX-ACCESS read-onl\n');
check('a mistyped access value is left plain', !typo.includes('>read-onl<'));

// Performance: the largest bundled MIB is ~186 KB. Highlighting must not take
// so long that typing stutters.
const big = SAMPLES['a whole module'].repeat(600); // ~200 KB
const started = process.hrtime.bigint();
const bigHtml = highlight(big);
const ms = Number(process.hrtime.bigint() - started) / 1e6;
check('a 200 KB MIB highlights fast enough to type over', ms < 400, `${ms.toFixed(0)} ms`);
check('the big file round trips too', textOf(bigHtml) === big);

// Snippets must be usable: every one has a key and a placeholder.
check('every snippet has a key and body',
  SNIPPETS.length > 0 && SNIPPETS.every((s) => s.key && s.text));
check('snippets carry a name placeholder',
  SNIPPETS.filter((s) => s.text.includes('${name}')).length >= 4);

// --- windowed highlighting ---
//
// The editor colours only the visible lines, so it starts tokenising mid-file.
// Highlighting carries `inString` across lines, so a window opening inside a
// multi-line DESCRIPTION must be told — otherwise half the file paints as a
// string, which is the exact failure that made per-line caching a bad idea.

const doc = `A-MIB DEFINITIONS ::= BEGIN
x OBJECT-TYPE
    DESCRIPTION
        "line one
         line two mentions OBJECT-TYPE and SYNTAX
         line three"
    ::= { 1 }
-- a comment with a " quote in it
y OBJECT-TYPE
    SYNTAX Counter32
END
`;

const docLines = doc.split('\n');
let ok = true;
for (let first = 0; first < docLines.length; first++) {
  const start = docLines.slice(0, first).reduce((n, l) => n + l.length + 1, 0);
  const windowText = docLines.slice(first).join('\n');
  const windowed = highlight(windowText, stringStateAt(doc, start));
  const wholeFile = highlight(doc);
  // The tail of the full-file rendering must equal the windowed rendering.
  if (!wholeFile.endsWith(windowed)) {
    ok = false;
    console.log(`      window from line ${first + 1} differs`);
  }
}
check('a window matches the full-file rendering at every start line', ok);

check('a quote inside a comment does not open a string',
  stringStateAt(doc, doc.indexOf('y OBJECT-TYPE')) === false);
check('inside a DESCRIPTION reports true',
  stringStateAt(doc, doc.indexOf('line two')) === true);
check('after the closing quote reports false',
  stringStateAt(doc, doc.indexOf('::= { 1 }')) === false);

// Cost: the state scan must be far cheaper than tokenising, or the windowing
// saves nothing.
const bigDoc = SAMPLES['a whole module'].repeat(600);
// The best of a few runs of each: one alone measures whatever else the machine
// was doing.
const best = (run) => {
  let ms = Infinity;
  for (let i = 0; i < 5; i++) {
    const t = process.hrtime.bigint();
    run();
    ms = Math.min(ms, Number(process.hrtime.bigint() - t) / 1e6);
  }
  return ms;
};
const scanMs = best(() => stringStateAt(bigDoc, bigDoc.length));
const fullMs = best(() => highlight(bigDoc));
check('the state scan is much cheaper than tokenising', scanMs < fullMs / 3,
  `scan ${scanMs.toFixed(1)} ms vs full ${fullMs.toFixed(1)} ms`);

// internal/native/testdata/smitokens.json is what this tokeniser makes of
// each text, as runs of one class; the native window's port (smitoken.go)
// reads the same table, so the two windows colour a MIB alike.
const shared = JSON.parse(readFileSync(join(process.cwd(), '..', 'internal', 'native', 'testdata', 'smitokens.json'), 'utf8'));
const RUN_ENTITIES = { lt: '<', gt: '>', amp: '&' };
function runsOf(html) {
  const runs = [];
  const re = /<span class="([a-z]+)">([\s\S]*?)<\/span>|([^<]+)/g;
  let m;
  while ((m = re.exec(html))) {
    const text = (m[1] ? m[2] : m[3]).replace(/&(lt|gt|amp);/g, (_, e) => RUN_ENTITIES[e]);
    const cls = m[1] || '';
    const last = runs[runs.length - 1];
    if (last && last[1] === cls) last[0] += text;
    else if (text) runs.push([text, cls]);
  }
  return runs;
}
check('the shared table has its cases', shared.length >= 10, String(shared.length));
for (const c of shared) {
  const got = JSON.stringify(runsOf(highlight(c.text)));
  check(`the shared table: ${c.name}`, got === JSON.stringify(c.runs), got);
}

// The native window inserts the snippets from internal/native/smisnippets.json,
// which it embeds: the same list, in the same order, word for word.
const nativeSnippets = readFileSync(join(process.cwd(), '..', 'internal', 'native', 'smisnippets.json'), 'utf8');
check('the native window inserts these snippets', nativeSnippets === JSON.stringify(SNIPPETS, null, 2) + '\n');

process.exit(failures ? 1 : 0);
