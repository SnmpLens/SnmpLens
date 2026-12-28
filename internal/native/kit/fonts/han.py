#!/usr/bin/env python3
"""Cut the window's Chinese out of Noto Sans SC (README.md).

    python3 internal/native/kit/fonts/han.py DIR

DIR holds the three files named in SOURCES, as noto-cjk publishes them. To be
run again when frontend/src/i18n/zh.json, or a simulated device that comes with
SnmpLens (pkg/simulator/devices), takes a character the faces do not have, which TestEveryLanguageIsDrawnByTheEmbeddedFaces says. It needs fontTools
and writes the SnmpLensHan-*.otf beside this file.
"""
import hashlib
import json
import pathlib
import sys

from fontTools import subset
from fontTools.ttLib import TTFont

# noto-cjk's release Sans2.004, Sans/SubsetOTF/SC/.
SOURCES = {
    'Regular': 'faa6c9df652116dde789d351359f3d7e5d2285a2b2a1f04a2d7244df706d5ea9',
    'Medium': '7633f5a016d4dd95e685a69633d818aabc4644c4b08e26bd35b1b30c45ed5dda',
    'Bold': 'c6cb5a93abaa9edc8ee7463b7ebb7f42d618d40e6ed2f7a5371c97b0b64767c0',
}
FAMILY = 'SnmpLens Han'

here = pathlib.Path(__file__).resolve().parent
repo = here.parents[3]


def strings(node):
    if isinstance(node, dict):
        for child in node.values():
            yield from strings(child)
    elif isinstance(node, str):
        yield node


def characters():
    """What the Chinese interface is written in and Inter does not have, the
    punctuation Chinese is typed with, and the space: one after a Chinese word
    is drawn by that word's face."""
    wanted = set()
    for text in strings(json.loads((repo / 'frontend/src/i18n/zh.json').read_text('utf-8'))):
        wanted.update(map(ord, text))
    for device in sorted((repo / 'pkg/simulator/devices').glob('*.json')):
        for text in strings(json.loads(device.read_text('utf-8')).get('translations', {}).get('zh', {})):
            wanted.update(map(ord, text))
    wanted.update(range(0x3000, 0x3012))
    wanted.update(range(0xFF01, 0xFF5F))
    return wanted - set(TTFont(here / 'Inter-Regular.ttf').getBestCmap()) - {0x0A} | {0x20}


def cut(source, weight, wanted):
    # The date the source was made: cut twice, a face is the same file.
    font = TTFont(source, recalcTimestamp=False)
    lacking = wanted - set(font.getBestCmap())
    if lacking:
        sys.exit('Noto Sans SC has no ' + ' '.join(f'U+{c:04X}' for c in sorted(lacking)))
    options = subset.Options()
    options.hinting = False
    options.notdef_outline = False
    options.name_IDs = [0, 7, 13, 14]
    # Vertical text, and features a line of Chinese does not need.
    options.drop_tables += ['BASE', 'GDEF', 'GPOS', 'GSUB', 'VORG', 'vhea', 'vmtx']
    cutter = subset.Subsetter(options)
    cutter.populate(unicodes=wanted)
    cutter.subset(font)

    # Not Noto Sans SC any more, and not to be taken for it where the system
    # has the whole of it.
    postscript = f'{FAMILY.replace(" ", "")}-{weight}'
    for name, text in ((1, FAMILY if weight in ('Regular', 'Bold') else f'{FAMILY} {weight}'),
                       (2, weight if weight in ('Regular', 'Bold') else 'Regular'),
                       (4, f'{FAMILY} {weight}'), (6, postscript), (16, FAMILY), (17, weight)):
        font['name'].setName(text, name, 3, 1, 0x409)
    cff = font['CFF '].cff
    cff.fontNames = [postscript]
    cff.topDictIndex[0].FamilyName, cff.topDictIndex[0].FullName = FAMILY, f'{FAMILY} {weight}'

    # Inter's line, or a line would be a fifth taller for one Chinese character
    # in it. Rounded towards the line: at 32 px Inter's ascent is 31 px whole,
    # and a thousandth more would be a pixel more.
    inter = TTFont(here / 'Inter-Regular.ttf')
    em, ours = inter['head'].unitsPerEm, font['head'].unitsPerEm
    up, down = inter['hhea'].ascent * ours // em, -inter['hhea'].descent * ours // em
    font['hhea'].ascent, font['hhea'].descent, font['hhea'].lineGap = up, -down, 0
    os2 = font['OS/2']
    os2.sTypoAscender, os2.sTypoDescender, os2.sTypoLineGap = up, -down, 0
    os2.usWinAscent, os2.usWinDescent = up, down

    out = here / f'{postscript}.otf'
    font.save(out)
    print(f'{out.name}: {len(font.getGlyphOrder())} glyphs, {out.stat().st_size} bytes')


def main():
    if len(sys.argv) != 2:
        sys.exit(__doc__)
    wanted = characters()
    for weight, checksum in SOURCES.items():
        source = pathlib.Path(sys.argv[1]) / f'NotoSansSC-{weight}.otf'
        if hashlib.sha256(source.read_bytes()).hexdigest() != checksum:
            sys.exit(f'{source} is not the file of the release Sans2.004')
        cut(source, weight, wanted)


main()
