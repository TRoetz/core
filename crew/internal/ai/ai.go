// Package ai resolves which LLM each crew role runs on. It reuses Windshift's
// provider layer (internal/llm): the same provider catalog
// (llm_providers.json), connection semantics and provider clients that
// Windshift's Admin → AI settings use, so a connection that works in Windshift
// works in Crew. Every role can point at a different connection or provider.
package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"sort"
	"sync"
	"time"

	"windshift/crew/internal/config"
	"windshift/crew/roles"
	"windshift/internal/llm"
)

// DefaultTimeout bounds a single completion request.
const DefaultTimeout = 2 * time.Minute

var catalogMu sync.Mutex

// LoadCatalog loads the provider catalog: path when set (same format as
// Windshift's -llm-providers flag), otherwise the catalog embedded in
// Windshift's llm package.
func LoadCatalog(path string) error {
	catalogMu.Lock()
	defer catalogMu.Unlock()
	if path != "" {
		return llm.LoadProviders(path)
	}
	llm.LoadDefaultProviders()
	return nil
}

// Provider is the public view of a catalog entry.
type Provider struct {
	Type    string   `json:"type"`
	Name    string   `json:"name"`
	BaseURL string   `json:"base_url,omitempty"`
	Models  []string `json:"models"`
}

// Providers lists the loaded catalog.
func Providers() []Provider {
	ps := llm.GetProviders()
	out := make([]Provider, 0, len(ps))
	for i := range ps {
		p := Provider{Type: string(ps[i].Type), Name: ps[i].Name, BaseURL: ps[i].BaseURL, Models: []string{}}
		for _, m := range ps[i].Models {
			p.Models = append(p.Models, m.ID)
		}
		out = append(out, p)
	}
	return out
}

// Binding is the resolved AI configuration of one role (or connection). It
// never contains a secret: only the name of the env var holding the key and
// whether it is set.
type Binding struct {
	Role           string `json:"role,omitempty"`
	Connection     string `json:"connection,omitempty"`
	Source         string `json:"source,omitempty"` // "crew" or "windshift"
	ProviderType   string `json:"provider_type,omitempty"`
	ProviderName   string `json:"provider_name,omitempty"`
	Model          string `json:"model,omitempty"`
	BaseURL        string `json:"base_url,omitempty"`
	ProviderConfig string `json:"-"`
	APIKeyEnv      string `json:"api_key_env,omitempty"`
	APIKeySet      bool   `json:"api_key_set"`
	SupportsVision bool   `json:"supports_vision"`
	Error          string `json:"error,omitempty"`
}

// Ready reports whether the binding can be used to build a client.
func (b *Binding) Ready() bool { return b.Error == "" && b.ProviderType != "" && b.Model != "" }

// WindshiftConnection is the public connection info Windshift exposes at
// GET /api/llm/connections.
type WindshiftConnection = llm.PublicConnectionInfo

// Resolver turns crew.yaml AI settings into per-role bindings and clients.
// Zero-value fields fall back to real implementations.
type Resolver struct {
	Config     *config.Config
	Getenv     func(string) string
	HTTPClient *http.Client
	// WindshiftToken returns the bearer token for Windshift calls (the AI
	// chat fallback and the connection catalog) for a role key; "" selects
	// the console's own identity. Set when the Workload Authorization Grant
	// is enabled (WAG-CONTRACT.md §5); nil reads the shared env token.
	WindshiftToken func(ctx context.Context, role string) (string, error)
	// FetchWindshift returns Windshift's enabled LLM connections. Only called
	// when a connection uses windshift_connection.
	FetchWindshift func(ctx context.Context) ([]WindshiftConnection, error)
	Timeout        time.Duration

	catalogErr error
}

// Overview is everything the console and CLI show about the crew's AI setup.
type Overview struct {
	Providers   []Provider `json:"providers"`
	Connections []Binding  `json:"connections"`
	Roles       []Binding  `json:"roles"`
}

// Overview resolves connections and role bindings in one pass.
func (r *Resolver) Overview(ctx context.Context, team []roles.Profile) Overview {
	conns := r.Connections(ctx)
	return Overview{Providers: Providers(), Connections: conns, Roles: r.bind(team, conns)}
}

// KeyRequired reports whether the binding's provider needs an API key. Local
// (self-hosted, OpenAI-compatible) servers usually do not.
func (b *Binding) KeyRequired() bool { return b.ProviderType != "local" }

func (r *Resolver) defaults() {
	if len(llm.GetProviders()) == 0 {
		r.catalogErr = LoadCatalog(r.Config.AI.ProvidersFile)
	}
	if r.Getenv == nil {
		r.Getenv = os.Getenv
	}
	if r.HTTPClient == nil {
		r.HTTPClient = &http.Client{Timeout: 15 * time.Second}
	}
	if r.FetchWindshift == nil {
		r.FetchWindshift = r.fetchWindshift
	}
	if r.Timeout == 0 {
		r.Timeout = DefaultTimeout
	}
}

// Connections resolves every enabled connection in crew.yaml, in config
// order. A connection that cannot be resolved carries an Error instead of
// failing the whole set, so one broken provider never blocks the other roles.
func (r *Resolver) Connections(ctx context.Context) []Binding {
	r.defaults()
	out := []Binding{}
	if len(r.Config.AI.Connections) == 0 {
		return []Binding{r.windshiftBinding(ImplicitConnection, "")}
	}
	var remote []WindshiftConnection
	var remoteErr error
	fetched := false
	for _, c := range r.Config.AI.Connections {
		if c.Disabled {
			continue
		}
		if c.ProviderType == ProviderWindshift {
			out = append(out, r.windshiftBinding(c.Name, c.Model))
			continue
		}
		b := Binding{
			Connection: c.Name, Source: "crew", ProviderType: c.ProviderType, Model: c.Model,
			BaseURL: c.BaseURL, ProviderConfig: c.ProviderConfig, APIKeyEnv: c.APIKeyEnv,
		}
		if c.WindshiftConnection != "" {
			if !fetched {
				remote, remoteErr = r.FetchWindshift(ctx)
				fetched = true
			}
			b.Source = "windshift"
			if err := inherit(&b, c, remote, remoteErr); err != nil {
				b.Error = err.Error()
			}
		}
		if b.Error == "" {
			b.Error = validate(&b)
		}
		if r.catalogErr != nil {
			b.Error = "provider catalog: " + r.catalogErr.Error()
		}
		if b.APIKeyEnv != "" {
			b.APIKeySet = r.Getenv(b.APIKeyEnv) != ""
		}
		out = append(out, b)
	}
	return out
}

// Resolve returns one binding per role in team, in team order.
func (r *Resolver) Resolve(ctx context.Context, team []roles.Profile) []Binding {
	return r.bind(team, r.Connections(ctx))
}

func (r *Resolver) bind(team []roles.Profile, resolved []Binding) []Binding {
	conns := make(map[string]Binding, len(resolved))
	for _, b := range resolved {
		conns[b.Connection] = b
	}
	out := make([]Binding, 0, len(team))
	for i := range team {
		out = append(out, r.bindRole(&team[i], conns))
	}
	return out
}

// windshiftBinding describes a connection that runs on Windshift's own AI.
func (r *Resolver) windshiftBinding(name, model string) Binding {
	b := Binding{
		Connection: name, Source: "windshift", ProviderType: ProviderWindshift, ProviderName: "Windshift AI",
		Model: model, APIKeyEnv: r.Config.Windshift.TokenEnv,
	}
	if b.Model == "" {
		b.Model = windshiftModelLabel
	}
	if r.WindshiftToken != nil {
		b.APIKeySet = true // the token comes from a WAG, not an env var
	} else {
		b.APIKeySet = b.APIKeyEnv != "" && r.Getenv(b.APIKeyEnv) != ""
	}
	return b
}

func (r *Resolver) bindRole(p *roles.Profile, conns map[string]Binding) Binding {
	name := p.AI.Connection
	if len(r.Config.AI.Connections) == 0 && name == "" {
		name = ImplicitConnection
	} else {
		conn, ok := r.Config.AI.Connection(p.AI.Connection)
		if !ok {
			msg := "no default AI connection; mark one ai.connections entry default or set roles." + p.Key + ".ai.connection"
			return Binding{Role: p.Key, Connection: p.AI.Connection, Error: msg}
		}
		name = conn.Name
	}
	b := conns[name]
	b.Role = p.Key
	if b.Error != "" {
		return b
	}
	if p.AI.Model != "" {
		b.Model = p.AI.Model
	}
	if p.AI.ProviderConfig != "" {
		b.ProviderConfig = p.AI.ProviderConfig
	}
	b.Error = validate(&b)
	return b
}

// Client builds the provider client for a ready binding.
func (r *Resolver) Client(ctx context.Context, b *Binding) (llm.Client, error) {
	r.defaults()
	if !b.Ready() {
		if b.Error != "" {
			return nil, errors.New(b.Error)
		}
		return nil, fmt.Errorf("%s has no usable AI connection", b.Connection)
	}
	if b.ProviderType == ProviderWindshift {
		token := r.Getenv(r.Config.Windshift.TokenEnv)
		if r.WindshiftToken != nil {
			t, terr := r.WindshiftToken(ctx, b.Role)
			if terr != nil {
				return nil, terr
			}
			token = t
		}
		// Agentic turns on the server can take minutes.
		return newWindshiftChat(r.Config.Windshift.URL, token, 3*r.Timeout), nil
	}
	return llm.NewProviderClient(llm.ConnectionConfig{
		ProviderType:   llm.ProviderType(b.ProviderType),
		Model:          b.Model,
		APIKey:         r.Getenv(b.APIKeyEnv),
		BaseURL:        b.BaseURL,
		ProviderConfig: b.ProviderConfig,
		Timeout:        r.Timeout,
	}), nil
}

// Probe sends the same request as Windshift's admin "Test connection".
func (r *Resolver) Probe(ctx context.Context, b *Binding) error {
	c, err := r.Client(ctx, b)
	if err != nil {
		return err
	}
	_, err = c.Complete(llm.WithSessionID(ctx, llm.NewSessionID("crew-ai-test")), llm.ConnectionProbeRequest())
	return err
}

func inherit(b *Binding, c config.AIConnection, remote []WindshiftConnection, remoteErr error) error {
	if remoteErr != nil {
		return fmt.Errorf("windshift connection %q: %w", c.WindshiftConnection, remoteErr)
	}
	for i := range remote {
		if remote[i].Name != c.WindshiftConnection {
			continue
		}
		if b.ProviderType == "" {
			b.ProviderType = string(remote[i].ProviderType)
		}
		if b.Model == "" {
			b.Model = remote[i].Model
		}
		return nil
	}
	names := make([]string, 0, len(remote))
	for i := range remote {
		names = append(names, remote[i].Name)
	}
	sort.Strings(names)
	return fmt.Errorf("windshift connection %q not found (enabled: %v)", c.WindshiftConnection, names)
}

// validate checks a binding against the provider catalog and fills in
// catalog-derived fields. It returns an error message or "".
func validate(b *Binding) string {
	if b.ProviderType == ProviderWindshift {
		b.ProviderName = "Windshift AI"
		if b.Model == "" {
			b.Model = windshiftModelLabel
		}
		return ""
	}
	if b.ProviderType == "" || b.Model == "" {
		return "provider_type and model are required"
	}
	p := llm.GetProvider(llm.ProviderType(b.ProviderType))
	if p == nil {
		var known []string
		for _, kp := range llm.GetProviders() {
			known = append(known, string(kp.Type))
		}
		return fmt.Sprintf("unknown provider_type %q (known: %v)", b.ProviderType, known)
	}
	b.ProviderName = p.Name
	if b.BaseURL == "" && p.BaseURL == "" {
		return fmt.Sprintf("provider %s needs a base_url", b.ProviderType)
	}
	b.SupportsVision = false
	for _, m := range p.Models {
		if m.ID == b.Model {
			b.SupportsVision = m.SupportsVision
			break
		}
	}
	return ""
}

func (r *Resolver) fetchWindshift(ctx context.Context) ([]WindshiftConnection, error) {
	token := r.Getenv(r.Config.Windshift.TokenEnv)
	if r.WindshiftToken != nil {
		t, err := r.WindshiftToken(ctx, "")
		if err != nil {
			return nil, err
		}
		token = t
	}
	if token == "" {
		return nil, fmt.Errorf("%s is not set", r.Config.Windshift.TokenEnv)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, r.Config.Windshift.APIURL()+"/llm/connections", http.NoBody)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := r.HTTPClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET %s/llm/connections: HTTP %d", r.Config.Windshift.APIURL(), resp.StatusCode)
	}
	var conns []WindshiftConnection
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&conns); err != nil {
		return nil, fmt.Errorf("decode /llm/connections: %w", err)
	}
	return conns, nil
}
