package store

import (
	"context"

	"github.com/georgysavva/scany/v2/pgxscan"
	"github.com/jackc/pgx/v5"
)

// Filtered report pages and the report tag facet (SEARCH_FILTER_PLAN.md Slice 4).
//
// Two things make this differ from the voucher and pool composers rather than reuse them:
//
//   - The feed's keyset is the (updated_at, id) pair, not a numeric id. Reports order by
//     update time, and on the imported catalog that order agrees with id order on only 4 of
//     3,730 rows — so an id cursor would silently skip and repeat rows. The cursor predicate
//     here is therefore a row comparison, not a single column.
//   - The search targets title and description, both ordinary columns on `reports`. Report
//     body search stays parked: the body is normalized into a separate structure and needs a
//     different index shape entirely.
//
// Report tags are **direct** `report_tags`, so the tag reducer and the facet are both the
// simple form — like pools, not like the offering-derived voucher tags.
//
// Visibility is unchanged: approved reports only. The feed has never shown anything else and
// search does not change that.

// reportSummaryColumns is the one report list projection, pulled out of the
// SELECT so the management list (report_management.go) can return the same
// summary plus `status` without a second copy. Byte-identical in output to the
// static list-reports statements, so a filtered and an unfiltered page return
// the same fields.
const (
	reportSummaryBaseColumns = `r.id, r.title, r.description,
    CASE WHEN left(r.image_url, 8) ~* '^https?://' THEN r.image_url END AS image_url,
    r.geo_lat, r.geo_lng, r.period_from, r.period_to, r.marker_icon, r.marker_color, r.author_address,
    r.created_at, r.updated_at,
    COALESCE((
        SELECT array_agg(rt.tag_value ORDER BY rt.tag_value)
        FROM report_tags rt
        WHERE rt.report_id = r.id
    ), ARRAY[]::TEXT[]) AS tags`

	reportVoucherSummary = `,
	COALESCE((
	    SELECT jsonb_agg(jsonb_build_object(
	        'id', v.id, 'chainId', v.chain_id, 'address', v.address,
	        'name', COALESCE(v.display_name, v.name), 'symbol', v.symbol, 'displaySymbol', v.display_symbol
	    ) ORDER BY v.id)
        FROM report_vouchers rv
        INNER JOIN vouchers v ON v.id = rv.voucher_id`
	reportVoucherSummaryEnd = `
        WHERE rv.report_id = r.id
    ), '[]'::JSONB) AS vouchers`
	reportPoolSummary = `,
    COALESCE((
        SELECT jsonb_agg(jsonb_build_object(
            'id', p.id, 'chainId', p.chain_id, 'address', p.address,
            'name', COALESCE(p.display_name, p.name), 'symbol', p.symbol
        ) ORDER BY p.id)
        FROM report_pools rp
        INNER JOIN pools p ON p.id = rp.pool_id AND p.listing_status = 'approved'
        WHERE rp.report_id = r.id
    ), '[]'::JSONB) AS pools`

	reportSummaryColumns = reportSummaryBaseColumns + reportVoucherSummary + " AND v.listing_status = 'approved'" + reportVoucherSummaryEnd + reportPoolSummary
	reportProjection     = "\nSELECT " + reportSummaryColumns + "\nFROM reports r"
)

// reportSearchPredicate matches the term against title and description.
//
// Both fragments are constant text and the term is bound once and reused, exactly as the
// catalog's name/symbol predicate does.
func reportSearchPredicate(args *sqlArgs, filter CatalogFilter) string {
	if filter.Term == "" {
		return ""
	}

	placeholder := args.bind(filter.likeTerm())
	if filter.prefixOnly() {
		return "(lower(r.title) LIKE lower(" + placeholder + ") || '%' ESCAPE '\\'" +
			"\n            OR lower(r.description) LIKE lower(" + args.reuse() + ") || '%' ESCAPE '\\')"
	}
	return "(lower(r.title) LIKE '%' || lower(" + placeholder + ") || '%' ESCAPE '\\'" +
		"\n            OR lower(r.description) LIKE '%' || lower(" + args.reuse() + ") || '%' ESCAPE '\\')"
}

// reportTagPredicate returns the direct report_tags reducer.
//
// `report_tags`' primary key gives one row per (report, tag), so the all-tags form needs no
// DISTINCT — the join cannot fan out.
func reportTagPredicate(args *sqlArgs, filter CatalogFilter) string {
	if len(filter.Tags) == 0 {
		return ""
	}

	placeholder := args.bind(filter.Tags)
	if filter.TagMatch == TagMatchAll {
		return `(
            SELECT COUNT(*)
            FROM report_tags rt
            WHERE rt.report_id = r.id
                AND rt.tag_value = ANY(` + placeholder + `::TEXT[])
        ) = cardinality(` + args.reuse() + `::TEXT[])`
	}
	return `EXISTS (
            SELECT 1
            FROM report_tags rt
            WHERE rt.report_id = r.id
                AND rt.tag_value = ANY(` + placeholder + `::TEXT[])
        )`
}

// reportVoucherPredicate returns the report_vouchers relationship reducer.
// The primary key guarantees one row per report/voucher pair, so the all form
// can compare COUNT(*) directly with the deduplicated requested ID count.
func reportVoucherPredicate(args *sqlArgs, filter CatalogFilter) string {
	if len(filter.VoucherIDs) == 0 {
		return ""
	}

	placeholder := args.bind(voucherIDsParam(filter.VoucherIDs))
	if filter.VoucherMatch == TagMatchAll {
		return `(
            SELECT COUNT(*)
            FROM report_vouchers rv
            WHERE rv.report_id = r.id
                AND rv.voucher_id = ANY(` + placeholder + `::BIGINT[])
        ) = cardinality(` + args.reuse() + `::BIGINT[])`
	}
	return `EXISTS (
            SELECT 1
            FROM report_vouchers rv
            WHERE rv.report_id = r.id
                AND rv.voucher_id = ANY(` + placeholder + `::BIGINT[])
        )`
}

func reportPoolPredicate(args *sqlArgs, filter CatalogFilter) string {
	if len(filter.PoolIDs) == 0 {
		return ""
	}
	placeholder := args.bind(voucherIDsParam(filter.PoolIDs))
	relationships := `(SELECT rp.pool_id
            FROM report_pools rp
            WHERE rp.report_id = r.id
            UNION
            SELECT pt.pool_id
            FROM report_vouchers rv
            INNER JOIN vouchers v ON v.id = rv.voucher_id AND v.active AND v.listing_status = 'approved'
            INNER JOIN pool_tokens pt ON pt.voucher_id = v.id AND pt.is_allowed
            WHERE rv.report_id = r.id)`
	if filter.PoolMatch == TagMatchAll {
		return `(
            SELECT COUNT(DISTINCT matched.pool_id)
            FROM ` + relationships + ` matched
            WHERE matched.pool_id = ANY(` + placeholder + `::BIGINT[])
        ) = cardinality(` + args.reuse() + `::BIGINT[])`
	}
	return `EXISTS (
            SELECT 1
            FROM ` + relationships + ` matched
            WHERE matched.pool_id = ANY(` + placeholder + `::BIGINT[])
        )`
}

// reportCreditablePoolPredicate connects a Post to the viewer's verified
// creditable pools. A direct pool link qualifies, as does a linked active
// voucher which that pool currently allows. EXISTS keeps one Post row even
// when several vouchers or pools satisfy the relationship.
func reportPostedAfterPredicate(args *sqlArgs, filter CatalogFilter) string {
	if filter.PostedAfter == nil {
		return ""
	}
	return "r.created_at >= " + args.bind(*filter.PostedAfter)
}

func reportTimingPredicate(filter CatalogFilter) string {
	switch filter.ReportTiming {
	case ReportTimingFuture:
		return "(r.period_to IS NULL OR r.period_to >= CURRENT_TIMESTAMP)"
	case ReportTimingPast:
		return "r.period_to < CURRENT_TIMESTAMP"
	case ReportTimingAll, "":
		return ""
	default:
		return "FALSE"
	}
}

func reportCreditablePoolPredicate(args *sqlArgs, filter CatalogFilter) string {
	if len(filter.CreditablePoolIDs) == 0 {
		return ""
	}
	placeholder := args.bind(voucherIDsParam(filter.CreditablePoolIDs))
	return `(EXISTS (
            SELECT 1
            FROM report_pools credit_rp
            WHERE credit_rp.report_id = r.id
                AND credit_rp.pool_id = ANY(` + placeholder + `::BIGINT[])
        ) OR EXISTS (
            SELECT 1
            FROM report_vouchers credit_rv
            INNER JOIN vouchers credit_v
                ON credit_v.id = credit_rv.voucher_id
                AND credit_v.active AND credit_v.listing_status = 'approved'
            INNER JOIN pool_tokens credit_pt
                ON credit_pt.voucher_id = credit_v.id
                AND credit_pt.is_allowed
            WHERE credit_rv.report_id = r.id
                AND credit_pt.pool_id = ANY(` + args.reuse() + `::BIGINT[])
        )` + reportHeldVoucherPredicate(args, filter) + `)`
}

// reportHeldVoucherPredicate admits reports about a voucher the wallet behind
// the Credit filter already holds.
func reportHeldVoucherPredicate(args *sqlArgs, filter CatalogFilter) string {
	if len(filter.CreditVoucherIDs) == 0 {
		return ""
	}
	return ` OR EXISTS (
            SELECT 1
            FROM report_vouchers held_rv
            INNER JOIN vouchers held_v ON held_v.id = held_rv.voucher_id AND held_v.listing_status = 'approved'
            WHERE held_rv.report_id = r.id
                AND held_rv.voucher_id = ANY(` + args.bind(voucherIDsParam(filter.CreditVoucherIDs)) + `::BIGINT[])
        )`
}

// reportCursorPredicate returns the feed's keyset comparison.
//
// A row comparison rather than a single column: `(updated_at, id) < ($1, $2)` is what makes
// the pair a total order. Comparing only `updated_at` would drop or repeat every row sharing
// a timestamp, and comparing only `id` would order the feed differently than it displays.
func reportCursorPredicate(args *sqlArgs, cursor ReportCursor, hasCursor bool) string {
	if !hasCursor {
		return ""
	}
	updatedAt := args.bind(cursor.UpdatedAt)
	id := args.bind(cursor.ID)
	return "(r.updated_at, r.id) < (" + updatedAt + ", " + id + ")"
}

func reportDistanceExpression(lat, lng, originLat, originLng string) string {
	return `2 * 6371008.8 * asin(sqrt(least(1.0, greatest(0.0,
            power(sin(radians(` + lat + ` - ` + originLat + `::float8) / 2), 2) +
            cos(radians(` + originLat + `::float8)) * cos(radians(` + lat + `)) *
            power(sin(radians(` + lng + ` - ` + originLng + `::float8) / 2), 2)
        ))))`
}

func reportSortedCursorPredicate(args *sqlArgs, cursor ReportCursor, hasCursor bool) string {
	if !hasCursor {
		return ""
	}
	distance := args.bind(cursor.Distance)
	updatedAt := args.bind(cursor.UpdatedAt)
	id := args.bind(cursor.ID)
	return "(c.distance_meters > " + distance +
		" OR (c.distance_meters = " + distance +
		" AND (c.updated_at, c.id) < (" + updatedAt + ", " + id + ")))"
}

func composeNearestReportPage(
	filter CatalogFilter,
	cursor ReportCursor,
	hasCursor bool,
	limit uint64,
) composed {
	args := &sqlArgs{}
	originLat := args.bind(filter.SortOrigin.Lat)
	originLng := args.bind(filter.SortOrigin.Lng)
	distance := reportDistanceExpression("r.geo_lat", "r.geo_lng", originLat, originLng)

	candidates := `WITH candidates AS MATERIALIZED (
    SELECT r.id, r.updated_at, ` + distance + ` AS distance_meters
    FROM reports r` + whereClause(
		"r.status = 'APPROVED' AND r.listing_status = 'approved' AND NOT r.regional_retired AND NOT account_retiring(r.author_address)",
		"r.geo_lat BETWEEN -90 AND 90 AND r.geo_lng BETWEEN -180 AND 180",
		catalogBoundsPredicate(args, filter.Bounds, "r.geo_lat", "r.geo_lng"),
		ownerPredicate(args, "r.author_address", filter),
		reportSearchPredicate(args, filter),
		reportTagPredicate(args, filter),
		reportVoucherPredicate(args, filter),
		reportPoolPredicate(args, filter),
		reportCreditablePoolPredicate(args, filter),
	) + `
),
page AS MATERIALIZED (
    SELECT c.id, c.distance_meters
    FROM candidates c` + whereClause(reportSortedCursorPredicate(args, cursor, hasCursor)) + `
    ORDER BY c.distance_meters ASC, c.updated_at DESC, c.id DESC
    LIMIT ` + args.bind(limit) + `
)
SELECT ` + reportSummaryColumns + `,
    page.distance_meters AS distance_meters
FROM reports r
INNER JOIN page ON page.id = r.id
ORDER BY page.distance_meters ASC, r.updated_at DESC, r.id DESC;`

	return composed{sql: candidates, args: args.values}
}

// composeReportPage builds one filtered report page.
//
// The match set is materialized before ordering and limiting, for the reason migration 011
// measured on the voucher catalog: adding the keyset predicate to a query already ordered and
// limited makes the feed index look like it serves the filter, the ordering, and the early
// abort at once, so the planner takes it and demotes the search to a row filter over the whole
// table. Materializing keeps the trigram index driving.
//
// Without a term the direct shape is kept: with no search predicate the feed's existing
// (updated_at, id) index walk is the correct plan, and materializing would force every
// candidate to be collected before the limit could apply.
func composeReportPage(
	filter CatalogFilter,
	cursor ReportCursor,
	hasCursor bool,
	limit uint64,
) composed {
	if filter.SortOrigin != nil {
		return composeNearestReportPage(filter, cursor, hasCursor, limit)
	}
	args := &sqlArgs{}

	if filter.Term == "" {
		body := reportProjection +
			whereClause(
				"r.status = 'APPROVED' AND r.listing_status = 'approved' AND NOT r.regional_retired AND NOT account_retiring(r.author_address)",
				catalogBoundsPredicate(args, filter.Bounds, "r.geo_lat", "r.geo_lng"),
				nearbyPredicate(args, filter.Nearby, "r.geo_lat", "r.geo_lng"),
				ownerPredicate(args, "r.author_address", filter),
				reportPostedAfterPredicate(args, filter),
				reportTimingPredicate(filter),
				reportTagPredicate(args, filter),
				reportVoucherPredicate(args, filter),
				reportPoolPredicate(args, filter),
				reportCreditablePoolPredicate(args, filter),
				reportCursorPredicate(args, cursor, hasCursor),
			) +
			"\nORDER BY r.updated_at DESC, r.id DESC" +
			"\nLIMIT " + args.bind(limit) + ";"
		return composed{sql: body, args: args.values}
	}

	// Search shape: let the trigram index build the match set, then page it.
	matches := "WITH matches AS MATERIALIZED (\n" +
		"    SELECT r.id, r.updated_at\n" +
		"    FROM reports r" +
		whereClause(
			"r.status = 'APPROVED' AND r.listing_status = 'approved' AND NOT r.regional_retired AND NOT account_retiring(r.author_address)",
			catalogBoundsPredicate(args, filter.Bounds, "r.geo_lat", "r.geo_lng"),
			nearbyPredicate(args, filter.Nearby, "r.geo_lat", "r.geo_lng"),
			ownerPredicate(args, "r.author_address", filter),
			reportPostedAfterPredicate(args, filter),
			reportTimingPredicate(filter),
			reportSearchPredicate(args, filter),
			reportTagPredicate(args, filter),
			reportVoucherPredicate(args, filter),
			reportPoolPredicate(args, filter),
			reportCreditablePoolPredicate(args, filter),
		) +
		"\n),\npage AS MATERIALIZED (\n" +
		"    SELECT m.id\n" +
		"    FROM matches m" +
		whereClause(reportPageCursorPredicate(args, cursor, hasCursor)) +
		"\n    ORDER BY m.updated_at DESC, m.id DESC" +
		"\n    LIMIT " + args.bind(limit) +
		"\n)\n"

	// The projection joins back to `reports`, so it keeps its `r` alias and filters to the
	// paged ids.
	return composed{
		sql: matches + reportProjection +
			"\nINNER JOIN page ON page.id = r.id" +
			"\nORDER BY r.updated_at DESC, r.id DESC;",
		args: args.values,
	}
}

// reportPageCursorPredicate is the keyset comparison against the materialized match set, whose
// alias is `m` rather than `r`.
func reportPageCursorPredicate(args *sqlArgs, cursor ReportCursor, hasCursor bool) string {
	if !hasCursor {
		return ""
	}
	updatedAt := args.bind(cursor.UpdatedAt)
	id := args.bind(cursor.ID)
	return "(m.updated_at, m.id) < (" + updatedAt + ", " + id + ")"
}

// composeReportTagCounts counts, per tag, how many reports the current filter leaves under it.
//
// Disjunctive, like every other facet here: the candidate set carries the search term but
// deliberately omits the tag filter, so selecting one tag does not zero every other tag's
// count and the user can always broaden their selection.
func composeReportTagCounts(filter CatalogFilter) composed {
	args := &sqlArgs{}

	sql := `WITH candidates AS MATERIALIZED (
    SELECT r.id
    FROM reports r` +
		whereClause(
			"r.status = 'APPROVED' AND r.listing_status = 'approved' AND NOT r.regional_retired AND NOT account_retiring(r.author_address)",
			catalogBoundsPredicate(args, filter.Bounds, "r.geo_lat", "r.geo_lng"),
			nearbyPredicate(args, filter.Nearby, "r.geo_lat", "r.geo_lng"),
			reportPostedAfterPredicate(args, filter),
			reportTimingPredicate(filter),
			reportSearchPredicate(args, filter),
			reportVoucherPredicate(args, filter),
			reportPoolPredicate(args, filter),
			reportCreditablePoolPredicate(args, filter),
		) + `
)
SELECT rt.tag_value AS tag_value,
    COUNT(*) AS match_count
FROM candidates c
INNER JOIN report_tags rt ON rt.report_id = c.id
GROUP BY rt.tag_value;`

	return composed{sql: sql, args: args.values}
}

// composeReportVoucherCounts returns the voucher options that occur under the
// current search and tag filters. It deliberately omits the selected voucher
// reducer, making the counts disjunctive within this facet.
func composeReportVoucherCounts(filter CatalogFilter) composed {
	args := &sqlArgs{}

	sql := `WITH candidates AS MATERIALIZED (
    SELECT r.id
    FROM reports r` +
		whereClause(
			"r.status = 'APPROVED' AND r.listing_status = 'approved' AND NOT r.regional_retired AND NOT account_retiring(r.author_address)",
			catalogBoundsPredicate(args, filter.Bounds, "r.geo_lat", "r.geo_lng"),
			nearbyPredicate(args, filter.Nearby, "r.geo_lat", "r.geo_lng"),
			ownerPredicate(args, "r.author_address", filter),
			reportPostedAfterPredicate(args, filter),
			reportTimingPredicate(filter),
			reportSearchPredicate(args, filter),
			reportTagPredicate(args, filter),
			reportPoolPredicate(args, filter),
			reportCreditablePoolPredicate(args, filter),
		) + `
)
SELECT v.id, v.chain_id, v.address, COALESCE(v.display_name, v.name) AS name, v.symbol, v.display_symbol,
    COUNT(*) AS match_count
FROM candidates c
INNER JOIN report_vouchers rv ON rv.report_id = c.id
INNER JOIN vouchers v ON v.id = rv.voucher_id AND v.listing_status = 'approved'
GROUP BY v.id, v.display_name, v.chain_id, v.address, v.name, v.symbol, v.display_symbol
ORDER BY lower(COALESCE(v.display_name, v.name)), v.id;`

	return composed{sql: sql, args: args.values}
}

func composeReportPoolCounts(filter CatalogFilter) composed {
	args := &sqlArgs{}
	sql := `WITH candidates AS MATERIALIZED (
    SELECT r.id
    FROM reports r` +
		whereClause(
			"r.status = 'APPROVED' AND r.listing_status = 'approved' AND NOT r.regional_retired AND NOT account_retiring(r.author_address)",
			catalogBoundsPredicate(args, filter.Bounds, "r.geo_lat", "r.geo_lng"),
			nearbyPredicate(args, filter.Nearby, "r.geo_lat", "r.geo_lng"),
			reportPostedAfterPredicate(args, filter),
			reportTimingPredicate(filter),
			reportSearchPredicate(args, filter),
			reportTagPredicate(args, filter),
			reportVoucherPredicate(args, filter),
			reportCreditablePoolPredicate(args, filter),
		) + `
), relationships AS (
    SELECT c.id AS report_id, rp.pool_id
    FROM candidates c
    INNER JOIN report_pools rp ON rp.report_id = c.id
    UNION
    SELECT c.id AS report_id, pt.pool_id
    FROM candidates c
    INNER JOIN report_vouchers rv ON rv.report_id = c.id
    INNER JOIN vouchers v ON v.id = rv.voucher_id AND v.active AND v.listing_status = 'approved'
    INNER JOIN pool_tokens pt ON pt.voucher_id = v.id AND pt.is_allowed
)
SELECT p.id, p.chain_id, p.address, COALESCE(p.display_name, p.name) AS name, p.symbol,
    COUNT(DISTINCT relationships.report_id) AS match_count
FROM relationships
INNER JOIN pools p ON p.id = relationships.pool_id AND p.listing_status = 'approved'
GROUP BY p.id, p.display_name, p.chain_id, p.address, p.name, p.symbol
ORDER BY lower(COALESCE(p.display_name, p.name)), p.id;`
	return composed{sql: sql, args: args.values}
}

// ListReportsFiltered returns one page of the approved report feed.
//
// With no active filter it delegates to the existing static statements, so the feed's measured
// plans are untouched.
func (pg *Pg) ListReportsFiltered(
	ctx context.Context,
	tx pgx.Tx,
	filter CatalogFilter,
	cursor ReportCursor,
	hasCursor bool,
	limit uint64,
) ([]Report, error) {
	if !filter.Active() {
		if hasCursor {
			return pg.ListReportsNext(ctx, tx, cursor, limit)
		}
		return pg.ListReports(ctx, tx, limit)
	}

	query := composeReportPage(filter, cursor, hasCursor, limit)

	var reports []Report
	if err := pgxscan.Select(ctx, tx, &reports, query.sql, query.args...); err != nil {
		return nil, err
	}
	return reports, nil
}

// ListReportTagFacets returns the direct report tag facet for the current search.
//
// Reports have no viewport, so the filter is the only narrowing dimension — the same shape as
// the pool facet.
func (pg *Pg) ListReportTagFacets(
	ctx context.Context,
	tx pgx.Tx,
	filter CatalogFilter,
) ([]TagFacet, error) {
	return pg.listTagFacets(ctx, tx,
		composeReportTagCounts(filter),
		pg.queries.ListReportTagVocabulary,
		filter.Active(),
		filter.Tags,
	)
}

// ListReportVoucherFacets returns relationship-scoped voucher choices for the
// current report search and tag filters.
func (pg *Pg) ListReportVoucherFacets(
	ctx context.Context,
	tx pgx.Tx,
	filter CatalogFilter,
) ([]VoucherFacet, error) {
	query := composeReportVoucherCounts(filter)
	var facets []VoucherFacet
	if err := pgxscan.Select(ctx, tx, &facets, query.sql, query.args...); err != nil {
		return nil, err
	}
	return facets, nil
}

func (pg *Pg) ListReportPoolFacets(
	ctx context.Context,
	tx pgx.Tx,
	filter CatalogFilter,
) ([]PoolFacet, error) {
	query := composeReportPoolCounts(filter)
	var facets []PoolFacet
	if err := pgxscan.Select(ctx, tx, &facets, query.sql, query.args...); err != nil {
		return nil, err
	}
	return facets, nil
}
