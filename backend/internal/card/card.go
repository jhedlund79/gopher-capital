// Package card draws the daily summary as a picture for the phone, in the
// dashboard's dark theme (D-076). The colors are the shadcn/ui tokens of
// frontend/src/index.css; change them there and here together.
package card

import (
	"bytes"
	_ "embed"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
	"strings"
	"sync"
	"time"

	xdraw "golang.org/x/image/draw"
	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/math/fixed"
	"golang.org/x/image/vector"

	"github.com/jhedlund79/gopher-capital/backend/internal/reports"
)

// Inter with Latin letters only and digits of equal width (license beside it).
var (
	//go:embed assets/Inter-Regular.ttf
	regularTTF []byte
	//go:embed assets/Inter-Medium.ttf
	mediumTTF []byte
	//go:embed assets/Inter-SemiBold.ttf
	semiboldTTF []byte
	//go:embed assets/gopher-face-96.png
	logoPNG []byte
)

var (
	background = color.RGBA{0x0a, 0x0a, 0x0a, 0xff}
	surface    = color.RGBA{0x17, 0x17, 0x17, 0xff}
	border     = color.RGBA{0x2e, 0x2e, 0x2e, 0xff} // white at 10% on surface
	foreground = color.RGBA{0xfa, 0xfa, 0xfa, 0xff}
	muted      = color.RGBA{0xa1, 0xa1, 0xa1, 0xff}
	positive   = color.RGBA{0x4d, 0xd0, 0x99, 0xff}
	negative   = color.RGBA{0xf5, 0x73, 0x77, 0xff}
)

// Sizes are in points of a 400 point wide phone, drawn at 3 pixels each.
const (
	scale   = 3
	width   = 400
	margin  = 16
	pad     = 16
	headH   = 72 // logo, name and date
	columnH = 36 // column titles
	rowH    = 60
	footH   = 44
	totalX  = width - margin - pad // right edges of the columns
	todayX  = totalX - 78
	changeW = 68 // the most a change may take
	// maxRows keeps the picture readable; the rest is a count.
	maxRows = 12
)

type fonts struct {
	regular, medium, semibold *opentype.Font
	logo                      image.Image
}

var load = sync.OnceValues(func() (f fonts, err error) {
	for _, x := range []struct {
		to  **opentype.Font
		ttf []byte
	}{{&f.regular, regularTTF}, {&f.medium, mediumTTF}, {&f.semibold, semiboldTTF}} {
		if *x.to, err = opentype.Parse(x.ttf); err != nil {
			return f, err
		}
	}
	f.logo, err = png.Decode(bytes.NewReader(logoPNG))
	return f, err
})

// PNG draws the summary.
func PNG(d reports.DaySummary) ([]byte, error) {
	f, err := load()
	if err != nil {
		return nil, fmt.Errorf("card assets: %w", err)
	}
	day, err := time.Parse(time.DateOnly, d.Date)
	if err != nil {
		return nil, err
	}
	rows, more := d.Running, 0
	if len(rows) > maxRows {
		rows, more = rows[:maxRows], len(rows)-maxRows
	}
	tableH := columnH + rowH*len(rows)
	if d.SPY != nil {
		tableH += footH
	}
	c := &canvas{img: image.NewRGBA(image.Rect(0, 0, width*scale, (headH+tableH+footH)*scale))}
	draw.Draw(c.img, c.img.Bounds(), image.NewUniform(background), image.Point{}, draw.Src)

	xdraw.CatmullRom.Scale(c.img, image.Rect(margin*scale, 18*scale, (margin+36)*scale, 54*scale), f.logo, f.logo.Bounds(), draw.Over, nil)
	c.text(f.semibold, 17, margin+46, 34, foreground, "Gopher Capital")
	c.text(f.regular, 13, margin+46, 52, muted, "Daily summary")
	c.right(f.medium, 13, width-margin, 34, foreground, day.Format("Mon, Jan 2"))
	c.right(f.regular, 13, width-margin, 52, muted, "Market close")

	c.box(margin, headH, width-2*margin, float64(tableH), 14, border)
	c.box(margin+1, headH+1, width-2*margin-2, float64(tableH)-2, 13, surface)
	y := float64(headH)
	c.text(f.medium, 12, margin+pad, y+23, muted, "Strategy")
	c.right(f.medium, 12, todayX, y+23, muted, "Today")
	c.right(f.medium, 12, totalX, y+23, muted, "Total")
	y += columnH
	for i, r := range rows {
		c.line(y)
		name := drawable(f.medium, r.Name)
		if name == "" {
			name = fmt.Sprintf("Strategy %d", i+1)
		}
		c.text(f.medium, 15, margin+pad, y+26, foreground, c.fit(f.medium, 15, name, todayX-changeW-8-margin-pad))
		today, ok := r.Today(d.Date)
		if ok {
			c.change(f, todayX, y+26, today)
		} else {
			c.right(f.medium, 15, todayX, y+26, muted, "–")
		}
		c.change(f, totalX, y+26, r.Total())
		sub := strings.Join(append([]string{dollars(r.Value.String())}, r.Remarks(d.Date)...), " · ")
		c.text(f.regular, 13, margin+pad, y+46, muted, c.fit(f.regular, 13, sub, totalX-margin-pad))
		y += rowH
	}
	if d.SPY != nil {
		c.line(y)
		c.text(f.regular, 13, margin+pad, y+27, muted, "Market (SPY)")
		c.right(f.medium, 13, todayX, y+27, muted, signed(*d.SPY))
		y += footH
	}
	foot := d.Money()
	if more > 0 {
		foot = fmt.Sprintf("%d more in the app. ", more) + foot
	}
	c.text(f.regular, 12, margin, y+26, muted, foot)

	var out bytes.Buffer
	if err := png.Encode(&out, c.img); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// dollars adds thousands separators to "$1234.56".
func dollars(s string) string {
	i := strings.IndexByte(s, '$') + 1
	n := strings.IndexByte(s, '.')
	if n < 0 {
		n = len(s)
	}
	for n -= 3; n > i; n -= 3 {
		s = s[:n] + "," + s[n:]
	}
	return s
}

// signed uses a real minus sign, as the dashboard does.
func signed(x float64) string { return strings.Replace(reports.SignedPct(x), "-", "−", 1) }

type canvas struct{ img *image.RGBA }

func (c *canvas) face(f *opentype.Font, size float64) font.Face {
	// NewFace fails only on options it does not know.
	face, _ := opentype.NewFace(f, &opentype.FaceOptions{Size: size * scale, DPI: 72, Hinting: font.HintingNone})
	return face
}

func (c *canvas) text(f *opentype.Font, size, x, y float64, col color.Color, s string) {
	d := font.Drawer{Dst: c.img, Src: image.NewUniform(col), Face: c.face(f, size),
		Dot: fixed.Point26_6{X: fixed.Int26_6(math.Round(x * scale * 64)), Y: fixed.Int26_6(math.Round(y * scale * 64))}}
	d.DrawString(s)
}

func (c *canvas) width(f *opentype.Font, size float64, s string) float64 {
	return float64(font.MeasureString(c.face(f, size), s)) / 64 / scale
}

func (c *canvas) right(f *opentype.Font, size, x, y float64, col color.Color, s string) {
	c.text(f, size, x-c.width(f, size, s), y, col, s)
}

func (c *canvas) change(f fonts, x, y, v float64) {
	s, col := signed(v), foreground
	switch {
	case s == "+0.0%":
		s, col = "0.0%", muted
	case v > 0:
		col = positive
	case v < 0:
		col = negative
	}
	size := 15.0
	for size > 6 && c.width(f.medium, size, s) > changeW {
		size -= 0.5
	}
	c.right(f.medium, size, x, y, col, s)
}

// drawable leaves out what the font has no picture for, such as emoji.
func drawable(f *opentype.Font, s string) string {
	var buf sfnt.Buffer
	s = strings.Map(func(r rune) rune {
		if i, err := f.GlyphIndex(&buf, r); err != nil || i == 0 {
			return -1
		}
		return r
	}, s)
	return strings.Join(strings.Fields(s), " ")
}

// fit shortens s to at most w points.
func (c *canvas) fit(f *opentype.Font, size float64, s string, w float64) string {
	if c.width(f, size, s) <= w {
		return s
	}
	r := []rune(s)
	for len(r) > 0 && c.width(f, size, string(r)+"…") > w {
		r = r[:len(r)-1]
	}
	return strings.TrimRight(string(r), " ·,") + "…"
}

func (c *canvas) line(y float64) {
	draw.Draw(c.img, image.Rect((margin+1)*scale, int(y*scale), (width-margin-1)*scale, int(y*scale)+scale), image.NewUniform(border), image.Point{}, draw.Src)
}

// box fills a rectangle with round corners.
func (c *canvas) box(x, y, w, h, r float64, col color.Color) {
	b := c.img.Bounds()
	z := vector.NewRasterizer(b.Dx(), b.Dy())
	p := func(px, py float64) (float32, float32) { return float32(px * scale), float32(py * scale) }
	const k = 0.5523 // of the radius, for a quarter circle
	corner := func(x1, y1, x2, y2, x3, y3 float64) {
		ax, ay := p(x1, y1)
		bx, by := p(x2, y2)
		cx, cy := p(x3, y3)
		z.CubeTo(ax, ay, bx, by, cx, cy)
	}
	z.MoveTo(p(x+r, y))
	z.LineTo(p(x+w-r, y))
	corner(x+w-r+k*r, y, x+w, y+r-k*r, x+w, y+r)
	z.LineTo(p(x+w, y+h-r))
	corner(x+w, y+h-r+k*r, x+w-r+k*r, y+h, x+w-r, y+h)
	z.LineTo(p(x+r, y+h))
	corner(x+r-k*r, y+h, x, y+h-r+k*r, x, y+h-r)
	z.LineTo(p(x, y+r))
	corner(x, y+r-k*r, x+r-k*r, y, x+r, y)
	z.ClosePath()
	z.Draw(c.img, b, image.NewUniform(col), image.Point{})
}
