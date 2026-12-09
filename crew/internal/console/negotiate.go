package console

import (
	"encoding/json"
	"errors"
	"log/slog"
	"mime"
	"net/http"
	"strconv"

	"windshift/crew/internal/negotiate"
	"windshift/crew/internal/projects"
)

func (s *Server) negotiateRoutes(mux *http.ServeMux) {
	n := s.Negotiate
	guard := func(h http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if n == nil {
				writeError(w, http.StatusServiceUnavailable, "negotiation is not configured")
				return
			}
			h(w, r)
		}
	}
	mux.HandleFunc("GET /api/negotiate/negotiators", guard(func(w http.ResponseWriter, _ *http.Request) {
		type view struct {
			Key     string `json:"key"`
			Name    string `json:"name"`
			BotUser string `json:"bot_user"`
		}
		negs := n.Negotiators()
		out := make([]view, 0, len(negs))
		for _, p := range negs {
			out = append(out, view{p.Key, p.Name, p.BotUser})
		}
		writeJSON(w, out)
	}))
	mux.HandleFunc("GET /api/negotiate/workspaces", guard(func(w http.ResponseWriter, r *http.Request) {
		ws, err := n.Workspaces(r.Context())
		if err != nil {
			writeServiceError(w, err)
			return
		}
		writeJSON(w, ws)
	}))
	mux.HandleFunc("GET /api/negotiate/rooms", guard(func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, n.Rooms())
	}))
	mux.HandleFunc("POST /api/negotiate/rooms", guard(func(w http.ResponseWriter, r *http.Request) {
		var req negotiate.CreateRequest
		if !decode(w, r, &req) {
			return
		}
		room, err := n.Create(r.Context(), req)
		if err != nil {
			writeServiceError(w, err)
			return
		}
		writeJSONStatus(w, http.StatusCreated, room)
	}))
	mux.HandleFunc("POST /api/negotiate/rooms/attach", guard(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Key string `json:"key"`
		}
		if !decode(w, r, &req) {
			return
		}
		room, err := n.Attach(r.Context(), req.Key)
		if err != nil {
			writeServiceError(w, err)
			return
		}
		writeJSON(w, room)
	}))
	mux.HandleFunc("GET /api/negotiate/rooms/{key}", guard(func(w http.ResponseWriter, r *http.Request) {
		th, err := n.Thread(r.Context(), r.PathValue("key"))
		if err != nil {
			writeServiceError(w, err)
			return
		}
		writeJSON(w, th)
	}))
	mux.HandleFunc("POST /api/negotiate/rooms/{key}/messages", guard(func(w http.ResponseWriter, r *http.Request) {
		var req negotiate.PostRequest
		if !decode(w, r, &req) {
			return
		}
		if err := n.Post(r.Context(), r.PathValue("key"), req); err != nil {
			writeServiceError(w, err)
			return
		}
		writeJSONStatus(w, http.StatusAccepted, map[string]bool{"accepted": true})
	}))
	mux.HandleFunc("POST /api/negotiate/rooms/{key}/approve", guard(func(w http.ResponseWriter, r *http.Request) {
		if !requireJSON(w, r) {
			return
		}
		if err := n.Approve(r.Context(), r.PathValue("key")); err != nil {
			writeServiceError(w, err)
			return
		}
		writeJSONStatus(w, http.StatusAccepted, map[string]bool{"accepted": true})
	}))
}

func (s *Server) projectRoutes(mux *http.ServeMux) {
	p := s.Projects
	guard := func(h http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if p == nil {
				writeError(w, http.StatusServiceUnavailable, "projects are not configured")
				return
			}
			h(w, r)
		}
	}
	workspaceID := func(w http.ResponseWriter, r *http.Request) (int, bool) {
		id, err := strconv.Atoi(r.PathValue("workspace"))
		if err != nil || id <= 0 {
			writeError(w, http.StatusBadRequest, "workspace must be a numeric id")
			return 0, false
		}
		return id, true
	}
	reply := func(w http.ResponseWriter, status int, v any, err error) {
		if err != nil {
			writeServiceError(w, err)
			return
		}
		writeJSONStatus(w, status, v)
	}
	mux.HandleFunc("GET /api/projects", guard(func(w http.ResponseWriter, r *http.Request) {
		out, err := p.List(r.Context())
		reply(w, http.StatusOK, out, err)
	}))
	mux.HandleFunc("GET /api/projects/workspaces", guard(func(w http.ResponseWriter, r *http.Request) {
		out, err := p.Choices(r.Context())
		reply(w, http.StatusOK, out, err)
	}))
	mux.HandleFunc("POST /api/projects/workspaces", guard(func(w http.ResponseWriter, r *http.Request) {
		var req projects.CreateWorkspaceRequest
		if !decode(w, r, &req) {
			return
		}
		out, err := p.CreateWorkspace(r.Context(), req)
		reply(w, http.StatusCreated, out, err)
	}))
	mux.HandleFunc("GET /api/projects/{workspace}", guard(func(w http.ResponseWriter, r *http.Request) {
		if id, ok := workspaceID(w, r); ok {
			d, err := p.Detail(r.Context(), id)
			reply(w, http.StatusOK, d, err)
		}
	}))
	mux.HandleFunc("GET /api/projects/{workspace}/backlog", guard(func(w http.ResponseWriter, r *http.Request) {
		if id, ok := workspaceID(w, r); ok {
			b, err := p.Backlog(r.Context(), id)
			reply(w, http.StatusOK, b, err)
		}
	}))
	mux.HandleFunc("POST /api/projects/{workspace}/assign", guard(func(w http.ResponseWriter, r *http.Request) {
		if id, ok := workspaceID(w, r); ok && requireJSON(w, r) {
			ch, err := p.Assign(r.Context(), id)
			reply(w, http.StatusOK, ch, err)
		}
	}))
	mux.HandleFunc("POST /api/projects/{workspace}/unassign", guard(func(w http.ResponseWriter, r *http.Request) {
		if id, ok := workspaceID(w, r); ok && requireJSON(w, r) {
			reply(w, http.StatusOK, map[string]bool{"unassigned": true}, p.Unassign(id))
		}
	}))
}

// requireJSON rejects state-changing requests that are not JSON. Browsers
// cannot send a cross-site JSON POST without a CORS preflight, which the
// console never grants, so this blocks cross-site form posts.
func requireJSON(w http.ResponseWriter, r *http.Request) bool {
	mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mt != "application/json" {
		writeError(w, http.StatusUnsupportedMediaType, "Content-Type must be application/json")
		return false
	}
	return true
}

func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	if !requireJSON(w, r) {
		return false
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
		return false
	}
	return true
}

func writeServiceError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, negotiate.ErrNotFound), errors.Is(err, projects.ErrNotFound):
		writeError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, negotiate.ErrBusy), errors.Is(err, negotiate.ErrClosed):
		writeError(w, http.StatusConflict, err.Error())
	case errors.Is(err, negotiate.ErrInvalid), errors.Is(err, projects.ErrInvalid):
		writeError(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, projects.ErrForbidden):
		writeError(w, http.StatusForbidden, err.Error())
	default:
		slog.Warn("crew console: windshift request failed", "error", err)
		writeError(w, http.StatusBadGateway, err.Error())
	}
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSONStatus(w, status, map[string]string{"error": msg})
}

func writeJSONStatus(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		slog.Warn("crew console: encode response", "error", err)
	}
}
