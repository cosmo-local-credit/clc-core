--name: insert-keypair
INSERT INTO keystore(public_key, private_key) VALUES($1, $2) ON CONFLICT (public_key) DO NOTHING RETURNING id;

--name: activate-keypair
UPDATE keystore
SET active = true
WHERE public_key = $1;

--name: load-master-key
SELECT public_key, private_key FROM keystore
INNER JOIN (SELECT id FROM master_key LIMIT 1) master_key ON keystore.id = master_key.id;

--name: bootstrap-master-key
WITH new_key AS (
    INSERT INTO keystore (public_key, private_key, active)
    SELECT $1, $2, true
    WHERE NOT EXISTS (
        SELECT 1 FROM master_key
    )
    RETURNING id
)
INSERT INTO master_key (id)
SELECT id FROM new_key
RETURNING id;

--name: acquire-nonce
WITH updated_nonce AS (
    UPDATE noncestore
    SET next_nonce = next_nonce + 1
    WHERE keystore_id = (
        SELECT id FROM keystore WHERE public_key = $1
    )
    RETURNING next_nonce - 1 AS current_nonce
)
SELECT current_nonce FROM updated_nonce;

--name: insert-otx
INSERT INTO otx(
    tracking_id,
    otx_type,
    signer_account,
    raw_tx,
    tx_hash,
    nonce
) VALUES($1, $2, (SELECT id FROM keystore WHERE public_key = $3), $4, $5, $6) RETURNING id;

--name: get-otx-by-tx-hash
SELECT otx.id, otx.tracking_id, otx.otx_type, otx.signer_account AS public_key, otx.raw_tx, otx.tx_hash, otx.nonce, otx.replaced, otx.created_at, otx.updated_at, dispatch.status FROM otx
INNER JOIN dispatch ON otx.id = dispatch.otx_id
WHERE otx.tx_hash = $1;

--name: insert-dispatch-tx
INSERT INTO dispatch(
    otx_id,
    status
) VALUES($1, $2) RETURNING id;

--name: update-dispatch-tx-status
UPDATE dispatch
SET status = $1
WHERE otx_id = $2;

--name: get-platform-contracts
SELECT id, chain_id, contract_type, factory_address, implementation_address, version, created_at, updated_at
FROM platform_contracts
WHERE chain_id = $1 AND contract_type = $2::contract_type;

--name: insert-deployed-token
INSERT INTO deployed_tokens (
    otx_id, platform_contract_id, status, symbol, name, decimals, admin,
    description, website, email, phone, terms, voucher_uoa, voucher_value,
    location_name, geo_lat, geo_lng, icon_url, banner_url, marker_icon, marker_color, display_symbol
) VALUES ($1, $2, 'PENDING', $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20, $21)
RETURNING id;

--name: confirm-deployed-token
UPDATE deployed_tokens
SET address = $2, status = 'CONFIRMED'
WHERE otx_id = $1 AND status = 'PENDING'
RETURNING id;

--name: fail-deployed-token
UPDATE deployed_tokens
SET status = 'FAILED'
WHERE otx_id = $1 AND status = 'PENDING';

-- Confirm-path promotion: a confirmed deploy becomes a row
-- in the network voucher catalog, and the pipeline row links to it. Runs in the
-- confirming transaction so a deploy is never CONFIRMED without its catalog row.
--
-- The projection lives here rather than in Go so the deploy row stays the single
-- source for the copy and chain_id is derived from the real factory that was
-- used, not from app config.
--
-- Conflict target is the lower(address) index, not UNIQUE (chain_id, address):
-- an imported catalog row may carry different address casing, which would slip
-- past an exact-match inference and then trip the lower() index on insert.
-- Matching on lower() covers both, since an address that differs in case still
-- collides and an address that differs in bytes cannot collide on either.
--
-- Merge policy: the deploy is the fresh, authoritative request, so its values
-- win where present; a pre-existing catalog row keeps whatever the deploy has
-- no opinion about (sink, and active/internal state). The icon and banner are
-- part of the request now, so they merge on the same COALESCE terms: a deploy
-- that carried an image sets it, one that did not leaves an imported image alone.
-- The map marker merges the same way. The catalog display symbol must be used
-- in both the proposed row and the conflict update: PostgreSQL checks the
-- proposed insert's constraints before deciding whether to update instead.
--name: upsert-voucher-from-deploy
WITH deploy AS (
    SELECT
        pc.chain_id,
        pc.version AS contract_version,
        dt.id      AS deployed_token_id,
        dt.address,
        dt.name,
        dt.symbol,
        dt.display_symbol,
        dt.decimals,
        dt.admin,
        dt.description,
        dt.website,
        dt.email,
        dt.phone,
        dt.terms,
        dt.voucher_uoa,
        dt.voucher_value,
        dt.location_name,
        dt.geo_lat,
        dt.geo_lng,
        dt.icon_url,
        dt.banner_url,
        dt.marker_icon,
        dt.marker_color,
        dt.platform_contract_id
    FROM deployed_tokens dt
    INNER JOIN platform_contracts pc ON pc.id = dt.platform_contract_id
    WHERE dt.id = $1 AND dt.address IS NOT NULL
),
upserted AS (
    INSERT INTO vouchers (
        chain_id, address, name, symbol, decimals, owner_address, voucher_type,
        description, voucher_uoa, voucher_value, location_name, geo_lat, geo_lng,
        email, website, phone, terms, icon_url, banner_url, marker_icon,
        marker_color, contract_version, platform_contract_id, display_symbol
    )
    SELECT
        d.chain_id, d.address, d.name, d.symbol, d.decimals,
        COALESCE((SELECT o.owner_address FROM catalog_ownership o
                  WHERE o.chain_id = d.chain_id AND o.address = lower(d.address)), d.admin),
        -- Every clc-core token deploy goes through the giftable token
        -- implementation. The expiring variant is indistinguishable here
        -- because the deploy row does not retain the expiry timestamp.
        'GIFTABLE',
        d.description, d.voucher_uoa, d.voucher_value, d.location_name,
        d.geo_lat, d.geo_lng, d.email, d.website, d.phone, d.terms,
        d.icon_url, d.banner_url, d.marker_icon, d.marker_color,
        NULLIF(d.contract_version, ''), d.platform_contract_id,
        COALESCE(existing.display_symbol, d.display_symbol,
                 CASE WHEN btrim(d.symbol) COLLATE "C" ~ '^[A-Za-z0-9]{3,6}$'
                      THEN upper(btrim(d.symbol) COLLATE "C") END)
    FROM deploy d
    LEFT JOIN vouchers existing ON existing.chain_id = d.chain_id AND lower(existing.address) = lower(d.address)
    ON CONFLICT (chain_id, lower(address)) DO UPDATE SET
        name                 = COALESCE(EXCLUDED.name,          vouchers.name),
        symbol               = COALESCE(EXCLUDED.symbol,        vouchers.symbol),
        display_symbol       = COALESCE(vouchers.display_symbol, EXCLUDED.display_symbol),
        decimals             = COALESCE(EXCLUDED.decimals,      vouchers.decimals),
        owner_address        = COALESCE((SELECT o.owner_address FROM catalog_ownership o WHERE o.chain_id = vouchers.chain_id AND o.address = lower(vouchers.address)), vouchers.owner_address, EXCLUDED.owner_address),
        voucher_type         = COALESCE(EXCLUDED.voucher_type,   vouchers.voucher_type),
        description          = COALESCE(EXCLUDED.description,    vouchers.description),
        voucher_uoa          = COALESCE(EXCLUDED.voucher_uoa,    vouchers.voucher_uoa),
        voucher_value        = COALESCE(EXCLUDED.voucher_value,  vouchers.voucher_value),
        location_name        = COALESCE(EXCLUDED.location_name,  vouchers.location_name),
        geo_lat              = COALESCE(EXCLUDED.geo_lat,        vouchers.geo_lat),
        geo_lng              = COALESCE(EXCLUDED.geo_lng,        vouchers.geo_lng),
        email                = COALESCE(EXCLUDED.email,          vouchers.email),
        website              = COALESCE(EXCLUDED.website,        vouchers.website),
        phone                = COALESCE(EXCLUDED.phone,          vouchers.phone),
        terms                = COALESCE(EXCLUDED.terms,          vouchers.terms),
        icon_url             = COALESCE(EXCLUDED.icon_url,       vouchers.icon_url),
        banner_url           = COALESCE(EXCLUDED.banner_url,     vouchers.banner_url),
        marker_icon          = COALESCE(EXCLUDED.marker_icon,    vouchers.marker_icon),
        marker_color         = COALESCE(EXCLUDED.marker_color,   vouchers.marker_color),
        contract_version     = COALESCE(EXCLUDED.contract_version, vouchers.contract_version),
        platform_contract_id = EXCLUDED.platform_contract_id
    RETURNING id
),
linked AS (
    UPDATE deployed_tokens
    SET voucher_id = (SELECT id FROM upserted)
    WHERE id = $1
    RETURNING voucher_id
),
copied_tags AS (
    INSERT INTO voucher_tags (voucher_id, tag_value)
    SELECT (SELECT id FROM upserted), dtt.tag_value
    FROM deployed_token_tags dtt
    WHERE dtt.deployed_token_id = $1
      AND EXISTS (SELECT 1 FROM upserted)
    ON CONFLICT (voucher_id, tag_value) DO NOTHING
    RETURNING voucher_id
)
SELECT id FROM upserted;

--name: release-promoted-voucher-display-claim
DELETE FROM identity_claims c USING deployed_tokens d, otx o
WHERE d.id = $1 AND d.voucher_id IS NOT NULL AND o.id = d.otx_id
  AND c.namespace = 'display_symbol' AND c.owner_kind = 'voucher'
  AND c.owner_key = 'deploy:' || o.tracking_id::TEXT;

--name: insert-deployed-token-tag
INSERT INTO deployed_token_tags (deployed_token_id, tag_value) VALUES ($1, $2);

--name: get-deployed-token-by-address
SELECT dt.id, dt.otx_id, dt.platform_contract_id, dt.status, dt.address, dt.symbol,
       CASE WHEN v.id IS NULL THEN dt.display_symbol ELSE v.display_symbol END AS display_symbol,
       COALESCE(v.display_name, dt.name) AS name, dt.decimals, dt.admin,
       dt.description, dt.website, dt.email, dt.phone, dt.terms, dt.voucher_uoa, dt.voucher_value,
       dt.location_name, dt.geo_lat, dt.geo_lng, dt.icon_url, dt.banner_url,
       dt.marker_icon, dt.marker_color, dt.created_at, dt.updated_at, o.tracking_id,
       COALESCE(array_agg(dtt.tag_value ORDER BY dtt.tag_value) FILTER (WHERE dtt.tag_value IS NOT NULL), ARRAY[]::TEXT[]) AS tags
FROM deployed_tokens dt
INNER JOIN otx o ON dt.otx_id = o.id
LEFT JOIN vouchers v ON v.id = dt.voucher_id
LEFT JOIN deployed_token_tags dtt ON dtt.deployed_token_id = dt.id
WHERE dt.address = $1 AND dt.status = 'CONFIRMED'
GROUP BY dt.id, v.id, o.tracking_id;

--name: get-deployed-token-by-tracking-id
SELECT v.listing_status, dt.id, dt.otx_id, dt.platform_contract_id, dt.status, dt.address, dt.symbol,
       CASE WHEN v.id IS NULL THEN dt.display_symbol ELSE v.display_symbol END AS display_symbol,
       COALESCE(v.display_name, dt.name) AS name, dt.decimals, dt.admin,
       dt.description, dt.website, dt.email, dt.phone, dt.terms, dt.voucher_uoa, dt.voucher_value,
       dt.location_name, dt.geo_lat, dt.geo_lng, dt.icon_url, dt.banner_url,
       dt.marker_icon, dt.marker_color, dt.created_at, dt.updated_at, o.tracking_id,
       COALESCE(array_agg(dtt.tag_value ORDER BY dtt.tag_value) FILTER (WHERE dtt.tag_value IS NOT NULL), ARRAY[]::TEXT[]) AS tags
FROM deployed_tokens dt
INNER JOIN otx o ON dt.otx_id = o.id
LEFT JOIN vouchers v ON v.id = dt.voucher_id
LEFT JOIN deployed_token_tags dtt ON dtt.deployed_token_id = dt.id
WHERE o.tracking_id = $1::uuid AND dt.status = 'CONFIRMED'
GROUP BY dt.id, v.id, o.tracking_id
LIMIT 1;

--name: list-token-tags
SELECT value FROM token_tag ORDER BY value;

--name: find-token-tag
SELECT value FROM token_tag WHERE lower(value) = lower($1) FOR KEY SHARE;

--name: insert-custom-token-tag
INSERT INTO token_tag (value, is_custom) VALUES ($1, true)
ON CONFLICT DO NOTHING;

--name: list-offering-units
SELECT value FROM offering_unit ORDER BY value;

--name: find-offering-unit
SELECT value FROM offering_unit WHERE lower(value) = lower($1) FOR KEY SHARE;

--name: insert-custom-offering-unit
INSERT INTO offering_unit (value, is_custom) VALUES ($1, true)
ON CONFLICT DO NOTHING;

--name: list-units-of-account
SELECT value, is_custom FROM unit_of_account ORDER BY is_custom, value;

--name: find-unit-of-account
SELECT value, is_custom FROM unit_of_account
WHERE lower(value) = lower($1)
FOR KEY SHARE;

--name: insert-custom-unit-of-account
INSERT INTO unit_of_account (value, is_custom) VALUES ($1, true)
ON CONFLICT DO NOTHING;

--name: list-token-tag-vocabulary
SELECT
    tt.value,
    tt.is_custom,
    (SELECT count(*) FROM deployed_token_tags dtt WHERE dtt.tag_value = tt.value) AS deployed_tokens,
    (SELECT count(*) FROM deployed_pool_tags dpt WHERE dpt.tag_value = tt.value) AS deployed_pools,
    (SELECT count(*) FROM voucher_tags vt WHERE vt.tag_value = tt.value) AS vouchers,
    (SELECT count(*) FROM pool_tags pt WHERE pt.tag_value = tt.value) AS pools,
    (SELECT count(*) FROM report_tags rt WHERE rt.tag_value = tt.value) AS posts,
    (SELECT count(*) FROM offering_tags ot WHERE ot.tag_value = tt.value) AS offerings,
    (SELECT count(*) FROM catalog_tags ct WHERE ct.tag_value = tt.value) AS catalogs,
    (SELECT count(*) FROM want_tags wt WHERE wt.tag_value = tt.value) AS wants
FROM token_tag tt
ORDER BY tt.value;

--name: list-offering-unit-vocabulary
SELECT
    ou.value,
    ou.is_custom,
    (SELECT count(*) FROM offerings o WHERE o.unit = ou.value) AS offerings
FROM offering_unit ou
ORDER BY ou.value;

--name: list-unit-of-account-vocabulary
SELECT listed.*,
    listed.profiles + listed.vouchers + listed.pools
        + listed.voucher_deployments + listed.pool_deployments AS total
FROM (
    SELECT
        uoa.value,
        uoa.is_custom,
        (SELECT count(*) FROM users u WHERE u.preferred_currency = uoa.value) AS profiles,
        (SELECT count(*) FROM vouchers v WHERE v.voucher_uoa = uoa.value) AS vouchers,
        (SELECT count(*) FROM pools p WHERE p.unit_of_account = uoa.value) AS pools,
        (SELECT count(*) FROM deployed_tokens dt WHERE dt.voucher_uoa = uoa.value) AS voucher_deployments,
        (SELECT count(*) FROM deployed_pools dp WHERE dp.unit_of_account = uoa.value) AS pool_deployments
    FROM unit_of_account uoa
) listed
ORDER BY listed.is_custom, listed.value;

--name: lock-token-tag
SELECT value, is_custom FROM token_tag
WHERE lower(value) = lower($1)
FOR UPDATE;

--name: lock-offering-unit
SELECT value, is_custom FROM offering_unit
WHERE lower(value) = lower($1)
FOR UPDATE;

--name: lock-unit-of-account
SELECT value, is_custom FROM unit_of_account
WHERE lower(value) = lower($1)
FOR UPDATE;

--name: rename-token-tag
UPDATE token_tag SET value = $2 WHERE value = $1 RETURNING value;

--name: rename-custom-offering-unit
UPDATE offering_unit SET value = $2 WHERE value = $1 AND is_custom RETURNING value;

--name: rename-custom-unit-of-account
UPDATE unit_of_account SET value = $2 WHERE value = $1 AND is_custom RETURNING value;

--name: has-unfinished-tag-deployment
SELECT EXISTS (
    SELECT 1 FROM river_job
    WHERE kind IN ('TOKEN_DEPLOY', 'POOL_DEPLOY')
      AND state NOT IN ('completed', 'cancelled', 'discarded')
      AND args->'tags' ? $1
);

--name: has-unfinished-unit-of-account-deployment
SELECT EXISTS (
    SELECT 1 FROM river_job
    WHERE state NOT IN ('completed', 'cancelled', 'discarded')
      AND (
        (kind = 'TOKEN_DEPLOY' AND lower(args->>'voucherUoa') = lower($1))
        OR (kind = 'POOL_DEPLOY' AND lower(args->>'unitOfAccount') = lower($1))
      )
);

--name: delete-unused-custom-unit-of-account
WITH usage AS (
    SELECT
        (SELECT count(*) FROM users u WHERE u.preferred_currency = $1) AS profiles,
        (SELECT count(*) FROM vouchers v WHERE v.voucher_uoa = $1) AS vouchers,
        (SELECT count(*) FROM pools p WHERE p.unit_of_account = $1) AS pools,
        (SELECT count(*) FROM deployed_tokens dt WHERE dt.voucher_uoa = $1) AS voucher_deployments,
        (SELECT count(*) FROM deployed_pools dp WHERE dp.unit_of_account = $1) AS pool_deployments
), deleted_value AS (
    DELETE FROM unit_of_account
    WHERE value = $1
      AND is_custom
      AND (SELECT profiles + vouchers + pools + voucher_deployments + pool_deployments FROM usage) = 0
    RETURNING value
)
SELECT usage.*, EXISTS (SELECT 1 FROM deleted_value) AS deleted FROM usage;

--name: delete-custom-token-tag
WITH
deleted_deployed_tokens AS (
    DELETE FROM deployed_token_tags WHERE tag_value = $1 RETURNING 1
),
deleted_deployed_pools AS (
    DELETE FROM deployed_pool_tags WHERE tag_value = $1 RETURNING 1
),
deleted_vouchers AS (
    DELETE FROM voucher_tags WHERE tag_value = $1 RETURNING 1
),
deleted_pools AS (
    DELETE FROM pool_tags WHERE tag_value = $1 RETURNING 1
),
deleted_posts AS (
    DELETE FROM report_tags WHERE tag_value = $1 RETURNING 1
),
deleted_offerings AS (
    DELETE FROM offering_tags WHERE tag_value = $1 RETURNING 1
),
deleted_catalogs AS (
    DELETE FROM catalog_tags WHERE tag_value = $1 RETURNING 1
),
deleted_wants AS (
    DELETE FROM want_tags WHERE tag_value = $1 RETURNING 1
),
deleted_value AS (
    DELETE FROM token_tag
    WHERE value = $1
      AND is_custom
      AND (
        (SELECT count(*) FROM deleted_deployed_tokens)
        + (SELECT count(*) FROM deleted_deployed_pools)
        + (SELECT count(*) FROM deleted_vouchers)
        + (SELECT count(*) FROM deleted_pools)
        + (SELECT count(*) FROM deleted_posts)
        + (SELECT count(*) FROM deleted_offerings)
        + (SELECT count(*) FROM deleted_catalogs)
        + (SELECT count(*) FROM deleted_wants)
      ) >= 0
    RETURNING value
)
SELECT
    (SELECT count(*) FROM deleted_deployed_tokens) AS deployed_tokens,
    (SELECT count(*) FROM deleted_deployed_pools) AS deployed_pools,
    (SELECT count(*) FROM deleted_vouchers) AS vouchers,
    (SELECT count(*) FROM deleted_pools) AS pools,
    (SELECT count(*) FROM deleted_posts) AS posts,
    (SELECT count(*) FROM deleted_offerings) AS offerings,
    (SELECT count(*) FROM deleted_catalogs) AS catalogs,
    (SELECT count(*) FROM deleted_wants) AS wants,
    EXISTS (SELECT 1 FROM deleted_value) AS deleted;

--name: delete-custom-offering-unit
WITH
cleared_offerings AS (
    UPDATE offerings SET unit = NULL WHERE unit = $1 RETURNING 1
),
deleted_value AS (
    DELETE FROM offering_unit
    WHERE value = $1
      AND is_custom
      AND (SELECT count(*) FROM cleared_offerings) >= 0
    RETURNING value
)
SELECT
    (SELECT count(*) FROM cleared_offerings) AS offerings,
    EXISTS (SELECT 1 FROM deleted_value) AS deleted;

-- A symbol is occupied by a catalog row or by a deployment which may still
-- land on-chain. FAILED deployments are deliberately reusable. The suffix
-- predicate mirrors the client's bare-stem plus numeric-suffix candidates;
-- unrelated symbols which merely share the prefix do not occupy it.
--name: list-taken-voucher-symbols
SELECT upper(symbol_key) AS symbol
FROM (
    SELECT symbol_key FROM clc_symbol_occupancy('symbol')
    UNION SELECT symbol_key FROM clc_symbol_occupancy('display_symbol')
) occupied
WHERE starts_with(symbol_key, lower($1))
  AND (symbol_key = lower($1) OR substring(symbol_key FROM char_length($1) + 1) ~ '^[0-9]{1,2}$')
ORDER BY symbol_key LIMIT 128;

--name: list-taken-pool-symbols
SELECT upper(symbol_key) AS symbol
FROM (
    SELECT symbol_key FROM clc_symbol_occupancy('symbol')
    UNION SELECT symbol_key FROM clc_symbol_occupancy('display_symbol')
) occupied
WHERE starts_with(symbol_key, lower($1))
  AND (symbol_key = lower($1) OR substring(symbol_key FROM char_length($1) + 1) ~ '^[0-9]{1,2}$')
ORDER BY symbol_key LIMIT 128;

--name: list-taken-display-symbols
SELECT DISTINCT upper(symbol_key) AS symbol
FROM clc_symbol_occupancy('display_symbol')
WHERE starts_with(symbol_key, lower($1))
  AND (symbol_key = lower($1) OR substring(symbol_key FROM char_length($1) + 1) ~ '^[0-9]{1,2}$')
ORDER BY symbol LIMIT 128;

--name: try-reserve-native-symbol
SELECT try_reserve_clc_native_symbol($1, $2, $3);

--name: reserve-display-symbol
SELECT claim_clc_display_symbol($1, $2, $3);

-- A display name is occupied by a catalog row or by a deploy which may still
-- land on-chain. FAILED deploys are deliberately reusable, as with symbols, and
-- a retired voucher keeps its label: the address stays resolvable and reusing
-- the name would make old references ambiguous.
--
-- $1 is the caller-normalized name (trimmed, inner whitespace collapsed,
-- lowercased) -- normalizeDeployName in Go produces exactly what the indexed
-- expression here produces. $2 excludes the row being renamed so an owner can
-- re-save its own name; it is NULL on deploy.
--name: voucher-display-name-taken
SELECT EXISTS (
    SELECT 1
    FROM vouchers
    WHERE lower(regexp_replace(btrim(COALESCE(display_name, name)), '\s+', ' ', 'g')) = $1
      AND ($2::TEXT IS NULL OR lower(address) <> lower($2))
    UNION ALL
    SELECT 1
    FROM deployed_tokens
    WHERE status IN ('PENDING', 'CONFIRMED')
      AND lower(regexp_replace(btrim(name), '\s+', ' ', 'g')) = $1
      AND ($2::TEXT IS NULL OR address IS NULL OR lower(address) <> lower($2))
);

--name: pool-display-name-taken
SELECT EXISTS (SELECT 1 FROM identity_claims
WHERE namespace = 'recipient' AND name = $1
  AND ($2::TEXT IS NULL OR owner_kind <> 'pool' OR owner_key NOT LIKE '%:' || lower($2)));

--name: get-protocol-address
SELECT address FROM protocol_addresses WHERE key = $1;

--name: set-protocol-address
INSERT INTO protocol_addresses (key, address) VALUES ($1, $2)
ON CONFLICT (key) DO UPDATE SET address = EXCLUDED.address, updated_at = CURRENT_TIMESTAMP;

-- Deployed pools
--name: insert-deployed-pool
INSERT INTO deployed_pools (
    otx_id, platform_contract_id, status, name, symbol, decimals,
    token_registry_address, limiter_address, fee_policy_address, quoter_address, quoter_type,
    protocol_fee_controller_address, fees_decoupled, fee_ppm, fee_address, admin,
    description, unit_of_account, website, email, phone, terms, location_name, geo_lat, geo_lng, image_url, banner_url
) VALUES ($1, $2, 'PENDING', $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20, $21, $22, $23, $24, $25, $26)
RETURNING id;

--name: confirm-deployed-pool
UPDATE deployed_pools
SET address = $2, status = 'CONFIRMED'
WHERE otx_id = $1 AND status = 'PENDING'
RETURNING id;

--name: fail-deployed-pool
UPDATE deployed_pools
SET status = 'FAILED'
WHERE otx_id = $1 AND status = 'PENDING';

-- Confirm-path promotion for pools. Same contract as
-- upsert-voucher-from-deploy: derive chain_id from the real factory, match the
-- catalog on lower(address), let the fresh deploy win field by field, and link
-- the pipeline row — all inside the confirming transaction.
--
-- default_voucher_id has no counterpart on the deploy row and is left to the
-- importer and pool sync. fee_ppm and fee_address do: they are what the deploy
-- initialized FeePolicy and SwapPool with, and a later on-chain setDefaultFee or
-- setFeeAddress is the indexer's to project — COALESCE keeps a projected value
-- rather than resetting it to the deploy's.
--name: upsert-pool-from-deploy
WITH deploy AS (
    SELECT
        pc.chain_id,
        dp.id AS deployed_pool_id,
        dp.address,
        dp.name,
        dp.symbol,
        dp.decimals,
        dp.admin,
        dp.token_registry_address,
        dp.limiter_address,
        dp.quoter_address, dp.quoter_type,
        dp.fee_policy_address,
        dp.protocol_fee_controller_address,
        dp.fees_decoupled,
        dp.fee_ppm,
        dp.fee_address,
        dp.description,
        dp.unit_of_account,
        dp.website,
        dp.email,
        dp.phone,
        dp.terms,
        dp.location_name,
        dp.geo_lat,
        dp.geo_lng,
        dp.image_url,
        dp.banner_url,
        dp.platform_contract_id
    FROM deployed_pools dp
    INNER JOIN platform_contracts pc ON pc.id = dp.platform_contract_id
    WHERE dp.id = $1 AND dp.address IS NOT NULL
),
upserted AS (
    INSERT INTO pools (
        chain_id, address, name, symbol, decimals, owner_address,
        token_registry_address, limiter_address, quoter_address, quoter_type, fee_policy_address,
        protocol_fee_controller_address, fees_decoupled, fee_ppm, fee_address,
        description, unit_of_account,
        location_name, geo_lat, geo_lng, email, website, phone, terms,
        image_url, banner_url, platform_contract_id
    )
    SELECT
        d.chain_id, d.address, d.name, d.symbol, d.decimals,
        COALESCE((SELECT o.owner_address FROM catalog_ownership o
                  WHERE o.chain_id = d.chain_id AND o.address = lower(d.address)), d.admin),
        d.token_registry_address, d.limiter_address, d.quoter_address, d.quoter_type,
        d.fee_policy_address, d.protocol_fee_controller_address, d.fees_decoupled,
        d.fee_ppm, d.fee_address,
        d.description, d.unit_of_account, d.location_name, d.geo_lat, d.geo_lng,
        d.email, d.website, d.phone, d.terms, d.image_url, d.banner_url,
        d.platform_contract_id
    FROM deploy d
    ON CONFLICT (chain_id, lower(address)) DO UPDATE SET
        name                            = COALESCE(EXCLUDED.name,     pools.name),
        symbol                          = COALESCE(EXCLUDED.symbol,   pools.symbol),
        decimals                        = COALESCE(EXCLUDED.decimals, pools.decimals),
        owner_address                   = COALESCE((SELECT o.owner_address FROM catalog_ownership o WHERE o.chain_id = pools.chain_id AND o.address = lower(pools.address)), pools.owner_address, EXCLUDED.owner_address),
        token_registry_address          = COALESCE(EXCLUDED.token_registry_address, pools.token_registry_address),
        limiter_address                 = COALESCE(EXCLUDED.limiter_address, pools.limiter_address),
        quoter_address                  = COALESCE(EXCLUDED.quoter_address, pools.quoter_address),
        quoter_type                     = COALESCE(EXCLUDED.quoter_type, pools.quoter_type),
        fee_policy_address              = COALESCE(EXCLUDED.fee_policy_address, pools.fee_policy_address),
        protocol_fee_controller_address = COALESCE(EXCLUDED.protocol_fee_controller_address, pools.protocol_fee_controller_address),
        fees_decoupled                  = COALESCE(EXCLUDED.fees_decoupled, pools.fees_decoupled),
        fee_ppm                         = COALESCE(pools.fee_ppm, EXCLUDED.fee_ppm),
        fee_address                     = COALESCE(pools.fee_address, EXCLUDED.fee_address),
        description                     = COALESCE(EXCLUDED.description, pools.description),
        unit_of_account                 = COALESCE(EXCLUDED.unit_of_account, pools.unit_of_account),
        location_name                   = COALESCE(EXCLUDED.location_name, pools.location_name),
        geo_lat                         = COALESCE(EXCLUDED.geo_lat, pools.geo_lat),
        geo_lng                         = COALESCE(EXCLUDED.geo_lng, pools.geo_lng),
        email                           = COALESCE(EXCLUDED.email,   pools.email),
        website                         = COALESCE(EXCLUDED.website, pools.website),
        phone                           = COALESCE(EXCLUDED.phone,   pools.phone),
        terms                           = COALESCE(EXCLUDED.terms,   pools.terms),
        image_url                       = COALESCE(EXCLUDED.image_url, pools.image_url),
        banner_url                      = COALESCE(EXCLUDED.banner_url, pools.banner_url),
        platform_contract_id            = EXCLUDED.platform_contract_id
    RETURNING id
),
linked AS (
    UPDATE deployed_pools
    SET pool_id = (SELECT id FROM upserted)
    WHERE id = $1
    RETURNING pool_id
),
copied_tags AS (
    INSERT INTO pool_tags (pool_id, tag_value)
    SELECT (SELECT id FROM upserted), dpt.tag_value
    FROM deployed_pool_tags dpt
    WHERE dpt.deployed_pool_id = $1
      AND EXISTS (SELECT 1 FROM upserted)
    ON CONFLICT (pool_id, tag_value) DO NOTHING
    RETURNING pool_id
)
SELECT id FROM upserted;

--name: insert-deployed-pool-tag
INSERT INTO deployed_pool_tags (deployed_pool_id, tag_value) VALUES ($1, $2);

--name: get-deployed-pool-by-address
SELECT dp.id, dp.otx_id, dp.platform_contract_id, dp.status, dp.address, dp.name, dp.symbol, dp.decimals,
    dp.token_registry_address, dp.limiter_address, dp.fee_policy_address, dp.quoter_address, dp.quoter_type,
    dp.protocol_fee_controller_address, dp.fees_decoupled, dp.fee_ppm, dp.fee_address, dp.admin,
    dp.description, dp.unit_of_account, dp.website, dp.email, dp.phone, dp.terms, dp.location_name, dp.geo_lat, dp.geo_lng,
    dp.image_url, dp.banner_url, dp.created_at, dp.updated_at, o.tracking_id,
    COALESCE(array_agg(dpt.tag_value ORDER BY dpt.tag_value) FILTER (WHERE dpt.tag_value IS NOT NULL), ARRAY[]::TEXT[]) AS tags
FROM deployed_pools dp
INNER JOIN otx o ON dp.otx_id = o.id
LEFT JOIN deployed_pool_tags dpt ON dpt.deployed_pool_id = dp.id
WHERE lower(dp.address) = lower($1) AND dp.status = 'CONFIRMED'
GROUP BY dp.id, o.tracking_id;

--name: get-deployed-pool-by-tracking-id
SELECT dp.id, dp.otx_id, dp.platform_contract_id, dp.status, dp.address, dp.name, dp.symbol, dp.decimals,
    dp.token_registry_address, dp.limiter_address, dp.fee_policy_address, dp.quoter_address, dp.quoter_type,
    dp.protocol_fee_controller_address, dp.fees_decoupled, dp.fee_ppm, dp.fee_address, dp.admin,
    dp.description, dp.unit_of_account, dp.website, dp.email, dp.phone, dp.terms, dp.location_name, dp.geo_lat, dp.geo_lng,
    dp.image_url, dp.banner_url, dp.created_at, dp.updated_at, o.tracking_id,
    (SELECT p.listing_status FROM pools p WHERE p.id = dp.pool_id) AS listing_status,
    COALESCE(array_agg(dpt.tag_value ORDER BY dpt.tag_value) FILTER (WHERE dpt.tag_value IS NOT NULL), ARRAY[]::TEXT[]) AS tags
FROM deployed_pools dp
INNER JOIN otx o ON dp.otx_id = o.id
LEFT JOIN deployed_pool_tags dpt ON dpt.deployed_pool_id = dp.id
WHERE o.tracking_id = $1::uuid AND dp.status = 'CONFIRMED'
GROUP BY dp.id, o.tracking_id
LIMIT 1;

-- Oracle feeds
--name: get-oracle-feed-by-name
SELECT id, chain_id, name, address, description, decimals, max_staleness_seconds, created_at, updated_at
FROM oracle_feeds
WHERE chain_id = $1 AND name = $2;

--name: list-oracle-feeds
SELECT id, chain_id, name, address, description, decimals, max_staleness_seconds, created_at, updated_at
FROM oracle_feeds
WHERE chain_id = $1
ORDER BY name;

--name: get-otx-by-tracking-id
SELECT otx.id, otx.tracking_id, otx.otx_type, k.public_key, otx.raw_tx, otx.tx_hash,
    otx.nonce, otx.replaced, otx.created_at, otx.updated_at, d.status
FROM otx
INNER JOIN dispatch d ON otx.id = d.otx_id
INNER JOIN keystore k ON otx.signer_account = k.id
WHERE otx.tracking_id = $1::uuid
ORDER BY otx.id;

--name: get-otx-by-account
SELECT otx.id, otx.tracking_id, otx.otx_type, k.public_key, otx.raw_tx, otx.tx_hash,
    otx.nonce, otx.replaced, otx.created_at, otx.updated_at, d.status
FROM otx
INNER JOIN dispatch d ON otx.id = d.otx_id
INNER JOIN keystore k ON otx.signer_account = k.id
WHERE k.public_key = $1
ORDER BY otx.id DESC
LIMIT $2;

--name: get-otx-by-account-next
-- Keyset window is fetched ascending (the rows immediately after the cursor)
-- then re-sorted descending in SQL so the API never reorders rows in memory.
SELECT * FROM (
    SELECT otx.id, otx.tracking_id, otx.otx_type, k.public_key, otx.raw_tx, otx.tx_hash,
        otx.nonce, otx.replaced, otx.created_at, otx.updated_at, d.status
    FROM otx
    INNER JOIN dispatch d ON otx.id = d.otx_id
    INNER JOIN keystore k ON otx.signer_account = k.id
    WHERE k.public_key = $1 AND otx.id > $2
    ORDER BY otx.id ASC
    LIMIT $3
) page
ORDER BY page.id DESC;

--name: get-otx-by-account-prev
SELECT otx.id, otx.tracking_id, otx.otx_type, k.public_key, otx.raw_tx, otx.tx_hash,
    otx.nonce, otx.replaced, otx.created_at, otx.updated_at, d.status
FROM otx
INNER JOIN dispatch d ON otx.id = d.otx_id
INNER JOIN keystore k ON otx.signer_account = k.id
WHERE k.public_key = $1 AND otx.id < $2
ORDER BY otx.id DESC
LIMIT $3;

-- The operator console's OTX page: every origin transaction the service signed,
-- newest first, narrowed by an optional type and dispatch status. Unlike
-- get-otx-by-account this is not scoped to one signer, and it omits raw_tx —
-- a page of 100 raw transactions is a payload nothing on that screen reads.
--
-- The two filters are written as `$n = '' OR col = $n` so one statement serves
-- the filtered and unfiltered reads. Both columns are indexed (migration 019);
-- the ordering is the primary key, so an unfiltered page is a backward index
-- scan.
--name: list-otx
SELECT otx.id, otx.tracking_id, otx.otx_type, k.public_key, otx.tx_hash,
    otx.nonce, otx.replaced, otx.created_at, otx.updated_at, d.status
FROM otx
INNER JOIN dispatch d ON otx.id = d.otx_id
INNER JOIN keystore k ON otx.signer_account = k.id
WHERE ($1 = '' OR otx.otx_type = $1) AND ($2 = '' OR d.status = $2)
ORDER BY otx.id DESC
LIMIT $3;

--name: list-otx-next
SELECT otx.id, otx.tracking_id, otx.otx_type, k.public_key, otx.tx_hash,
    otx.nonce, otx.replaced, otx.created_at, otx.updated_at, d.status
FROM otx
INNER JOIN dispatch d ON otx.id = d.otx_id
INNER JOIN keystore k ON otx.signer_account = k.id
WHERE ($1 = '' OR otx.otx_type = $1) AND ($2 = '' OR d.status = $2) AND otx.id < $3
ORDER BY otx.id DESC
LIMIT $4;

-- Keyset window fetched ascending (the rows immediately above the cursor) then
-- re-sorted descending in SQL, so the API never reorders rows in memory.
--name: list-otx-prev
SELECT * FROM (
    SELECT otx.id, otx.tracking_id, otx.otx_type, k.public_key, otx.tx_hash,
        otx.nonce, otx.replaced, otx.created_at, otx.updated_at, d.status
    FROM otx
    INNER JOIN dispatch d ON otx.id = d.otx_id
    INNER JOIN keystore k ON otx.signer_account = k.id
    WHERE ($1 = '' OR otx.otx_type = $1) AND ($2 = '' OR d.status = $2) AND otx.id > $3
    ORDER BY otx.id ASC
    LIMIT $4
) page
ORDER BY page.id DESC;

--name: peek-nonce
SELECT next_nonce FROM noncestore
INNER JOIN keystore ON keystore.id = noncestore.keystore_id
WHERE keystore.public_key = $1;

--name: check-keypair
SELECT active FROM keystore WHERE public_key = $1;

-- Users
--name: insert-user
INSERT INTO users (blockchain_address, name, email, role, status)
VALUES ($1, $2, NULLIF($3, ''), $4::user_role, $5::user_status)
RETURNING id, blockchain_address AS ethereum_address, username, name, COALESCE(email, '') AS email, COALESCE(phone, '') AS phone, COALESCE(country, '') AS country, preferred_currency, bio, website, location_name, geo_lat, geo_lng, avatar_url, role, status, max_pools, max_tokens, max_catalogs, max_offers, max_wants, created_at, updated_at;

--name: get-user-by-address
SELECT id, blockchain_address AS ethereum_address, username, name, COALESCE(email, '') AS email, COALESCE(phone, '') AS phone, COALESCE(country, '') AS country, preferred_currency, bio, website, location_name, geo_lat, geo_lng, avatar_url, role, status, max_pools, max_tokens, max_catalogs, max_offers, max_wants, created_at, updated_at
FROM users
WHERE LOWER(blockchain_address) = LOWER($1)
LIMIT 1;

--name: get-user-by-id
SELECT id, blockchain_address AS ethereum_address, username, name, COALESCE(email, '') AS email, COALESCE(phone, '') AS phone, COALESCE(country, '') AS country, preferred_currency, bio, website, location_name, geo_lat, geo_lng, avatar_url, role, status, max_pools, max_tokens, max_catalogs, max_offers, max_wants, created_at, updated_at
FROM users
WHERE id = $1;

--name: get-user-access-by-id
SELECT u.blockchain_address, u.role, u.status,
    COALESCE(r.state, 'ACTIVE') AS lifecycle, r.closes_at
FROM users u
LEFT JOIN account_retirements r ON r.user_id = u.id AND r.restored_at IS NULL
WHERE u.id = $1;

-- Key rotation (migration 069). The account moves from $1 (old address) to $2
-- (new address); both are checksummed, and each column keeps the case it is
-- written in elsewhere.
--name: lock-user-address-rotation
SELECT pg_advisory_xact_lock(hashtextextended('user-address:' || lower($1::TEXT), 0));

--name: get-address-rotation-by-old-address
SELECT id, user_id, old_address, new_address, initiated_by, admin_user_id, created_at
FROM address_rotations
WHERE lower(old_address) = lower($1::TEXT);

--name: list-address-rotations-by-user
SELECT id, user_id, old_address, new_address, initiated_by, admin_user_id, created_at
FROM address_rotations
WHERE user_id = $1
ORDER BY created_at DESC, id DESC;

--name: lock-user-for-rotation
SELECT blockchain_address
FROM users
WHERE id = $1
FOR UPDATE;

-- A deployment confirming after the move would put the catalog row under the
-- old address. An hour bounds it: a deploy job lost before it wrote an OTX must
-- not block the account forever.
--name: count-in-flight-user-deployments
SELECT COUNT(*)
FROM user_deployments ud
WHERE ud.user_id = $1
  AND ud.created_at > now() - INTERVAL '1 hour'
  AND NOT EXISTS (
      SELECT 1
      FROM otx o
      LEFT JOIN deployed_tokens dt ON dt.otx_id = o.id
      LEFT JOIN deployed_pools dp ON dp.otx_id = o.id
      WHERE o.tracking_id = ud.tracking_id
        AND COALESCE(dt.status, dp.status) IN ('CONFIRMED', 'FAILED')
  );

--name: rotate-user-address
UPDATE users
SET blockchain_address = $2::TEXT,
    email = CASE
        WHEN email = 'pending+' || substr(lower($1::TEXT), 3) || '@clc.local'
        THEN 'pending+' || substr(lower($2::TEXT), 3) || '@clc.local'
        ELSE email
    END
WHERE id = $3 AND lower(blockchain_address) = lower($1::TEXT)
RETURNING id, blockchain_address AS ethereum_address, username, name, COALESCE(email, '') AS email, COALESCE(phone, '') AS phone, COALESCE(country, '') AS country, preferred_currency, bio, website, location_name, geo_lat, geo_lng, avatar_url, role, status, max_pools, max_tokens, max_catalogs, max_offers, max_wants, created_at, updated_at;

-- Off-chain records the person wrote or holds under their address. Event logs
-- (retirement_events), relay idempotency rows (relay_operations), deployment
-- admins and chain-derived ownership keep the old address. One UPDATE per
-- table: two data-modifying CTEs updating the same row in one statement apply
-- only one of the changes.
--name: rewrite-rotated-address-references
WITH moved_reports AS (
    UPDATE reports SET
        author_address = CASE WHEN lower(author_address) = lower($1::TEXT) THEN $2::TEXT ELSE author_address END,
        modifier_address = CASE WHEN lower(modifier_address) = lower($1::TEXT) THEN $2::TEXT ELSE modifier_address END
    WHERE lower(author_address) = lower($1::TEXT) OR lower(modifier_address) = lower($1::TEXT)
    RETURNING 1
), moved_verifiers AS (
    UPDATE report_verifiers SET verifier_address = $2::TEXT
    WHERE lower(verifier_address) = lower($1::TEXT)
    RETURNING 1
), moved_offerings AS (
    UPDATE offerings SET seller_address = $2::TEXT
    WHERE lower(seller_address) = lower($1::TEXT)
    RETURNING 1
), moved_voucher_reviews AS (
    UPDATE voucher_reviews SET
        reviewer_address = CASE WHEN reviewer_address = lower($1::TEXT) THEN lower($2::TEXT) ELSE reviewer_address END,
        reply_author_address = CASE WHEN reply_author_address = lower($1::TEXT) THEN lower($2::TEXT) ELSE reply_author_address END
    WHERE reviewer_address = lower($1::TEXT) OR reply_author_address = lower($1::TEXT)
    RETURNING 1
), moved_pool_reviews AS (
    UPDATE pool_reviews SET
        reviewer_address = CASE WHEN reviewer_address = lower($1::TEXT) THEN lower($2::TEXT) ELSE reviewer_address END,
        reply_author_address = CASE WHEN reply_author_address = lower($1::TEXT) THEN lower($2::TEXT) ELSE reply_author_address END
    WHERE reviewer_address = lower($1::TEXT) OR reply_author_address = lower($1::TEXT)
    RETURNING 1
), moved_flags AS (
    UPDATE voucher_review_flags SET
        reporter_address = CASE WHEN reporter_address = lower($1::TEXT) THEN lower($2::TEXT) ELSE reporter_address END,
        resolved_by = CASE WHEN resolved_by = lower($1::TEXT) THEN lower($2::TEXT) ELSE resolved_by END
    WHERE reporter_address = lower($1::TEXT) OR resolved_by = lower($1::TEXT)
    RETURNING 1
), moved_retirements AS (
    UPDATE retirement_requests SET
        requester_address = CASE WHEN requester_address = lower($1::TEXT) THEN lower($2::TEXT) ELSE requester_address END,
        owner_address = CASE WHEN owner_address = lower($1::TEXT) THEN lower($2::TEXT) ELSE owner_address END,
        decision_by = CASE WHEN decision_by = lower($1::TEXT) THEN lower($2::TEXT) ELSE decision_by END
    WHERE requester_address = lower($1::TEXT) OR owner_address = lower($1::TEXT) OR decision_by = lower($1::TEXT)
    RETURNING 1
)
SELECT
    (SELECT COUNT(*) FROM moved_reports) + (SELECT COUNT(*) FROM moved_verifiers)
    + (SELECT COUNT(*) FROM moved_offerings) + (SELECT COUNT(*) FROM moved_voucher_reviews)
    + (SELECT COUNT(*) FROM moved_pool_reviews) + (SELECT COUNT(*) FROM moved_flags)
    + (SELECT COUNT(*) FROM moved_retirements) AS rewritten;

-- A passkey that could sign in, was about to, or was itself carried here by an
-- earlier rotation and not yet re-registered moves with the account as
-- 'moved'. Failed and unverified rows never worked and stay behind.
--name: move-rotated-webauthn-credentials
UPDATE webauthn_credentials
SET address = $2::TEXT, state = 'moved', tracking_id = NULL, carried = true
WHERE address = $1::TEXT AND state IN ('active', 'pending', 'legacy', 'moved')
RETURNING credential_id, address, key_hash, public_key_x::TEXT AS public_key_x, public_key_y::TEXT AS public_key_y,
    tracking_id::TEXT AS tracking_id, state, created_at;

--name: list-moved-webauthn-credentials
SELECT credential_id, address, key_hash, public_key_x::TEXT AS public_key_x, public_key_y::TEXT AS public_key_y,
    tracking_id::TEXT AS tracking_id, state, created_at
FROM webauthn_credentials
WHERE address = $1::TEXT AND state = 'moved'
ORDER BY created_at, credential_id;

--name: insert-address-rotation
INSERT INTO address_rotations (user_id, old_address, new_address, initiated_by, admin_user_id)
VALUES ($1, $2, $3, $4, $5)
RETURNING id, user_id, old_address, new_address, initiated_by, admin_user_id, created_at;

-- Lets a sign-in say "this card was replaced" rather than registering it.
--name: address-is-retired
SELECT EXISTS (SELECT 1 FROM address_rotations WHERE lower(old_address) = lower($1::TEXT));

--name: get-user-by-email
SELECT id, blockchain_address AS ethereum_address, username, name, COALESCE(email, '') AS email, COALESCE(phone, '') AS phone, COALESCE(country, '') AS country, preferred_currency, bio, website, location_name, geo_lat, geo_lng, avatar_url, role, status, max_pools, max_tokens, max_catalogs, max_offers, max_wants, created_at, updated_at
FROM users
WHERE email = $1;

--name: identity-availability
-- NULL skips that identity. Email and phone match users_email_unique and
-- users_phone_unique exactly; the handler lowercases email first, the same way
-- signup does. Username matches normalize_identity_name in the recipient
-- namespace, so a pool display name collides with a username. $4 is the
-- signed-in caller's lowercased address, or NULL: what that user already holds
-- is not taken, keyed the way identity_claims keys a user.
SELECT
    (CASE WHEN $1::text IS NULL THEN NULL ELSE EXISTS (
        SELECT 1 FROM users
        WHERE email = $1::text AND lower(blockchain_address) IS DISTINCT FROM $4::text
    ) END)::boolean,
    (CASE WHEN $2::text IS NULL THEN NULL ELSE EXISTS (
        SELECT 1 FROM users
        WHERE phone = $2::text AND lower(blockchain_address) IS DISTINCT FROM $4::text
    ) END)::boolean,
    (CASE WHEN $3::text IS NULL THEN NULL ELSE EXISTS (
        SELECT 1 FROM identity_claims
        WHERE namespace = 'recipient' AND name = normalize_identity_name($3::text)
        AND (owner_kind, owner_key) IS DISTINCT FROM ('user', $4::text)
    ) END)::boolean;

--name: update-user-status
UPDATE users
SET status = $2::user_status
WHERE lower(blockchain_address) = lower($1)
RETURNING id, blockchain_address AS ethereum_address, username, name, COALESCE(email, '') AS email, COALESCE(phone, '') AS phone, COALESCE(country, '') AS country, preferred_currency, bio, website, location_name, geo_lat, geo_lng, avatar_url, role, status, max_pools, max_tokens, max_catalogs, max_offers, max_wants, created_at, updated_at;

--name: update-user-role
UPDATE users
SET role = $2::user_role
WHERE lower(blockchain_address) = lower($1)
  AND role IN ('USER', 'ADMIN')
RETURNING id, blockchain_address AS ethereum_address, username, name, COALESCE(email, '') AS email, COALESCE(phone, '') AS phone, COALESCE(country, '') AS country, preferred_currency, bio, website, location_name, geo_lat, geo_lng, avatar_url, role, status, max_pools, max_tokens, max_catalogs, max_offers, max_wants, created_at, updated_at;

--name: approve-pending-user-by-address
UPDATE users
SET status = 'APPROVED'::user_status
WHERE blockchain_address = $1 AND status = 'PENDING'::user_status
RETURNING id, blockchain_address AS ethereum_address, username, name, COALESCE(email, '') AS email, COALESCE(phone, '') AS phone, COALESCE(country, '') AS country, preferred_currency, bio, website, location_name, geo_lat, geo_lng, avatar_url, role, status, max_pools, max_tokens, max_catalogs, max_offers, max_wants, created_at, updated_at;

--name: update-user-limits
UPDATE users
SET max_pools = COALESCE($2, max_pools), max_tokens = COALESCE($3, max_tokens),
    max_catalogs = COALESCE($4, max_catalogs), max_offers = COALESCE($5, max_offers),
    max_wants = COALESCE($6, max_wants)
WHERE lower(blockchain_address) = lower($1)
RETURNING id, blockchain_address AS ethereum_address, username, name, COALESCE(email, '') AS email, COALESCE(phone, '') AS phone, COALESCE(country, '') AS country, preferred_currency, bio, website, location_name, geo_lat, geo_lng, avatar_url, role, status, max_pools, max_tokens, max_catalogs, max_offers, max_wants, created_at, updated_at;

--name: update-user-profile
-- Every onboarding preference preserves on omission so older clients cannot
-- erase a profile field they do not know about. An explicitly sent empty bio or
-- website clears it. Location and avatar retain their existing explicit-clear
-- controls because each is a multi-column/value pair respectively.
UPDATE users
SET name = $2,
    email = NULLIF($3, ''),
    phone = NULLIF($4, ''),
    country = $5,
    preferred_currency = COALESCE($6, preferred_currency),
    bio = CASE WHEN $7::TEXT IS NULL THEN bio ELSE NULLIF($7, '') END,
    website = CASE WHEN $8::TEXT IS NULL THEN website ELSE NULLIF($8, '') END,
    location_name = CASE WHEN $9 THEN NULL ELSE COALESCE($10, location_name) END,
    geo_lat = CASE WHEN $9 THEN NULL ELSE COALESCE($11::DOUBLE PRECISION, geo_lat) END,
    geo_lng = CASE WHEN $9 THEN NULL ELSE COALESCE($12::DOUBLE PRECISION, geo_lng) END,
    avatar_url = CASE WHEN $13 THEN NULL ELSE COALESCE($14, avatar_url) END,
    username = COALESCE($15, username)
WHERE blockchain_address = $1
RETURNING id, blockchain_address AS ethereum_address, username, name, COALESCE(email, '') AS email, COALESCE(phone, '') AS phone, COALESCE(country, '') AS country, preferred_currency, bio, website, location_name, geo_lat, geo_lng, avatar_url, role, status, max_pools, max_tokens, max_catalogs, max_offers, max_wants, created_at, updated_at;

-- Public-profile preferences are an assign-all nested object, updated only
-- when a client sends that object. Keeping this separate from the older
-- profile statement means older clients preserve every visibility choice.
--name: update-profile-visibility
UPDATE users SET
    public_profile_enabled = $2,
    public_profile_avatar = $3,
    public_profile_name = $4,
    public_profile_bio = $5,
    public_profile_website = $6,
    public_profile_email = $7,
    public_profile_phone = $8,
    public_profile_country = $9,
    public_profile_location_name = $10,
    public_profile_precise_location = $11,
    public_profile_preferred_currency = $12,
    public_profile_vouchers = $13,
    public_profile_offers = $14,
    public_profile_wants = $15,
    public_profile_pools = $16,
    public_profile_posts = $17,
    public_profile_catalogs = $18,
    public_profile_activity = FALSE
WHERE lower(blockchain_address) = lower($1::TEXT);

--name: get-profile-visibility
SELECT public_profile_enabled, public_profile_avatar, public_profile_name,
    public_profile_bio, public_profile_website, public_profile_email,
    public_profile_phone, public_profile_country,
    public_profile_location_name, public_profile_precise_location,
    public_profile_preferred_currency, public_profile_vouchers,
    public_profile_offers, public_profile_wants, public_profile_pools,
    public_profile_posts, public_profile_catalogs, FALSE AS public_profile_activity
FROM users
WHERE lower(blockchain_address) = lower($1::TEXT);

--name: get-public-profile
SELECT u.id, u.blockchain_address AS address, u.username, u.name,
    u.email, u.phone, u.country, u.preferred_currency, u.bio, u.website,
    u.location_name, u.geo_lat, u.geo_lng, u.avatar_url, u.created_at,
    u.public_profile_enabled, u.public_profile_avatar, u.public_profile_name,
    u.public_profile_bio, u.public_profile_website, u.public_profile_email,
    u.public_profile_phone, u.public_profile_country,
    u.public_profile_location_name, u.public_profile_precise_location,
    u.public_profile_preferred_currency, u.public_profile_vouchers,
    u.public_profile_offers, u.public_profile_wants, u.public_profile_pools,
    u.public_profile_posts, u.public_profile_catalogs, FALSE AS public_profile_activity
FROM users u
WHERE lower(u.blockchain_address) = lower($1::TEXT)
  AND u.status = 'APPROVED'
  AND u.public_profile_enabled
  AND NOT account_retiring(u.blockchain_address);

-- Every section statement repeats the profile gate. A preference changed
-- between the profile and page reads therefore closes the page rather than
-- leaking one last page from a stale handler decision.
--name: list-public-profile-vouchers
SELECT v.id::BIGINT, v.address AS resource_id, 'voucher'::TEXT AS kind,
    COALESCE(v.display_name, v.name, v.display_symbol, v.address) AS name,
    v.icon_url AS image_url, v.description, v.symbol, v.display_symbol,
    CASE WHEN lower(v.owner_address) = lower(u.blockchain_address)
        THEN 'direct' ELSE 'multisig' END AS management
FROM users u
JOIN vouchers v ON lower(v.owner_address) = lower(u.blockchain_address)
    OR EXISTS (SELECT 1 FROM safe_signers ss
        WHERE ss.chain_id = v.chain_id
          AND ss.safe_address = lower(v.owner_address)
          AND ss.signer = lower(u.blockchain_address))
WHERE lower(u.blockchain_address) = lower($1::TEXT)
  AND u.status = 'APPROVED' AND u.public_profile_enabled
  AND u.public_profile_vouchers AND NOT account_retiring(u.blockchain_address)
  AND v.active AND v.listing_status = 'approved' AND ($2::BIGINT = 0 OR v.id < $2)
ORDER BY v.id DESC LIMIT $3;

--name: list-public-profile-offers
SELECT o.id::BIGINT, v.address AS resource_id, 'offer'::TEXT AS kind,
    o.commodity_name AS name, o.image_url,
    NULLIF(o.description, '') AS description, v.symbol, v.display_symbol,
    CASE WHEN lower(v.owner_address) = lower(u.blockchain_address)
        THEN 'direct' ELSE 'multisig' END AS management
FROM users u
JOIN vouchers v ON lower(v.owner_address) = lower(u.blockchain_address)
    OR EXISTS (SELECT 1 FROM safe_signers ss
        WHERE ss.chain_id = v.chain_id
          AND ss.safe_address = lower(v.owner_address)
          AND ss.signer = lower(u.blockchain_address))
JOIN offerings o ON o.voucher_id = v.id
WHERE lower(u.blockchain_address) = lower($1::TEXT)
  AND u.status = 'APPROVED' AND u.public_profile_enabled
  AND u.public_profile_offers AND NOT account_retiring(u.blockchain_address)
  AND v.active AND v.listing_status = 'approved' AND o.available AND ($2::BIGINT = 0 OR o.id < $2)
ORDER BY o.id DESC LIMIT $3;

--name: list-public-profile-wants
SELECT w.id::BIGINT, w.id::TEXT AS resource_id, 'want'::TEXT AS kind,
    w.name, w.image_url, NULLIF(w.description, '') AS description,
    NULL::TEXT AS symbol, 'direct'::TEXT AS management
FROM users u JOIN wants w ON w.owner_user_id = u.id
WHERE lower(u.blockchain_address) = lower($1::TEXT)
  AND u.status = 'APPROVED' AND u.public_profile_enabled
  AND u.public_profile_wants AND NOT account_retiring(u.blockchain_address)
  AND w.status = 'OPEN' AND w.listing_status = 'approved' AND NOT w.regional_retired AND w.starts_at <= CURRENT_TIMESTAMP
  AND (w.expires_at IS NULL OR w.expires_at > CURRENT_TIMESTAMP)
  AND ($2::BIGINT = 0 OR w.id < $2)
ORDER BY w.id DESC LIMIT $3;

--name: list-public-profile-pools
SELECT p.id::BIGINT, p.address AS resource_id, 'pool'::TEXT AS kind,
    COALESCE(p.display_name, p.name, p.symbol, p.address) AS name,
    p.image_url, p.description, p.symbol,
    CASE WHEN lower(p.owner_address) = lower(u.blockchain_address)
        THEN 'direct' ELSE 'multisig' END AS management
FROM users u
JOIN pools p ON lower(p.owner_address) = lower(u.blockchain_address)
    OR EXISTS (SELECT 1 FROM safe_signers ss
        WHERE ss.chain_id = p.chain_id
          AND ss.safe_address = lower(p.owner_address)
          AND ss.signer = lower(u.blockchain_address))
WHERE lower(u.blockchain_address) = lower($1::TEXT)
  AND u.status = 'APPROVED' AND u.public_profile_enabled
  AND u.public_profile_pools AND NOT account_retiring(u.blockchain_address)
  AND (p.active AND p.listing_status = 'approved') AND ($2::BIGINT = 0 OR p.id < $2)
ORDER BY p.id DESC LIMIT $3;

--name: list-public-profile-posts
SELECT r.id::BIGINT, r.id::TEXT AS resource_id, 'post'::TEXT AS kind,
    r.title AS name, r.image_url, NULLIF(r.description, '') AS description,
    NULL::TEXT AS symbol, 'direct'::TEXT AS management
FROM users u JOIN reports r ON lower(r.author_address) = lower(u.blockchain_address)
WHERE lower(u.blockchain_address) = lower($1::TEXT)
  AND u.status = 'APPROVED' AND u.public_profile_enabled
  AND u.public_profile_posts AND NOT account_retiring(u.blockchain_address)
  AND r.status = 'APPROVED' AND r.listing_status = 'approved' AND NOT r.regional_retired AND ($2::BIGINT = 0 OR r.id < $2)
ORDER BY r.id DESC LIMIT $3;

--name: list-public-profile-catalogs
SELECT c.id::BIGINT, c.id::TEXT AS resource_id, 'catalog'::TEXT AS kind,
    c.name, c.image_url, c.description,
    NULL::TEXT AS symbol, 'direct'::TEXT AS management
FROM users u JOIN catalogs c ON c.owner_user_id = u.id
WHERE lower(u.blockchain_address) = lower($1::TEXT)
  AND u.status = 'APPROVED' AND u.public_profile_enabled
  AND c.listing_status = 'approved' AND NOT c.regional_retired
  AND u.public_profile_catalogs AND NOT account_retiring(u.blockchain_address)
  AND ($2::BIGINT = 0 OR c.id < $2)
ORDER BY c.id DESC LIMIT $3;

--name: resolve-public-resource-profiles
WITH candidates AS (
    SELECT u.id FROM vouchers v
      JOIN users u ON lower(u.blockchain_address)=lower(v.owner_address)
      WHERE $1::TEXT='voucher' AND v.chain_id=$4::BIGINT AND lower(v.address)=lower($2)
        AND v.active AND v.listing_status = 'approved' AND u.public_profile_vouchers
    UNION
    SELECT u.id FROM vouchers v
      JOIN safe_signers ss ON ss.chain_id=v.chain_id
        AND ss.safe_address=lower(v.owner_address)
      JOIN users u ON lower(u.blockchain_address)=ss.signer
      WHERE $1::TEXT='voucher' AND v.chain_id=$4::BIGINT AND lower(v.address)=lower($2)
        AND v.active AND v.listing_status = 'approved' AND u.public_profile_vouchers
    UNION
    SELECT u.id FROM offerings o JOIN vouchers v ON v.id=o.voucher_id
      JOIN users u ON lower(u.blockchain_address)=lower(v.owner_address)
      WHERE $1::TEXT='offer' AND o.id=$3::BIGINT AND o.available AND v.active AND v.listing_status = 'approved'
        AND u.public_profile_offers
    UNION
    SELECT u.id FROM offerings o JOIN vouchers v ON v.id=o.voucher_id
      JOIN safe_signers ss ON ss.chain_id=v.chain_id
        AND ss.safe_address=lower(v.owner_address)
      JOIN users u ON lower(u.blockchain_address)=ss.signer
      WHERE $1::TEXT='offer' AND o.id=$3::BIGINT AND o.available AND v.active AND v.listing_status = 'approved'
        AND u.public_profile_offers
    UNION
    SELECT u.id FROM users u JOIN wants w ON w.owner_user_id=u.id
      WHERE $1::TEXT='want' AND w.id=$3::BIGINT AND u.public_profile_wants
        AND w.status='OPEN' AND w.listing_status = 'approved' AND NOT w.regional_retired AND w.starts_at<=CURRENT_TIMESTAMP
        AND (w.expires_at IS NULL OR w.expires_at>CURRENT_TIMESTAMP)
    UNION
    SELECT u.id FROM pools p
      JOIN users u ON lower(u.blockchain_address)=lower(p.owner_address)
      WHERE $1::TEXT='pool' AND p.chain_id=$4::BIGINT AND lower(p.address)=lower($2)
        AND (p.active AND p.listing_status = 'approved') AND u.public_profile_pools
    UNION
    SELECT u.id FROM pools p
      JOIN safe_signers ss ON ss.chain_id=p.chain_id
        AND ss.safe_address=lower(p.owner_address)
      JOIN users u ON lower(u.blockchain_address)=ss.signer
      WHERE $1::TEXT='pool' AND p.chain_id=$4::BIGINT AND lower(p.address)=lower($2)
        AND (p.active AND p.listing_status = 'approved') AND u.public_profile_pools
    UNION
    SELECT u.id FROM users u JOIN reports r ON lower(r.author_address)=lower(u.blockchain_address)
      WHERE $1::TEXT='post' AND r.id=$3::BIGINT AND r.status='APPROVED' AND r.listing_status = 'approved' AND NOT r.regional_retired
        AND u.public_profile_posts
    UNION
    SELECT u.id FROM users u JOIN catalogs c ON c.owner_user_id=u.id
      WHERE $1::TEXT='catalog' AND c.id=$3::BIGINT AND c.listing_status = 'approved' AND NOT c.regional_retired
        AND u.public_profile_catalogs
)
SELECT u.blockchain_address AS address, u.username,
    CASE WHEN u.public_profile_avatar THEN u.avatar_url ELSE NULL END AS avatar_url
FROM users u JOIN candidates c ON c.id=u.id
WHERE u.status='APPROVED' AND u.public_profile_enabled
  AND NOT account_retiring(u.blockchain_address)
ORDER BY u.id;

-- User shares
--name: insert-user-share
INSERT INTO user_shares (
    tx_hash, owner_user_id, authorized_user_id, share_permission, extra_note
) VALUES (LOWER($1), $2, $3, $4, NULLIF($5, ''))
ON CONFLICT (LOWER(tx_hash)) DO UPDATE
SET tx_hash = EXCLUDED.tx_hash
WHERE user_shares.owner_user_id = EXCLUDED.owner_user_id
  AND user_shares.authorized_user_id = EXCLUDED.authorized_user_id
  AND user_shares.share_permission = EXCLUDED.share_permission
  AND user_shares.extra_note IS NOT DISTINCT FROM EXCLUDED.extra_note
RETURNING id;

--name: get-user-share-by-tx-hash
SELECT us.id,
    us.owner_user_id,
    us.authorized_user_id,
    us.share_permission,
    COALESCE(us.extra_note, '') AS extra_note,
    us.created_at,
    us.updated_at,
    us.tx_hash,
    owner.name AS owner_name,
    CASE WHEN (us.share_permission & 1) = 1 THEN COALESCE(owner.email, '') ELSE '' END AS email,
    CASE WHEN (us.share_permission & 2) = 2 THEN COALESCE(owner.phone, '') ELSE '' END AS phone,
    CASE WHEN (us.share_permission & 4) = 4 THEN COALESCE(owner.location_name, '') ELSE '' END AS location_name,
    CASE WHEN (us.share_permission & 4) = 4 THEN owner.geo_lat ELSE NULL END AS geo_lat,
    CASE WHEN (us.share_permission & 4) = 4 THEN owner.geo_lng ELSE NULL END AS geo_lng
FROM user_shares us
INNER JOIN users owner ON owner.id = us.owner_user_id
WHERE LOWER(us.tx_hash) = LOWER($1)
  AND $2 IN (us.owner_user_id, us.authorized_user_id)
LIMIT 1;

-- Which of the given transaction hashes carry a private attachment the caller
-- may read. Same visibility rule as get-user-share-by-tx-hash (owner or
-- authorized recipient), but for a whole page of transfers at once, so the
-- activity list can flag them without one request per row.
--name: list-user-share-tx-hashes
SELECT DISTINCT LOWER(us.tx_hash) AS tx_hash
FROM user_shares us
WHERE LOWER(us.tx_hash) = ANY($1::text[])
  AND $2 IN (us.owner_user_id, us.authorized_user_id);

-- Snapshot the claim metadata for every catalog voucher referenced by a
-- supported relayer operation. Missing or incomplete metadata deliberately
-- inserts no row; that transfer remains token-only rather than borrowing a
-- later profile value.
--name: insert-transfer-valuation-snapshots
INSERT INTO transfer_valuation_snapshots (
    tracking_id,
    token_address,
    voucher_value,
    voucher_uoa
)
SELECT $1::uuid,
    v.address,
    v.voucher_value,
    btrim(v.voucher_uoa)
FROM vouchers v
WHERE lower(v.address) = ANY($2::text[])
  AND v.voucher_value IS NOT NULL
  AND v.voucher_value > 0
  AND NULLIF(btrim(v.voucher_uoa), '') IS NOT NULL
  AND char_length(btrim(v.voucher_uoa)) <= 32
ON CONFLICT (tracking_id, token_address) DO NOTHING
RETURNING token_address, voucher_value::text, voucher_uoa;

-- Resolve snapshots through every OTX sharing the tracking id. This keeps the
-- original submitted valuation attached when a relayed transaction is replaced.
--name: list-transfer-valuation-snapshots-by-tx-hashes
SELECT DISTINCT ON (lower(o.tx_hash), lower(s.token_address))
    lower(o.tx_hash) AS tx_hash,
    s.token_address,
    s.voucher_value::text AS voucher_value,
    s.voucher_uoa
FROM transfer_valuation_snapshots s
INNER JOIN otx o ON o.tracking_id = s.tracking_id
WHERE lower(o.tx_hash) = ANY($1::text[])
ORDER BY lower(o.tx_hash), lower(s.token_address), o.id DESC;

-- User deployments
--name: count-user-tokens
SELECT COUNT(*) FROM user_deployments
WHERE user_id = $1 AND resource_type = 'TOKEN';

--name: count-user-pools
SELECT COUNT(*) FROM user_deployments
WHERE user_id = $1 AND resource_type = 'POOL';

--name: insert-user-deployment
INSERT INTO user_deployments (user_id, tracking_id, resource_type)
VALUES ($1, $2::uuid, $3)
RETURNING id;

--name: list-user-deployments
SELECT id, user_id, tracking_id, resource_type, created_at
FROM user_deployments
WHERE user_id = $1
ORDER BY created_at DESC;

--name: get-user-deployment-by-tracking-id
SELECT id, user_id, tracking_id, resource_type, created_at
FROM user_deployments
WHERE tracking_id = $1::uuid AND user_id = $2;

--name: list-all-deployments
SELECT ud.id, ud.user_id, ud.tracking_id, ud.resource_type, ud.created_at,
    u.blockchain_address AS ethereum_address, u.name AS user_name
FROM user_deployments ud
JOIN users u ON u.id = ud.user_id
ORDER BY ud.created_at DESC;

--name: list-tokens-by-user
SELECT dt.id, dt.otx_id, dt.platform_contract_id, dt.status, dt.address, dt.symbol,
    COALESCE(v.display_name, dt.name) AS name, dt.decimals, dt.admin, dt.created_at, dt.updated_at, o.tracking_id
FROM deployed_tokens dt
INNER JOIN otx o ON dt.otx_id = o.id
INNER JOIN user_deployments ud ON ud.tracking_id = o.tracking_id
LEFT JOIN vouchers v ON v.id = dt.voucher_id
WHERE ud.user_id = $1 AND ud.resource_type = 'TOKEN' AND dt.status = 'CONFIRMED'
ORDER BY dt.id DESC
LIMIT $2;

--name: list-tokens-by-user-next
-- Keyset window is fetched ascending (the rows immediately after the cursor)
-- then re-sorted descending in SQL so the API never reorders rows in memory.
SELECT * FROM (
    SELECT dt.id, dt.otx_id, dt.platform_contract_id, dt.status, dt.address, dt.symbol,
        COALESCE(v.display_name, dt.name) AS name, dt.decimals, dt.admin, dt.created_at, dt.updated_at, o.tracking_id
    FROM deployed_tokens dt
    INNER JOIN otx o ON dt.otx_id = o.id
    INNER JOIN user_deployments ud ON ud.tracking_id = o.tracking_id
    LEFT JOIN vouchers v ON v.id = dt.voucher_id
    WHERE ud.user_id = $1 AND ud.resource_type = 'TOKEN' AND dt.status = 'CONFIRMED' AND dt.id > $2
    ORDER BY dt.id ASC
    LIMIT $3
) page
ORDER BY page.id DESC;

--name: list-tokens-by-user-prev
SELECT dt.id, dt.otx_id, dt.platform_contract_id, dt.status, dt.address, dt.symbol,
    COALESCE(v.display_name, dt.name) AS name, dt.decimals, dt.admin, dt.created_at, dt.updated_at, o.tracking_id
FROM deployed_tokens dt
INNER JOIN otx o ON dt.otx_id = o.id
INNER JOIN user_deployments ud ON ud.tracking_id = o.tracking_id
LEFT JOIN vouchers v ON v.id = dt.voucher_id
WHERE ud.user_id = $1 AND ud.resource_type = 'TOKEN' AND dt.status = 'CONFIRMED' AND dt.id < $2
ORDER BY dt.id DESC
LIMIT $3;

-- The authenticated wallet list is ownership-based, not balance- or
-- deployment-based. It deliberately includes retired and unlocated vouchers;
-- public discovery retains its stricter active/geolocation predicates.
--name: list-owned-vouchers
WITH me AS (SELECT lower(u.blockchain_address) AS addr FROM users u WHERE u.id = $1)
SELECT v.id, v.chain_id, v.address, COALESCE(v.display_name, v.name, v.address) AS name,
    COALESCE(v.symbol, left(v.address, 6) || '…' || right(v.address, 4)) AS symbol, v.display_symbol,
    v.decimals, v.icon_url, v.owner_address, v.active
FROM vouchers v
WHERE (lower(v.owner_address) IN (SELECT addr FROM me)
    OR (v.chain_id, lower(v.owner_address)) IN (
        SELECT ss.chain_id, ss.safe_address FROM safe_signers ss INNER JOIN me ON ss.signer = me.addr))
ORDER BY v.id DESC
LIMIT $2;

--name: list-owned-vouchers-next
WITH me AS (SELECT lower(u.blockchain_address) AS addr FROM users u WHERE u.id = $1)
SELECT v.id, v.chain_id, v.address, COALESCE(v.display_name, v.name, v.address) AS name,
    COALESCE(v.symbol, left(v.address, 6) || '…' || right(v.address, 4)) AS symbol, v.display_symbol,
    v.decimals, v.icon_url, v.owner_address, v.active
FROM vouchers v
WHERE (lower(v.owner_address) IN (SELECT addr FROM me)
    OR (v.chain_id, lower(v.owner_address)) IN (
        SELECT ss.chain_id, ss.safe_address FROM safe_signers ss INNER JOIN me ON ss.signer = me.addr)) AND v.id < $2
ORDER BY v.id DESC
LIMIT $3;

--name: list-owned-vouchers-prev
WITH me AS (SELECT lower(u.blockchain_address) AS addr FROM users u WHERE u.id = $1)
SELECT * FROM (
    SELECT v.id, v.chain_id, v.address, COALESCE(v.display_name, v.name, v.address) AS name,
        COALESCE(v.symbol, left(v.address, 6) || '…' || right(v.address, 4)) AS symbol, v.display_symbol,
        v.decimals, v.icon_url, v.owner_address, v.active
    FROM vouchers v
    WHERE (lower(v.owner_address) IN (SELECT addr FROM me)
        OR (v.chain_id, lower(v.owner_address)) IN (
            SELECT ss.chain_id, ss.safe_address FROM safe_signers ss INNER JOIN me ON ss.signer = me.addr)) AND v.id > $2
    ORDER BY v.id ASC
    LIMIT $3
) page
ORDER BY page.id DESC;

-- Vouchers one address owns directly, retired ones included: a replaced sign-in
-- card's vouchers, still owned on chain by the old wallet, that the account
-- must move to its new card. No Safe-owned rows: a multisig's assets are not
-- the card's to move.
--name: list-vouchers-owned-by-address
SELECT v.id, v.chain_id, v.address, COALESCE(v.display_name, v.name, v.address) AS name,
    COALESCE(v.symbol, left(v.address, 6) || '…' || right(v.address, 4)) AS symbol, v.display_symbol,
    v.decimals, v.icon_url, v.owner_address, v.active
FROM vouchers v
WHERE lower(v.owner_address) = lower($1::TEXT)
ORDER BY v.id DESC
LIMIT $2;

--name: list-vouchers-owned-by-address-next
SELECT v.id, v.chain_id, v.address, COALESCE(v.display_name, v.name, v.address) AS name,
    COALESCE(v.symbol, left(v.address, 6) || '…' || right(v.address, 4)) AS symbol, v.display_symbol,
    v.decimals, v.icon_url, v.owner_address, v.active
FROM vouchers v
WHERE lower(v.owner_address) = lower($1::TEXT) AND v.id < $2
ORDER BY v.id DESC
LIMIT $3;

--name: list-vouchers-owned-by-address-prev
SELECT * FROM (
SELECT v.id, v.chain_id, v.address, COALESCE(v.display_name, v.name, v.address) AS name,
    COALESCE(v.symbol, left(v.address, 6) || '…' || right(v.address, 4)) AS symbol, v.display_symbol,
    v.decimals, v.icon_url, v.owner_address, v.active
FROM vouchers v
    WHERE lower(v.owner_address) = lower($1::TEXT) AND v.id > $2
    ORDER BY v.id ASC
    LIMIT $3
) page
ORDER BY page.id DESC;

--name: list-pools-by-user
SELECT dp.id, dp.otx_id, dp.platform_contract_id, dp.status, dp.address, dp.name, dp.symbol, dp.decimals,
    dp.token_registry_address, dp.limiter_address, dp.fee_policy_address, dp.quoter_address, dp.quoter_type,
    dp.protocol_fee_controller_address, dp.fees_decoupled, dp.admin,
    dp.description, dp.website, dp.email, dp.phone, dp.location_name, dp.geo_lat, dp.geo_lng,
    dp.image_url, dp.banner_url, dp.created_at, dp.updated_at, o.tracking_id,
    COALESCE(array_agg(dpt.tag_value ORDER BY dpt.tag_value) FILTER (WHERE dpt.tag_value IS NOT NULL), ARRAY[]::TEXT[]) AS tags
FROM deployed_pools dp
INNER JOIN otx o ON dp.otx_id = o.id
INNER JOIN user_deployments ud ON ud.tracking_id = o.tracking_id
LEFT JOIN deployed_pool_tags dpt ON dpt.deployed_pool_id = dp.id
WHERE ud.user_id = $1 AND ud.resource_type = 'POOL' AND dp.status = 'CONFIRMED'
GROUP BY dp.id, o.tracking_id
ORDER BY dp.id DESC
LIMIT $2;

--name: list-pools-by-user-next
-- Same keyset direction as transfer history: next pages are older (id < cursor).
SELECT dp.id, dp.otx_id, dp.platform_contract_id, dp.status, dp.address, dp.name, dp.symbol, dp.decimals,
    dp.token_registry_address, dp.limiter_address, dp.fee_policy_address, dp.quoter_address, dp.quoter_type,
    dp.protocol_fee_controller_address, dp.fees_decoupled, dp.admin,
    dp.description, dp.website, dp.email, dp.phone, dp.location_name, dp.geo_lat, dp.geo_lng,
    dp.image_url, dp.banner_url, dp.created_at, dp.updated_at, o.tracking_id,
    COALESCE(array_agg(dpt.tag_value ORDER BY dpt.tag_value) FILTER (WHERE dpt.tag_value IS NOT NULL), ARRAY[]::TEXT[]) AS tags
FROM deployed_pools dp
INNER JOIN otx o ON dp.otx_id = o.id
INNER JOIN user_deployments ud ON ud.tracking_id = o.tracking_id
LEFT JOIN deployed_pool_tags dpt ON dpt.deployed_pool_id = dp.id
WHERE ud.user_id = $1 AND ud.resource_type = 'POOL' AND dp.status = 'CONFIRMED' AND dp.id < $2
GROUP BY dp.id, o.tracking_id
ORDER BY dp.id DESC
LIMIT $3;

--name: list-pools-by-user-prev
-- Previous pages move toward newer records (id > cursor).
SELECT * FROM (
    SELECT dp.id, dp.otx_id, dp.platform_contract_id, dp.status, dp.address, dp.name, dp.symbol, dp.decimals,
        dp.token_registry_address, dp.limiter_address, dp.fee_policy_address, dp.quoter_address, dp.quoter_type,
        dp.protocol_fee_controller_address, dp.fees_decoupled, dp.admin,
        dp.description, dp.website, dp.email, dp.phone, dp.location_name, dp.geo_lat, dp.geo_lng,
        dp.image_url, dp.banner_url, dp.created_at, dp.updated_at, o.tracking_id,
        COALESCE(array_agg(dpt.tag_value ORDER BY dpt.tag_value) FILTER (WHERE dpt.tag_value IS NOT NULL), ARRAY[]::TEXT[]) AS tags
    FROM deployed_pools dp
    INNER JOIN otx o ON dp.otx_id = o.id
    INNER JOIN user_deployments ud ON ud.tracking_id = o.tracking_id
    LEFT JOIN deployed_pool_tags dpt ON dpt.deployed_pool_id = dp.id
    WHERE ud.user_id = $1 AND ud.resource_type = 'POOL' AND dp.status = 'CONFIRMED' AND dp.id > $2
    GROUP BY dp.id, o.tracking_id
    ORDER BY dp.id ASC
    LIMIT $3
) page
ORDER BY page.id DESC;

--name: list-all-tokens
SELECT dt.id, dt.otx_id, dt.platform_contract_id, dt.status, dt.address, dt.symbol,
    COALESCE(v.display_name, dt.name) AS name, dt.decimals, dt.admin, dt.created_at, dt.updated_at
FROM deployed_tokens dt
LEFT JOIN vouchers v ON v.id = dt.voucher_id
WHERE dt.status = 'CONFIRMED'
ORDER BY dt.created_at DESC;

--name: list-all-pools
SELECT id, otx_id, platform_contract_id, status, address, name, symbol, decimals,
    token_registry_address, limiter_address, fee_policy_address, quoter_address, quoter_type,
    protocol_fee_controller_address, fees_decoupled, admin, image_url, banner_url, created_at, updated_at
FROM deployed_pools
WHERE status = 'CONFIRMED'
ORDER BY created_at DESC;

-- Global confirmed pools (any user). Full metadata + tags for the app pools tab.
--name: list-confirmed-pools
SELECT dp.id, dp.otx_id, dp.platform_contract_id, dp.status, dp.address, dp.name, dp.symbol, dp.decimals,
    dp.token_registry_address, dp.limiter_address, dp.fee_policy_address, dp.quoter_address, dp.quoter_type,
    dp.protocol_fee_controller_address, dp.fees_decoupled, dp.admin,
    dp.description, dp.website, dp.email, dp.phone, dp.location_name, dp.geo_lat, dp.geo_lng,
    dp.image_url, dp.banner_url, dp.created_at, dp.updated_at, o.tracking_id,
    COALESCE(array_agg(dpt.tag_value ORDER BY dpt.tag_value) FILTER (WHERE dpt.tag_value IS NOT NULL), ARRAY[]::TEXT[]) AS tags
FROM deployed_pools dp
INNER JOIN otx o ON dp.otx_id = o.id
LEFT JOIN deployed_pool_tags dpt ON dpt.deployed_pool_id = dp.id
WHERE dp.status = 'CONFIRMED' AND NOT EXISTS (SELECT 1 FROM pools hidden WHERE hidden.id = dp.pool_id AND hidden.listing_status <> 'approved')
GROUP BY dp.id, o.tracking_id
ORDER BY dp.id DESC
LIMIT $1;

--name: list-confirmed-pools-next
-- Next pages are older records (id < cursor).
SELECT dp.id, dp.otx_id, dp.platform_contract_id, dp.status, dp.address, dp.name, dp.symbol, dp.decimals,
    dp.token_registry_address, dp.limiter_address, dp.fee_policy_address, dp.quoter_address, dp.quoter_type,
    dp.protocol_fee_controller_address, dp.fees_decoupled, dp.admin,
    dp.description, dp.website, dp.email, dp.phone, dp.location_name, dp.geo_lat, dp.geo_lng,
    dp.image_url, dp.banner_url, dp.created_at, dp.updated_at, o.tracking_id,
    COALESCE(array_agg(dpt.tag_value ORDER BY dpt.tag_value) FILTER (WHERE dpt.tag_value IS NOT NULL), ARRAY[]::TEXT[]) AS tags
FROM deployed_pools dp
INNER JOIN otx o ON dp.otx_id = o.id
LEFT JOIN deployed_pool_tags dpt ON dpt.deployed_pool_id = dp.id
WHERE dp.status = 'CONFIRMED' AND NOT EXISTS (SELECT 1 FROM pools hidden WHERE hidden.id = dp.pool_id AND hidden.listing_status <> 'approved') AND dp.id < $1
GROUP BY dp.id, o.tracking_id
ORDER BY dp.id DESC
LIMIT $2;

--name: list-confirmed-pools-prev
-- Previous pages move toward newer records (id > cursor).
SELECT * FROM (
    SELECT dp.id, dp.otx_id, dp.platform_contract_id, dp.status, dp.address, dp.name, dp.symbol, dp.decimals,
        dp.token_registry_address, dp.limiter_address, dp.fee_policy_address, dp.quoter_address, dp.quoter_type,
        dp.protocol_fee_controller_address, dp.fees_decoupled, dp.admin,
        dp.description, dp.website, dp.email, dp.phone, dp.location_name, dp.geo_lat, dp.geo_lng,
        dp.image_url, dp.banner_url, dp.created_at, dp.updated_at, o.tracking_id,
        COALESCE(array_agg(dpt.tag_value ORDER BY dpt.tag_value) FILTER (WHERE dpt.tag_value IS NOT NULL), ARRAY[]::TEXT[]) AS tags
    FROM deployed_pools dp
    INNER JOIN otx o ON dp.otx_id = o.id
    LEFT JOIN deployed_pool_tags dpt ON dpt.deployed_pool_id = dp.id
    WHERE dp.status = 'CONFIRMED' AND NOT EXISTS (SELECT 1 FROM pools hidden WHERE hidden.id = dp.pool_id AND hidden.listing_status <> 'approved') AND dp.id > $1
    GROUP BY dp.id, o.tracking_id
    ORDER BY dp.id ASC
    LIMIT $2
) page
ORDER BY page.id DESC;

-- Set platform contracts implementation and version
--name: set-platform-contracts
UPDATE platform_contracts
SET implementation_address = $1, version = $2, updated_at = CURRENT_TIMESTAMP
WHERE chain_id = $3 AND contract_type = $4::contract_type
RETURNING id, chain_id, contract_type, factory_address, implementation_address, version, created_at, updated_at;

-- Get all platform contracts for a chain
--name: list-platform-contracts
SELECT id, chain_id, contract_type, factory_address, implementation_address, version, created_at, updated_at
FROM platform_contracts
WHERE chain_id = $1;

-- Insert upgrade meta
--name: insert-upgrade-meta
INSERT INTO upgrade_meta (otx_id, proxy_address, contract_type, new_implementation, version)
VALUES ($1, $2, $3::contract_type, $4, $5)
RETURNING id;

-- Get upgrade meta by OTX ID
--name: get-upgrade-meta-by-otx-id
SELECT id, otx_id, proxy_address, contract_type, new_implementation, version, created_at
FROM upgrade_meta
WHERE otx_id = $1;

-- Claim an operation id for a relay submission, in the transaction that queues
-- its job. DO NOTHING rather than raising: a concurrent claim of the same id
-- blocks here until the first transaction ends, then either inserts (the first
-- rolled back) or affects no row (it committed), and the caller reads the
-- winner with get-relay-operation. Nothing aborts the caller's transaction.
--name: insert-relay-operation
INSERT INTO relay_operations (operation_id, user_address, request_digest, tracking_id)
VALUES ($1::uuid, $2, $3, $4::uuid)
ON CONFLICT (operation_id) DO NOTHING;

--name: get-relay-operation
SELECT operation_id::TEXT AS operation_id, user_address, request_digest,
    tracking_id::TEXT AS tracking_id, created_at
FROM relay_operations
WHERE operation_id = $1::uuid;

-- Record a WebAuthn credential carried by a registration relay. Written in the
-- relay worker's transaction, beside the OTX it waits on, and always 'pending':
-- only a successful receipt for tracking_id makes it usable (see
-- settle-webauthn-registration). Conflicts are decided by the caller under
-- get-webauthn-credential-for-update, never silently here.
--name: insert-webauthn-credential
INSERT INTO webauthn_credentials (credential_id, address, key_hash, public_key_x, public_key_y, tracking_id, state)
VALUES ($1, $2, $3, $4, $5, $6::uuid, 'pending');

-- Re-arm a failed registration of the same credential -> address/key mapping
-- under a new tracking id. A 'moved' row (key rotation) is re-armed by the new
-- wallet's root key registering the same key.
--name: rearm-webauthn-credential
UPDATE webauthn_credentials
SET tracking_id = $2::uuid, state = 'pending'
WHERE credential_id = $1 AND state IN ('failed', 'unverified', 'moved');

-- Any-state lookup, locked, for deciding whether a registration conflicts.
--name: get-webauthn-credential-for-update
SELECT credential_id, address, key_hash, public_key_x::TEXT AS public_key_x, public_key_y::TEXT AS public_key_y,
    tracking_id::TEXT AS tracking_id, state, created_at
FROM webauthn_credentials
WHERE credential_id = $1
FOR UPDATE;

-- Any-state lookup without a lock, for the relay handler's early rejection.
--name: get-webauthn-credential
SELECT credential_id, address, key_hash, public_key_x::TEXT AS public_key_x, public_key_y::TEXT AS public_key_y,
    tracking_id::TEXT AS tracking_id, state, created_at
FROM webauthn_credentials
WHERE credential_id = $1;

-- The only lookup a sign-in or recovery path may use: a credential whose
-- registration the chain confirmed. Pending, failed and legacy rows are
-- indistinguishable from an unknown credential here.
--name: get-active-webauthn-credential
SELECT credential_id, address, key_hash, public_key_x::TEXT AS public_key_x, public_key_y::TEXT AS public_key_y,
    tracking_id::TEXT AS tracking_id, state, created_at
FROM webauthn_credentials
WHERE credential_id = $1 AND state = 'active';

-- Every credential mapped to one wallet, for the holder's own Settings screen.
-- Reads persisted state only; no chain call sits behind this.
--name: list-webauthn-credentials-by-address
SELECT credential_id, address, key_hash, public_key_x::TEXT AS public_key_x, public_key_y::TEXT AS public_key_y,
    tracking_id::TEXT AS tracking_id, state, created_at
FROM webauthn_credentials
WHERE address = $1
ORDER BY created_at DESC, credential_id;

-- Re-derive a pending registration's state from every transaction carrying its
-- tracking id, after one of them changed status. A fee bump or republish adds a
-- replacement row under the same tracking id, so one row's REVERTED or LOW_NONCE
-- is not the outcome while another row is still in flight:
--   any SUCCESS                      -> active
--   every row terminal, none SUCCESS -> failed, or back to moved for a passkey
--                                       a key rotation carried (migration 069)
--   otherwise                        -> still pending
-- The terminal set matches store.terminalDispatchStatuses.
--name: settle-webauthn-registration
UPDATE webauthn_credentials c
SET state = CASE
    WHEN EXISTS (
        SELECT 1 FROM otx o INNER JOIN dispatch d ON d.otx_id = o.id
        WHERE o.tracking_id = c.tracking_id AND d.status = 'SUCCESS'
    ) THEN 'active'
    WHEN NOT EXISTS (
        SELECT 1 FROM otx o INNER JOIN dispatch d ON d.otx_id = o.id
        WHERE o.tracking_id = c.tracking_id
          AND d.status NOT IN ('SUCCESS', 'REVERTED', 'LOW_NONCE', 'INVALID_TX')
    ) THEN CASE WHEN c.carried THEN 'moved' ELSE 'failed' END
    ELSE 'pending'
END,
carried = c.carried AND NOT EXISTS (
    SELECT 1 FROM otx o INNER JOIN dispatch d ON d.otx_id = o.id
    WHERE o.tracking_id = c.tracking_id AND d.status = 'SUCCESS'
)
WHERE c.tracking_id = (SELECT tracking_id FROM otx WHERE id = $1)
  AND c.state = 'pending';

-- Rows written before migration 038, awaiting the one-time chain check.
--name: list-legacy-webauthn-credentials
SELECT credential_id, address, key_hash, public_key_x::TEXT AS public_key_x, public_key_y::TEXT AS public_key_y,
    tracking_id::TEXT AS tracking_id, state, created_at
FROM webauthn_credentials
WHERE state = 'legacy'
ORDER BY created_at, credential_id;

-- Move one legacy row to its verdict. Guarded on state so a concurrent
-- registration of the same credential is never overwritten.
--name: resolve-legacy-webauthn-credential
UPDATE webauthn_credentials
SET state = $2
WHERE credential_id = $1 AND state = 'legacy';

-- Fast-forward the relayer noncestore to the on-chain pending nonce, if
-- the stored next_nonce is behind.
--name: set-nonce-if-higher
UPDATE noncestore
SET next_nonce = $2
WHERE keystore_id = (SELECT id FROM keystore WHERE public_key = $1)
  AND next_nonce < $2;

-- Voucher catalog metadata for a set of token addresses (case-insensitive).
-- Serves the token metadata previously joined from federation tables
-- (chain_data_v2.tokens / sarafu_network.vouchers) — the local catalog is the
-- single home for living voucher attributes.
--name: voucher-holder-subject
SELECT v.address, COALESCE(NULLIF(v.display_symbol, ''), v.symbol, '') AS symbol, v.decimals
FROM vouchers v
WHERE lower(v.address) = lower($1::TEXT) AND v.chain_id = $2::BIGINT;

-- Staff access to holder balances is independent from listing management.
-- Only the voucher's pin can grant scoped staff access to a hidden listing.
-- Match regional-covering-regions, including the antimeridian and the rule
-- that an ambiguous shared boundary cannot grant regional authority.
--name: regional-voucher-holder-access
WITH subject AS (
    SELECT geo_lat, geo_lng, active, listing_status FROM vouchers
    WHERE chain_id = $3::BIGINT AND lower(address) = lower($4::TEXT)
), points AS (
    SELECT s.geo_lat AS lat, s.geo_lng AS lng FROM subject s
    UNION
    SELECT u.geo_lat, u.geo_lng FROM users u CROSS JOIN subject s
    WHERE s.active AND s.listing_status = 'approved'
      AND lower(u.blockchain_address) = ANY($5::TEXT[])
)
SELECT EXISTS (
    SELECT 1 FROM users actor
    CROSS JOIN points p
    CROSS JOIN LATERAL (
        SELECT min(r.id) AS region_id FROM marketplace_regions r
        WHERE r.active AND (
            ST_Covers(r.boundary, ST_SetSRID(ST_MakePoint(p.lng, p.lat), 4326))
            OR (ABS(p.lng) = 180 AND ST_Covers(r.boundary, ST_SetSRID(ST_MakePoint(-p.lng, p.lat), 4326)))
        )
        HAVING count(*) = 1
    ) covering
    JOIN marketplace_region_assignments a ON a.region_id = covering.region_id AND a.user_id = actor.id
    WHERE actor.id = $1::BIGINT AND lower(actor.blockchain_address) = lower($2::TEXT)
      AND actor.role = 'REGIONAL_ADMIN' AND actor.status = 'APPROVED' AND NOT user_retiring(actor.id)
      AND p.lat BETWEEN -90 AND 90 AND p.lng BETWEEN -180 AND 180
);

-- Classify only addresses on the already paged balance list. Pool names use
-- the same visibility boundary as the public catalog. Safe contacts come from
-- the tracker projection rather than a network call for every holder.
--name: list-voucher-holder-identities
WITH requested(address) AS (
    SELECT DISTINCT lower(address) FROM unnest($1::TEXT[]) AS holder(address)
)
SELECT h.address,
       CASE
           WHEN p.id IS NOT NULL THEN CASE WHEN p.active AND p.listing_status = 'approved' THEN 'pool' ELSE 'address' END
           WHEN s.safe_address IS NOT NULL THEN 'multisig'
           WHEN u.id IS NOT NULL THEN 'account'
           ELSE 'address'
       END AS kind,
       CASE
           WHEN p.active AND p.listing_status = 'approved' THEN COALESCE(NULLIF(btrim(p.display_name), ''), p.name)
           WHEN u.public_profile_enabled THEN COALESCE(
               CASE WHEN u.public_profile_name THEN NULLIF(btrim(u.name), '') END,
               NULLIF(btrim(u.username), ''))
       END AS display_name,
       COALESCE(u.public_profile_enabled, FALSE) AS has_public_profile,
       CASE WHEN s.safe_address IS NOT NULL THEN COALESCE(signer_options.can_message, FALSE)
            ELSE u.id IS NOT NULL AND h.address <> lower($3::TEXT)
       END AS can_message,
       COALESCE(signer_options.has_public_profiles, FALSE) AS has_public_signer_profiles
FROM requested h
LEFT JOIN pools p ON p.chain_id = $2::BIGINT AND lower(p.address) = h.address
LEFT JOIN safe_state s ON p.id IS NULL AND s.chain_id = $2::BIGINT AND s.safe_address = h.address
LEFT JOIN users u ON p.id IS NULL AND s.safe_address IS NULL AND lower(u.blockchain_address) = h.address
    AND u.status = 'APPROVED' AND NOT account_retiring(u.blockchain_address)
LEFT JOIN LATERAL (
    SELECT bool_or(ss.signer <> lower($3::TEXT)) AS can_message,
           bool_or(signer.public_profile_enabled) AS has_public_profiles
    FROM safe_signers ss
    JOIN users signer ON lower(signer.blockchain_address) = ss.signer
    WHERE ss.chain_id = s.chain_id AND ss.safe_address = s.safe_address
      AND signer.status = 'APPROVED' AND NOT account_retiring(signer.blockchain_address)
) signer_options ON s.safe_address IS NOT NULL;

-- Match the public profile chooser fields and visibility rules. No row means
-- the address is not a known Safe; a known Safe can have an empty profile list.
--name: voucher-holder-signer-profiles
SELECT COALESCE(jsonb_agg(jsonb_build_object(
    'address', u.blockchain_address,
    'username', u.username,
    'avatarUrl', CASE WHEN u.public_profile_avatar THEN u.avatar_url END
) ORDER BY u.id) FILTER (WHERE u.id IS NOT NULL), '[]'::JSONB)
FROM safe_state s
LEFT JOIN safe_signers ss ON ss.chain_id = s.chain_id AND ss.safe_address = s.safe_address
LEFT JOIN users u ON lower(u.blockchain_address) = ss.signer
    AND u.status = 'APPROVED' AND u.public_profile_enabled AND NOT account_retiring(u.blockchain_address)
WHERE s.chain_id = $1::BIGINT AND s.safe_address = lower($2::TEXT)
  AND NOT EXISTS (SELECT 1 FROM pools p WHERE p.chain_id = s.chain_id AND lower(p.address) = s.safe_address)
GROUP BY s.chain_id, s.safe_address;

--name: list-voucher-metadata-by-addresses
SELECT address, symbol, display_symbol, COALESCE(display_name, name) AS name, decimals, icon_url, active,
    voucher_value::text AS voucher_value, voucher_uoa
FROM vouchers
WHERE lower(address) = ANY($1);

-- Pool catalog directory — reads come from the pools
-- catalog, not the deploy pipeline. Cursor-paginated newest-first by id,
-- tags aggregated from pool_tags.
--name: list-pools
SELECT p.id, p.chain_id, p.address, COALESCE(p.display_name, p.name) AS name,
    p.name AS contract_name, p.symbol, p.active, p.owner_address, p.fee_ppm,
    p.fee_address, p.token_registry_address, p.limiter_address, p.quoter_address, p.quoter_type,
    p.fee_policy_address, p.protocol_fee_controller_address, p.fees_decoupled,
    p.decimals, p.description, p.unit_of_account, p.location_name, p.geo_lat, p.geo_lng,
    p.email, p.website, p.phone, p.image_url, p.banner_url, p.terms,
    p.default_voucher_id, p.platform_contract_id, p.created_at, p.updated_at,
    (SELECT COUNT(*) FROM pool_tokens pv JOIN vouchers member ON member.id = pv.voucher_id AND member.active AND member.listing_status = 'approved' WHERE pv.pool_id = p.id AND pv.is_allowed) AS voucher_count,
    COALESCE(array_agg(pt.tag_value ORDER BY pt.tag_value) FILTER (WHERE pt.tag_value IS NOT NULL), ARRAY[]::TEXT[]) AS tags
FROM pools p
LEFT JOIN pool_tags pt ON pt.pool_id = p.id
WHERE (p.active AND p.listing_status = 'approved')
GROUP BY p.id
ORDER BY p.id DESC
LIMIT $1;

--name: list-pools-next
-- Next pages are older records (id < cursor).
SELECT p.id, p.chain_id, p.address, COALESCE(p.display_name, p.name) AS name,
    p.name AS contract_name, p.symbol, p.active, p.owner_address, p.fee_ppm,
    p.fee_address, p.token_registry_address, p.limiter_address, p.quoter_address, p.quoter_type,
    p.fee_policy_address, p.protocol_fee_controller_address, p.fees_decoupled,
    p.decimals, p.description, p.unit_of_account, p.location_name, p.geo_lat, p.geo_lng,
    p.email, p.website, p.phone, p.image_url, p.banner_url, p.terms,
    p.default_voucher_id, p.platform_contract_id, p.created_at, p.updated_at,
    (SELECT COUNT(*) FROM pool_tokens pv JOIN vouchers member ON member.id = pv.voucher_id AND member.active AND member.listing_status = 'approved' WHERE pv.pool_id = p.id AND pv.is_allowed) AS voucher_count,
    COALESCE(array_agg(pt.tag_value ORDER BY pt.tag_value) FILTER (WHERE pt.tag_value IS NOT NULL), ARRAY[]::TEXT[]) AS tags
FROM pools p
LEFT JOIN pool_tags pt ON pt.pool_id = p.id
WHERE (p.active AND p.listing_status = 'approved') AND p.id < $1
GROUP BY p.id
ORDER BY p.id DESC
LIMIT $2;

--name: list-pools-prev
-- Previous pages move toward newer records (id > cursor).
SELECT * FROM (
    SELECT p.id, p.chain_id, p.address, COALESCE(p.display_name, p.name) AS name,
        p.name AS contract_name, p.symbol, p.active, p.owner_address, p.fee_ppm,
        p.fee_address, p.token_registry_address, p.limiter_address, p.quoter_address, p.quoter_type,
        p.fee_policy_address, p.protocol_fee_controller_address, p.fees_decoupled,
        p.decimals, p.description, p.unit_of_account, p.location_name, p.geo_lat, p.geo_lng,
        p.email, p.website, p.phone, p.image_url, p.banner_url, p.terms,
        p.default_voucher_id, p.platform_contract_id, p.created_at, p.updated_at,
        (SELECT COUNT(*) FROM pool_tokens pv JOIN vouchers member ON member.id = pv.voucher_id AND member.active AND member.listing_status = 'approved' WHERE pv.pool_id = p.id AND pv.is_allowed) AS voucher_count,
        COALESCE(array_agg(pt.tag_value ORDER BY pt.tag_value) FILTER (WHERE pt.tag_value IS NOT NULL), ARRAY[]::TEXT[]) AS tags
    FROM pools p
    LEFT JOIN pool_tags pt ON pt.pool_id = p.id
    WHERE (p.active AND p.listing_status = 'approved') AND p.id > $1
    GROUP BY p.id
    ORDER BY p.id ASC
    LIMIT $2
) page
ORDER BY id DESC;

-- Single pool catalog row by contract address (case-insensitive; stored
-- addresses are EIP-55, lookups may arrive in any casing).
--name: get-pool-by-address
SELECT p.id, p.chain_id, p.address, COALESCE(p.display_name, p.name) AS name,
    p.name AS contract_name, p.symbol, p.active, p.listing_status, p.owner_address, p.fee_ppm,
    p.fee_address, p.token_registry_address, p.limiter_address, p.quoter_address, p.quoter_type,
    p.fee_policy_address, p.protocol_fee_controller_address, p.fees_decoupled,
    p.decimals, p.description, p.unit_of_account, p.location_name, p.geo_lat, p.geo_lng,
    p.email, p.website, p.phone, p.image_url, p.banner_url, p.terms,
    p.default_voucher_id, p.platform_contract_id, p.created_at, p.updated_at,
    (SELECT COUNT(*) FROM pool_tokens pv JOIN vouchers member ON member.id = pv.voucher_id AND member.active AND member.listing_status = 'approved' WHERE pv.pool_id = p.id AND pv.is_allowed) AS voucher_count,
    COALESCE(array_agg(pt.tag_value ORDER BY pt.tag_value) FILTER (WHERE pt.tag_value IS NOT NULL), ARRAY[]::TEXT[]) AS tags
FROM pools p
LEFT JOIN pool_tags pt ON pt.pool_id = p.id
WHERE lower(p.address) = lower($1)
GROUP BY p.id;

-- The owner profile route authorizes from this row and writes it in the same
-- transaction. Imported pools may have no owner; only an administrator may manage
-- those through the admin route.
--name: lock-pool-for-profile-update
SELECT id, owner_address
FROM pools
WHERE lower(address) = lower($1)
FOR UPDATE;

-- Owner or operator edits to a pool's off-chain record.
--
-- Only catalog metadata: nothing here has an on-chain counterpart, so an edit
-- cannot put the row out of step with the contract. Name, symbol, decimals and
-- every dependency address are deliberately absent — those mirror SwapPool, and
-- a catalog that disagrees with the chain about them is worse than one that
-- cannot edit them.
--
-- Assign-all rather than patch: the caller sends the whole record and every
-- column is written, so clearing a field is expressing it as empty rather than
-- omitting it. pools_geo_valid backstops the both-or-neither coordinate rule the
-- handler checks first.
--name: update-pool-profile
-- Assign-all for everything the console has always sent, and preserve-on-omit
-- semantics for display_name and the two image columns.
--
-- The distinction is not stylistic. Until now this statement did not touch
-- image_url or banner_url at all, which is the only reason a pool's images survive
-- an operator editing its description. Making them assign-all would have the
-- already-deployed console — which sends no image fields — blank them on every
-- save. Omitted therefore preserves, and '' clears, matching update-user-profile.
-- Once every client sends the fields this can collapse to a plain assignment.
UPDATE pools
SET display_name    = CASE WHEN $2::TEXT IS NULL THEN display_name ELSE NULLIF(btrim($2), '') END,
    description     = $3,
    unit_of_account = $4,
    email           = $5,
    website         = $6,
    phone           = $7,
    terms           = $8,
    location_name   = $9,
    geo_lat         = $10,
    geo_lng         = $11,
    image_url       = CASE WHEN $12::TEXT IS NULL THEN image_url  ELSE NULLIF($12, '') END,
    banner_url      = CASE WHEN $13::TEXT IS NULL THEN banner_url ELSE NULLIF($13, '') END
WHERE lower(address) = lower($1)
RETURNING id;

-- Tags are a junction, so a replace is a clear and a re-insert. Both run inside
-- the caller's transaction with the profile update, or an operator who mistypes
-- one tag loses the rest.
--name: delete-pool-tags
DELETE FROM pool_tags WHERE pool_id = $1;

--name: insert-pool-tag
INSERT INTO pool_tags (pool_id, tag_value) VALUES ($1, $2)
ON CONFLICT (pool_id, tag_value) DO NOTHING;

-- An administrator's edits to a voucher's off-chain record.
--
-- display_name is deliberately separate from name: it is a public catalog
-- label, while name continues to mirror the deployed ERC20. Symbol, decimals
-- and owner_address are also chain facts. active, internal, voucher_type
-- and the sink and redemption addresses — those are not catalog prose, and
-- retiring a voucher is not the same operation as correcting its email.
--
-- Assign-all rather than patch, matching update-pool-profile: the caller sends
-- the whole record and every column is written, so clearing a field is
-- expressing it as empty rather than omitting it. vouchers_geo_valid backstops
-- the both-or-neither coordinate rule the handler checks first.
--
-- display_name, the two image columns and the two marker columns are the
-- exceptions, for the reason update-pool-profile gives: NULL preserves and ''
-- clears, so a client that sends no image or marker fields cannot blank them.
-- vouchers_image_urls_http rejects anything that is not http(s), and the marker
-- foreign keys anything unseeded, which is why '' has to become NULL rather
-- than staying an empty string.
--name: update-voucher-profile
UPDATE vouchers
SET display_name  = CASE WHEN $2::TEXT IS NULL THEN display_name ELSE NULLIF(btrim($2), '') END,
    description   = $3,
    voucher_uoa   = $4,
    voucher_value = $5,
    email         = $6,
    website       = $7,
    phone         = $8,
    terms         = $9,
    location_name = $10,
    geo_lat       = $11,
    geo_lng       = $12,
    icon_url      = CASE WHEN $13::TEXT IS NULL THEN icon_url   ELSE NULLIF($13, '') END,
    banner_url    = CASE WHEN $14::TEXT IS NULL THEN banner_url ELSE NULLIF($14, '') END,
    marker_icon   = CASE WHEN $15::TEXT IS NULL THEN marker_icon  ELSE NULLIF($15, '') END,
    marker_color  = CASE WHEN $16::TEXT IS NULL THEN marker_color ELSE NULLIF($16, '') END,
    display_symbol = COALESCE($17::TEXT, display_symbol)
WHERE lower(address) = lower($1)
RETURNING id;

-- A voucher owner may correct the public label without receiving access to the
-- rest of the operator profile. Authorization happens against the locked row in
-- the handler; taking the database id here prevents a second address lookup.
--name: update-voucher-display-name
UPDATE vouchers
SET display_name = $2
WHERE id = $1;

-- Retiring and restoring are the same column write; only who may ask differs,
-- and that is decided in the handler against the locked row. `active` is the
-- catalog's visibility gate — every market, search and offering statement
-- filters on it — so flipping it here removes a voucher from the public
-- catalog without touching the report and offering rows that reference it
-- (deactivate, do not delete).
--name: set-voucher-active
UPDATE vouchers
SET active = $2,
    updated_at = CURRENT_TIMESTAMP
WHERE id = $1;

-- Before the backfill only active Vouchers get a reviewed CLC label.
-- A retired legacy row can use its valid native ticker on restoration, but
-- must store that label just like other active Vouchers, even for old clients.
--name: restore-voucher-active
UPDATE vouchers
SET active = TRUE,
    display_symbol = COALESCE($2::TEXT, display_symbol, upper(btrim(symbol) COLLATE "C")),
    updated_at = CURRENT_TIMESTAMP
WHERE id = $1
  AND ($2::TEXT IS NOT NULL OR display_symbol IS NOT NULL OR btrim(symbol) COLLATE "C" ~ '^[A-Za-z0-9]{3,6}$');

-- Tags are a junction, so a replace is a clear and a re-insert, both inside the
-- caller's transaction with the profile update — as for pools, an operator who
-- mistypes one tag must not lose the rest.
--name: delete-voucher-tags
DELETE FROM voucher_tags WHERE voucher_id = $1;

--name: insert-voucher-tag
INSERT INTO voucher_tags (voucher_id, tag_value) VALUES ($1, $2)
ON CONFLICT (voucher_id, tag_value) DO NOTHING;

-- Pool composition projected from chain events (TRACKER.* via internal/sub).
--
-- The chain is the source of truth for what a pool holds: nothing else writes
-- pool_tokens, and clc-core is not always the party that signed the change — an
-- operator console, a script, or another relayer can all move the same state.
-- Each statement therefore resolves its own ids from addresses and upserts, so a
-- redelivered NATS message is a no-op rather than a duplicate.
--
-- Ownership of columns is split along the contract that emits them, and no
-- statement writes a column it did not hear about:
--
--   is_allowed     the token registry (INDEX_ADD / INDEX_REMOVE)
--   token_limit    the limiter        (LIMIT_SET)
--   oracle_feed_id the quoter         (ORACLE_UPDATED / ORACLE_REMOVED)
--   oracle_address the quoter         (ORACLE_UPDATED / ORACLE_REMOVED)
--   price_index    the quoter         (QUOTER_PRICE_INDEX_UPDATED)
--
-- The non-registry statements insert is_allowed = FALSE when they are the
-- first to see a pair, because a cap or a price says nothing about membership;
-- their ON CONFLICT clauses leave it alone so an INDEX_ADD that already landed
-- is not undone by a later cap.

-- Every projection is ordered: it carries the (block, log index) of the event
-- and applies only when that is newer than the field's last write, so a NATS
-- redelivery of an older event changes nothing. A chain read at block N writes
-- (N, 2147483647). RETURNING lists the rows that actually changed, which is
-- what the router graph applies after commit.
--name: set-pool-token-membership
INSERT INTO pool_tokens (pool_id, voucher_id, is_allowed, allowed_block, allowed_log_index, synced_at)
SELECT p.id, v.id, $3::BOOLEAN, $4::BIGINT, $5::INT, CURRENT_TIMESTAMP
FROM pools p
JOIN vouchers v ON v.chain_id = p.chain_id
WHERE lower(p.token_registry_address) = lower($1)
  AND lower(v.address) = lower($2)
ON CONFLICT (pool_id, voucher_id) DO UPDATE
SET is_allowed        = EXCLUDED.is_allowed,
    allowed_block     = EXCLUDED.allowed_block,
    allowed_log_index = EXCLUDED.allowed_log_index,
    synced_at         = EXCLUDED.synced_at
WHERE (EXCLUDED.allowed_block, EXCLUDED.allowed_log_index)
    > (COALESCE(pool_tokens.allowed_block, -1), COALESCE(pool_tokens.allowed_log_index, -1))
RETURNING pool_id, voucher_id;

-- Read the authoritative state before a registry write so a successful
-- false/missing -> true transition can emit one admission notification while
-- a newer true -> true event merely advances projection ordering.
--name: pool-token-membership-states
SELECT p.id AS pool_id, v.id AS voucher_id, COALESCE(pt.is_allowed, FALSE)
FROM pools p
JOIN vouchers v ON v.chain_id = p.chain_id AND lower(v.address) = lower($2::TEXT)
LEFT JOIN pool_tokens pt ON pt.pool_id = p.id AND pt.voucher_id = v.id
WHERE lower(p.token_registry_address) = lower($1::TEXT)
;

--name: pool-voucher-admission
SELECT p.address AS pool_address,
    COALESCE(NULLIF(p.display_name, ''), p.name, p.symbol, p.address) AS pool_name,
    p.owner_address AS pool_owner,
    v.address AS voucher_address,
    COALESCE(NULLIF(v.display_name, ''), v.name, v.display_symbol, v.address) AS voucher_name,
    v.owner_address AS voucher_owner
FROM pools p JOIN vouchers v ON v.id = $2::BIGINT
WHERE p.id = $1::BIGINT AND p.owner_address IS NOT NULL AND v.owner_address IS NOT NULL;

--name: set-pool-token-limit
INSERT INTO pool_tokens (pool_id, voucher_id, is_allowed, token_limit, limit_block, limit_log_index, synced_at)
SELECT p.id, v.id, FALSE, $3::NUMERIC, $4::BIGINT, $5::INT, CURRENT_TIMESTAMP
FROM pools p
JOIN vouchers v ON v.chain_id = p.chain_id
WHERE lower(p.address) = lower($1)
  AND lower(v.address) = lower($2)
ON CONFLICT (pool_id, voucher_id) DO UPDATE
SET token_limit     = EXCLUDED.token_limit,
    limit_block     = EXCLUDED.limit_block,
    limit_log_index = EXCLUDED.limit_log_index,
    synced_at       = EXCLUDED.synced_at
WHERE (EXCLUDED.limit_block, EXCLUDED.limit_log_index)
    > (COALESCE(pool_tokens.limit_block, -1), COALESCE(pool_tokens.limit_log_index, -1))
RETURNING pool_id, voucher_id;

-- RelativeQuoter.PriceIndexUpdated, resolved by quoter like the oracle
-- events: a quoter does not know which pools point at it. Like a cap, a price
-- says nothing about membership, so a first sighting inserts is_allowed FALSE.
--name: set-pool-token-price-index
INSERT INTO pool_tokens (pool_id, voucher_id, is_allowed, price_index, price_block, price_log_index, synced_at)
SELECT p.id, v.id, FALSE, $3::NUMERIC, $4::BIGINT, $5::INT, CURRENT_TIMESTAMP
FROM pools p
JOIN vouchers v ON v.chain_id = p.chain_id
WHERE lower(p.quoter_address) = lower($1)
  AND lower(v.address) = lower($2)
ON CONFLICT (pool_id, voucher_id) DO UPDATE
SET price_index     = EXCLUDED.price_index,
    price_block     = EXCLUDED.price_block,
    price_log_index = EXCLUDED.price_log_index,
    synced_at       = EXCLUDED.synced_at
WHERE (EXCLUDED.price_block, EXCLUDED.price_log_index)
    > (COALESCE(pool_tokens.price_block, -1), COALESCE(pool_tokens.price_log_index, -1))
RETURNING pool_id, voucher_id;

-- An aggregator with no oracle_feeds row resolves to a NULL feed id: the mapping
-- is real but this service cannot name the feed, which is a different fact from
-- having no mapping and is why the join is outer rather than inner. The
-- aggregator itself is always kept in oracle_address, so an unregistered feed
-- reads back as unverified rather than as no feed.
--
-- The lateral is not decoration. oracle_feeds is unique on name, not address, and
-- some feeds share an aggregator — USDC and EURC both point at 0xc7A353Ba… — so a
-- plain join returns two rows, the insert proposes the same (pool, voucher) pair
-- twice, and Postgres aborts the whole statement with "ON CONFLICT DO UPDATE
-- command cannot affect row a second time". Picking the lowest id keeps one
-- deterministic answer; by address the two feeds are the same contract anyway.
--name: set-pool-token-oracle
INSERT INTO pool_tokens (pool_id, voucher_id, is_allowed, oracle_feed_id, oracle_address, oracle_block, oracle_log_index, synced_at)
SELECT p.id, v.id, FALSE, f.id, $3::TEXT, $4::BIGINT, $5::INT, CURRENT_TIMESTAMP
FROM pools p
JOIN vouchers v ON v.chain_id = p.chain_id
LEFT JOIN LATERAL (
    SELECT id FROM oracle_feeds
    WHERE chain_id = p.chain_id AND lower(address) = lower($3)
    ORDER BY id LIMIT 1
) f ON TRUE
WHERE lower(p.quoter_address) = lower($1)
  AND lower(v.address) = lower($2)
ON CONFLICT (pool_id, voucher_id) DO UPDATE
SET oracle_feed_id   = EXCLUDED.oracle_feed_id,
    oracle_address   = EXCLUDED.oracle_address,
    oracle_block     = EXCLUDED.oracle_block,
    oracle_log_index = EXCLUDED.oracle_log_index,
    synced_at        = EXCLUDED.synced_at
WHERE (EXCLUDED.oracle_block, EXCLUDED.oracle_log_index)
    > (COALESCE(pool_tokens.oracle_block, -1), COALESCE(pool_tokens.oracle_log_index, -1))
RETURNING pool_id, voucher_id;

-- Removal only ever clears an existing pairing; it must not conjure a row for a
-- pool that never priced the token.
--name: clear-pool-token-oracle
UPDATE pool_tokens pt
SET oracle_feed_id   = NULL,
    oracle_address   = NULL,
    oracle_block     = $3::BIGINT,
    oracle_log_index = $4::INT,
    synced_at        = CURRENT_TIMESTAMP
FROM pools p, vouchers v
WHERE pt.pool_id = p.id
  AND pt.voucher_id = v.id
  AND v.chain_id = p.chain_id
  AND lower(p.quoter_address) = lower($1)
  AND lower(v.address) = lower($2)
  AND ($3::BIGINT, $4::INT) > (COALESCE(pt.oracle_block, -1), COALESCE(pt.oracle_log_index, -1))
RETURNING pt.pool_id, pt.voucher_id;

-- Pool voucher composition. Oracle feeds replace legacy
-- fixed exchange rates; offering counts are local catalog facts.
--name: list-pool-vouchers
SELECT v.id, v.chain_id, v.address, COALESCE(v.display_name, v.name) AS name, v.symbol, v.display_symbol, v.decimals, v.owner_address,
    v.voucher_type, v.sink_address, v.redemption_address, v.description, v.voucher_uoa,
    v.voucher_value::TEXT AS voucher_value, v.location_name, v.geo_lat, v.geo_lng,
    v.email, v.website, v.phone, v.icon_url, v.banner_url, v.terms, v.contract_version,
    v.active, v.internal, pt.is_allowed, pt.token_limit::TEXT AS token_limit, pt.synced_at,
    oracle.id AS oracle_feed_id, oracle.name AS oracle_name, pt.oracle_address,
    (SELECT COUNT(*) FROM offerings o WHERE o.voucher_id = v.id) AS offer_count,
    (SELECT COUNT(*) FROM offerings o WHERE o.voucher_id = v.id AND o.available) AS available_offer_count,
    COALESCE((
        SELECT array_agg(vt.tag_value ORDER BY vt.tag_value)
        FROM voucher_tags vt
        WHERE vt.voucher_id = v.id
    ), ARRAY[]::TEXT[]) AS tags,
    v.created_at, v.updated_at
FROM pool_tokens pt
INNER JOIN pools p ON p.id = pt.pool_id
INNER JOIN vouchers v ON v.id = pt.voucher_id
LEFT JOIN oracle_feeds oracle ON oracle.id = pt.oracle_feed_id
WHERE (p.active OR $3::BOOLEAN) AND lower(p.address) = lower($1) AND pt.is_allowed AND ((v.active AND v.listing_status = 'approved') OR $3::BOOLEAN)
ORDER BY v.id DESC
LIMIT $2;

--name: list-pool-vouchers-next
SELECT v.id, v.chain_id, v.address, COALESCE(v.display_name, v.name) AS name, v.symbol, v.display_symbol, v.decimals, v.owner_address,
    v.voucher_type, v.sink_address, v.redemption_address, v.description, v.voucher_uoa,
    v.voucher_value::TEXT AS voucher_value, v.location_name, v.geo_lat, v.geo_lng,
    v.email, v.website, v.phone, v.icon_url, v.banner_url, v.terms, v.contract_version,
    v.active, v.internal, pt.is_allowed, pt.token_limit::TEXT AS token_limit, pt.synced_at,
    oracle.id AS oracle_feed_id, oracle.name AS oracle_name, pt.oracle_address,
    (SELECT COUNT(*) FROM offerings o WHERE o.voucher_id = v.id) AS offer_count,
    (SELECT COUNT(*) FROM offerings o WHERE o.voucher_id = v.id AND o.available) AS available_offer_count,
    COALESCE((
        SELECT array_agg(vt.tag_value ORDER BY vt.tag_value)
        FROM voucher_tags vt
        WHERE vt.voucher_id = v.id
    ), ARRAY[]::TEXT[]) AS tags,
    v.created_at, v.updated_at
FROM pool_tokens pt
INNER JOIN pools p ON p.id = pt.pool_id
INNER JOIN vouchers v ON v.id = pt.voucher_id
LEFT JOIN oracle_feeds oracle ON oracle.id = pt.oracle_feed_id
WHERE (p.active OR $4::BOOLEAN) AND lower(p.address) = lower($1) AND pt.is_allowed AND ((v.active AND v.listing_status = 'approved') OR $4::BOOLEAN) AND v.id < $2
ORDER BY v.id DESC
LIMIT $3;

--name: list-pool-vouchers-prev
SELECT * FROM (
    SELECT v.id, v.chain_id, v.address, COALESCE(v.display_name, v.name) AS name, v.symbol, v.display_symbol, v.decimals, v.owner_address,
        v.voucher_type, v.sink_address, v.redemption_address, v.description, v.voucher_uoa,
        v.voucher_value::TEXT AS voucher_value, v.location_name, v.geo_lat, v.geo_lng,
        v.email, v.website, v.phone, v.icon_url, v.banner_url, v.terms, v.contract_version,
        v.active, v.internal, pt.is_allowed, pt.token_limit::TEXT AS token_limit, pt.synced_at,
        oracle.id AS oracle_feed_id, oracle.name AS oracle_name, pt.oracle_address,
        (SELECT COUNT(*) FROM offerings o WHERE o.voucher_id = v.id) AS offer_count,
        (SELECT COUNT(*) FROM offerings o WHERE o.voucher_id = v.id AND o.available) AS available_offer_count,
        COALESCE((
            SELECT array_agg(vt.tag_value ORDER BY vt.tag_value)
            FROM voucher_tags vt
            WHERE vt.voucher_id = v.id
        ), ARRAY[]::TEXT[]) AS tags,
        v.created_at, v.updated_at
    FROM pool_tokens pt
    INNER JOIN pools p ON p.id = pt.pool_id
    INNER JOIN vouchers v ON v.id = pt.voucher_id
    LEFT JOIN oracle_feeds oracle ON oracle.id = pt.oracle_feed_id
    WHERE (p.active OR $4::BOOLEAN) AND lower(p.address) = lower($1) AND pt.is_allowed AND ((v.active AND v.listing_status = 'approved') OR $4::BOOLEAN) AND v.id > $2
    ORDER BY v.id ASC
    LIMIT $3
) page
ORDER BY id DESC;

-- Marketplace offerings, enriched with voucher identity and shared tags.
--name: list-offerings
SELECT o.id, o.source_id, o.voucher_id, v.address AS voucher_address,
    COALESCE(v.display_name, v.name) AS voucher_name, v.symbol AS voucher_symbol, v.display_symbol,
    v.voucher_uoa AS voucher_uoa,
    CASE WHEN o.price > 0 AND NULLIF(BTRIM(o.unit), '') IS NOT NULL
        AND v.voucher_value > 0 AND NULLIF(BTRIM(v.voucher_uoa), '') IS NOT NULL
        THEN (o.price * v.voucher_value)::TEXT END AS price_in_unit_of_account,
    v.decimals AS voucher_decimals,
    o.seller_address, o.commodity_name, o.description,
    o.quantity::TEXT AS quantity, o.unit, o.frequency, o.price::TEXT AS price,
    o.available, o.location_name, o.geo_lat, o.geo_lng, o.image_url,
    COALESCE((
        SELECT array_agg(ot.tag_value ORDER BY ot.tag_value)
        FROM offering_tags ot
        WHERE ot.offering_id = o.id
    ), ARRAY[]::TEXT[]) AS tags,
    o.created_at, o.updated_at
FROM offerings o
INNER JOIN vouchers v ON v.id = o.voucher_id
ORDER BY o.id DESC
LIMIT $1;

--name: list-offerings-next
SELECT o.id, o.source_id, o.voucher_id, v.address AS voucher_address,
    COALESCE(v.display_name, v.name) AS voucher_name, v.symbol AS voucher_symbol, v.display_symbol,
    v.voucher_uoa AS voucher_uoa,
    CASE WHEN o.price > 0 AND NULLIF(BTRIM(o.unit), '') IS NOT NULL
        AND v.voucher_value > 0 AND NULLIF(BTRIM(v.voucher_uoa), '') IS NOT NULL
        THEN (o.price * v.voucher_value)::TEXT END AS price_in_unit_of_account,
    v.decimals AS voucher_decimals,
    o.seller_address, o.commodity_name, o.description,
    o.quantity::TEXT AS quantity, o.unit, o.frequency, o.price::TEXT AS price,
    o.available, o.location_name, o.geo_lat, o.geo_lng, o.image_url,
    COALESCE((
        SELECT array_agg(ot.tag_value ORDER BY ot.tag_value)
        FROM offering_tags ot
        WHERE ot.offering_id = o.id
    ), ARRAY[]::TEXT[]) AS tags,
    o.created_at, o.updated_at
FROM offerings o
INNER JOIN vouchers v ON v.id = o.voucher_id
WHERE o.id < $1
ORDER BY o.id DESC
LIMIT $2;

--name: list-offerings-prev
SELECT * FROM (
    SELECT o.id, o.source_id, o.voucher_id, v.address AS voucher_address,
        COALESCE(v.display_name, v.name) AS voucher_name, v.symbol AS voucher_symbol, v.display_symbol,
        v.voucher_uoa AS voucher_uoa,
        CASE WHEN o.price > 0 AND NULLIF(BTRIM(o.unit), '') IS NOT NULL
            AND v.voucher_value > 0 AND NULLIF(BTRIM(v.voucher_uoa), '') IS NOT NULL
            THEN (o.price * v.voucher_value)::TEXT END AS price_in_unit_of_account,
        v.decimals AS voucher_decimals,
        o.seller_address, o.commodity_name, o.description,
        o.quantity::TEXT AS quantity, o.unit, o.frequency, o.price::TEXT AS price,
        o.available, o.location_name, o.geo_lat, o.geo_lng, o.image_url,
        COALESCE((
            SELECT array_agg(ot.tag_value ORDER BY ot.tag_value)
            FROM offering_tags ot
            WHERE ot.offering_id = o.id
        ), ARRAY[]::TEXT[]) AS tags,
        o.created_at, o.updated_at
    FROM offerings o
    INNER JOIN vouchers v ON v.id = o.voucher_id
    WHERE o.id > $1
    ORDER BY o.id ASC
    LIMIT $2
) page
ORDER BY id DESC;

--name: list-voucher-offerings
SELECT o.id, o.source_id, o.voucher_id, v.address AS voucher_address,
    COALESCE(v.display_name, v.name) AS voucher_name, v.symbol AS voucher_symbol, v.display_symbol,
    v.voucher_uoa AS voucher_uoa,
    CASE WHEN o.price > 0 AND NULLIF(BTRIM(o.unit), '') IS NOT NULL
        AND v.voucher_value > 0 AND NULLIF(BTRIM(v.voucher_uoa), '') IS NOT NULL
        THEN (o.price * v.voucher_value)::TEXT END AS price_in_unit_of_account,
    v.decimals AS voucher_decimals,
    o.seller_address, o.commodity_name, o.description,
    o.quantity::TEXT AS quantity, o.unit, o.frequency, o.price::TEXT AS price,
    o.available, o.location_name, o.geo_lat, o.geo_lng, o.image_url,
    COALESCE((
        SELECT array_agg(ot.tag_value ORDER BY ot.tag_value)
        FROM offering_tags ot
        WHERE ot.offering_id = o.id
    ), ARRAY[]::TEXT[]) AS tags,
    o.created_at, o.updated_at
FROM offerings o
INNER JOIN vouchers v ON v.id = o.voucher_id
WHERE lower(v.address) = lower($1) AND o.available AND v.active AND v.listing_status = 'approved'
ORDER BY o.id DESC
LIMIT $2;

--name: list-voucher-offerings-next
SELECT o.id, o.source_id, o.voucher_id, v.address AS voucher_address,
    COALESCE(v.display_name, v.name) AS voucher_name, v.symbol AS voucher_symbol, v.display_symbol,
    v.voucher_uoa AS voucher_uoa,
    CASE WHEN o.price > 0 AND NULLIF(BTRIM(o.unit), '') IS NOT NULL
        AND v.voucher_value > 0 AND NULLIF(BTRIM(v.voucher_uoa), '') IS NOT NULL
        THEN (o.price * v.voucher_value)::TEXT END AS price_in_unit_of_account,
    v.decimals AS voucher_decimals,
    o.seller_address, o.commodity_name, o.description,
    o.quantity::TEXT AS quantity, o.unit, o.frequency, o.price::TEXT AS price,
    o.available, o.location_name, o.geo_lat, o.geo_lng, o.image_url,
    COALESCE((
        SELECT array_agg(ot.tag_value ORDER BY ot.tag_value)
        FROM offering_tags ot
        WHERE ot.offering_id = o.id
    ), ARRAY[]::TEXT[]) AS tags,
    o.created_at, o.updated_at
FROM offerings o
INNER JOIN vouchers v ON v.id = o.voucher_id
WHERE lower(v.address) = lower($1) AND o.available AND v.active AND v.listing_status = 'approved' AND o.id < $2
ORDER BY o.id DESC
LIMIT $3;

--name: list-voucher-offerings-prev
SELECT * FROM (
    SELECT o.id, o.source_id, o.voucher_id, v.address AS voucher_address,
        COALESCE(v.display_name, v.name) AS voucher_name, v.symbol AS voucher_symbol, v.display_symbol,
        v.voucher_uoa AS voucher_uoa,
        CASE WHEN o.price > 0 AND NULLIF(BTRIM(o.unit), '') IS NOT NULL
            AND v.voucher_value > 0 AND NULLIF(BTRIM(v.voucher_uoa), '') IS NOT NULL
            THEN (o.price * v.voucher_value)::TEXT END AS price_in_unit_of_account,
        v.decimals AS voucher_decimals,
        o.seller_address, o.commodity_name, o.description,
        o.quantity::TEXT AS quantity, o.unit, o.frequency, o.price::TEXT AS price,
        o.available, o.location_name, o.geo_lat, o.geo_lng, o.image_url,
        COALESCE((
            SELECT array_agg(ot.tag_value ORDER BY ot.tag_value)
            FROM offering_tags ot
            WHERE ot.offering_id = o.id
        ), ARRAY[]::TEXT[]) AS tags,
        o.created_at, o.updated_at
    FROM offerings o
    INNER JOIN vouchers v ON v.id = o.voucher_id
    WHERE lower(v.address) = lower($1) AND o.available AND v.active AND v.listing_status = 'approved' AND o.id > $2
    ORDER BY o.id ASC
    LIMIT $3
) page
ORDER BY id DESC;

-- Every available offering backed by a voucher this pool allows. The pool page
-- lists these instead of walking its vouchers one request at a time.
-- `pt.is_allowed` matches list-pool-vouchers; `v.active AND v.listing_status = 'approved'` and `o.available`
-- match list-voucher-offerings, so a voucher's offerings read the same whether
-- they are reached through the pool or through the voucher.
--name: list-pool-offerings
SELECT o.id, o.source_id, o.voucher_id, v.address AS voucher_address,
    COALESCE(v.display_name, v.name) AS voucher_name, v.symbol AS voucher_symbol, v.display_symbol,
    v.voucher_uoa AS voucher_uoa,
    CASE WHEN o.price > 0 AND NULLIF(BTRIM(o.unit), '') IS NOT NULL
        AND v.voucher_value > 0 AND NULLIF(BTRIM(v.voucher_uoa), '') IS NOT NULL
        THEN (o.price * v.voucher_value)::TEXT END AS price_in_unit_of_account,
    v.decimals AS voucher_decimals,
    o.seller_address, o.commodity_name, o.description,
    o.quantity::TEXT AS quantity, o.unit, o.frequency, o.price::TEXT AS price,
    o.available, o.location_name, o.geo_lat, o.geo_lng, o.image_url,
    COALESCE((
        SELECT array_agg(ot.tag_value ORDER BY ot.tag_value)
        FROM offering_tags ot
        WHERE ot.offering_id = o.id
    ), ARRAY[]::TEXT[]) AS tags,
    o.created_at, o.updated_at
FROM offerings o
INNER JOIN vouchers v ON v.id = o.voucher_id
INNER JOIN pool_tokens pt ON pt.voucher_id = v.id
INNER JOIN pools p ON p.id = pt.pool_id
WHERE (p.active AND p.listing_status = 'approved') AND lower(p.address) = lower($1) AND pt.is_allowed AND o.available AND v.active AND v.listing_status = 'approved'
ORDER BY o.id DESC
LIMIT $2;

--name: list-pool-offerings-next
SELECT o.id, o.source_id, o.voucher_id, v.address AS voucher_address,
    COALESCE(v.display_name, v.name) AS voucher_name, v.symbol AS voucher_symbol, v.display_symbol,
    v.voucher_uoa AS voucher_uoa,
    CASE WHEN o.price > 0 AND NULLIF(BTRIM(o.unit), '') IS NOT NULL
        AND v.voucher_value > 0 AND NULLIF(BTRIM(v.voucher_uoa), '') IS NOT NULL
        THEN (o.price * v.voucher_value)::TEXT END AS price_in_unit_of_account,
    v.decimals AS voucher_decimals,
    o.seller_address, o.commodity_name, o.description,
    o.quantity::TEXT AS quantity, o.unit, o.frequency, o.price::TEXT AS price,
    o.available, o.location_name, o.geo_lat, o.geo_lng, o.image_url,
    COALESCE((
        SELECT array_agg(ot.tag_value ORDER BY ot.tag_value)
        FROM offering_tags ot
        WHERE ot.offering_id = o.id
    ), ARRAY[]::TEXT[]) AS tags,
    o.created_at, o.updated_at
FROM offerings o
INNER JOIN vouchers v ON v.id = o.voucher_id
INNER JOIN pool_tokens pt ON pt.voucher_id = v.id
INNER JOIN pools p ON p.id = pt.pool_id
WHERE (p.active AND p.listing_status = 'approved') AND lower(p.address) = lower($1) AND pt.is_allowed AND o.available AND v.active AND v.listing_status = 'approved'
    AND o.id < $2
ORDER BY o.id DESC
LIMIT $3;

--name: list-pool-offerings-prev
SELECT * FROM (
    SELECT o.id, o.source_id, o.voucher_id, v.address AS voucher_address,
        COALESCE(v.display_name, v.name) AS voucher_name, v.symbol AS voucher_symbol, v.display_symbol,
        v.voucher_uoa AS voucher_uoa,
        CASE WHEN o.price > 0 AND NULLIF(BTRIM(o.unit), '') IS NOT NULL
            AND v.voucher_value > 0 AND NULLIF(BTRIM(v.voucher_uoa), '') IS NOT NULL
            THEN (o.price * v.voucher_value)::TEXT END AS price_in_unit_of_account,
        v.decimals AS voucher_decimals,
        o.seller_address, o.commodity_name, o.description,
        o.quantity::TEXT AS quantity, o.unit, o.frequency, o.price::TEXT AS price,
        o.available, o.location_name, o.geo_lat, o.geo_lng, o.image_url,
        COALESCE((
            SELECT array_agg(ot.tag_value ORDER BY ot.tag_value)
            FROM offering_tags ot
            WHERE ot.offering_id = o.id
        ), ARRAY[]::TEXT[]) AS tags,
        o.created_at, o.updated_at
    FROM offerings o
    INNER JOIN vouchers v ON v.id = o.voucher_id
    INNER JOIN pool_tokens pt ON pt.voucher_id = v.id
    INNER JOIN pools p ON p.id = pt.pool_id
    WHERE (p.active AND p.listing_status = 'approved') AND lower(p.address) = lower($1) AND pt.is_allowed AND o.available AND v.active AND v.listing_status = 'approved'
        AND o.id > $2
    ORDER BY o.id ASC
    LIMIT $3
) page
ORDER BY id DESC;

-- Offering writes.
--
-- One offering belongs to exactly one voucher, and authority follows that
-- relationship rather than the historical seller_address an import carried. Every
-- write therefore locks the voucher (or the offering joined to it) and reads the
-- owner from the locked row in the same transaction, so a caller cannot be
-- authorized against a stale catalog copy.
--
-- The projection is deliberately the same one the list statements use: item read
-- and mutation read-back return the identical wire shape, so a client never has
-- to reconcile two representations of the row it just saved.
--name: get-voucher-offering
SELECT o.id, o.source_id, o.voucher_id, v.address AS voucher_address,
    COALESCE(v.display_name, v.name) AS voucher_name, v.symbol AS voucher_symbol, v.display_symbol,
    v.voucher_uoa AS voucher_uoa,
    CASE WHEN o.price > 0 AND NULLIF(BTRIM(o.unit), '') IS NOT NULL
        AND v.voucher_value > 0 AND NULLIF(BTRIM(v.voucher_uoa), '') IS NOT NULL
        THEN (o.price * v.voucher_value)::TEXT END AS price_in_unit_of_account,
    v.decimals AS voucher_decimals,
    o.seller_address, o.commodity_name, o.description,
    o.quantity::TEXT AS quantity, o.unit, o.frequency, o.price::TEXT AS price,
    o.available, o.location_name, o.geo_lat, o.geo_lng, o.image_url,
    COALESCE((
        SELECT array_agg(ot.tag_value ORDER BY ot.tag_value)
        FROM offering_tags ot
        WHERE ot.offering_id = o.id
    ), ARRAY[]::TEXT[]) AS tags,
    o.created_at, o.updated_at
FROM offerings o
INNER JOIN vouchers v ON v.id = o.voucher_id
WHERE lower(v.address) = lower($1) AND o.id = $2 AND o.available AND v.active AND v.listing_status = 'approved';

-- The same projection ignoring availability and voucher activity. A write reads
-- its own result back through this one: a row is still the caller's immediately
-- after DELETE unlisted it, and the public statement above would return nothing.
--name: get-offering-for-mutation
SELECT o.id, o.source_id, o.voucher_id, v.address AS voucher_address,
    COALESCE(v.display_name, v.name) AS voucher_name, v.symbol AS voucher_symbol, v.display_symbol,
    v.voucher_uoa AS voucher_uoa,
    CASE WHEN o.price > 0 AND NULLIF(BTRIM(o.unit), '') IS NOT NULL
        AND v.voucher_value > 0 AND NULLIF(BTRIM(v.voucher_uoa), '') IS NOT NULL
        THEN (o.price * v.voucher_value)::TEXT END AS price_in_unit_of_account,
    v.decimals AS voucher_decimals,
    o.seller_address, o.commodity_name, o.description,
    o.quantity::TEXT AS quantity, o.unit, o.frequency, o.price::TEXT AS price,
    o.available, o.location_name, o.geo_lat, o.geo_lng, o.image_url,
    COALESCE((
        SELECT array_agg(ot.tag_value ORDER BY ot.tag_value)
        FROM offering_tags ot
        WHERE ot.offering_id = o.id
    ), ARRAY[]::TEXT[]) AS tags,
    o.created_at, o.updated_at
FROM offerings o
INNER JOIN vouchers v ON v.id = o.voucher_id
WHERE o.id = $1;

-- Public offering discovery. Global and nearby shapes are separate so the
-- nearby statement exposes its bounding-box predicate directly to the planner.
-- The boolean term mode is a validated server choice: short terms use an
-- index-friendly prefix, longer terms use substring matching.
--name: list-offerings-filtered-global
WITH candidates AS MATERIALIZED (
    SELECT o.id, NULL::float8 AS distance_meters
    FROM offerings o
    INNER JOIN vouchers v ON v.id = o.voucher_id
    WHERE o.available AND v.active AND v.listing_status = 'approved'
      AND COALESCE(o.geo_lat, v.geo_lat) IS NOT NULL
      AND COALESCE(o.geo_lng, v.geo_lng) IS NOT NULL
      AND ($1 = '' OR CASE WHEN $2 THEN (
            lower(o.commodity_name) LIKE lower($1) || '%' ESCAPE '\'
         OR lower(o.description) LIKE lower($1) || '%' ESCAPE '\'
         OR lower(COALESCE(v.display_name, v.name, '')) LIKE lower($1) || '%' ESCAPE '\'
         OR lower(COALESCE(v.display_symbol, v.symbol, '')) LIKE lower($1) || '%' ESCAPE '\' OR lower(v.address)=lower($1)
         OR EXISTS (SELECT 1 FROM offering_tags search_ot
                    WHERE search_ot.offering_id = o.id
                      AND lower(search_ot.tag_value) LIKE lower($1) || '%' ESCAPE '\')
        ) ELSE (
            lower(o.commodity_name) LIKE '%' || lower($1) || '%' ESCAPE '\'
         OR lower(o.description) LIKE '%' || lower($1) || '%' ESCAPE '\'
         OR lower(COALESCE(v.display_name, v.name, '')) LIKE '%' || lower($1) || '%' ESCAPE '\'
         OR lower(COALESCE(v.display_symbol, v.symbol, '')) LIKE '%' || lower($1) || '%' ESCAPE '\' OR lower(v.address)=lower($1)
         OR EXISTS (SELECT 1 FROM offering_tags search_ot
                    WHERE search_ot.offering_id = o.id
                      AND lower(search_ot.tag_value) LIKE '%' || lower($1) || '%' ESCAPE '\')
        ) END)
      AND (cardinality($3::TEXT[]) = 0 OR CASE WHEN $4 THEN
            (SELECT COUNT(*) FROM offering_tags selected_ot
             WHERE selected_ot.offering_id = o.id
               AND selected_ot.tag_value = ANY($3::TEXT[])) = cardinality($3::TEXT[])
          ELSE EXISTS (SELECT 1 FROM offering_tags selected_ot
                       WHERE selected_ot.offering_id = o.id
                         AND selected_ot.tag_value = ANY($3::TEXT[])) END)
      AND (cardinality($5::BIGINT[]) = 0 OR EXISTS (
            SELECT 1 FROM pool_tokens pt
            WHERE pt.voucher_id = v.id AND pt.is_allowed
              AND pt.pool_id = ANY($5::BIGINT[]))
          OR v.id=ANY($18::BIGINT[]))
      AND (NOT $8::BOOLEAN OR
          point(COALESCE(o.geo_lng,v.geo_lng),COALESCE(o.geo_lat,v.geo_lat)) <@ box(point($9,$10),point($11,$12)) OR
          ($13::BOOLEAN AND point(COALESCE(o.geo_lng,v.geo_lng),COALESCE(o.geo_lat,v.geo_lat)) <@ box(point($14,$15),point($16,$17))))
), page AS MATERIALIZED (
    SELECT id, distance_meters FROM candidates
    WHERE $6::BIGINT = 0 OR id < $6
    ORDER BY id DESC
    LIMIT $7
)
SELECT o.id, o.source_id, o.voucher_id, v.address AS voucher_address,
    COALESCE(v.display_name, v.name) AS voucher_name, v.symbol AS voucher_symbol, v.display_symbol,
    v.voucher_uoa AS voucher_uoa,
    CASE WHEN o.price > 0 AND NULLIF(BTRIM(o.unit), '') IS NOT NULL
        AND v.voucher_value > 0 AND NULLIF(BTRIM(v.voucher_uoa), '') IS NOT NULL
        THEN (o.price * v.voucher_value)::TEXT END AS price_in_unit_of_account,
    v.decimals AS voucher_decimals, v.icon_url AS voucher_image_url,
    v.location_name AS voucher_location_name, v.geo_lat AS voucher_geo_lat,
    v.geo_lng AS voucher_geo_lng, o.seller_address, o.commodity_name,
    o.description, o.quantity::TEXT AS quantity, o.unit,
    o.frequency, o.price::TEXT AS price, o.available, o.location_name,
    o.geo_lat, o.geo_lng, o.image_url,
    COALESCE(o.location_name, v.location_name) AS effective_location_name,
    COALESCE(o.geo_lat, v.geo_lat) AS effective_geo_lat,
    COALESCE(o.geo_lng, v.geo_lng) AS effective_geo_lng,
    page.distance_meters,
    COALESCE((SELECT array_agg(ot.tag_value ORDER BY ot.tag_value)
              FROM offering_tags ot WHERE ot.offering_id = o.id), ARRAY[]::TEXT[]) AS tags,
    o.created_at, o.updated_at
FROM page
INNER JOIN offerings o ON o.id = page.id
INNER JOIN vouchers v ON v.id = o.voucher_id
ORDER BY page.id DESC;

-- Nearest ordering without a radius filter. The origin is used only for the
-- stable keyset order; optional viewport boxes continue to define visibility.
--name: list-offerings-filtered-sorted
WITH candidates AS MATERIALIZED (
    SELECT o.id,
        2 * 6371008.8 * asin(sqrt(least(1.0, greatest(0.0,
            power(sin(radians(COALESCE(o.geo_lat, v.geo_lat) - $6::float8) / 2), 2) +
            cos(radians($6::float8)) * cos(radians(COALESCE(o.geo_lat, v.geo_lat))) *
            power(sin(radians(COALESCE(o.geo_lng, v.geo_lng) - $7::float8) / 2), 2)
        )))) AS distance_meters
    FROM offerings o
    INNER JOIN vouchers v ON v.id = o.voucher_id
    WHERE o.available AND v.active AND v.listing_status = 'approved'
      AND COALESCE(o.geo_lat, v.geo_lat) BETWEEN -90 AND 90
      AND COALESCE(o.geo_lng, v.geo_lng) BETWEEN -180 AND 180
      AND ($1 = '' OR CASE WHEN $2 THEN (
            lower(o.commodity_name) LIKE lower($1) || '%' ESCAPE '\'
         OR lower(o.description) LIKE lower($1) || '%' ESCAPE '\'
         OR lower(COALESCE(v.display_name, v.name, '')) LIKE lower($1) || '%' ESCAPE '\'
         OR lower(COALESCE(v.display_symbol, v.symbol, '')) LIKE lower($1) || '%' ESCAPE '\' OR lower(v.address)=lower($1)
         OR EXISTS (SELECT 1 FROM offering_tags search_ot WHERE search_ot.offering_id = o.id
                     AND lower(search_ot.tag_value) LIKE lower($1) || '%' ESCAPE '\')
        ) ELSE (
            lower(o.commodity_name) LIKE '%' || lower($1) || '%' ESCAPE '\'
         OR lower(o.description) LIKE '%' || lower($1) || '%' ESCAPE '\'
         OR lower(COALESCE(v.display_name, v.name, '')) LIKE '%' || lower($1) || '%' ESCAPE '\'
         OR lower(COALESCE(v.display_symbol, v.symbol, '')) LIKE '%' || lower($1) || '%' ESCAPE '\' OR lower(v.address)=lower($1)
         OR EXISTS (SELECT 1 FROM offering_tags search_ot WHERE search_ot.offering_id = o.id
                     AND lower(search_ot.tag_value) LIKE '%' || lower($1) || '%' ESCAPE '\')
        ) END)
      AND (cardinality($3::TEXT[]) = 0 OR CASE WHEN $4 THEN
            (SELECT COUNT(*) FROM offering_tags selected_ot
             WHERE selected_ot.offering_id = o.id
               AND selected_ot.tag_value = ANY($3::TEXT[])) = cardinality($3::TEXT[])
          ELSE EXISTS (SELECT 1 FROM offering_tags selected_ot
                       WHERE selected_ot.offering_id = o.id
                         AND selected_ot.tag_value = ANY($3::TEXT[])) END)
      AND (cardinality($5::BIGINT[]) = 0 OR EXISTS (
            SELECT 1 FROM pool_tokens pt WHERE pt.voucher_id = v.id AND pt.is_allowed
              AND pt.pool_id = ANY($5::BIGINT[]))
          OR v.id=ANY($21::BIGINT[]))
      AND (NOT $8::BOOLEAN OR
          point(COALESCE(o.geo_lng,v.geo_lng),COALESCE(o.geo_lat,v.geo_lat)) <@ box(point($9,$10),point($11,$12)) OR
          ($13::BOOLEAN AND point(COALESCE(o.geo_lng,v.geo_lng),COALESCE(o.geo_lat,v.geo_lat)) <@ box(point($14,$15),point($16,$17))))
), page AS MATERIALIZED (
    SELECT id, distance_meters FROM candidates
    WHERE $19::BIGINT = 0 OR (distance_meters, id) > ($18::float8, $19)
    ORDER BY distance_meters ASC, id ASC
    LIMIT $20
)
SELECT o.id, o.source_id, o.voucher_id, v.address AS voucher_address,
    COALESCE(v.display_name, v.name) AS voucher_name, v.symbol AS voucher_symbol, v.display_symbol,
    v.voucher_uoa AS voucher_uoa,
    CASE WHEN o.price > 0 AND NULLIF(BTRIM(o.unit), '') IS NOT NULL
        AND v.voucher_value > 0 AND NULLIF(BTRIM(v.voucher_uoa), '') IS NOT NULL
        THEN (o.price * v.voucher_value)::TEXT END AS price_in_unit_of_account,
    v.decimals AS voucher_decimals, v.icon_url AS voucher_image_url,
    v.location_name AS voucher_location_name, v.geo_lat AS voucher_geo_lat,
    v.geo_lng AS voucher_geo_lng, o.seller_address, o.commodity_name,
    o.description, o.quantity::TEXT AS quantity, o.unit,
    o.frequency, o.price::TEXT AS price, o.available, o.location_name,
    o.geo_lat, o.geo_lng, o.image_url,
    COALESCE(o.location_name, v.location_name) AS effective_location_name,
    COALESCE(o.geo_lat, v.geo_lat) AS effective_geo_lat,
    COALESCE(o.geo_lng, v.geo_lng) AS effective_geo_lng,
    page.distance_meters,
    COALESCE((SELECT array_agg(ot.tag_value ORDER BY ot.tag_value)
              FROM offering_tags ot WHERE ot.offering_id = o.id), ARRAY[]::TEXT[]) AS tags,
    o.created_at, o.updated_at
FROM page
INNER JOIN offerings o ON o.id = page.id
INNER JOIN vouchers v ON v.id = o.voucher_id
ORDER BY page.distance_meters ASC, page.id ASC;

--name: list-offerings-filtered-nearby
WITH candidates AS MATERIALIZED (
    SELECT o.id,
        2 * 6371008.8 * asin(sqrt(least(1.0, greatest(0.0,
            power(sin(radians(COALESCE(o.geo_lat, v.geo_lat) - $6::float8) / 2), 2) +
            cos(radians($6::float8)) * cos(radians(COALESCE(o.geo_lat, v.geo_lat))) *
            power(sin(radians(COALESCE(o.geo_lng, v.geo_lng) - $7::float8) / 2), 2)
        )))) AS distance_meters
    FROM offerings o
    INNER JOIN vouchers v ON v.id = o.voucher_id
    WHERE o.available AND v.active AND v.listing_status = 'approved'
      AND COALESCE(o.geo_lat, v.geo_lat) IS NOT NULL
      AND COALESCE(o.geo_lng, v.geo_lng) IS NOT NULL
      AND point(COALESCE(o.geo_lng, v.geo_lng), COALESCE(o.geo_lat, v.geo_lat))
          <@ box(point($8, $9), point($10, $11))
      AND CASE WHEN COALESCE(o.geo_lat, v.geo_lat) BETWEEN -90 AND 90
                    AND COALESCE(o.geo_lng, v.geo_lng) BETWEEN -180 AND 180
          THEN 2 * 6371008.8 * asin(sqrt(least(1.0, greatest(0.0,
              power(sin(radians(COALESCE(o.geo_lat, v.geo_lat) - $6::float8) / 2), 2) +
              cos(radians($6::float8)) * cos(radians(COALESCE(o.geo_lat, v.geo_lat))) *
              power(sin(radians(COALESCE(o.geo_lng, v.geo_lng) - $7::float8) / 2), 2)
          )))) <= 1000000 ELSE false END
      AND ($1 = '' OR CASE WHEN $2 THEN (
            lower(o.commodity_name) LIKE lower($1) || '%' ESCAPE '\'
         OR lower(o.description) LIKE lower($1) || '%' ESCAPE '\'
         OR lower(COALESCE(v.display_name, v.name, '')) LIKE lower($1) || '%' ESCAPE '\'
         OR lower(COALESCE(v.display_symbol, v.symbol, '')) LIKE lower($1) || '%' ESCAPE '\' OR lower(v.address)=lower($1)
         OR EXISTS (SELECT 1 FROM offering_tags search_ot WHERE search_ot.offering_id = o.id
                     AND lower(search_ot.tag_value) LIKE lower($1) || '%' ESCAPE '\')
        ) ELSE (
            lower(o.commodity_name) LIKE '%' || lower($1) || '%' ESCAPE '\'
         OR lower(o.description) LIKE '%' || lower($1) || '%' ESCAPE '\'
         OR lower(COALESCE(v.display_name, v.name, '')) LIKE '%' || lower($1) || '%' ESCAPE '\'
         OR lower(COALESCE(v.display_symbol, v.symbol, '')) LIKE '%' || lower($1) || '%' ESCAPE '\' OR lower(v.address)=lower($1)
         OR EXISTS (SELECT 1 FROM offering_tags search_ot WHERE search_ot.offering_id = o.id
                     AND lower(search_ot.tag_value) LIKE '%' || lower($1) || '%' ESCAPE '\')
        ) END)
      AND (cardinality($3::TEXT[]) = 0 OR CASE WHEN $4 THEN
            (SELECT COUNT(*) FROM offering_tags selected_ot
             WHERE selected_ot.offering_id = o.id
               AND selected_ot.tag_value = ANY($3::TEXT[])) = cardinality($3::TEXT[])
          ELSE EXISTS (SELECT 1 FROM offering_tags selected_ot
                       WHERE selected_ot.offering_id = o.id
                         AND selected_ot.tag_value = ANY($3::TEXT[])) END)
      AND (cardinality($5::BIGINT[]) = 0 OR EXISTS (
            SELECT 1 FROM pool_tokens pt WHERE pt.voucher_id = v.id AND pt.is_allowed
              AND pt.pool_id = ANY($5::BIGINT[]))
          OR v.id=ANY($15::BIGINT[]))
), page AS MATERIALIZED (
    SELECT id, distance_meters FROM candidates
    WHERE $13::BIGINT = 0 OR (distance_meters, id) > ($12::float8, $13)
    ORDER BY distance_meters ASC, id ASC
    LIMIT $14
)
SELECT o.id, o.source_id, o.voucher_id, v.address AS voucher_address,
    COALESCE(v.display_name, v.name) AS voucher_name, v.symbol AS voucher_symbol, v.display_symbol,
    v.voucher_uoa AS voucher_uoa,
    CASE WHEN o.price > 0 AND NULLIF(BTRIM(o.unit), '') IS NOT NULL
        AND v.voucher_value > 0 AND NULLIF(BTRIM(v.voucher_uoa), '') IS NOT NULL
        THEN (o.price * v.voucher_value)::TEXT END AS price_in_unit_of_account,
    v.decimals AS voucher_decimals, v.icon_url AS voucher_image_url,
    v.location_name AS voucher_location_name, v.geo_lat AS voucher_geo_lat,
    v.geo_lng AS voucher_geo_lng, o.seller_address, o.commodity_name,
    o.description, o.quantity::TEXT AS quantity, o.unit,
    o.frequency, o.price::TEXT AS price, o.available, o.location_name,
    o.geo_lat, o.geo_lng, o.image_url,
    COALESCE(o.location_name, v.location_name) AS effective_location_name,
    COALESCE(o.geo_lat, v.geo_lat) AS effective_geo_lat,
    COALESCE(o.geo_lng, v.geo_lng) AS effective_geo_lng,
    page.distance_meters,
    COALESCE((SELECT array_agg(ot.tag_value ORDER BY ot.tag_value)
              FROM offering_tags ot WHERE ot.offering_id = o.id), ARRAY[]::TEXT[]) AS tags,
    o.created_at, o.updated_at
FROM page
INNER JOIN offerings o ON o.id = page.id
INNER JOIN vouchers v ON v.id = o.voucher_id
ORDER BY page.distance_meters ASC, page.id ASC;

-- Offering facets deliberately exclude the selected-tag reducer so users can
-- see the complete tag vocabulary under the current search, pool, and location.
--name: list-offering-tag-counts-global
WITH candidates AS MATERIALIZED (
    SELECT o.id FROM offerings o
    INNER JOIN vouchers v ON v.id = o.voucher_id
    WHERE o.available AND v.active AND v.listing_status = 'approved'
      AND COALESCE(o.geo_lat, v.geo_lat) IS NOT NULL
      AND COALESCE(o.geo_lng, v.geo_lng) IS NOT NULL
      AND ($1 = '' OR CASE WHEN $2 THEN (
            lower(o.commodity_name) LIKE lower($1) || '%' ESCAPE '\'
         OR lower(o.description) LIKE lower($1) || '%' ESCAPE '\'
         OR lower(COALESCE(v.display_name, v.name, '')) LIKE lower($1) || '%' ESCAPE '\'
         OR lower(COALESCE(v.display_symbol, v.symbol, '')) LIKE lower($1) || '%' ESCAPE '\' OR lower(v.address)=lower($1)
         OR EXISTS (SELECT 1 FROM offering_tags s WHERE s.offering_id=o.id AND lower(s.tag_value) LIKE lower($1) || '%' ESCAPE '\')
        ) ELSE (
            lower(o.commodity_name) LIKE '%' || lower($1) || '%' ESCAPE '\'
         OR lower(o.description) LIKE '%' || lower($1) || '%' ESCAPE '\'
         OR lower(COALESCE(v.display_name, v.name, '')) LIKE '%' || lower($1) || '%' ESCAPE '\'
         OR lower(COALESCE(v.display_symbol, v.symbol, '')) LIKE '%' || lower($1) || '%' ESCAPE '\' OR lower(v.address)=lower($1)
         OR EXISTS (SELECT 1 FROM offering_tags s WHERE s.offering_id=o.id AND lower(s.tag_value) LIKE '%' || lower($1) || '%' ESCAPE '\')
        ) END)
      AND (cardinality($3::BIGINT[]) = 0 OR EXISTS (
            SELECT 1 FROM pool_tokens pt WHERE pt.voucher_id=v.id AND pt.is_allowed AND pt.pool_id=ANY($3::BIGINT[]))
          OR v.id=ANY($14::BIGINT[]))
      AND (NOT $4::BOOLEAN OR
          point(COALESCE(o.geo_lng,v.geo_lng),COALESCE(o.geo_lat,v.geo_lat)) <@ box(point($5,$6),point($7,$8)) OR
          ($9::BOOLEAN AND point(COALESCE(o.geo_lng,v.geo_lng),COALESCE(o.geo_lat,v.geo_lat)) <@ box(point($10,$11),point($12,$13))))
)
SELECT ot.tag_value, COUNT(*) AS match_count FROM candidates c
INNER JOIN offering_tags ot ON ot.offering_id=c.id GROUP BY ot.tag_value;

--name: list-offering-tag-counts-nearby
WITH candidates AS MATERIALIZED (
    SELECT o.id FROM offerings o
    INNER JOIN vouchers v ON v.id = o.voucher_id
    WHERE o.available AND v.active AND v.listing_status = 'approved'
      AND COALESCE(o.geo_lat, v.geo_lat) IS NOT NULL AND COALESCE(o.geo_lng, v.geo_lng) IS NOT NULL
      AND point(COALESCE(o.geo_lng,v.geo_lng),COALESCE(o.geo_lat,v.geo_lat)) <@ box(point($6,$7),point($8,$9))
      AND CASE WHEN COALESCE(o.geo_lat,v.geo_lat) BETWEEN -90 AND 90 AND COALESCE(o.geo_lng,v.geo_lng) BETWEEN -180 AND 180
          THEN 2 * 6371008.8 * asin(sqrt(least(1.0,greatest(0.0,
            power(sin(radians(COALESCE(o.geo_lat,v.geo_lat)-$4::float8)/2),2)+
            cos(radians($4::float8))*cos(radians(COALESCE(o.geo_lat,v.geo_lat)))*
            power(sin(radians(COALESCE(o.geo_lng,v.geo_lng)-$5::float8)/2),2)
          )))) <= 1000000 ELSE false END
      AND ($1 = '' OR CASE WHEN $2 THEN (
            lower(o.commodity_name) LIKE lower($1)||'%' ESCAPE '\' OR lower(o.description) LIKE lower($1)||'%' ESCAPE '\'
         OR lower(COALESCE(v.display_name,v.name,'')) LIKE lower($1)||'%' ESCAPE '\' OR lower(COALESCE(v.display_symbol, v.symbol, '')) LIKE lower($1)||'%' ESCAPE '\' OR lower(v.address)=lower($1)
         OR EXISTS (SELECT 1 FROM offering_tags s WHERE s.offering_id=o.id AND lower(s.tag_value) LIKE lower($1)||'%' ESCAPE '\')
        ) ELSE (
            lower(o.commodity_name) LIKE '%'||lower($1)||'%' ESCAPE '\' OR lower(o.description) LIKE '%'||lower($1)||'%' ESCAPE '\'
         OR lower(COALESCE(v.display_name,v.name,'')) LIKE '%'||lower($1)||'%' ESCAPE '\' OR lower(COALESCE(v.display_symbol, v.symbol, '')) LIKE '%'||lower($1)||'%' ESCAPE '\' OR lower(v.address)=lower($1)
         OR EXISTS (SELECT 1 FROM offering_tags s WHERE s.offering_id=o.id AND lower(s.tag_value) LIKE '%'||lower($1)||'%' ESCAPE '\')
        ) END)
      AND (cardinality($3::BIGINT[]) = 0 OR EXISTS (
            SELECT 1 FROM pool_tokens pt WHERE pt.voucher_id=v.id AND pt.is_allowed AND pt.pool_id=ANY($3::BIGINT[]))
          OR v.id=ANY($10::BIGINT[]))
)
SELECT ot.tag_value, COUNT(*) AS match_count FROM candidates c
INNER JOIN offering_tags ot ON ot.offering_id=c.id GROUP BY ot.tag_value;

-- Create authorizes against the voucher, so the voucher row is what gets locked.
-- Returning owner_address and active lets one round trip answer 404 (no such
-- voucher), 409 (retired) and 403 (not the owner).
--name: lock-voucher-for-offering-create
SELECT id, owner_address, active
FROM vouchers
WHERE lower(address) = lower($1)
FOR UPDATE;

-- Update and delete authorize against the offering's parent voucher. FOR UPDATE
-- OF o locks the offering without locking the voucher: two sellers editing two
-- offerings on one voucher must not serialize against each other.
--
-- The join to the named address is what makes an id belonging to another voucher
-- a 404 rather than a cross-parent write.
--name: lock-offering-voucher-owner
SELECT o.id, o.voucher_id, o.available, v.owner_address, v.active
FROM offerings o
INNER JOIN vouchers v ON v.id = o.voucher_id
WHERE o.id = $1 AND lower(v.address) = lower($2)
FOR UPDATE OF o;

-- The five product fields a caller owns, plus the compatibility values the legacy
-- import columns still require. quantity is 1 because the column is NOT NULL and
-- this product does not manage stock -- it must never be rendered as "1
-- available". seller_address is server-selected from the locked voucher owner (or
-- the authenticated administrator for an ownerless voucher) and never read from JSON.
--name: create-offering
INSERT INTO offerings (
    voucher_id, seller_address, commodity_name, description,
    quantity, unit, frequency, price, available,
    location_name, geo_lat, geo_lng, image_url
)
VALUES ($1, $2, $3, $4, 1, $5, NULL, $6::NUMERIC, true, NULL, NULL, NULL, $7)
RETURNING id;

-- Assign-all editing of the product fields only. voucher_id, seller_address,
-- source_id, quantity, frequency, location and geo are absent: they are the
-- immutable relationship, provenance, or legacy import data, not offering
-- content. available is absent too -- unlisting is DELETE, not an edit.
--name: update-offering
UPDATE offerings
SET commodity_name = $2,
    description = $3,
    unit = $4,
    price = $5::NUMERIC,
    image_url = $6
WHERE id = $1;

--name: delete-offering-tags
DELETE FROM offering_tags WHERE offering_id=$1;

--name: insert-offering-tag
INSERT INTO offering_tags(offering_id,tag_value) VALUES($1,$2);

-- An unlist, not a destruction. The row keeps its Sarafu source_id, timestamps
-- and provenance so a later catalog import reconciles it instead of inserting a
-- duplicate, and every public read already filters on available.
--name: delete-offering
UPDATE offerings
SET available = false
WHERE id = $1
RETURNING id;

--name: list-market-vouchers
WITH page AS MATERIALIZED (
    SELECT v.id, v.chain_id, v.address, COALESCE(v.display_name, v.name) AS name, v.symbol, v.display_symbol, v.icon_url,
        v.location_name, v.geo_lat, v.geo_lng, v.marker_icon, v.marker_color
    FROM vouchers v
    WHERE v.active AND v.listing_status = 'approved' AND v.geo_lat IS NOT NULL
    ORDER BY v.id DESC
    LIMIT $1
)
SELECT page.*,
    'voucher'::TEXT AS kind
FROM page
ORDER BY page.id DESC;

--name: list-market-vouchers-next
WITH page AS MATERIALIZED (
    SELECT v.id, v.chain_id, v.address, COALESCE(v.display_name, v.name) AS name, v.symbol, v.display_symbol, v.icon_url,
        v.location_name, v.geo_lat, v.geo_lng, v.marker_icon, v.marker_color
    FROM vouchers v
    WHERE v.active AND v.listing_status = 'approved' AND v.geo_lat IS NOT NULL AND v.id < $1
    ORDER BY v.id DESC
    LIMIT $2
)
SELECT page.*,
    'voucher'::TEXT AS kind
FROM page
ORDER BY page.id DESC;

--name: list-market-vouchers-prev
WITH page AS MATERIALIZED (
    SELECT * FROM (
        SELECT v.id, v.chain_id, v.address, COALESCE(v.display_name, v.name) AS name, v.symbol, v.display_symbol, v.icon_url,
            v.location_name, v.geo_lat, v.geo_lng, v.marker_icon, v.marker_color
        FROM vouchers v
        WHERE v.active AND v.listing_status = 'approved' AND v.geo_lat IS NOT NULL AND v.id > $1
        ORDER BY v.id ASC
        LIMIT $2
    ) window_page
)
SELECT page.*,
    'voucher'::TEXT AS kind
FROM page
ORDER BY page.id DESC;

--name: list-market-vouchers-bounded
WITH page AS MATERIALIZED (
    SELECT v.id, v.chain_id, v.address, COALESCE(v.display_name, v.name) AS name, v.symbol, v.display_symbol, v.icon_url,
        v.location_name, v.geo_lat, v.geo_lng, v.marker_icon, v.marker_color
    FROM vouchers v
    WHERE v.active AND v.listing_status = 'approved' AND v.geo_lat IS NOT NULL
        AND point(v.geo_lng, v.geo_lat) <@ box(point($1, $2), point($3, $4))
    ORDER BY v.id DESC
    LIMIT $5
)
SELECT page.*,
    'voucher'::TEXT AS kind
FROM page
ORDER BY page.id DESC;

--name: list-market-vouchers-next-bounded
WITH page AS MATERIALIZED (
    SELECT v.id, v.chain_id, v.address, COALESCE(v.display_name, v.name) AS name, v.symbol, v.display_symbol, v.icon_url,
        v.location_name, v.geo_lat, v.geo_lng, v.marker_icon, v.marker_color
    FROM vouchers v
    WHERE v.active AND v.listing_status = 'approved' AND v.geo_lat IS NOT NULL
        AND point(v.geo_lng, v.geo_lat) <@ box(point($1, $2), point($3, $4))
        AND v.id < $5
    ORDER BY v.id DESC
    LIMIT $6
)
SELECT page.*,
    'voucher'::TEXT AS kind
FROM page
ORDER BY page.id DESC;

--name: list-market-vouchers-prev-bounded
WITH page AS MATERIALIZED (
    SELECT * FROM (
        SELECT v.id, v.chain_id, v.address, COALESCE(v.display_name, v.name) AS name, v.symbol, v.display_symbol, v.icon_url,
            v.location_name, v.geo_lat, v.geo_lng, v.marker_icon, v.marker_color
        FROM vouchers v
        WHERE v.active AND v.listing_status = 'approved' AND v.geo_lat IS NOT NULL
            AND point(v.geo_lng, v.geo_lat) <@ box(point($1, $2), point($3, $4))
            AND v.id > $5
        ORDER BY v.id ASC
        LIMIT $6
    ) window_page
)
SELECT page.*,
    'voucher'::TEXT AS kind
FROM page
ORDER BY page.id DESC;

-- Public voucher detail for one contract address. Backs the map card and the
-- voucher page, so it carries the contact and image fields the list omits.
-- Visibility matches the list (`active`), but geolocation is not required: a
-- voucher without coordinates still has a readable page, just no map.
--name: get-market-voucher-by-address
-- terms and tags are selected here and not in the list statements. A detail read
-- is one row, so the tag subquery costs one index scan, and both fields are what
-- an operator editing this voucher has to see before they can edit it: an
-- update-voucher-profile that assigns every column needs the current values to
-- send back, or a save silently clears whichever it could not read.
SELECT v.id, v.chain_id, v.address, COALESCE(v.display_name, v.name) AS name,
    v.name AS contract_name, v.symbol, v.display_symbol, v.decimals, v.owner_address,
    v.description, v.voucher_uoa, v.voucher_value::TEXT AS voucher_value,
    v.location_name, v.geo_lat, v.geo_lng,
    v.email, v.website, v.phone, v.terms, v.icon_url, v.banner_url,
    v.marker_icon, v.marker_color,
    COALESCE((
        SELECT array_agg(vt.tag_value ORDER BY vt.tag_value)
        FROM voucher_tags vt
        WHERE vt.voucher_id = v.id
    ), ARRAY[]::TEXT[]) AS tags,
    'voucher'::TEXT AS kind
FROM vouchers v
WHERE lower(v.address) = lower($1) AND v.active AND v.listing_status = 'approved';

-- The console's read of one voucher. Identical projection to
-- get-market-voucher-by-address plus `active`, and deliberately without the
-- `v.active AND v.listing_status = 'approved'` predicate: a retired voucher is invisible to every public
-- statement, so without this an operator could retire one and then have no
-- screen left to restore it from. Mounted under /api/v2/admin, where
-- requireAdmin has already decided the caller may see it.
--name: admin-get-voucher-by-address
SELECT v.id, v.chain_id, v.address, COALESCE(v.display_name, v.name) AS name,
    v.name AS contract_name, v.symbol, v.display_symbol, v.decimals, v.owner_address,
    v.description, v.voucher_uoa, v.voucher_value::TEXT AS voucher_value,
    v.location_name, v.geo_lat, v.geo_lng,
    v.email, v.website, v.phone, v.terms, v.icon_url, v.banner_url, v.active, v.listing_status,
    v.marker_icon, v.marker_color,
    COALESCE((
        SELECT array_agg(vt.tag_value ORDER BY vt.tag_value)
        FROM voucher_tags vt
        WHERE vt.voucher_id = v.id
    ), ARRAY[]::TEXT[]) AS tags,
    'voucher'::TEXT AS kind
FROM vouchers v
WHERE lower(v.address) = lower($1);

-- Report feed. Ordered by updated_at because that is the timestamp the feed
-- shows; on the imported catalog it bears almost no relation to id order.
--
-- `body` is still not selected here. Since migration 010 it is markdown TEXT
-- totalling 104 KB across every row, so size is no longer the reason — a feed
-- row is a summary and `description` already carries what it renders. Only 310
-- of 4,632 reports have any body prose at all.
--
-- image_url is gated on http(s): six approved rows store a base64 `data:` URI
-- up to 876 KB, and returning one would put it straight into a feed page. The
-- test reads `left(image_url, 8)` rather than the whole value so a data URI is
-- rejected from a sliced detoast — matching on the full column costs 1.2 ms on
-- those rows against 0.19 ms, and the two agree on every row.
--name: list-reports
SELECT r.id, r.title, r.description,
    CASE WHEN left(r.image_url, 8) ~* '^https?://' THEN r.image_url END AS image_url,
    r.geo_lat, r.geo_lng, r.period_from, r.period_to, r.marker_icon, r.marker_color, r.author_address,
    r.created_at, r.updated_at,
    COALESCE((
        SELECT array_agg(rt.tag_value ORDER BY rt.tag_value)
        FROM report_tags rt
        WHERE rt.report_id = r.id
    ), ARRAY[]::TEXT[]) AS tags,
    COALESCE((
        SELECT jsonb_agg(jsonb_build_object(
            'id', v.id, 'chainId', v.chain_id, 'address', v.address,
            'name', COALESCE(v.display_name, v.name), 'symbol', v.symbol, 'displaySymbol', v.display_symbol
        ) ORDER BY v.id)
        FROM report_vouchers rv
        INNER JOIN vouchers v ON v.id = rv.voucher_id AND v.listing_status = 'approved'
        WHERE rv.report_id = r.id
    ), '[]'::JSONB) AS vouchers,
    COALESCE((
        SELECT jsonb_agg(jsonb_build_object(
            'id', p.id, 'chainId', p.chain_id, 'address', p.address,
            'name', COALESCE(p.display_name, p.name), 'symbol', p.symbol
        ) ORDER BY p.id)
        FROM report_pools rp
        INNER JOIN pools p ON p.id = rp.pool_id AND p.listing_status = 'approved'
        WHERE rp.report_id = r.id
    ), '[]'::JSONB) AS pools
FROM reports r
WHERE r.status = 'APPROVED' AND r.listing_status = 'approved' AND NOT r.regional_retired AND NOT account_retiring(r.author_address)
ORDER BY r.updated_at DESC, r.id DESC
LIMIT $1;

--name: list-reports-next
SELECT r.id, r.title, r.description,
    CASE WHEN left(r.image_url, 8) ~* '^https?://' THEN r.image_url END AS image_url,
    r.geo_lat, r.geo_lng, r.period_from, r.period_to, r.marker_icon, r.marker_color, r.author_address,
    r.created_at, r.updated_at,
    COALESCE((
        SELECT array_agg(rt.tag_value ORDER BY rt.tag_value)
        FROM report_tags rt
        WHERE rt.report_id = r.id
    ), ARRAY[]::TEXT[]) AS tags,
    COALESCE((
        SELECT jsonb_agg(jsonb_build_object(
            'id', v.id, 'chainId', v.chain_id, 'address', v.address,
            'name', COALESCE(v.display_name, v.name), 'symbol', v.symbol, 'displaySymbol', v.display_symbol
        ) ORDER BY v.id)
        FROM report_vouchers rv
        INNER JOIN vouchers v ON v.id = rv.voucher_id AND v.listing_status = 'approved'
        WHERE rv.report_id = r.id
    ), '[]'::JSONB) AS vouchers,
    COALESCE((
        SELECT jsonb_agg(jsonb_build_object(
            'id', p.id, 'chainId', p.chain_id, 'address', p.address,
            'name', COALESCE(p.display_name, p.name), 'symbol', p.symbol
        ) ORDER BY p.id)
        FROM report_pools rp
        INNER JOIN pools p ON p.id = rp.pool_id AND p.listing_status = 'approved'
        WHERE rp.report_id = r.id
    ), '[]'::JSONB) AS pools
FROM reports r
WHERE r.status = 'APPROVED' AND r.listing_status = 'approved' AND NOT r.regional_retired AND NOT account_retiring(r.author_address)
    AND (r.updated_at, r.id) < ($1, $2)
ORDER BY r.updated_at DESC, r.id DESC
LIMIT $3;

-- One report, with everything the detail screen renders.
--
-- Since migration 010 nothing is parsed at read time. The images, the
-- attachments and the field-report form were extracted from the editor
-- document once, at write time, into `report_images`, `report_attachments` and
-- three columns on `reports`; `body` is the prose as markdown. The previous
-- version of this query ran two independent `jsonb_array_elements(r.body)`
-- passes per request and detoasted up to 3.95 MB to return a few hundred bytes.
--
-- Only http(s) media reached those tables (a CHECK enforces it), so the
-- base64-data-URI exclusion that used to live here is now a storage invariant
-- rather than a filter every request has to re-apply. image_url is the one
-- exception: six approved rows still hold a data URI inline, and nulling them
-- would leave four reports with no image at all, so they are gated here.
--name: get-report
SELECT r.id, r.title, r.body, r.description,
    CASE WHEN left(r.image_url, 8) ~* '^https?://' THEN r.image_url END AS image_url,
    r.geo_lat, r.geo_lng, r.period_from, r.period_to, r.marker_icon, r.marker_color, r.author_address,
    r.status, r.created_at, r.updated_at,
    r.host_name, r.participants, r.time_taken,
    COALESCE((
        SELECT jsonb_agg(jsonb_build_object(
            'url', ri.url,
            'width', ri.width, 'height', ri.height,
            'maxWidth', ri.max_width, 'maxHeight', ri.max_height,
            'byteSize', ri.byte_size, 'caption', ri.caption
        ) ORDER BY ri.ordinal)
        FROM report_images ri
        WHERE ri.report_id = r.id
    ), '[]'::JSONB) AS images,
    COALESCE((
        SELECT jsonb_agg(jsonb_build_object(
            'kind', ra.kind, 'url', ra.url,
            'filename', ra.filename, 'byteSize', ra.byte_size
        ) ORDER BY ra.ordinal)
        FROM report_attachments ra
        WHERE ra.report_id = r.id
    ), '[]'::JSONB) AS attachments,
    COALESCE((
        SELECT array_agg(rt.tag_value ORDER BY rt.tag_value)
        FROM report_tags rt
        WHERE rt.report_id = r.id
    ), ARRAY[]::TEXT[]) AS tags,
    COALESCE((
        SELECT jsonb_agg(jsonb_build_object(
            'id', v.id, 'chainId', v.chain_id, 'address', v.address,
            'name', COALESCE(v.display_name, v.name), 'symbol', v.symbol, 'displaySymbol', v.display_symbol
        ) ORDER BY v.id)
        FROM report_vouchers rv
        INNER JOIN vouchers v ON v.id = rv.voucher_id AND ($2::BOOLEAN OR v.listing_status = 'approved')
        WHERE rv.report_id = r.id
    ), '[]'::JSONB) AS vouchers,
    COALESCE((
        SELECT jsonb_agg(jsonb_build_object(
            'id', p.id, 'chainId', p.chain_id, 'address', p.address,
            'name', COALESCE(p.display_name, p.name), 'symbol', p.symbol
        ) ORDER BY p.id)
        FROM report_pools rp
        INNER JOIN pools p ON p.id = rp.pool_id AND ($2::BOOLEAN OR p.listing_status = 'approved')
        WHERE rp.report_id = r.id
    ), '[]'::JSONB) AS pools
FROM reports r
WHERE r.id = $1 AND ($2 OR (r.status = 'APPROVED' AND r.listing_status = 'approved' AND NOT r.regional_retired AND NOT account_retiring(r.author_address)));

-- One post in any status, for its own author or for an operator.
--
-- A second statement rather than another boolean on get-report: that route's
-- approved-only representation is cached as the public catalog, and widening it
-- on a caller property would give one cache identity two meanings. This one is
-- served no-store.
--
-- $2 is the author constraint — NULL for an administrator read, an address for
-- /users/me/reports/:id. A row owned by someone else returns nothing, which the
-- handler answers as 404 rather than 403.
--
-- The columns must match get-report's: an editor built on this read sends
-- every field back on an assign-all PUT. Keep existing Pool associations in
-- this private representation even when a linked listing goes out of view.
-- TestManagedReportDetailProjectionMatchesPublicDetail fails if they drift.
--name: get-managed-report
SELECT r.id, r.title, r.body, r.description,
    CASE WHEN left(r.image_url, 8) ~* '^https?://' THEN r.image_url END AS image_url,
    r.geo_lat, r.geo_lng, r.period_from, r.period_to, r.marker_icon, r.marker_color, r.author_address,
    r.status, r.created_at, r.updated_at,
    r.host_name, r.participants, r.time_taken,
    COALESCE((
        SELECT jsonb_agg(jsonb_build_object(
            'url', ri.url,
            'width', ri.width, 'height', ri.height,
            'maxWidth', ri.max_width, 'maxHeight', ri.max_height,
            'byteSize', ri.byte_size, 'caption', ri.caption
        ) ORDER BY ri.ordinal)
        FROM report_images ri
        WHERE ri.report_id = r.id
    ), '[]'::JSONB) AS images,
    COALESCE((
        SELECT jsonb_agg(jsonb_build_object(
            'kind', ra.kind, 'url', ra.url,
            'filename', ra.filename, 'byteSize', ra.byte_size
        ) ORDER BY ra.ordinal)
        FROM report_attachments ra
        WHERE ra.report_id = r.id
    ), '[]'::JSONB) AS attachments,
    COALESCE((
        SELECT array_agg(rt.tag_value ORDER BY rt.tag_value)
        FROM report_tags rt
        WHERE rt.report_id = r.id
    ), ARRAY[]::TEXT[]) AS tags,
    COALESCE((
        SELECT jsonb_agg(jsonb_build_object(
            'id', v.id, 'chainId', v.chain_id, 'address', v.address,
            'name', COALESCE(v.display_name, v.name), 'symbol', v.symbol, 'displaySymbol', v.display_symbol
        ) ORDER BY v.id)
        FROM report_vouchers rv
        INNER JOIN vouchers v ON v.id = rv.voucher_id
        WHERE rv.report_id = r.id
    ), '[]'::JSONB) AS vouchers,
    COALESCE((
        SELECT jsonb_agg(jsonb_build_object(
            'id', p.id, 'chainId', p.chain_id, 'address', p.address,
            'name', COALESCE(p.display_name, p.name), 'symbol', p.symbol
        ) ORDER BY p.id)
        FROM report_pools rp
        INNER JOIN pools p ON p.id = rp.pool_id
        WHERE rp.report_id = r.id
    ), '[]'::JSONB) AS pools
FROM reports r
WHERE r.id = $1
    AND ($2::TEXT IS NULL OR lower(r.author_address) = lower($2::TEXT));

-- Report writes. author_address is set only by the insert and never appears in
-- the update statement: the wallet that created a post remains its original
-- author even when an administrator later corrects it. A normal user's post starts
-- SUBMITTED; an administrator may create it already APPROVED because that caller
-- has the same authority as the explicit approval endpoint.
--name: create-report
INSERT INTO reports (
    title, body, description, image_url, geo_lat, geo_lng,
    period_from, period_to, author_address, status,
    host_name, participants, time_taken, marker_icon, marker_color
)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15)
RETURNING id;

-- The ownership decision and the write share one transaction. Locking the row
-- closes the gap in which a concurrent admin delete could otherwise happen
-- between checking the author and applying the edit.
--name: lock-report-author
SELECT author_address
FROM reports
WHERE id = $1
FOR UPDATE;

-- Assign-all editing. source_id, author_address and created_at are deliberately
-- absent: they are provenance, not post content.
--
-- status is a conditional write. $16 is NULL for an administrator edit, so COALESCE
-- keeps the row's current state; an author's edit passes 'SUBMITTED' so
-- replacement content goes back through review. Assigning it here keeps the
-- authorization decision, the content write and the workflow write inside the
-- transaction already holding lock-report-author's row lock.
--name: update-report
UPDATE reports
SET title = $2,
    body = $3,
    description = $4,
    image_url = $5,
    geo_lat = $6,
    geo_lng = $7,
    period_from = $8,
    period_to = $9,
    modifier_address = $10,
    host_name = $11,
    participants = $12,
    time_taken = $13,
    marker_icon = $14,
    marker_color = $15,
    status = COALESCE($16, status)
WHERE id = $1;

-- Approval is separate from content editing. Neither an author edit nor an
-- admin correction touches status, so an approved post stays approved and a
-- submitted post stays submitted until an administrator explicitly approves it.
--name: approve-report
UPDATE reports
SET status = 'APPROVED', modifier_address = $2
WHERE id = $1
RETURNING id;

--name: delete-report
DELETE FROM reports
WHERE id = $1
RETURNING id;

-- A post write replaces its small relation sets in the same transaction as
-- the scalar row. Clear-and-insert makes omission mean empty and avoids a read
-- whose only purpose would be to calculate a diff.
--name: delete-report-tags
DELETE FROM report_tags WHERE report_id = $1;

--name: insert-report-tag
INSERT INTO report_tags (report_id, tag_value) VALUES ($1, $2);

--name: delete-report-vouchers
DELETE FROM report_vouchers WHERE report_id = $1;

--name: insert-report-voucher
INSERT INTO report_vouchers (report_id, voucher_id) VALUES ($1, $2);

--name: delete-report-pools
DELETE FROM report_pools WHERE report_id = $1;

--name: insert-report-pool
INSERT INTO report_pools (report_id, pool_id) VALUES ($1, $2);

--name: delete-report-images
DELETE FROM report_images WHERE report_id = $1;

--name: insert-report-image
INSERT INTO report_images (
    report_id, ordinal, url, width, height, max_width, max_height, byte_size, caption
)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9);

--name: delete-report-attachments
DELETE FROM report_attachments WHERE report_id = $1;

--name: insert-report-attachment
INSERT INTO report_attachments (report_id, ordinal, kind, url, filename, byte_size)
VALUES ($1, $2, $3, $4, $5, $6);

-- Returns the requested tag values that are not in the token_tag vocabulary, so
-- a catalog filter can be rejected rather than silently narrowed. unnest keeps
-- the request as one array parameter, so the statement text does not vary with
-- how many tags were asked for.
--name: unknown-token-tags
SELECT requested.value
FROM unnest($1::TEXT[]) AS requested(value)
WHERE NOT EXISTS (
    SELECT 1 FROM token_tag tt WHERE tt.value = requested.value
);

-- Caps one catalog read transaction at the database. set_config with
-- is_local = true is SET LOCAL, which cannot take a bound parameter; this form
-- can, so the timeout stays a Go constant instead of interpolated SQL.
--name: set-catalog-statement-timeout
SELECT set_config('statement_timeout', $1, true);

-- Resolve stable public voucher identities to the numeric keys used by the
-- relationship junctions. The caller compares the result count with the
-- deduplicated request and rejects the whole filter if any reference is absent.
--name: resolve-voucher-refs
WITH requested AS (
    SELECT *
    FROM unnest($1::BIGINT[], $2::TEXT[]) AS ref(chain_id, address)
)
SELECT v.id
FROM requested ref
INNER JOIN vouchers v
    ON v.chain_id = ref.chain_id
    AND lower(v.address) = lower(ref.address)
WHERE v.listing_status = 'approved'
ORDER BY v.id;

-- Resolve stable public pool identities to the numeric keys used by
-- pool_tokens. Every requested reference must resolve before a relationship
-- filter is applied, otherwise a typo could silently broaden discovery.
--name: resolve-pool-refs
WITH requested AS (
    SELECT *
    FROM unnest($1::BIGINT[], $2::TEXT[]) AS ref(chain_id, address)
)
SELECT p.id
FROM requested ref
INNER JOIN pools p
    ON p.chain_id = ref.chain_id
    AND lower(p.address) = lower(ref.address)
WHERE (p.active AND p.listing_status = 'approved')
ORDER BY p.id;

-- How many of the given voucher ids belong to one address. Posts link vouchers
-- by id after resolve-voucher-refs, and a non-administrator author may only link
-- vouchers they own; comparing the count against the number of ids is the
-- whole check. A voucher with no recorded owner is owned by nobody here.
--name: count-vouchers-owned-by
SELECT count(*)
FROM vouchers v
WHERE v.id = ANY($1::BIGINT[])
    AND (lower(v.owner_address) = lower($2) OR EXISTS (
        SELECT 1 FROM safe_signers ss WHERE ss.chain_id=v.chain_id
            AND ss.safe_address=lower(v.owner_address) AND ss.signer=lower($2)));

-- How many resolved pools currently belong to the caller.
--name: count-pools-owned-by
SELECT count(*)
FROM pools p
WHERE p.id = ANY($1::BIGINT[])
    AND (lower(p.owner_address) = lower($2) OR EXISTS (
        SELECT 1 FROM safe_signers ss WHERE ss.chain_id=p.chain_id
            AND ss.safe_address=lower(p.owner_address) AND ss.signer=lower($2)));

-- The voucher tag facet vocabulary: every tag that appears on an available
-- offering of a visible voucher. Deliberately independent of the caller's
-- search, so the filter list does not collapse as the user types, and of the
-- selected tags, which the handler unions in — that keeps this statement
-- parameterless and therefore a straightforward caching candidate if it ever
-- becomes hot. token_tag's other values are excluded: offering a filter that
-- can never match is worse than omitting it.
--
-- Measured at 5x scale (13,181 active vouchers, 12,975 available offerings,
-- 6,705 tag rows) this is ~6.2 ms of sequential scans over the junctions, which
-- is why it is separate from the count query rather than a CTE inside it:
-- sharing one statement made the planner abandon the trigram index for the
-- search half.
--name: list-voucher-tag-vocabulary
-- Both sources a voucher's tags come from, or the vocabulary would offer fewer
-- filters than the counts beside it report. voucher_tags is curated directly (the
-- deploy pipeline and the admin profile write); offering_tags is derived from
-- available offerings. Same visibility rule on both branches: a tag reachable
-- only through an invisible voucher offers a filter that can never match.
SELECT tag_value
FROM (
    SELECT ot.tag_value
    FROM offering_tags ot
    INNER JOIN offerings o ON o.id = ot.offering_id
    INNER JOIN vouchers v ON v.id = o.voucher_id
    WHERE o.available AND v.active AND v.listing_status = 'approved' AND v.geo_lat IS NOT NULL
    UNION
    SELECT vt.tag_value
    FROM voucher_tags vt
    INNER JOIN vouchers v ON v.id = vt.voucher_id
    WHERE v.active AND v.listing_status = 'approved' AND v.geo_lat IS NOT NULL
) vocabulary
ORDER BY tag_value;

-- Tags carried by publicly discoverable offerings. Effective location uses
-- the offering location first and falls back to its active parent voucher.
--name: list-offering-tag-vocabulary
SELECT DISTINCT ot.tag_value
FROM offering_tags ot
INNER JOIN offerings o ON o.id = ot.offering_id
INNER JOIN vouchers v ON v.id = o.voucher_id
WHERE o.available AND v.active AND v.listing_status = 'approved'
    AND COALESCE(o.geo_lat, v.geo_lat) IS NOT NULL
    AND COALESCE(o.geo_lng, v.geo_lng) IS NOT NULL
ORDER BY ot.tag_value;

-- The pool tag facet vocabulary: the pool's own curated tags, which is what the
-- pool list already returns per row.
--name: list-pool-tag-vocabulary
SELECT DISTINCT pt.tag_value
FROM pool_tags pt
JOIN pools p ON p.id = pt.pool_id AND (p.active AND p.listing_status = 'approved')
ORDER BY pt.tag_value;

-- The report tag facet vocabulary: tags carried by reports the feed can actually
-- return, so a value reachable only through an unapproved report does not offer a
-- filter that can never match.
--name: list-report-tag-vocabulary
SELECT DISTINCT rt.tag_value
FROM report_tags rt
INNER JOIN reports r ON r.id = rt.report_id
WHERE r.status = 'APPROVED' AND r.listing_status = 'approved' AND NOT r.regional_retired AND NOT account_retiring(r.author_address)
ORDER BY rt.tag_value;

-- Dashboard snapshot: lifetime stock plus windowed report creations.
--name: dashboard-catalog-snapshot
SELECT
    (SELECT COUNT(*) FROM pools) AS pools,
    (SELECT COUNT(*) FROM vouchers) AS vouchers,
    (SELECT COUNT(*) FROM users) AS accounts,
    (SELECT COUNT(*) FROM reports
     WHERE status = 'APPROVED' AND created_at >= $1 AND created_at < $2) AS reports;

-- Filled catalog series. generate_series builds the bucket grid so the API
-- does not materialise empty slots in process memory.
-- $1 since, $2 until, $3 bucket seconds.
--name: dashboard-catalog-series
WITH buckets AS (
    SELECT g AS bucket_epoch
    FROM generate_series(
        (floor(extract(epoch from $1::timestamptz) / $3) * $3)::bigint,
        (extract(epoch from $2::timestamptz)::bigint - 1),
        $3
    ) AS g
),
reports AS (
    SELECT (floor(extract(epoch from created_at) / $3) * $3)::bigint AS bucket_epoch,
        COUNT(*)::bigint AS count
    FROM reports
    WHERE status = 'APPROVED' AND created_at >= $1 AND created_at < $2
    GROUP BY 1
),
vouchers AS (
    SELECT (floor(extract(epoch from created_at) / $3) * $3)::bigint AS bucket_epoch,
        COUNT(*)::bigint AS count
    FROM vouchers
    WHERE created_at >= $1 AND created_at < $2
    GROUP BY 1
),
pools AS (
    SELECT (floor(extract(epoch from created_at) / $3) * $3)::bigint AS bucket_epoch,
        COUNT(*)::bigint AS count
    FROM pools
    WHERE created_at >= $1 AND created_at < $2
    GROUP BY 1
)
SELECT to_timestamp(b.bucket_epoch) AS t,
    COALESCE(r.count, 0) AS reports,
    COALESCE(v.count, 0) AS vouchers,
    COALESCE(p.count, 0) AS pools
FROM buckets b
LEFT JOIN reports r ON r.bucket_epoch = b.bucket_epoch
LEFT JOIN vouchers v ON v.bucket_epoch = b.bucket_epoch
LEFT JOIN pools p ON p.bucket_epoch = b.bucket_epoch
ORDER BY b.bucket_epoch;

--name: account-relationship-counts
-- Visibility matches the lists these figures sit beside: approved reports, and
-- vouchers the public catalog can return.
SELECT
    (SELECT COUNT(*) FROM reports r
        WHERE r.status = 'APPROVED' AND lower(r.author_address) = lower($1)) AS reports,
    (SELECT COUNT(*) FROM vouchers v
        WHERE v.active AND v.geo_lat IS NOT NULL
            AND (lower(v.owner_address) = lower($1) OR (v.chain_id, lower(v.owner_address)) IN (
                SELECT ss.chain_id, ss.safe_address FROM safe_signers ss WHERE ss.signer = lower($1)))) AS vouchers,
    (SELECT COUNT(DISTINCT pt.pool_id)
        FROM pool_tokens pt
        INNER JOIN vouchers v ON v.id = pt.voucher_id
        WHERE pt.is_allowed AND (lower(v.owner_address) = lower($1) OR (v.chain_id, lower(v.owner_address)) IN (
                SELECT ss.chain_id, ss.safe_address FROM safe_signers ss WHERE ss.signer = lower($1)))) AS pool_memberships;

-- Unsettled transactions for one signer, oldest nonce first. The reconciler
-- walks this list: receipts first, then republishes the lowest nonce the chain
-- has not consumed. Dispatch statuses excluded here are the settled ones — see
-- store.IsTerminalDispatchStatus.
--name: get-unsettled-otx-by-signer
SELECT otx.id, otx.tracking_id, otx.otx_type, otx.signer_account AS public_key, otx.raw_tx, otx.tx_hash, otx.nonce, otx.replaced, otx.created_at, otx.updated_at, dispatch.status
FROM otx
INNER JOIN dispatch ON otx.id = dispatch.otx_id
WHERE otx.signer_account = (SELECT id FROM keystore WHERE public_key = $1)
  AND otx.replaced = false
  AND dispatch.status NOT IN ('SUCCESS', 'REVERTED', 'LOW_NONCE', 'INVALID_TX')
ORDER BY otx.nonce ASC, otx.id ASC;

-- Mark an OTX superseded by a replacement carrying the same nonce. The column
-- has existed since migration 001 and was never written until the fee bumper
-- landed; nothing enforces uniqueness on (signer_account, nonce) precisely so
-- replacement rows are legal.
--name: set-otx-replaced
UPDATE otx SET replaced = true WHERE id = $1;

-- Serialises everything that touches one signer's nonce sequence: the
-- dispatcher, the fee bumper and the reconciler. Transaction-scoped, so it is
-- released on commit or rollback. Two goroutines signing a pair of
-- transactions in the same millisecond is how they got published out of nonce
-- order in the first place.
--name: lock-signer
SELECT pg_advisory_xact_lock(
    (SELECT id FROM keystore WHERE public_key = $1)::BIGINT
);

-- Highest nonce this signer has an unreplaced OTX for, and whether every
-- lower nonce has left PENDING. Used by the dispatcher to hold a transaction
-- back until its predecessors are in the pool.
--name: count-undispatched-below-nonce
SELECT count(*)
FROM otx
INNER JOIN dispatch ON otx.id = dispatch.otx_id
WHERE otx.signer_account = (SELECT id FROM keystore WHERE public_key = $1)
  AND otx.replaced = false
  AND otx.nonce < $2
  AND dispatch.status = 'PENDING';

--name: create-curated-catalog
INSERT INTO catalogs(owner_user_id, name, description, image_url, location_name, geo_lat, geo_lng)
VALUES ($1,$2,$3,$4,$5,$6,$7) RETURNING id;

--name: update-curated-catalog
UPDATE catalogs SET name=$2, description=$3, image_url=$4, location_name=$5, geo_lat=$6, geo_lng=$7 WHERE id=$1;

--name: lock-curated-catalog
SELECT owner_user_id FROM catalogs WHERE id=$1 FOR UPDATE;

-- Counts and member reads share public-detail visibility: all pools and active
-- vouchers. Coordinates are not required for explicit curation or detail.
--name: get-curated-catalog
SELECT c.id,c.name,c.description,c.image_url,c.location_name,c.geo_lat,c.geo_lng,
    u.blockchain_address AS owner_address,c.created_at,c.updated_at,
    (SELECT count(*) FROM catalog_pools cp JOIN pools p ON p.id=cp.pool_id WHERE cp.catalog_id=c.id AND (p.active AND p.listing_status = 'approved')) AS pool_count,
    (SELECT count(*) FROM catalog_vouchers cv JOIN vouchers v ON v.id=cv.voucher_id WHERE cv.catalog_id=c.id AND v.active AND v.listing_status = 'approved') AS voucher_count,
    NULL::float8 AS distance_meters,
    COALESCE((SELECT array_agg(ct.tag_value ORDER BY ct.tag_value) FROM catalog_tags ct WHERE ct.catalog_id=c.id), ARRAY[]::TEXT[]) AS tags
FROM catalogs c JOIN users u ON u.id=c.owner_user_id WHERE c.id=$1 AND NOT user_retiring(c.owner_user_id)
    AND ($2::BOOLEAN OR (c.listing_status = 'approved' AND NOT c.regional_retired));

--name: list-curated-catalogs-global
WITH candidates AS MATERIALIZED (
    SELECT c.id, NULL::float8 AS distance_meters
    FROM catalogs c
    WHERE ($1::BIGINT=0 OR c.owner_user_id=$1) AND NOT user_retiring(c.owner_user_id)
      AND ($1::BIGINT <> 0 OR (c.listing_status = 'approved' AND NOT c.regional_retired))
      AND ($2='' OR CASE WHEN $3 THEN (
            lower(c.name) LIKE lower($2)||'%' ESCAPE '\'
         OR lower(c.location_name) LIKE lower($2)||'%' ESCAPE '\'
         OR lower(COALESCE(c.description,'')) LIKE lower($2)||'%' ESCAPE '\'
        ) ELSE (
            lower(c.name) LIKE '%'||lower($2)||'%' ESCAPE '\'
         OR lower(c.location_name) LIKE '%'||lower($2)||'%' ESCAPE '\'
         OR lower(COALESCE(c.description,'')) LIKE '%'||lower($2)||'%' ESCAPE '\'
        ) END)
      AND (COALESCE(cardinality($4::TEXT[]),0)=0 OR EXISTS (
          SELECT 1 FROM catalog_tags ct WHERE ct.catalog_id=c.id AND ct.tag_value=ANY($4::TEXT[])
          GROUP BY ct.catalog_id
          HAVING NOT $5::BOOLEAN OR count(DISTINCT ct.tag_value)=cardinality($4::TEXT[])
      ))
      AND (COALESCE(cardinality($6::BIGINT[]),0)=0 OR EXISTS (
          SELECT 1 FROM catalog_pools cp WHERE cp.catalog_id=c.id AND cp.pool_id=ANY($6::BIGINT[])
          UNION ALL
          SELECT 1 FROM catalog_vouchers cv
          JOIN vouchers related_v ON related_v.id=cv.voucher_id AND related_v.listing_status = 'approved'
          JOIN pool_tokens pt ON pt.voucher_id=cv.voucher_id AND pt.is_allowed
          WHERE cv.catalog_id=c.id AND pt.pool_id=ANY($6::BIGINT[])
      )
          OR EXISTS (SELECT 1 FROM catalog_vouchers held_cv
              JOIN vouchers held_v ON held_v.id=held_cv.voucher_id AND held_v.listing_status = 'approved' WHERE held_cv.catalog_id=c.id AND held_cv.voucher_id=ANY($19::BIGINT[])))
      AND (NOT $9::BOOLEAN OR
          point(c.geo_lng,c.geo_lat) <@ box(point($10,$11),point($12,$13)) OR
          ($14::BOOLEAN AND point(c.geo_lng,c.geo_lat) <@ box(point($15,$16),point($17,$18))))
), page AS MATERIALIZED (
    SELECT id,distance_meters FROM candidates
    WHERE $7::BIGINT=0 OR id<$7 ORDER BY id DESC LIMIT $8
)
SELECT c.id,c.name,c.description,c.image_url,c.location_name,c.geo_lat,c.geo_lng,
    u.blockchain_address AS owner_address,c.created_at,c.updated_at,
    (SELECT count(*) FROM catalog_pools cp JOIN pools p ON p.id=cp.pool_id WHERE cp.catalog_id=c.id AND (p.active AND p.listing_status = 'approved')) AS pool_count,
    (SELECT count(*) FROM catalog_vouchers cv JOIN vouchers v ON v.id=cv.voucher_id WHERE cv.catalog_id=c.id AND v.active AND v.listing_status = 'approved') AS voucher_count,
    page.distance_meters,
    COALESCE((SELECT array_agg(ct.tag_value ORDER BY ct.tag_value) FROM catalog_tags ct WHERE ct.catalog_id=c.id), ARRAY[]::TEXT[]) AS tags
FROM page JOIN catalogs c ON c.id=page.id JOIN users u ON u.id=c.owner_user_id
ORDER BY page.id DESC;

--name: list-curated-catalogs-nearby
WITH candidates AS MATERIALIZED (
    SELECT c.id,
        2 * 6371008.8 * asin(sqrt(least(1.0,greatest(0.0,
            power(sin(radians(c.geo_lat-$7::float8)/2),2)+
            cos(radians($7::float8))*cos(radians(c.geo_lat))*
            power(sin(radians(c.geo_lng-$8::float8)/2),2)
        )))) AS distance_meters
    FROM catalogs c
    WHERE ($1::BIGINT=0 OR c.owner_user_id=$1) AND NOT user_retiring(c.owner_user_id)
      AND ($1::BIGINT <> 0 OR (c.listing_status = 'approved' AND NOT c.regional_retired))
      AND point(c.geo_lng,c.geo_lat) <@ box(point($9,$10),point($11,$12))
      AND CASE WHEN c.geo_lat BETWEEN -90 AND 90 AND c.geo_lng BETWEEN -180 AND 180
          THEN 2 * 6371008.8 * asin(sqrt(least(1.0,greatest(0.0,
              power(sin(radians(c.geo_lat-$7::float8)/2),2)+
              cos(radians($7::float8))*cos(radians(c.geo_lat))*
              power(sin(radians(c.geo_lng-$8::float8)/2),2)
          )))) <= 1000000 ELSE false END
      AND ($2='' OR CASE WHEN $3 THEN (
            lower(c.name) LIKE lower($2)||'%' ESCAPE '\'
         OR lower(c.location_name) LIKE lower($2)||'%' ESCAPE '\'
         OR lower(COALESCE(c.description,'')) LIKE lower($2)||'%' ESCAPE '\'
        ) ELSE (
            lower(c.name) LIKE '%'||lower($2)||'%' ESCAPE '\'
         OR lower(c.location_name) LIKE '%'||lower($2)||'%' ESCAPE '\'
         OR lower(COALESCE(c.description,'')) LIKE '%'||lower($2)||'%' ESCAPE '\'
        ) END)
      AND (COALESCE(cardinality($4::TEXT[]),0)=0 OR EXISTS (
          SELECT 1 FROM catalog_tags ct WHERE ct.catalog_id=c.id AND ct.tag_value=ANY($4::TEXT[])
          GROUP BY ct.catalog_id
          HAVING NOT $5::BOOLEAN OR count(DISTINCT ct.tag_value)=cardinality($4::TEXT[])
      ))
      AND (COALESCE(cardinality($6::BIGINT[]),0)=0 OR EXISTS (
          SELECT 1 FROM catalog_pools cp WHERE cp.catalog_id=c.id AND cp.pool_id=ANY($6::BIGINT[])
          UNION ALL
          SELECT 1 FROM catalog_vouchers cv
          JOIN vouchers related_v ON related_v.id=cv.voucher_id AND related_v.listing_status = 'approved'
          JOIN pool_tokens pt ON pt.voucher_id=cv.voucher_id AND pt.is_allowed
          WHERE cv.catalog_id=c.id AND pt.pool_id=ANY($6::BIGINT[])
      )
          OR EXISTS (SELECT 1 FROM catalog_vouchers held_cv
              JOIN vouchers held_v ON held_v.id=held_cv.voucher_id AND held_v.listing_status = 'approved' WHERE held_cv.catalog_id=c.id AND held_cv.voucher_id=ANY($16::BIGINT[])))
), page AS MATERIALIZED (
    SELECT id,distance_meters FROM candidates
    WHERE $14::BIGINT=0 OR (distance_meters,id)>($13::float8,$14)
    ORDER BY distance_meters ASC,id ASC LIMIT $15
)
SELECT c.id,c.name,c.description,c.image_url,c.location_name,c.geo_lat,c.geo_lng,
    u.blockchain_address AS owner_address,c.created_at,c.updated_at,
    (SELECT count(*) FROM catalog_pools cp JOIN pools p ON p.id=cp.pool_id WHERE cp.catalog_id=c.id AND (p.active AND p.listing_status = 'approved')) AS pool_count,
    (SELECT count(*) FROM catalog_vouchers cv JOIN vouchers v ON v.id=cv.voucher_id WHERE cv.catalog_id=c.id AND v.active AND v.listing_status = 'approved') AS voucher_count,
    page.distance_meters,
    COALESCE((SELECT array_agg(ct.tag_value ORDER BY ct.tag_value) FROM catalog_tags ct WHERE ct.catalog_id=c.id), ARRAY[]::TEXT[]) AS tags
FROM page JOIN catalogs c ON c.id=page.id JOIN users u ON u.id=c.owner_user_id
ORDER BY page.distance_meters ASC,page.id ASC;

--name: delete-curated-catalog-tags
DELETE FROM catalog_tags WHERE catalog_id=$1;

--name: delete-curated-catalog
DELETE FROM catalogs WHERE id=$1;

--name: insert-curated-catalog-tag
INSERT INTO catalog_tags(catalog_id,tag_value) VALUES($1,$2);

-- Facets deliberately omit the selected-tag reducer while retaining search,
-- ownership, relationship and location predicates.
--name: list-curated-catalog-tag-facets-global
WITH eligible AS (
    SELECT c.id FROM catalogs c
    WHERE ($1::BIGINT=0 OR c.owner_user_id=$1) AND NOT user_retiring(c.owner_user_id)
      AND ($1::BIGINT <> 0 OR (c.listing_status = 'approved' AND NOT c.regional_retired))
      AND ($2='' OR CASE WHEN $3 THEN (
            lower(c.name) LIKE lower($2)||'%' ESCAPE '\'
         OR lower(c.location_name) LIKE lower($2)||'%' ESCAPE '\'
         OR lower(COALESCE(c.description,'')) LIKE lower($2)||'%' ESCAPE '\'
        ) ELSE (
            lower(c.name) LIKE '%'||lower($2)||'%' ESCAPE '\'
         OR lower(c.location_name) LIKE '%'||lower($2)||'%' ESCAPE '\'
         OR lower(COALESCE(c.description,'')) LIKE '%'||lower($2)||'%' ESCAPE '\'
        ) END)
      AND (COALESCE(cardinality($4::BIGINT[]),0)=0 OR EXISTS (
          SELECT 1 FROM catalog_pools cp WHERE cp.catalog_id=c.id AND cp.pool_id=ANY($4::BIGINT[])
          UNION ALL
          SELECT 1 FROM catalog_vouchers cv JOIN vouchers related_v ON related_v.id=cv.voucher_id AND related_v.listing_status = 'approved' JOIN pool_tokens pt ON pt.voucher_id=cv.voucher_id AND pt.is_allowed
          WHERE cv.catalog_id=c.id AND pt.pool_id=ANY($4::BIGINT[])
      )
          OR EXISTS (SELECT 1 FROM catalog_vouchers held_cv
              JOIN vouchers held_v ON held_v.id=held_cv.voucher_id AND held_v.listing_status = 'approved' WHERE held_cv.catalog_id=c.id AND held_cv.voucher_id=ANY($15::BIGINT[])))
      AND (NOT $5::BOOLEAN OR
          point(c.geo_lng,c.geo_lat) <@ box(point($6,$7),point($8,$9)) OR
          ($10::BOOLEAN AND point(c.geo_lng,c.geo_lat) <@ box(point($11,$12),point($13,$14))))
)
SELECT tt.value AS tag_value,count(ct.catalog_id)::BIGINT AS match_count
FROM token_tag tt LEFT JOIN catalog_tags ct ON ct.tag_value=tt.value AND ct.catalog_id IN (SELECT id FROM eligible)
GROUP BY tt.value ORDER BY tt.value;

--name: list-curated-catalog-tag-facets-nearby
WITH eligible AS (
    SELECT c.id FROM catalogs c
    WHERE ($1::BIGINT=0 OR c.owner_user_id=$1) AND NOT user_retiring(c.owner_user_id)
      AND ($1::BIGINT <> 0 OR (c.listing_status = 'approved' AND NOT c.regional_retired))
      AND ($2='' OR CASE WHEN $3 THEN (
            lower(c.name) LIKE lower($2)||'%' ESCAPE '\'
         OR lower(c.location_name) LIKE lower($2)||'%' ESCAPE '\'
         OR lower(COALESCE(c.description,'')) LIKE lower($2)||'%' ESCAPE '\'
        ) ELSE (
            lower(c.name) LIKE '%'||lower($2)||'%' ESCAPE '\'
         OR lower(c.location_name) LIKE '%'||lower($2)||'%' ESCAPE '\'
         OR lower(COALESCE(c.description,'')) LIKE '%'||lower($2)||'%' ESCAPE '\'
        ) END)
      AND (COALESCE(cardinality($4::BIGINT[]),0)=0 OR EXISTS (
          SELECT 1 FROM catalog_pools cp WHERE cp.catalog_id=c.id AND cp.pool_id=ANY($4::BIGINT[])
          UNION ALL
          SELECT 1 FROM catalog_vouchers cv JOIN vouchers related_v ON related_v.id=cv.voucher_id AND related_v.listing_status = 'approved' JOIN pool_tokens pt ON pt.voucher_id=cv.voucher_id AND pt.is_allowed
          WHERE cv.catalog_id=c.id AND pt.pool_id=ANY($4::BIGINT[])
      )
          OR EXISTS (SELECT 1 FROM catalog_vouchers held_cv
              JOIN vouchers held_v ON held_v.id=held_cv.voucher_id AND held_v.listing_status = 'approved' WHERE held_cv.catalog_id=c.id AND held_cv.voucher_id=ANY($11::BIGINT[])))
      AND point(c.geo_lng,c.geo_lat) <@ box(point($7,$8),point($9,$10))
      AND 2 * 6371008.8 * asin(sqrt(least(1.0,greatest(0.0,
          power(sin(radians(c.geo_lat-$5::float8)/2),2)+cos(radians($5::float8))*cos(radians(c.geo_lat))*
          power(sin(radians(c.geo_lng-$6::float8)/2),2)
      )))) <= 1000000
)
SELECT tt.value AS tag_value,count(ct.catalog_id)::BIGINT AS match_count
FROM token_tag tt LEFT JOIN catalog_tags ct ON ct.tag_value=tt.value AND ct.catalog_id IN (SELECT id FROM eligible)
GROUP BY tt.value ORDER BY tt.value;

--name: add-curated-pool
INSERT INTO catalog_pools(catalog_id,pool_id)
SELECT $1,id FROM pools WHERE id=$2 AND active AND listing_status = 'approved' ON CONFLICT DO NOTHING;

--name: add-curated-voucher
INSERT INTO catalog_vouchers(catalog_id,voucher_id)
SELECT $1,id FROM vouchers WHERE id=$2 AND active AND listing_status = 'approved' ON CONFLICT DO NOTHING;

--name: remove-curated-pool
DELETE FROM catalog_pools WHERE catalog_id=$1 AND pool_id=$2;

--name: remove-curated-voucher
DELETE FROM catalog_vouchers WHERE catalog_id=$1 AND voucher_id=$2;

--name: curated-pool-membership
SELECT EXISTS(SELECT 1 FROM catalog_pools WHERE catalog_id=$1 AND pool_id=$2);

--name: curated-voucher-membership
SELECT EXISTS(SELECT 1 FROM catalog_vouchers WHERE catalog_id=$1 AND voucher_id=$2);

--name: visible-curated-pool
SELECT id FROM pools WHERE id=$1 AND active AND listing_status = 'approved' FOR SHARE;

--name: visible-curated-voucher
SELECT id FROM vouchers WHERE id=$1 AND active AND listing_status = 'approved' FOR SHARE;

-- Wants use one identity-minimized projection across public, pool and owner
-- reads. Lists deliberately project no contact PII; the detail statement below
-- resolves only fields the owner explicitly made public.
--name: list-wants
WITH eligible AS (
    SELECT w.id,w.owner_user_id,u.blockchain_address AS owner_address,w.name,w.description,w.location_name,w.geo_lat,w.geo_lng,
        w.starts_at,w.expires_at,w.status,
        CASE WHEN w.status='CLOSED' THEN 'closed'
             WHEN w.starts_at>CURRENT_TIMESTAMP THEN 'scheduled'
             WHEN w.expires_at IS NOT NULL AND w.expires_at<=CURRENT_TIMESTAMP THEN 'expired'
             ELSE 'active' END AS state,
        w.image_url,
        0 AS contact_permission,NULL::TEXT AS contact_text,NULL::TEXT AS email,NULL::TEXT AS phone,
        w.marker_icon,w.marker_color,
        COALESCE(wt.tags,ARRAY[]::TEXT[]) AS tags,
        CASE WHEN $13::BOOLEAN THEN 2 * 6371008.8 * asin(sqrt(least(1.0,greatest(0.0,
            power(sin(radians(w.geo_lat-$14::FLOAT8)/2),2)+cos(radians($14::FLOAT8))*cos(radians(w.geo_lat))*
            power(sin(radians(w.geo_lng-$15::FLOAT8)/2),2)
        )))) END AS distance_meters,w.created_at,w.updated_at
    FROM wants w JOIN users u ON u.id=w.owner_user_id
    LEFT JOIN LATERAL (
        SELECT array_agg(x.tag_value ORDER BY x.tag_value) AS tags FROM want_tags x WHERE x.want_id=w.id
    ) wt ON true
    WHERE w.status='OPEN' AND w.listing_status = 'approved' AND NOT w.regional_retired AND NOT user_retiring(w.owner_user_id) AND w.starts_at<=CURRENT_TIMESTAMP
      AND (w.expires_at IS NULL OR w.expires_at>CURRENT_TIMESTAMP)
      AND ($1='' OR CASE WHEN $2::BOOLEAN
          THEN lower(concat_ws(' ',w.name,w.description,w.location_name,array_to_string(wt.tags,' '))) LIKE lower($1)||'%' ESCAPE '\'
          ELSE lower(concat_ws(' ',w.name,w.description,w.location_name,array_to_string(wt.tags,' '))) LIKE '%'||lower($1)||'%' ESCAPE '\' END)
      AND (COALESCE(cardinality($3::TEXT[]),0)=0 OR CASE WHEN $4::BOOLEAN THEN
          (SELECT count(DISTINCT tag) FROM unnest(COALESCE(wt.tags,ARRAY[]::TEXT[])) tag WHERE tag=ANY($3::TEXT[]))=cardinality($3::TEXT[])
          ELSE COALESCE(wt.tags,ARRAY[]::TEXT[]) && $3::TEXT[] END)
      AND (COALESCE(cardinality($5::BIGINT[]),0)=0 OR EXISTS (
          SELECT 1 FROM vouchers v JOIN pool_tokens pt ON pt.voucher_id=v.id AND pt.is_allowed
          WHERE v.active AND v.listing_status = 'approved' AND lower(v.owner_address)=lower(u.blockchain_address) AND pt.pool_id=ANY($5::BIGINT[])
      )
          OR EXISTS (SELECT 1 FROM vouchers held_v WHERE held_v.active AND held_v.listing_status = 'approved' AND lower(held_v.owner_address)=lower(u.blockchain_address) AND held_v.id=ANY($21::BIGINT[])))
      AND (NOT $6::BOOLEAN OR
          point(w.geo_lng,w.geo_lat) <@ box(point($7,$8),point($9,$10)) OR
          ($16::BOOLEAN AND point(w.geo_lng,w.geo_lat) <@ box(point($17,$18),point($19,$20))))
      AND (NOT $13::BOOLEAN OR 2 * 6371008.8 * asin(sqrt(least(1.0,greatest(0.0,
          power(sin(radians(w.geo_lat-$14::FLOAT8)/2),2)+cos(radians($14::FLOAT8))*cos(radians(w.geo_lat))*
          power(sin(radians(w.geo_lng-$15::FLOAT8)/2),2)
      )))) <= 1000000)
      AND $11::BIGINT=0
)
SELECT * FROM eligible ORDER BY id DESC LIMIT $12;

--name: list-wants-next
WITH page AS (
    SELECT * FROM (
        SELECT w.id,w.owner_user_id,u.blockchain_address AS owner_address,w.name,w.description,w.location_name,w.geo_lat,w.geo_lng,
            w.starts_at,w.expires_at,w.status,
            CASE WHEN w.status='CLOSED' THEN 'closed' WHEN w.starts_at>CURRENT_TIMESTAMP THEN 'scheduled'
                 WHEN w.expires_at IS NOT NULL AND w.expires_at<=CURRENT_TIMESTAMP THEN 'expired' ELSE 'active' END AS state,
            w.image_url,
            0 AS contact_permission,NULL::TEXT AS contact_text,NULL::TEXT AS email,NULL::TEXT AS phone,
            w.marker_icon,w.marker_color,COALESCE(wt.tags,ARRAY[]::TEXT[]) AS tags,
            CASE WHEN $13::BOOLEAN THEN 2 * 6371008.8 * asin(sqrt(least(1.0,greatest(0.0,
                power(sin(radians(w.geo_lat-$14::FLOAT8)/2),2)+cos(radians($14::FLOAT8))*cos(radians(w.geo_lat))*
                power(sin(radians(w.geo_lng-$15::FLOAT8)/2),2)
            )))) END AS distance_meters,w.created_at,w.updated_at
        FROM wants w JOIN users u ON u.id=w.owner_user_id
        LEFT JOIN LATERAL (SELECT array_agg(x.tag_value ORDER BY x.tag_value) AS tags FROM want_tags x WHERE x.want_id=w.id) wt ON true
        WHERE w.status='OPEN' AND w.listing_status = 'approved' AND NOT w.regional_retired AND NOT user_retiring(w.owner_user_id) AND w.starts_at<=CURRENT_TIMESTAMP AND (w.expires_at IS NULL OR w.expires_at>CURRENT_TIMESTAMP)
          AND ($1='' OR CASE WHEN $2::BOOLEAN THEN lower(concat_ws(' ',w.name,w.description,w.location_name,array_to_string(wt.tags,' '))) LIKE lower($1)||'%' ESCAPE '\' ELSE lower(concat_ws(' ',w.name,w.description,w.location_name,array_to_string(wt.tags,' '))) LIKE '%'||lower($1)||'%' ESCAPE '\' END)
          AND (COALESCE(cardinality($3::TEXT[]),0)=0 OR CASE WHEN $4::BOOLEAN THEN (SELECT count(DISTINCT tag) FROM unnest(COALESCE(wt.tags,ARRAY[]::TEXT[])) tag WHERE tag=ANY($3::TEXT[]))=cardinality($3::TEXT[]) ELSE COALESCE(wt.tags,ARRAY[]::TEXT[]) && $3::TEXT[] END)
          AND (COALESCE(cardinality($5::BIGINT[]),0)=0 OR EXISTS (SELECT 1 FROM vouchers v JOIN pool_tokens pt ON pt.voucher_id=v.id AND pt.is_allowed WHERE v.active AND v.listing_status = 'approved' AND lower(v.owner_address)=lower(u.blockchain_address) AND pt.pool_id=ANY($5::BIGINT[]))
          OR EXISTS (SELECT 1 FROM vouchers held_v WHERE held_v.active AND held_v.listing_status = 'approved' AND lower(held_v.owner_address)=lower(u.blockchain_address) AND held_v.id=ANY($21::BIGINT[])))
          AND (NOT $6::BOOLEAN OR
              point(w.geo_lng,w.geo_lat) <@ box(point($7,$8),point($9,$10)) OR
              ($16::BOOLEAN AND point(w.geo_lng,w.geo_lat) <@ box(point($17,$18),point($19,$20))))
          AND (NOT $13::BOOLEAN OR 2 * 6371008.8 * asin(sqrt(least(1.0,greatest(0.0,
              power(sin(radians(w.geo_lat-$14::FLOAT8)/2),2)+cos(radians($14::FLOAT8))*cos(radians(w.geo_lat))*
              power(sin(radians(w.geo_lng-$15::FLOAT8)/2),2)
          )))) <= 1000000)
          AND w.id<$11 ORDER BY w.id DESC LIMIT $12
    ) selected
)
SELECT * FROM page ORDER BY id DESC;

--name: list-wants-prev
WITH page AS (
    SELECT * FROM (
        SELECT w.id,w.owner_user_id,u.blockchain_address AS owner_address,w.name,w.description,w.location_name,w.geo_lat,w.geo_lng,
            w.starts_at,w.expires_at,w.status,
            CASE WHEN w.status='CLOSED' THEN 'closed' WHEN w.starts_at>CURRENT_TIMESTAMP THEN 'scheduled'
                 WHEN w.expires_at IS NOT NULL AND w.expires_at<=CURRENT_TIMESTAMP THEN 'expired' ELSE 'active' END AS state,
            w.image_url,
            0 AS contact_permission,NULL::TEXT AS contact_text,NULL::TEXT AS email,NULL::TEXT AS phone,
            w.marker_icon,w.marker_color,COALESCE(wt.tags,ARRAY[]::TEXT[]) AS tags,
            CASE WHEN $13::BOOLEAN THEN 2 * 6371008.8 * asin(sqrt(least(1.0,greatest(0.0,
                power(sin(radians(w.geo_lat-$14::FLOAT8)/2),2)+cos(radians($14::FLOAT8))*cos(radians(w.geo_lat))*
                power(sin(radians(w.geo_lng-$15::FLOAT8)/2),2)
            )))) END AS distance_meters,w.created_at,w.updated_at
        FROM wants w JOIN users u ON u.id=w.owner_user_id
        LEFT JOIN LATERAL (SELECT array_agg(x.tag_value ORDER BY x.tag_value) AS tags FROM want_tags x WHERE x.want_id=w.id) wt ON true
        WHERE w.status='OPEN' AND w.listing_status = 'approved' AND NOT w.regional_retired AND NOT user_retiring(w.owner_user_id) AND w.starts_at<=CURRENT_TIMESTAMP AND (w.expires_at IS NULL OR w.expires_at>CURRENT_TIMESTAMP)
          AND ($1='' OR CASE WHEN $2::BOOLEAN THEN lower(concat_ws(' ',w.name,w.description,w.location_name,array_to_string(wt.tags,' '))) LIKE lower($1)||'%' ESCAPE '\' ELSE lower(concat_ws(' ',w.name,w.description,w.location_name,array_to_string(wt.tags,' '))) LIKE '%'||lower($1)||'%' ESCAPE '\' END)
          AND (COALESCE(cardinality($3::TEXT[]),0)=0 OR CASE WHEN $4::BOOLEAN THEN (SELECT count(DISTINCT tag) FROM unnest(COALESCE(wt.tags,ARRAY[]::TEXT[])) tag WHERE tag=ANY($3::TEXT[]))=cardinality($3::TEXT[]) ELSE COALESCE(wt.tags,ARRAY[]::TEXT[]) && $3::TEXT[] END)
          AND (COALESCE(cardinality($5::BIGINT[]),0)=0 OR EXISTS (SELECT 1 FROM vouchers v JOIN pool_tokens pt ON pt.voucher_id=v.id AND pt.is_allowed WHERE v.active AND v.listing_status = 'approved' AND lower(v.owner_address)=lower(u.blockchain_address) AND pt.pool_id=ANY($5::BIGINT[]))
          OR EXISTS (SELECT 1 FROM vouchers held_v WHERE held_v.active AND held_v.listing_status = 'approved' AND lower(held_v.owner_address)=lower(u.blockchain_address) AND held_v.id=ANY($21::BIGINT[])))
          AND (NOT $6::BOOLEAN OR
              point(w.geo_lng,w.geo_lat) <@ box(point($7,$8),point($9,$10)) OR
              ($16::BOOLEAN AND point(w.geo_lng,w.geo_lat) <@ box(point($17,$18),point($19,$20))))
          AND (NOT $13::BOOLEAN OR 2 * 6371008.8 * asin(sqrt(least(1.0,greatest(0.0,
              power(sin(radians(w.geo_lat-$14::FLOAT8)/2),2)+cos(radians($14::FLOAT8))*cos(radians(w.geo_lat))*
              power(sin(radians(w.geo_lng-$15::FLOAT8)/2),2)
          )))) <= 1000000)
          AND w.id>$11 ORDER BY w.id ASC LIMIT $12
    ) selected
)
SELECT * FROM page ORDER BY id DESC;

--name: list-want-tag-facets
WITH eligible AS (
    SELECT w.id FROM wants w JOIN users u ON u.id=w.owner_user_id
    LEFT JOIN LATERAL (SELECT array_agg(x.tag_value ORDER BY x.tag_value) AS tags FROM want_tags x WHERE x.want_id=w.id) wt ON true
    WHERE w.status='OPEN' AND w.listing_status = 'approved' AND NOT w.regional_retired AND NOT user_retiring(w.owner_user_id) AND w.starts_at<=CURRENT_TIMESTAMP AND (w.expires_at IS NULL OR w.expires_at>CURRENT_TIMESTAMP)
      AND ($1='' OR CASE WHEN $2::BOOLEAN THEN lower(concat_ws(' ',w.name,w.description,w.location_name,array_to_string(wt.tags,' '))) LIKE lower($1)||'%' ESCAPE '\' ELSE lower(concat_ws(' ',w.name,w.description,w.location_name,array_to_string(wt.tags,' '))) LIKE '%'||lower($1)||'%' ESCAPE '\' END)
      AND (COALESCE(cardinality($3::BIGINT[]),0)=0 OR EXISTS (SELECT 1 FROM vouchers v JOIN pool_tokens pt ON pt.voucher_id=v.id AND pt.is_allowed WHERE v.active AND v.listing_status = 'approved' AND lower(v.owner_address)=lower(u.blockchain_address) AND pt.pool_id=ANY($3::BIGINT[]))
          OR EXISTS (SELECT 1 FROM vouchers held_v WHERE held_v.active AND held_v.listing_status = 'approved' AND lower(held_v.owner_address)=lower(u.blockchain_address) AND held_v.id=ANY($17::BIGINT[])))
      AND (NOT $4::BOOLEAN OR
          point(w.geo_lng,w.geo_lat) <@ box(point($5,$6),point($7,$8)) OR
          ($12::BOOLEAN AND point(w.geo_lng,w.geo_lat) <@ box(point($13,$14),point($15,$16))))
      AND (NOT $9::BOOLEAN OR 2 * 6371008.8 * asin(sqrt(least(1.0,greatest(0.0,
          power(sin(radians(w.geo_lat-$10::FLOAT8)/2),2)+cos(radians($10::FLOAT8))*cos(radians(w.geo_lat))*
          power(sin(radians(w.geo_lng-$11::FLOAT8)/2),2)
      )))) <= 1000000)
)
SELECT tt.value AS tag_value,count(wt.want_id)::BIGINT AS match_count
FROM token_tag tt LEFT JOIN want_tags wt ON wt.tag_value=tt.value AND wt.want_id IN (SELECT id FROM eligible)
GROUP BY tt.value ORDER BY tt.value;

--name: list-pool-wants
SELECT w.id,w.owner_user_id,u.blockchain_address AS owner_address,w.name,w.description,w.location_name,w.geo_lat,w.geo_lng,w.starts_at,w.expires_at,w.status,
    'active'::TEXT AS state,w.image_url,
    0 AS contact_permission,NULL::TEXT AS contact_text,NULL::TEXT AS email,NULL::TEXT AS phone,w.marker_icon,w.marker_color,
    COALESCE((SELECT array_agg(x.tag_value ORDER BY x.tag_value) FROM want_tags x WHERE x.want_id=w.id),ARRAY[]::TEXT[]) AS tags,
    NULL::FLOAT8 AS distance_meters,w.created_at,w.updated_at
FROM wants w JOIN users u ON u.id=w.owner_user_id
WHERE w.status='OPEN' AND w.listing_status = 'approved' AND NOT w.regional_retired AND NOT user_retiring(w.owner_user_id) AND w.starts_at<=CURRENT_TIMESTAMP AND (w.expires_at IS NULL OR w.expires_at>CURRENT_TIMESTAMP)
  AND EXISTS (
      SELECT 1 FROM pools p
      JOIN pool_tokens pt ON pt.pool_id=p.id AND pt.is_allowed
      JOIN vouchers v ON v.id=pt.voucher_id AND v.active AND v.listing_status = 'approved'
      WHERE p.listing_status = 'approved' AND lower(p.address)=lower($1)
        AND (lower(v.owner_address)=lower(u.blockchain_address)
          OR EXISTS (SELECT 1 FROM safe_signers ss
              WHERE ss.chain_id=v.chain_id
                AND ss.safe_address=lower(v.owner_address)
                AND ss.signer=lower(u.blockchain_address)))
  )
  AND $2::BIGINT=0
ORDER BY w.id DESC LIMIT $3;

--name: list-pool-wants-next
SELECT w.id,w.owner_user_id,u.blockchain_address AS owner_address,w.name,w.description,w.location_name,w.geo_lat,w.geo_lng,w.starts_at,w.expires_at,w.status,
    'active'::TEXT AS state,w.image_url,
    0 AS contact_permission,NULL::TEXT AS contact_text,NULL::TEXT AS email,NULL::TEXT AS phone,
    w.marker_icon,w.marker_color,
    COALESCE((SELECT array_agg(x.tag_value ORDER BY x.tag_value) FROM want_tags x WHERE x.want_id=w.id),ARRAY[]::TEXT[]) AS tags,
    NULL::FLOAT8 AS distance_meters,w.created_at,w.updated_at
FROM wants w JOIN users u ON u.id=w.owner_user_id
WHERE w.status='OPEN' AND w.listing_status = 'approved' AND NOT w.regional_retired AND NOT user_retiring(w.owner_user_id) AND w.starts_at<=CURRENT_TIMESTAMP AND (w.expires_at IS NULL OR w.expires_at>CURRENT_TIMESTAMP)
  AND EXISTS (
      SELECT 1 FROM pools p
      JOIN pool_tokens pt ON pt.pool_id=p.id AND pt.is_allowed
      JOIN vouchers v ON v.id=pt.voucher_id AND v.active AND v.listing_status = 'approved'
      WHERE p.listing_status = 'approved' AND lower(p.address)=lower($1)
        AND (lower(v.owner_address)=lower(u.blockchain_address)
          OR EXISTS (SELECT 1 FROM safe_signers ss
              WHERE ss.chain_id=v.chain_id
                AND ss.safe_address=lower(v.owner_address)
                AND ss.signer=lower(u.blockchain_address)))
  )
  AND w.id<$2 ORDER BY w.id DESC LIMIT $3;

--name: list-pool-wants-prev
SELECT * FROM (
    SELECT w.id,w.owner_user_id,u.blockchain_address AS owner_address,w.name,w.description,w.location_name,w.geo_lat,w.geo_lng,w.starts_at,w.expires_at,w.status,
        'active'::TEXT AS state,w.image_url,
        0 AS contact_permission,NULL::TEXT AS contact_text,NULL::TEXT AS email,NULL::TEXT AS phone,
        w.marker_icon,w.marker_color,COALESCE((SELECT array_agg(x.tag_value ORDER BY x.tag_value) FROM want_tags x WHERE x.want_id=w.id),ARRAY[]::TEXT[]) AS tags,
        NULL::FLOAT8 AS distance_meters,w.created_at,w.updated_at
    FROM wants w JOIN users u ON u.id=w.owner_user_id
    WHERE w.status='OPEN' AND w.listing_status = 'approved' AND NOT w.regional_retired AND NOT user_retiring(w.owner_user_id) AND w.starts_at<=CURRENT_TIMESTAMP AND (w.expires_at IS NULL OR w.expires_at>CURRENT_TIMESTAMP)
      AND EXISTS (
          SELECT 1 FROM pools p
          JOIN pool_tokens pt ON pt.pool_id=p.id AND pt.is_allowed
          JOIN vouchers v ON v.id=pt.voucher_id AND v.active AND v.listing_status = 'approved'
          WHERE p.listing_status = 'approved' AND lower(p.address)=lower($1)
            AND (lower(v.owner_address)=lower(u.blockchain_address)
              OR EXISTS (SELECT 1 FROM safe_signers ss
                  WHERE ss.chain_id=v.chain_id
                    AND ss.safe_address=lower(v.owner_address)
                    AND ss.signer=lower(u.blockchain_address)))
      )
      AND w.id>$2 ORDER BY w.id ASC LIMIT $3
) page ORDER BY id DESC;

-- Wants related to a voucher follow its current controller. A direct owner
-- contributes their Wants, while a Safe contributes the Wants of its current
-- signers. Contact fields stay redacted on this public relationship endpoint.
--name: list-voucher-wants
SELECT w.id,w.owner_user_id,u.blockchain_address AS owner_address,w.name,w.description,w.location_name,w.geo_lat,w.geo_lng,w.starts_at,w.expires_at,w.status,
    'active'::TEXT AS state,w.image_url,
    0 AS contact_permission,NULL::TEXT AS contact_text,NULL::TEXT AS email,NULL::TEXT AS phone,w.marker_icon,w.marker_color,
    COALESCE((SELECT array_agg(x.tag_value ORDER BY x.tag_value) FROM want_tags x WHERE x.want_id=w.id),ARRAY[]::TEXT[]) AS tags,
    NULL::FLOAT8 AS distance_meters,w.created_at,w.updated_at
FROM vouchers v
JOIN users u ON lower(v.owner_address)=lower(u.blockchain_address)
    OR EXISTS (SELECT 1 FROM safe_signers ss
        WHERE ss.chain_id=v.chain_id
          AND ss.safe_address=lower(v.owner_address)
          AND ss.signer=lower(u.blockchain_address))
JOIN wants w ON w.owner_user_id=u.id
WHERE lower(v.address)=lower($1) AND v.chain_id=$2 AND v.active AND v.listing_status = 'approved'
  AND w.status='OPEN' AND w.listing_status = 'approved' AND NOT w.regional_retired AND NOT user_retiring(w.owner_user_id) AND w.starts_at<=CURRENT_TIMESTAMP AND (w.expires_at IS NULL OR w.expires_at>CURRENT_TIMESTAMP)
  AND $3::BIGINT=0
ORDER BY w.id DESC LIMIT $4;

--name: list-voucher-wants-next
SELECT w.id,w.owner_user_id,u.blockchain_address AS owner_address,w.name,w.description,w.location_name,w.geo_lat,w.geo_lng,w.starts_at,w.expires_at,w.status,
    'active'::TEXT AS state,w.image_url,
    0 AS contact_permission,NULL::TEXT AS contact_text,NULL::TEXT AS email,NULL::TEXT AS phone,w.marker_icon,w.marker_color,
    COALESCE((SELECT array_agg(x.tag_value ORDER BY x.tag_value) FROM want_tags x WHERE x.want_id=w.id),ARRAY[]::TEXT[]) AS tags,
    NULL::FLOAT8 AS distance_meters,w.created_at,w.updated_at
FROM vouchers v
JOIN users u ON lower(v.owner_address)=lower(u.blockchain_address)
    OR EXISTS (SELECT 1 FROM safe_signers ss
        WHERE ss.chain_id=v.chain_id
          AND ss.safe_address=lower(v.owner_address)
          AND ss.signer=lower(u.blockchain_address))
JOIN wants w ON w.owner_user_id=u.id
WHERE lower(v.address)=lower($1) AND v.chain_id=$2 AND v.active AND v.listing_status = 'approved'
  AND w.status='OPEN' AND w.listing_status = 'approved' AND NOT w.regional_retired AND NOT user_retiring(w.owner_user_id) AND w.starts_at<=CURRENT_TIMESTAMP AND (w.expires_at IS NULL OR w.expires_at>CURRENT_TIMESTAMP)
  AND w.id<$3 ORDER BY w.id DESC LIMIT $4;

--name: list-voucher-wants-prev
SELECT * FROM (
    SELECT w.id,w.owner_user_id,u.blockchain_address AS owner_address,w.name,w.description,w.location_name,w.geo_lat,w.geo_lng,w.starts_at,w.expires_at,w.status,
        'active'::TEXT AS state,w.image_url,
        0 AS contact_permission,NULL::TEXT AS contact_text,NULL::TEXT AS email,NULL::TEXT AS phone,w.marker_icon,w.marker_color,
        COALESCE((SELECT array_agg(x.tag_value ORDER BY x.tag_value) FROM want_tags x WHERE x.want_id=w.id),ARRAY[]::TEXT[]) AS tags,
        NULL::FLOAT8 AS distance_meters,w.created_at,w.updated_at
    FROM vouchers v
    JOIN users u ON lower(v.owner_address)=lower(u.blockchain_address)
        OR EXISTS (SELECT 1 FROM safe_signers ss
            WHERE ss.chain_id=v.chain_id
              AND ss.safe_address=lower(v.owner_address)
              AND ss.signer=lower(u.blockchain_address))
    JOIN wants w ON w.owner_user_id=u.id
    WHERE lower(v.address)=lower($1) AND v.chain_id=$2 AND v.active AND v.listing_status = 'approved'
      AND w.status='OPEN' AND w.listing_status = 'approved' AND NOT w.regional_retired AND NOT user_retiring(w.owner_user_id) AND w.starts_at<=CURRENT_TIMESTAMP AND (w.expires_at IS NULL OR w.expires_at>CURRENT_TIMESTAMP)
      AND w.id>$3 ORDER BY w.id ASC LIMIT $4
) page ORDER BY id DESC;

-- Resources related to a Want are keyed from its current creator, not copied
-- into the Want. Requiring the Want to be publicly active makes these routes
-- disappear at exactly the same lifecycle boundary as its public detail.
-- Coordinates are deliberately not required for creator vouchers.
--name: list-want-creator-vouchers
SELECT v.id,v.chain_id,v.address,COALESCE(v.display_name,v.name,v.address) AS name,
    COALESCE(v.symbol,left(v.address,6)||'…'||right(v.address,4)) AS symbol, v.display_symbol,
    v.decimals,v.icon_url,v.active
FROM wants w
JOIN users creator ON creator.id=w.owner_user_id
JOIN vouchers v ON lower(v.owner_address)=lower(creator.blockchain_address) AND v.active AND v.listing_status = 'approved'
WHERE w.id=$1 AND w.status='OPEN' AND w.listing_status = 'approved' AND NOT w.regional_retired AND NOT user_retiring(w.owner_user_id) AND w.starts_at<=CURRENT_TIMESTAMP
  AND (w.expires_at IS NULL OR w.expires_at>CURRENT_TIMESTAMP)
  AND $2::BIGINT=0
ORDER BY v.id DESC LIMIT $3;

--name: list-want-creator-vouchers-next
SELECT v.id,v.chain_id,v.address,COALESCE(v.display_name,v.name,v.address) AS name,
    COALESCE(v.symbol,left(v.address,6)||'…'||right(v.address,4)) AS symbol, v.display_symbol,
    v.decimals,v.icon_url,v.active
FROM wants w
JOIN users creator ON creator.id=w.owner_user_id
JOIN vouchers v ON lower(v.owner_address)=lower(creator.blockchain_address) AND v.active AND v.listing_status = 'approved'
WHERE w.id=$1 AND w.status='OPEN' AND w.listing_status = 'approved' AND NOT w.regional_retired AND NOT user_retiring(w.owner_user_id) AND w.starts_at<=CURRENT_TIMESTAMP
  AND (w.expires_at IS NULL OR w.expires_at>CURRENT_TIMESTAMP)
  AND v.id<$2
ORDER BY v.id DESC LIMIT $3;

--name: list-want-creator-vouchers-prev
SELECT * FROM (
    SELECT v.id,v.chain_id,v.address,COALESCE(v.display_name,v.name,v.address) AS name,
        COALESCE(v.symbol,left(v.address,6)||'…'||right(v.address,4)) AS symbol, v.display_symbol,
        v.decimals,v.icon_url,v.active
    FROM wants w
    JOIN users creator ON creator.id=w.owner_user_id
    JOIN vouchers v ON lower(v.owner_address)=lower(creator.blockchain_address) AND v.active AND v.listing_status = 'approved'
    WHERE w.id=$1 AND w.status='OPEN' AND w.listing_status = 'approved' AND NOT w.regional_retired AND NOT user_retiring(w.owner_user_id) AND w.starts_at<=CURRENT_TIMESTAMP
      AND (w.expires_at IS NULL OR w.expires_at>CURRENT_TIMESTAMP)
      AND v.id>$2
    ORDER BY v.id ASC LIMIT $3
) page ORDER BY id DESC;

-- A creditable pool may belong to anyone. It qualifies when at least one of
-- its currently allowed active vouchers is currently owned by the Want creator.
-- EXISTS prevents a pool from being repeated when several vouchers qualify.
--name: list-want-creator-pools
SELECT p.id,p.chain_id,p.address,COALESCE(p.display_name,p.name,p.address) AS name,
    p.symbol,p.location_name,p.image_url,
    (SELECT count(*) FROM pool_tokens member JOIN vouchers voucher ON voucher.id=member.voucher_id AND voucher.active AND voucher.listing_status = 'approved' WHERE member.pool_id=p.id AND member.is_allowed) AS voucher_count,
    COALESCE((SELECT array_agg(tag.tag_value ORDER BY tag.tag_value) FROM pool_tags tag WHERE tag.pool_id=p.id),ARRAY[]::TEXT[]) AS tags
FROM wants w
JOIN users creator ON creator.id=w.owner_user_id
JOIN pools p ON p.listing_status = 'approved'
WHERE w.id=$1 AND w.status='OPEN' AND w.listing_status = 'approved' AND NOT w.regional_retired AND NOT user_retiring(w.owner_user_id) AND w.starts_at<=CURRENT_TIMESTAMP
  AND (w.expires_at IS NULL OR w.expires_at>CURRENT_TIMESTAMP)
  AND EXISTS (
      SELECT 1 FROM pool_tokens allowed
      JOIN vouchers voucher ON voucher.id=allowed.voucher_id AND voucher.active AND voucher.listing_status = 'approved'
      WHERE allowed.pool_id=p.id AND allowed.is_allowed
        AND lower(voucher.owner_address)=lower(creator.blockchain_address)
  )
  AND $2::BIGINT=0
ORDER BY p.id DESC LIMIT $3;

--name: list-want-creator-pools-next
SELECT p.id,p.chain_id,p.address,COALESCE(p.display_name,p.name,p.address) AS name,
    p.symbol,p.location_name,p.image_url,
    (SELECT count(*) FROM pool_tokens member JOIN vouchers voucher ON voucher.id=member.voucher_id AND voucher.active AND voucher.listing_status = 'approved' WHERE member.pool_id=p.id AND member.is_allowed) AS voucher_count,
    COALESCE((SELECT array_agg(tag.tag_value ORDER BY tag.tag_value) FROM pool_tags tag WHERE tag.pool_id=p.id),ARRAY[]::TEXT[]) AS tags
FROM wants w
JOIN users creator ON creator.id=w.owner_user_id
JOIN pools p ON p.listing_status = 'approved'
WHERE w.id=$1 AND w.status='OPEN' AND w.listing_status = 'approved' AND NOT w.regional_retired AND NOT user_retiring(w.owner_user_id) AND w.starts_at<=CURRENT_TIMESTAMP
  AND (w.expires_at IS NULL OR w.expires_at>CURRENT_TIMESTAMP)
  AND EXISTS (
      SELECT 1 FROM pool_tokens allowed
      JOIN vouchers voucher ON voucher.id=allowed.voucher_id AND voucher.active AND voucher.listing_status = 'approved'
      WHERE allowed.pool_id=p.id AND allowed.is_allowed
        AND lower(voucher.owner_address)=lower(creator.blockchain_address)
  )
  AND p.id<$2
ORDER BY p.id DESC LIMIT $3;

--name: list-want-creator-pools-prev
SELECT * FROM (
    SELECT p.id,p.chain_id,p.address,COALESCE(p.display_name,p.name,p.address) AS name,
        p.symbol,p.location_name,p.image_url,
        (SELECT count(*) FROM pool_tokens member JOIN vouchers voucher ON voucher.id=member.voucher_id AND voucher.active AND voucher.listing_status = 'approved' WHERE member.pool_id=p.id AND member.is_allowed) AS voucher_count,
        COALESCE((SELECT array_agg(tag.tag_value ORDER BY tag.tag_value) FROM pool_tags tag WHERE tag.pool_id=p.id),ARRAY[]::TEXT[]) AS tags
    FROM wants w
    JOIN users creator ON creator.id=w.owner_user_id
    JOIN pools p ON p.listing_status = 'approved'
    WHERE w.id=$1 AND w.status='OPEN' AND w.listing_status = 'approved' AND NOT w.regional_retired AND NOT user_retiring(w.owner_user_id) AND w.starts_at<=CURRENT_TIMESTAMP
      AND (w.expires_at IS NULL OR w.expires_at>CURRENT_TIMESTAMP)
      AND EXISTS (
          SELECT 1 FROM pool_tokens allowed
          JOIN vouchers voucher ON voucher.id=allowed.voucher_id AND voucher.active AND voucher.listing_status = 'approved'
          WHERE allowed.pool_id=p.id AND allowed.is_allowed
            AND lower(voucher.owner_address)=lower(creator.blockchain_address)
      )
      AND p.id>$2
    ORDER BY p.id ASC LIMIT $3
) page ORDER BY id DESC;

--name: list-owned-wants
SELECT w.id,w.owner_user_id,u.blockchain_address AS owner_address,w.name,w.description,w.location_name,w.geo_lat,w.geo_lng,w.starts_at,w.expires_at,w.status,
    CASE WHEN w.status='CLOSED' THEN 'closed' WHEN w.starts_at>CURRENT_TIMESTAMP THEN 'scheduled' WHEN w.expires_at IS NOT NULL AND w.expires_at<=CURRENT_TIMESTAMP THEN 'expired' ELSE 'active' END AS state,
    w.image_url,w.contact_permission,w.contact_text,NULL::TEXT AS email,NULL::TEXT AS phone,
    w.marker_icon,w.marker_color,COALESCE((SELECT array_agg(x.tag_value ORDER BY x.tag_value) FROM want_tags x WHERE x.want_id=w.id),ARRAY[]::TEXT[]) AS tags,
    NULL::FLOAT8 AS distance_meters,w.created_at,w.updated_at
FROM wants w JOIN users u ON u.id=w.owner_user_id
WHERE w.owner_user_id=$1 AND ($2::BIGINT=0 OR w.id<$2) ORDER BY w.id DESC LIMIT $3;

--name: get-want
SELECT w.id,w.owner_user_id,u.blockchain_address AS owner_address,w.name,w.description,w.location_name,w.geo_lat,w.geo_lng,w.starts_at,w.expires_at,w.status,
    CASE WHEN w.status='CLOSED' THEN 'closed' WHEN w.starts_at>CURRENT_TIMESTAMP THEN 'scheduled' WHEN w.expires_at IS NOT NULL AND w.expires_at<=CURRENT_TIMESTAMP THEN 'expired' ELSE 'active' END AS state,
    w.image_url,
    CASE WHEN $2::BIGINT IS NOT NULL THEN w.contact_permission ELSE 0 END AS contact_permission,w.contact_text,
    CASE WHEN (w.contact_permission & 1)=1 AND u.email IS NOT NULL AND lower(u.email) NOT LIKE '%@clc.local' THEN u.email END AS email,
    CASE WHEN (w.contact_permission & 2)=2 AND NULLIF(BTRIM(u.phone),'') IS NOT NULL THEN u.phone END AS phone,
    w.marker_icon,w.marker_color,COALESCE((SELECT array_agg(x.tag_value ORDER BY x.tag_value) FROM want_tags x WHERE x.want_id=w.id),ARRAY[]::TEXT[]) AS tags,
    NULL::FLOAT8 AS distance_meters,w.created_at,w.updated_at
FROM wants w JOIN users u ON u.id=w.owner_user_id
WHERE w.id=$1 AND (($2::BIGINT IS NOT NULL AND w.owner_user_id=$2) OR
    ($2::BIGINT IS NULL AND w.status='OPEN' AND w.listing_status = 'approved' AND NOT w.regional_retired AND NOT user_retiring(w.owner_user_id) AND w.starts_at<=CURRENT_TIMESTAMP AND (w.expires_at IS NULL OR w.expires_at>CURRENT_TIMESTAMP)));

-- Full editor projection. Authorization is performed by the authenticated
-- handler against owner_user_id (or an administrative role); this statement is
-- never registered on a public route.
--name: get-want-for-edit
SELECT w.id,w.owner_user_id,u.blockchain_address AS owner_address,w.name,w.description,w.location_name,w.geo_lat,w.geo_lng,w.starts_at,w.expires_at,w.status,
    CASE WHEN w.status='CLOSED' THEN 'closed' WHEN w.starts_at>CURRENT_TIMESTAMP THEN 'scheduled' WHEN w.expires_at IS NOT NULL AND w.expires_at<=CURRENT_TIMESTAMP THEN 'expired' ELSE 'active' END AS state,
    w.image_url,w.contact_permission,w.contact_text,
    CASE WHEN (w.contact_permission & 1)=1 AND u.email IS NOT NULL AND lower(u.email) NOT LIKE '%@clc.local' THEN u.email END AS email,
    CASE WHEN (w.contact_permission & 2)=2 AND NULLIF(BTRIM(u.phone),'') IS NOT NULL THEN u.phone END AS phone,
    w.marker_icon,w.marker_color,COALESCE((SELECT array_agg(x.tag_value ORDER BY x.tag_value) FROM want_tags x WHERE x.want_id=w.id),ARRAY[]::TEXT[]) AS tags,
    NULL::FLOAT8 AS distance_meters,w.created_at,w.updated_at
FROM wants w JOIN users u ON u.id=w.owner_user_id WHERE w.id=$1;

--name: lock-want-owner
SELECT owner_user_id FROM wants WHERE id=$1 FOR UPDATE;

--name: create-want
INSERT INTO wants(owner_user_id,name,description,location_name,geo_lat,geo_lng,starts_at,expires_at,image_url,contact_permission,contact_text,marker_icon,marker_color)
VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13) RETURNING id;

--name: update-want
UPDATE wants SET name=$2,description=$3,location_name=$4,geo_lat=$5,geo_lng=$6,starts_at=$7,expires_at=$8,
    image_url=$9,contact_permission=$10,contact_text=$11,marker_icon=$12,marker_color=$13,
    status=CASE WHEN $14::BOOLEAN THEN 'OPEN' ELSE status END WHERE id=$1;

--name: set-want-status
UPDATE wants SET status=$2 WHERE id=$1;

--name: delete-want
DELETE FROM wants WHERE id=$1;

--name: delete-want-tags
DELETE FROM want_tags WHERE want_id=$1;

--name: insert-want-tag
INSERT INTO want_tags(want_id,tag_value) VALUES($1,$2);

--name: list-curated-pools
SELECT p.id,p.chain_id,p.address,COALESCE(p.display_name,p.name,p.address) AS name,p.image_url
FROM catalog_pools cp JOIN pools p ON p.id=cp.pool_id WHERE (p.active AND p.listing_status = 'approved') AND cp.catalog_id=$1 AND p.id>$2 ORDER BY p.id LIMIT $3;

--name: list-curated-vouchers
SELECT v.id,v.chain_id,v.address,COALESCE(v.display_name,v.name,v.address) AS name,v.icon_url AS image_url
FROM catalog_vouchers cv JOIN vouchers v ON v.id=cv.voucher_id WHERE cv.catalog_id=$1 AND v.active AND v.listing_status = 'approved' AND v.id>$2 ORDER BY v.id LIMIT $3;

-- Unified public marketplace discovery. Request data crosses only as bound
-- values; PostgreSQL owns relationship matching, ranking, distance and keyset
-- pagination so a mixed page is complete rather than four client-side slices.
--name: list-marketplace
WITH raw AS MATERIALIZED (
    SELECT 'offering'::TEXT AS kind,o.id::BIGINT AS id,v.chain_id::BIGINT AS chain_id,
        v.address, o.commodity_name AS name, NULLIF(o.description,'') AS description,
        v.symbol,COALESCE(o.image_url,v.icon_url) AS image_url,
        NULL::TEXT AS marker_icon,NULL::TEXT AS marker_color,NULL::TEXT AS voucher_kind,
        COALESCE(o.location_name,v.location_name) AS location_name,
        COALESCE(o.geo_lat,v.geo_lat)::FLOAT8 AS geo_lat,
        COALESCE(o.geo_lng,v.geo_lng)::FLOAT8 AS geo_lng,
        COALESCE(ot.tags,ARRAY[]::TEXT[]) AS tags,
        v.address AS voucher_address,COALESCE(v.display_name,v.name,v.address) AS voucher_name,
        v.symbol AS voucher_symbol,v.voucher_uoa,
        CASE WHEN o.price>0 AND NULLIF(BTRIM(o.unit),'') IS NOT NULL
                  AND v.voucher_value>0 AND NULLIF(BTRIM(v.voucher_uoa),'') IS NOT NULL
             THEN (o.price*v.voucher_value)::TEXT END AS price_in_unit_of_account,
	        o.unit,NULL::BIGINT AS pool_count,NULL::BIGINT AS voucher_count,
	        NULL::TEXT AS related_kind,NULL::TEXT AS related_name,NULL::TEXT AS related_symbol,
        o.created_at,o.updated_at,
        lower(o.commodity_name) AS direct_name,
        lower(concat_ws(' ',o.commodity_name,o.description,array_to_string(ot.tags,' '),
            COALESCE(v.display_name,v.name),COALESCE(v.display_symbol,v.symbol),v.address)) AS search_text,
        v.display_symbol, v.display_symbol AS voucher_display_symbol, NULL::TEXT AS related_display_symbol
    FROM offerings o JOIN vouchers v ON v.id=o.voucher_id
    LEFT JOIN LATERAL (
        SELECT array_agg(x.tag_value ORDER BY x.tag_value) AS tags
        FROM offering_tags x WHERE x.offering_id=o.id
    ) ot ON true
    WHERE o.available AND v.active AND v.listing_status = 'approved'
      AND COALESCE(o.geo_lat,v.geo_lat) IS NOT NULL AND COALESCE(o.geo_lng,v.geo_lng) IS NOT NULL
      AND (COALESCE(cardinality($5::BIGINT[]),0)=0 OR EXISTS (
          SELECT 1 FROM pool_tokens pt WHERE pt.voucher_id=v.id AND pt.is_allowed AND pt.pool_id=ANY($5::BIGINT[])
      )
          OR v.id=ANY($37::BIGINT[]))

    UNION ALL
    SELECT 'voucher',v.id::BIGINT,v.chain_id::BIGINT,v.address,
        COALESCE(v.display_name,v.name,v.address),v.description,v.symbol,v.icon_url,
        v.marker_icon,v.marker_color,
        'voucher'::TEXT AS voucher_kind,
        v.location_name,v.geo_lat::FLOAT8,v.geo_lng::FLOAT8,
        COALESCE(vt.tags,ARRAY[]::TEXT[]),
	        NULL,NULL,NULL,NULL,NULL,NULL,NULL::BIGINT,NULL::BIGINT,
	        NULL::TEXT,NULL::TEXT,NULL::TEXT,
        v.created_at,v.updated_at,
        lower(COALESCE(v.display_name,v.name,v.address)),
        lower(concat_ws(' ',COALESCE(v.display_name,v.name),COALESCE(v.display_symbol,v.symbol),v.address,v.description,
            array_to_string(vt.tags,' '),related.text)),
        v.display_symbol, NULL::TEXT, NULL::TEXT
    FROM vouchers v
    LEFT JOIN LATERAL (
        SELECT array_agg(tag ORDER BY tag) AS tags FROM (
            SELECT x.tag_value AS tag FROM voucher_tags x WHERE x.voucher_id=v.id
            UNION
            SELECT x.tag_value FROM offerings o2 JOIN offering_tags x ON x.offering_id=o2.id
            WHERE o2.voucher_id=v.id AND o2.available
        ) valueset
    ) vt ON true
    LEFT JOIN LATERAL (
        SELECT string_agg(concat_ws(' ',o2.commodity_name,o2.description),' ') AS text
        FROM offerings o2 WHERE o2.voucher_id=v.id AND o2.available
    ) related ON true
    WHERE v.active AND v.listing_status = 'approved' AND v.geo_lat IS NOT NULL AND v.geo_lng IS NOT NULL
      AND (point(v.geo_lng,v.geo_lat) <@ box(
              point(CASE WHEN $21::BOOLEAN THEN $22::FLOAT8 ELSE -180::FLOAT8 END,CASE WHEN $21::BOOLEAN THEN $23::FLOAT8 ELSE -90::FLOAT8 END),
              point(CASE WHEN $21::BOOLEAN THEN $24::FLOAT8 ELSE 180::FLOAT8 END,CASE WHEN $21::BOOLEAN THEN $25::FLOAT8 ELSE 90::FLOAT8 END)) OR
          ($26::BOOLEAN AND point(v.geo_lng,v.geo_lat) <@ box(point($27::FLOAT8,$28::FLOAT8),point($29::FLOAT8,$30::FLOAT8))))
      AND (COALESCE(cardinality($5::BIGINT[]),0)=0 OR EXISTS (
          SELECT 1 FROM pool_tokens pt WHERE pt.voucher_id=v.id AND pt.is_allowed AND pt.pool_id=ANY($5::BIGINT[])
      )
          OR v.id=ANY($37::BIGINT[]))

    UNION ALL
    SELECT 'pool',p.id::BIGINT,p.chain_id::BIGINT,p.address,
        COALESCE(p.display_name,p.name,p.address),p.description,p.symbol,p.image_url,
        NULL::TEXT,NULL::TEXT,NULL::TEXT,
        p.location_name,p.geo_lat::FLOAT8,p.geo_lng::FLOAT8,
        COALESCE(ptags.tags,ARRAY[]::TEXT[]),
        NULL,NULL,NULL,NULL,NULL,NULL,NULL::BIGINT,
	        (SELECT count(*) FROM pool_tokens x JOIN vouchers v ON v.id=x.voucher_id WHERE x.pool_id=p.id AND x.is_allowed AND v.active AND v.listing_status = 'approved')::BIGINT,
	        NULL::TEXT,NULL::TEXT,NULL::TEXT,
        p.created_at,p.updated_at,
        lower(COALESCE(p.display_name,p.name,p.address)),
        lower(concat_ws(' ',COALESCE(p.display_name,p.name),p.symbol,p.description,
            array_to_string(ptags.tags,' '),related.text)),
        NULL::TEXT, NULL::TEXT, NULL::TEXT
    FROM pools p
    LEFT JOIN LATERAL (
        SELECT array_agg(x.tag_value ORDER BY x.tag_value) AS tags FROM pool_tags x WHERE x.pool_id=p.id
    ) ptags ON true
    LEFT JOIN LATERAL (
        SELECT string_agg(concat_ws(' ',COALESCE(v.display_name,v.name),COALESCE(v.display_symbol,v.symbol),v.address,o.commodity_name,o.description),' ') AS text
        FROM pool_tokens x JOIN vouchers v ON v.id=x.voucher_id AND v.active AND v.listing_status = 'approved'
        LEFT JOIN offerings o ON o.voucher_id=v.id AND o.available
        WHERE x.pool_id=p.id AND x.is_allowed
    ) related ON true
    WHERE (p.active AND p.listing_status = 'approved') AND p.geo_lat IS NOT NULL AND p.geo_lng IS NOT NULL
      AND (COALESCE(cardinality($5::BIGINT[]),0)=0 OR p.id=ANY($5::BIGINT[]))

    UNION ALL
    SELECT 'want',w.id::BIGINT,NULL::BIGINT,NULL::TEXT,w.name,w.description,NULL::TEXT,
        w.image_url,w.marker_icon,w.marker_color,NULL::TEXT,
        w.location_name,w.geo_lat::FLOAT8,w.geo_lng::FLOAT8,
        COALESCE(wtags.tags,ARRAY[]::TEXT[]),
	        NULL,NULL,NULL,NULL,NULL,NULL,NULL::BIGINT,NULL::BIGINT,
	        NULL::TEXT,NULL::TEXT,NULL::TEXT,
        w.created_at,w.updated_at,lower(w.name),
        lower(concat_ws(' ',w.name,w.description,w.location_name,array_to_string(wtags.tags,' '))),
        NULL::TEXT, NULL::TEXT, NULL::TEXT
    FROM wants w
    JOIN users u ON u.id=w.owner_user_id
    LEFT JOIN LATERAL (
        SELECT array_agg(x.tag_value ORDER BY x.tag_value) AS tags FROM want_tags x WHERE x.want_id=w.id
    ) wtags ON true
    WHERE w.status='OPEN' AND w.listing_status = 'approved' AND NOT w.regional_retired AND NOT user_retiring(w.owner_user_id) AND w.starts_at<=CURRENT_TIMESTAMP
      AND (w.expires_at IS NULL OR w.expires_at>CURRENT_TIMESTAMP)
      AND (point(w.geo_lng,w.geo_lat) <@ box(
              point(CASE WHEN $21::BOOLEAN THEN $22::FLOAT8 ELSE -180::FLOAT8 END,CASE WHEN $21::BOOLEAN THEN $23::FLOAT8 ELSE -90::FLOAT8 END),
              point(CASE WHEN $21::BOOLEAN THEN $24::FLOAT8 ELSE 180::FLOAT8 END,CASE WHEN $21::BOOLEAN THEN $25::FLOAT8 ELSE 90::FLOAT8 END)) OR
          ($26::BOOLEAN AND point(w.geo_lng,w.geo_lat) <@ box(point($27::FLOAT8,$28::FLOAT8),point($29::FLOAT8,$30::FLOAT8))))
      AND (COALESCE(cardinality($5::BIGINT[]),0)=0 OR EXISTS (
          SELECT 1 FROM vouchers v
          JOIN pool_tokens pt ON pt.voucher_id=v.id AND pt.is_allowed
          WHERE v.active AND v.listing_status = 'approved' AND lower(v.owner_address)=lower(u.blockchain_address)
            AND pt.pool_id=ANY($5::BIGINT[])
      )
          OR EXISTS (SELECT 1 FROM vouchers held_v WHERE held_v.active AND held_v.listing_status = 'approved' AND lower(held_v.owner_address)=lower(u.blockchain_address) AND held_v.id=ANY($37::BIGINT[])))

    UNION ALL
    SELECT 'catalog',c.id::BIGINT,NULL::BIGINT,NULL::TEXT,c.name,c.description,NULL::TEXT,c.image_url,
        NULL::TEXT,NULL::TEXT,NULL::TEXT,
        c.location_name,c.geo_lat::FLOAT8,c.geo_lng::FLOAT8,
        COALESCE(ctags.tags,ARRAY[]::TEXT[]),
        NULL,NULL,NULL,NULL,NULL,NULL,
        (SELECT count(*) FROM catalog_pools cp JOIN pools visible_pool ON visible_pool.id=cp.pool_id AND (visible_pool.active AND visible_pool.listing_status = 'approved') WHERE cp.catalog_id=c.id)::BIGINT,
	        (SELECT count(*) FROM catalog_vouchers cv JOIN vouchers v ON v.id=cv.voucher_id WHERE cv.catalog_id=c.id AND v.active AND v.listing_status = 'approved')::BIGINT,
	        NULL::TEXT,NULL::TEXT,NULL::TEXT,
        c.created_at,c.updated_at,lower(c.name),
        lower(concat_ws(' ',c.name,c.description,c.location_name,array_to_string(ctags.tags,' '))),
        NULL::TEXT, NULL::TEXT, NULL::TEXT
    FROM catalogs c
    LEFT JOIN LATERAL (
        SELECT array_agg(x.tag_value ORDER BY x.tag_value) AS tags FROM catalog_tags x WHERE x.catalog_id=c.id
    ) ctags ON true
	    WHERE c.listing_status = 'approved' AND NOT c.regional_retired AND NOT user_retiring(c.owner_user_id) AND (COALESCE(cardinality($5::BIGINT[]),0)=0 OR EXISTS (
        SELECT 1 FROM catalog_pools cp WHERE cp.catalog_id=c.id AND cp.pool_id=ANY($5::BIGINT[])
        UNION ALL
        SELECT 1 FROM catalog_vouchers cv JOIN vouchers related_v ON related_v.id=cv.voucher_id AND related_v.listing_status = 'approved' JOIN pool_tokens x ON x.voucher_id=cv.voucher_id AND x.is_allowed
        WHERE cv.catalog_id=c.id AND x.pool_id=ANY($5::BIGINT[])
	    )
          OR EXISTS (SELECT 1 FROM catalog_vouchers held_cv
              JOIN vouchers held_v ON held_v.id=held_cv.voucher_id AND held_v.listing_status = 'approved' WHERE held_cv.catalog_id=c.id AND held_cv.voucher_id=ANY($37::BIGINT[])))

	    UNION ALL
	    SELECT 'post',r.id::BIGINT,NULL::BIGINT,NULL::TEXT,r.title,r.description,NULL::TEXT,
	        CASE WHEN left(r.image_url,8) ~* '^https?://' THEN r.image_url END,
	        r.marker_icon,r.marker_color,NULL::TEXT,NULL::TEXT,
	        r.geo_lat::FLOAT8,r.geo_lng::FLOAT8,COALESCE(rtags.tags,ARRAY[]::TEXT[]),
	        NULL,NULL,NULL,NULL,NULL,NULL,NULL::BIGINT,NULL::BIGINT,
	        CASE WHEN related_voucher.name IS NOT NULL THEN 'voucher'::TEXT
	             WHEN related_pool.name IS NOT NULL THEN 'pool'::TEXT END,
	        COALESCE(related_voucher.name,related_pool.name),
	        COALESCE(related_voucher.symbol,related_pool.symbol),
	        r.created_at,r.updated_at,lower(r.title),
	        lower(concat_ws(' ',r.title,r.description,array_to_string(rtags.tags,' '),
	            related_voucher.name,COALESCE(related_voucher.display_symbol,related_voucher.symbol),related_voucher.address,related_pool.name,related_pool.symbol)),
            NULL::TEXT, NULL::TEXT, related_voucher.display_symbol
	    FROM reports r
	    LEFT JOIN LATERAL (
	        SELECT array_agg(x.tag_value ORDER BY x.tag_value) AS tags
	        FROM report_tags x WHERE x.report_id=r.id
	    ) rtags ON true
	    LEFT JOIN LATERAL (
	        SELECT COALESCE(v.display_name,v.name,v.address) AS name,v.symbol,v.display_symbol,v.address
	        FROM report_vouchers rv JOIN vouchers v ON v.id=rv.voucher_id AND v.listing_status = 'approved'
	        WHERE rv.report_id=r.id ORDER BY v.id LIMIT 1
	    ) related_voucher ON true
	    LEFT JOIN LATERAL (
	        SELECT COALESCE(p.display_name,p.name,p.address) AS name,p.symbol
	        FROM report_pools rp JOIN pools p ON p.id=rp.pool_id AND p.listing_status = 'approved'
	        WHERE rp.report_id=r.id ORDER BY p.id LIMIT 1
	    ) related_pool ON true
	    WHERE r.status='APPROVED' AND r.listing_status = 'approved' AND NOT r.regional_retired AND NOT account_retiring(r.author_address) AND r.geo_lat IS NOT NULL AND r.geo_lng IS NOT NULL
	      AND (point(r.geo_lng,r.geo_lat) <@ box(
	              point(CASE WHEN $21::BOOLEAN THEN $22::FLOAT8 ELSE -180::FLOAT8 END,CASE WHEN $21::BOOLEAN THEN $23::FLOAT8 ELSE -90::FLOAT8 END),
	              point(CASE WHEN $21::BOOLEAN THEN $24::FLOAT8 ELSE 180::FLOAT8 END,CASE WHEN $21::BOOLEAN THEN $25::FLOAT8 ELSE 90::FLOAT8 END)) OR
	          ($26::BOOLEAN AND point(r.geo_lng,r.geo_lat) <@ box(point($27::FLOAT8,$28::FLOAT8),point($29::FLOAT8,$30::FLOAT8))))
	      AND (COALESCE(cardinality($5::BIGINT[]),0)=0 OR EXISTS (
	          SELECT 1 FROM report_pools rp WHERE rp.report_id=r.id AND rp.pool_id=ANY($5::BIGINT[])
	      ) OR EXISTS (
	          SELECT 1 FROM report_vouchers rv
	          JOIN vouchers credit_v ON credit_v.id=rv.voucher_id AND credit_v.active AND credit_v.listing_status = 'approved'
	          JOIN pool_tokens credit_pt ON credit_pt.voucher_id=credit_v.id AND credit_pt.is_allowed
	          WHERE rv.report_id=r.id AND credit_pt.pool_id=ANY($5::BIGINT[])
	      )
          OR EXISTS (SELECT 1 FROM report_vouchers held_rv
              JOIN vouchers held_v ON held_v.id=held_rv.voucher_id AND held_v.listing_status = 'approved' WHERE held_rv.report_id=r.id AND held_rv.voucher_id=ANY($37::BIGINT[])))
	      AND (COALESCE(cardinality($32::BIGINT[]),0)=0 OR CASE WHEN $33::BOOLEAN THEN (
	          SELECT count(*) FROM report_vouchers selected_rv
	          WHERE selected_rv.report_id=r.id AND selected_rv.voucher_id=ANY($32::BIGINT[])
	      )=cardinality($32::BIGINT[]) ELSE EXISTS (
	          SELECT 1 FROM report_vouchers selected_rv
	          WHERE selected_rv.report_id=r.id AND selected_rv.voucher_id=ANY($32::BIGINT[])
	      ) END)
	      AND (COALESCE(cardinality($34::BIGINT[]),0)=0 OR CASE WHEN $35::BOOLEAN THEN (
	          SELECT count(DISTINCT matched.pool_id) FROM (
	              SELECT rp.pool_id FROM report_pools rp WHERE rp.report_id=r.id
	              UNION
	              SELECT pt.pool_id FROM report_vouchers rv
	              JOIN vouchers related_v ON related_v.id=rv.voucher_id AND related_v.active AND related_v.listing_status = 'approved'
	              JOIN pool_tokens pt ON pt.voucher_id=related_v.id AND pt.is_allowed
	              WHERE rv.report_id=r.id
	          ) matched WHERE matched.pool_id=ANY($34::BIGINT[])
	      )=cardinality($34::BIGINT[]) ELSE EXISTS (
	          SELECT 1 FROM (
	              SELECT rp.pool_id FROM report_pools rp WHERE rp.report_id=r.id
	              UNION
	              SELECT pt.pool_id FROM report_vouchers rv
	              JOIN vouchers related_v ON related_v.id=rv.voucher_id AND related_v.active AND related_v.listing_status = 'approved'
	              JOIN pool_tokens pt ON pt.voucher_id=related_v.id AND pt.is_allowed
	              WHERE rv.report_id=r.id
	          ) matched WHERE matched.pool_id=ANY($34::BIGINT[])
	      ) END)
	      AND ($36::TEXT='' OR $36::TEXT='all'
	          OR ($36::TEXT='future' AND (r.period_to IS NULL OR r.period_to>=CURRENT_TIMESTAMP))
	          OR ($36::TEXT='past' AND r.period_to<CURRENT_TIMESTAMP))
), scored AS MATERIALIZED (
    SELECT raw.*,
        CASE WHEN $1='' THEN 0
             WHEN direct_name=lower($1) OR lower(COALESCE(symbol,''))=lower($1) THEN 0
             WHEN direct_name LIKE lower($1)||'%' ESCAPE '\' THEN 1
             WHEN EXISTS (SELECT 1 FROM unnest(tags) tag WHERE lower(tag)=lower($1)) THEN 2
             WHEN direct_name LIKE '%'||lower($1)||'%' ESCAPE '\' THEN 3
             ELSE 4 END AS rank,
        CASE WHEN $7::BOOLEAN THEN
            2 * 6371008.8 * asin(sqrt(least(1.0,greatest(0.0,
                power(sin(radians(geo_lat-$8::FLOAT8)/2),2)+
                cos(radians($8::FLOAT8))*cos(radians(geo_lat))*
                power(sin(radians(geo_lng-$9::FLOAT8)/2),2)
            )))) END AS distance_meters
    FROM raw
	    WHERE ((COALESCE(cardinality($6::TEXT[]),0)=0 AND kind<>'post') OR kind=ANY($6::TEXT[]))
      AND ($1='' OR CASE WHEN $2::BOOLEAN
            THEN search_text LIKE lower($1)||'%' ESCAPE '\'
            ELSE search_text LIKE '%'||lower($1)||'%' ESCAPE '\' END)
      AND (COALESCE(cardinality($3::TEXT[]),0)=0 OR (
          CASE WHEN $4::BOOLEAN THEN
              (SELECT count(DISTINCT tag) FROM unnest(tags) tag WHERE tag=ANY($3::TEXT[]))=cardinality($3::TEXT[])
          ELSE tags && $3::TEXT[] END
      ))
	      AND (NOT $31::BOOLEAN OR (
          point(geo_lng,geo_lat) <@ box(point($10,$11),point($12,$13))
          AND 2 * 6371008.8 * asin(sqrt(least(1.0,greatest(0.0,
              power(sin(radians(geo_lat-$8::FLOAT8)/2),2)+
              cos(radians($8::FLOAT8))*cos(radians(geo_lat))*
              power(sin(radians(geo_lng-$9::FLOAT8)/2),2)
          )))) <= 1000000
      ))
      AND (NOT $21::BOOLEAN OR
          point(geo_lng,geo_lat) <@ box(point($22,$23),point($24,$25)) OR
          ($26::BOOLEAN AND point(geo_lng,geo_lat) <@ box(point($27,$28),point($29,$30))))
), facet_counts AS (
    SELECT tag,count(DISTINCT kind||':'||id::TEXT)::BIGINT AS count
    FROM scored CROSS JOIN LATERAL unnest(tags) tag
    GROUP BY tag
), page AS (
    SELECT * FROM scored
    WHERE $18::BIGINT=0 OR (
        rank>$14::INT OR (rank=$14::INT AND (
            ($7::BOOLEAN AND (distance_meters>$15::FLOAT8 OR (distance_meters=$15::FLOAT8 AND (
                updated_at<$16::TIMESTAMPTZ OR (updated_at=$16::TIMESTAMPTZ AND
                    (kind>$17::TEXT OR (kind=$17::TEXT AND id<$18::BIGINT)))
            )))) OR
            (NOT $7::BOOLEAN AND (updated_at<$16::TIMESTAMPTZ OR (updated_at=$16::TIMESTAMPTZ AND
                (kind>$17::TEXT OR (kind=$17::TEXT AND id<$18::BIGINT)))))
        ))
    )
    ORDER BY rank ASC,
        CASE WHEN $7::BOOLEAN THEN distance_meters END ASC NULLS LAST,
        updated_at DESC,kind ASC,id DESC
    LIMIT $19
)
SELECT kind,id,chain_id,address,name,description,symbol,image_url,marker_icon,marker_color,voucher_kind,location_name,geo_lat,geo_lng,
    distance_meters,tags,voucher_address,voucher_name,voucher_symbol,voucher_uoa,
    display_symbol,voucher_display_symbol,related_display_symbol,
	    price_in_unit_of_account,unit,pool_count,voucher_count,related_kind,related_name,related_symbol,
	    rank,created_at,updated_at,
    CASE WHEN $20::BOOLEAN THEN COALESCE((
        SELECT jsonb_agg(jsonb_build_object('tag',tag,'count',count) ORDER BY tag)
        FROM facet_counts
	    ),'[]'::JSONB) ELSE '[]'::JSONB END AS tag_facets,
	    (SELECT count(*)::BIGINT FROM scored) AS total_count
FROM page
ORDER BY rank ASC,CASE WHEN $7::BOOLEAN THEN distance_meters END ASC NULLS LAST,
    updated_at DESC,kind ASC,id DESC;

--name: list-market-map
WITH raw AS MATERIALIZED (
    SELECT 'voucher'::TEXT AS kind,v.id::BIGINT AS id,v.address::TEXT AS resource_id,
        COALESCE(v.display_name,v.name,v.address)::TEXT AS name,
        v.geo_lat::FLOAT8 AS geo_lat,v.geo_lng::FLOAT8 AS geo_lng,
        v.marker_icon::TEXT AS marker_icon,v.marker_color::TEXT AS marker_color,
        COALESCE(vtags.tags,ARRAY[]::TEXT[]) AS tags,
        lower(concat_ws(' ',COALESCE(v.display_name,v.name),COALESCE(v.display_symbol,v.symbol),v.address,v.description,
            array_to_string(vtags.tags,' '),related.text)) AS search_text
    FROM vouchers v
    LEFT JOIN LATERAL (
        SELECT array_agg(tag ORDER BY tag) AS tags FROM (
            SELECT x.tag_value AS tag FROM voucher_tags x WHERE x.voucher_id=v.id
            UNION
            SELECT x.tag_value FROM offerings o2 JOIN offering_tags x ON x.offering_id=o2.id
            WHERE o2.voucher_id=v.id AND o2.available
        ) valueset
    ) vtags ON true
    LEFT JOIN LATERAL (
        SELECT string_agg(concat_ws(' ',o2.commodity_name,o2.description),' ') AS text
        FROM offerings o2 WHERE o2.voucher_id=v.id AND o2.available
    ) related ON true
    WHERE v.active AND v.listing_status = 'approved' AND v.geo_lat IS NOT NULL AND v.geo_lng IS NOT NULL
      AND (point(v.geo_lng,v.geo_lat) <@ box(
              point(CASE WHEN $9::BOOLEAN THEN $10::FLOAT8 ELSE -180::FLOAT8 END,CASE WHEN $9::BOOLEAN THEN $11::FLOAT8 ELSE -90::FLOAT8 END),
              point(CASE WHEN $9::BOOLEAN THEN $12::FLOAT8 ELSE 180::FLOAT8 END,CASE WHEN $9::BOOLEAN THEN $13::FLOAT8 ELSE 90::FLOAT8 END)) OR
          ($14::BOOLEAN AND point(v.geo_lng,v.geo_lat) <@ box(point($15::FLOAT8,$16::FLOAT8),point($17::FLOAT8,$18::FLOAT8))))
      AND (COALESCE(cardinality($5::BIGINT[]),0)=0 OR EXISTS (
          SELECT 1 FROM pool_tokens pt WHERE pt.voucher_id=v.id AND pt.is_allowed AND pt.pool_id=ANY($5::BIGINT[])
      )
          OR v.id=ANY($26::BIGINT[]))

    UNION ALL
    SELECT 'want',w.id::BIGINT,w.id::TEXT,w.name,w.geo_lat::FLOAT8,w.geo_lng::FLOAT8,
        w.marker_icon,w.marker_color,COALESCE(wtags.tags,ARRAY[]::TEXT[]),
        lower(concat_ws(' ',w.name,w.description,w.location_name,array_to_string(wtags.tags,' ')))
    FROM wants w
    JOIN users u ON u.id=w.owner_user_id
    LEFT JOIN LATERAL (
        SELECT array_agg(x.tag_value ORDER BY x.tag_value) AS tags FROM want_tags x WHERE x.want_id=w.id
    ) wtags ON true
    WHERE w.status='OPEN' AND w.listing_status = 'approved' AND NOT w.regional_retired AND NOT user_retiring(w.owner_user_id) AND w.starts_at<=CURRENT_TIMESTAMP
      AND (w.expires_at IS NULL OR w.expires_at>CURRENT_TIMESTAMP)
      AND (point(w.geo_lng,w.geo_lat) <@ box(
              point(CASE WHEN $9::BOOLEAN THEN $10::FLOAT8 ELSE -180::FLOAT8 END,CASE WHEN $9::BOOLEAN THEN $11::FLOAT8 ELSE -90::FLOAT8 END),
              point(CASE WHEN $9::BOOLEAN THEN $12::FLOAT8 ELSE 180::FLOAT8 END,CASE WHEN $9::BOOLEAN THEN $13::FLOAT8 ELSE 90::FLOAT8 END)) OR
          ($14::BOOLEAN AND point(w.geo_lng,w.geo_lat) <@ box(point($15::FLOAT8,$16::FLOAT8),point($17::FLOAT8,$18::FLOAT8))))
      AND (COALESCE(cardinality($5::BIGINT[]),0)=0 OR EXISTS (
          SELECT 1 FROM vouchers v
          JOIN pool_tokens pt ON pt.voucher_id=v.id AND pt.is_allowed
          WHERE v.active AND v.listing_status = 'approved' AND lower(v.owner_address)=lower(u.blockchain_address)
            AND pt.pool_id=ANY($5::BIGINT[])
      )
          OR EXISTS (SELECT 1 FROM vouchers held_v WHERE held_v.active AND held_v.listing_status = 'approved' AND lower(held_v.owner_address)=lower(u.blockchain_address) AND held_v.id=ANY($26::BIGINT[])))

    UNION ALL
    SELECT 'pool',p.id::BIGINT,p.address::TEXT,COALESCE(p.display_name,p.name,p.address),
        p.geo_lat::FLOAT8,p.geo_lng::FLOAT8,NULL::TEXT,NULL::TEXT,
        COALESCE(ptags.tags,ARRAY[]::TEXT[]),
        lower(concat_ws(' ',COALESCE(p.display_name,p.name),p.symbol,p.description,
            array_to_string(ptags.tags,' '),related.text))
    FROM pools p
    LEFT JOIN LATERAL (
        SELECT array_agg(x.tag_value ORDER BY x.tag_value) AS tags FROM pool_tags x WHERE x.pool_id=p.id
    ) ptags ON true
    LEFT JOIN LATERAL (
        SELECT string_agg(concat_ws(' ',COALESCE(v.display_name,v.name),COALESCE(v.display_symbol,v.symbol),v.address,o.commodity_name,o.description),' ') AS text
        FROM pool_tokens x JOIN vouchers v ON v.id=x.voucher_id AND v.active AND v.listing_status = 'approved'
        LEFT JOIN offerings o ON o.voucher_id=v.id AND o.available
        WHERE x.pool_id=p.id AND x.is_allowed
    ) related ON true
    WHERE (p.active AND p.listing_status = 'approved') AND p.geo_lat IS NOT NULL AND p.geo_lng IS NOT NULL
      AND (point(p.geo_lng,p.geo_lat) <@ box(
              point(CASE WHEN $9::BOOLEAN THEN $10::FLOAT8 ELSE -180::FLOAT8 END,CASE WHEN $9::BOOLEAN THEN $11::FLOAT8 ELSE -90::FLOAT8 END),
              point(CASE WHEN $9::BOOLEAN THEN $12::FLOAT8 ELSE 180::FLOAT8 END,CASE WHEN $9::BOOLEAN THEN $13::FLOAT8 ELSE 90::FLOAT8 END)) OR
          ($14::BOOLEAN AND point(p.geo_lng,p.geo_lat) <@ box(point($15::FLOAT8,$16::FLOAT8),point($17::FLOAT8,$18::FLOAT8))))
      AND (COALESCE(cardinality($5::BIGINT[]),0)=0 OR p.id=ANY($5::BIGINT[]))

    UNION ALL
    SELECT 'catalog',c.id::BIGINT,c.id::TEXT,c.name,c.geo_lat::FLOAT8,c.geo_lng::FLOAT8,
        NULL::TEXT,NULL::TEXT,COALESCE(ctags.tags,ARRAY[]::TEXT[]),
        lower(concat_ws(' ',c.name,c.description,c.location_name,array_to_string(ctags.tags,' ')))
    FROM catalogs c
    LEFT JOIN LATERAL (
        SELECT array_agg(x.tag_value ORDER BY x.tag_value) AS tags FROM catalog_tags x WHERE x.catalog_id=c.id
    ) ctags ON true
    WHERE c.geo_lat IS NOT NULL AND c.geo_lng IS NOT NULL AND c.listing_status = 'approved' AND NOT c.regional_retired AND NOT user_retiring(c.owner_user_id)
      AND (point(c.geo_lng,c.geo_lat) <@ box(
              point(CASE WHEN $9::BOOLEAN THEN $10::FLOAT8 ELSE -180::FLOAT8 END,CASE WHEN $9::BOOLEAN THEN $11::FLOAT8 ELSE -90::FLOAT8 END),
              point(CASE WHEN $9::BOOLEAN THEN $12::FLOAT8 ELSE 180::FLOAT8 END,CASE WHEN $9::BOOLEAN THEN $13::FLOAT8 ELSE 90::FLOAT8 END)) OR
          ($14::BOOLEAN AND point(c.geo_lng,c.geo_lat) <@ box(point($15::FLOAT8,$16::FLOAT8),point($17::FLOAT8,$18::FLOAT8))))
      AND (COALESCE(cardinality($5::BIGINT[]),0)=0 OR EXISTS (
        SELECT 1 FROM catalog_pools cp WHERE cp.catalog_id=c.id AND cp.pool_id=ANY($5::BIGINT[])
        UNION ALL
        SELECT 1 FROM catalog_vouchers cv JOIN vouchers related_v ON related_v.id=cv.voucher_id AND related_v.listing_status = 'approved' JOIN pool_tokens x ON x.voucher_id=cv.voucher_id AND x.is_allowed
        WHERE cv.catalog_id=c.id AND x.pool_id=ANY($5::BIGINT[])
      )
          OR EXISTS (SELECT 1 FROM catalog_vouchers held_cv
              JOIN vouchers held_v ON held_v.id=held_cv.voucher_id AND held_v.listing_status = 'approved' WHERE held_cv.catalog_id=c.id AND held_cv.voucher_id=ANY($26::BIGINT[])))

    UNION ALL
    SELECT 'post',r.id::BIGINT,r.id::TEXT,r.title,r.geo_lat::FLOAT8,r.geo_lng::FLOAT8,
        r.marker_icon,r.marker_color,COALESCE(rtags.tags,ARRAY[]::TEXT[]),
        lower(concat_ws(' ',r.title,r.description))
    FROM reports r
    LEFT JOIN LATERAL (
        SELECT array_agg(x.tag_value ORDER BY x.tag_value) AS tags FROM report_tags x WHERE x.report_id=r.id
    ) rtags ON true
    WHERE r.status='APPROVED' AND r.listing_status = 'approved' AND NOT r.regional_retired AND NOT account_retiring(r.author_address) AND r.geo_lat IS NOT NULL AND r.geo_lng IS NOT NULL
      AND (point(r.geo_lng,r.geo_lat) <@ box(
              point(CASE WHEN $9::BOOLEAN THEN $10::FLOAT8 ELSE -180::FLOAT8 END,CASE WHEN $9::BOOLEAN THEN $11::FLOAT8 ELSE -90::FLOAT8 END),
              point(CASE WHEN $9::BOOLEAN THEN $12::FLOAT8 ELSE 180::FLOAT8 END,CASE WHEN $9::BOOLEAN THEN $13::FLOAT8 ELSE 90::FLOAT8 END)) OR
          ($14::BOOLEAN AND point(r.geo_lng,r.geo_lat) <@ box(point($15::FLOAT8,$16::FLOAT8),point($17::FLOAT8,$18::FLOAT8))))
      AND (COALESCE(cardinality($5::BIGINT[]),0)=0 OR EXISTS (
          SELECT 1 FROM report_pools rp
          WHERE rp.report_id=r.id AND rp.pool_id=ANY($5::BIGINT[])
      ) OR EXISTS (
          SELECT 1 FROM report_vouchers rv
          JOIN vouchers credit_v ON credit_v.id=rv.voucher_id AND credit_v.active AND credit_v.listing_status = 'approved'
          JOIN pool_tokens credit_pt ON credit_pt.voucher_id=credit_v.id AND credit_pt.is_allowed
          WHERE rv.report_id=r.id AND credit_pt.pool_id=ANY($5::BIGINT[])
      )
          OR EXISTS (SELECT 1 FROM report_vouchers held_rv
              JOIN vouchers held_v ON held_v.id=held_rv.voucher_id AND held_v.listing_status = 'approved' WHERE held_rv.report_id=r.id AND held_rv.voucher_id=ANY($26::BIGINT[])))
      AND ($20::TIMESTAMPTZ IS NULL OR r.created_at >= $20)
      AND (COALESCE(cardinality($21::BIGINT[]),0)=0 OR CASE WHEN $22::BOOLEAN THEN (
          SELECT count(*) FROM report_vouchers selected_rv
          WHERE selected_rv.report_id=r.id AND selected_rv.voucher_id=ANY($21::BIGINT[])
      )=cardinality($21::BIGINT[]) ELSE EXISTS (
          SELECT 1 FROM report_vouchers selected_rv
          WHERE selected_rv.report_id=r.id AND selected_rv.voucher_id=ANY($21::BIGINT[])
      ) END)
      AND (COALESCE(cardinality($23::BIGINT[]),0)=0 OR CASE WHEN $24::BOOLEAN THEN (
          SELECT count(DISTINCT matched.pool_id) FROM (
              SELECT rp.pool_id FROM report_pools rp WHERE rp.report_id=r.id
              UNION
              SELECT pt.pool_id FROM report_vouchers rv
              JOIN vouchers related_v ON related_v.id=rv.voucher_id AND related_v.active AND related_v.listing_status = 'approved'
              JOIN pool_tokens pt ON pt.voucher_id=related_v.id AND pt.is_allowed
              WHERE rv.report_id=r.id
          ) matched WHERE matched.pool_id=ANY($23::BIGINT[])
      )=cardinality($23::BIGINT[]) ELSE EXISTS (
          SELECT 1 FROM (
              SELECT rp.pool_id FROM report_pools rp WHERE rp.report_id=r.id
              UNION
              SELECT pt.pool_id FROM report_vouchers rv
              JOIN vouchers related_v ON related_v.id=rv.voucher_id AND related_v.active AND related_v.listing_status = 'approved'
              JOIN pool_tokens pt ON pt.voucher_id=related_v.id AND pt.is_allowed
              WHERE rv.report_id=r.id
          ) matched WHERE matched.pool_id=ANY($23::BIGINT[])
      ) END)
      AND ($25::TEXT='' OR $25::TEXT='all'
          OR ($25::TEXT='future' AND (r.period_to IS NULL OR r.period_to>=CURRENT_TIMESTAMP))
          OR ($25::TEXT='past' AND r.period_to<CURRENT_TIMESTAMP))
), filtered AS MATERIALIZED (
    SELECT * FROM raw
    WHERE (COALESCE(cardinality($6::TEXT[]),0)=0 OR kind=ANY($6::TEXT[]))
      AND ($1='' OR CASE WHEN $2::BOOLEAN
            THEN search_text LIKE lower($1)||'%' ESCAPE '\'
            ELSE search_text LIKE '%'||lower($1)||'%' ESCAPE '\' END)
      AND (COALESCE(cardinality($3::TEXT[]),0)=0 OR (
          CASE WHEN $4::BOOLEAN THEN
              (SELECT count(DISTINCT tag) FROM unnest(tags) tag WHERE tag=ANY($3::TEXT[]))=cardinality($3::TEXT[])
          ELSE tags && $3::TEXT[] END
      ))
), bucketed AS MATERIALIZED (
    SELECT filtered.*,
        ((geo_lng+180.0)/360.0) AS world_x,
        ((1.0-ln(tan(radians(least(85.05112878,greatest(-85.05112878,geo_lat))))+
            1.0/cos(radians(least(85.05112878,greatest(-85.05112878,geo_lat)))))/pi())/2.0) AS world_y,
        CASE WHEN $7::FLOAT8>=20 THEN kind||':'||id::TEXT
             ELSE concat(
                floor((((geo_lng+180.0)/360.0)*256.0*power(2.0,$7::FLOAT8))/30.0)::BIGINT,
                ':',
                floor(((1.0-ln(tan(radians(least(85.05112878,greatest(-85.05112878,geo_lat))))+
                    1.0/cos(radians(least(85.05112878,greatest(-85.05112878,geo_lat)))))/pi())/2.0*
                    256.0*power(2.0,$7::FLOAT8))/30.0)::BIGINT
             ) END AS bucket_key
    FROM filtered
), grouped AS MATERIALIZED (
    SELECT bucket_key,count(*)::BIGINT AS feature_count,
        avg(geo_lat)::FLOAT8 AS geo_lat,avg(geo_lng)::FLOAT8 AS geo_lng,
        min(world_x) AS min_world_x,max(world_x) AS max_world_x,
        min(world_y) AS min_world_y,max(world_y) AS max_world_y,
        min(kind) AS kind,min(resource_id) AS resource_id,min(name) AS name,
        min(marker_icon) AS marker_icon,min(marker_color) AS marker_color
    FROM bucketed GROUP BY bucket_key
), kind_counts AS MATERIALIZED (
    SELECT bucket_key,kind,count(*)::BIGINT AS kind_count
    FROM bucketed GROUP BY bucket_key,kind
), kind_json AS MATERIALIZED (
    SELECT bucket_key,jsonb_object_agg(kind,kind_count ORDER BY kind) AS kinds
    FROM kind_counts GROUP BY bucket_key
), facet_counts AS MATERIALIZED (
    SELECT tag,count(DISTINCT kind||':'||id::TEXT)::BIGINT AS count
    FROM filtered CROSS JOIN LATERAL unnest(tags) tag GROUP BY tag
), features AS (
    SELECT CASE WHEN g.feature_count=1 THEN 'marker' ELSE 'cluster' END AS feature_type,
        CASE WHEN g.feature_count=1 THEN 'marker:'||g.kind||':'||g.resource_id
             ELSE 'cluster:'||$7::FLOAT8::TEXT||':'||g.bucket_key END AS feature_id,
        CASE WHEN g.feature_count=1 THEN g.kind END AS kind,
        CASE WHEN g.feature_count=1 THEN g.resource_id END AS resource_id,
        CASE WHEN g.feature_count=1 THEN g.name END AS name,
        g.geo_lat,g.geo_lng,
        CASE WHEN g.feature_count=1 THEN g.marker_icon END AS marker_icon,
        CASE WHEN g.feature_count=1 THEN g.marker_color END AS marker_color,
        g.feature_count,k.kinds,
        CASE WHEN g.feature_count>1 THEN least(20.0,greatest(
            $7::FLOAT8+0.25,
            COALESCE(ceil((ln(30.0/NULLIF(
                sqrt(power(g.max_world_x-g.min_world_x,2)+power(g.max_world_y-g.min_world_y,2))*256.0,0.0
            ))/ln(2.0))*4.0)/4.0,20.0)
        )) ELSE 0.0 END AS expansion_zoom
    FROM grouped g JOIN kind_json k USING(bucket_key)
    ORDER BY g.feature_count DESC,g.bucket_key
    LIMIT $19
)
SELECT feature_type,feature_id,kind,resource_id,name,geo_lat,geo_lng,marker_icon,marker_color,
    feature_count,kinds,expansion_zoom,
    CASE WHEN $8::BOOLEAN THEN COALESCE((
        SELECT jsonb_agg(jsonb_build_object('tag',tag,'count',count) ORDER BY tag)
        FROM facet_counts
    ),'[]'::JSONB) ELSE '[]'::JSONB END AS tag_facets
FROM features;

-- Every mappable resource that matches the Marketplace filters, for the map to
-- cluster on the client. $7 selects the mode: false returns points (bounds off,
-- ordered by kind and id so a stack keeps its first member, $18 is the ceiling
-- plus one); true returns the tag facets of the points inside the bounds.
--name: list-market-map-discovery
WITH raw AS MATERIALIZED (
    SELECT 'voucher'::TEXT AS kind,v.id::BIGINT AS id,v.address::TEXT AS resource_id,
        COALESCE(v.display_name,v.name,v.address)::TEXT AS name,
        v.geo_lat::FLOAT8 AS geo_lat,v.geo_lng::FLOAT8 AS geo_lng,
        v.marker_icon::TEXT AS marker_icon,v.marker_color::TEXT AS marker_color,
        COALESCE(vtags.tags,ARRAY[]::TEXT[]) AS tags,
        lower(concat_ws(' ',COALESCE(v.display_name,v.name),COALESCE(v.display_symbol,v.symbol),v.address,v.description,
            array_to_string(vtags.tags,' '),related.text)) AS search_text
    FROM vouchers v
    LEFT JOIN LATERAL (
        SELECT array_agg(tag ORDER BY tag) AS tags FROM (
            SELECT x.tag_value AS tag FROM voucher_tags x WHERE x.voucher_id=v.id
            UNION
            SELECT x.tag_value FROM offerings o2 JOIN offering_tags x ON x.offering_id=o2.id
            WHERE o2.voucher_id=v.id AND o2.available
        ) valueset
    ) vtags ON true
    LEFT JOIN LATERAL (
        SELECT string_agg(concat_ws(' ',o2.commodity_name,o2.description),' ') AS text
        FROM offerings o2 WHERE o2.voucher_id=v.id AND o2.available
    ) related ON true
    WHERE v.active AND v.listing_status = 'approved' AND v.geo_lat IS NOT NULL AND v.geo_lng IS NOT NULL
      AND (point(v.geo_lng,v.geo_lat) <@ box(
              point(CASE WHEN $8::BOOLEAN THEN $9::FLOAT8 ELSE -180::FLOAT8 END,CASE WHEN $8::BOOLEAN THEN $10::FLOAT8 ELSE -90::FLOAT8 END),
              point(CASE WHEN $8::BOOLEAN THEN $11::FLOAT8 ELSE 180::FLOAT8 END,CASE WHEN $8::BOOLEAN THEN $12::FLOAT8 ELSE 90::FLOAT8 END)) OR
          ($13::BOOLEAN AND point(v.geo_lng,v.geo_lat) <@ box(point($14::FLOAT8,$15::FLOAT8),point($16::FLOAT8,$17::FLOAT8))))
      AND (COALESCE(cardinality($5::BIGINT[]),0)=0 OR EXISTS (
          SELECT 1 FROM pool_tokens pt WHERE pt.voucher_id=v.id AND pt.is_allowed AND pt.pool_id=ANY($5::BIGINT[])
      )
          OR v.id=ANY($25::BIGINT[]))

    UNION ALL
    SELECT 'want',w.id::BIGINT,w.id::TEXT,w.name,w.geo_lat::FLOAT8,w.geo_lng::FLOAT8,
        w.marker_icon,w.marker_color,COALESCE(wtags.tags,ARRAY[]::TEXT[]),
        lower(concat_ws(' ',w.name,w.description,w.location_name,array_to_string(wtags.tags,' ')))
    FROM wants w
    JOIN users u ON u.id=w.owner_user_id
    LEFT JOIN LATERAL (
        SELECT array_agg(x.tag_value ORDER BY x.tag_value) AS tags FROM want_tags x WHERE x.want_id=w.id
    ) wtags ON true
    WHERE w.status='OPEN' AND w.listing_status = 'approved' AND NOT w.regional_retired AND NOT user_retiring(w.owner_user_id) AND w.starts_at<=CURRENT_TIMESTAMP
      AND (w.expires_at IS NULL OR w.expires_at>CURRENT_TIMESTAMP)
      AND (point(w.geo_lng,w.geo_lat) <@ box(
              point(CASE WHEN $8::BOOLEAN THEN $9::FLOAT8 ELSE -180::FLOAT8 END,CASE WHEN $8::BOOLEAN THEN $10::FLOAT8 ELSE -90::FLOAT8 END),
              point(CASE WHEN $8::BOOLEAN THEN $11::FLOAT8 ELSE 180::FLOAT8 END,CASE WHEN $8::BOOLEAN THEN $12::FLOAT8 ELSE 90::FLOAT8 END)) OR
          ($13::BOOLEAN AND point(w.geo_lng,w.geo_lat) <@ box(point($14::FLOAT8,$15::FLOAT8),point($16::FLOAT8,$17::FLOAT8))))
      AND (COALESCE(cardinality($5::BIGINT[]),0)=0 OR EXISTS (
          SELECT 1 FROM vouchers v
          JOIN pool_tokens pt ON pt.voucher_id=v.id AND pt.is_allowed
          WHERE v.active AND v.listing_status = 'approved' AND lower(v.owner_address)=lower(u.blockchain_address)
            AND pt.pool_id=ANY($5::BIGINT[])
      )
          OR EXISTS (SELECT 1 FROM vouchers held_v WHERE held_v.active AND held_v.listing_status = 'approved' AND lower(held_v.owner_address)=lower(u.blockchain_address) AND held_v.id=ANY($25::BIGINT[])))

    UNION ALL
    SELECT 'pool',p.id::BIGINT,p.address::TEXT,COALESCE(p.display_name,p.name,p.address),
        p.geo_lat::FLOAT8,p.geo_lng::FLOAT8,NULL::TEXT,NULL::TEXT,
        COALESCE(ptags.tags,ARRAY[]::TEXT[]),
        lower(concat_ws(' ',COALESCE(p.display_name,p.name),p.symbol,p.description,
            array_to_string(ptags.tags,' '),related.text))
    FROM pools p
    LEFT JOIN LATERAL (
        SELECT array_agg(x.tag_value ORDER BY x.tag_value) AS tags FROM pool_tags x WHERE x.pool_id=p.id
    ) ptags ON true
    LEFT JOIN LATERAL (
        SELECT string_agg(concat_ws(' ',COALESCE(v.display_name,v.name),COALESCE(v.display_symbol,v.symbol),v.address,o.commodity_name,o.description),' ') AS text
        FROM pool_tokens x JOIN vouchers v ON v.id=x.voucher_id AND v.active AND v.listing_status = 'approved'
        LEFT JOIN offerings o ON o.voucher_id=v.id AND o.available
        WHERE x.pool_id=p.id AND x.is_allowed
    ) related ON true
    WHERE (p.active AND p.listing_status = 'approved') AND p.geo_lat IS NOT NULL AND p.geo_lng IS NOT NULL
      AND (point(p.geo_lng,p.geo_lat) <@ box(
              point(CASE WHEN $8::BOOLEAN THEN $9::FLOAT8 ELSE -180::FLOAT8 END,CASE WHEN $8::BOOLEAN THEN $10::FLOAT8 ELSE -90::FLOAT8 END),
              point(CASE WHEN $8::BOOLEAN THEN $11::FLOAT8 ELSE 180::FLOAT8 END,CASE WHEN $8::BOOLEAN THEN $12::FLOAT8 ELSE 90::FLOAT8 END)) OR
          ($13::BOOLEAN AND point(p.geo_lng,p.geo_lat) <@ box(point($14::FLOAT8,$15::FLOAT8),point($16::FLOAT8,$17::FLOAT8))))
      AND (COALESCE(cardinality($5::BIGINT[]),0)=0 OR p.id=ANY($5::BIGINT[]))

    UNION ALL
    SELECT 'catalog',c.id::BIGINT,c.id::TEXT,c.name,c.geo_lat::FLOAT8,c.geo_lng::FLOAT8,
        NULL::TEXT,NULL::TEXT,COALESCE(ctags.tags,ARRAY[]::TEXT[]),
        lower(concat_ws(' ',c.name,c.description,c.location_name,array_to_string(ctags.tags,' ')))
    FROM catalogs c
    LEFT JOIN LATERAL (
        SELECT array_agg(x.tag_value ORDER BY x.tag_value) AS tags FROM catalog_tags x WHERE x.catalog_id=c.id
    ) ctags ON true
    WHERE c.geo_lat IS NOT NULL AND c.geo_lng IS NOT NULL AND c.listing_status = 'approved' AND NOT c.regional_retired AND NOT user_retiring(c.owner_user_id)
      AND (point(c.geo_lng,c.geo_lat) <@ box(
              point(CASE WHEN $8::BOOLEAN THEN $9::FLOAT8 ELSE -180::FLOAT8 END,CASE WHEN $8::BOOLEAN THEN $10::FLOAT8 ELSE -90::FLOAT8 END),
              point(CASE WHEN $8::BOOLEAN THEN $11::FLOAT8 ELSE 180::FLOAT8 END,CASE WHEN $8::BOOLEAN THEN $12::FLOAT8 ELSE 90::FLOAT8 END)) OR
          ($13::BOOLEAN AND point(c.geo_lng,c.geo_lat) <@ box(point($14::FLOAT8,$15::FLOAT8),point($16::FLOAT8,$17::FLOAT8))))
      AND (COALESCE(cardinality($5::BIGINT[]),0)=0 OR EXISTS (
        SELECT 1 FROM catalog_pools cp WHERE cp.catalog_id=c.id AND cp.pool_id=ANY($5::BIGINT[])
        UNION ALL
        SELECT 1 FROM catalog_vouchers cv JOIN vouchers related_v ON related_v.id=cv.voucher_id AND related_v.listing_status = 'approved' JOIN pool_tokens x ON x.voucher_id=cv.voucher_id AND x.is_allowed
        WHERE cv.catalog_id=c.id AND x.pool_id=ANY($5::BIGINT[])
      )
          OR EXISTS (SELECT 1 FROM catalog_vouchers held_cv
              JOIN vouchers held_v ON held_v.id=held_cv.voucher_id AND held_v.listing_status = 'approved' WHERE held_cv.catalog_id=c.id AND held_cv.voucher_id=ANY($25::BIGINT[])))

    UNION ALL
    SELECT 'post',r.id::BIGINT,r.id::TEXT,r.title,r.geo_lat::FLOAT8,r.geo_lng::FLOAT8,
        r.marker_icon,r.marker_color,COALESCE(rtags.tags,ARRAY[]::TEXT[]),
        lower(concat_ws(' ',r.title,r.description))
    FROM reports r
    LEFT JOIN LATERAL (
        SELECT array_agg(x.tag_value ORDER BY x.tag_value) AS tags FROM report_tags x WHERE x.report_id=r.id
    ) rtags ON true
    WHERE r.status='APPROVED' AND r.listing_status = 'approved' AND NOT r.regional_retired AND NOT account_retiring(r.author_address) AND r.geo_lat IS NOT NULL AND r.geo_lng IS NOT NULL
      AND (point(r.geo_lng,r.geo_lat) <@ box(
              point(CASE WHEN $8::BOOLEAN THEN $9::FLOAT8 ELSE -180::FLOAT8 END,CASE WHEN $8::BOOLEAN THEN $10::FLOAT8 ELSE -90::FLOAT8 END),
              point(CASE WHEN $8::BOOLEAN THEN $11::FLOAT8 ELSE 180::FLOAT8 END,CASE WHEN $8::BOOLEAN THEN $12::FLOAT8 ELSE 90::FLOAT8 END)) OR
          ($13::BOOLEAN AND point(r.geo_lng,r.geo_lat) <@ box(point($14::FLOAT8,$15::FLOAT8),point($16::FLOAT8,$17::FLOAT8))))
      AND (COALESCE(cardinality($5::BIGINT[]),0)=0 OR EXISTS (
          SELECT 1 FROM report_pools rp
          WHERE rp.report_id=r.id AND rp.pool_id=ANY($5::BIGINT[])
      ) OR EXISTS (
          SELECT 1 FROM report_vouchers rv
          JOIN vouchers credit_v ON credit_v.id=rv.voucher_id AND credit_v.active AND credit_v.listing_status = 'approved'
          JOIN pool_tokens credit_pt ON credit_pt.voucher_id=credit_v.id AND credit_pt.is_allowed
          WHERE rv.report_id=r.id AND credit_pt.pool_id=ANY($5::BIGINT[])
      )
          OR EXISTS (SELECT 1 FROM report_vouchers held_rv
              JOIN vouchers held_v ON held_v.id=held_rv.voucher_id AND held_v.listing_status = 'approved' WHERE held_rv.report_id=r.id AND held_rv.voucher_id=ANY($25::BIGINT[])))
      AND ($19::TIMESTAMPTZ IS NULL OR r.created_at >= $19)
      AND (COALESCE(cardinality($20::BIGINT[]),0)=0 OR CASE WHEN $21::BOOLEAN THEN (
          SELECT count(*) FROM report_vouchers selected_rv
          WHERE selected_rv.report_id=r.id AND selected_rv.voucher_id=ANY($20::BIGINT[])
      )=cardinality($20::BIGINT[]) ELSE EXISTS (
          SELECT 1 FROM report_vouchers selected_rv
          WHERE selected_rv.report_id=r.id AND selected_rv.voucher_id=ANY($20::BIGINT[])
      ) END)
      AND (COALESCE(cardinality($22::BIGINT[]),0)=0 OR CASE WHEN $23::BOOLEAN THEN (
          SELECT count(DISTINCT matched.pool_id) FROM (
              SELECT rp.pool_id FROM report_pools rp WHERE rp.report_id=r.id
              UNION
              SELECT pt.pool_id FROM report_vouchers rv
              JOIN vouchers related_v ON related_v.id=rv.voucher_id AND related_v.active AND related_v.listing_status = 'approved'
              JOIN pool_tokens pt ON pt.voucher_id=related_v.id AND pt.is_allowed
              WHERE rv.report_id=r.id
          ) matched WHERE matched.pool_id=ANY($22::BIGINT[])
      )=cardinality($22::BIGINT[]) ELSE EXISTS (
          SELECT 1 FROM (
              SELECT rp.pool_id FROM report_pools rp WHERE rp.report_id=r.id
              UNION
              SELECT pt.pool_id FROM report_vouchers rv
              JOIN vouchers related_v ON related_v.id=rv.voucher_id AND related_v.active AND related_v.listing_status = 'approved'
              JOIN pool_tokens pt ON pt.voucher_id=related_v.id AND pt.is_allowed
              WHERE rv.report_id=r.id
          ) matched WHERE matched.pool_id=ANY($22::BIGINT[])
      ) END)
      AND ($24::TEXT='' OR $24::TEXT='all'
          OR ($24::TEXT='future' AND (r.period_to IS NULL OR r.period_to>=CURRENT_TIMESTAMP))
          OR ($24::TEXT='past' AND r.period_to<CURRENT_TIMESTAMP))
), filtered AS MATERIALIZED (
    SELECT * FROM raw
    WHERE (COALESCE(cardinality($6::TEXT[]),0)=0 OR kind=ANY($6::TEXT[]))
      AND ($1='' OR CASE WHEN $2::BOOLEAN
            THEN search_text LIKE lower($1)||'%' ESCAPE '\'
            ELSE search_text LIKE '%'||lower($1)||'%' ESCAPE '\' END)
      AND (COALESCE(cardinality($3::TEXT[]),0)=0 OR (
          CASE WHEN $4::BOOLEAN THEN
              (SELECT count(DISTINCT tag) FROM unnest(tags) tag WHERE tag=ANY($3::TEXT[]))=cardinality($3::TEXT[])
          ELSE tags && $3::TEXT[] END
      ))
), points AS (
    SELECT kind,id,resource_id,COALESCE(name,'')::TEXT AS name,geo_lat,geo_lng,marker_icon,marker_color
    FROM filtered
    WHERE NOT $7::BOOLEAN
    ORDER BY kind,id
    LIMIT $18
), facet_counts AS (
    SELECT tag,count(DISTINCT kind||':'||id::TEXT)::BIGINT AS count
    FROM filtered CROSS JOIN LATERAL unnest(tags) tag
    WHERE $7::BOOLEAN
    GROUP BY tag
)
SELECT kind,id AS sort_id,resource_id,name,geo_lat,geo_lng,marker_icon,marker_color,
    NULL::TEXT AS tag,NULL::BIGINT AS tag_count
FROM points
UNION ALL
SELECT NULL::TEXT,NULL::BIGINT,NULL::TEXT,NULL::TEXT,NULL::FLOAT8,NULL::FLOAT8,NULL::TEXT,NULL::TEXT,
    tag,count
FROM facet_counts
ORDER BY kind,sort_id,tag;

--name: lock-quota-user
SELECT id FROM users WHERE id = $1 FOR UPDATE;

-- Lock quota owners before the voucher, in the same order as resource creation.
-- Deployment ownership and the current catalog owner can differ.
--name: lock-voucher-restore-users
SELECT u.id FROM users u
WHERE u.id IN (
    SELECT deployment.user_id
    FROM user_deployments deployment
    JOIN otx chain_tx ON chain_tx.tracking_id = deployment.tracking_id
    JOIN deployed_tokens token ON token.otx_id = chain_tx.id
    WHERE token.voucher_id = $1 AND deployment.resource_type = 'TOKEN'
    UNION
    SELECT owner.id FROM vouchers voucher
    JOIN users owner ON lower(owner.blockchain_address) = lower(voucher.owner_address)
    WHERE voucher.id = $1
)
ORDER BY u.id FOR UPDATE OF u;

--name: get-user-resource-usage
SELECT
    u.role,
    u.max_tokens,
    u.max_pools,
    u.max_catalogs,
    u.max_offers,
    u.max_wants,
    (
        SELECT count(*)
        FROM user_deployments deployment
        WHERE deployment.user_id = u.id
          AND deployment.resource_type = 'TOKEN'
          -- Count the request unless its voucher has been retired.
          -- Pending or unknown results still reserve a slot.
          AND NOT EXISTS (
              SELECT 1
              FROM otx chain_tx
              JOIN deployed_tokens token ON token.otx_id = chain_tx.id
              JOIN vouchers voucher ON voucher.id = token.voucher_id
              WHERE chain_tx.tracking_id = deployment.tracking_id
                AND NOT voucher.active
          )
          -- Release only when every recorded deployment attempt has failed on-chain.
          AND NOT EXISTS (
              SELECT 1
              FROM otx chain_tx
              JOIN deployed_tokens token ON token.otx_id = chain_tx.id
              WHERE chain_tx.tracking_id = deployment.tracking_id
              GROUP BY chain_tx.tracking_id
              HAVING bool_and(token.status = 'FAILED')
          )
    ) AS vouchers_used,
    (
        SELECT count(*)
        FROM user_deployments deployment
        WHERE deployment.user_id = u.id AND deployment.resource_type = 'POOL'
          AND NOT EXISTS (
              SELECT 1
              FROM otx chain_tx
              JOIN deployed_pools deployed ON deployed.otx_id = chain_tx.id
              JOIN pools catalog_pool ON catalog_pool.id = deployed.pool_id
              WHERE chain_tx.tracking_id = deployment.tracking_id
                AND NOT catalog_pool.active
          )
          AND NOT EXISTS (
              SELECT 1
              FROM otx chain_tx
              JOIN deployed_pools pool ON pool.otx_id = chain_tx.id
              WHERE chain_tx.tracking_id = deployment.tracking_id
              GROUP BY chain_tx.tracking_id
              HAVING bool_and(pool.status = 'FAILED')
          )
    ) AS pools_used,
    (
        SELECT count(*)
        FROM catalogs catalog
        WHERE catalog.owner_user_id = u.id AND NOT catalog.regional_retired
    ) AS catalogs_used,
    (
        SELECT count(*)
        FROM offerings offer
        JOIN vouchers voucher ON voucher.id = offer.voucher_id AND voucher.active
        WHERE lower(offer.seller_address) = lower(u.blockchain_address)
          AND offer.available
    ) AS offers_used,
    (
        SELECT count(*)
        FROM wants want
        WHERE want.owner_user_id = u.id AND NOT want.regional_retired
          AND want.status = 'OPEN'
          AND (want.expires_at IS NULL OR want.expires_at > CURRENT_TIMESTAMP)
    ) AS wants_used
FROM users u
WHERE u.id = $1;

-- Scoped offering usage is authorization-sensitive: an owner sees their own
-- voucher and an administrator may inspect any voucher they can manage. The count
-- belongs to the voucher, not to historical seller rows, so ownership transfer
-- immediately applies the new owner's per-voucher allowance.
--name: get-voucher-offering-quota
SELECT u.role,u.max_offers,count(offer.id)::BIGINT AS offers_used
FROM users u
JOIN vouchers voucher ON lower(voucher.address)=lower($2)
LEFT JOIN offerings offer ON offer.voucher_id=voucher.id AND offer.available
WHERE u.id=$1
  AND (u.role IN ('ADMIN','SUPERADMIN') OR lower(voucher.owner_address)=lower(u.blockchain_address)
    OR EXISTS (SELECT 1 FROM safe_signers ss WHERE ss.chain_id=voucher.chain_id
        AND ss.safe_address=lower(voucher.owner_address) AND ss.signer=lower(u.blockchain_address)))
GROUP BY u.id,voucher.id;

-- Creation has already locked and authorized the voucher. Keeping the count in
-- one named statement makes the per-voucher rule identical to the scoped usage
-- response while avoiding address parsing inside the transaction.
--name: get-voucher-offering-quota-by-id
SELECT u.role,u.max_offers,count(offer.id)::BIGINT AS offers_used
FROM users u
JOIN vouchers voucher ON voucher.id=$2
LEFT JOIN offerings offer ON offer.voucher_id=voucher.id AND offer.available
WHERE u.id=$1
  AND (u.role IN ('ADMIN','SUPERADMIN') OR lower(voucher.owner_address)=lower(u.blockchain_address)
    OR EXISTS (SELECT 1 FROM safe_signers ss WHERE ss.chain_id=voucher.chain_id
        AND ss.safe_address=lower(voucher.owner_address) AND ss.signer=lower(u.blockchain_address)))
GROUP BY u.id,voucher.id;

--name: count-admin-pool-vouchers
SELECT count(*) FROM pool_tokens pt
JOIN pools p ON p.id = pt.pool_id
WHERE lower(p.address) = lower($1) AND pt.is_allowed;

-- Messaging (migration 074, clc-app docs/MESSAGING.md). Every user-facing
-- statement takes the caller's users.id as $1 and filters on membership, so a
-- non-member reads nothing and gets the same 404 as a missing id. Admin
-- statements read and write only kind = 'helpdesk' rows.

--name: messaging-approved-user-by-address
SELECT id, blockchain_address, username, avatar_url
FROM users
WHERE lower(blockchain_address) = lower($1) AND status = 'APPROVED';

-- Blocks and reports still name a user whose account is no longer approved.
--name: messaging-user-by-address
SELECT id, blockchain_address, username, avatar_url
FROM users
WHERE lower(blockchain_address) = lower($1);

-- The caller-relative view of one conversation: peer, block flag, read marker,
-- unread count and last message. $1 caller, $2 conversation.
--name: messaging-get-conversation
SELECT c.id, c.kind, c.status, c.actor_id,
    CASE WHEN d.hidden THEN NULL ELSE c.intro END AS intro, c.last_message_at, c.created_at, c.updated_at,
    GREATEST(c.last_message_at, c.updated_at) AS sort_at,
    peer.id AS peer_id, peer.blockchain_address AS peer_address,
    peer.username AS peer_username, peer.avatar_url AS peer_avatar,
    (c.peer_id IS NOT NULL AND EXISTS (
        SELECT 1 FROM user_blocks b WHERE b.blocker_id = $1::INT AND b.blocked_id = c.peer_id)) AS blocked,
    EXISTS (SELECT 1 FROM conversation_deletions reset
        WHERE reset.conversation_id = c.id AND reset.user_id = c.actor_id
          AND reset.hidden) AS can_request_after_delete,
    r.last_read_message_id,
    (SELECT count(*) FROM messages m
        WHERE m.conversation_id = c.id AND m.sender_user_id <> $1::INT
          AND m.id > COALESCE(r.last_read_message_id, 0))::INT AS unread_count,
    lm.id AS last_message_id, lm.client_id AS last_message_client_id,
    lm.sender_user_id AS last_message_sender_id, lm.body AS last_message_body,
    lm.image_urls AS last_message_image_urls, lm.resource_context AS last_message_context,
    lm.created_at AS last_message_created_at
FROM (
    SELECT c.*, CASE WHEN c.kind = 'direct'
        THEN CASE WHEN c.user_a_id = $1::INT THEN c.user_b_id ELSE c.user_a_id END END AS peer_id
    FROM conversations c
    WHERE c.id = $2::BIGINT
      AND (c.user_a_id = $1::INT OR (c.kind = 'direct' AND c.user_b_id = $1::INT))
) c
LEFT JOIN users peer ON peer.id = c.peer_id
LEFT JOIN conversation_reads r ON r.conversation_id = c.id AND r.user_id = $1::INT
LEFT JOIN conversation_deletions d ON d.conversation_id = c.id AND d.user_id = $1::INT
LEFT JOIN LATERAL (
    SELECT m.id, m.client_id, m.sender_user_id, m.body, m.image_urls, m.resource_context, m.created_at
    FROM messages m WHERE m.conversation_id = c.id AND m.id > COALESCE(d.cleared_through_message_id, 0) ORDER BY m.id DESC LIMIT 1
) lm ON true;

-- Find one direct conversation using the wallet and unique pair indexes.
-- As in the ordinary list, a pending request from someone the caller blocked is left out.
--name: messaging-direct-conversation-id-by-peer
SELECT c.id
FROM users peer
JOIN conversations c ON c.kind = 'direct'
    AND c.user_a_id = LEAST($1::INT, peer.id)
    AND c.user_b_id = GREATEST($1::INT, peer.id)
WHERE lower(peer.blockchain_address) = lower($2)
  AND peer.id <> $1::INT
  AND NOT (c.status = 'pending' AND c.actor_id <> $1::INT
      AND EXISTS (SELECT 1 FROM user_blocks b WHERE b.blocker_id = $1::INT AND b.blocked_id = c.actor_id));

-- The caller's conversations, newest activity first. Activity is the later of
-- the last message and the last status change (GREATEST skips a NULL), so a
-- fresh request to reopen an old conversation sorts by the request. $2 is the
-- kind or '' for both; $3/$4 the keyset of the previous page's last row, NULL
-- for the first.
-- A pending request from someone the caller blocked is left out.
--name: messaging-list-conversations
WITH mine AS (
    -- One branch per partial index; a user is never both a and b of one row.
    SELECT c.*, c.user_b_id AS peer_id FROM conversations c
    WHERE c.kind = 'direct' AND c.user_a_id = $1::INT
    UNION ALL
    SELECT c.*, c.user_a_id AS peer_id FROM conversations c
    WHERE c.kind = 'direct' AND c.user_b_id = $1::INT
    UNION ALL
    SELECT c.*, NULL::INT AS peer_id FROM conversations c
    WHERE c.kind = 'helpdesk' AND c.user_a_id = $1::INT
)
SELECT c.id, c.kind, c.status, c.actor_id,
    CASE WHEN d.hidden THEN NULL ELSE c.intro END AS intro, c.last_message_at, c.created_at, c.updated_at,
    GREATEST(c.last_message_at, c.updated_at) AS sort_at,
    peer.id AS peer_id, peer.blockchain_address AS peer_address,
    peer.username AS peer_username, peer.avatar_url AS peer_avatar,
    (c.peer_id IS NOT NULL AND EXISTS (
        SELECT 1 FROM user_blocks b WHERE b.blocker_id = $1::INT AND b.blocked_id = c.peer_id)) AS blocked,
    EXISTS (SELECT 1 FROM conversation_deletions reset
        WHERE reset.conversation_id = c.id AND reset.user_id = c.actor_id
          AND reset.hidden) AS can_request_after_delete,
    r.last_read_message_id,
    (SELECT count(*) FROM messages m
        WHERE m.conversation_id = c.id AND m.sender_user_id <> $1::INT
          AND m.id > COALESCE(r.last_read_message_id, 0))::INT AS unread_count,
    lm.id AS last_message_id, lm.client_id AS last_message_client_id,
    lm.sender_user_id AS last_message_sender_id, lm.body AS last_message_body,
    lm.image_urls AS last_message_image_urls, lm.resource_context AS last_message_context,
    lm.created_at AS last_message_created_at
FROM (
    -- Page first, then join: peer, marker and last message for at most $5 rows.
    SELECT * FROM mine c
    WHERE ($2::TEXT = '' OR c.kind = $2::TEXT)
      AND NOT EXISTS (SELECT 1 FROM conversation_deletions d
          WHERE d.conversation_id = c.id AND d.user_id = $1::INT AND d.hidden)
      AND NOT (c.status = 'pending' AND c.actor_id <> $1::INT
          AND EXISTS (SELECT 1 FROM user_blocks b WHERE b.blocker_id = $1::INT AND b.blocked_id = c.actor_id))
      AND ($3::TIMESTAMPTZ IS NULL
          OR (GREATEST(c.last_message_at, c.updated_at), c.id) < ($3::TIMESTAMPTZ, $4::BIGINT))
    ORDER BY GREATEST(c.last_message_at, c.updated_at) DESC, c.id DESC
    LIMIT $5::INT
) c
LEFT JOIN users peer ON peer.id = c.peer_id
LEFT JOIN conversation_reads r ON r.conversation_id = c.id AND r.user_id = $1::INT
LEFT JOIN conversation_deletions d ON d.conversation_id = c.id AND d.user_id = $1::INT
LEFT JOIN LATERAL (
    SELECT m.id, m.client_id, m.sender_user_id, m.body, m.image_urls, m.resource_context, m.created_at
    FROM messages m WHERE m.conversation_id = c.id AND m.id > COALESCE(d.cleared_through_message_id, 0) ORDER BY m.id DESC LIMIT 1
) lm ON true
ORDER BY GREATEST(c.last_message_at, c.updated_at) DESC, c.id DESC;

-- Unread counts for the Activity badge. A message is unread when someone other
-- than the caller sent it and its id is above the caller's marker; no marker
-- means every such message counts. Conversations with someone the caller
-- blocked are left out of direct and requests.
--name: messaging-unread-counts
WITH mine AS (
    -- One branch per partial index; a user is never both a and b of one row.
    SELECT c.*, c.user_b_id AS peer_id FROM conversations c
    WHERE c.kind = 'direct' AND c.user_a_id = $1::INT
    UNION ALL
    SELECT c.*, c.user_a_id AS peer_id FROM conversations c
    WHERE c.kind = 'direct' AND c.user_b_id = $1::INT
    UNION ALL
    SELECT c.*, NULL::INT AS peer_id FROM conversations c
    WHERE c.kind = 'helpdesk' AND c.user_a_id = $1::INT
), visible AS (
    SELECT mine.id, mine.kind, mine.status, mine.actor_id
    FROM mine
    WHERE (mine.peer_id IS NULL OR NOT EXISTS (
        SELECT 1 FROM user_blocks b WHERE b.blocker_id = $1::INT AND b.blocked_id = mine.peer_id))
      AND NOT EXISTS (SELECT 1 FROM conversation_deletions d
          WHERE d.conversation_id = mine.id AND d.user_id = $1::INT AND d.hidden)
), unread AS (
    -- A request waiting on the caller counts once, under requests: its intro
    -- message is not also a direct unread.
    SELECT visible.kind, count(*)::INT AS n
    FROM visible
    JOIN messages m ON m.conversation_id = visible.id
    LEFT JOIN conversation_reads r ON r.conversation_id = visible.id AND r.user_id = $1::INT
    WHERE m.sender_user_id <> $1::INT AND m.id > COALESCE(r.last_read_message_id, 0)
      AND NOT (visible.kind = 'direct' AND visible.status = 'pending' AND visible.actor_id <> $1::INT)
    GROUP BY visible.kind
)
SELECT
    COALESCE((SELECT n FROM unread WHERE kind = 'direct'), 0) AS direct,
    (SELECT count(*) FROM visible
        WHERE kind = 'direct' AND status = 'pending' AND actor_id <> $1::INT)::INT AS requests,
    COALESCE((SELECT n FROM unread WHERE kind = 'helpdesk'), 0) AS helpdesk,
    (SELECT count(*) FROM deliverable_post_contact_requests WHERE author_id = $1::INT)::INT AS post_requests;

-- Membership in one query: the row, its members' addresses, and nothing for a
-- non-member. $1 caller, $2 conversation.
--name: messaging-member-conversation
SELECT c.id, c.kind, c.status, c.actor_id,
    c.user_a_id, ua.blockchain_address AS user_a_address,
    c.user_b_id, ub.blockchain_address AS user_b_address
FROM conversations c
JOIN users ua ON ua.id = c.user_a_id
LEFT JOIN users ub ON ub.id = c.user_b_id
WHERE c.id = $2::BIGINT
  AND (c.user_a_id = $1::INT OR (c.kind = 'direct' AND c.user_b_id = $1::INT));

-- The same, holding the row lock that serializes every write to the
-- conversation: sends, status changes, blocks and helpdesk posts.
--name: messaging-lock-member-conversation
SELECT c.id, c.kind, c.status, c.actor_id,
    c.user_a_id, ua.blockchain_address AS user_a_address,
    c.user_b_id, ub.blockchain_address AS user_b_address
FROM conversations c
JOIN users ua ON ua.id = c.user_a_id
LEFT JOIN users ub ON ub.id = c.user_b_id
WHERE c.id = $2::BIGINT
  AND (c.user_a_id = $1::INT OR (c.kind = 'direct' AND c.user_b_id = $1::INT))
FOR UPDATE OF c;

-- The direct conversation of a pair, locked. $1 < $2.
-- Serializes everything that decides between a pair: a request and a block
-- or unblock. A block has no row to lock when the pair has never talked, so
-- the row lock alone lets a first request and a block each miss the other.
-- Transaction-scoped; $1 < $2.
--name: messaging-lock-pair
SELECT pg_advisory_xact_lock(hashtextextended('messaging-pair:' || $1::INT || ':' || $2::INT, 0));

--name: messaging-lock-direct-pair
SELECT c.id, c.kind, c.status, c.actor_id,
    c.user_a_id, ua.blockchain_address AS user_a_address,
    c.user_b_id, ub.blockchain_address AS user_b_address
FROM conversations c
JOIN users ua ON ua.id = c.user_a_id
LEFT JOIN users ub ON ub.id = c.user_b_id
WHERE c.kind = 'direct' AND c.user_a_id = $1::INT AND c.user_b_id = $2::INT
FOR UPDATE OF c;

-- A helpdesk row for the admin routes, which never touch direct rows.
--name: messaging-admin-helpdesk-conversation
SELECT c.id, c.kind, c.status, c.actor_id,
    c.user_a_id, ua.blockchain_address AS user_a_address,
    c.user_b_id, NULL::TEXT AS user_b_address
FROM conversations c
JOIN users ua ON ua.id = c.user_a_id
WHERE c.id = $1::BIGINT AND c.kind = 'helpdesk';

--name: messaging-admin-lock-helpdesk-conversation
SELECT c.id, c.kind, c.status, c.actor_id,
    c.user_a_id, ua.blockchain_address AS user_a_address,
    c.user_b_id, NULL::TEXT AS user_b_address
FROM conversations c
JOIN users ua ON ua.id = c.user_a_id
WHERE c.id = $1::BIGINT AND c.kind = 'helpdesk'
FOR UPDATE OF c;

-- $1 < $2. ON CONFLICT covers a concurrent first request for the same pair;
-- the caller then locks the row the other request committed.
--name: messaging-insert-direct-conversation
INSERT INTO conversations (kind, user_a_id, user_b_id, status, actor_id, intro)
VALUES ('direct', $1::INT, $2::INT, 'pending', $3::INT, $4)
ON CONFLICT (user_a_id, user_b_id) WHERE kind = 'direct' DO NOTHING
RETURNING id;

-- The member who declined or revoked may reopen. Once that member deletes
-- their copy, either member may make a fresh request. A deletion by the other
-- member never overrides a decline or revocation. Consent always returns to
-- pending.
--name: messaging-rerequest-direct-conversation
WITH reopened AS (
    UPDATE conversations c
    SET status = 'pending', actor_id = $2::INT, intro = $3, updated_at = clock_timestamp()
    WHERE c.id = $1::BIGINT AND c.kind = 'direct' AND c.status IN ('declined', 'revoked')
      AND $2::INT IN (c.user_a_id, c.user_b_id)
      AND (c.actor_id = $2::INT OR EXISTS (
          SELECT 1 FROM conversation_deletions d
          WHERE d.conversation_id = c.id AND d.user_id = c.actor_id AND d.hidden))
    RETURNING c.id
), visible AS (
    UPDATE conversation_deletions SET hidden = false
    WHERE conversation_id IN (SELECT id FROM reopened)
)
SELECT id FROM reopened;

-- Accept or decline. One guarded UPDATE, so a concurrent accept and revoke
-- cannot both apply. $3 is 'accepted' or 'declined'.
--name: messaging-respond-direct-request
UPDATE conversations
SET status = $3::TEXT, actor_id = $2::INT, updated_at = clock_timestamp()
WHERE id = $1::BIGINT AND kind = 'direct' AND status = 'pending'
  AND $2::INT IN (user_a_id, user_b_id) AND actor_id <> $2::INT
RETURNING id;

--name: messaging-revoke-direct-conversation
UPDATE conversations
SET status = 'revoked', actor_id = $2::INT, updated_at = clock_timestamp()
WHERE id = $1::BIGINT AND kind = 'direct' AND status = 'accepted'
  AND $2::INT IN (user_a_id, user_b_id)
RETURNING id;

-- The conversation row is already locked by the authorized member. Deleting
-- a pending or accepted conversation closes it for both members. A declined
-- or revoked conversation keeps the member who closed it, so the other member
-- cannot delete their copy to get around a decline.
--name: messaging-delete-conversation
WITH hidden AS (
    INSERT INTO conversation_deletions (conversation_id, user_id, cleared_through_message_id)
    SELECT $1::BIGINT, $2::INT, COALESCE(max(m.id), 0) FROM messages m WHERE m.conversation_id = $1::BIGINT
    ON CONFLICT (conversation_id, user_id) DO UPDATE
    SET cleared_through_message_id = GREATEST(conversation_deletions.cleared_through_message_id, EXCLUDED.cleared_through_message_id),
        cleared_at = clock_timestamp(), hidden = true
    RETURNING cleared_through_message_id
)
UPDATE conversations SET
    status = CASE WHEN status IN ('pending', 'accepted') THEN 'revoked' ELSE status END,
    actor_id = CASE WHEN status IN ('pending', 'accepted') THEN $2::INT ELSE actor_id END,
    updated_at = clock_timestamp()
WHERE id = $1::BIGINT AND kind = 'direct'
RETURNING (SELECT cleared_through_message_id FROM hidden);

--name: messaging-cleared-through
SELECT COALESCE((SELECT cleared_through_message_id FROM conversation_deletions
    WHERE conversation_id = $1::BIGINT AND user_id = $2::INT), 0)::BIGINT;

--name: messaging-blocked-either-way
SELECT EXISTS (
    SELECT 1 FROM user_blocks
    WHERE (blocker_id = $1::INT AND blocked_id = $2::INT)
       OR (blocker_id = $2::INT AND blocked_id = $1::INT)
);

--name: messaging-blocks
SELECT EXISTS (SELECT 1 FROM user_blocks WHERE blocker_id = $1::INT AND blocked_id = $2::INT);

--name: messaging-message-by-client-id
SELECT m.id, m.conversation_id, m.sender_user_id, u.blockchain_address AS sender_address,
    m.client_id, m.body, m.image_urls, m.resource_context, m.created_at
FROM messages m
JOIN users u ON u.id = m.sender_user_id
WHERE m.sender_user_id = $1::INT AND m.client_id = $2::UUID;

-- Runs under the conversation's row lock, so ids increase in commit order
-- within a conversation, and so does created_at: it is the time the lock was
-- held, not the transaction's start, and never earlier than the message before.
--name: messaging-insert-message
INSERT INTO messages (conversation_id, sender_user_id, client_id, body, image_urls, resource_context, created_at)
VALUES ($1::BIGINT, $2::INT, $3::UUID, $4, $5::TEXT[], $6::JSONB, GREATEST(clock_timestamp(),
    (SELECT c.last_message_at FROM conversations c WHERE c.id = $1::BIGINT)))
ON CONFLICT (sender_user_id, client_id) DO NOTHING
RETURNING id, conversation_id, sender_user_id, client_id, body, image_urls, resource_context, created_at;

-- Never moves backwards.
--name: messaging-touch-conversation
UPDATE conversations
SET last_message_at = GREATEST(last_message_at, $2::TIMESTAMPTZ)
WHERE id = $1::BIGINT;

-- A user posting to a resolved helpdesk conversation reopens it.
--name: messaging-reopen-helpdesk
UPDATE conversations
SET status = 'open', actor_id = $2::INT, updated_at = clock_timestamp()
WHERE id = $1::BIGINT AND kind = 'helpdesk' AND status = 'resolved'
RETURNING id;

-- Pages are per conversation: the newest $3 below $2, or the oldest $3 above it.
--name: messaging-messages-before
SELECT m.id, m.conversation_id, m.sender_user_id, u.blockchain_address AS sender_address,
    m.client_id, m.body, m.image_urls, m.resource_context, m.created_at
FROM messages m
JOIN users u ON u.id = m.sender_user_id
WHERE m.conversation_id = $1::BIGINT AND m.id > $4::BIGINT AND m.id < $2::BIGINT
ORDER BY m.id DESC
LIMIT $3::INT;

--name: messaging-messages-after
SELECT m.id, m.conversation_id, m.sender_user_id, u.blockchain_address AS sender_address,
    m.client_id, m.body, m.image_urls, m.resource_context, m.created_at
FROM messages m
JOIN users u ON u.id = m.sender_user_id
WHERE m.conversation_id = $1::BIGINT AND m.id > $4::BIGINT AND m.id > $2::BIGINT
ORDER BY m.id ASC
LIMIT $3::INT;

-- A public resource that may be attached to a direct message. The result also
-- carries its current owner so the API can prove the selected recipient is an
-- EOA owner or projected Safe signer. $1 kind, $2 id/address, $3 chain.
--name: messaging-resource-by-id
SELECT * FROM (
    SELECT 'pool'::TEXT AS kind, p.address AS resource_id,
        COALESCE(NULLIF(p.display_name, ''), p.name, p.symbol, p.address) AS resource_name,
        p.owner_address
    FROM pools p
    WHERE $1::TEXT = 'pool' AND p.chain_id = $3::BIGINT AND (p.active AND p.listing_status = 'approved')
      AND lower(p.address) = lower($2::TEXT)
    UNION ALL
    SELECT 'voucher'::TEXT, v.address,
        COALESCE(NULLIF(v.display_name, ''), v.name, v.display_symbol, v.address), v.owner_address
    FROM vouchers v
    WHERE $1::TEXT = 'voucher' AND v.chain_id = $3::BIGINT AND v.active AND v.listing_status = 'approved'
      AND lower(v.address) = lower($2::TEXT)
    UNION ALL
    SELECT 'want'::TEXT, w.id::TEXT, w.name, u.blockchain_address
    FROM wants w JOIN users u ON u.id = w.owner_user_id
    WHERE $1::TEXT = 'want' AND w.status = 'OPEN' AND w.listing_status = 'approved' AND NOT w.regional_retired AND w.id::TEXT = $2::TEXT
      AND NOT user_retiring(w.owner_user_id)
    UNION ALL
    SELECT 'catalog'::TEXT, c.id::TEXT, c.name, u.blockchain_address
    FROM catalogs c JOIN users u ON u.id = c.owner_user_id
    WHERE $1::TEXT = 'catalog' AND c.id::TEXT = $2::TEXT
      AND c.listing_status = 'approved' AND NOT c.regional_retired AND NOT user_retiring(c.owner_user_id)
) resource
WHERE owner_address IS NOT NULL
LIMIT 1;

--name: messaging-voucher-by-address
SELECT v.address, COALESCE(NULLIF(v.display_name, ''), v.name, v.display_symbol, v.address) AS name,
    COALESCE(v.symbol, '') AS symbol, v.display_symbol
FROM vouchers v
WHERE v.chain_id = $1::BIGINT AND v.active AND v.listing_status = 'approved' AND lower(v.address) = lower($2::TEXT);

--name: post-contact-target
SELECT p.title, author.id AS author_id
FROM reports p
LEFT JOIN users author ON lower(author.blockchain_address) = lower(p.author_address)
    AND author.status = 'APPROVED' AND NOT user_retiring(author.id)
WHERE p.id = $1::INT AND p.status = 'APPROVED' AND p.listing_status = 'approved' AND NOT p.regional_retired AND NOT account_retiring(p.author_address);

--name: post-contact-for-requester
SELECT r.id::TEXT AS id, r.post_id, r.post_title, r.requester_id, r.author_id,
    r.status, CASE WHEN EXISTS (SELECT 1 FROM conversation_deletions d
        WHERE d.conversation_id = r.conversation_id AND d.user_id = $1::INT
          AND r.created_at <= d.cleared_at) THEN NULL ELSE r.intro END AS intro,
    r.conversation_id, r.created_at
FROM post_contact_requests r
WHERE r.requester_id = $1::INT AND r.post_id = $2::INT;

--name: post-contact-insert
INSERT INTO post_contact_requests (id, requester_id, post_id, post_title, intro)
VALUES ($1::UUID, $2::INT, $3::INT, $4::TEXT, $5::TEXT)
ON CONFLICT (requester_id, post_id) DO NOTHING
RETURNING id::TEXT AS id, post_id, post_title, requester_id, author_id,
    status, intro, conversation_id, created_at;

--name: post-contact-assign-author
UPDATE post_contact_requests SET author_id = $2::INT WHERE id = $1::UUID;

--name: post-contact-list
SELECT r.id::TEXT AS id, r.post_id, r.post_title, r.requester_id, r.author_id,
    r.status, r.intro, r.conversation_id, r.created_at,
    requester.blockchain_address AS requester_address, requester.username AS requester_username,
    requester.avatar_url AS requester_avatar
FROM post_contact_requests r
LEFT JOIN users requester ON requester.id = r.requester_id AND r.author_id = $1::INT
WHERE (r.requester_id = $1::INT OR (r.author_id = $1::INT AND (
    r.status <> 'pending' OR EXISTS (SELECT 1 FROM deliverable_post_contact_requests d WHERE d.id = r.id)
)))
  AND NOT EXISTS (SELECT 1 FROM conversation_deletions d
      WHERE d.conversation_id = r.conversation_id AND d.user_id = $1::INT AND r.created_at <= d.cleared_at)
  AND ($2::UUID IS NULL OR (r.created_at, r.id) < (
    SELECT cursor_row.created_at, cursor_row.id FROM post_contact_requests cursor_row
    WHERE cursor_row.id = $2::UUID AND $1::INT IN (cursor_row.requester_id, cursor_row.author_id)
))
ORDER BY r.created_at DESC, r.id DESC
LIMIT $3::INT;

--name: post-contact-lock-author
SELECT r.id::TEXT AS id, r.post_id, r.post_title, r.requester_id, r.author_id,
    r.status, r.intro, r.conversation_id, r.created_at,
    requester.blockchain_address AS requester_address, requester.username AS requester_username,
    requester.avatar_url AS requester_avatar
FROM post_contact_requests r
JOIN users requester ON requester.id = r.requester_id
WHERE r.id = $1::UUID AND r.author_id = $2::INT
FOR UPDATE OF r;

-- Hold the Post stable while finalizing a request. Block mutations take the
-- same pair lock as the caller already holds before checking deliverability.
--name: post-contact-lock-deliverable
SELECT p.id
FROM post_contact_requests r
JOIN reports p ON p.id = r.post_id
JOIN users author ON author.id = r.author_id
JOIN users requester ON requester.id = r.requester_id
WHERE r.id = $1::UUID
  AND r.status = 'pending' AND p.status = 'APPROVED' AND p.listing_status = 'approved' AND NOT p.regional_retired
  AND lower(p.author_address) = lower(author.blockchain_address)
  AND author.status = 'APPROVED' AND requester.status = 'APPROVED'
  AND NOT user_retiring(author.id) AND NOT user_retiring(requester.id)
  AND NOT EXISTS (
      SELECT 1 FROM user_blocks b
      WHERE (b.blocker_id = r.requester_id AND b.blocked_id = r.author_id)
         OR (b.blocker_id = r.author_id AND b.blocked_id = r.requester_id)
  )
FOR SHARE OF p, author, requester;

-- Check under the direct conversation row lock: an old request cannot restore
-- consent withdrawn by its requester through conversation deletion.
--name: post-contact-consent-current
SELECT NOT EXISTS (
    SELECT 1 FROM conversation_deletions d
    WHERE d.conversation_id = $1::BIGINT AND d.user_id = $2::INT
      AND d.cleared_at >= $3::TIMESTAMPTZ
);

--name: post-contact-set-status
UPDATE post_contact_requests SET status = $2::TEXT, conversation_id = $3::BIGINT
WHERE id = $1::UUID AND status = 'pending';

-- The read marker only moves forward, and only to a message of that
-- conversation. Returns a row only when the marker moved; the caller tells a
-- foreign or missing id from an older one with messaging-message-in-conversation.
-- $1 conversation, $2 caller, $3 message.
--name: messaging-advance-read-marker
INSERT INTO conversation_reads (conversation_id, user_id, last_read_message_id)
SELECT m.conversation_id, $2::INT, m.id
FROM messages m
WHERE m.id = $3::BIGINT AND m.conversation_id = $1::BIGINT
ON CONFLICT (conversation_id, user_id) DO UPDATE
SET last_read_message_id = GREATEST(
    conversation_reads.last_read_message_id, EXCLUDED.last_read_message_id)
WHERE conversation_reads.last_read_message_id < EXCLUDED.last_read_message_id
RETURNING last_read_message_id;

--name: messaging-message-in-conversation
SELECT EXISTS (SELECT 1 FROM messages WHERE id = $2::BIGINT AND conversation_id = $1::BIGINT);

--name: messaging-insert-helpdesk
INSERT INTO conversations (kind, user_a_id, status, actor_id)
VALUES ('helpdesk', $1::INT, 'open', $1::INT)
ON CONFLICT (user_a_id) WHERE kind = 'helpdesk' DO NOTHING
RETURNING id;

--name: messaging-helpdesk-id
SELECT id FROM conversations WHERE kind = 'helpdesk' AND user_a_id = $1::INT;

--name: messaging-list-blocks
SELECT u.blockchain_address, u.username, u.avatar_url, b.created_at
FROM user_blocks b
JOIN users u ON u.id = b.blocked_id
WHERE b.blocker_id = $1::INT
ORDER BY b.created_at DESC, b.blocked_id DESC;

--name: messaging-insert-block
INSERT INTO user_blocks (blocker_id, blocked_id)
VALUES ($1::INT, $2::INT)
ON CONFLICT (blocker_id, blocked_id) DO NOTHING;

--name: messaging-delete-block
DELETE FROM user_blocks WHERE blocker_id = $1::INT AND blocked_id = $2::INT;

-- The daily request quota, counted in the request's own transaction so a
-- failed request rolls its increment back. No row means the quota is spent.
--name: messaging-consume-request-quota
INSERT INTO messaging_request_quota (user_id, day, used)
VALUES ($1::INT, (CURRENT_TIMESTAMP AT TIME ZONE 'UTC')::date, 1)
ON CONFLICT (user_id, day) DO UPDATE
SET used = messaging_request_quota.used + 1
WHERE messaging_request_quota.used < $2::INT
RETURNING used;

-- A report may attach a message only from a conversation the reporter belongs
-- to, and only one the reported user sent. $1 message, $2 reported, $3 reporter.
--name: messaging-reportable-message
SELECT EXISTS (
    SELECT 1
    FROM messages m
    JOIN conversations c ON c.id = m.conversation_id
    WHERE m.id = $1::BIGINT AND m.sender_user_id = $2::INT
      AND (c.user_a_id = $3::INT OR (c.kind = 'direct' AND c.user_b_id = $3::INT))
);

--name: messaging-insert-abuse-report
INSERT INTO abuse_reports (reporter_id, reported_user_id, message_id, comment)
VALUES ($1::INT, $2::INT, $3::BIGINT, $4)
RETURNING id;

-- Admin helpdesk queue. $1 status or '' for both; $2/$3 the previous page's
-- last keyset, NULL for the first.
--name: messaging-admin-list-helpdesk
SELECT c.id, c.status, c.last_message_at, c.created_at, c.updated_at,
    GREATEST(c.last_message_at, c.updated_at) AS sort_at,
    c.user_a_id AS user_id, u.blockchain_address AS user_address,
    u.username AS user_username, u.avatar_url AS user_avatar,
    lm.id AS last_message_id, lm.client_id AS last_message_client_id,
    lm.sender_user_id AS last_message_sender_id, su.blockchain_address AS last_message_sender_address,
    lm.body AS last_message_body, lm.image_urls AS last_message_image_urls,
    lm.created_at AS last_message_created_at
FROM conversations c
JOIN users u ON u.id = c.user_a_id
LEFT JOIN LATERAL (
    SELECT m.id, m.client_id, m.sender_user_id, m.body, m.image_urls, m.created_at
    FROM messages m WHERE m.conversation_id = c.id ORDER BY m.id DESC LIMIT 1
) lm ON true
LEFT JOIN users su ON su.id = lm.sender_user_id
WHERE c.kind = 'helpdesk'
  AND ($1::TEXT = '' OR c.status = $1::TEXT)
  AND ($2::TIMESTAMPTZ IS NULL
      OR (GREATEST(c.last_message_at, c.updated_at), c.id) < ($2::TIMESTAMPTZ, $3::BIGINT))
ORDER BY GREATEST(c.last_message_at, c.updated_at) DESC, c.id DESC
LIMIT $4::INT;

-- The admin sidebar counters: open helpdesk conversations whose newest
-- message is the user's (the queue's needsReply), and open abuse reports.
--name: messaging-admin-counts
SELECT
    (SELECT count(*) FROM conversations c
        WHERE c.kind = 'helpdesk' AND c.status = 'open'
          AND (SELECT m.sender_user_id FROM messages m
              WHERE m.conversation_id = c.id ORDER BY m.id DESC LIMIT 1) = c.user_a_id)::INT AS helpdesk_needs_reply,
    (SELECT count(*) FROM abuse_reports WHERE status = 'open')::INT AS abuse_reports_open;

--name: messaging-admin-get-helpdesk
SELECT c.id, c.status, c.last_message_at, c.created_at, c.updated_at,
    GREATEST(c.last_message_at, c.updated_at) AS sort_at,
    c.user_a_id AS user_id, u.blockchain_address AS user_address,
    u.username AS user_username, u.avatar_url AS user_avatar,
    lm.id AS last_message_id, lm.client_id AS last_message_client_id,
    lm.sender_user_id AS last_message_sender_id, su.blockchain_address AS last_message_sender_address,
    lm.body AS last_message_body, lm.image_urls AS last_message_image_urls,
    lm.created_at AS last_message_created_at
FROM conversations c
JOIN users u ON u.id = c.user_a_id
LEFT JOIN LATERAL (
    SELECT m.id, m.client_id, m.sender_user_id, m.body, m.image_urls, m.created_at
    FROM messages m WHERE m.conversation_id = c.id ORDER BY m.id DESC LIMIT 1
) lm ON true
LEFT JOIN users su ON su.id = lm.sender_user_id
WHERE c.kind = 'helpdesk' AND c.id = $1::BIGINT;

-- An admin marks a helpdesk conversation open or resolved. Matches no row when
-- it is already in that state.
--name: messaging-admin-set-helpdesk-status
UPDATE conversations
SET status = $2::TEXT, actor_id = $3::INT, updated_at = clock_timestamp()
WHERE id = $1::BIGINT AND kind = 'helpdesk' AND status <> $2::TEXT
RETURNING id;

-- Admin report queue. The attached message is the only message content an
-- admin can read outside helpdesk.
--name: messaging-admin-list-abuse-reports
SELECT ar.id, ar.status, ar.comment, ar.resolved_at, ar.created_at,
    rp.blockchain_address AS reporter_address, rp.username AS reporter_username, rp.avatar_url AS reporter_avatar,
    rd.blockchain_address AS reported_address, rd.username AS reported_username, rd.avatar_url AS reported_avatar,
    m.id AS message_id, m.body AS message_body, m.image_urls AS message_image_urls,
    m.created_at AS message_created_at,
    rb.blockchain_address AS resolved_by_address
FROM abuse_reports ar
JOIN users rp ON rp.id = ar.reporter_id
JOIN users rd ON rd.id = ar.reported_user_id
LEFT JOIN messages m ON m.id = ar.message_id
LEFT JOIN users rb ON rb.id = ar.resolved_by
WHERE ($1::TEXT = '' OR ar.status = $1::TEXT)
  AND ($2::TIMESTAMPTZ IS NULL OR (ar.created_at, ar.id) < ($2::TIMESTAMPTZ, $3::BIGINT))
ORDER BY ar.created_at DESC, ar.id DESC
LIMIT $4::INT;

--name: messaging-admin-get-abuse-report
SELECT ar.id, ar.status, ar.comment, ar.resolved_at, ar.created_at,
    rp.blockchain_address AS reporter_address, rp.username AS reporter_username, rp.avatar_url AS reporter_avatar,
    rd.blockchain_address AS reported_address, rd.username AS reported_username, rd.avatar_url AS reported_avatar,
    m.id AS message_id, m.body AS message_body, m.image_urls AS message_image_urls,
    m.created_at AS message_created_at,
    rb.blockchain_address AS resolved_by_address
FROM abuse_reports ar
JOIN users rp ON rp.id = ar.reporter_id
JOIN users rd ON rd.id = ar.reported_user_id
LEFT JOIN messages m ON m.id = ar.message_id
LEFT JOIN users rb ON rb.id = ar.resolved_by
WHERE ar.id = $1::BIGINT;

-- $2 is 'dismissed' or 'actioned'. Matches no row once a report is decided.
--name: messaging-admin-resolve-abuse-report
UPDATE abuse_reports
SET status = $2::TEXT, resolved_by = $3::INT, resolved_at = CURRENT_TIMESTAMP
WHERE id = $1::BIGINT AND status = 'open'
RETURNING id;

-- Credit router. Its in-memory graph is a cache of these rows: after any reload it
-- equals what the database holds.

--name: load-router-pools
SELECT p.id, p.address,
    COALESCE(p.display_name, p.name, '') AS name,
    (p.active AND p.listing_status = 'approved') AS active,
    COALESCE(p.quoter_type, '') AS quoter_type,
    COALESCE(p.token_registry_address, '') AS registry_address,
    COALESCE(p.limiter_address, '') AS limiter_address,
    COALESCE(p.quoter_address, '') AS quoter_address,
    COALESCE(p.fee_policy_address, '') AS fee_policy_address,
    COALESCE(p.protocol_fee_controller_address, '') AS controller_address,
    COALESCE(p.fees_decoupled, FALSE) AS fees_decoupled,
    s.default_fee_ppm::BIGINT AS default_fee_ppm,
    s.protocol_fee_ppm::BIGINT AS protocol_fee_ppm,
    s.protocol_fee_recipient,
    s.seal_state,
    s.quoter_verified,
    s.block_number AS params_block
FROM pools p
LEFT JOIN pool_chain_state s ON s.pool_id = p.id
WHERE p.chain_id = $1::INT
ORDER BY p.id;

-- Every catalog voucher of the chain, not only those already in a pool: the
-- structure reconciliation must resolve a registry member the database never
-- heard of.
--name: load-router-vouchers
SELECT v.id, v.address,
    COALESCE(v.symbol, '') AS symbol, v.display_symbol,
    COALESCE(v.display_name, v.name, '') AS name,
    v.decimals,
    (v.active AND v.listing_status = 'approved') AS active,
    COALESCE(v.voucher_type, '') AS voucher_type
FROM vouchers v
WHERE v.chain_id = $1::INT
ORDER BY v.id;

--name: load-router-edges
SELECT pt.pool_id, pt.voucher_id, pt.is_allowed,
    pt.token_limit::TEXT AS token_limit,
    pt.price_index::TEXT AS price_index,
    COALESCE(pt.allowed_block, 0) AS allowed_block, COALESCE(pt.allowed_log_index, 0) AS allowed_log_index,
    COALESCE(pt.limit_block, 0) AS limit_block, COALESCE(pt.limit_log_index, 0) AS limit_log_index,
    COALESCE(pt.price_block, 0) AS price_block, COALESCE(pt.price_log_index, 0) AS price_log_index,
    l.balance::TEXT AS balance,
    l.fees_held::TEXT AS fees_held,
    COALESCE(l.block_number, 0) AS balance_block
FROM pool_tokens pt
JOIN pools p ON p.id = pt.pool_id
LEFT JOIN pool_token_liquidity l ON l.pool_id = pt.pool_id AND l.voucher_id = pt.voucher_id
WHERE p.chain_id = $1::INT
ORDER BY pt.pool_id, pt.voucher_id;

-- Chain-read balances, guarded by block so a slow read never overwrites a
-- newer one. Amounts travel as text and are cast here, so no uint256 passes
-- through a float.
--name: upsert-pool-token-liquidity
INSERT INTO pool_token_liquidity (pool_id, voucher_id, balance, fees_held, block_number, updated_at)
SELECT t.pool_id, t.voucher_id, t.balance::NUMERIC, t.fees_held::NUMERIC, t.block_number, CURRENT_TIMESTAMP
FROM unnest($1::INT[], $2::INT[], $3::TEXT[], $4::TEXT[], $5::BIGINT[])
    AS t(pool_id, voucher_id, balance, fees_held, block_number)
JOIN pools p ON p.id = t.pool_id
JOIN vouchers v ON v.id = t.voucher_id
ON CONFLICT (pool_id, voucher_id) DO UPDATE
SET balance      = EXCLUDED.balance,
    fees_held    = EXCLUDED.fees_held,
    block_number = EXCLUDED.block_number,
    updated_at   = EXCLUDED.updated_at
WHERE EXCLUDED.block_number >= pool_token_liquidity.block_number
RETURNING pool_id, voucher_id;

--name: upsert-pool-chain-state
INSERT INTO pool_chain_state (pool_id, default_fee_ppm, protocol_fee_ppm, protocol_fee_recipient,
    seal_state, quoter_verified, block_number, updated_at)
VALUES ($1::INT, $2::BIGINT, $3::BIGINT, NULLIF($4::TEXT, ''), $5::SMALLINT, $6::BOOLEAN, $7::BIGINT, CURRENT_TIMESTAMP)
ON CONFLICT (pool_id) DO UPDATE
SET default_fee_ppm        = EXCLUDED.default_fee_ppm,
    protocol_fee_ppm       = EXCLUDED.protocol_fee_ppm,
    protocol_fee_recipient = EXCLUDED.protocol_fee_recipient,
    seal_state             = EXCLUDED.seal_state,
    quoter_verified        = EXCLUDED.quoter_verified,
    block_number           = EXCLUDED.block_number,
    updated_at             = EXCLUDED.updated_at
WHERE EXCLUDED.block_number >= pool_chain_state.block_number;

-- The event projection resolves pools by their periphery addresses, so a
-- stale pointer would misroute later events. A refresh that finds the chain
-- disagreeing rewrites them; an empty string is "unset".
--name: correct-pool-pointers
UPDATE pools
SET token_registry_address          = NULLIF($2::TEXT, ''),
    limiter_address                 = NULLIF($3::TEXT, ''),
    quoter_address                  = NULLIF($4::TEXT, ''),
    fee_policy_address              = NULLIF($5::TEXT, ''),
    protocol_fee_controller_address = NULLIF($6::TEXT, ''),
    fees_decoupled                  = $7::BOOLEAN,
    updated_at                      = CURRENT_TIMESTAMP
WHERE id = $1::INT
  AND (lower(COALESCE(token_registry_address, '')) IS DISTINCT FROM lower($2::TEXT)
    OR lower(COALESCE(limiter_address, '')) IS DISTINCT FROM lower($3::TEXT)
    OR lower(COALESCE(quoter_address, '')) IS DISTINCT FROM lower($4::TEXT)
    OR lower(COALESCE(fee_policy_address, '')) IS DISTINCT FROM lower($5::TEXT)
    OR lower(COALESCE(protocol_fee_controller_address, '')) IS DISTINCT FROM lower($6::TEXT)
    OR fees_decoupled IS DISTINCT FROM $7::BOOLEAN);

--name: set-pool-quoter-verified
UPDATE pool_chain_state
SET quoter_verified = $2::BOOLEAN, updated_at = CURRENT_TIMESTAMP
WHERE pool_id = $1::INT AND block_number <= $3::BIGINT;

-- Routed swap receipts: one record per relayed route, each hop filled from
-- its settlement event.

--name: insert-routed-swap
INSERT INTO routed_swaps (tracking_id, chain_id, wallet, recipient, token_in, token_out,
    amount_in, min_amount_out, hop_count, bounded, deadline)
VALUES ($1::UUID, $2::INT, $3::TEXT, $4::TEXT, $5::TEXT, $6::TEXT, $7::NUMERIC, $8::NUMERIC,
    $9::SMALLINT, $10::BOOLEAN, $11::BIGINT)
ON CONFLICT (tracking_id) DO NOTHING;

--name: insert-routed-swap-hop
INSERT INTO routed_swap_hops (tracking_id, hop_index, pool_address, token_in, token_out,
    amount_in, min_amount_out, recipient)
VALUES ($1::UUID, $2::SMALLINT, $3::TEXT, $4::TEXT, $5::TEXT, $6::NUMERIC, $7::NUMERIC, $8::TEXT)
ON CONFLICT (tracking_id, hop_index) DO NOTHING;

-- A settlement fills the first unsettled hop of the route whose pool and
-- vouchers it names, or re-fills the hop it already settled (a redelivered
-- event). Only routes whose relayed transaction carries this tracking id are
-- candidates, so an unrelated swap is never attached.
--name: settle-routed-swap-hop
UPDATE routed_swap_hops h
SET tx_hash            = $5::TEXT,
    block_number       = $6::BIGINT,
    log_index          = $7::INT,
    settled_amount_in  = $8::NUMERIC,
    quoted_amount_out  = $9::NUMERIC,
    nominal_amount_out = $10::NUMERIC,
    amount_out         = $11::NUMERIC,
    pool_fee           = $12::NUMERIC,
    protocol_fee       = $13::NUMERIC,
    settled_at         = CURRENT_TIMESTAMP
WHERE h.tracking_id = $1::UUID
  AND h.hop_index = (
      SELECT c.hop_index FROM routed_swap_hops c
      WHERE c.tracking_id = $1::UUID
        AND lower(c.pool_address) = lower($2::TEXT)
        AND lower(c.token_in) = lower($3::TEXT)
        AND lower(c.token_out) = lower($4::TEXT)
        AND (c.settled_at IS NULL OR (c.tx_hash = $5::TEXT AND c.log_index = $7::INT))
      ORDER BY (c.settled_at IS NULL), c.hop_index
      LIMIT 1)
RETURNING h.hop_index;

--name: get-routed-swap
SELECT r.tracking_id::TEXT AS tracking_id, r.chain_id, r.wallet, r.recipient, r.token_in, r.token_out,
    r.amount_in::TEXT AS amount_in, r.min_amount_out::TEXT AS min_amount_out,
    r.hop_count, r.bounded, r.deadline, r.created_at,
    latest.tx_hash, latest.status
FROM routed_swaps r
LEFT JOIN LATERAL (
    SELECT o.tx_hash, d.status
    FROM otx o
    LEFT JOIN dispatch d ON d.otx_id = o.id
    WHERE o.tracking_id = r.tracking_id
    ORDER BY o.id DESC
    LIMIT 1
) latest ON TRUE
WHERE r.tracking_id = $1::UUID AND lower(r.wallet) = lower($2::TEXT);

--name: list-routed-swaps
SELECT r.tracking_id::TEXT AS tracking_id, r.chain_id, r.wallet, r.recipient, r.token_in, r.token_out,
    r.amount_in::TEXT AS amount_in, r.min_amount_out::TEXT AS min_amount_out,
    r.hop_count, r.bounded, r.deadline, r.created_at,
    latest.tx_hash, latest.status
FROM routed_swaps r
LEFT JOIN LATERAL (
    SELECT o.tx_hash, d.status
    FROM otx o
    LEFT JOIN dispatch d ON d.otx_id = o.id
    WHERE o.tracking_id = r.tracking_id
    ORDER BY o.id DESC
    LIMIT 1
) latest ON TRUE
WHERE lower(r.wallet) = lower($1::TEXT)
  AND ($2::TIMESTAMPTZ IS NULL OR (r.created_at, r.tracking_id) < ($2::TIMESTAMPTZ, $3::UUID))
ORDER BY r.created_at DESC, r.tracking_id DESC
LIMIT $4::INT;

--name: list-routed-swap-hops
SELECT tracking_id::TEXT AS tracking_id, hop_index, pool_address, token_in, token_out,
    amount_in::TEXT AS amount_in, min_amount_out::TEXT AS min_amount_out, recipient,
    tx_hash, block_number, log_index,
    settled_amount_in::TEXT AS settled_amount_in, quoted_amount_out::TEXT AS quoted_amount_out,
    nominal_amount_out::TEXT AS nominal_amount_out, amount_out::TEXT AS amount_out,
    pool_fee::TEXT AS pool_fee, protocol_fee::TEXT AS protocol_fee, settled_at
FROM routed_swap_hops
WHERE tracking_id = ANY($1::UUID[])
ORDER BY tracking_id, hop_index;

--name: regional-authority-lock
-- Serialize region policy, overlap checks and assignment changes.
SELECT pg_advisory_xact_lock(910485, 1);

--name: regional-authority-lock-actor
SELECT u.role
FROM users u
WHERE u.id = $1::BIGINT AND LOWER(u.blockchain_address) = LOWER($2::TEXT)
  AND u.status = 'APPROVED'
  AND NOT EXISTS (SELECT 1 FROM account_retirements a WHERE a.user_id = u.id AND a.restored_at IS NULL)
FOR UPDATE OF u;

--name: regional-authority-lock-assignee
SELECT u.id, u.role, u.status = 'APPROVED' AND
    NOT EXISTS (SELECT 1 FROM account_retirements a WHERE a.user_id = u.id AND a.restored_at IS NULL)
FROM users u
WHERE LOWER(u.blockchain_address) = LOWER($1::TEXT)
FOR UPDATE OF u;

--name: regional-list-regions
SELECT r.id::TEXT, r.name, r.country_code, r.active, r.revision, ST_AsGeoJSON(r.boundary, 15)::JSONB, r.listing_policies, r.listing_edit_policies,
    COALESCE(
        (SELECT JSONB_AGG(JSONB_BUILD_OBJECT('address', assigned.blockchain_address, 'username', assigned.username) ORDER BY assigned.id)
        FROM marketplace_region_assignments a JOIN users assigned ON assigned.id = a.user_id
        WHERE a.region_id = r.id AND ($2::BOOLEAN OR a.user_id = $1::BIGINT)
          AND assigned.status = 'APPROVED' AND assigned.role = 'REGIONAL_ADMIN'
          AND NOT EXISTS (SELECT 1 FROM account_retirements ar WHERE ar.user_id = assigned.id AND ar.restored_at IS NULL)),
        '[]'::JSONB
    ),
    CASE WHEN $2::BOOLEAN THEN COALESCE((
        SELECT JSONB_AGG(JSONB_BUILD_OBJECT(
            'id', t.id::TEXT,
            'kind', CASE WHEN t.user_id IS NULL THEN 'safe' ELSE 'account' END,
            'address', COALESCE(u.blockchain_address, t.safe_address),
            'username', u.username
        ) ORDER BY t.id)
        FROM marketplace_region_trust t LEFT JOIN users u ON u.id = t.user_id
        WHERE t.region_id = r.id
    ), '[]'::JSONB) END
FROM marketplace_regions r
WHERE ($3::BIGINT = 0 OR r.id = $3::BIGINT)
  AND (
    ($2::BOOLEAN AND EXISTS (
        SELECT 1 FROM users actor
        WHERE actor.id = $1::BIGINT AND LOWER(actor.blockchain_address) = LOWER($4::TEXT)
          AND actor.status = 'APPROVED' AND actor.role IN ('ADMIN', 'SUPERADMIN')
          AND NOT EXISTS (SELECT 1 FROM account_retirements ar WHERE ar.user_id = actor.id AND ar.restored_at IS NULL)
    )) OR
    (NOT $2::BOOLEAN AND r.active AND EXISTS (
        SELECT 1
        FROM marketplace_region_assignments a JOIN users actor ON actor.id = a.user_id
        WHERE a.region_id = r.id AND a.user_id = $1::BIGINT AND LOWER(actor.blockchain_address) = LOWER($4::TEXT)
          AND actor.status = 'APPROVED' AND actor.role = 'REGIONAL_ADMIN'
          AND NOT EXISTS (SELECT 1 FROM account_retirements ar WHERE ar.user_id = actor.id AND ar.restored_at IS NULL)
    ))
  )
ORDER BY LOWER(r.name), r.id;

--name: regional-check-boundary
WITH candidate AS (
    SELECT ST_Multi(ST_SetSRID(ST_GeomFromGeoJSON($1::JSONB), 4326)) AS boundary
)
SELECT ST_IsValid(boundary) AND NOT ST_IsEmpty(boundary)
FROM candidate;

--name: regional-find-overlap
WITH candidate AS (
    SELECT ST_Multi(ST_SetSRID(ST_GeomFromGeoJSON($1::JSONB), 4326)) AS boundary
)
SELECT r.name FROM marketplace_regions r CROSS JOIN candidate c
WHERE r.active AND r.id <> $2::BIGINT AND r.boundary && c.boundary
  -- Inclusive edges do not overlap, but interior intersections and
  -- containment both do.
  AND ST_Relate(r.boundary, c.boundary, 'T********')
ORDER BY r.id
LIMIT 1;

--name: regional-covering-regions
SELECT id::TEXT, name
FROM marketplace_regions
WHERE active AND (
    ST_Covers(boundary, ST_SetSRID(ST_MakePoint($1::FLOAT8, $2::FLOAT8), 4326))
    OR (ABS($1::FLOAT8) = 180 AND ST_Covers(boundary, ST_SetSRID(ST_MakePoint(-$1::FLOAT8, $2::FLOAT8), 4326)))
)
ORDER BY id;

--name: regional-lock-region
SELECT active, revision FROM marketplace_regions WHERE id = $1::BIGINT FOR UPDATE;

--name: regional-insert-region
INSERT INTO marketplace_regions (name, country_code, active, boundary, listing_policies, listing_edit_policies)
VALUES ($1::TEXT, $2::TEXT, $3::BOOLEAN, ST_Multi(ST_SetSRID(ST_GeomFromGeoJSON($4::JSONB), 4326)), $5::JSONB, $6::JSONB)
RETURNING id;

--name: regional-update-region
UPDATE marketplace_regions SET
    name = $2::TEXT, country_code = $3::TEXT, active = $4::BOOLEAN,
    boundary = ST_Multi(ST_SetSRID(ST_GeomFromGeoJSON($5::JSONB), 4326)),
    listing_policies = listing_policies || COALESCE($6::JSONB, '{}'::JSONB),
    listing_edit_policies = listing_edit_policies || COALESCE($7::JSONB, '{}'::JSONB),
    revision = revision + 1
WHERE id = $1::BIGINT;

--name: regional-clear-assignments
DELETE FROM marketplace_region_assignments WHERE region_id = $1::BIGINT
RETURNING user_id;

--name: regional-set-assignments
INSERT INTO marketplace_region_assignments (region_id, user_id)
VALUES ($1::BIGINT, $2::BIGINT)
ON CONFLICT DO NOTHING;

--name: regional-remove-assignment
DELETE FROM marketplace_region_assignments
WHERE region_id = $1::BIGINT AND user_id = $2::BIGINT;

--name: regional-set-role
UPDATE users SET role = 'REGIONAL_ADMIN', updated_at = NOW()
WHERE id = $1::BIGINT AND role <> 'REGIONAL_ADMIN';

--name: regional-return-unassigned-to-user
UPDATE users u SET role = 'USER', updated_at = NOW()
WHERE u.id = $1::BIGINT AND u.role = 'REGIONAL_ADMIN'
  AND NOT EXISTS (SELECT 1 FROM marketplace_region_assignments a WHERE a.user_id = u.id);

--name: regional-insert-event
INSERT INTO marketplace_region_events (region_id, actor_id, subject_id, event, revision)
VALUES ($1::BIGINT, $2::BIGINT, $3::BIGINT, $4::TEXT, $5::BIGINT);

--name: set-region-trusted-account
INSERT INTO marketplace_region_trust (region_id, user_id)
VALUES ($1::BIGINT, $2::BIGINT) ON CONFLICT DO NOTHING RETURNING id;

--name: set-region-trusted-safe
INSERT INTO marketplace_region_trust (region_id, chain_id, safe_address)
VALUES ($1::BIGINT, $2::BIGINT, LOWER($3::TEXT)) ON CONFLICT DO NOTHING RETURNING id;

--name: remove-region-trust
DELETE FROM marketplace_region_trust WHERE region_id = $1::BIGINT AND id = $2::BIGINT RETURNING id;

--name: bump-region-revision
UPDATE marketplace_regions SET revision = revision + 1 WHERE id = $1::BIGINT;

--name: record-region-trust-event
INSERT INTO marketplace_region_trust_events (region_id, actor_id, grant_id, event, resource_ref, subject_id, safe_chain_id, safe_address)
SELECT $1::BIGINT, $2::BIGINT, $3::BIGINT, $4::TEXT, $5::TEXT, t.user_id, t.chain_id, t.safe_address
FROM (SELECT 1) event
LEFT JOIN marketplace_region_trust t ON t.id = $3::BIGINT;

--name: listing-policy-regions
SELECT r.id, r.name, r.revision, COALESCE(r.listing_policies->>($7::TEXT), 'automatic'),
    COALESCE(NULLIF(r.listing_edit_policies->>($7::TEXT), 'inherit'), r.listing_policies->>($7::TEXT), 'automatic'),
    CASE WHEN $3::BIGINT <> 0 THEN (
        SELECT t.id
        FROM marketplace_region_trust t
        JOIN users u ON u.id = $3::BIGINT AND LOWER(u.blockchain_address) = LOWER($4::TEXT)
        WHERE t.region_id = r.id AND u.status = 'APPROVED'
          AND NOT EXISTS (SELECT 1 FROM account_retirements a WHERE a.user_id = u.id AND a.restored_at IS NULL)
          AND (t.user_id = u.id OR (t.chain_id = $5::BIGINT AND t.safe_address = LOWER($6::TEXT)))
        ORDER BY t.id
        LIMIT 1
    ) END
FROM marketplace_regions r
WHERE r.active AND (
    ST_Covers(r.boundary, ST_SetSRID(ST_MakePoint($1::FLOAT8, $2::FLOAT8), 4326))
    OR (ABS($1::FLOAT8) = 180 AND ST_Covers(r.boundary, ST_SetSRID(ST_MakePoint(-$1::FLOAT8, $2::FLOAT8), 4326)))
)
ORDER BY r.id;

--name: pool-listing-owner
SELECT owner_address FROM pools WHERE LOWER(address) = LOWER($1::TEXT) AND chain_id = $2::BIGINT;

--name: insert-listing-review
INSERT INTO regional_listing_reviews (kind, resource_id, tracking_id, region_id, region_name, submitted_by)
VALUES ('pool', $1::BIGINT, $2::UUID, $3::BIGINT, $4::TEXT, $5::BIGINT)
RETURNING id;

--name: attach-deployed-pool-listing
WITH attached AS (
    UPDATE regional_listing_reviews r
    SET resource_id = $2::BIGINT
    WHERE r.kind = 'pool' AND r.status = 'pending' AND r.resource_id IS NULL
        AND r.tracking_id = (SELECT o.tracking_id FROM deployed_pools d JOIN otx o ON o.id = d.otx_id WHERE d.id = $1::BIGINT)
    RETURNING r.id
)
UPDATE pools SET listing_status = 'pending', listing_review_id = attached.id
FROM attached WHERE pools.id = $2::BIGINT;

--name: pool-listing-current-review
SELECT listing_review_id FROM pools WHERE id = $1::BIGINT;

--name: supersede-listing-review
UPDATE regional_listing_reviews SET status = 'superseded'
WHERE id = $1::BIGINT AND status = 'pending';

--name: attach-pool-listing-review
UPDATE pools SET listing_status = 'pending', listing_review_id = $2::BIGINT WHERE id = $1::BIGINT;

--name: pool-listing-visibility-revision
SELECT revision FROM pool_listing_visibility_revision WHERE singleton;

--name: listing-actor-role
SELECT u.role::TEXT FROM users u
WHERE u.id = $1::BIGINT AND LOWER(u.blockchain_address) = LOWER($2::TEXT)
    AND u.status = 'APPROVED'
    AND NOT EXISTS (SELECT 1 FROM account_retirements a WHERE a.user_id = u.id AND a.restored_at IS NULL);

--name: pool-listing-review-current
SELECT d.id::TEXT, d.kind, d.chain_id, d.address, d.name, d.status, d.region_name,
    d.submitted_at, d.decided_at, d.denial_reason, d.username, d.profile_address, d.review_region_id,
    d.submitted_by, d.action
FROM regional_pool_listing_review_details d
WHERE d.current_review AND d.resource_id = $1::BIGINT
ORDER BY d.current_edit DESC LIMIT 1;

--name: pool-listing-reviewer-assigned
SELECT EXISTS (
    SELECT 1 FROM marketplace_region_assignments
    WHERE region_id = $1::BIGINT AND user_id = $2::BIGINT
);

--name: pool-listing-queue
SELECT d.id::TEXT, d.kind, d.chain_id, d.address, d.name, d.status, d.region_name,
    d.submitted_at, d.decided_at, d.denial_reason, d.username, d.profile_address, d.review_region_id,
    d.submitted_by, d.action
FROM regional_pool_listing_review_details d
JOIN users actor ON actor.id = $1::BIGINT AND LOWER(actor.blockchain_address) = LOWER($2::TEXT)
WHERE d.current_review AND d.active AND d.status = 'pending' AND ($3::BIGINT = 0 OR d.id < $3::BIGINT)
  AND actor.status = 'APPROVED'
  AND NOT EXISTS (SELECT 1 FROM account_retirements a WHERE a.user_id = actor.id AND a.restored_at IS NULL)
  AND (actor.role IN ('ADMIN', 'SUPERADMIN') OR (
      actor.role = 'REGIONAL_ADMIN' AND EXISTS (
          SELECT 1 FROM marketplace_region_assignments r
          WHERE r.region_id = d.review_region_id AND r.user_id = actor.id
      )
  ))
ORDER BY d.id DESC LIMIT $4::BIGINT;

--name: pool-listing-outcomes
SELECT d.id::TEXT, d.kind, d.chain_id, d.address, d.name, d.status, d.region_name,
    d.submitted_at, d.decided_at, d.denial_reason, d.username, d.profile_address, d.review_region_id,
    d.submitted_by, d.action
FROM regional_pool_listing_review_details d
JOIN users actor ON actor.id = $1::BIGINT AND LOWER(actor.blockchain_address) = LOWER($2::TEXT)
WHERE d.submitted_by = actor.id AND d.decided_at IS NOT NULL
  AND ($3::BIGINT = 0 OR d.id < $3::BIGINT)
  AND actor.status = 'APPROVED'
  AND NOT EXISTS (SELECT 1 FROM account_retirements a WHERE a.user_id = actor.id AND a.restored_at IS NULL)
ORDER BY d.id DESC LIMIT $4::BIGINT;

--name: decide-pool-listing
WITH decision AS (
    UPDATE regional_listing_reviews SET status = $3::TEXT, decided_by = $4::BIGINT,
        decided_at = CURRENT_TIMESTAMP, denial_reason = NULLIF($5::TEXT, ''), self_review = $6::BOOLEAN
    WHERE id = $2::BIGINT AND resource_id = $1::BIGINT AND kind = 'pool' AND status = 'pending'
    RETURNING id
)
UPDATE pools SET listing_status = $3::TEXT
FROM decision WHERE pools.id = $1::BIGINT AND pools.listing_review_id = decision.id;

--name: list-unavailable-pool-operations
SELECT LOWER(address) FROM pools
WHERE chain_id = $1::BIGINT AND LOWER(address) = ANY($2::TEXT[]) AND (NOT active OR listing_status <> 'approved');

--name: current-pool-edit-version
SELECT id::TEXT FROM regional_listing_reviews WHERE kind = 'pool' AND resource_id = $1::BIGINT AND current_edit;

--name: current-pool-edit-proposal
SELECT proposal, base_version FROM regional_listing_reviews WHERE id = $1::BIGINT AND current_edit;

--name: close-pool-edit
UPDATE regional_listing_reviews SET current_edit = FALSE,
    status = CASE WHEN status = 'pending' THEN 'superseded' ELSE status END
WHERE resource_id = $1::BIGINT AND current_edit AND id = $2::BIGINT;

--name: insert-pool-edit-review
INSERT INTO regional_listing_reviews (kind, resource_id, submitted_by, region_id, region_name,
    action, current_edit, proposal, base_version, check_creation_policy)
VALUES ('pool', $1::BIGINT, $2::BIGINT, $3::BIGINT, $4::TEXT,
    'edit', TRUE, $5::JSONB, $6::TEXT, $7::BOOLEAN)
RETURNING id::TEXT;

--name: decide-pool-edit
UPDATE regional_listing_reviews SET status = $3::TEXT, decided_by = $4::BIGINT,
    decided_at = CURRENT_TIMESTAMP, denial_reason = NULLIF($5::TEXT, ''), self_review = $6::BOOLEAN,
    current_edit = $3::TEXT = 'denied'
WHERE resource_id = $1::BIGINT AND id = $2::BIGINT AND current_edit AND status = 'pending';

--name: update-pool-listing-contacts
UPDATE pools SET email = $2::TEXT, phone = $3::TEXT, website = $4::TEXT
WHERE id = $1::BIGINT;

--name: bump-pool-listing-visibility
UPDATE pool_listing_visibility_revision SET revision = revision + 1 WHERE singleton;

--name: regional-map-overlays
SELECT r.id::TEXT, r.name, r.revision, ST_AsGeoJSON(r.display_boundary, 6)::JSONB
FROM marketplace_region_assignments a
JOIN marketplace_regions r ON r.id = a.region_id AND r.active
JOIN users u ON u.id = a.user_id
WHERE a.user_id = $1::BIGINT AND LOWER(u.blockchain_address) = LOWER($2::TEXT)
  AND u.role = 'REGIONAL_ADMIN' AND u.status = 'APPROVED' AND NOT user_retiring(u.id)
ORDER BY r.id;

--name: get-regional-resource
SELECT kind, resource_id, COALESCE(NULLIF(chain_id, 0), $3::BIGINT), ref, name, owner,
    geo_lat, geo_lng, active, listing_status, listing_review_id, revision
FROM regional_resource_refs
WHERE kind = $1::TEXT AND LOWER(ref) = LOWER($2::TEXT) AND ($3::BIGINT = 0 OR chain_id IN (0, $3::BIGINT));

--name: lock-regional-pool
SELECT id FROM pools WHERE ($2::BIGINT = 0 OR chain_id = $2::BIGINT) AND LOWER(address) = LOWER($1::TEXT) FOR UPDATE;

--name: lock-regional-voucher
SELECT id FROM vouchers WHERE ($2::BIGINT = 0 OR chain_id = $2::BIGINT) AND LOWER(address) = LOWER($1::TEXT) FOR UPDATE;

--name: lock-regional-want
SELECT id FROM wants WHERE id = $1::BIGINT FOR UPDATE;

--name: lock-regional-catalog
SELECT id FROM catalogs WHERE id = $1::BIGINT FOR UPDATE;

--name: lock-regional-post
SELECT id FROM reports WHERE id = $1::BIGINT FOR UPDATE;

--name: regional-listing-current
SELECT id::TEXT, kind, chain_id, address, name, status, region_name, submitted_at, decided_at,
    denial_reason, username, profile_address, review_region_id, submitted_by, action
FROM regional_resource_review_details
WHERE kind = $1::TEXT AND resource_id = $2::BIGINT AND current_review
ORDER BY current_edit DESC LIMIT 1;

--name: regional-listing-feed
WITH actor AS MATERIALIZED (
    SELECT id, role FROM users
    WHERE id = $1::BIGINT AND LOWER(blockchain_address) = LOWER($2::TEXT)
      AND status = 'APPROVED' AND NOT user_retiring(id)
),
work AS (
    SELECT id, kind, chain_id, address, name, status, region_name, submitted_at, decided_at,
        denial_reason, username, profile_address, review_region_id, submitted_by, action,
        current_review, active
    FROM regional_pool_listing_review_details
    UNION ALL
    SELECT id, kind, chain_id, address, name, status, region_name, submitted_at, decided_at,
        denial_reason, username, profile_address, review_region_id, submitted_by, action,
        current_review, active
    FROM regional_resource_review_details
)
SELECT w.id::TEXT, w.kind, COALESCE(NULLIF(w.chain_id, 0), $6::BIGINT), w.address,
    w.name, w.status, w.region_name, w.submitted_at, w.decided_at, w.denial_reason, w.username,
    w.profile_address, w.review_region_id, w.submitted_by, w.action
FROM work w CROSS JOIN actor
WHERE ($3::BIGINT = 0 OR w.id < $3::BIGINT) AND (
    ($5::BOOLEAN AND w.submitted_by = actor.id AND w.decided_at IS NOT NULL)
    OR (NOT $5::BOOLEAN AND w.current_review AND w.active AND w.status = 'pending' AND (
        actor.role IN ('ADMIN', 'SUPERADMIN') OR (
            actor.role = 'REGIONAL_ADMIN' AND EXISTS (
                SELECT 1 FROM marketplace_region_assignments a
                WHERE a.region_id = w.review_region_id AND a.user_id = actor.id
            )
        )
    ))
)
ORDER BY w.id DESC LIMIT $4::BIGINT;

--name: regional-listing-pending-count
WITH actor AS MATERIALIZED (
    SELECT id, role FROM users
    WHERE id = $1::BIGINT AND LOWER(blockchain_address) = LOWER($2::TEXT)
      AND role IN ('ADMIN', 'SUPERADMIN', 'REGIONAL_ADMIN') AND status = 'APPROVED'
      AND NOT user_retiring(id)
),
work AS (
    SELECT review_region_id FROM regional_pool_listing_review_details
    WHERE current_review AND active AND status = 'pending'
    UNION ALL
    SELECT review_region_id FROM regional_resource_review_details
    WHERE current_review AND active AND status = 'pending'
)
SELECT COUNT(*) FROM work w CROSS JOIN actor
WHERE actor.role IN ('ADMIN', 'SUPERADMIN') OR EXISTS (
    SELECT 1 FROM marketplace_region_assignments a WHERE a.region_id = w.review_region_id AND a.user_id = actor.id
);

--name: insert-regional-listing
INSERT INTO regional_listing_reviews (kind, resource_id, tracking_id, region_id, region_name, submitted_by)
VALUES ($1::TEXT, $2::BIGINT, $3::UUID, $4::BIGINT, $5::TEXT, NULLIF($6::BIGINT, 0))
RETURNING id;

--name: attach-deployed-voucher-listing
WITH attached AS (
    UPDATE regional_listing_reviews r SET resource_id = $2::BIGINT
    WHERE r.kind = 'voucher' AND r.status = 'pending' AND r.resource_id IS NULL
        AND r.tracking_id = (SELECT o.tracking_id FROM deployed_tokens d JOIN otx o ON o.id = d.otx_id WHERE d.id = $1::BIGINT)
    RETURNING r.id
)
UPDATE vouchers SET listing_status = 'pending', listing_review_id = attached.id
FROM attached WHERE vouchers.id = $2::BIGINT;

--name: set-voucher-listing-status
UPDATE vouchers SET listing_status = $2::TEXT, listing_review_id = $3::BIGINT WHERE id = $1::BIGINT;

--name: set-want-listing-status
UPDATE wants SET listing_status = $2::TEXT, listing_review_id = $3::BIGINT WHERE id = $1::BIGINT;

--name: set-catalog-listing-status
UPDATE catalogs SET listing_status = $2::TEXT, listing_review_id = $3::BIGINT WHERE id = $1::BIGINT;

--name: set-post-listing-status
UPDATE reports SET listing_status = $2::TEXT, listing_review_id = $3::BIGINT WHERE id = $1::BIGINT;

--name: current-regional-edit
SELECT id::TEXT, proposal, base_version FROM regional_listing_reviews
WHERE kind = $1::TEXT AND resource_id = $2::BIGINT AND current_edit;

--name: close-regional-edit
UPDATE regional_listing_reviews SET current_edit = FALSE,
    status = CASE WHEN status = 'pending' THEN 'superseded' ELSE status END
WHERE kind = $1::TEXT AND resource_id = $2::BIGINT AND id = $3::BIGINT AND current_edit;

--name: insert-regional-edit
INSERT INTO regional_listing_reviews (kind, resource_id, submitted_by, region_id, region_name,
    action, current_edit, proposal, base_version, check_creation_policy)
VALUES ($1::TEXT, $2::BIGINT, $3::BIGINT, $4::BIGINT, $5::TEXT, 'edit', TRUE, $6::JSONB, $7::TEXT, $8::BOOLEAN)
RETURNING id::TEXT;

--name: decide-regional-listing
UPDATE regional_listing_reviews SET status = $4::TEXT, decided_by = $5::BIGINT, decided_at = CURRENT_TIMESTAMP,
    denial_reason = NULLIF($6::TEXT, ''), self_review = $7::BOOLEAN,
    current_edit = action = 'edit' AND $4::TEXT = 'denied'
WHERE kind = $1::TEXT AND resource_id = $2::BIGINT AND id = $3::BIGINT AND status = 'pending';

--name: set-want-regional-retired
UPDATE wants SET regional_retired = $2::BOOLEAN WHERE id = $1::BIGINT AND regional_retired <> $2::BOOLEAN;

--name: set-catalog-regional-retired
UPDATE catalogs SET regional_retired = $2::BOOLEAN WHERE id = $1::BIGINT AND regional_retired <> $2::BOOLEAN;

--name: set-post-regional-retired
UPDATE reports SET regional_retired = $2::BOOLEAN WHERE id = $1::BIGINT AND regional_retired <> $2::BOOLEAN;

--name: record-regional-retirement
INSERT INTO regional_resource_retirement_events (kind, resource_id, actor_id, retired, reason)
VALUES ($1::TEXT, $2::BIGINT, $3::BIGINT, $4::BOOLEAN, $5::TEXT);

--name: regional-catalog-members
SELECT id, kind, name, address FROM (
    SELECT cv.voucher_id AS id, 'voucher'::TEXT AS kind, COALESCE(v.display_name, v.name, v.address) AS name, v.address
    FROM catalog_vouchers cv JOIN vouchers v ON v.id = cv.voucher_id WHERE cv.catalog_id = $1::BIGINT
    UNION ALL
    SELECT cp.pool_id, 'pool', COALESCE(p.display_name, p.name, p.address), p.address
    FROM catalog_pools cp JOIN pools p ON p.id = cp.pool_id WHERE cp.catalog_id = $1::BIGINT
) members ORDER BY kind, id;

--name: regional-policy-share-lock
SELECT pg_advisory_xact_lock_shared(910485, 1);

--name: supersede-regional-listing
UPDATE regional_listing_reviews SET status = 'superseded'
WHERE kind = $1::TEXT AND resource_id = $2::BIGINT AND action = 'newListing' AND status = 'pending';

--name: voucher-listing-owner
SELECT owner_address FROM vouchers WHERE LOWER(address) = LOWER($1::TEXT) AND ($2::BIGINT = 0 OR chain_id = $2::BIGINT);

--name: list-regional-retired
WITH actor AS MATERIALIZED (
    SELECT id, role FROM users
    WHERE id = $1::BIGINT AND LOWER(blockchain_address) = LOWER($2::TEXT)
      AND role IN ('ADMIN', 'SUPERADMIN', 'REGIONAL_ADMIN') AND status = 'APPROVED'
      AND NOT user_retiring(id)
)
SELECT s.kind, s.resource_id, s.ref, s.name
FROM actor
CROSS JOIN regional_resource_refs s
WHERE NOT s.active AND s.chain_id IN (0, $3::BIGINT)
  AND (s.kind, s.resource_id) > ($4::TEXT, $5::BIGINT)
  AND (actor.role <> 'REGIONAL_ADMIN' OR EXISTS (
    SELECT 1 FROM marketplace_regions r
    WHERE r.active AND s.geo_lat IS NOT NULL AND s.geo_lng IS NOT NULL AND (
        ST_Covers(r.boundary, ST_SetSRID(ST_MakePoint(s.geo_lng, s.geo_lat), 4326))
        OR (ABS(s.geo_lng) = 180 AND ST_Covers(r.boundary, ST_SetSRID(ST_MakePoint(-s.geo_lng, s.geo_lat), 4326)))
    )
    HAVING count(*) = 1 AND EXISTS (
        SELECT 1 FROM marketplace_region_assignments a
        WHERE a.user_id = actor.id AND a.region_id = MAX(r.id)
    )
  ))
ORDER BY s.kind, s.resource_id LIMIT $6::BIGINT;
