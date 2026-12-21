UPDATE application_settings
SET value = json_set(value, '$.events', json((SELECT json_group_array(e.value) FROM json_each(application_settings.value, '$.events') AS e WHERE e.value <> 'monthly_report')))
WHERE key = 'settings.alerts' AND json_valid(value) AND json_type(value, '$.events') = 'array';
ALTER TABLE monthly_reports DROP COLUMN phone;
