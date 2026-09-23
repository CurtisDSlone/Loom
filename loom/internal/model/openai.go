package model

// file-kw: openai client chat-completions request reply schema response-format token usage truncate ollama openrouter

import (
	"bufio"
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

	Stream        bool `json:"stream,omitempty"`
	StreamOptions any  `json:"stream_options,omitempty"`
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
	return c.GenerateStream(ctx, req, nil)
}

// GenerateStream streams when onChunk is given, and blocks when it is not.
func (c OpenAI) GenerateStream(ctx context.Context, req Request, onChunk Stream) (Reply, error) {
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
	if onChunk != nil {
		body.Stream = true
		// Without this many servers omit usage entirely on a stream, and the budget would count
		// every streamed call as free.
		body.StreamOptions = map[string]any{"include_usage": true}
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

	if onChunk != nil {
		if resp.StatusCode != http.StatusOK {
			data, _ := io.ReadAll(resp.Body)
			return Reply{}, &Error{Model: model, Status: resp.StatusCode,
				Message: fmt.Sprintf("the server refused the call: %s", firstBytes(data, 200))}
		}
		return readSSE(ctx, resp.Body, model, onChunk)
	}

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

// sseChunk is one delta frame of an OpenAI-compatible stream.
type sseChunk struct {
	Choices []struct {
		Delta struct {
			Content          string `json:"content"`
			Reasoning        string `json:"reasoning"`
			ReasoningContent string `json:"reasoning_content"`
		} `json:"delta"`
		FinishReason string `json:"finish_reason"`
	} `json:"choices"`
	Usage *struct {
		PromptTokens     int `json:"prompt_tokens"`
		CompletionTokens int `json:"completion_tokens"`
	} `json:"usage"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error"`
}

// readSSE assembles a server-sent-event stream into one reply, calling onChunk as text arrives.
//
// A frame that does not parse is skipped rather than failing the call: servers differ in what they
// send around the edges, and one malformed keep-alive should not lose a reply that is otherwise
// arriving fine. A stream that ends before [DONE] IS an error - a reply cut off mid-stream is not
// a shorter reply.
func readSSE(ctx context.Context, body io.Reader, model string, onChunk Stream) (Reply, error) {
	var r Reply
	var text, thinking strings.Builder
	done := false

	sc := bufio.NewScanner(body)
	sc.Buffer(make([]byte, 0, 64*1024), 8*1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || !strings.HasPrefix(line, "data:") {
			continue
		}
		payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if payload == "[DONE]" {
			done = true
			break
		}
		var ch sseChunk
		if err := json.Unmarshal([]byte(payload), &ch); err != nil {
			continue
		}
		if ch.Error != nil && ch.Error.Message != "" {
			return r, &Error{Model: model, Message: ch.Error.Message}
		}
		if ch.Usage != nil {
			r.PromptTokens = ch.Usage.PromptTokens
			r.ReplyTokens = ch.Usage.CompletionTokens
		}
		for _, c := range ch.Choices {
			if c.FinishReason != "" {
				r.FinishReason = c.FinishReason
			}
			reason := c.Delta.Reasoning
			if reason == "" {
				reason = c.Delta.ReasoningContent
			}
			if c.Delta.Content == "" && reason == "" {
				continue
			}
			text.WriteString(c.Delta.Content)
			thinking.WriteString(reason)
			onChunk(Chunk{Text: c.Delta.Content, Thinking: reason})
		}
	}
	if err := sc.Err(); err != nil {
		if ctx.Err() != nil {
			return r, ctx.Err()
		}
		return r, &Error{Model: model, Message: "the connection dropped before the reply finished"}
	}
	if !done {
		if ctx.Err() != nil {
			return r, ctx.Err()
		}
		return r, &Error{Model: model, Message: "the stream ended before the reply finished"}
	}

	r.Text, r.Thinking = text.String(), thinking.String()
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
