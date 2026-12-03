package api

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/cosmo-local-credit/clc-core/internal/store"
	apiresp "github.com/cosmo-local-credit/clc-core/pkg/api"
	"github.com/jackc/pgx/v5"
	"github.com/labstack/echo/v5"
)

type (
	curatedValidationError string
)

var (
	errCuratedOwner   = errors.New("only the catalog owner may delete this catalog")
	errCuratedEditor  = errors.New("only the catalog owner or an administrator may change this catalog")
	errCuratedHandled = errors.New("catalog response already written")
)

func (e curatedValidationError) Error() string { return string(e) }

// All catalog reads and writes are bounded transactions. Public detail is not
// radius-gated; only an explicitly nearby list resolves the saved viewer origin.
func (a *API) curatedResponse(c *echo.Context, run func(pgx.Tx) (map[string]any, error)) error {
	ctx := c.Request().Context()
	tx, err := a.store.Pool().Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if err = a.store.SetCatalogStatementTimeout(ctx, tx); err != nil {
		return err
	}
	result, err := run(tx)
	if err != nil {
		if errors.Is(err, errCuratedHandled) {
			return nil
		}
		var validation curatedValidationError
		if errors.As(err, &validation) {
			return respondCatalogSearchError(c, err)
		}
		if errors.Is(err, errCuratedOwner) || errors.Is(err, errCuratedEditor) {
			return handleForbiddenError(c, err.Error())
		}
		return handleResourceLimitError(c, err)
	}
	if err = tx.Commit(ctx); err != nil {
		return handlePostgresError(c, err)
	}
	if c.Response().Header().Get("Cache-Control") == "" {
		setPrivateNoStore(c)
	}
	return c.JSON(http.StatusOK, apiresp.OKResponse{Ok: true, Result: result})
}

func curatedID(raw string) (uint64, error) {
	id, err := strconv.ParseUint(raw, 10, 31)
	if err != nil || id == 0 {
		return 0, curatedValidationError("id must be a positive integer")
	}
	return id, nil
}
func curatedPageSize(c *echo.Context) (uint64, error) {
	raw := c.QueryParam("perPage")
	if raw == "" {
		return 20, nil
	}
	size, err := strconv.ParseUint(raw, 10, 8)
	if err != nil || size == 0 || size > 100 {
		return 0, curatedValidationError("perPage must be between 1 and 100")
	}
	return size, nil
}
func curatedCursor(raw, origin string) (store.CuratedCatalogCursor, error) {
	var cursor store.CuratedCatalogCursor
	if raw == "" {
		return cursor, nil
	}
	if len(raw) > 1024 {
		return cursor, curatedValidationError("invalid catalog cursor")
	}
	bytes, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return cursor, curatedValidationError("invalid catalog cursor")
	}
	err = json.Unmarshal(bytes, &cursor)
	if err != nil || cursor.ID == 0 || cursor.ID > math.MaxInt32 || cursor.Origin != origin ||
		math.IsNaN(cursor.Distance) || math.IsInf(cursor.Distance, 0) || cursor.Distance < 0 {
		return cursor, curatedValidationError("catalog cursor does not match this list and location; restart pagination")
	}
	return cursor, nil
}
func encodeCuratedCursor(cursor store.CuratedCatalogCursor) string {
	data, _ := json.Marshal(cursor)
	return base64.RawURLEncoding.EncodeToString(data)
}
func curatedOrigin(user uint64, location *store.CatalogLocation, term string) string {
	if location == nil && term == "" {
		return "public"
	}
	lat, lng := 0.0, 0.0
	if location != nil {
		lat, lng = location.Lat, location.Lng
	}
	sum := sha256.Sum256(fmt.Appendf(nil, "%d:%t:%.17g:%.17g:%s", user, location != nil, lat, lng, term))
	return hex.EncodeToString(sum[:])
}
func validateCuratedWrite(w *store.CuratedCatalogWrite) error {
	w.Name = strings.TrimSpace(w.Name)
	w.Description = strings.TrimSpace(w.Description)
	w.LocationName = strings.TrimSpace(w.LocationName)
	if utf8.RuneCountInString(w.Name) < 1 || utf8.RuneCountInString(w.Name) > 120 {
		return curatedValidationError("name must contain 1 to 120 characters")
	}
	if utf8.RuneCountInString(w.Description) > 500 {
		return curatedValidationError("description must contain at most 500 characters")
	}
	if utf8.RuneCountInString(w.LocationName) < 1 || utf8.RuneCountInString(w.LocationName) > 200 {
		return curatedValidationError("locationName must contain 1 to 200 characters")
	}
	if len(w.Tags) > store.CatalogMaxTags {
		return store.ErrCatalogTooManyTags
	}
	if _, err := store.NewCatalogLocation(w.GeoLat, w.GeoLng); err != nil {
		return curatedValidationError("valid geoLat and geoLng are required")
	}
	if w.ImageURL != nil && strings.TrimSpace(*w.ImageURL) == "" {
		w.ImageURL = nil
	}
	if w.ImageURL != nil {
		parsed, err := url.Parse(*w.ImageURL)
		if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") || strings.ContainsAny(*w.ImageURL, " \t\r\n") {
			return curatedValidationError("imageUrl must be an absolute http or https URL")
		}
	}
	return nil
}
func (a *API) requireCuratedOwner(c *echo.Context, tx pgx.Tx, id uint64) error {
	owner, err := a.store.LockCuratedCatalog(c.Request().Context(), tx, id)
	if err != nil {
		return err
	}
	caller, _, _ := getUserClaims(c)
	if caller == 0 || caller != owner {
		return errCuratedOwner
	}
	return nil
}

func (a *API) requireCuratedEditor(c *echo.Context, tx pgx.Tx, resource store.RegionalResource, lat, lng *float64, write bool) error {
	_, address, role := getUserClaims(c)
	if strings.EqualFold(address, listingOwner(resource.Owner)) || store.IsAdministrativeRole(role) {
		return nil
	}
	allowed, err := a.mayManageRegionalLocation(c, tx, store.ListingCatalog, resource.Ref, lat, lng, write)
	if err != nil && !errors.Is(err, errRegionalEditScope) {
		return err
	}
	if !allowed {
		return errCuratedEditor
	}
	return nil
}

func (a *API) curatedCatalogEditHandler(c *echo.Context) error {
	setPrivateNoStore(c)
	id, err := curatedID(c.Param("id"))
	if err != nil {
		return respondCatalogSearchError(c, err)
	}
	return a.curatedResponse(c, func(tx pgx.Tx) (map[string]any, error) {
		ctx := c.Request().Context()
		resource, err := a.store.RegionalResource(ctx, tx, store.ListingCatalog, strconv.FormatUint(id, 10), a.chainID, false)
		if err != nil {
			return nil, err
		}
		if err := a.requireCuratedEditor(c, tx, resource, nil, nil, false); err != nil {
			return nil, err
		}
		row, err := a.store.GetCuratedCatalog(ctx, tx, id)
		return map[string]any{"catalog": row, "listingStatus": resource.Status}, err
	})
}

func (a *API) curatedCatalogListHandler(c *echo.Context) error {
	size, err := curatedPageSize(c)
	if err != nil {
		return respondCatalogSearchError(c, err)
	}
	nearby := c.QueryParam("nearby")
	if nearby != "" && nearby != "true" && nearby != "false" {
		return respondCatalogSearchError(c, errors.New("nearby must be true or false"))
	}
	search, err := parseMarketDiscoverySearch(c)
	if err != nil {
		return respondCatalogSearchError(c, err)
	}
	credit, handled, err := a.resolveCreditDepth(c, len(search.poolRefs) > 0)
	if handled {
		return err
	}
	search.credit = credit
	return a.curatedResponse(c, func(tx pgx.Tx) (map[string]any, error) {
		ctx := c.Request().Context()
		caller, address, _ := getUserClaims(c)
		var location *store.CatalogLocation
		if nearby == "true" {
			user, readErr := a.store.GetUserByAddress(ctx, tx, address)
			if readErr != nil {
				return nil, readErr
			}
			location, readErr = store.NewCatalogLocation(user.GeoLat, user.GeoLng)
			if readErr != nil {
				return nil, curatedValidationError(readErr.Error())
			}
		}
		if handled, readErr := a.rejectUnknownTags(c, tx, search.filter.Tags); handled || readErr != nil {
			if readErr != nil {
				return nil, readErr
			}
			return nil, errCuratedHandled
		}
		if handled, readErr := a.resolvePoolFilter(c, tx, &search); handled || readErr != nil {
			if readErr != nil {
				return nil, readErr
			}
			return nil, errCuratedHandled
		}
		origin := curatedOrigin(caller, location, fmt.Sprintf("%s:%v:%d:%v:%v", search.filter.Term, search.filter.Tags, search.filter.TagMatch, search.filter.PoolIDs, search.filter.Bounds))
		cursor, readErr := curatedCursor(c.QueryParam("cursor"), origin)
		if readErr != nil {
			return nil, readErr
		}
		rows, readErr := a.store.ListCuratedCatalogs(ctx, tx, 0, search.filter, location, cursor, size+1)
		if readErr != nil {
			return nil, readErr
		}
		var next *string
		if uint64(len(rows)) > size {
			rows = rows[:size]
			last := rows[len(rows)-1]
			distance := 0.0
			if last.DistanceMeters != nil {
				distance = *last.DistanceMeters
			}
			token := encodeCuratedCursor(store.CuratedCatalogCursor{ID: last.ID, Distance: distance, Origin: origin})
			next = &token
		}
		result := map[string]any{"catalogs": rows, "nextCursor": next}
		if search.facets && cursor.ID == 0 {
			facets, facetErr := a.store.ListCuratedCatalogTagFacets(ctx, tx, 0, search.filter, location)
			if facetErr != nil {
				return nil, facetErr
			}
			result["tagFacets"] = facets
		}
		return result, nil
	})
}
func (a *API) myCuratedCatalogsHandler(c *echo.Context) error {
	const (
		// Page size is a read limit, not the user's catalog creation allowance.
		pageSize = 100
		// No search or distance filter. SQL still filters by the owner ID.
		cursorOrigin = "public"
	)

	return a.curatedResponse(c, func(tx pgx.Tx) (map[string]any, error) {
		ownerID, _, _ := getUserClaims(c)
		cursor, err := curatedCursor(c.QueryParam("cursor"), cursorOrigin)
		if err != nil {
			return nil, err
		}

		// Read one extra catalog to determine whether another page exists.
		catalogs, err := a.store.ListCuratedCatalogs(c.Request().Context(), tx, ownerID, store.CatalogFilter{}, nil, cursor, pageSize+1)
		if err != nil {
			return nil, err
		}

		var nextCursor *string
		if len(catalogs) > pageSize {
			catalogs = catalogs[:pageSize]
			lastCatalog := catalogs[len(catalogs)-1]
			token := encodeCuratedCursor(store.CuratedCatalogCursor{ID: lastCatalog.ID, Origin: cursorOrigin})
			nextCursor = &token
		}
		return map[string]any{"catalogs": catalogs, "nextCursor": nextCursor}, nil
	})
}
func (a *API) curatedCatalogDetailHandler(c *echo.Context) error {
	id, err := curatedID(c.Param("id"))
	if err != nil {
		return respondCatalogSearchError(c, err)
	}
	return a.curatedResponse(c, func(tx pgx.Tx) (map[string]any, error) {
		row, err := a.store.GetPublicCuratedCatalog(c.Request().Context(), tx, id)
		return map[string]any{"catalog": row}, err
	})
}
func (a *API) curatedCatalogSaveHandler(c *echo.Context) error {
	var id uint64
	var err error
	if c.Request().Method == http.MethodPut {
		id, err = curatedID(c.Param("id"))
		if err != nil {
			return respondCatalogSearchError(c, err)
		}
	}
	var write store.CuratedCatalogWrite
	if err = c.Bind(&write); err != nil {
		return handleBindError(c, err)
	}
	if err = validateCuratedWrite(&write); err != nil {
		return respondCatalogSearchError(c, err)
	}
	err = a.curatedResponse(c, func(tx pgx.Tx) (map[string]any, error) {
		ctx := c.Request().Context()
		if err := a.store.LockListingPolicy(ctx, tx); err != nil {
			return nil, err
		}
		var resource store.RegionalResource
		var editVersion string
		listingStatus := store.ListingApproved
		if id != 0 {
			resource, err = a.store.RegionalResource(ctx, tx, store.ListingCatalog, strconv.FormatUint(id, 10), a.chainID, true)
			if err != nil {
				return nil, err
			}
			if err := a.requireCuratedEditor(c, tx, resource, write.GeoLat, write.GeoLng, true); err != nil {
				return nil, err
			}
			listingStatus = resource.Status
		}
		tags, handled, tagErr := a.ensureTokenTags(c, tx, write.Tags)
		if handled {
			if tagErr != nil {
				return nil, tagErr
			}
			return nil, errCuratedHandled
		}
		if id == 0 {
			owner, _, role := getUserClaims(c)
			if !store.IsAdministrativeRole(role) {
				if err := a.store.CheckUserResourceLimit(ctx, tx, owner, "catalogs"); err != nil {
					return nil, err
				}
			}
			id, err = a.store.CreateCuratedCatalog(ctx, tx, owner, write)
			if err != nil {
				return nil, err
			}
			if err = a.store.ReplaceCuratedCatalogTags(ctx, tx, id, tags); err != nil {
				return nil, err
			}
			listingStatus, err = a.beginRegionalResourceListing(c, tx, store.ListingCatalog, id, strconv.FormatUint(id, 10), write.GeoLat, write.GeoLng)
		} else {
			write.Tags = tags
			editVersion, handled, err = a.saveRegionalEdit(c, tx, resource,
				regionalEditPayload{Catalog: &write}, write.ListingEditVersion)
			if handled && err == nil {
				return nil, errCuratedHandled
			}
		}
		if err != nil {
			return nil, err
		}
		row, readErr := a.store.GetCuratedCatalog(ctx, tx, id)
		result := map[string]any{"catalog": row, "listingStatus": listingStatus}
		if editVersion != "" {
			result["submittedEditVersion"] = editVersion
		}
		return result, readErr
	})
	if err == nil {
		a.marketMapCache.clear()
	}
	return err
}

func (a *API) curatedCatalogDeleteHandler(c *echo.Context) error {
	id, err := curatedID(c.Param("id"))
	if err != nil {
		return respondCatalogSearchError(c, err)
	}
	err = a.curatedResponse(c, func(tx pgx.Tx) (map[string]any, error) {
		if ownerErr := a.requireCuratedOwner(c, tx, id); ownerErr != nil {
			return nil, ownerErr
		}
		if deleteErr := a.store.DeleteCuratedCatalog(c.Request().Context(), tx, id); deleteErr != nil {
			return nil, deleteErr
		}
		return map[string]any{"catalogId": strconv.FormatUint(id, 10)}, nil
	})
	if err == nil {
		a.marketMapCache.clear()
	}
	return err
}

func (a *API) curatedMembersHandler(c *echo.Context) error {
	id, err := curatedID(c.Param("id"))
	if err != nil {
		return respondCatalogSearchError(c, err)
	}
	size, err := curatedPageSize(c)
	if err != nil {
		return respondCatalogSearchError(c, err)
	}
	voucher := strings.HasSuffix(c.Path(), "/vouchers")
	origin := fmt.Sprintf("members:%d:%t", id, voucher)
	cursor, err := curatedCursor(c.QueryParam("cursor"), origin)
	if err != nil {
		return respondCatalogSearchError(c, err)
	}
	return a.curatedResponse(c, func(tx pgx.Tx) (map[string]any, error) {
		ctx := c.Request().Context()
		if _, readErr := a.store.GetPublicCuratedCatalog(ctx, tx, id); readErr != nil {
			return nil, readErr
		}
		rows, readErr := a.store.ListCuratedMembers(ctx, tx, id, voucher, cursor.ID, size+1)
		if readErr != nil {
			return nil, readErr
		}
		var next *string
		if uint64(len(rows)) > size {
			rows = rows[:size]
			token := encodeCuratedCursor(store.CuratedCatalogCursor{ID: rows[len(rows)-1].ID, Origin: origin})
			next = &token
		}
		return map[string]any{"items": rows, "nextCursor": next}, nil
	})
}
func (a *API) curatedMembershipHandler(c *echo.Context) error {
	id, err := curatedID(c.Param("id"))
	if err != nil {
		return respondCatalogSearchError(c, err)
	}
	voucher := c.Param("voucherId") != ""
	raw := c.Param("poolId")
	if voucher {
		raw = c.Param("voucherId")
	}
	if c.Request().Method == http.MethodGet {
		kind := c.QueryParam("kind")
		if kind != "pool" && kind != "voucher" {
			return respondCatalogSearchError(c, errors.New("kind must be pool or voucher"))
		}
		voucher = kind == "voucher"
		raw = c.QueryParam("resourceId")
	}
	resource, err := curatedID(raw)
	if err != nil {
		return respondCatalogSearchError(c, err)
	}
	err = a.curatedResponse(c, func(tx pgx.Tx) (map[string]any, error) {
		ctx := c.Request().Context()
		write := c.Request().Method != http.MethodGet
		if write {
			if err := a.store.LockListingPolicy(ctx, tx); err != nil {
				return nil, err
			}
		}
		catalog, err := a.store.RegionalResource(ctx, tx, store.ListingCatalog, strconv.FormatUint(id, 10), a.chainID, write)
		if err != nil {
			return nil, err
		}
		if err := a.requireCuratedEditor(c, tx, catalog, catalog.Lat, catalog.Lng, write); err != nil {
			return nil, err
		}
		if write {
			version, handled, err := a.saveRegionalEdit(c, tx, catalog,
				regionalEditPayload{Membership: &regionalMembershipEdit{ID: resource, Voucher: voucher, Added: c.Request().Method == http.MethodPut}},
				c.QueryParam("listingEditVersion"))
			if handled && err == nil {
				return nil, errCuratedHandled
			}
			if err != nil {
				return nil, err
			}
			if version != "" {
				added, err := a.store.CuratedMembership(ctx, tx, id, voucher, resource)
				return map[string]any{"added": added, "submittedEditVersion": version}, err
			}
		}
		added, err := a.store.CuratedMembership(ctx, tx, id, voucher, resource)
		return map[string]any{"added": added}, err
	})
	if err == nil && c.Request().Method != http.MethodGet {
		a.marketMapCache.clear()
	}
	return err
}
