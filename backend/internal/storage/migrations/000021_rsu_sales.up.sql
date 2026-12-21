-- Company stock tracker (D-069): sales become their own rows, so profit and
-- holding period are known per sale. 000020 kept only a sold count; nothing
-- has written to that table yet, so it is rebuilt without it.
DROP TABLE rsu_vests;
CREATE TABLE rsu_vests (
    id              INTEGER PRIMARY KEY AUTOINCREMENT,
    vest_date       TEXT NOT NULL CHECK (vest_date GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9]'),
    grant_name      TEXT NOT NULL DEFAULT '',
    shares_micro    INTEGER NOT NULL CHECK (shares_micro > 0),           -- vested, before tax withholding
    withheld_micro  INTEGER NOT NULL DEFAULT 0 CHECK (withheld_micro >= 0 AND withheld_micro <= shares_micro),
    price_micro     INTEGER NOT NULL DEFAULT 0 CHECK (price_micro >= 0), -- market price at vest, millionths of a dollar; 0 = not known yet
    source          TEXT NOT NULL CHECK (source IN ('manual', 'import')),
    import_key      TEXT NOT NULL DEFAULT '',                            -- recognises the same row in a later import
    updated_at      TEXT NOT NULL
);
CREATE UNIQUE INDEX idx_rsu_vests_import ON rsu_vests (import_key) WHERE import_key <> '';
CREATE TABLE rsu_sales (
    id              INTEGER PRIMARY KEY AUTOINCREMENT,
    vest_id         INTEGER NOT NULL REFERENCES rsu_vests (id) ON DELETE CASCADE,
    sale_date       TEXT NOT NULL CHECK (sale_date GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9]'),
    shares_micro    INTEGER NOT NULL CHECK (shares_micro > 0),
    proceeds_cents  INTEGER NOT NULL CHECK (proceeds_cents >= 0),
    source          TEXT NOT NULL CHECK (source IN ('manual', 'import')),
    import_key      TEXT NOT NULL DEFAULT '',
    updated_at      TEXT NOT NULL
);
CREATE INDEX idx_rsu_sales_vest ON rsu_sales (vest_id);
CREATE UNIQUE INDEX idx_rsu_sales_import ON rsu_sales (import_key) WHERE import_key <> '';
