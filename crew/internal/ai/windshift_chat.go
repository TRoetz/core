package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"strings"
	"sync"
	"time"

	"windshift/internal/llm"
)

// ProviderWindshift is the provider_type that runs completions on the AI
// configured in Windshift itself (Admin → AI), through Windshift's REST chat
// endpoint. It needs no LLM key in Crew: the Windshift token is used and the
// server picks its default connection. It is also the implicit connection when
// crew.yaml defines no ai.connections.
const ProviderWindshift = "windshift"

// ImplicitConnection is the name of the connection used when crew.yaml has
// no ai.connections.
const ImplicitConnection = "windshift"

const windshiftModelLabel = "server default"

// windshiftBusyRetries bounds retries while the token owner's chat session
// has another active turn (HTTP 409).
const windshiftBusyRetries = 20

// windshiftChatMu serializes calls: Windshift allows one active turn per
// chat session, and every call with the same token shares that session.
var windshiftChatMu sync.Mutex

// windshiftChat adapts POST /rest/api/v1/ai/chat to llm.Client. The
// endpoint is Windshift's agentic assistant, so the system prompt and
// messages are flattened into one user turn that asks for plain text, and
// history_after_message_id hides earlier turns of the shared session.
type windshiftChat struct {
	endpoint     string
	token        string
	connectionID int
	http         *http.Client
	busyWait     time.Duration
}

func newWindshiftChat(baseURL, token string, timeout time.Duration) *windshiftChat {
	return &windshiftChat{
		endpoint: strings.TrimRight(baseURL, "/") + "/rest/api/v1/ai/chat",
		token:    token,
		http:     &http.Client{Timeout: timeout},
		busyWait: 3 * time.Second,
	}
}

type windshiftChatRequest struct {
	Message               string `json:"message"`
	ConnectionID          int    `json:"connection_id,omitempty"`
	HistoryAfterMessageID int    `json:"history_after_message_id"`
}

type windshiftChatResponse struct {
	Answer     string `json:"answer"`
	StopReason string `json:"stop_reason"`
	Model      string `json:"model"`
	Usage      struct {
		PromptTokens     int `json:"prompt_tokens"`
		CompletionTokens int `json:"completion_tokens"`
		TotalTokens      int `json:"total_tokens"`
	} `json:"usage"`
}

// Complete implements llm.Client.
func (c *windshiftChat) Complete(ctx context.Context, req llm.CompletionRequest) (*llm.CompletionResponse, error) {
	if c.token == "" {
		return nil, errors.New("windshift AI: Windshift token is not set")
	}
	body, err := json.Marshal(windshiftChatRequest{
		Message:               flatten(req.Messages),
		ConnectionID:          c.connectionID,
		HistoryAfterMessageID: math.MaxInt32,
	})
	if err != nil {
		return nil, err
	}
	windshiftChatMu.Lock()
	defer windshiftChatMu.Unlock()
	for attempt := 0; ; attempt++ {
		out, status, err := c.post(ctx, body)
		if err != nil {
			return nil, err
		}
		if status == http.StatusConflict && attempt < windshiftBusyRetries {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(c.busyWait):
			}
			continue
		}
		if status != http.StatusOK {
			return nil, fmt.Errorf("windshift AI: HTTP %d: %s", status, errorText(out))
		}
		var res windshiftChatResponse
		if err := json.Unmarshal(out, &res); err != nil {
			return nil, fmt.Errorf("windshift AI: decode response: %w", err)
		}
		return &llm.CompletionResponse{
			Object: "chat.completion",
			Choices: []llm.Choice{{
				Message:      llm.Message{Role: "assistant", Content: res.Answer},
				FinishReason: "stop",
			}},
			Usage: llm.Usage{
				PromptTokens:     res.Usage.PromptTokens,
				CompletionTokens: res.Usage.CompletionTokens,
				TotalTokens:      res.Usage.TotalTokens,
			},
		}, nil
	}
}

func (c *windshiftChat) post(ctx context.Context, body []byte) (respBody []byte, status int, err error) {
	hr, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, 0, err
	}
	hr.Header.Set("Content-Type", "application/json")
	hr.Header.Set("Authorization", "Bearer "+c.token)
	resp, err := c.http.Do(hr)
	if err != nil {
		return nil, 0, fmt.Errorf("windshift AI: %w", err)
	}
	defer resp.Body.Close()
	out, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, 0, fmt.Errorf("windshift AI: read response: %w", err)
	}
	return out, resp.StatusCode, nil
}

// Health implements llm.Client.
func (c *windshiftChat) Health(context.Context) error { return nil }

// Available implements llm.Client.
func (c *windshiftChat) Available() bool { return c.token != "" }

func flatten(msgs []llm.Message) string {
	var b strings.Builder
	b.WriteString("You are being used as a text-completion backend by Windshift Crew. Do not call any tools and do not change any data. ")
	b.WriteString("Follow the instructions below and reply only with the requested text.\n\n")
	for _, m := range msgs {
		switch m.Role {
		case "system":
			b.WriteString("## Instructions\n\n")
		case "assistant":
			b.WriteString("## Your previous reply\n\n")
		default:
			b.WriteString("## Input\n\n")
		}
		b.WriteString(strings.TrimSpace(m.Content))
		b.WriteString("\n\n")
	}
	return strings.TrimSpace(b.String())
}

func errorText(body []byte) string {
	var e struct {
		Error   any    `json:"error"`
		Message string `json:"message"`
		Details struct {
			ProviderError string `json:"provider_error"`
		} `json:"details"`
	}
	if json.Unmarshal(body, &e) == nil {
		msg := e.Message
		if s, ok := e.Error.(string); ok && msg == "" {
			msg = s
		}
		if m, ok := e.Error.(map[string]any); ok && msg == "" {
			msg, _ = m["message"].(string)
		}
		if pe := e.Details.ProviderError; pe != "" {
			msg = strings.TrimSpace(msg + " " + pe)
			if strings.Contains(pe, "context size") {
				msg += " — Windshift's assistant prompt and tools already use most of this model's context window. " +
					"Increase the model's context size on the AI server, or give the crew its own ai.connection in crew.yaml."
			}
		}
		if msg != "" {
			return msg
		}
	}
	s := strings.TrimSpace(string(body))
	if len(s) > 300 {
		s = s[:300] + "…"
	}
	return s
}
