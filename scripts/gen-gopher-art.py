#!/usr/bin/env python3
"""Generate docs/images/gopher-traders.svg, the README banner.

Run from the repository root: python3 scripts/gen-gopher-art.py  (stdlib only).

Original artwork: Go gophers studying a trading desk (candlestick chart,
watchlist, ticker tape). The Go gopher was designed by Renee French (CC BY 3.0);
the flat, bold-outline style is a nod to Ashley McNamara's gopher art
(github.com/ashleymcnamara/gophers). No image from that repository is copied.
The prices shown are made up.
"""
import random
from pathlib import Path

OUT = Path(__file__).resolve().parent.parent / "docs" / "images" / "gopher-traders.svg"

W, H = 1200, 560
INK = "#1c1917"          # outlines
FUR = "#7fd3e6"          # gopher blue
FUR_DARK = "#5bb8cf"
MUZZLE = "#f4d6a8"
NOSE = "#3b2a20"
BG = "#18181b"           # zinc-900, matches the dashboard's dark theme
PANEL = "#27272a"
SCREEN = "#0c0c0e"
GRID = "#2a2a2e"
UP, DOWN = "#22c55e", "#ef4444"
TEXT, MUTED = "#e4e4e7", "#a1a1aa"
MONO = "ui-monospace, SFMono-Regular, Menlo, Consolas, monospace"

out: list[str] = []


def add(s: str) -> None:
    out.append(s)


# ---------------------------------------------------------------- gopher parts

def arm(points, paw=True):
    """A stubby arm along a polyline in local gopher coordinates."""
    d = "M" + " L".join(f"{x},{y}" for x, y in points)
    add(f'<path d="{d}" fill="none" stroke="{INK}" stroke-width="34" '
        'stroke-linecap="round" stroke-linejoin="round"/>')
    add(f'<path d="{d}" fill="none" stroke="{FUR}" stroke-width="24" '
        'stroke-linecap="round" stroke-linejoin="round"/>')
    if paw:
        x, y = points[-1]
        add(f'<circle cx="{x}" cy="{y}" r="13" fill="{MUZZLE}" stroke="{INK}" stroke-width="4"/>')


def eye(cx, cy, rx, ry, look):
    lx, ly = look
    add(f'<ellipse cx="{cx}" cy="{cy}" rx="{rx}" ry="{ry}" fill="#fff" stroke="{INK}" stroke-width="5"/>')
    px, py = cx + lx * rx * 0.55, cy + ly * ry * 0.5
    add(f'<circle cx="{px:.1f}" cy="{py:.1f}" r="{rx * 0.24:.1f}" fill="{INK}"/>')
    add(f'<circle cx="{px - rx * 0.08:.1f}" cy="{py - rx * 0.09:.1f}" r="{rx * 0.07:.1f}" fill="#fff"/>')


def face(look):
    # big, slightly bulging eyes that meet in the middle
    eye(-50, 22, 46, 42, look)
    eye(50, 22, 46, 42, look)
    # small snout: teeth, muzzle, nose
    add(f'<rect x="-9" y="72" width="18" height="17" rx="3" fill="#fff" stroke="{INK}" stroke-width="4"/>')
    add(f'<line x1="0" y1="75" x2="0" y2="88" stroke="{INK}" stroke-width="3"/>')
    add(f'<ellipse cx="0" cy="66" rx="20" ry="13" fill="{MUZZLE}" stroke="{INK}" stroke-width="4.5"/>')
    add(f'<ellipse cx="0" cy="60" rx="9" ry="6" fill="{NOSE}"/>')


def ears():
    for x in (-62, 62):
        add(f'<circle cx="{x}" cy="-26" r="14" fill="{FUR}" stroke="{INK}" stroke-width="5"/>')
        add(f'<circle cx="{x}" cy="-26" r="6" fill="{FUR_DARK}"/>')


# short, round, bean-shaped body (about as wide as it is tall)
BODY = ("M-96,40 C-100,-28 -55,-38 0,-38 C55,-38 100,-28 96,40 "
        "L100,128 C103,176 62,184 0,184 C-62,184 -103,176 -100,128 Z")
SHADE = "M-80,10 C-90,60 -88,130 -70,165 C-82,160 -92,140 -92,110 L-90,40 C-90,20 -86,12 -80,10 Z"


def gopher_body(look):
    ears()
    add(f'<path d="{BODY}" fill="{FUR}" stroke="{INK}" stroke-width="5" stroke-linejoin="round"/>')
    add(f'<path d="{SHADE}" fill="{FUR_DARK}" opacity=".8"/>')
    add('<path d="M70,-14 C80,-6 86,6 88,18" fill="none" stroke="#fff" stroke-width="6" '
        'stroke-linecap="round" opacity=".55"/>')
    face(look)


def feet():
    for x in (-46, 46):
        add(f'<ellipse cx="{x}" cy="186" rx="28" ry="12" fill="{MUZZLE}" stroke="{INK}" stroke-width="5"/>')


def open_g(x, y, s=1.0, flip=False):
    sx = -s if flip else s
    add(f'<g transform="translate({x},{y}) scale({sx},{s})">')


def close_g():
    add("</g>")


# ---------------------------------------------------------------- scene parts

def ticker_tape():
    add(f'<rect x="0" y="0" width="{W}" height="52" fill="{PANEL}"/>')
    add(f'<line x1="0" y1="52" x2="{W}" y2="52" stroke="#3f3f46" stroke-width="2"/>')
    items = [("GOPH", "142.18", "+2.41%", True), ("CHAN", "88.02", "+0.87%", True),
             ("MUTX", "31.55", "-1.12%", False), ("SLCE", "204.90", "+3.05%", True),
             ("DEFR", "57.33", "-0.44%", False), ("GORT", "12.76", "+6.20%", True),
             ("PNIC", "9.81", "-4.70%", False)]
    x = 24
    for sym, px, chg, up in items[:5]:
        col = UP if up else DOWN
        arrow = "▲" if up else "▼"
        add(f'<text x="{x}" y="33" font-family="{MONO}" font-size="17" fill="{TEXT}">'
            f'<tspan font-weight="700">{sym}</tspan> <tspan fill="{MUTED}">{px}</tspan> '
            f'<tspan fill="{col}">{arrow} {chg}</tspan></text>')
        x += (len(sym) + len(px) + len(chg) + 4) * 10.3 + 34


def monitor(x0, y0, x1, y1, stand_to):
    cx = (x0 + x1) / 2
    add(f'<path d="M{cx - 14},{y1} L{cx - 22},{stand_to} L{cx + 22},{stand_to} L{cx + 14},{y1} Z" '
        f'fill="#3f3f46" stroke="{INK}" stroke-width="4"/>')
    add(f'<rect x="{cx - 60}" y="{stand_to - 8}" width="120" height="12" rx="6" fill="#52525b" stroke="{INK}" stroke-width="4"/>')
    add(f'<rect x="{x0}" y="{y0}" width="{x1 - x0}" height="{y1 - y0}" rx="14" fill="#09090b" stroke="#52525b" stroke-width="4"/>')
    add(f'<rect x="{x0 + 12}" y="{y0 + 12}" width="{x1 - x0 - 24}" height="{y1 - y0 - 24}" rx="6" fill="{SCREEN}"/>')


def candles(x0, y0, x1, y1, n=26, seed=7):
    rng = random.Random(seed)
    price, bars = 100.0, []
    for i in range(n):
        drift = 0.9 if i > n * 0.35 else -0.3
        o = price
        c = o + rng.gauss(drift, 2.2)
        hi = max(o, c) + abs(rng.gauss(0, 1.2))
        lo = min(o, c) - abs(rng.gauss(0, 1.2))
        bars.append((o, hi, lo, c))
        price = c
    lo_all = min(b[2] for b in bars)
    hi_all = max(b[1] for b in bars)
    chart_bottom = y1 - 46  # room for volume

    def py(v):
        return chart_bottom - (v - lo_all) / (hi_all - lo_all) * (chart_bottom - y0 - 8)

    for gy in range(4):
        yy = y0 + 8 + gy * (chart_bottom - y0 - 8) / 3
        add(f'<line x1="{x0}" y1="{yy:.1f}" x2="{x1}" y2="{yy:.1f}" stroke="{GRID}" stroke-width="1.5"/>')
    step = (x1 - x0) / n
    closes = []
    for i, (o, hi, lo, c) in enumerate(bars):
        cx = x0 + step * (i + 0.5)
        col = UP if c >= o else DOWN
        add(f'<line x1="{cx:.1f}" y1="{py(hi):.1f}" x2="{cx:.1f}" y2="{py(lo):.1f}" stroke="{col}" stroke-width="2"/>')
        top, bot = py(max(o, c)), py(min(o, c))
        add(f'<rect x="{cx - step * 0.32:.1f}" y="{top:.1f}" width="{step * 0.64:.1f}" '
            f'height="{max(bot - top, 2):.1f}" fill="{col}"/>')
        vol = 8 + rng.random() * 26
        add(f'<rect x="{cx - step * 0.32:.1f}" y="{y1 - vol:.1f}" width="{step * 0.64:.1f}" '
            f'height="{vol:.1f}" fill="{col}" opacity=".35"/>')
        closes.append((cx, c))
    # 5-bar moving average
    pts = []
    for i in range(4, n):
        avg = sum(c for _, c in closes[i - 4:i + 1]) / 5
        pts.append(f"{closes[i][0]:.1f},{py(avg):.1f}")
    add(f'<polyline points="{" ".join(pts)}" fill="none" stroke="#e4e4e7" stroke-width="2.5" '
        'stroke-dasharray="6 4" opacity=".8"/>')


def chart_screen(x0, y0, x1, y1):
    add(f'<text x="{x0}" y="{y0 + 14}" font-family="{MONO}" font-size="16" fill="{TEXT}" font-weight="700">GOPH · 5m</text>')
    add(f'<text x="{x0 + 112}" y="{y0 + 14}" font-family="{MONO}" font-size="16" fill="{UP}">▲ +2.41%</text>')
    add(f'<text x="{x1}" y="{y0 + 14}" font-family="{MONO}" font-size="13" fill="{MUTED}" text-anchor="end">SMA 5 ┄</text>')
    candles(x0, y0 + 26, x1, y1)


def watchlist(x0, y0, x1, y1):
    add(f'<text x="{x0}" y="{y0 + 14}" font-family="{MONO}" font-size="16" fill="{TEXT}" font-weight="700">WATCHLIST</text>')
    rows = [("GOPH", "142.18", "+2.41%", True), ("CHAN", "88.02", "+0.87%", True),
            ("MUTX", "31.55", "-1.12%", False), ("SLCE", "204.90", "+3.05%", True),
            ("GORT", "12.76", "+6.20%", True), ("PNIC", "9.81", "-4.70%", False)]
    rng = random.Random(3)
    rh = (y1 - y0 - 30) / len(rows)
    for i, (sym, px, chg, up) in enumerate(rows):
        y = y0 + 30 + i * rh
        col = UP if up else DOWN
        if i % 2 == 0:
            add(f'<rect x="{x0 - 6}" y="{y:.1f}" width="{x1 - x0 + 12}" height="{rh:.1f}" fill="#18181b"/>')
        ty = y + rh / 2 + 5
        add(f'<text x="{x0}" y="{ty:.1f}" font-family="{MONO}" font-size="14" fill="{TEXT}">{sym}</text>')
        add(f'<text x="{x0 + 116}" y="{ty:.1f}" font-family="{MONO}" font-size="14" fill="{MUTED}" text-anchor="end">{px}</text>')
        # sparkline
        v, pts = 0.0, []
        for k in range(12):
            v += rng.gauss(0.5 if up else -0.5, 1)
            pts.append((x0 + 128 + k * 5.5, v))
        lo, hi = min(p[1] for p in pts), max(p[1] for p in pts)
        sp = " ".join(f"{px_:.1f},{y + rh - 6 - (pv - lo) / ((hi - lo) or 1) * (rh - 12):.1f}" for px_, pv in pts)
        add(f'<polyline points="{sp}" fill="none" stroke="{col}" stroke-width="2"/>')
        add(f'<text x="{x1}" y="{ty:.1f}" font-family="{MONO}" font-size="14" fill="{col}" text-anchor="end">{chg}</text>')


def desk():
    add(f'<rect x="220" y="398" width="800" height="22" rx="4" fill="#52525b" stroke="{INK}" stroke-width="4"/>')
    add(f'<rect x="240" y="420" width="760" height="34" fill="#3f3f46" stroke="{INK}" stroke-width="4"/>')
    add(f'<text x="620" y="443" font-family="{MONO}" font-size="15" fill="{MUTED}" text-anchor="middle" '
        'letter-spacing="3">MICROTRADER AI · SIMULATED</text>')
    for x in (262, 960):
        add(f'<rect x="{x}" y="454" width="18" height="78" fill="#3f3f46" stroke="{INK}" stroke-width="4"/>')


def magnifier(hx, hy, lx, ly, r=46):
    add(f'<line x1="{hx}" y1="{hy}" x2="{lx}" y2="{ly}" stroke="{INK}" stroke-width="16" stroke-linecap="round"/>')
    add(f'<line x1="{hx}" y1="{hy}" x2="{lx}" y2="{ly}" stroke="#a16207" stroke-width="9" stroke-linecap="round"/>')
    add(f'<circle cx="{lx}" cy="{ly}" r="{r}" fill="#ffffff" fill-opacity=".14" stroke="#d4d4d8" stroke-width="9"/>')
    add(f'<circle cx="{lx}" cy="{ly}" r="{r + 5}" fill="none" stroke="{INK}" stroke-width="3"/>')
    add(f'<path d="M{lx - r * 0.55},{ly - r * 0.2} A{r * 0.6},{r * 0.6} 0 0 1 {lx - r * 0.1},{ly - r * 0.6}" '
        'fill="none" stroke="#fff" stroke-width="5" stroke-linecap="round" opacity=".7"/>')


def mug(x, y):
    add(f'<path d="M{x + 40},{y + 12} c22,0 22,30 0,30" fill="none" stroke="{INK}" stroke-width="12"/>')
    add(f'<path d="M{x + 40},{y + 12} c22,0 22,30 0,30" fill="none" stroke="#fafafa" stroke-width="5"/>')
    add(f'<rect x="{x}" y="{y}" width="46" height="54" rx="7" fill="#fafafa" stroke="{INK}" stroke-width="5"/>')
    add(f'<text x="{x + 23}" y="{y + 36}" font-family="{MONO}" font-size="22" font-weight="700" '
        f'fill="{UP}" text-anchor="middle">▲</text>')
    for dx in (12, 30):
        add(f'<path d="M{x + dx},{y - 8} c-8,-10 8,-16 0,-28" fill="none" stroke="{MUTED}" '
            'stroke-width="3" stroke-linecap="round" opacity=".8"/>')


# ---------------------------------------------------------------- compose

def build() -> str:
    add(f'<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 {W} {H}" width="{W}" height="{H}" '
        'role="img" aria-label="Go gophers studying stock charts and a watchlist on a trading desk">')
    add("<title>Gopher trading desk</title>")
    add(f'<rect width="{W}" height="{H}" rx="24" fill="{BG}"/>')
    add(f'<clipPath id="card"><rect width="{W}" height="{H}" rx="24"/></clipPath>')
    add('<g clip-path="url(#card)">')
    ticker_tape()
    # floor
    add(f'<rect x="0" y="530" width="{W}" height="30" fill="#141416"/>')
    add(f'<line x1="0" y1="530" x2="{W}" y2="530" stroke="#3f3f46" stroke-width="2"/>')

    # small gopher peeking over the watchlist monitor (drawn before the monitor)
    open_g(860, 106, 0.45)
    ears()
    add(f'<path d="{BODY}" fill="{FUR}" stroke="{INK}" stroke-width="6"/>')
    face((-0.5, 0.6))
    close_g()

    desk()
    monitor(250, 96, 650, 340, 398)
    chart_screen(276, 118, 624, 316)
    monitor(690, 130, 1000, 340, 398)
    watchlist(716, 150, 974, 318)

    # paws of the peeking gopher, over the monitor's top edge
    for px in (828, 892):
        add(f'<ellipse cx="{px}" cy="132" rx="12" ry="8" fill="{MUZZLE}" stroke="{INK}" stroke-width="3.5"/>')

    # left gopher with a magnifying glass on the chart
    open_g(145, 330, 1.0)
    add('<ellipse cx="0" cy="190" rx="115" ry="11" fill="#000" opacity=".35"/>')
    gopher_body((0.8, -0.3))
    feet()
    arm([(88, 95), (120, 72), (150, 45)])            # raised arm, holds the glass
    close_g()
    magnifier(295, 375, 352, 292)

    # right gopher with a coffee mug, pointing at the watchlist
    open_g(1055, 330, 1.0)
    add('<ellipse cx="0" cy="190" rx="115" ry="11" fill="#000" opacity=".35"/>')
    gopher_body((-0.8, -0.3))
    feet()
    arm([(-88, 95), (-122, 70), (-145, 45)])         # pointing arm
    close_g()
    mug(1088, 412)
    open_g(1055, 330, 1.0)
    arm([(92, 125), (96, 100)])                      # holds the mug
    close_g()

    add("</g>")
    add("</svg>")
    return "\n".join(out) + "\n"


if __name__ == "__main__":
    OUT.parent.mkdir(parents=True, exist_ok=True)
    OUT.write_text(build(), encoding="utf-8")
    print(f"wrote {OUT}")
