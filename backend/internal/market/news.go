package market

import (
	"context"
	"time"
)

// NewsArticle is one headline from the provider's news feed (Alpaca News
// API, sourced from Benzinga). Content bodies are never fetched.
type NewsArticle struct {
	ID        int64     `json:"id"`
	Headline  string    `json:"headline"`
	Summary   string    `json:"summary"`
	Author    string    `json:"author"`
	Source    string    `json:"source"`
	URL       string    `json:"url"`
	Symbols   []string  `json:"symbols"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// NewsProvider is implemented by providers with a read-only news feed.
type NewsProvider interface {
	News(ctx context.Context, symbols []string, since time.Time, limit int) ([]NewsArticle, error)
}

// News returns the provider as a NewsProvider when it supports it.
func (s *Service) News() (NewsProvider, bool) {
	np, ok := s.p.(NewsProvider)
	return np, ok
}
