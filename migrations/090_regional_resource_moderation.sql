-- Existing listings and Pool decisions keep their states. Retirement remains a
-- separate dimension from listing approval and each resource's own lifecycle.
ALTER TABLE vouchers
    ADD COLUMN listing_status TEXT NOT NULL DEFAULT 'approved' CHECK (listing_status IN ('approved', 'pending', 'denied')),
    ADD COLUMN listing_review_id BIGINT REFERENCES regional_listing_reviews(id);
ALTER TABLE wants
    ADD COLUMN listing_status TEXT NOT NULL DEFAULT 'approved' CHECK (listing_status IN ('approved', 'pending', 'denied')),
    ADD COLUMN listing_review_id BIGINT REFERENCES regional_listing_reviews(id),
    ADD COLUMN regional_retired BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE catalogs
    ADD COLUMN listing_status TEXT NOT NULL DEFAULT 'approved' CHECK (listing_status IN ('approved', 'pending', 'denied')),
    ADD COLUMN listing_review_id BIGINT REFERENCES regional_listing_reviews(id),
    ADD COLUMN regional_retired BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE reports
    ADD COLUMN listing_status TEXT NOT NULL DEFAULT 'approved' CHECK (listing_status IN ('approved', 'pending', 'denied')),
    ADD COLUMN listing_review_id BIGINT REFERENCES regional_listing_reviews(id),
    ADD COLUMN regional_retired BOOLEAN NOT NULL DEFAULT FALSE;

ALTER TABLE regional_listing_reviews DROP CONSTRAINT regional_listing_reviews_check;
ALTER TABLE regional_listing_reviews ADD CONSTRAINT regional_listing_review_proposal CHECK (
    (action = 'newListing' AND NOT current_edit AND proposal IS NULL AND base_version IS NULL AND NOT check_creation_policy)
    OR (action = 'edit' AND resource_id IS NOT NULL AND tracking_id IS NULL
        AND proposal IS NOT NULL AND jsonb_typeof(proposal) = 'object' AND base_version IS NOT NULL)
);
DROP INDEX regional_listing_reviews_current_edit_idx;
CREATE UNIQUE INDEX regional_listing_reviews_current_edit_idx
    ON regional_listing_reviews (kind, resource_id) WHERE current_edit;

CREATE TABLE regional_resource_retirement_events (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    kind TEXT NOT NULL CHECK (kind IN ('want', 'catalog', 'post')),
    resource_id BIGINT NOT NULL,
    actor_id BIGINT REFERENCES users(id) ON DELETE SET NULL,
    retired BOOLEAN NOT NULL,
    reason TEXT NOT NULL CHECK (char_length(reason) BETWEEN 1 AND 2000),
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX regional_resource_retirement_events_resource_idx
    ON regional_resource_retirement_events (kind, resource_id, id DESC);

-- Precompute the display geometry when a boundary changes, not during map
-- movement or on each overlay read. Keep precision on the authority column.
ALTER TABLE marketplace_regions ADD COLUMN display_boundary geometry(MultiPolygon, 4326);
CREATE FUNCTION set_region_display_boundary() RETURNS TRIGGER
LANGUAGE plpgsql AS $$
BEGIN
    NEW.display_boundary := ST_Multi(ST_SimplifyPreserveTopology(NEW.boundary, 0.01));
    -- Very detailed or multipart shapes still have a bounded display cost.
    IF ST_NPoints(NEW.display_boundary) > 12000 THEN
        NEW.display_boundary := ST_Multi(ST_SimplifyPreserveTopology(NEW.boundary, 0.05));
    END IF;
    RETURN NEW;
END;
$$;
CREATE TRIGGER regional_display_boundary BEFORE INSERT OR UPDATE OF boundary ON marketplace_regions
FOR EACH ROW EXECUTE FUNCTION set_region_display_boundary();
UPDATE marketplace_regions SET boundary = boundary;

CREATE TRIGGER pool_retirement_visibility_changed
AFTER UPDATE OF active ON pools
FOR EACH ROW WHEN (OLD.active IS DISTINCT FROM NEW.active)
EXECUTE FUNCTION bump_pool_listing_visibility_revision();

CREATE TRIGGER voucher_listing_visibility_changed
AFTER UPDATE OF listing_status, active ON vouchers
FOR EACH ROW WHEN (OLD.listing_status IS DISTINCT FROM NEW.listing_status OR OLD.active IS DISTINCT FROM NEW.active)
EXECUTE FUNCTION bump_pool_listing_visibility_revision();

CREATE TRIGGER want_listing_visibility_changed
AFTER UPDATE OF listing_status, regional_retired ON wants
FOR EACH ROW WHEN (OLD.listing_status IS DISTINCT FROM NEW.listing_status OR OLD.regional_retired IS DISTINCT FROM NEW.regional_retired)
EXECUTE FUNCTION bump_pool_listing_visibility_revision();

CREATE TRIGGER catalog_listing_visibility_changed
AFTER UPDATE OF listing_status, regional_retired ON catalogs
FOR EACH ROW WHEN (OLD.listing_status IS DISTINCT FROM NEW.listing_status OR OLD.regional_retired IS DISTINCT FROM NEW.regional_retired)
EXECUTE FUNCTION bump_pool_listing_visibility_revision();

CREATE TRIGGER report_listing_visibility_changed
AFTER UPDATE OF listing_status, regional_retired ON reports
FOR EACH ROW WHEN (OLD.listing_status IS DISTINCT FROM NEW.listing_status OR OLD.regional_retired IS DISTINCT FROM NEW.regional_retired)
EXECUTE FUNCTION bump_pool_listing_visibility_revision();

CREATE VIEW regional_resource_refs AS
SELECT 'pool'::TEXT AS kind, id::BIGINT AS resource_id, chain_id::BIGINT AS chain_id, address AS ref,
    COALESCE(display_name, name, address) AS name, owner_address AS owner, geo_lat, geo_lng, active,
    listing_status, listing_review_id, xmin::TEXT AS revision
FROM pools
UNION ALL
-- Exclude the publication/retirement flags from the edit's base version.
-- Moving between those states does not alter what the reviewer compared.
SELECT 'voucher', id, chain_id, address, COALESCE(display_name, name, address), owner_address,
    geo_lat, geo_lng, active, listing_status, listing_review_id,
    MD5((TO_JSONB(v) - ARRAY['active', 'listing_status', 'listing_review_id', 'updated_at'])::TEXT)
FROM vouchers v
UNION ALL
SELECT 'want', w.id, 0, w.id::TEXT, w.name, u.blockchain_address,
    w.geo_lat, w.geo_lng, NOT w.regional_retired, w.listing_status, w.listing_review_id, MD5((TO_JSONB(w) - ARRAY['regional_retired', 'listing_status', 'listing_review_id', 'updated_at'])::TEXT)
FROM wants w JOIN users u ON u.id = w.owner_user_id
UNION ALL
SELECT 'catalog', c.id, 0, c.id::TEXT, c.name, u.blockchain_address,
    c.geo_lat, c.geo_lng, NOT c.regional_retired, c.listing_status, c.listing_review_id, MD5((TO_JSONB(c) - ARRAY['regional_retired', 'listing_status', 'listing_review_id', 'updated_at'])::TEXT)
FROM catalogs c JOIN users u ON u.id = c.owner_user_id
UNION ALL
SELECT 'post', id, 0, id::TEXT, title, author_address,
    geo_lat, geo_lng, NOT regional_retired, listing_status, listing_review_id,
    MD5((TO_JSONB(r) - ARRAY['regional_retired', 'listing_status', 'listing_review_id', 'updated_at'])::TEXT)
FROM reports r;

-- Review eligibility follows the proposal's exact pin and current policy.
-- A former governing region never grants access to a superseded location.
CREATE VIEW regional_resource_review_details AS
SELECT r.*, s.chain_id, s.ref AS address,
    COALESCE(r.proposal->'fields'->>'name', r.proposal->'fields'->>'title', s.name) AS name, s.active,
    (r.current_edit OR COALESCE(s.listing_review_id = r.id, FALSE)) AS current_review,
    u.username,
    CASE WHEN u.public_profile_enabled AND u.status = 'APPROVED'
        AND NOT user_retiring(u.id) THEN u.blockchain_address END AS profile_address,
    CASE WHEN coverage.region_count = 1 AND coverage.region_id = r.region_id
        AND coverage.requires_approval THEN r.region_id END AS review_region_id
FROM regional_listing_reviews r
JOIN regional_resource_refs s ON s.kind = r.kind AND s.resource_id = r.resource_id
LEFT JOIN users u ON u.id = r.submitted_by
CROSS JOIN LATERAL (
    SELECT CASE WHEN r.action = 'edit' THEN (r.proposal->'fields'->>'geoLat')::FLOAT8 ELSE s.geo_lat END AS lat,
           CASE WHEN r.action = 'edit' THEN (r.proposal->'fields'->>'geoLng')::FLOAT8 ELSE s.geo_lng END AS lng
) pin
LEFT JOIN LATERAL (
    SELECT COUNT(*) AS region_count, MAX(region.id) AS region_id,
        BOOL_OR(
            (r.action = 'newListing' OR r.check_creation_policy)
                AND region.listing_policies->>r.kind = 'requiresApproval'
            OR r.action = 'edit'
                AND COALESCE(NULLIF(region.listing_edit_policies->>r.kind, 'inherit'),
                             region.listing_policies->>r.kind) = 'requiresApproval'
        ) AS requires_approval
    FROM marketplace_regions region
    WHERE region.active AND pin.lat IS NOT NULL AND pin.lng IS NOT NULL AND (
        ST_Covers(region.boundary, ST_SetSRID(ST_MakePoint(pin.lng, pin.lat), 4326))
        OR (ABS(pin.lng) = 180
            AND ST_Covers(region.boundary, ST_SetSRID(ST_MakePoint(-pin.lng, pin.lat), 4326)))
    )
) coverage ON r.region_id IS NOT NULL
WHERE r.kind <> 'pool';
