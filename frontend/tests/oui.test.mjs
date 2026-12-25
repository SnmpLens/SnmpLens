// The table pkg/oui embeds is made by tools/oui.mjs from the IEEE's registries of
// address blocks, whose fields are quoted when they hold a comma.

import { clean, entriesOf, parseCSV, renderTable } from '../../tools/oui.mjs';

let failures = 0;
function check(name, ok, detail = '') {
  console.log(`${ok ? 'PASS' : 'FAIL'}  ${name}${ok ? '' : ` — ${detail}`}`);
  if (!ok) failures++;
}

const text = [
  'Registry,Assignment,Organization Name,Organization Address',
  'MA-L,286FB9,"Nokia Shanghai Bell Co., Ltd.","No.388 Ning Qiao Road, Shanghai CN 201206 "',
  'MA-L,38E2CA,Katun  Corporation,7760 France Ave S',
  'MA-L,8C1F64,IEEE Registration Authority,445 Hoes Lane',
  'MA-L,AABBCC,Private,',
  'MA-L,AABBCD,"The ""Quoted""\nMaker",somewhere',
  'MA-L,12345,Too short,somewhere',
  '',
].join('\r\n');

const rows = parseCSV(text);
check('a comma, a quote and a line break stay in their field', rows[1][2] === 'Nokia Shanghai Bell Co., Ltd.' && rows[5][2] === 'The "Quoted"\nMaker', JSON.stringify(rows));
const got = entriesOf(text, 6);
check('who divides a block, and who keeps one private, names no card', [...got.keys()].join() === '286FB9,38E2CA,AABBCD', [...got.keys()].join());
check('a name is on one line', got.get('AABBCD') === 'The "Quoted" Maker' && clean(' a\tb ') === 'a b', got.get('AABBCD'));
const table = renderTable('2026-01-02', [got, new Map([['0000001', 'Z']])]);
check('no postal address is kept', !table.includes('Shanghai CN') && !table.includes('France Ave'));
check('the prefixes are in order, the short ones first', table.trim().split('\n').slice(-4).map((l) => l.split('\t')[0]).join() === '286FB9,38E2CA,AABBCD,0000001', table);

process.exit(failures ? 1 : 0);
