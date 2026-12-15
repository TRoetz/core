package console

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"
)

// planningTimeout bounds one proxied planning request. A planning turn can
// take a while (an AI round-trip), so the bound is generous.
const planningTimeout = 10 * time.Minute

// planningRoutes proxies the solution-planning REST API of an AWP instance so
// the crew SPA never calls AWP cross-origin (PLANNING-CONTRACT.md §7). The
// console forwards method, path (mapped to AWP's /api/v1/planning/...), query
// and body — including multipart attachment uploads — and adds AWP's identity
// headers (X-Actor-Id/X-Tenant-Id) server-side. A disabled or unreachable AWP
// answers with a service error, like the /api/awp routes.
func (s *Server) planningRoutes(mux *http.ServeMux) {
	if s.Awp == nil {
		return
	}
	mux.HandleFunc("/api/planning/", s.proxyPlanning)
}

func (s *Server) proxyPlanning(w http.ResponseWriter, r *http.Request) {
	cfg := s.Awp.Cfg.Awp
	if !s.Awp.Enabled() || strings.TrimSpace(cfg.URL) == "" {
		writeServiceError(w, errors.New("awp integration is not enabled (set awp.enabled: true and awp.url in crew.yaml)"))
		return
	}
	target := strings.TrimRight(cfg.URL, "/") + "/api/v1" + strings.TrimPrefix(r.URL.Path, "/api")
	if r.URL.RawQuery != "" {
		target += "?" + r.URL.RawQuery
	}
	ctx, cancel := context.WithTimeout(r.Context(), planningTimeout)
	defer cancel()
	// The request body is streamed through untouched so multipart attachment
	// uploads keep their boundary; the server closes r.Body when done.
	req, err := http.NewRequestWithContext(ctx, r.Method, target, r.Body)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	req.Header.Set("X-Actor-Id", cfg.Actor())
	req.Header.Set("X-Tenant-Id", cfg.Tenant())
	if ct := r.Header.Get("Content-Type"); ct != "" {
		req.Header.Set("Content-Type", ct)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		slog.Warn("crew console: planning request to AWP failed", "error", err)
		writeServiceError(w, err)
		return
	}
	defer resp.Body.Close()
	if ct := resp.Header.Get("Content-Type"); ct != "" {
		w.Header().Set("Content-Type", ct)
	}
	w.WriteHeader(resp.StatusCode)
	if _, err := io.Copy(w, resp.Body); err != nil {
		slog.Warn("crew console: planning response copy failed", "error", err)
	}
}
