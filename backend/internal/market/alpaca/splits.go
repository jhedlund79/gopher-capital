package alpaca

import (
	"context"
	"errors"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/jhedlund79/microtrader-ai/backend/internal/market"
)

type apiSplit struct {
	Symbol  string  `json:"symbol"`
	ExDate  string  `json:"ex_date"`
	OldRate float64 `json:"old_rate"`
	NewRate float64 `json:"new_rate"`
}

// Splits lists forward and reverse splits for symbols with an ex-date (or
// process date) between from and to, from the corporate actions endpoint
// (GET only).
func (c *Client) Splits(ctx context.Context, symbols []string, from, to time.Time) ([]market.Split, error) {
	if len(symbols) == 0 {
		return nil, nil
	}
	q := url.Values{}
	q.Set("symbols", strings.Join(symbols, ","))
	q.Set("types", "forward_split,reverse_split")
	q.Set("start", from.UTC().Format("2006-01-02"))
	q.Set("end", to.UTC().Format("2006-01-02"))
	q.Set("limit", "1000")
	var out []market.Split
	for page := 0; ; page++ {
		if page > 50 {
			return nil, errors.New("alpaca: too many pages of corporate actions")
		}
		var resp struct {
			CorporateActions struct {
				Forward []apiSplit `json:"forward_splits"`
				Reverse []apiSplit `json:"reverse_splits"`
			} `json:"corporate_actions"`
			NextPageToken *string `json:"next_page_token"`
		}
		if err := c.get(ctx, c.cfg.DataURL, "/v1/corporate-actions", q, &resp); err != nil {
			return nil, err
		}
		add := func(list []apiSplit, reverse bool) {
			for _, s := range list {
				if s.Symbol == "" || s.ExDate == "" {
					continue // incomplete announcement: no ex-date yet
				}
				out = append(out, market.Split{Symbol: strings.ToUpper(s.Symbol), ExDate: s.ExDate, OldRate: s.OldRate,
					NewRate: s.NewRate, Reverse: reverse})
			}
		}
		add(resp.CorporateActions.Forward, false)
		add(resp.CorporateActions.Reverse, true)
		if resp.NextPageToken == nil || *resp.NextPageToken == "" {
			break
		}
		q.Set("page_token", *resp.NextPageToken)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].ExDate != out[j].ExDate {
			return out[i].ExDate < out[j].ExDate
		}
		return out[i].Symbol < out[j].Symbol
	})
	return out, nil
}
