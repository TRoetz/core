// Package mcpclient is Crew's client for the Windshift MCP server. Every
// agent role connects with its own bearer token so Windshift enforces that
// bot user's permissions and token scopes.
package mcpclient

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"windshift/internal/version"
)

// Client is a connected MCP session.
type Client struct {
	session *mcp.ClientSession
}

// Tool is the subset of MCP tool metadata Crew relies on.
type Tool struct {
	Name           string   `json:"name"`
	Description    string   `json:"description"`
	RequiredScopes []string `json:"required_scopes,omitempty"`
	// InputSchema is the tool's JSON schema for its arguments.
	InputSchema json.RawMessage `json:"-"`
}

// ToolError is returned when the server reports a tool-level error.
type ToolError struct {
	Tool    string
	Message string
}

func (e *ToolError) Error() string { return fmt.Sprintf("mcp tool %s: %s", e.Tool, e.Message) }

type bearerTransport struct {
	token string
	base  http.RoundTripper
}

func (t *bearerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+t.token)
	return t.base.RoundTrip(r)
}

// Dial connects to a Windshift MCP endpoint over streamable HTTP.
func Dial(ctx context.Context, endpoint, token string) (*Client, error) {
	if strings.TrimSpace(token) == "" {
		return nil, errors.New("mcp token is empty")
	}
	httpClient := &http.Client{
		Timeout:   2 * time.Minute,
		Transport: &bearerTransport{token: token, base: http.DefaultTransport},
	}
	transport := &mcp.StreamableClientTransport{
		Endpoint:             endpoint,
		HTTPClient:           httpClient,
		DisableStandaloneSSE: true,
	}
	return Connect(ctx, transport)
}

// Connect establishes a session over any MCP transport (used by tests with
// in-memory transports).
func Connect(ctx context.Context, transport mcp.Transport) (*Client, error) {
	c := mcp.NewClient(&mcp.Implementation{Name: "windshift-crew", Version: version.Version}, nil)
	session, err := c.Connect(ctx, transport, nil)
	if err != nil {
		return nil, fmt.Errorf("connect mcp: %w", err)
	}
	return &Client{session: session}, nil
}

// Close ends the session.
func (c *Client) Close() error { return c.session.Close() }

// ServerName returns the name the server reported during initialization.
func (c *Client) ServerName() string {
	if res := c.session.InitializeResult(); res != nil && res.ServerInfo != nil {
		return res.ServerInfo.Name
	}
	return ""
}

// ListTools returns all tools, following pagination.
func (c *Client) ListTools(ctx context.Context) ([]Tool, error) {
	var out []Tool
	for t, err := range c.session.Tools(ctx, nil) {
		if err != nil {
			return nil, fmt.Errorf("list tools: %w", err)
		}
		tool := Tool{Name: t.Name, Description: t.Description}
		if t.InputSchema != nil {
			if raw, err := json.Marshal(t.InputSchema); err == nil {
				tool.InputSchema = raw
			}
		}
		if scopes, ok := t.Meta["required_scopes"].([]any); ok {
			for _, s := range scopes {
				if str, ok := s.(string); ok {
					tool.RequiredScopes = append(tool.RequiredScopes, str)
				}
			}
		}
		out = append(out, tool)
	}
	return out, nil
}

// Call invokes a tool and decodes its JSON text result into out (which may
// be nil to discard the result).
func (c *Client) Call(ctx context.Context, name string, args, out any) error {
	res, err := c.session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		return fmt.Errorf("call %s: %w", name, err)
	}
	text := resultText(res)
	if res.IsError {
		return &ToolError{Tool: name, Message: text}
	}
	if out == nil || text == "" {
		return nil
	}
	if err := json.Unmarshal([]byte(text), out); err != nil {
		return fmt.Errorf("decode %s result: %w", name, err)
	}
	return nil
}

// CallText invokes a tool with raw JSON arguments and returns its text
// result; isError reports a tool-level error (err is a transport failure).
func (c *Client) CallText(ctx context.Context, name string, args json.RawMessage) (text string, isError bool, err error) {
	var params any = map[string]any{}
	if len(args) > 0 && string(args) != "null" {
		params = args
	}
	res, err := c.session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: params})
	if err != nil {
		return "", false, fmt.Errorf("call %s: %w", name, err)
	}
	return resultText(res), res.IsError, nil
}

func resultText(res *mcp.CallToolResult) string {
	var b strings.Builder
	for _, c := range res.Content {
		if t, ok := c.(*mcp.TextContent); ok {
			b.WriteString(t.Text)
		}
	}
	return b.String()
}
