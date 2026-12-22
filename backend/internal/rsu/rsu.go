// Package rsu tracks company stock from restricted stock units (D-069): what
// vested and when, its cost basis (the market price at vest), how long each
// lot has been held, and how large a part of the savings it makes up.
//
// The owner types the data in or imports a file they downloaded themselves.
// Nothing connects to an employer or brokerage account, no login or account
// number is stored, and nothing here reaches the local AI, the alerts or a
// broker. Tax figures are estimates for orientation, not tax advice.
package rsu

import (
	"errors"
	"fmt"
	"math"
	"math/bits"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jhedlund79/gopher-capital/backend/internal/money"
)

// Price is a share price in millionths of a dollar: prices at vest are often
// quoted with four decimals.
type Price int64

const priceUnit = 1_000_000

// PriceFromFloat converts a positive price in dollars.
func PriceFromFloat(f float64) Price { return Price(math.Round(f * priceUnit)) }

// MarshalJSON writes dollars as a decimal number.
func (p Price) MarshalJSON() ([]byte, error) { return money.Shares(p).MarshalJSON() }

// UnmarshalJSON reads dollars.
func (p *Price) UnmarshalJSON(b []byte) error {
	var q money.Shares
	if err := q.UnmarshalJSON(b); err != nil {
		return fmt.Errorf("price: %w", err)
	}
	*p = Price(q)
	return nil
}

// value is price × quantity, rounded to the nearest cent.
func value(p Price, q money.Shares) money.Cents {
	if p <= 0 || q <= 0 {
		return 0
	}
	const perCent = priceUnit / 100 * uint64(money.ShareUnit)
	hi, lo := bits.Mul64(uint64(p), uint64(q))
	lo, carry := bits.Add64(lo, perCent/2, 0)
	hi += carry
	if hi >= perCent {
		return math.MaxInt64
	}
	quo, _ := bits.Div64(hi, lo, perCent)
	return money.Cents(quo)
}

// Vest is one release of shares, past or scheduled.
type Vest struct {
	ID       int64        `json:"id"`
	Date     string       `json:"date"` // YYYY-MM-DD
	Grant    string       `json:"grant"`
	Shares   money.Shares `json:"shares"`   // before tax withholding
	Withheld money.Shares `json:"withheld"` // kept back for taxes
	// WithheldKnown tells 0 withheld from not known yet.
	WithheldKnown bool   `json:"withheld_known"`
	Price         Price  `json:"price"`  // market price at vest; 0 = not known
	Source        string `json:"source"` // manual | import
	Key           string `json:"-"`
	Saved         string `json:"-"` // New York date the number of shares was entered or changed, set by the store
}

// Sale is shares of one vest that were sold.
type Sale struct {
	ID       int64        `json:"id"`
	VestID   int64        `json:"vest_id"`
	Date     string       `json:"date"`
	Shares   money.Shares `json:"shares"`
	Proceeds money.Cents  `json:"proceeds_cents"`
	Source   string       `json:"source"`
	Key      string       `json:"-"`
}

// Settings is what the owner tells us besides the vests.
type Settings struct {
	Symbol string `json:"symbol"`
	// OtherSavings is everything else saved or invested; nil = not entered.
	OtherSavings *money.Cents `json:"other_savings_cents"`
}

// Quote is the latest closing price.
type Quote struct {
	Price Price  `json:"price"`
	Date  string `json:"date"` // "" = none yet
}

const (
	maxShares money.Shares = 10_000_000 * money.ShareUnit
	maxPrice  Price        = 1_000_000 * priceUnit
	maxCents  money.Cents  = 100_000_000_000 // $1 billion
	maxGrant               = 80
)

var symbolRE = regexp.MustCompile(`^[A-Z][A-Z.]{0,9}$`)

func checkDate(s string) (time.Time, error) {
	t, err := time.Parse(time.DateOnly, s)
	if err != nil || t.Year() < 1980 || t.Year() > 2100 {
		return time.Time{}, fmt.Errorf("%q is not a valid date (YYYY-MM-DD)", s)
	}
	return t, nil
}

// Validate checks one vest.
func (v *Vest) Validate() error {
	v.Grant = strings.TrimSpace(v.Grant)
	v.WithheldKnown = v.WithheldKnown || v.Withheld != 0
	if _, err := checkDate(v.Date); err != nil {
		return err
	}
	switch {
	case v.Shares <= 0 || v.Shares > maxShares:
		return errors.New("shares must be more than 0")
	case v.Withheld < 0 || v.Withheld > v.Shares:
		return errors.New("shares withheld for taxes must be between 0 and the shares vested")
	case v.Price < 0 || v.Price > maxPrice:
		return errors.New("the price at vest must be 0 (unknown) or more")
	case utf8.RuneCountInString(v.Grant) > maxGrant:
		return fmt.Errorf("the grant name can have at most %d characters", maxGrant)
	}
	return nil
}

// Validate checks one sale by itself; checkSales checks it against its vest.
func (s Sale) Validate() error {
	if _, err := checkDate(s.Date); err != nil {
		return err
	}
	if s.Shares <= 0 || s.Shares > maxShares {
		return errors.New("shares sold must be more than 0")
	}
	if s.Proceeds < 0 || s.Proceeds > maxCents {
		return errors.New("proceeds must be 0 or more")
	}
	return nil
}

// checkSales refuses sales before the vest or of more shares than were kept.
func checkSales(v Vest, sales []Sale) error {
	var sold money.Shares
	for _, s := range sales {
		if s.VestID != v.ID {
			continue
		}
		if s.Date < v.Date {
			return fmt.Errorf("a sale on %s is before the vest on %s", s.Date, v.Date)
		}
		sold += s.Shares
	}
	if sold > v.Shares-v.Withheld {
		return fmt.Errorf("the %s vest has %s shares after tax withholding, but sales of %s", v.Date, v.Shares-v.Withheld, sold)
	}
	return nil
}

// Validate normalises and checks the settings.
func (s *Settings) Validate() error {
	s.Symbol = strings.ToUpper(strings.TrimSpace(s.Symbol))
	if !symbolRE.MatchString(s.Symbol) {
		return fmt.Errorf("%q is not a valid ticker", s.Symbol)
	}
	if s.OtherSavings != nil && (*s.OtherSavings < 0 || *s.OtherSavings > maxCents) {
		return errors.New("other savings must be 0 or more")
	}
	return nil
}

// Lot is a vest with everything worked out for today.
type Lot struct {
	Vest
	Upcoming bool         `json:"upcoming"`
	Sold     money.Shares `json:"sold"`
	Held     money.Shares `json:"held"`
	// Income is what counted as pay at vest (all shares × price).
	Income money.Cents `json:"income_cents"`
	// Basis, Value and Gain are for the shares still held. Gain is nil when
	// either price is unknown.
	Basis money.Cents  `json:"basis_cents"`
	Value money.Cents  `json:"value_cents"`
	Gain  *money.Cents `json:"gain_cents"`
	// LongTermOn is the first day a sale counts as long-term.
	LongTermOn string `json:"long_term_on"`
	LongTerm   bool   `json:"long_term"`
	DaysToLong int    `json:"days_to_long_term"`
	NeedsPrice bool   `json:"needs_price"`
	Sales      []Sold `json:"sales"`
}

// Sold is a sale with its result.
type Sold struct {
	Sale
	Gain     *money.Cents `json:"gain_cents"`
	LongTerm bool         `json:"long_term"`
}

// Totals add up the lots.
type Totals struct {
	Held          money.Shares `json:"held"`
	Value         money.Cents  `json:"value_cents"`
	Basis         money.Cents  `json:"basis_cents"`
	LongTermHeld  money.Shares `json:"long_term_held"`
	LongTermGain  money.Cents  `json:"long_term_gain_cents"`
	ShortTermHeld money.Shares `json:"short_term_held"`
	ShortTermGain money.Cents  `json:"short_term_gain_cents"`
	// MissingPrice counts held lots without a price at vest; their gain is
	// left out of the gains above.
	MissingPrice int `json:"missing_price"`
	// MissingWithheld counts held vests whose shares withheld are not known
	// yet: all their shares count as held.
	MissingWithheld int `json:"missing_withheld"`
	// Upcoming is before tax withholding.
	UpcomingShares money.Shares `json:"upcoming_shares"`
	UpcomingValue  money.Cents  `json:"upcoming_value_cents"`
	NextVest       string       `json:"next_vest,omitempty"`
	// Share is the held value ÷ (held value + other savings), nil until both
	// a price and the other savings are known.
	Share *float64 `json:"share_of_savings"`
}

// View is GET /api/v1/rsu.
type View struct {
	Settings   Settings `json:"settings"`
	Quote      Quote    `json:"quote"`
	QuoteError string   `json:"quote_error,omitempty"`
	SplitNote  string   `json:"split_note,omitempty"`
	Today      string   `json:"today"`
	Lots       []Lot    `json:"lots"` // newest vest first
	Totals     Totals   `json:"totals"`
}

// longTermOn is the first day a sale is long-term: held for more than a
// year, counted from the day after the vest (IRS Topic 409).
func longTermOn(vest time.Time) time.Time {
	next := vest.AddDate(0, 0, 1)
	y := time.Date(next.Year()+1, next.Month(), next.Day(), 0, 0, 0, 0, time.UTC)
	return y
}

// Compute works out every lot and the totals for the date today.
func Compute(set Settings, q Quote, vests []Vest, sales []Sale, today string) (View, error) {
	now, err := checkDate(today)
	if err != nil {
		return View{}, err
	}
	v := View{Settings: set, Quote: q, Today: today, Lots: []Lot{}}
	t := &v.Totals
	for _, x := range vests {
		d, err := checkDate(x.Date)
		if err != nil {
			return View{}, err
		}
		long := longTermOn(d)
		l := Lot{Vest: x, Upcoming: x.Date > today, LongTermOn: long.Format(time.DateOnly), Sales: []Sold{}, Income: value(x.Price, x.Shares)}
		if l.Upcoming {
			t.UpcomingShares += x.Shares
			t.UpcomingValue += value(q.Price, x.Shares)
			if t.NextVest == "" || x.Date < t.NextVest {
				t.NextVest = x.Date
			}
			v.Lots = append(v.Lots, l)
			continue
		}
		for _, s := range sales {
			if s.VestID != x.ID {
				continue
			}
			l.Sold += s.Shares
			r := Sold{Sale: s, LongTerm: s.Date >= l.LongTermOn}
			if x.Price > 0 {
				g := s.Proceeds - value(x.Price, s.Shares)
				r.Gain = &g
			}
			l.Sales = append(l.Sales, r)
		}
		l.Held = max(0, x.Shares-x.Withheld-l.Sold)
		l.LongTerm = !now.Before(long)
		if !l.LongTerm {
			l.DaysToLong = int(math.Round(long.Sub(now).Hours() / 24))
		}
		l.NeedsPrice = x.Price == 0
		l.Basis, l.Value = value(x.Price, l.Held), value(q.Price, l.Held)
		if x.Price > 0 && q.Price > 0 {
			g := l.Value - l.Basis
			l.Gain = &g
		}
		t.Held, t.Value, t.Basis = t.Held+l.Held, t.Value+l.Value, t.Basis+l.Basis
		if l.Held > 0 {
			if l.NeedsPrice {
				t.MissingPrice++
			}
			if !x.WithheldKnown {
				t.MissingWithheld++
			}
			var g money.Cents
			if l.Gain != nil {
				g = *l.Gain
			}
			if l.LongTerm {
				t.LongTermHeld, t.LongTermGain = t.LongTermHeld+l.Held, t.LongTermGain+g
			} else {
				t.ShortTermHeld, t.ShortTermGain = t.ShortTermHeld+l.Held, t.ShortTermGain+g
			}
		}
		v.Lots = append(v.Lots, l)
	}
	sort.SliceStable(v.Lots, func(a, b int) bool { return v.Lots[a].Date > v.Lots[b].Date })
	if set.OtherSavings != nil && q.Price > 0 {
		if all := t.Value + *set.OtherSavings; all > 0 {
			s := float64(t.Value) / float64(all)
			t.Share = &s
		}
	}
	return v, nil
}
