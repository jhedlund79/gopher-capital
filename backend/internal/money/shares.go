package money

import (
	"fmt"
	"math"
	"math/bits"
	"strconv"
	"strings"
)

// Shares is a share quantity in millionths of a share (micro-shares), so
// fractional positions are exact integers (D-028). 1 share = ShareUnit.
type Shares int64

// ShareUnit is one whole share.
const ShareUnit Shares = 1_000_000

// WholeShares converts a whole number of shares.
func WholeShares(n int64) Shares { return Shares(n) * ShareUnit }

// SharesFromFloat converts a share count (e.g. a quote's displayed size),
// rounding down to the nearest micro-share.
func SharesFromFloat(f float64) Shares {
	if f <= 0 {
		return 0
	}
	return Shares(math.Floor(f*float64(ShareUnit) + 1e-6))
}

// Float returns the quantity in shares (display only).
func (q Shares) Float() float64 { return float64(q) / float64(ShareUnit) }

// String formats the quantity with up to 6 decimals and no trailing zeros.
func (q Shares) String() string {
	sign := ""
	v := int64(q)
	if v < 0 {
		sign, v = "-", -v
	}
	whole, frac := v/int64(ShareUnit), v%int64(ShareUnit)
	if frac == 0 {
		return fmt.Sprintf("%s%d", sign, whole)
	}
	return strings.TrimRight(fmt.Sprintf("%s%d.%06d", sign, whole, frac), "0")
}

// MarshalJSON writes the quantity as a decimal number of shares.
func (q Shares) MarshalJSON() ([]byte, error) { return []byte(q.String()), nil }

// UnmarshalJSON reads a decimal number of shares.
func (q *Shares) UnmarshalJSON(b []byte) error {
	f, err := strconv.ParseFloat(strings.Trim(string(b), `"`), 64)
	if err != nil {
		return fmt.Errorf("shares: %w", err)
	}
	*q = Shares(math.Round(f * float64(ShareUnit)))
	return nil
}

// mulDiv returns a*b/d for non-negative values, rounding up if up is set.
func mulDiv(a, b, d uint64, up bool) uint64 {
	hi, lo := bits.Mul64(a, b)
	if hi >= d { // result would overflow; cannot happen for realistic money
		return math.MaxInt64
	}
	quo, rem := bits.Div64(hi, lo, d)
	if up && rem > 0 {
		quo++
	}
	return quo
}

// ValueUp is price × quantity rounded up to a cent (what a buyer pays).
func ValueUp(price Cents, q Shares) Cents {
	if price <= 0 || q <= 0 {
		return 0
	}
	return Cents(mulDiv(uint64(price), uint64(q), uint64(ShareUnit), true))
}

// ValueDown is price × quantity rounded down to a cent (what a seller gets).
func ValueDown(price Cents, q Shares) Cents {
	if price <= 0 || q <= 0 {
		return 0
	}
	return Cents(mulDiv(uint64(price), uint64(q), uint64(ShareUnit), false))
}

// SharesFor is how many micro-shares budget buys at price (rounded down).
func SharesFor(budget, price Cents) Shares {
	if budget <= 0 || price <= 0 {
		return 0
	}
	return Shares(mulDiv(uint64(budget), uint64(ShareUnit), uint64(price), false))
}

// Prorate returns total × part / whole, rounded down (e.g. the share of a
// position's cost basis that a partial sale removes).
func Prorate(total Cents, part, whole Shares) Cents {
	if total <= 0 || part <= 0 || whole <= 0 {
		return 0
	}
	if part >= whole {
		return total
	}
	return Cents(mulDiv(uint64(total), uint64(part), uint64(whole), false))
}
