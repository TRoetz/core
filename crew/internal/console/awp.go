package console

import (
	"net/http"
)

// awpRoutes exposes the AgenticWorkPlatform integration to the Console.
// All endpoints return 503-style service errors through writeServiceError
// when the integration is disabled or unreachable.
func (s *Server) awpRoutes(mux *http.ServeMux) {
	if s.Awp == nil {
		return
	}
	mux.HandleFunc("GET /api/awp/status", func(w http.ResponseWriter, r *http.Request) {
		info, err := s.Awp.Status(r.Context())
		if err != nil {
			writeServiceError(w, err)
			return
		}
		writeJSON(w, info)
	})
	mux.HandleFunc("GET /api/awp/autopilot", func(w http.ResponseWriter, r *http.Request) {
		enabled, err := s.Awp.Autopilot(r.Context())
		if err != nil {
			writeServiceError(w, err)
			return
		}
		writeJSON(w, map[string]any{"enabled": enabled})
	})
	mux.HandleFunc("PUT /api/awp/autopilot", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Enabled bool `json:"enabled"`
		}
		if !decode(w, r, &req) {
			return
		}
		enabled, err := s.Awp.SetAutopilot(r.Context(), req.Enabled)
		if err != nil {
			writeServiceError(w, err)
			return
		}
		writeJSON(w, map[string]any{"enabled": enabled})
	})
	mux.HandleFunc("GET /api/awp/projects", func(w http.ResponseWriter, r *http.Request) {
		projects, err := s.Awp.Projects(r.Context())
		if err != nil {
			writeServiceError(w, err)
			return
		}
		writeJSON(w, projects)
	})
	mux.HandleFunc("POST /api/awp/sync", func(w http.ResponseWriter, r *http.Request) {
		results, err := s.Awp.SyncProjects(r.Context())
		if err != nil {
			writeServiceError(w, err)
			return
		}
		writeJSON(w, results)
	})
	mux.HandleFunc("GET /api/awp/agents", func(w http.ResponseWriter, r *http.Request) {
		agents, err := s.Awp.Agents(r.Context())
		if err != nil {
			writeServiceError(w, err)
			return
		}
		writeJSON(w, agents)
	})
	mux.HandleFunc("POST /api/awp/sync-agents", func(w http.ResponseWriter, r *http.Request) {
		results, err := s.Awp.SyncAgents(r.Context())
		if err != nil {
			writeServiceError(w, err)
			return
		}
		writeJSON(w, results)
	})
	mux.HandleFunc("POST /api/awp/push", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			WorkspaceID int      `json:"workspace_id"`
			ItemKeys    []string `json:"item_keys"`
		}
		if !decode(w, r, &req) {
			return
		}
		results, err := s.Awp.PushItems(r.Context(), req.WorkspaceID, req.ItemKeys)
		if err != nil {
			writeServiceError(w, err)
			return
		}
		writeJSON(w, results)
	})
	mux.HandleFunc("POST /api/awp/pull", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			WorkspaceID int  `json:"workspace_id"`
			Comment     bool `json:"comment"`
		}
		if !decode(w, r, &req) {
			return
		}
		results, err := s.Awp.PullUpdates(r.Context(), req.WorkspaceID, req.Comment)
		if err != nil {
			writeServiceError(w, err)
			return
		}
		writeJSON(w, results)
	})
	mux.HandleFunc("POST /api/awp/orchestrate", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			WorkspaceID int    `json:"workspace_id"`
			ItemKey     string `json:"item_key"`
		}
		if !decode(w, r, &req) {
			return
		}
		if req.ItemKey == "" {
			writeError(w, http.StatusBadRequest, "item_key is required")
			return
		}
		result, err := s.Awp.Orchestrate(r.Context(), req.WorkspaceID, req.ItemKey)
		if err != nil {
			writeServiceError(w, err)
			return
		}
		writeJSON(w, result)
	})
}
