package market

import (
	"context"
	"time"
)

// Split is a forward or reverse stock split. Bars are stored unadjusted
// (adjustment=raw), so prices before ExDate are on the old share basis.
type Split struct {
	Symbol  string  `json:"symbol"`
	ExDate  string  `json:"ex_date"` // YYYY-MM-DD
	OldRate float64 `json:"old_rate"`
	NewRate float64 `json:"new_rate"`
	Reverse bool    `json:"reverse"`
}

// Ratio is new shares per old share (4 for a 4-for-1 split).
func (s Split) Ratio() float64 {
	if s.OldRate <= 0 {
		return 0
	}
	return s.NewRate / s.OldRate
}

// SplitProvider lists stock splits (read-only).
type SplitProvider interface {
	Splits(ctx context.Context, symbols []string, from, to time.Time) ([]Split, error)
}

// Splits returns the provider's split source, if it has one.
func (s *Service) Splits() (SplitProvider, bool) {
	sp, ok := s.p.(SplitProvider)
	return sp, ok
}
