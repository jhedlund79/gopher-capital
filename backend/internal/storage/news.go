package storage

import (
	"context"
	"database/sql"
	"strings"
	"time"

	"github.com/jhedlund79/microtrader-ai/backend/internal/market"
	"github.com/jhedlund79/microtrader-ai/backend/internal/news"
)

// NewsStore caches headlines (hand-written SQL like InsightsStore: a small
// many-to-many cache that sqlc adds little to).
type NewsStore struct{ db *DB }

// News returns the headline cache.
func (db *DB) News() *NewsStore { return &NewsStore{db: db} }

var _ news.Store = (*NewsStore)(nil)

// SaveNews upserts articles and their symbol links.
func (s *NewsStore) SaveNews(ctx context.Context, articles []news.Article, now time.Time) error {
	if len(articles) == 0 {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // no-op after commit
	for _, a := range articles {
		if _, err := tx.ExecContext(ctx, `INSERT INTO news_articles (id, headline, summary, author, source, url, created_at, updated_at, fetched_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT (id) DO UPDATE SET headline = excluded.headline, summary = excluded.summary, author = excluded.author,
				source = excluded.source, url = excluded.url, updated_at = excluded.updated_at, fetched_at = excluded.fetched_at`,
			a.ID, a.Headline, a.Summary, a.Author, a.Source, a.URL, ts(a.CreatedAt), ts(a.UpdatedAt), ts(now)); err != nil {
			return err
		}
		for _, sym := range a.Symbols {
			if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO news_article_symbols (article_id, symbol) VALUES (?, ?)`,
				a.ID, strings.ToUpper(sym)); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}

// NewsFor returns a symbol's articles created at or after since, newest first.
func (s *NewsStore) NewsFor(ctx context.Context, symbol string, since time.Time, limit int) ([]news.Article, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT a.id, a.headline, a.summary, a.author, a.source, a.url, a.created_at, a.updated_at,
			(SELECT group_concat(symbol, ',') FROM news_article_symbols x WHERE x.article_id = a.id)
		FROM news_articles a JOIN news_article_symbols s ON s.article_id = a.id
		WHERE s.symbol = ? AND a.created_at >= ?
		ORDER BY a.created_at DESC, a.id DESC LIMIT ?`, symbol, ts(since), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []news.Article{}
	for rows.Next() {
		var a market.NewsArticle
		var created, updated string
		var syms sql.NullString
		if err := rows.Scan(&a.ID, &a.Headline, &a.Summary, &a.Author, &a.Source, &a.URL, &created, &updated, &syms); err != nil {
			return nil, err
		}
		if a.CreatedAt, err = parseTS(created); err != nil {
			return nil, err
		}
		if a.UpdatedAt, err = parseTS(updated); err != nil {
			return nil, err
		}
		a.Symbols = []string{}
		if syms.Valid && syms.String != "" {
			a.Symbols = strings.Split(syms.String, ",")
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// RecordNewsFetch stores the outcome of a fetch for each symbol.
func (s *NewsStore) RecordNewsFetch(ctx context.Context, symbols []string, now time.Time, errMsg string) error {
	ok := 1
	if errMsg != "" {
		ok = 0
	}
	for _, sym := range symbols {
		if _, err := s.db.ExecContext(ctx, `INSERT INTO news_fetches (symbol, fetched_at, ok, error) VALUES (?, ?, ?, ?)
			ON CONFLICT (symbol) DO UPDATE SET fetched_at = excluded.fetched_at, ok = excluded.ok, error = excluded.error`,
			sym, ts(now), ok, errMsg); err != nil {
			return err
		}
	}
	return nil
}

// NewsFetches returns the last fetch per symbol.
func (s *NewsStore) NewsFetches(ctx context.Context) (map[string]news.Fetch, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT symbol, fetched_at, ok, error FROM news_fetches`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]news.Fetch{}
	for rows.Next() {
		var f news.Fetch
		var at string
		var ok int
		if err := rows.Scan(&f.Symbol, &at, &ok, &f.Error); err != nil {
			return nil, err
		}
		if f.FetchedAt, err = parseTS(at); err != nil {
			return nil, err
		}
		f.OK = ok == 1
		out[f.Symbol] = f
	}
	return out, rows.Err()
}
