package market

import "context"

// Probe checks that the market-data provider answers with the configured
// keys by fetching one latest quote (a read-only GET). It stores nothing.
func (s *Service) Probe(ctx context.Context) error {
	_, err := s.p.LatestQuotes(ctx, []string{"SPY"}, s.cfg.Feed)
	return err
}
