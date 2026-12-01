-- Install PostGIS in the target database before deploying Core.
-- Some databases already contain the schema from the original 086.
-- Preserve those objects and rows. Operational rollback keeps this migration.
DO $$
BEGIN
    IF to_regtype('geometry') IS NULL
       OR NOT EXISTS (SELECT 1 FROM pg_extension WHERE extname = 'postgis') THEN
        RAISE EXCEPTION 'migration 088 requires PostGIS to be installed and visible to the Core database role';
    END IF;
END
$$;

ALTER TYPE user_role ADD VALUE IF NOT EXISTS 'REGIONAL_ADMIN' AFTER 'USER';

CREATE TABLE IF NOT EXISTS marketplace_regions (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    name TEXT NOT NULL CHECK (char_length(name) BETWEEN 1 AND 100),
    country_code TEXT CHECK (country_code ~ '^[A-Z]{3}$'),
    boundary geometry(MultiPolygon, 4326) NOT NULL CHECK (ST_IsValid(boundary) AND NOT ST_IsEmpty(boundary)),
    active BOOLEAN NOT NULL DEFAULT FALSE,
    revision BIGINT NOT NULL DEFAULT 1 CHECK (revision BETWEEN 1 AND 9007199254740991)
);

CREATE INDEX IF NOT EXISTS marketplace_regions_active_boundary_idx ON marketplace_regions
USING GIST (boundary) WHERE active;

CREATE TABLE IF NOT EXISTS marketplace_region_assignments (
    region_id BIGINT NOT NULL REFERENCES marketplace_regions (id) ON DELETE CASCADE,
    user_id BIGINT NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    PRIMARY KEY (region_id, user_id)
);

CREATE INDEX IF NOT EXISTS marketplace_region_assignments_user_idx ON marketplace_region_assignments (user_id, region_id);

CREATE TABLE IF NOT EXISTS marketplace_region_events (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    region_id BIGINT NOT NULL REFERENCES marketplace_regions (id),
    actor_id BIGINT REFERENCES users (id) ON DELETE SET NULL,
    subject_id BIGINT REFERENCES users (id) ON DELETE SET NULL,
    event TEXT NOT NULL CHECK (event IN ('CREATED', 'UPDATED', 'ASSIGNED', 'REMOVED')),
    revision BIGINT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
