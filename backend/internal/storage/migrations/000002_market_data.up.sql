-- Phase 2: market data. Prices are stored as REAL (market observations, not
-- accounting values; see DECISIONS.md D-014). Timestamps are UTC RFC 3339.

CREATE TABLE symbols (
    symbol          TEXT PRIMARY KEY,
    name            TEXT NOT NULL DEFAULT '',
    exchange        TEXT NOT NULL DEFAULT '',
    asset_class     TEXT NOT NULL DEFAULT 'us_equity',
    status          TEXT NOT NULL DEFAULT 'active',
    tradable        INTEGER NOT NULL DEFAULT 0 CHECK (tradable IN (0, 1)),
    provider_id     TEXT NOT NULL DEFAULT '',   -- Alpaca asset UUID
    created_at      TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
    updated_at      TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))
);

CREATE TABLE market_bars (
    symbol       TEXT NOT NULL REFERENCES symbols (symbol),
    timeframe    TEXT NOT NULL,                 -- e.g. 5Min
    bar_start    TEXT NOT NULL,                 -- bar open time, UTC
    open         REAL NOT NULL CHECK (open > 0),
    high         REAL NOT NULL CHECK (high > 0),
    low          REAL NOT NULL CHECK (low > 0),
    close        REAL NOT NULL CHECK (close > 0),
    volume       INTEGER NOT NULL CHECK (volume >= 0),
    trade_count  INTEGER NOT NULL CHECK (trade_count >= 0),
    vwap         REAL NOT NULL,
    feed         TEXT NOT NULL,                 -- iex | sip
    source       TEXT NOT NULL DEFAULT 'alpaca',
    fetched_at   TEXT NOT NULL,
    PRIMARY KEY (symbol, timeframe, feed, bar_start)
) WITHOUT ROWID;
CREATE INDEX idx_market_bars_start ON market_bars (bar_start);

CREATE TABLE market_quotes (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    symbol        TEXT NOT NULL REFERENCES symbols (symbol),
    quoted_at     TEXT NOT NULL,
    bid_price     REAL NOT NULL,
    bid_size      INTEGER NOT NULL,
    bid_exchange  TEXT NOT NULL DEFAULT '',
    ask_price     REAL NOT NULL,
    ask_size      INTEGER NOT NULL,
    ask_exchange  TEXT NOT NULL DEFAULT '',
    conditions    TEXT NOT NULL DEFAULT '[]' CHECK (json_valid(conditions)),
    tape          TEXT NOT NULL DEFAULT '',
    feed          TEXT NOT NULL,
    source        TEXT NOT NULL DEFAULT 'alpaca',
    fetched_at    TEXT NOT NULL,
    UNIQUE (symbol, feed, quoted_at)
);
CREATE INDEX idx_market_quotes_symbol_time ON market_quotes (symbol, quoted_at);

-- Trading sessions for the primary US market (NYSE calendar).
CREATE TABLE market_calendar (
    session_date  TEXT PRIMARY KEY,             -- YYYY-MM-DD, exchange local date
    market        TEXT NOT NULL DEFAULT 'XNYS',
    open_at       TEXT NOT NULL,                -- regular session open, UTC
    close_at      TEXT NOT NULL,                -- regular session close, UTC
    early_close   INTEGER NOT NULL DEFAULT 0 CHECK (early_close IN (0, 1)),
    source        TEXT NOT NULL DEFAULT 'alpaca',
    fetched_at    TEXT NOT NULL
);
-- Bookkeeping: which date ranges of the calendar have been fetched, so that
-- holidays (dates with no row) are distinguishable from dates never fetched.
CREATE TABLE market_calendar_coverage (
    market      TEXT NOT NULL,
    start_date  TEXT NOT NULL,
    end_date    TEXT NOT NULL,
    fetched_at  TEXT NOT NULL,
    PRIMARY KEY (market, start_date, end_date)
);
