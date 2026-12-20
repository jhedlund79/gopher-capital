// Package money holds the integer-cents type used for all accounting.
// Market data prices stay float64 (D-014); anything that touches cash,
// cost basis, fills or P&L is converted to Cents at the boundary with an
// explicit rounding direction (D-023).
package money

import (
	"fmt"
	"math"
)

// Cents is an amount of US dollars in whole cents.
type Cents int64

// Dollars returns the amount as a float for display only.
func (c Cents) Dollars() float64 { return float64(c) / 100 }

// String formats as -$1,234.56 style without separators: "$12.34", "-$0.05".
func (c Cents) String() string {
	sign := ""
	v := int64(c)
	if v < 0 {
		sign, v = "-", -v
	}
	return fmt.Sprintf("%s$%d.%02d", sign, v/100, v%100)
}

// eps absorbs binary floating point noise (e.g. 1.005*100 = 100.49999...).
const eps = 1e-6

// Up converts a dollar price to cents, rounding up (worst case for a buyer).
func Up(d float64) Cents { return Cents(math.Ceil(d*100 - eps)) }

// Down converts a dollar price to cents, rounding down (worst case for a seller).
func Down(d float64) Cents { return Cents(math.Floor(d*100 + eps)) }

// Nearest converts a dollar amount to cents, rounding half away from zero.
func Nearest(d float64) Cents { return Cents(math.Round(d * 100)) }

// FromDollars converts whole dollars (e.g. configuration) to cents.
func FromDollars(d int64) Cents { return Cents(d * 100) }

// MulBpsUp returns ceil(c * bps / 10000) for c >= 0.
func MulBpsUp(c Cents, bps float64) Cents {
	if c <= 0 || bps <= 0 {
		return 0
	}
	return Cents(math.Ceil(float64(c)*bps/10000 - eps))
}

// Min returns the smaller amount.
func Min(a, b Cents) Cents {
	if a < b {
		return a
	}
	return b
}

// Max returns the larger amount.
func Max(a, b Cents) Cents {
	if a > b {
		return a
	}
	return b
}
