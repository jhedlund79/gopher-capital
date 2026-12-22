-- Company stock tracker (D-069): when the number of shares was last entered or
-- changed, to tell whether it is from before a stock split.
ALTER TABLE rsu_vests ADD COLUMN shares_at TEXT NOT NULL DEFAULT '';
UPDATE rsu_vests SET shares_at = updated_at;
