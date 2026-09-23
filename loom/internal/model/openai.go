package model

// file-kw: openai client chat-completions request reply schema response-format token usage truncate ollama openrouter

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

// OpenAI talks to any OpenAI-compatible chat-completions endpoint. Ollama serves one at /v1, which
// is how loom reaches a local model.
//
// Measured against Ollama 0.34 on 2026-09-22: response_format json_schema with strict and enums
// works, and usage carries prompt_tokens and completion_tokens. An options block is accepted and
// ignored, which is why NumCtx is configured per profile rather than sent per call.
type OpenAI struct {
	BaseURL string
	APIKey  string
	Model   string
	HTTP    *http.Client
}

func (c OpenAI) Name() string { return c.Model }

type oaMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type oaRequest struct {
	Model          string      `json:"model"`
	Messages       []oaMessage `json:"messages"`
	Temperature    *float64    `json:"temperature,omitempty"`
	MaxTokens      *int        `json:"max_tokens,omitempty"`
	ResponseFormat any         `json:"response_format,omitempty"`

	// Ollama and OpenRouter both read a top-level "think" on their OpenAI-compatible endpoints;
	// a server that does not know it ignores it.
	Think *bool `json:"think,omitempty"`
}

type oaResponse struct {
	Choices []struct {
		Message struct {
			Role             string `json:"role"`
			Content          string `json:"content"`
			Reasoning        string `json:"reasoning"`
			ReasoningContent string `json:"reasoning_content"`
		} `json:"message"`
		FinishReason string `json:"finish_reason"`
	} `json:"choices"`
	Usage struct {
		PromptTokens     int `json:"prompt_tokens"`
		CompletionTokens int `json:"completion_tokens"`
	} `json:"usage"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error"`
}

func (c OpenAI) Generate(ctx context.Context, req Request) (Reply, error) {
	model := req.Model
	if model == "" {
		model = c.Model
	}
	body := oaRequest{
		Model:       model,
		Temperature: req.Temperature,
		MaxTokens:   req.NumPredict,
		Think:       req.Think,
	}
	if req.System != "" {
		body.Messages = append(body.Messages, oaMessage{Role: "system", Content: req.System})
	}
	body.Messages = append(body.Messages, oaMessage{Role: "user", Content: req.Input})

	if req.Schema != nil {
		body.ResponseFormat = map[string]any{
			"type": "json_schema",
			"json_schema": map[string]any{
				"name":   req.Schema.Name,
				"strict": req.Schema.Strict,
				"schema": req.Schema.Body,
			},
		}
	}

	raw, err := json.Marshal(body)
	if err != nil {
		return Reply{}, &Error{Model: model, Message: err.Error()}
	}
	url := strings.TrimSuffix(c.BaseURL, "/") + "/chat/completions"
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(raw))
	if err != nil {
		return Reply{}, &Error{Model: model, Message: err.Error()}
	}
	httpReq.Header.Set("Content-Type", "application/json")
	if c.APIKey != "" {
		httpReq.Header.Set("Authorization", "Bearer "+c.APIKey)
	}

	client := c.HTTP
	if client == nil {
		client = &http.Client{Timeout: 120 * time.Second}
	}
	resp, err := client.Do(httpReq)
	if err != nil {
		// A cancelled context is the operator's Ctrl+C, and must not look like a model failure.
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
	var out oaResponse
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
	if len(out.Choices) == 0 {
		return Reply{}, &Error{Model: model, Message: "the reply carried no content"}
	}
	r := Reply{
		Text:         out.Choices[0].Message.Content,
		PromptTokens: out.Usage.PromptTokens,
		ReplyTokens:  out.Usage.CompletionTokens,
		FinishReason: out.Choices[0].FinishReason,
	}
	// Providers spell separate reasoning two ways. It is shown and traced, never output.
	if t := out.Choices[0].Message.Reasoning; t != "" {
		r.Thinking = t
	} else if t := out.Choices[0].Message.ReasoningContent; t != "" {
		r.Thinking = t
	}
	if r.Truncated() {
		return r, fmt.Errorf("model %s: %w after %d tokens", model, ErrTruncated, r.ReplyTokens)
	}
	return r, nil
}

func firstBytes(b []byte, n int) string {
	s := strings.TrimSpace(string(b))
	if len(s) > n {
		return s[:n] + "..."
	}
	return s
}
