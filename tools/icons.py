# /// script
# dependencies = ["pillow"]
# ///
"""Draws every icon from one shape: a smooth stone with a strap above and below, and two lines of a message on it.
Run: uv run tools/icons.py"""
from pathlib import Path
from PIL import Image, ImageDraw

root = Path(__file__).resolve().parent.parent
VIOLET, SAND, CLEAR = (90, 45, 130, 255), (255, 226, 178, 255), (0, 0, 0, 0)


def stone(size, scale, fill, lines):
    """The shape in the middle of a square, drawn large and scaled down. scale: how much of the square it fills."""
    n = size * 8
    im = Image.new("RGBA", (n, n), CLEAR)
    d = ImageDraw.Draw(im)

    def bar(l, t, r, b, radius):
        box = tuple(n * (0.5 + (v - 0.5) * scale) for v in (l, t, r, b))
        return box, n * radius * scale

    for t, b in ((0.0, 0.13), (0.87, 1.0)):
        box, radius = bar(0.32, t, 0.68, b, 0.03)
        d.rounded_rectangle(box, radius=radius, fill=fill)
    for spot, colour in (((0.06, 0.18, 0.94, 0.82, 0.27), fill), ((0.27, 0.36, 0.73, 0.45, 0.045), lines), ((0.27, 0.55, 0.56, 0.64, 0.045), lines)):
        box, radius = bar(*spot)
        d.rounded_rectangle(box, radius=radius, fill=colour)
    return im.resize((size, size), Image.LANCZOS)


def app_icon(size):
    im = Image.new("RGBA", (size, size), VIOLET)
    im.alpha_composite(stone(size, 0.62, SAND, VIOLET))
    return im.convert("RGB")


def save(im, path):
    path = root / path
    path.parent.mkdir(parents=True, exist_ok=True)
    im.save(path)


for s in (192, 512):
    save(app_icon(s), f"bridge/web/icon-{s}.png")

# Watch launcher: 25x25, black on transparent without grey pixels, so drawn by hand
menu = Image.new("RGBA", (25, 25), CLEAR)
d = ImageDraw.Draw(menu)
for y in (0, 22):
    d.rectangle((8, y, 16, y + 2), fill="black")
d.rounded_rectangle((1, 4, 23, 20), radius=6, fill="black")
d.rectangle((6, 9, 18, 10), fill=CLEAR)
d.rectangle((6, 14, 13, 15), fill=CLEAR)
save(menu, "watch/resources/images/menu_icon.png")

for folder, launcher, status in (("mdpi", 48, 24), ("xhdpi", 96, 48), ("xxhdpi", 144, 72), ("xxxhdpi", 192, 96)):
    save(app_icon(launcher), f"android/app/src/main/res/mipmap-{folder}/ic_launcher.png")
    save(stone(status, 0.9, (255, 255, 255, 255), CLEAR), f"android/app/src/main/res/drawable-{folder}/ic_message.png")
