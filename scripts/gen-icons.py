#!/usr/bin/env python3
"""Generate the app icons in frontend/public/icons from Jason's gopher art.

Run from the repository root: python3 scripts/gen-icons.py  (needs Pillow).
Large icons show the whole picture. The browser tab and the sidebar logo are
tiny, so they show a close-up of the face, and stay transparent so there is no
white box in dark mode. The installed-app icons sit on a white tile, because
the system shows one icon in both modes. File names differ from the previous
icon set so browsers do not keep showing a cached old icon.
"""
from pathlib import Path

from PIL import Image, ImageChops, ImageDraw

ROOT = Path(__file__).resolve().parent.parent
SOURCE = ROOT / "docs" / "images" / "app-icon-source.png"
OUT = ROOT / "frontend" / "public" / "icons"
BG = "#ffffff"
RADIUS = 112 / 512  # corner radius as a share of the tile
FACE = (215, 95, 805, 685)  # close-up, in source pixels
FULL = (43, 65, 969, 991)  # gopher and chart, trimmed to a square
CLEAR = (0, 0, 0, 0)
MASKABLE_SCALE = 0.76  # keeps the gopher inside the maskable safe zone


def tile(art: Image.Image, size: int, scale: float = 1.0, rounded: bool = True, bg: str | tuple[int, int, int, int] = BG) -> Image.Image:
    k = 4  # round the corners at a larger size for anti-aliasing
    img = Image.new("RGBA", (size, size), bg)
    inner = round(size * scale)
    off = (size - inner) // 2
    img.alpha_composite(art.resize((inner, inner), Image.LANCZOS), (off, off))
    if rounded:
        mask = Image.new("L", (size * k, size * k), 0)
        ImageDraw.Draw(mask).rounded_rectangle([0, 0, size * k - 1, size * k - 1], radius=RADIUS * size * k, fill=255)
        img.putalpha(ImageChops.multiply(img.getchannel("A"), mask.resize((size, size), Image.LANCZOS)))
    return img


def main() -> None:
    OUT.mkdir(parents=True, exist_ok=True)
    art = Image.open(SOURCE).convert("RGBA")
    face, full = art.crop(FACE), art.crop(FULL)
    tile(face, 32, bg=CLEAR).save(OUT / "gopher-favicon-32.png", optimize=True)
    # Browsers that ignore the icon links ask for /favicon.ico; 16, 32 and 48 px in one file.
    tile(face, 48, bg=CLEAR).save(OUT.parent / "favicon.ico", sizes=[(16, 16), (32, 32), (48, 48)])
    tile(face, 96, bg=CLEAR).save(OUT / "gopher-face-96.png", optimize=True)
    tile(full, 192, 0.9).save(OUT / "gopher-192.png", optimize=True)
    tile(full, 512, 0.9).save(OUT / "gopher-512.png", optimize=True)
    tile(full, 512, MASKABLE_SCALE, rounded=False).convert("RGB").save(OUT / "gopher-maskable-512.png", optimize=True)
    # Apple touch icons are shown without transparency; iOS and macOS round them.
    tile(full, 180, 0.92, rounded=False).convert("RGB").save(OUT / "gopher-apple-touch.png", optimize=True)


if __name__ == "__main__":
    main()
