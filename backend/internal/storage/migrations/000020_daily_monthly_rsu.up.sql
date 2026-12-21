-- Daily strategy on free data (D-067): the paper run and the latest backtest
-- as JSON. Research only; nothing here touches the trading book.
CREATE TABLE daily_strategy_state (
    key        TEXT PRIMARY KEY CHECK (key IN ('paper', 'backtest')),
    body       TEXT NOT NULL CHECK (json_valid(body)),
    updated_at TEXT NOT NULL
);

-- Monthly reports (D-068), one per calendar month. sent_at is empty until the
-- alert went out, so a restart neither repeats nor skips it.
CREATE TABLE monthly_reports (
    month      TEXT PRIMARY KEY CHECK (month GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]'),
    body       TEXT NOT NULL CHECK (json_valid(body)),
    created_at TEXT NOT NULL,
    sent_at    TEXT NOT NULL DEFAULT ''
);

-- Company stock tracker (D-069): vests typed in or imported from a file the
-- user downloaded. No login or account number is ever stored.
CREATE TABLE rsu_vests (
    id              INTEGER PRIMARY KEY AUTOINCREMENT,
    vest_date       TEXT NOT NULL CHECK (vest_date GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9]'),
    grant_name      TEXT NOT NULL DEFAULT '',
    shares_micro    INTEGER NOT NULL CHECK (shares_micro > 0),          -- vested, before tax withholding
    withheld_micro  INTEGER NOT NULL DEFAULT 0 CHECK (withheld_micro >= 0),
    sold_micro      INTEGER NOT NULL DEFAULT 0 CHECK (sold_micro >= 0),
    price_micro     INTEGER NOT NULL DEFAULT 0 CHECK (price_micro >= 0), -- market price at vest, millionths of a dollar; 0 = not known yet
    source          TEXT NOT NULL DEFAULT 'manual' CHECK (source IN ('manual', 'import')),
    import_key      TEXT NOT NULL DEFAULT '',                            -- recognises the same row in a later import
    updated_at      TEXT NOT NULL,
    CHECK (withheld_micro + sold_micro <= shares_micro)
);
CREATE UNIQUE INDEX idx_rsu_vests_import ON rsu_vests (import_key) WHERE import_key <> '';
CREATE TABLE rsu_settings (
    id                  INTEGER PRIMARY KEY CHECK (id = 1),
    symbol              TEXT NOT NULL,
    other_savings_cents INTEGER CHECK (other_savings_cents >= 0),        -- NULL = not entered
    price_micro         INTEGER NOT NULL DEFAULT 0 CHECK (price_micro >= 0), -- latest known price
    price_date          TEXT NOT NULL DEFAULT '',
    updated_at          TEXT NOT NULL
);
