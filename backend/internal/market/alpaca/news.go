package alpaca

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/market"
)

var _ market.NewsProvider = (*Client)(nil)

// newsPageLimit is the API maximum per page.
const newsPageLimit = 50

type apiNews struct {
	ID        int64     `json:"id"`
	Headline  string    `json:"headline"`
	Author    string    `json:"author"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
	Summary   string    `json:"summary"`
	URL       *string   `json:"url"`
	Symbols   []string  `json:"symbols"`
	Source    string    `json:"source"`
}

// News returns recent articles for the symbols, newest first (GET
// /v1beta1/news). Article bodies are not requested. limit caps the total
// (1..200); pagination stops there to stay rate-limit friendly.
func (c *Client) News(ctx context.Context, symbols []string, since time.Time, limit int) ([]market.NewsArticle, error) {
	if len(symbols) == 0 {
		return []market.NewsArticle{}, nil
	}
	limit = clamp(limit, 1, 200)
	q := url.Values{}
	q.Set("symbols", strings.Join(symbols, ","))
	if !since.IsZero() {
		q.Set("start", since.UTC().Format(time.RFC3339))
	}
	q.Set("sort", "desc")
	q.Set("include_content", "false")
	q.Set("limit", strconv.Itoa(min(limit, newsPageLimit)))
	out := []market.NewsArticle{}
	for len(out) < limit {
		var resp struct {
			News          []apiNews `json:"news"`
			NextPageToken *string   `json:"next_page_token"`
		}
		if err := c.get(ctx, c.cfg.DataURL, "/v1beta1/news", q, &resp); err != nil {
			return nil, fmt.Errorf("news: %w", err)
		}
		for _, n := range resp.News {
			a := market.NewsArticle{ID: n.ID, Headline: n.Headline, Summary: n.Summary, Author: n.Author, Source: n.Source,
				Symbols: n.Symbols, CreatedAt: n.CreatedAt.UTC(), UpdatedAt: n.UpdatedAt.UTC()}
			if n.URL != nil {
				a.URL = *n.URL
			}
			if a.Symbols == nil {
				a.Symbols = []string{}
			}
			out = append(out, a)
		}
		if resp.NextPageToken == nil || *resp.NextPageToken == "" || len(resp.News) == 0 {
			break
		}
		q.Set("page_token", *resp.NextPageToken)
	}
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}
