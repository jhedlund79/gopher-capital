#!/usr/bin/env python3
"""Generate the monochrome dashboard icons in frontend/public/icons.

Run from the repository root: python3 scripts/gen-icons.py  (needs Pillow).
The mark is a rising line on a black rounded square; the SVG and the PNGs
are drawn from the same coordinates (512 x 512 design grid).
"""
from pathlib import Path

from PIL import Image, ImageDraw

OUT = Path(__file__).resolve().parent.parent / "frontend" / "public" / "icons"
LINE = [(112, 352), (200, 264), (272, 316), (392, 184)]
DOT, DOT_R, STROKE, RADIUS = (392, 184), 34, 40, 112
BG, FG = "#0a0a0a", "#fafafa"


def svg() -> str:
    pts = " ".join(f"{x},{y}" for x, y in LINE)
    return (
        '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 512 512">'
        f'<rect width="512" height="512" rx="{RADIUS}" fill="{BG}"/>'
        f'<polyline points="{pts}" fill="none" stroke="{FG}" stroke-width="{STROKE}" stroke-linecap="round" stroke-linejoin="round"/>'
        f'<circle cx="{DOT[0]}" cy="{DOT[1]}" r="{DOT_R}" fill="{FG}"/>'
        "</svg>\n"
    )


def png(size: int, maskable: bool = False) -> Image.Image:
    k = 4  # draw large, then downscale for anti-aliasing
    s = 512 * k
    img = Image.new("RGBA", (s, s), (0, 0, 0, 0))
    d = ImageDraw.Draw(img)
    if maskable:
        d.rectangle([0, 0, s, s], fill=BG)
        scale, off = 0.72 * k, 512 * k * 0.14  # keep the mark in the safe zone
    else:
        d.rounded_rectangle([0, 0, s - 1, s - 1], radius=RADIUS * k, fill=BG)
        scale, off = k, 0
    pts = [(x * scale + off, y * scale + off) for x, y in LINE]
    w = int(STROKE * scale)
    d.line(pts, fill=FG, width=w, joint="curve")
    for x, y in (pts[0], pts[-1]):  # round caps
        d.ellipse([x - w / 2, y - w / 2, x + w / 2, y + w / 2], fill=FG)
    cx, cy, r = DOT[0] * scale + off, DOT[1] * scale + off, DOT_R * scale
    d.ellipse([cx - r, cy - r, cx + r, cy + r], fill=FG)
    return img.resize((size, size), Image.LANCZOS)


def main() -> None:
    OUT.mkdir(parents=True, exist_ok=True)
    (OUT / "icon.svg").write_text(svg())
    png(192).save(OUT / "icon-192.png", optimize=True)
    png(512).save(OUT / "icon-512.png", optimize=True)
    png(512, maskable=True).save(OUT / "icon-maskable-512.png", optimize=True)
    # Apple touch icons are shown without transparency: use the full-bleed variant.
    png(180, maskable=True).convert("RGB").save(OUT / "apple-touch-icon.png", optimize=True)
    png(32).save(OUT / "favicon-32.png", optimize=True)


if __name__ == "__main__":
    main()
