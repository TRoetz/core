package handlers

// ITSM phase 5: assignee-group + backlog-task picker options and the
// validation / item-filing helpers shared by ticket create and update.
//
// The backlog workspace picker is filtered per-caller through the shared
// permission service (the same source the v2 workspace list uses), so an
// itsm.view holder can only file backlog tasks into workspaces they may view.

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strings"

	"windshift/internal/models"
	"windshift/internal/services"
)

// SetPermissionService wires the permission service used to filter the
// backlog workspace picker (server.go); without it the picker is empty.
func (h *ITSMHandler) SetPermissionService(s *services.PermissionService) { h.permService = s }

// itsmGroupExists reports whether the group id references an existing group.
func (h *ITSMHandler) itsmGroupExists(ctx context.Context, id int) (bool, error) {
	var exists bool
	err := h.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM groups WHERE id = ?)`, id).Scan(&exists)
	return exists, err
}

// itsmBacklogEnabled reports the itsm.backlog_assignment_enabled toggle.
func (h *ITSMHandler) itsmBacklogEnabled(ctx context.Context) (bool, error) {
	v, err := h.itsmGetSetting(ctx, itsmSettingBacklogEnabled, "false")
	if err != nil {
		return false, err
	}
	return v == "true", nil
}

// itsmBacklogItemTypeAllowed validates that itemTypeID exists and may be
// filed in workspaceID, so a bad picker choice answers 400 before any row
// is written.
func (h *ITSMHandler) itsmBacklogItemTypeAllowed(ctx context.Context, workspaceID, itemTypeID int) error {
	var exists bool
	if err := h.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM item_types WHERE id = ?)`, itemTypeID).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		return errors.New("backlog_item_type_id does not reference an existing item type")
	}
	allowed, err := services.IsItemTypeAllowedInWorkspace(h.db, workspaceID, itemTypeID)
	if err != nil {
		return err
	}
	if !allowed {
		return errors.New("item type is not allowed in the target workspace")
	}
	return nil
}

// createITSMBacklogItem files the backlog task for a ticket: title /
// description / priority carry over from the ticket (the priority text
// resolves against the workspace's priority catalog), a nil itemTypeID falls
// back to the workspace default inside CreateItem, and the acting user is
// the creator.
func (h *ITSMHandler) createITSMBacklogItem(ctx context.Context, creatorID, workspaceID int, title, description, priority string, itemTypeID *int) (int64, error) {
	return services.CreateItemContext(ctx, h.db, services.ItemCreationParams{
		WorkspaceID: workspaceID,
		Title:       title,
		Description: description,
		Priority:    priority,
		ItemTypeID:  itemTypeID,
		CreatorID:   &creatorID,
	})
}

// respondITSMItemCreationError maps a backlog item creation failure: item
// type problems are client errors, anything else is internal.
func (h *ITSMHandler) respondITSMItemCreationError(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, services.ErrInvalidItemType) || errors.Is(err, services.ErrMissingItemType) {
		respondBadRequest(w, r, err.Error())
		return
	}
	respondInternalError(w, r, err)
}

// GetAssignOptions returns the ticket-form pickers: assignee groups with at
// least one active member (sorted by name) and their members, plus the
// backlog-task pickers — the workspaces the caller may view and the global
// item types — together with the itsm.backlog_assignment_enabled toggle.
func (h *ITSMHandler) GetAssignOptions(w http.ResponseWriter, r *http.Request) {
	user, ok := RequireAuth(w, r)
	if !ok {
		return
	}
	ctx := r.Context()

	out := models.ITSMAssignOptions{
		Groups:  []models.ITSMGroupOption{},
		Backlog: models.ITSMBacklogOptions{Workspaces: []models.ITSMBacklogWorkspaceOption{}, ItemTypes: []models.ITSMItemTypeOption{}},
	}

	// Groups sorted by name with their active members; the inner joins keep
	// groups without (active) members out of the picker entirely.
	groupRows, err := h.db.QueryContext(ctx, `
		SELECT g.id, g.name, u.id, COALESCE(u.first_name || ' ' || u.last_name, '')
		FROM groups g
		JOIN group_members gm ON gm.group_id = g.id
		JOIN users u ON u.id = gm.user_id AND COALESCE(u.is_active, true) = true
		ORDER BY g.name, g.id, u.id`)
	if err != nil {
		respondInternalError(w, r, err)
		return
	}
	defer groupRows.Close()
	var groupOrder []*models.ITSMGroupOption
	byGroup := map[int]*models.ITSMGroupOption{}
	for groupRows.Next() {
		var gid int
		var gname string
		var uid sql.NullInt64
		var uname string
		if err := groupRows.Scan(&gid, &gname, &uid, &uname); err != nil {
			respondInternalError(w, r, err)
			return
		}
		g, ok := byGroup[gid]
		if !ok {
			g = &models.ITSMGroupOption{ID: gid, Name: gname, Members: []models.ITSMGroupMemberOption{}}
			byGroup[gid] = g
			groupOrder = append(groupOrder, g)
		}
		if uid.Valid {
			g.Members = append(g.Members, models.ITSMGroupMemberOption{ID: int(uid.Int64), Name: uname})
		}
	}
	if err := groupRows.Err(); err != nil {
		respondInternalError(w, r, err)
		return
	}
	for _, g := range groupOrder {
		out.Groups = append(out.Groups, *g)
	}

	enabled, err := h.itsmBacklogEnabled(ctx)
	if err != nil {
		respondInternalError(w, r, err)
		return
	}
	out.Backlog.Enabled = enabled

	// Workspaces the caller may view (same permission-filtered source as the
	// v2 workspace list); system admins see every active workspace.
	wsIDs, err := GetAccessibleWorkspaceIDs(user, h.db, h.permService)
	if err != nil {
		respondInternalError(w, r, err)
		return
	}
	if len(wsIDs) > 0 {
		placeholders := strings.TrimSuffix(strings.Repeat("?,", len(wsIDs)), ",")
		args := make([]any, len(wsIDs))
		for i, id := range wsIDs {
			args[i] = id
		}
		wsRows, err := h.db.QueryContext(ctx, `
			SELECT id, name, COALESCE(key, '') FROM workspaces
			WHERE id IN (`+placeholders+`) ORDER BY name`, args...)
		if err != nil {
			respondInternalError(w, r, err)
			return
		}
		defer wsRows.Close()
		for wsRows.Next() {
			var ws models.ITSMBacklogWorkspaceOption
			if err := wsRows.Scan(&ws.ID, &ws.Name, &ws.Key); err != nil {
				respondInternalError(w, r, err)
				return
			}
			out.Backlog.Workspaces = append(out.Backlog.Workspaces, ws)
		}
		if err := wsRows.Err(); err != nil {
			respondInternalError(w, r, err)
			return
		}
	}

	// Global item types (the catalogue is workspace-independent). The
	// hierarchy_level = -1 rows are the generic subtask placeholder and are
	// not fileable.
	typeRows, err := h.db.QueryContext(ctx, `
		SELECT id, name FROM item_types
		WHERE hierarchy_level <> -1
		ORDER BY hierarchy_level, sort_order, name`)
	if err != nil {
		respondInternalError(w, r, err)
		return
	}
	defer typeRows.Close()
	for typeRows.Next() {
		var it models.ITSMItemTypeOption
		if err := typeRows.Scan(&it.ID, &it.Name); err != nil {
			respondInternalError(w, r, err)
			return
		}
		out.Backlog.ItemTypes = append(out.Backlog.ItemTypes, it)
	}
	if err := typeRows.Err(); err != nil {
		respondInternalError(w, r, err)
		return
	}

	respondJSONOK(w, out)
}
