package model

// file-kw: claude anthropic messages-api client system max-tokens tool-use constrained stop-reason

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// Claude talks to the Anthropic Messages API.
//
// Two differences from the OpenAI shape that matter here: the system prompt is a top-level field
// rather than a message, and max_tokens is required. Constrained JSON is done with a tool the model
// must use, since the Messages API has no response_format.
type Claude struct {
	BaseURL string // defaults to https://api.anthropic.com
	APIKey  string
	Model   string
	HTTP    *http.Client
}

func (c Claude) Name() string { return c.Model }

const (
	anthropicVersion = "2023-06-01"
	// The Messages API requires max_tokens. This is the ceiling when a recipe does not set one;
	// a step that needs more says so with num_predict.
	defaultMaxTokens = 4096

	// The smallest budget the API accepts for extended thinking.
	minThinkingBudget = 1024
)

type clRequest struct {
	Model       string      `json:"model"`
	MaxTokens   int         `json:"max_tokens"`
	System      string      `json:"system,omitempty"`
	Messages    []oaMessage `json:"messages"`
	Temperature *float64    `json:"temperature,omitempty"`
	Tools       []clTool    `json:"tools,omitempty"`
	ToolChoice  any         `json:"tool_choice,omitempty"`

	// Extended thinking is an object with a token budget, not a boolean, and the budget has to
	// leave room for the answer inside max_tokens.
	Thinking any `json:"thinking,omitempty"`
}

type clTool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"input_schema"`
}

type clResponse struct {
	Content []struct {
		Type  string          `json:"type"`
		Text  string          `json:"text"`
		Name  string          `json:"name"`
		Input json.RawMessage `json:"input"`
	} `json:"content"`
	StopReason string `json:"stop_reason"`
	Usage      struct {
		InputTokens  int `json:"input_tokens"`
		OutputTokens int `json:"output_tokens"`
	} `json:"usage"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error"`
}

func (c Claude) Generate(ctx context.Context, req Request) (Reply, error) {
	model := req.Model
	if model == "" {
		model = c.Model
	}
	maxTokens := defaultMaxTokens
	if req.NumPredict != nil && *req.NumPredict > 0 {
		maxTokens = *req.NumPredict
	}
	body := clRequest{
		Model:       model,
		MaxTokens:   maxTokens,
		System:      req.System,
		Temperature: req.Temperature,
		Messages:    []oaMessage{{Role: "user", Content: req.Input}},
	}
	// Extended thinking needs a budget under max_tokens, and the two together are what the model
	// may spend. Half, floored at a useful minimum, leaves the answer room.
	if req.Think != nil && *req.Think {
		budget := maxTokens / 2
		if budget < minThinkingBudget {
			budget = minThinkingBudget
		}
		if budget >= maxTokens {
			// Raise the ceiling rather than starve the answer.
			body.MaxTokens = budget + defaultMaxTokens
		}
		body.Thinking = map[string]any{"type": "enabled", "budget_tokens": budget}
	}

	// The Messages API has no response_format, so a constrained reply is a tool the model must
	// use: its input schema is the shape, and tool_choice makes using it the only way to answer.
	if req.Schema != nil {
		body.Tools = []clTool{{
			Name:        req.Schema.Name,
			Description: "Return the result in this shape.",
			InputSchema: req.Schema.Body,
		}}
		body.ToolChoice = map[string]any{"type": "tool", "name": req.Schema.Name}
	}

	raw, err := json.Marshal(body)
	if err != nil {
		return Reply{}, &Error{Model: model, Message: err.Error()}
	}
	base := c.BaseURL
	if base == "" {
		base = "https://api.anthropic.com"
	}
	url := strings.TrimSuffix(base, "/") + "/v1/messages"
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(raw))
	if err != nil {
		return Reply{}, &Error{Model: model, Message: err.Error()}
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("x-api-key", c.APIKey)
	httpReq.Header.Set("anthropic-version", anthropicVersion)

	client := c.HTTP
	if client == nil {
		client = &http.Client{Timeout: 120 * time.Second}
	}
	resp, err := client.Do(httpReq)
	if err != nil {
		if ctx.Err() != nil {
			return Reply{}, ctx.Err()
		}
		return Reply{}, &Error{Model: model, Message: err.Error()}
	}
	defer resp.Body.Close()

	data, err := io.ReadAll(resp.Body)
	if err != nil {
		if ctx.Err() != nil {
			return Reply{}, ctx.Err()
		}
		return Reply{}, &Error{Model: model, Message: "the connection dropped before the reply finished"}
	}
	var out clResponse
	if err := json.Unmarshal(data, &out); err != nil {
		return Reply{}, &Error{Model: model, Status: resp.StatusCode,
			Message: fmt.Sprintf("the reply was not JSON: %s", firstBytes(data, 200))}
	}
	if resp.StatusCode != http.StatusOK {
		msg := fmt.Sprintf("the server refused the call: %s", firstBytes(data, 200))
		if out.Error != nil && out.Error.Message != "" {
			msg = out.Error.Message
		}
		return Reply{}, &Error{Model: model, Status: resp.StatusCode, Message: msg}
	}

	r := Reply{
		PromptTokens: out.Usage.InputTokens,
		ReplyTokens:  out.Usage.OutputTokens,
		FinishReason: stopReason(out.StopReason),
	}
	var text strings.Builder
	for _, blk := range out.Content {
		switch blk.Type {
		case "text":
			text.WriteString(blk.Text)
		case "tool_use":
			// A constrained reply arrives as the tool's input: that JSON is the value.
			text.Write(blk.Input)
		case "thinking":
			r.Thinking += blk.Text
		}
	}
	r.Text = text.String()
	if r.Text == "" {
		return r, &Error{Model: model, Message: "the reply carried no content"}
	}
	if r.Truncated() {
		return r, fmt.Errorf("model %s: %w after %d tokens", model, ErrTruncated, r.ReplyTokens)
	}
	return r, nil
}

// stopReason maps Anthropic's names onto the ones the engine checks, so Truncated means the same
// thing whichever provider answered.
func stopReason(s string) string {
	if s == "max_tokens" {
		return "length"
	}
	return s
}
