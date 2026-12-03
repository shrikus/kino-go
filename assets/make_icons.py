"""Build KinoGo's icons from assets/icon-source.png: python3 assets/make_icons.py [out-dir]

Writes into out-dir (default assets/build):
  icon-<n>.png       square app icons (the lit doorway and the walker), 48…512
  banner-<w>.png     Android TV banners (16:9, the scene wide, "KinoGo" on the dark side)
  favicon-<n>.png    browser tab icons
  readme-icon.png    the icon with rounded corners for README (copied to docs/images/icon.png)
The Android app (android/) takes the icons and banners into its res/; the web client takes icon-192/512 and
favicon-32/64.
"""
import os
import sys

from PIL import Image, ImageDraw, ImageFont

HERE = os.path.dirname(os.path.abspath(__file__))
src = Image.open(os.path.join(HERE, 'icon-source.png')).convert('RGB')
out = sys.argv[1] if len(sys.argv) > 1 else os.path.join(HERE, 'build')
os.makedirs(out, exist_ok=True)

# the square: the doorway's lit edge and the walker, a little to the left of the centre (1254 px source)
box = (150, 130, 150 + 980, 130 + 980)
square = src.crop(box)
for n in (48, 64, 96, 128, 192, 256, 512):
    square.resize((n, n), Image.LANCZOS).save(os.path.join(out, f'icon-{n}.png'), optimize=True)
for n in (32, 64):
    square.resize((n, n), Image.LANCZOS).save(os.path.join(out, f'favicon-{n}.png'), optimize=True)

# README: the square with rounded corners on a transparent ground (GitHub shows it on light and dark pages)
n = 256
mask = Image.new('L', (n * 4, n * 4), 0)
ImageDraw.Draw(mask).rounded_rectangle((0, 0, n * 4 - 1, n * 4 - 1), radius=int(n * 4 * 0.22), fill=255)
rounded = square.resize((n, n), Image.LANCZOS).convert('RGBA')
rounded.putalpha(mask.resize((n, n), Image.LANCZOS))
rounded.save(os.path.join(out, 'readme-icon.png'), optimize=True)

# the banner: 16:9 of the scene, the name in the dark top left corner
font_path = os.path.join(HERE, 'Manrope-ExtraBold.ttf')
wide = src.crop((0, 300, 1254, 300 + 705))  # 1254 x 705 ~ 16:9
for w, h in ((320, 180), (640, 360)):
    b = wide.resize((w, h), Image.LANCZOS)
    d = ImageDraw.Draw(b)
    font = ImageFont.truetype(font_path, int(h * 0.17)) if os.path.exists(font_path) else ImageFont.load_default()
    d.text((int(w * 0.06), int(h * 0.07)), 'KinoGo', font=font, fill=(255, 255, 255))
    b.save(os.path.join(out, f'banner-{w}.png'), optimize=True)
print('icons in', out)
