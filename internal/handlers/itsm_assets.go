package handlers

import (
	"net/http"
	"strconv"
	"strings"

	"windshift/internal/models"
	"windshift/internal/repository"
)

// SearchAssets powers the CMDB picker on the ticket form: a keyword search
// over the configuration items the caller may view. Visibility reuses the
// asset application service (per-set asset.view, global asset.manage /
// system.admin), so an itsm.view holder only ever sees assets from sets they
// already have asset access to; callers without asset access get an empty
// list rather than an error.
func (h *ITSMHandler) SearchAssets(w http.ResponseWriter, r *http.Request) {
	user, ok := RequireAuth(w, r)
	if !ok {
		return
	}
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	// Optional CMDB scope: when the form files under a ticket type that has
	// attached asset types / categories, the picker only offers matching CIs.
	var scopeTypeIDs, scopeCategoryIDs []int
	if rawTT := strings.TrimSpace(r.URL.Query().Get("ticket_type_id")); rawTT != "" {
		ttID, err := strconv.Atoi(rawTT)
		if err != nil || ttID <= 0 {
			respondBadRequest(w, r, "ticket_type_id must be a positive integer")
			return
		}
		at, ac, err := h.itsmTicketTypeAssetRefs(r.Context(), ttID)
		if err != nil {
			respondInternalError(w, r, err)
			return
		}
		for _, ref := range at {
			scopeTypeIDs = append(scopeTypeIDs, ref.ID)
		}
		for _, ref := range ac {
			scopeCategoryIDs = append(scopeCategoryIDs, ref.ID)
		}
	}
	options := []models.ITSMAssetOption{}
	if q == "" || h.assetService == nil {
		respondJSONOK(w, options)
		return
	}

	sets, err := h.assetService.ListSets(user.ID)
	if err != nil {
		respondInternalError(w, r, err)
		return
	}

	const perSetLimit = 8
	const totalLimit = 25
	for _, set := range sets {
		if len(options) >= totalLimit {
			break
		}
		assets, _, err := h.assetService.ListAssets(user.ID, set.ID, repository.AssetListFilter{Search: q, Limit: perSetLimit, AssetTypeIDs: scopeTypeIDs, CategoryIDs: scopeCategoryIDs}, "")
		if err != nil {
			// A set the caller cannot view fails its permission check; the
			// picker skips it instead of failing the whole search.
			continue
		}
		for _, a := range assets {
			options = append(options, models.ITSMAssetOption{
				ID:         a.ID,
				Title:      a.Title,
				AssetTag:   a.AssetTag,
				SetName:    a.SetName,
				StatusName: a.StatusName,
			})
			if len(options) >= totalLimit {
				break
			}
		}
	}

	respondJSONOK(w, options)
}

// PublicSearchAssets powers the CMDB picker on the public intake form. It is
// deliberately narrower than the staff SearchAssets to keep the anonymous
// surface minimal:
//   - only reachable while the public page is enabled (404 otherwise);
//   - requires a ticket type that has CMDB scope attached; unscoped types get
//     an empty list back so anonymous visitors cannot enumerate the CMDB;
//   - returns id, title and asset_tag only (no set/status metadata), capped
//     at 25 rows like the staff picker.
func (h *ITSMHandler) PublicSearchAssets(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	cfg, err := h.itsmLoadConfig(ctx)
	if err != nil {
		respondInternalError(w, r, err)
		return
	}
	if !cfg.PublicEnabled {
		respondNotFound(w, r, "public ITSM intake")
		return
	}

	ttID, err := strconv.Atoi(strings.TrimSpace(r.URL.Query().Get("ticket_type_id")))
	if err != nil || ttID <= 0 {
		respondBadRequest(w, r, "ticket_type_id is required")
		return
	}

	options := []models.ITSMAssetOption{}
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if q == "" {
		respondJSONOK(w, options)
		return
	}

	var active bool
	if err := h.db.QueryRowContext(ctx, `SELECT is_active FROM itsm_ticket_types WHERE id = ?`, ttID).Scan(&active); err != nil {
		if isNotFound(err) {
			respondNotFound(w, r, "Ticket type")
			return
		}
		respondInternalError(w, r, err)
		return
	}
	if !active {
		respondJSONOK(w, options)
		return
	}

	at, ac, err := h.itsmTicketTypeAssetRefs(ctx, ttID)
	if err != nil {
		respondInternalError(w, r, err)
		return
	}
	if len(at) == 0 && len(ac) == 0 {
		// Unscoped ticket type: never expose the whole CMDB anonymously.
		respondJSONOK(w, options)
		return
	}

	typePlaceholders := make([]string, 0, len(at))
	args := make([]any, 0, len(at)+len(ac)+2)
	for _, ref := range at {
		typePlaceholders = append(typePlaceholders, "?")
		args = append(args, ref.ID)
	}
	categoryPlaceholders := make([]string, 0, len(ac))
	for _, ref := range ac {
		categoryPlaceholders = append(categoryPlaceholders, "?")
		args = append(args, ref.ID)
	}

	scopeClause := "asset_type_id IN (" + strings.Join(typePlaceholders, ", ") + ")"
	if len(categoryPlaceholders) > 0 {
		scopeClause += " OR category_id IN (" + strings.Join(categoryPlaceholders, ", ") + ")"
	}
	like := "%" + q + "%"
	args = append(args, like, like)

	rows, err := h.db.QueryContext(ctx, `
		SELECT id, title, COALESCE(asset_tag, '') FROM assets
		WHERE (`+scopeClause+`)
		  AND (title LIKE ? OR COALESCE(asset_tag, '') LIKE ?)
		ORDER BY title
		LIMIT 25`, args...)
	if err != nil {
		respondInternalError(w, r, err)
		return
	}
	defer rows.Close()
	for rows.Next() {
		var opt models.ITSMAssetOption
		if err := rows.Scan(&opt.ID, &opt.Title, &opt.AssetTag); err != nil {
			respondInternalError(w, r, err)
			return
		}
		options = append(options, opt)
	}
	if err := rows.Err(); err != nil {
		respondInternalError(w, r, err)
		return
	}
	respondJSONOK(w, options)
}
