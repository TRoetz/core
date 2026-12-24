package handlers

import (
	"net/http"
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
		assets, _, err := h.assetService.ListAssets(user.ID, set.ID, repository.AssetListFilter{Search: q, Limit: perSetLimit}, "")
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
