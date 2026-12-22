-- The owner's own paper portfolios (D-070), one JSON document each. Virtual
-- money only; nothing here touches the trading book.
CREATE TABLE paper_portfolios (
    id         INTEGER PRIMARY KEY CHECK (id > 0),
    body       TEXT NOT NULL CHECK (json_valid(body)),
    updated_at TEXT NOT NULL
);
