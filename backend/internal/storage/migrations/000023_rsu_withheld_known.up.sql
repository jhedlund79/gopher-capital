-- Company stock tracker (D-069): tells "no shares were withheld" from "not
-- known yet", so a later import fills in only what is really missing.
ALTER TABLE rsu_vests ADD COLUMN withheld_known INTEGER NOT NULL DEFAULT 0 CHECK (withheld_known IN (0, 1));
UPDATE rsu_vests SET withheld_known = 1 WHERE withheld_micro > 0;
