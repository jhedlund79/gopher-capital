-- Monthly report (D-068): whether it reached the phone, not only this computer.
ALTER TABLE monthly_reports ADD COLUMN phone INTEGER NOT NULL DEFAULT 0 CHECK (phone IN (0, 1));

-- A saved choice of alert kinds from before the monthly report existed lacks
-- it without the user having switched it off: add it once. An empty list
-- means every kind.
UPDATE application_settings
SET value = json_insert(value, '$.events[#]', 'monthly_report')
WHERE key = 'settings.alerts'
  AND json_valid(value)
  AND json_type(value, '$.events') = 'array'
  AND json_array_length(value, '$.events') > 0
  AND NOT EXISTS (SELECT 1 FROM json_each(application_settings.value, '$.events') AS e WHERE e.value = 'monthly_report');
