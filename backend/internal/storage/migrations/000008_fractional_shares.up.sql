-- D-028: share quantities are stored in micro-shares (1 share = 1,000,000)
-- so fractional positions are exact integers. Convert existing rows.
UPDATE orders    SET qty = qty * 1000000, filled_qty = filled_qty * 1000000;
UPDATE fills     SET qty = qty * 1000000;
UPDATE positions SET qty = qty * 1000000, entry_qty = entry_qty * 1000000, exit_qty = exit_qty * 1000000;
UPDATE trades    SET qty = qty * 1000000;
