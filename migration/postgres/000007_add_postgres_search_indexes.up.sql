CREATE EXTENSION IF NOT EXISTS pg_trgm;

CREATE INDEX IF NOT EXISTS services_search_title_trgm_idx
    ON services USING gin (title gin_trgm_ops);
CREATE INDEX IF NOT EXISTS services_search_description_trgm_idx
    ON services USING gin (description gin_trgm_ops);
CREATE INDEX IF NOT EXISTS services_search_published_idx
    ON services (published_at DESC, gig_id DESC)
    WHERE status = 'published';
CREATE INDEX IF NOT EXISTS services_search_price_idx
    ON packages (price_cents ASC, gig_id ASC);
