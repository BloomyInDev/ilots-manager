-- NULL until the account's first login after this migration.
ALTER TABLE users ADD COLUMN last_login INTEGER;
