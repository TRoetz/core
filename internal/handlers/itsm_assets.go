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
