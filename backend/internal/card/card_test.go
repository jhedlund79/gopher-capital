package card

import (
	"bytes"
	"image"
	"image/png"
	"os"
	"strings"
	"testing"

	"github.com/jhedlund79/gopher-capital/backend/internal/reports"
)

// Sample is a made-up day. CARD_OUT=file saves the picture for a look.
func sample() reports.DaySummary {
	spy := 0.0031
	return reports.DaySummary{Date: "2026-12-23", SPY: &spy, Running: []reports.Running{
		{Name: "Trading run", Date: "2026-12-23", Start: 100000, Before: 99870, Value: 99610, Notes: []string{"2 trades (1 won)"}},
		{Name: "S&P 500", Date: "2026-12-23", Start: 100000, Before: 100120, Value: 100430},
		{Name: "ARKK", Date: "2026-12-23", Start: 100000, Before: 99400, Value: 100790},
	}}
}

func TestPNG(t *testing.T) {
	b, err := PNG(sample())
	if err != nil {
		t.Fatal(err)
	}
	if p := os.Getenv("CARD_OUT"); p != "" {
		if err := os.WriteFile(p, b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	img, err := png.Decode(bytes.NewReader(b))
	if err != nil || img.Bounds().Dx() != width*scale {
		t.Fatalf("%v %v", img.Bounds(), err)
	}
	three := img.Bounds().Dy()

	d := sample()
	d.Running[0].Name = strings.Repeat("Very long name ", 10)
	d.Running[1].Date = "2026-12-22"
	d.Running[1].Name, d.Running[1].Value = "🚀 Moon 股票 Łódź", 12500000
	d.Running[2].Date, d.Running[2].Name = "", "🚀"
	d.Running = append(d.Running, reports.Running{Name: "Huge", Date: d.Date, Start: 100000, Before: 1000, Value: 12500000})
	for len(d.Running) < 25 {
		d.Running = append(d.Running, d.Running[1])
	}
	if b, err = PNG(d); err != nil {
		t.Fatal(err)
	}
	if p := os.Getenv("CARD_OUT"); p != "" {
		_ = os.WriteFile(p+".long.png", b, 0o644)
	}
	if img, err = png.Decode(bytes.NewReader(b)); err != nil || img.Bounds().Dy() != three+(maxRows-3)*rowH*scale {
		t.Fatalf("25 strategies: %v %v", img.Bounds(), err)
	}
	if len(b) > 2_000_000 {
		t.Errorf("%d bytes; ntfy.sh takes 2 MB", len(b))
	}
}

func TestDollars(t *testing.T) {
	for in, want := range map[string]string{"$995.10": "$995.10", "$1004.30": "$1,004.30", "-$1234567.00": "-$1,234,567.00"} {
		if got := dollars(in); got != want {
			t.Errorf("%s: %s, want %s", in, got, want)
		}
	}
}

func TestNamesAndWideChanges(t *testing.T) {
	f, err := load()
	if err != nil {
		t.Fatal(err)
	}
	for in, want := range map[string]string{"🚀 Moon 股票 Łódź": "Moon Łódź", "股票 🚀": "", "S&P 500": "S&P 500"} {
		if got := drawable(f.medium, in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
	for _, v := range []float64{124, -124, 11.5} {
		c := &canvas{img: image.NewRGBA(image.Rect(0, 0, 200*scale, 40*scale))}
		c.change(f, 150, 30, v)
		for x := range (150 - changeW - 1) * scale {
			for y := range 40 * scale {
				if c.img.RGBAAt(x, y).A != 0 {
					t.Fatalf("%v reaches %d points left", v, 150-x/scale)
				}
			}
		}
	}
}
