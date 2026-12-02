-- Policies default to Automatic. Listing approval is independent of retirement.
ALTER TABLE marketplace_regions
    ADD COLUMN listing_policies JSONB NOT NULL DEFAULT '{}',
    ADD COLUMN listing_edit_policies JSONB NOT NULL DEFAULT '{}',
    ADD CONSTRAINT region_listing_edit_policies_shape CHECK (
        jsonb_typeof(listing_edit_policies) = 'object'
        AND listing_edit_policies - ARRAY['pool', 'voucher', 'want', 'catalog', 'post'] = '{}'::JSONB
        AND NOT jsonb_path_exists(listing_edit_policies, '$.* ? (@ != "inherit" && @ != "automatic" && @ != "requiresApproval")')
    ),
    ADD CONSTRAINT region_listing_policies_shape CHECK (
        jsonb_typeof(listing_policies) = 'object'
        AND listing_policies - ARRAY['pool', 'voucher', 'want', 'catalog', 'post'] = '{}'::JSONB
        AND NOT jsonb_path_exists(listing_policies, '$.* ? (@ != "automatic" && @ != "requiresApproval")')
    );

-- Trust belongs to a region and either a CLC account or a verified chain Safe.
CREATE TABLE marketplace_region_trust (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    region_id BIGINT NOT NULL REFERENCES marketplace_regions (id) ON DELETE CASCADE,
    user_id BIGINT REFERENCES users (id) ON DELETE CASCADE,
    chain_id BIGINT,
    safe_address TEXT CHECK (safe_address ~ '^0x[0-9a-f]{40}$'),
    CHECK ((user_id IS NOT NULL AND chain_id IS NULL AND safe_address IS NULL) OR
           (user_id IS NULL AND chain_id IS NOT NULL AND chain_id > 0 AND safe_address IS NOT NULL))
);

CREATE UNIQUE INDEX marketplace_region_trust_user_idx ON marketplace_region_trust (region_id, user_id) WHERE user_id IS NOT NULL;
CREATE UNIQUE INDEX marketplace_region_trust_safe_idx ON marketplace_region_trust (region_id, chain_id, safe_address) WHERE safe_address IS NOT NULL;

CREATE TABLE marketplace_region_trust_events (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    region_id BIGINT NOT NULL REFERENCES marketplace_regions (id),
    actor_id BIGINT REFERENCES users (id) ON DELETE SET NULL,
    grant_id BIGINT NOT NULL,
    subject_id BIGINT REFERENCES users (id) ON DELETE SET NULL,
    safe_chain_id BIGINT,
    safe_address TEXT,
    event TEXT NOT NULL CHECK (event IN ('granted', 'revoked', 'used')),
    resource_ref TEXT,
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE regional_listing_reviews (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    kind TEXT NOT NULL CHECK (kind IN ('pool', 'voucher', 'want', 'catalog', 'post')),
    resource_id BIGINT,
    tracking_id UUID UNIQUE,
    region_id BIGINT REFERENCES marketplace_regions(id),
    region_name TEXT,
    submitted_by BIGINT REFERENCES users(id) ON DELETE SET NULL,
    status TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'approved', 'denied', 'superseded')),
    submitted_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    decided_at TIMESTAMPTZ,
    decided_by BIGINT REFERENCES users(id) ON DELETE SET NULL,
    denial_reason TEXT,
    self_review BOOLEAN NOT NULL DEFAULT FALSE,
    action TEXT NOT NULL DEFAULT 'newListing' CHECK (action IN ('newListing', 'edit')),
    current_edit BOOLEAN NOT NULL DEFAULT FALSE,
    proposal JSONB,
    base_version TEXT,
    check_creation_policy BOOLEAN NOT NULL DEFAULT FALSE,
    CHECK ((action = 'newListing' AND NOT current_edit AND proposal IS NULL AND base_version IS NULL AND NOT check_creation_policy) OR
           (action = 'edit' AND kind = 'pool' AND resource_id IS NOT NULL AND tracking_id IS NULL
            AND proposal IS NOT NULL AND jsonb_typeof(proposal) = 'object' AND base_version IS NOT NULL)),
    CHECK (NOT current_edit OR status IN ('pending', 'denied')),
    CHECK (resource_id IS NOT NULL OR tracking_id IS NOT NULL),
    CHECK (status <> 'denied' OR (denial_reason IS NOT NULL AND char_length(denial_reason) BETWEEN 1 AND 500))
);

CREATE UNIQUE INDEX regional_listing_reviews_current_edit_idx
    ON regional_listing_reviews (resource_id) WHERE current_edit;
CREATE INDEX regional_listing_reviews_pending_idx
    ON regional_listing_reviews (kind, id DESC) WHERE status = 'pending' AND resource_id IS NOT NULL;
CREATE INDEX regional_listing_reviews_outcomes_idx
    ON regional_listing_reviews (submitted_by, id DESC) WHERE decided_at IS NOT NULL;

ALTER TABLE pools
    ADD COLUMN listing_status TEXT NOT NULL DEFAULT 'approved'
        CHECK (listing_status IN ('pending', 'approved', 'denied')),
    ADD COLUMN listing_review_id BIGINT REFERENCES regional_listing_reviews(id);

CREATE TABLE pool_listing_visibility_revision (
    singleton BOOLEAN PRIMARY KEY DEFAULT TRUE CHECK (singleton),
    revision BIGINT NOT NULL DEFAULT 0
);

INSERT INTO pool_listing_visibility_revision DEFAULT VALUES;

CREATE FUNCTION bump_pool_listing_visibility_revision() RETURNS TRIGGER
LANGUAGE plpgsql AS $$
BEGIN
    UPDATE pool_listing_visibility_revision SET revision = revision + 1;
    RETURN NULL;
END;
$$;

CREATE TRIGGER pool_listing_visibility_changed
AFTER UPDATE OF listing_status ON pools
FOR EACH ROW WHEN (OLD.listing_status IS DISTINCT FROM NEW.listing_status)
EXECUTE FUNCTION bump_pool_listing_visibility_revision();

-- Resolve the reviewer scope from live coverage, without turning an old
-- unresolved review into a public listing when a rule is disabled or moved.
CREATE VIEW regional_pool_listing_review_details AS
SELECT r.*, p.chain_id, p.address, COALESCE(r.proposal->>'name', p.display_name, p.name, p.address) AS name, p.active,
    (r.current_edit OR COALESCE(p.listing_review_id = r.id, FALSE)) AS current_review,
    u.username,
    CASE WHEN u.public_profile_enabled AND u.status = 'APPROVED'
        AND NOT EXISTS (SELECT 1 FROM account_retirements ar WHERE ar.user_id = u.id AND ar.restored_at IS NULL)
        THEN u.blockchain_address END AS profile_address,
    CASE WHEN coverage.region_count = 1 AND coverage.region_id = r.region_id
        AND coverage.requires_approval THEN r.region_id END AS review_region_id
FROM regional_listing_reviews r
JOIN pools p ON p.id = r.resource_id AND r.kind = 'pool'
LEFT JOIN users u ON u.id = r.submitted_by
CROSS JOIN LATERAL (
    SELECT CASE WHEN r.action = 'edit' THEN (r.proposal->>'geoLat')::FLOAT8 ELSE p.geo_lat END AS lat,
           CASE WHEN r.action = 'edit' THEN (r.proposal->>'geoLng')::FLOAT8 ELSE p.geo_lng END AS lng
) pin
LEFT JOIN LATERAL (
    SELECT COUNT(*) AS region_count, MAX(region.id) AS region_id,
        BOOL_OR(
            (r.action = 'newListing' OR r.check_creation_policy)
                AND region.listing_policies->>'pool' = 'requiresApproval'
            OR r.action = 'edit'
                AND COALESCE(NULLIF(region.listing_edit_policies->>'pool', 'inherit'),
                             region.listing_policies->>'pool') = 'requiresApproval'
        ) AS requires_approval
    FROM marketplace_regions region
    WHERE region.active AND pin.lat IS NOT NULL AND pin.lng IS NOT NULL AND (
        ST_Covers(region.boundary, ST_SetSRID(ST_MakePoint(pin.lng, pin.lat), 4326))
        OR (ABS(pin.lng) = 180
            AND ST_Covers(region.boundary, ST_SetSRID(ST_MakePoint(-pin.lng, pin.lat), 4326)))
    )
) coverage ON r.region_id IS NOT NULL;
