package market

import (
	"context"
	"time"
)

// Active is one entry of the market's most-active stocks list.
type Active struct {
	Symbol     string `json:"symbol"`
	Volume     int64  `json:"volume"`
	TradeCount int64  `json:"trade_count"`
}

// Mover is a top gainer or loser for the current (or, before the open, the
// previous) trading day.
type Mover struct {
	Symbol        string  `json:"symbol"`
	PercentChange float64 `json:"percent_change"`
	Change        float64 `json:"change"`
	Price         float64 `json:"price"`
}

// Movers holds the gainers and losers lists.
type Movers struct {
	Gainers     []Mover   `json:"gainers"`
	Losers      []Mover   `json:"losers"`
	LastUpdated time.Time `json:"last_updated"`
}

// ScreenerProvider is implemented by providers that offer market-wide
// screener lists (read-only).
type ScreenerProvider interface {
	MostActives(ctx context.Context, by string, top int) ([]Active, time.Time, error)
	Movers(ctx context.Context, top int) (Movers, error)
}

// Screener returns the provider as a ScreenerProvider when it supports it.
func (s *Service) Screener() (ScreenerProvider, bool) {
	sp, ok := s.p.(ScreenerProvider)
	return sp, ok
}

// Provider returns the underlying data provider (read-only).
func (s *Service) Provider() Provider { return s.p }
