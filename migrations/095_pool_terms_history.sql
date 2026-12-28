-- Keep the current value in pools.terms. When an approved or direct edit
-- replaces it, retain exactly what participants could read, including a prior URL
-- or the absence of terms. Do not fetch content from operator-controlled URLs.
CREATE TABLE pool_terms_history (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    pool_id INT NOT NULL REFERENCES pools(id) ON DELETE CASCADE,
    terms TEXT,
    replaced_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp()
);
CREATE INDEX pool_terms_history_pool_idx ON pool_terms_history (pool_id, id);

CREATE FUNCTION archive_pool_terms() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO pool_terms_history (pool_id, terms) VALUES (OLD.id, OLD.terms);
    RETURN NULL;
END;
$$;

CREATE TRIGGER archive_pool_terms
    AFTER UPDATE OF terms ON pools
    FOR EACH ROW WHEN (OLD.terms IS DISTINCT FROM NEW.terms)
    EXECUTE FUNCTION archive_pool_terms();
