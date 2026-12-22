-- T22: the geocoded weather location; all four NULL = not set.
ALTER TABLE settings ADD COLUMN weather_name TEXT;
ALTER TABLE settings ADD COLUMN weather_country TEXT;
ALTER TABLE settings ADD COLUMN weather_latitude REAL;
ALTER TABLE settings ADD COLUMN weather_longitude REAL;
