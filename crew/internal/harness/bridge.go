package harness

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"

	"windshift/crew/internal/mcpclient"
)

// HostToolPrefix marks Windshift MCP tools offered to an agent as host tools.
const HostToolPrefix = "windshift_"

// maxToolResult caps a host tool result returned to the agent.
const maxToolResult = 512 << 10

// MCPConn is the part of the MCP client the bridge needs.
type MCPConn interface {
	ListTools(ctx context.Context) ([]mcpclient.Tool, error)
	CallText(ctx context.Context, name string, args json.RawMessage) (string, bool, error)
	Close() error
}

// Bridge proxies a member's allowed Windshift MCP tools as host tools. It
// dials Windshift with the member's own token, so the agent process never
// sees a Windshift credential and cannot call tools outside the allow-list.
type Bridge struct {
	Dial    func(ctx context.Context) (MCPConn, error)
	Allowed []string

	mu   sync.Mutex
	conn MCPConn
}

func (b *Bridge) connect(ctx context.Context) (MCPConn, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.conn != nil {
		return b.conn, nil
	}
	c, err := b.Dial(ctx)
	if err != nil {
		return nil, err
	}
	b.conn = c
	return c, nil
}

func (b *Bridge) reset(c MCPConn) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.conn == c {
		_ = c.Close()
		b.conn = nil
	}
}

// Tools lists the allowed Windshift tools as host tools.
func (b *Bridge) Tools(ctx context.Context) ([]HostTool, error) {
	c, err := b.connect(ctx)
	if err != nil {
		return nil, err
	}
	tools, err := c.ListTools(ctx)
	if err != nil {
		b.reset(c)
		return nil, err
	}
	out := []HostTool{}
	for _, t := range tools {
		if !slices.Contains(b.Allowed, t.Name) {
			continue
		}
		params := t.InputSchema
		if len(params) == 0 || string(params) == "null" {
			params = json.RawMessage(`{"type":"object","properties":{}}`)
		}
		out = append(out, HostTool{
			Name:        HostToolPrefix + t.Name,
			Description: "Windshift: " + t.Description,
			Parameters:  params,
		})
	}
	return out, nil
}

// Call runs a host tool call; it implements ToolCaller.
func (b *Bridge) Call(ctx context.Context, name string, args json.RawMessage) (string, bool) {
	tool, ok := strings.CutPrefix(name, HostToolPrefix)
	if !ok || !slices.Contains(b.Allowed, tool) {
		return fmt.Sprintf("tool %s is not allowed for this crew member", name), true
	}
	var text string
	var isErr bool
	var err error
	for attempt := 0; attempt < 2; attempt++ {
		var c MCPConn
		c, err = b.connect(ctx)
		if err != nil {
			break
		}
		text, isErr, err = c.CallText(ctx, tool, args)
		if err == nil {
			break
		}
		b.reset(c)
	}
	if err != nil {
		return "Windshift call failed: " + err.Error(), true
	}
	if len(text) > maxToolResult {
		text = text[:maxToolResult] + "\n[truncated]"
	}
	return text, isErr
}

// Close ends the Windshift connection.
func (b *Bridge) Close() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.conn == nil {
		return nil
	}
	err := b.conn.Close()
	b.conn = nil
	return err
}
