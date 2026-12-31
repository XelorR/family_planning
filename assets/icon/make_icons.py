#!/usr/bin/env python3
"""Значок «Семейного планировщика»: календарь и четыре фигурки семьи.

Исходник — этот скрипт (рисует SVG). Готовые PNG лежат в репозитории, поэтому
build.sh не нужен ни Python, ни cairosvg. Перегенерировать после правки:
    python3 assets/icon/make_icons.py      (нужны cairosvg и Pillow)
"""
import os
import cairosvg
from PIL import Image, ImageDraw

HERE = os.path.dirname(os.path.abspath(__file__))
ROOT = os.path.dirname(os.path.dirname(HERE))
BG = '#5F4BA0'          # фиолетовый Focus Design
HEADER = '#F2B544'      # «обложка» календаря
NAVY = '#17365D'        # кольца и папа
FIGS = [  # cx, ширина тела, y головы, радиус головы, верх тела, цвет
    (300, 150, 560, 54, 626, NAVY),       # папа
    (457, 150, 560, 54, 626, '#7E6BC4'),  # мама
    (604, 118, 640, 42, 692, '#2E9C8A'),  # сын
    (732, 118, 640, 42, 692, '#E2725B'),  # дочь
]


def calendar(tx, ty, s, mono=False):
    o = [f'<g transform="translate({tx:.1f} {ty:.1f}) scale({s})">',
         '<defs><clipPath id="page"><rect x="200" y="240" width="624" height="600" rx="72"/></clipPath></defs>']
    if mono:  # Android 13+: тематический значок — одна заливка, форма по прозрачности
        o.append('<path fill="#FFF" fill-rule="evenodd" d="M272 240h480a72 72 0 0 1 72 72v456a72 72 0 0 1-72 72H272'
                 'a72 72 0 0 1-72-72V312a72 72 0 0 1 72-72z M248 420v348a24 24 0 0 0 24 24h480a24 24 0 0 0 24-24V420z"/>')
        o.append('<g fill="#FFF" clip-path="url(#page)">')
        for cx, w, hy, r, bt, _ in FIGS:
            o.append(f'<circle cx="{cx}" cy="{hy}" r="{r}"/><rect x="{cx-w/2}" y="{bt}" width="{w}" height="300" rx="{w/2}"/>')
        o.append('</g>')
        for x in (360, 664):
            o.append(f'<rect x="{x-22}" y="196" width="44" height="104" rx="22" fill="#FFF"/>')
    else:
        o.append('<rect x="200" y="240" width="624" height="600" rx="72" fill="#FFF"/>')
        o.append(f'<g clip-path="url(#page)"><rect x="200" y="240" width="624" height="160" fill="{HEADER}"/>')
        for cx, w, hy, r, bt, c in FIGS:
            o.append(f'<circle cx="{cx}" cy="{hy}" r="{r}" fill="{c}"/><rect x="{cx-w/2}" y="{bt}" width="{w}" height="300" rx="{w/2}" fill="{c}"/>')
        o.append('</g>')
        for x in (360, 664):
            o.append(f'<rect x="{x-22}" y="196" width="44" height="104" rx="22" fill="{NAVY}" stroke="#FFF" stroke-width="10"/>')
    o.append('</g>')
    return '\n'.join(o)


def svg(body):
    return f'<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 1024 1024" width="1024" height="1024">{body}</svg>'


def png(svgtext, path, size):
    os.makedirs(os.path.dirname(path), exist_ok=True)
    cairosvg.svg2png(bytestring=svgtext.encode(), write_to=path, output_width=size, output_height=size)


full = svg(f'<rect width="1024" height="1024" rx="224" fill="{BG}"/>' + calendar(0, -12, 1))
roundv = svg(f'<circle cx="512" cy="512" r="512" fill="{BG}"/>' + calendar(512 * 0.12, 512 * 0.12 - 10, 0.88))
s = 0.66  # адаптивный значок: слой 108 dp, безопасная зона — круг 66 dp по центру
fg = svg(calendar(512 * (1 - s), 512 * (1 - s) - 8 * s, s))
mono = svg(calendar(512 * (1 - s), 512 * (1 - s) - 8 * s, s, mono=True))

open(os.path.join(HERE, 'appicon.svg'), 'w').write(full)
png(full, os.path.join(HERE, 'appicon.png'), 1024)          # Windows (gogio -icon) и общий исходник

# Linux: hicolor для .desktop
for sz in (16, 24, 32, 48, 64, 128, 256, 512):
    png(full, os.path.join(HERE, 'hicolor', f'{sz}x{sz}', 'apps', 'app.familyplanner.png'), sz)

# Android
res = os.path.join(ROOT, 'android', 'res')
for d, k in (('mdpi', 1), ('hdpi', 1.5), ('xhdpi', 2), ('xxhdpi', 3), ('xxxhdpi', 4)):
    png(full, os.path.join(res, f'mipmap-{d}', 'ic_launcher.png'), int(48 * k))
    png(roundv, os.path.join(res, f'mipmap-{d}', 'ic_launcher_round.png'), int(48 * k))
    png(fg, os.path.join(res, f'mipmap-{d}', 'ic_launcher_foreground.png'), int(108 * k))
    png(mono, os.path.join(res, f'mipmap-{d}', 'ic_launcher_monochrome.png'), int(108 * k))
os.makedirs(os.path.join(res, 'mipmap-anydpi-v26'), exist_ok=True)
adaptive = '''<?xml version="1.0" encoding="utf-8"?>
<adaptive-icon xmlns:android="http://schemas.android.com/apk/res/android">
    <background android:drawable="@color/ic_launcher_background" />
    <foreground android:drawable="@mipmap/ic_launcher_foreground" />
    <monochrome android:drawable="@mipmap/ic_launcher_monochrome" />
</adaptive-icon>
'''
for n in ('ic_launcher.xml', 'ic_launcher_round.xml'):
    open(os.path.join(res, 'mipmap-anydpi-v26', n), 'w').write(adaptive)
open(os.path.join(res, 'values', 'ic_launcher_colors.xml'), 'w').write(
    f'<?xml version="1.0" encoding="utf-8"?>\n<resources>\n    <color name="ic_launcher_background">{BG}</color>\n</resources>\n')

# контрольный лист для глаз (не входит в сборку)
if os.environ.get('ICON_PREVIEW'):
    big = Image.open(os.path.join(HERE, 'appicon.png')).convert('RGBA')
    sheet = Image.new('RGBA', (1024 + 560 * 2, 1024), 'white')
    sheet.alpha_composite(big, (0, 0))
    mask = Image.new('L', (432, 432), 0)
    ImageDraw.Draw(mask).ellipse((72, 72, 360, 360), fill=255)  # видимая часть ≈ 72 dp из 108
    for i, (layer, bgc) in enumerate((('ic_launcher_foreground.png', BG), ('ic_launcher_monochrome.png', '#3A4A5A'))):
        f = Image.open(os.path.join(res, 'mipmap-xxxhdpi', layer)).convert('RGBA')
        b = Image.new('RGBA', (432, 432), bgc); b.alpha_composite(f)
        c = Image.new('RGBA', (432, 432), (255, 255, 255, 0)); c.paste(b, (0, 0), mask)
        sheet.alpha_composite(c, (1040 + i * 500, 40))
    for i, sz in enumerate((64, 48, 32, 24, 16)):
        sm = Image.open(os.path.join(HERE, 'hicolor', f'{sz}x{sz}', 'apps', 'app.familyplanner.png')).convert('RGBA')
        sheet.alpha_composite(sm, (1100 + i * 110, 600))
    r = Image.open(os.path.join(res, 'mipmap-xxxhdpi', 'ic_launcher_round.png')).convert('RGBA')
    sheet.alpha_composite(r, (1100, 740))
    sheet.save(os.environ['ICON_PREVIEW'])
