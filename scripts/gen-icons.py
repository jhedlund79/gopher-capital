#!/usr/bin/env python3
"""Generate the monochrome dashboard icons in frontend/public/icons.

Run from the repository root: python3 scripts/gen-icons.py  (needs Pillow).
The mark is "Chip chart" (Jason's pick, D-032): a chip outline with pins and a
rising line, on a black rounded square. Coordinates are the 24 x 24 grid of
frontend/src/components/AppLogo.tsx; the SVG and the PNGs use the same ones.
"""
from pathlib import Path

from PIL import Image, ImageDraw

OUT = Path(__file__).resolve().parent.parent / "frontend" / "public" / "icons"
BG, FG = "#0a0a0a", "#fafafa"
RADIUS = 112  # corner radius of the 512 x 512 tile

CHIP = (5, 5, 19, 19, 2.5)  # x0, y0, x1, y1, corner radius
PINS = [((9, 2), (9, 5)), ((15, 2), (15, 5)), ((9, 19), (9, 22)), ((15, 19), (15, 22)),
        ((2, 9), (5, 9)), ((2, 15), (5, 15)), ((19, 9), (22, 9)), ((19, 15), (22, 15))]
LINE = [(8, 15), (11, 12), (13, 14), (16, 10)]
W_CHIP, W_LINE = 1.6, 1.8

# Grid units -> 512 px: the mark fills ~80% of the tile (plain icons) or sits
# inside the maskable safe zone.
PLAIN = (17.0, 52.0)  # scale, offset
MASKABLE = (13.0, 100.0)


def svg() -> str:
    scale, off = PLAIN
    x0, y0, x1, y1, r = CHIP
    pins = "".join(f"M{a[0]} {a[1]}L{b[0]} {b[1]}" for a, b in PINS)
    line = "M" + "L".join(f"{x} {y}" for x, y in LINE)
    return (
        '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 512 512">'
        f'<rect width="512" height="512" rx="{RADIUS}" fill="{BG}"/>'
        f'<g transform="translate({off:g} {off:g}) scale({scale:g})" fill="none" stroke="{FG}" stroke-linecap="round" stroke-linejoin="round">'
        f'<rect x="{x0}" y="{y0}" width="{x1 - x0}" height="{y1 - y0}" rx="{r}" stroke-width="{W_CHIP}"/>'
        f'<path d="{pins}" stroke-width="{W_CHIP}"/>'
        f'<path d="{line}" stroke-width="{W_LINE}"/>'
        "</g></svg>\n"
    )


def stroke(d: ImageDraw.ImageDraw, pts, w: float) -> None:
    """A polyline with round caps and joins."""
    d.line(pts, fill=FG, width=round(w))
    for x, y in pts:
        d.ellipse([x - w / 2, y - w / 2, x + w / 2, y + w / 2], fill=FG)


def png(size: int, maskable: bool = False) -> Image.Image:
    k = 4  # draw large, then downscale for anti-aliasing
    s = 512 * k
    img = Image.new("RGBA", (s, s), (0, 0, 0, 0))
    d = ImageDraw.Draw(img)
    if maskable:
        d.rectangle([0, 0, s, s], fill=BG)
    else:
        d.rounded_rectangle([0, 0, s - 1, s - 1], radius=RADIUS * k, fill=BG)
    scale, off = MASKABLE if maskable else PLAIN
    u = scale * k

    def p(x: float, y: float) -> tuple[float, float]:
        return (x * u + off * k, y * u + off * k)

    x0, y0, x1, y1, r = CHIP
    wc = W_CHIP * u
    a, b = p(x0, y0), p(x1, y1)
    # Outline centred on the rect edge, like an SVG stroke.
    d.rounded_rectangle([a[0] - wc / 2, a[1] - wc / 2, b[0] + wc / 2, b[1] + wc / 2], radius=(r + W_CHIP / 2) * u, fill=FG)
    d.rounded_rectangle([a[0] + wc / 2, a[1] + wc / 2, b[0] - wc / 2, b[1] - wc / 2], radius=(r - W_CHIP / 2) * u, fill=BG)
    for q0, q1 in PINS:
        stroke(d, [p(*q0), p(*q1)], wc)
    stroke(d, [p(x, y) for x, y in LINE], W_LINE * u)
    return img.resize((size, size), Image.LANCZOS)


def main() -> None:
    OUT.mkdir(parents=True, exist_ok=True)
    (OUT / "icon.svg").write_text(svg())
    png(192).save(OUT / "icon-192.png")
    png(512).save(OUT / "icon-512.png")
    png(512, maskable=True).save(OUT / "icon-maskable-512.png")
    # Apple touch icons are shown without transparency: use the full-bleed variant.
    png(180, maskable=True).convert("RGB").save(OUT / "apple-touch-icon.png")
    png(32).save(OUT / "favicon-32.png")


if __name__ == "__main__":
    main()
