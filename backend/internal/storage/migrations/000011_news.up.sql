-- News headline cache (Alpaca News API, read-only). Only headline metadata
-- is stored; article bodies are never fetched.
CREATE TABLE news_articles (
    id          INTEGER PRIMARY KEY,           -- provider article id
    headline    TEXT NOT NULL,
    summary     TEXT NOT NULL DEFAULT '',
    author      TEXT NOT NULL DEFAULT '',
    source      TEXT NOT NULL DEFAULT '',
    url         TEXT NOT NULL DEFAULT '',
    created_at  TEXT NOT NULL,                 -- RFC 3339 UTC
    updated_at  TEXT NOT NULL,
    fetched_at  TEXT NOT NULL
);
CREATE INDEX news_articles_created_at ON news_articles (created_at);

CREATE TABLE news_article_symbols (
    article_id  INTEGER NOT NULL REFERENCES news_articles (id) ON DELETE CASCADE,
    symbol      TEXT NOT NULL,
    PRIMARY KEY (article_id, symbol)
);
CREATE INDEX news_article_symbols_symbol ON news_article_symbols (symbol, article_id);

-- Last fetch per symbol, so refreshes stay rate-limit friendly across restarts.
CREATE TABLE news_fetches (
    symbol      TEXT PRIMARY KEY,
    fetched_at  TEXT NOT NULL,
    ok          INTEGER NOT NULL CHECK (ok IN (0, 1)),
    error       TEXT NOT NULL DEFAULT ''
);
