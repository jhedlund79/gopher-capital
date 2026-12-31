// Package market defines market-data types, the provider interface, trading
// calendar logic, data validation and the service that syncs and caches
// market data in SQLite. It never places orders.
package market

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Feed identifies the market-data feed a datum came from.
type Feed string

const (
	FeedIEX Feed = "iex" // free tier: IEX exchange only (~2-3% of US volume)
	FeedSIP Feed = "sip" // consolidated tape (paid)
)

// Timeframe is a bar size such as "5Min", "1Hour" or "1Day".
type Timeframe string

var timeframeRE = regexp.MustCompile(`^([1-9][0-9]?)(Min|Hour|Day)$`)

// Duration returns the length of one bar. Day bars are treated as 24h for
// alignment purposes only.
func (tf Timeframe) Duration() (time.Duration, error) {
	m := timeframeRE.FindStringSubmatch(string(tf))
	if m == nil {
		return 0, fmt.Errorf("unsupported timeframe %q (want e.g. 5Min, 1Hour, 1Day)", tf)
	}
	n, _ := strconv.Atoi(m[1])
	switch m[2] {
	case "Min":
		if n > 59 {
			return 0, fmt.Errorf("unsupported timeframe %q", tf)
		}
		return time.Duration(n) * time.Minute, nil
	case "Hour":
		if n > 23 {
			return 0, fmt.Errorf("unsupported timeframe %q", tf)
		}
		return time.Duration(n) * time.Hour, nil
	default:
		if n != 1 {
			return 0, fmt.Errorf("unsupported timeframe %q", tf)
		}
		return 24 * time.Hour, nil
	}
}

// Intraday reports whether bars are shorter than a day.
func (tf Timeframe) Intraday() bool { return !strings.HasSuffix(string(tf), "Day") }

// Bar is one OHLCV candle. Start is the bar's open time in UTC.
type Bar struct {
	Symbol     string    `json:"symbol"`
	Timeframe  Timeframe `json:"timeframe"`
	Start      time.Time `json:"start"`
	Open       float64   `json:"open"`
	High       float64   `json:"high"`
	Low        float64   `json:"low"`
	Close      float64   `json:"close"`
	Volume     int64     `json:"volume"`
	TradeCount int64     `json:"trade_count"`
	VWAP       float64   `json:"vwap"`
	Feed       Feed      `json:"feed"`
}

// End returns the time the bar closes.
func (b Bar) End() time.Time {
	d, err := b.Timeframe.Duration()
	if err != nil {
		return b.Start
	}
	return b.Start.Add(d)
}

// Quote is a top-of-book NBBO (SIP) or IEX-only quote.
type Quote struct {
	Symbol      string    `json:"symbol"`
	Time        time.Time `json:"time"`
	BidPrice    float64   `json:"bid_price"`
	BidSize     int64     `json:"bid_size"`
	BidExchange string    `json:"bid_exchange"`
	AskPrice    float64   `json:"ask_price"`
	AskSize     int64     `json:"ask_size"`
	AskExchange string    `json:"ask_exchange"`
	Conditions  []string  `json:"conditions"`
	Tape        string    `json:"tape"`
	Feed        Feed      `json:"feed"`
}

// Mid returns the bid/ask midpoint.
func (q Quote) Mid() float64 { return (q.BidPrice + q.AskPrice) / 2 }

// Spread returns ask minus bid.
func (q Quote) Spread() float64 { return q.AskPrice - q.BidPrice }

// Asset is reference data for a tradable instrument.
type Asset struct {
	Symbol     string
	Name       string
	Exchange   string
	Class      string
	Status     string
	Tradable   bool
	ProviderID string
	// NotFractionable means the broker takes orders for whole shares only.
	NotFractionable bool
}

// Session is one regular trading session.
type Session struct {
	Date       string    `json:"date"`  // YYYY-MM-DD in exchange local time
	Open       time.Time `json:"open"`  // UTC
	Close      time.Time `json:"close"` // UTC
	EarlyClose bool      `json:"early_close"`
}

// BarsRequest asks for bars for several symbols over [Start, End].
type BarsRequest struct {
	Symbols   []string
	Timeframe Timeframe
	Start     time.Time
	End       time.Time
	Feed      Feed
	// Adjustment is the corporate-action adjustment: "" or "raw" (stored
	// bars and the simulation), "all" (splits and dividends; long-term
	// research only, never stored).
	Adjustment string
}

// Provider is a read-only market-data source. Implementations must never
// place, modify or cancel orders.
type Provider interface {
	Name() string
	Bars(ctx context.Context, req BarsRequest) (map[string][]Bar, error)
	LatestQuotes(ctx context.Context, symbols []string, feed Feed) (map[string]Quote, error)
	Asset(ctx context.Context, symbol string) (Asset, error)
	Calendar(ctx context.Context, start, end time.Time) ([]Session, error)
}
