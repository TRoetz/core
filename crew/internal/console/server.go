// Package console serves the Crew Console HTTP API and the embedded SPA.
package console

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"path"
	"strings"

	"windshift/crew/internal/ai"
	"windshift/crew/internal/awp"
	"windshift/crew/internal/harness"
	"windshift/crew/internal/negotiate"
	"windshift/crew/internal/projects"
	"windshift/crew/internal/skills"
	"windshift/crew/internal/terminals"
	"windshift/crew/roles"
	"windshift/internal/version"
)

const placeholderHTML = `<!doctype html><html><head><meta charset="utf-8"><title>Windshift Crew</title></head>
<body><h1>Windshift Crew</h1><p>The console UI has not been built. Run <code>make crew-frontend</code> and rebuild the crew binary.</p></body></html>`

// RoleView is the public representation of a role (prompt omitted).
type RoleView struct {
	Key         string          `json:"key"`
	Name        string          `json:"name"`
	Description string          `json:"description"`
	BotUser     string          `json:"bot_user"`
	Executor    string          `json:"executor"`
	RepoAccess  string          `json:"repo_access"`
	Negotiator  bool            `json:"negotiator"`
	Instances   int             `json:"instances"`
	WIPLimit    int             `json:"wip_limit"`
	Tools       []string        `json:"tools"`
	Triggers    []roles.Trigger `json:"triggers"`
	Budget      roles.Budget    `json:"budget"`
	AI          roles.AI        `json:"ai"`
	Skills      []string        `json:"skills"`
}

// Server bundles the console dependencies.
type Server struct {
	Team      []roles.Profile
	Windshift string
	Assets    fs.FS
	// AI reports the crew's LLM connections and per-role bindings (no secrets).
	AI func(ctx context.Context) ai.Overview
	// Negotiate runs negotiation rooms; nil disables the endpoints.
	Negotiate *negotiate.Service
	// Projects shows the crew per project workspace; nil disables it.
	Projects *projects.Service
	// Awp relays work between Windshift and an AgenticWorkPlatform instance;
	// nil disables the /api/awp endpoints.
	Awp *awp.Service
	// Skills is the skill catalog; Harness resolves member harness configs;
	// Terminals runs member sessions. nil disables the related endpoints.
	Skills    *skills.Catalog
	Harness   *harness.Resolver
	Terminals *terminals.Manager
}

const maxBody = 64 << 10

// Handler returns the console HTTP handler.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/health", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, map[string]string{"status": "ok"})
	})
	mux.HandleFunc("GET /api/version", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, map[string]string{"version": version.Version, "commit": version.Commit, "date": version.Date, "windshift_url": s.Windshift})
	})
	mux.HandleFunc("GET /api/roles", func(w http.ResponseWriter, _ *http.Request) {
		out := make([]RoleView, 0, len(s.Team))
		for i := range s.Team {
			p := &s.Team[i]
			out = append(out, RoleView{
				Key: p.Key, Name: p.Name, Description: p.Description, BotUser: p.BotUser,
				Executor: p.Executor, RepoAccess: p.RepoAccess, Negotiator: p.Negotiator,
				Instances: p.Instances, WIPLimit: p.WIPLimit, Tools: p.Tools, Triggers: p.Triggers, Budget: p.Budget, AI: p.AI, Skills: p.Skills,
			})
		}
		writeJSON(w, out)
	})
	mux.HandleFunc("GET /api/ai", func(w http.ResponseWriter, r *http.Request) {
		if s.AI == nil {
			writeJSON(w, ai.Overview{Providers: []ai.Provider{}, Connections: []ai.Binding{}, Roles: []ai.Binding{}})
			return
		}
		writeJSON(w, s.AI(r.Context()))
	})
	s.negotiateRoutes(mux)
	s.projectRoutes(mux)
	s.awpRoutes(mux)
	s.planningRoutes(mux)
	s.harnessRoutes(mux)
	mux.HandleFunc("/api/", func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, `{"error":"not found"}`, http.StatusNotFound)
	})
	mux.Handle("/", s.spa())
	return securityHeaders(mux)
}

// spa serves static assets and falls back to index.html for client routes.
func (s *Server) spa() http.Handler {
	files := http.FileServer(http.FS(s.Assets))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		if name != "" {
			if _, err := fs.Stat(s.Assets, name); err == nil {
				if strings.HasPrefix(name, "assets/") {
					w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
				}
				files.ServeHTTP(w, r)
				return
			}
		}
		index, err := fs.ReadFile(s.Assets, "index.html")
		if errors.Is(err, fs.ErrNotExist) {
			index = []byte(placeholderHTML)
		} else if err != nil {
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		_, _ = w.Write(index)
	})
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:")
		next.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(v); err != nil {
		slog.Warn("crew console: encode response", "error", err)
	}
}
