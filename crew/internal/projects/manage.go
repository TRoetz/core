package projects

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Errors mapped to HTTP statuses by the console.
var (
	ErrInvalid   = errors.New("invalid request")
	ErrForbidden = errors.New("not allowed")
)

// Choice is a workspace the crew can be pointed at.
type Choice struct {
	Workspace
	Crew       bool   `json:"crew"`       // configured in crew.yaml or assigned in the Console
	Configured bool   `json:"configured"` // from crew.yaml (cannot be unassigned in the Console)
	Project    string `json:"project,omitempty"`
	Links      Links  `json:"links"`
}

// CreateWorkspaceRequest creates a new Windshift workspace for the crew.
type CreateWorkspaceRequest struct {
	Name        string `json:"name"`
	Key         string `json:"key"`
	Description string `json:"description"`
}

var workspaceKeyRe = regexp.MustCompile(`^[A-Z][A-Z0-9]{1,9}$`)

// configured returns the crew.yaml project for a workspace, if any.
func (s *Service) configured(w Workspace) (string, bool) {
	for _, p := range s.Projects {
		if _, ok := match([]Workspace{w}, p.Workspace); ok {
			return p.Key, true
		}
	}
	return "", false
}

func (s *Service) assigned(id int) bool {
	return s.Assigned != nil && s.Assigned.Has(id)
}

// Choices lists the active shared workspaces the crew token can see; crew
// projects (configured or assigned) come first.
func (s *Service) Choices(ctx context.Context) ([]Choice, error) {
	c, err := s.Dial(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = c.Close() }()
	all, err := s.workspaces(ctx, c)
	if err != nil {
		return nil, err
	}
	out := []Choice{}
	for _, w := range all {
		if !w.Active || w.IsPersonal {
			continue
		}
		ch := Choice{Workspace: w, Links: s.links(w.ID)}
		ch.Project, ch.Configured = s.configured(w)
		ch.Crew = ch.Configured || s.assigned(w.ID)
		out = append(out, ch)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Crew != out[j].Crew {
			return out[i].Crew
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out, nil
}

// Assign makes a visible workspace a crew project.
func (s *Service) Assign(ctx context.Context, workspaceID int) (Choice, error) {
	if s.Assigned == nil {
		return Choice{}, fmt.Errorf("%w: project assignments are not enabled", ErrInvalid)
	}
	c, err := s.Dial(ctx)
	if err != nil {
		return Choice{}, err
	}
	defer func() { _ = c.Close() }()
	all, err := s.workspaces(ctx, c)
	if err != nil {
		return Choice{}, err
	}
	for _, w := range all {
		if w.ID != workspaceID {
			continue
		}
		if w.IsPersonal {
			return Choice{}, fmt.Errorf("%w: personal workspaces cannot be crew projects", ErrInvalid)
		}
		if err := s.Assigned.Put(Assignment{WorkspaceID: w.ID, Key: w.Key, Name: w.Name, AssignedAt: time.Now().UTC()}); err != nil {
			return Choice{}, err
		}
		ch := Choice{Workspace: w, Crew: true, Links: s.links(w.ID)}
		ch.Project, ch.Configured = s.configured(w)
		return ch, nil
	}
	return Choice{}, ErrNotFound
}

// Unassign removes a Console assignment. Projects from crew.yaml stay.
func (s *Service) Unassign(workspaceID int) error {
	if s.Assigned == nil || !s.Assigned.Has(workspaceID) {
		return ErrNotFound
	}
	return s.Assigned.Delete(workspaceID)
}

// CreateWorkspace creates a Windshift workspace (REST v2, needs the
// workspaces:write scope) and assigns the crew to it.
func (s *Service) CreateWorkspace(ctx context.Context, req CreateWorkspaceRequest) (Choice, error) {
	req.Name = strings.TrimSpace(req.Name)
	req.Key = strings.ToUpper(strings.TrimSpace(req.Key))
	req.Description = strings.TrimSpace(req.Description)
	if req.Name == "" || len(req.Name) > 100 {
		return Choice{}, fmt.Errorf("%w: name must be 1 to 100 characters", ErrInvalid)
	}
	if !workspaceKeyRe.MatchString(req.Key) {
		return Choice{}, fmt.Errorf("%w: key must be 2 to 10 letters or digits and start with a letter", ErrInvalid)
	}
	body, _ := json.Marshal(map[string]any{"name": req.Name, "key": req.Key, "description": req.Description, "active": true})
	var out struct {
		Data Workspace `json:"data"`
	}
	if err := s.rest(ctx, http.MethodPost, "/rest/api/v2/workspaces", body, &out); err != nil {
		return Choice{}, err
	}
	w := out.Data
	if w.ID == 0 {
		return Choice{}, errors.New("create workspace: the response has no workspace id")
	}
	w.Active = true
	if s.Assigned != nil {
		if err := s.Assigned.Put(Assignment{WorkspaceID: w.ID, Key: w.Key, Name: w.Name, AssignedAt: time.Now().UTC()}); err != nil {
			return Choice{}, err
		}
	}
	return Choice{Workspace: w, Crew: s.Assigned != nil, Links: s.links(w.ID)}, nil
}

// rest calls the Windshift REST API with the crew token and decodes a 2xx
// JSON response into out. Windshift's {"error":{"message"}} is surfaced.
func (s *Service) rest(ctx context.Context, method, path string, body []byte, out any) error {
	var rd io.Reader = http.NoBody
	if body != nil {
		rd = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(s.WindshiftURL, "/")+path, rd)
	if err != nil {
		return err
	}
	token, terr := s.Token(ctx)
	if terr != nil {
		return terr
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	client := s.HTTP
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode/100 != 2 {
		msg := restError(data)
		switch resp.StatusCode {
		case http.StatusBadRequest, http.StatusConflict, http.StatusUnprocessableEntity:
			return fmt.Errorf("%w: %s", ErrInvalid, msg)
		case http.StatusUnauthorized, http.StatusForbidden:
			return fmt.Errorf("%w: %s", ErrForbidden, msg)
		case http.StatusNotFound:
			return fmt.Errorf("%w: %s", ErrNotFound, msg)
		}
		return fmt.Errorf("%s %s: HTTP %d: %s", method, path, resp.StatusCode, msg)
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(data, out)
}

func restError(data []byte) string {
	var e struct {
		Error any `json:"error"`
	}
	if json.Unmarshal(data, &e) == nil {
		switch v := e.Error.(type) {
		case string:
			return v
		case map[string]any:
			if m, ok := v["message"].(string); ok {
				return m
			}
		}
	}
	s := strings.TrimSpace(string(data))
	if len(s) > 200 {
		s = s[:200] + "…"
	}
	return s
}
