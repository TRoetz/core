package console

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"windshift/crew/internal/harness"
	"windshift/crew/internal/skills"
	"windshift/crew/internal/terminals"
)

// AdapterView describes a registered harness adaptor.
type AdapterView struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

// HarnessView is GET /api/harness.
type HarnessView struct {
	Adapters      []AdapterView    `json:"adapters"`
	ApprovalModes []string         `json:"approval_modes"`
	Governance    any              `json:"governance"`
	Members       []harness.Member `json:"members"`
}

func (s *Server) harnessRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/skills", func(w http.ResponseWriter, _ *http.Request) {
		if s.Skills == nil {
			writeJSON(w, []skills.Skill{})
			return
		}
		writeJSON(w, s.Skills.List())
	})

	hr := s.Harness
	guard := func(h http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if hr == nil {
				writeError(w, http.StatusServiceUnavailable, "harness is not configured")
				return
			}
			h(w, r)
		}
	}
	mux.HandleFunc("GET /api/harness", guard(func(w http.ResponseWriter, _ *http.Request) {
		v := HarnessView{Adapters: []AdapterView{}, ApprovalModes: hr.Governance.AllowedApprovalModes(), Governance: hr.Governance, Members: hr.All()}
		for _, n := range hr.Adapters.Names() {
			if a, ok := hr.Adapters.Get(n); ok {
				v.Adapters = append(v.Adapters, AdapterView{Name: n, Description: a.Description()})
			}
		}
		writeJSON(w, v)
	}))
	mux.HandleFunc("PUT /api/roles/{key}/harness", guard(func(w http.ResponseWriter, r *http.Request) {
		key := r.PathValue("key")
		if _, ok := hr.Profile(key); !ok {
			writeError(w, http.StatusNotFound, "unknown role")
			return
		}
		var o harness.Override
		if !decode(w, r, &o) {
			return
		}
		if o.Skills != nil && s.Skills != nil {
			if err := s.Skills.Check(o.Skills); err != nil {
				writeError(w, http.StatusBadRequest, err.Error())
				return
			}
		}
		if err := o.Validate(); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		// Reject what governance would refuse so the Console shows it now.
		p, _ := hr.Profile(key)
		if _, err := harness.Govern(p.Harness.Merge(o.Harness), p.RepoAccess, hr.Governance); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		if err := hr.Members.Put(key, o); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		m, _ := hr.Member(key)
		writeJSON(w, m)
	}))
	mux.HandleFunc("DELETE /api/roles/{key}/harness", guard(func(w http.ResponseWriter, r *http.Request) {
		key := r.PathValue("key")
		if _, ok := hr.Profile(key); !ok {
			writeError(w, http.StatusNotFound, "unknown role")
			return
		}
		if err := hr.Members.Delete(key); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		m, _ := hr.Member(key)
		writeJSON(w, m)
	}))
	s.terminalRoutes(mux)
}

func (s *Server) terminalRoutes(mux *http.ServeMux) {
	tm := s.Terminals
	guard := func(h http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if tm == nil {
				writeError(w, http.StatusServiceUnavailable, "terminals are not configured")
				return
			}
			h(w, r)
		}
	}
	fail := func(w http.ResponseWriter, err error) {
		if errors.Is(err, terminals.ErrNotFound) {
			writeError(w, http.StatusNotFound, err.Error())
			return
		}
		writeError(w, http.StatusBadRequest, err.Error())
	}
	mux.HandleFunc("GET /api/terminals", guard(func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, tm.List())
	}))
	mux.HandleFunc("POST /api/terminals", guard(func(w http.ResponseWriter, r *http.Request) {
		var req terminals.StartRequest
		if !decode(w, r, &req) {
			return
		}
		info, err := tm.Start(r.Context(), req)
		if err != nil {
			fail(w, err)
			return
		}
		writeJSONStatus(w, http.StatusCreated, info)
	}))
	mux.HandleFunc("GET /api/terminals/{id}", guard(func(w http.ResponseWriter, r *http.Request) {
		info, err := tm.Get(r.PathValue("id"))
		if err != nil {
			fail(w, err)
			return
		}
		writeJSON(w, info)
	}))
	mux.HandleFunc("DELETE /api/terminals/{id}", guard(func(w http.ResponseWriter, r *http.Request) {
		if err := tm.Stop(r.PathValue("id")); err != nil {
			fail(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	mux.HandleFunc("POST /api/terminals/{id}/input", guard(func(w http.ResponseWriter, r *http.Request) {
		var in harness.Input
		if !decode(w, r, &in) {
			return
		}
		if err := tm.Send(r.Context(), r.PathValue("id"), in); err != nil {
			fail(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	mux.HandleFunc("POST /api/terminals/{id}/answer", guard(func(w http.ResponseWriter, r *http.Request) {
		var a harness.Answer
		if !decode(w, r, &a) {
			return
		}
		if err := tm.Answer(r.Context(), r.PathValue("id"), a); err != nil {
			fail(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	mux.HandleFunc("GET /api/terminals/{id}/events", guard(func(w http.ResponseWriter, r *http.Request) {
		replay, live, cancel, err := tm.Subscribe(r.PathValue("id"))
		if err != nil {
			fail(w, err)
			return
		}
		defer cancel()
		flusher, ok := w.(http.Flusher)
		if !ok {
			writeError(w, http.StatusInternalServerError, "streaming unsupported")
			return
		}
		rc := http.NewResponseController(w)
		_ = rc.SetWriteDeadline(time.Time{})
		h := w.Header()
		h.Set("Content-Type", "text/event-stream")
		h.Set("Cache-Control", "no-cache")
		h.Set("X-Accel-Buffering", "no")
		// A reset tells a reconnecting viewer to clear and replay.
		_, _ = fmt.Fprint(w, "event: reset\ndata: {}\n\n")
		for _, e := range replay {
			writeEvent(w, e)
		}
		flusher.Flush()
		ping := time.NewTicker(20 * time.Second)
		defer ping.Stop()
		for {
			select {
			case <-r.Context().Done():
				return
			case <-ping.C:
				_, _ = fmt.Fprint(w, ": ping\n\n")
				flusher.Flush()
			case e, ok := <-live:
				if !ok {
					_, _ = fmt.Fprint(w, "event: end\ndata: {}\n\n")
					flusher.Flush()
					return
				}
				writeEvent(w, e)
				flusher.Flush()
			}
		}
	}))
}

func writeEvent(w http.ResponseWriter, e harness.Event) {
	raw, err := json.Marshal(e)
	if err != nil {
		return
	}
	_, _ = fmt.Fprintf(w, "data: %s\n\n", raw)
}
