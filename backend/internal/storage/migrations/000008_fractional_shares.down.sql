-- Back to whole shares (fractions are truncated; only safe if none exist).
UPDATE orders    SET qty = MAX(qty / 1000000, 1), filled_qty = MIN(filled_qty / 1000000, MAX(qty / 1000000, 1));
UPDATE fills     SET qty = MAX(qty / 1000000, 1);
UPDATE positions SET qty = MAX(qty / 1000000, 1), entry_qty = entry_qty / 1000000, exit_qty = exit_qty / 1000000;
UPDATE trades    SET qty = qty / 1000000;
