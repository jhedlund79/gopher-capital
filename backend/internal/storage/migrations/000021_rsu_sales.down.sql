DROP TABLE rsu_sales;
DROP TABLE rsu_vests;
CREATE TABLE rsu_vests (
    id              INTEGER PRIMARY KEY AUTOINCREMENT,
    vest_date       TEXT NOT NULL CHECK (vest_date GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9]'),
    grant_name      TEXT NOT NULL DEFAULT '',
    shares_micro    INTEGER NOT NULL CHECK (shares_micro > 0),
    withheld_micro  INTEGER NOT NULL DEFAULT 0 CHECK (withheld_micro >= 0),
    sold_micro      INTEGER NOT NULL DEFAULT 0 CHECK (sold_micro >= 0),
    price_micro     INTEGER NOT NULL DEFAULT 0 CHECK (price_micro >= 0),
    source          TEXT NOT NULL DEFAULT 'manual' CHECK (source IN ('manual', 'import')),
    import_key      TEXT NOT NULL DEFAULT '',
    updated_at      TEXT NOT NULL,
    CHECK (withheld_micro + sold_micro <= shares_micro)
);
CREATE UNIQUE INDEX idx_rsu_vests_import ON rsu_vests (import_key) WHERE import_key <> '';
