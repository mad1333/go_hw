ALTER TABLE movies
    ADD COLUMN genre TEXT,
    ADD COLUMN duration_minutes INTEGER,
    ADD COLUMN wikidata_id TEXT,
    ADD COLUMN poster_image_url TEXT,
    ADD COLUMN ratings DOUBLE PRECISION;
