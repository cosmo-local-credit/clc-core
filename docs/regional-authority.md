# Regional authority rollout

This release restores regions and assignments. Listing policies remain
Automatic. Deploy Core before CLC App.

## Preflight

Confirm the target Core database already has PostGIS. Use the same database
and role that Core will connect as, not an administrative session pointed at
another database.

```sql
SELECT current_database(), current_setting('server_version'), PostGIS_Full_Version();
SELECT ST_Covers(ST_MakeEnvelope(89, 27, 91, 29, 4326),
                 ST_SetSRID(ST_MakePoint(90, 28), 4326));
```

The second query should return true. If PostGIS is absent, have the database
operator provision it in the target database before the release. Core does
not install the extension. The checked-in compose examples do not establish
the configuration of the running staging or production database. Preserve
the running database's major version, image configuration, and data volume.

Rehearse startup on an isolated restored copy and check that migration 088
completes within Core's 15-second migration budget. Migration 086 remains
reserved and 087 is unchanged. If the original 086 ran, check that 088
preserves the existing regions, assignments, and audit history. If a copy
has a schema different from either tested upgrade path, resolve it before
publishing Core. Use isolated databases for the Go test suites.

New disposable databases in CI and the development compose stack use
PostgreSQL 18 with PostGIS. For an existing local development database, the
image change alone does not initialize the extension inside an existing
`clc_core` database. Provision PostGIS before running the new Core binary.

## Staging acceptance

1. Merge and deploy Core after preflight. Verify normal session access and
   authenticated global and scoped region reads before deploying CLC App.
2. With a designated staging admin, activate Bhutan with no assignee. Assign a
   test account, verify My regions on the phone, desktop, and admin console,
   then remove the assignment. Check that an old session cannot retain access.
3. Verify overlap rejection and that the regions list works when WebGL is
   unavailable. Production requires the same preflight in its own database
   before a separate promotion.

## Rollback

If migration 088 did not commit, Core with migrations through 087 can still
start. Check the recorded schema version before selecting the rollback image.
After 088 commits, an 087-only Core image will reject the newer database.

Rehearse an 088-compatible rollback build before publishing. Start with the
previous Core behavior, retain the exact 088 migration and regional role
recognition and revalidation, and leave regional routes disabled. Regional
accounts must not gain global authority. If the app has already been
deployed, revert its regional surfaces first. Preserve schema history and
regional records. No down migration or manual version change is needed.
