# Regional authority rollout

The authority rollout restored regions and assignments with policies set to
Automatic. Deploy Core before CLC App. Pool approval is an opt-in follow-up.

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

## Pool listing approval

Migration 089 stores per-region listing policies and a separate review history.
The initial 089 release supported Pools. Migrations 090 and 091 extend approvals
to Vouchers, Wants, Catalogs, and Posts without resetting existing policies,
Pool drafts, assignments, or approval history.
The region API still accepts and returns the legacy Pool-only policy field.

- `POST /api/v2/regions/listing-preview` previews a proposed pin. Use
  `poolAddress` for an edit, or `owner` for a new listing on behalf of a Safe.
  Send the returned `listingPolicyVersion` and, for a replacement proposal,
  `editVersion` as `listingEditVersion`. A stale preview returns
  `LISTING_POLICY_CHANGED` before committing.
- `GET /api/v2/listing-reviews?view=queue|outcomes` provides role-scoped work or
  the submitter's durable decisions. Page with the returned `next` cursor.
- `GET /api/v2/pools/:address/listing-review` provides the current private
  review and permitted actions. POST to `/decision`, `/resubmit` (first
  listings), or `/discard` (edits) using the review ID as the expected version.
  Only authorized private Pool details include an edit version.
- A pending deployment appears in neither the queue nor public discovery
  until confirmation. Confirmation creates a private Pool in the same
  transaction that attaches the pending review. This does not change
  on-chain permissions or prevent withdrawals.
- Deploy Core with all policies Automatic, then deploy the compatible app.
  Enable Pool approval for Bhutan on staging only after both versions are
  healthy. Test the unassigned global review, denial and resubmission,
  scoped review after assignment, and revocation.
- Each kind has separate new-listing and edit policies. Edits inherit the
  new-listing policy by default. A move into a different set of regions checks
  both destination policies. Shared-border reviews go to global staff.
- A proposed edit leaves the previously approved Pool published and
  operational. Reviewers compare the published and proposed records.
  Approval publishes the reviewed version atomically and invalidates map
  visibility. Changes to the live material fields or owner require a new
  submission. Contacts and operating settings stay independent.
- Global staff manage a private trusted-accounts list in each region. The
  bypass requires an authenticated owner or a fresh verification of the
  submitting Safe signer. A signer can use their own grant or the Safe's
  grant. Grant changes and uses are audited. Other authorization is unchanged.
- Switching to Automatic or changing trust does not release an existing
  Pending or Denied review. Already published listings remain published.
  Do not roll an 088-only image back onto a database that has applied 089.


## All-resource rollout

- Rehearse the 089 to 091 upgrade on an isolated PostGIS restore under the
  usual Core migration deadline. Run the migration with the installed
  extension and the configured service role. The new migrations do not
  provision PostGIS or alter existing public listing decisions.
- Deploy Core before App/Admin. Check ordinary sessions, the region capability
  list, public discovery, and old Pool-only review clients. Keep the new kinds
  Automatic until the matching App is reachable on staging.
- Use Bhutan with no assignee for the global reviewer test. Then add a Regional
  Admin, verify the main-map boundary, Notifications, private deep links and
  editor permissions, and remove the assignment while a review is open.
- Exercise a new listing and a staged edit for every kind. Confirm a draft
  never replaces the current listing before the decision. Check Catalog
  membership changes, Voucher deployment confirmation, denial, resubmission,
  retirement and restoration. Financial retirement still checks balances and
  does not write to the chain.
- Before production, repeat the PostGIS and upgraded-fixture checks on the
  production-equivalent target. For rollback after migration, use a build
  compatible with 090 and 091 that preserves the publication and retirement
  predicates. Do not roll back to an older schema-only image or expose pending
  records by resetting policy or status.
