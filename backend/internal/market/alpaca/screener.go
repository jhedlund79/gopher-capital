package alpaca

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/market"
)

var _ market.ScreenerProvider = (*Client)(nil)

// MostActives returns the most active stocks ranked by "volume" or "trades"
// (GET /v1beta1/screener/stocks/most-actives). top is clamped to 1..100.
func (c *Client) MostActives(ctx context.Context, by string, top int) ([]market.Active, time.Time, error) {
	if by != "trades" {
		by = "volume"
	}
	q := url.Values{}
	q.Set("by", by)
	q.Set("top", strconv.Itoa(clamp(top, 1, 100)))
	var resp struct {
		MostActives []market.Active `json:"most_actives"`
		LastUpdated time.Time       `json:"last_updated"`
	}
	if err := c.get(ctx, c.cfg.DataURL, "/v1beta1/screener/stocks/most-actives", q, &resp); err != nil {
		return nil, time.Time{}, fmt.Errorf("most actives: %w", err)
	}
	return resp.MostActives, resp.LastUpdated.UTC(), nil
}

// Movers returns the top gainers and losers (GET
// /v1beta1/screener/stocks/movers). top is clamped to 1..50. Before the
// open the lists still show the previous trading day.
func (c *Client) Movers(ctx context.Context, top int) (market.Movers, error) {
	q := url.Values{}
	q.Set("top", strconv.Itoa(clamp(top, 1, 50)))
	var resp market.Movers
	if err := c.get(ctx, c.cfg.DataURL, "/v1beta1/screener/stocks/movers", q, &resp); err != nil {
		return market.Movers{}, fmt.Errorf("movers: %w", err)
	}
	resp.LastUpdated = resp.LastUpdated.UTC()
	return resp, nil
}

func clamp(v, lo, hi int) int { return max(lo, min(hi, v)) }
