package model

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/CurtisDSlone/loom/internal/config"
)

// fakeServer replies with whatever the handler writes, and records the request body.
func fakeServer(t *testing.T, status int, reply string) (*httptest.Server, *map[string]any) {
	t.Helper()
	got := map[string]any{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &got)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		io.WriteString(w, reply)
	}))
	t.Cleanup(srv.Close)
	return srv, &got
}

const okReply = `{"choices":[{"message":{"role":"assistant","content":"hello"},"finish_reason":"stop"}],
	"usage":{"prompt_tokens":10,"completion_tokens":3}}`

func TestOpenAIGenerate(t *testing.T) {
	srv, got := fakeServer(t, 200, okReply)
	c := OpenAI{BaseURL: srv.URL, Model: "m", APIKey: "k", HTTP: srv.Client()}

	r, err := c.Generate(context.Background(), Request{System: "sys", Input: "in"})
	if err != nil {
		t.Fatal(err)
	}
	if r.Text != "hello" || r.PromptTokens != 10 || r.ReplyTokens != 3 {
		t.Errorf("reply = %+v", r)
	}
	// The System slot goes in as a system message, the Input as the user message.
	msgs := (*got)["messages"].([]any)
	if len(msgs) != 2 {
		t.Fatalf("messages = %v", msgs)
	}
	first := msgs[0].(map[string]any)
	if first["role"] != "system" || first["content"] != "sys" {
		t.Errorf("system message = %v", first)
	}
}

func TestOpenAISchemaIsSent(t *testing.T) {
	srv, got := fakeServer(t, 200, okReply)
	c := OpenAI{BaseURL: srv.URL, Model: "m", HTTP: srv.Client()}
	_, err := c.Generate(context.Background(), Request{
		Input: "in",
		Schema: &Schema{Name: "choice", Strict: true, Body: map[string]any{
			"type": "object", "properties": map[string]any{"choice": map[string]any{"type": "string"}},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	rf, ok := (*got)["response_format"].(map[string]any)
	if !ok || rf["type"] != "json_schema" {
		t.Fatalf("response_format = %v", (*got)["response_format"])
	}
	js := rf["json_schema"].(map[string]any)
	if js["name"] != "choice" || js["strict"] != true {
		t.Errorf("json_schema = %v", js)
	}
}

// A reply cut off for lack of room is an error: acting on half a value is worse than failing.
func TestOpenAITruncatedIsAnError(t *testing.T) {
	reply := `{"choices":[{"message":{"content":"half"},"finish_reason":"length"}],"usage":{"completion_tokens":100}}`
	srv, _ := fakeServer(t, 200, reply)
	c := OpenAI{BaseURL: srv.URL, Model: "m", HTTP: srv.Client()}
	_, err := c.Generate(context.Background(), Request{Input: "in"})
	if !errors.Is(err, ErrTruncated) {
		t.Errorf("err = %v, want ErrTruncated", err)
	}
}

func TestOpenAIErrors(t *testing.T) {
	// A refused call carries the server's message.
	srv, _ := fakeServer(t, 400, `{"error":{"message":"model not found"}}`)
	c := OpenAI{BaseURL: srv.URL, Model: "m", HTTP: srv.Client()}
	_, err := c.Generate(context.Background(), Request{Input: "in"})
	if err == nil || !strings.Contains(err.Error(), "model not found") {
		t.Errorf("err = %v", err)
	}
	// A reply that is not JSON says so rather than being parsed hopefully.
	srv2, _ := fakeServer(t, 200, `<html>bad gateway</html>`)
	c2 := OpenAI{BaseURL: srv2.URL, Model: "m", HTTP: srv2.Client()}
	if _, err := c2.Generate(context.Background(), Request{Input: "in"}); err == nil {
		t.Error("want an error for a non-JSON reply")
	}
	// No choices is not an empty answer.
	srv3, _ := fakeServer(t, 200, `{"choices":[]}`)
	c3 := OpenAI{BaseURL: srv3.URL, Model: "m", HTTP: srv3.Client()}
	if _, err := c3.Generate(context.Background(), Request{Input: "in"}); err == nil {
		t.Error("want an error when no content came back")
	}
}

// Ctrl+C must not look like a model failure.
func TestOpenAICancellation(t *testing.T) {
	srv, _ := fakeServer(t, 200, okReply)
	c := OpenAI{BaseURL: srv.URL, Model: "m", HTTP: srv.Client()}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := c.Generate(ctx, Request{Input: "in"})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want context.Canceled", err)
	}
}

const claudeReply = `{"content":[{"type":"text","text":"hi"}],"stop_reason":"end_turn",
	"usage":{"input_tokens":7,"output_tokens":2}}`

func TestClaudeGenerate(t *testing.T) {
	srv, got := fakeServer(t, 200, claudeReply)
	c := Claude{BaseURL: srv.URL, Model: "claude-x", APIKey: "k", HTTP: srv.Client()}
	r, err := c.Generate(context.Background(), Request{System: "sys", Input: "in"})
	if err != nil {
		t.Fatal(err)
	}
	if r.Text != "hi" || r.PromptTokens != 7 || r.ReplyTokens != 2 {
		t.Errorf("reply = %+v", r)
	}
	// The system prompt is a top-level field here, not a message.
	if (*got)["system"] != "sys" {
		t.Errorf("system = %v", (*got)["system"])
	}
	// max_tokens is required by the API.
	if _, ok := (*got)["max_tokens"]; !ok {
		t.Error("max_tokens must be sent")
	}
}

// The Messages API has no response_format, so a constrained reply is a forced tool call.
func TestClaudeSchemaUsesForcedTool(t *testing.T) {
	reply := `{"content":[{"type":"tool_use","name":"choice","input":{"choice":"a"}}],
		"stop_reason":"tool_use","usage":{"input_tokens":1,"output_tokens":1}}`
	srv, got := fakeServer(t, 200, reply)
	c := Claude{BaseURL: srv.URL, Model: "claude-x", APIKey: "k", HTTP: srv.Client()}
	r, err := c.Generate(context.Background(), Request{
		Input:  "in",
		Schema: &Schema{Name: "choice", Body: map[string]any{"type": "object"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	// The tool's input is the value.
	if !strings.Contains(r.Text, `"choice":"a"`) {
		t.Errorf("text = %q", r.Text)
	}
	tc, ok := (*got)["tool_choice"].(map[string]any)
	if !ok || tc["name"] != "choice" {
		t.Errorf("tool_choice = %v", (*got)["tool_choice"])
	}
}

// max_tokens means the same thing as finish_reason length, whichever provider answered.
func TestClaudeTruncated(t *testing.T) {
	reply := `{"content":[{"type":"text","text":"half"}],"stop_reason":"max_tokens","usage":{"output_tokens":9}}`
	srv, _ := fakeServer(t, 200, reply)
	c := Claude{BaseURL: srv.URL, Model: "m", APIKey: "k", HTTP: srv.Client()}
	if _, err := c.Generate(context.Background(), Request{Input: "in"}); !errors.Is(err, ErrTruncated) {
		t.Errorf("err = %v, want ErrTruncated", err)
	}
}

func TestRouter(t *testing.T) {
	models := &config.Models{Profiles: []config.Model{
		{Name: "native", Kind: config.KindOpenAI, BaseURL: "http://x/v1", ModelID: "m", APIKey: "k", NumCtx: 8192, Timeout: 30},
		{Name: "claude", Kind: config.KindClaude, ModelID: "c", APIKeyEnv: "KEY", NumCtx: 200000, Timeout: 30},
	}}
	r := Router{Models: models, Getenv: func(n string) string {
		if n == "KEY" {
			return "secret"
		}
		return ""
	}}

	c, ctx, err := r.For("native")
	if err != nil || ctx != 8192 {
		t.Fatalf("native: %v ctx %d", err, ctx)
	}
	if _, ok := c.(OpenAI); !ok {
		t.Errorf("native should be an OpenAI client, got %T", c)
	}
	c, ctx, err = r.For("claude")
	if err != nil || ctx != 200000 {
		t.Fatalf("claude: %v ctx %d", err, ctx)
	}
	if _, ok := c.(Claude); !ok {
		t.Errorf("claude should be a Claude client, got %T", c)
	}

	// An unknown name is an error, never a guess: quietly using another model would make a run
	// unreproducible in a way no trace could show.
	if _, _, err := r.For("nope"); err == nil {
		t.Error("an unknown profile must be an error")
	}
	// A claude profile with no key cannot be used.
	noKey := Router{Models: &config.Models{Profiles: []config.Model{
		{Name: "c", Kind: config.KindClaude, ModelID: "m", APIKeyEnv: "MISSING"},
	}}, Getenv: func(string) string { return "" }}
	if _, _, err := noKey.For("c"); err == nil {
		t.Error("a claude profile with no key must be an error")
	}
	// No models at all says what to do.
	empty := Router{Models: &config.Models{}}
	if _, _, err := empty.For("x"); err == nil || !strings.Contains(err.Error(), "models.json") {
		t.Errorf("err = %v", err)
	}
}

// think: in a recipe has to reach the provider, or it is a key that does nothing.
func TestThinkIsSent(t *testing.T) {
	yes := true
	srv, got := fakeServer(t, 200, okReply)
	c := OpenAI{BaseURL: srv.URL, Model: "m", HTTP: srv.Client()}
	if _, err := c.Generate(context.Background(), Request{Input: "in", Think: &yes}); err != nil {
		t.Fatal(err)
	}
	if (*got)["think"] != true {
		t.Errorf("openai: think = %v, want true", (*got)["think"])
	}
	// Unset means nothing is sent, so a server that does not know the field never sees it.
	srv2, got2 := fakeServer(t, 200, okReply)
	c2 := OpenAI{BaseURL: srv2.URL, Model: "m", HTTP: srv2.Client()}
	if _, err := c2.Generate(context.Background(), Request{Input: "in"}); err != nil {
		t.Fatal(err)
	}
	if _, present := (*got2)["think"]; present {
		t.Error("openai: think should not be sent when it is unset")
	}
}

// Claude spells it as an object with a budget, and the budget must leave the answer room.
func TestClaudeThinkingBudget(t *testing.T) {
	yes := true
	srv, got := fakeServer(t, 200, claudeReply)
	c := Claude{BaseURL: srv.URL, Model: "m", APIKey: "k", HTTP: srv.Client()}
	if _, err := c.Generate(context.Background(), Request{Input: "in", Think: &yes}); err != nil {
		t.Fatal(err)
	}
	th, ok := (*got)["thinking"].(map[string]any)
	if !ok || th["type"] != "enabled" {
		t.Fatalf("claude: thinking = %v", (*got)["thinking"])
	}
	budget, _ := th["budget_tokens"].(float64)
	maxTok, _ := (*got)["max_tokens"].(float64)
	if budget < 1024 {
		t.Errorf("budget = %v, want at least the API minimum", budget)
	}
	if budget >= maxTok {
		t.Errorf("budget %v leaves no room under max_tokens %v", budget, maxTok)
	}
}

// Reasoning that arrives separately is captured, never mixed into the output.
func TestReasoningIsCaptured(t *testing.T) {
	reply := `{"choices":[{"message":{"content":"the answer","reasoning":"first I considered"},
		"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1}}`
	srv, _ := fakeServer(t, 200, reply)
	c := OpenAI{BaseURL: srv.URL, Model: "m", HTTP: srv.Client()}
	r, err := c.Generate(context.Background(), Request{Input: "in"})
	if err != nil {
		t.Fatal(err)
	}
	if r.Text != "the answer" {
		t.Errorf("text = %q; reasoning must not be mixed in", r.Text)
	}
	if r.Thinking != "first I considered" {
		t.Errorf("thinking = %q", r.Thinking)
	}
}

// A streamed reply arrives in pieces and still assembles into the same thing a blocking call
// returns - a caller that wants both gets both.
func TestOpenAIStream(t *testing.T) {
	frames := strings.Join([]string{
		`data: {"choices":[{"delta":{"content":"Hello"}}]}`,
		`data: {"choices":[{"delta":{"reasoning":"thinking first"}}]}`,
		`data: {"choices":[{"delta":{"content":" world"},"finish_reason":"stop"}]}`,
		`data: {"usage":{"prompt_tokens":7,"completion_tokens":3}}`,
		`data: [DONE]`,
	}, "\n\n")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, frames)
	}))
	defer srv.Close()

	c := OpenAI{BaseURL: srv.URL, Model: "m", HTTP: srv.Client()}
	var got []string
	r, err := c.GenerateStream(context.Background(), Request{Input: "in"}, func(ch Chunk) {
		if ch.Text != "" {
			got = append(got, ch.Text)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if r.Text != "Hello world" {
		t.Errorf("text = %q", r.Text)
	}
	if strings.Join(got, "|") != "Hello| world" {
		t.Errorf("chunks = %v", got)
	}
	// Thinking is captured separately and never mixed into the text.
	if r.Thinking != "thinking first" {
		t.Errorf("thinking = %q", r.Thinking)
	}
	if r.PromptTokens != 7 || r.ReplyTokens != 3 {
		t.Errorf("usage = %d/%d; a stream without usage would count as free", r.PromptTokens, r.ReplyTokens)
	}
}

// A stream that stops before [DONE] is an error: a reply cut off mid-stream is not a shorter reply.
func TestStreamCutOffIsAnError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, `data: {"choices":[{"delta":{"content":"half"}}]}`+"\n\n")
	}))
	defer srv.Close()
	c := OpenAI{BaseURL: srv.URL, Model: "m", HTTP: srv.Client()}
	_, err := c.GenerateStream(context.Background(), Request{Input: "in"}, func(Chunk) {})
	if err == nil || !strings.Contains(err.Error(), "before the reply finished") {
		t.Errorf("err = %v", err)
	}
}

func TestClaudeStream(t *testing.T) {
	frames := strings.Join([]string{
		`data: {"type":"message_start","message":{"usage":{"input_tokens":5}}}`,
		`data: {"type":"content_block_delta","delta":{"type":"thinking_delta","thinking":"let me see"}}`,
		`data: {"type":"content_block_delta","delta":{"type":"text_delta","text":"the "}}`,
		`data: {"type":"content_block_delta","delta":{"type":"text_delta","text":"answer"}}`,
		`data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":4}}`,
		`data: {"type":"message_stop"}`,
	}, "\n\n")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, frames)
	}))
	defer srv.Close()

	c := Claude{BaseURL: srv.URL, Model: "m", APIKey: "k", HTTP: srv.Client()}
	r, err := c.GenerateStream(context.Background(), Request{Input: "in"}, func(Chunk) {})
	if err != nil {
		t.Fatal(err)
	}
	if r.Text != "the answer" || r.Thinking != "let me see" {
		t.Errorf("text = %q thinking = %q", r.Text, r.Thinking)
	}
	if r.PromptTokens != 5 || r.ReplyTokens != 4 {
		t.Errorf("usage = %d/%d", r.PromptTokens, r.ReplyTokens)
	}
}

// A profile's dropOptions keep refused options out of the request, whatever the recipe set.
func TestDropOptionsStripsRequest(t *testing.T) {
	temp, n := 0.2, 100
	d := dropping{drop: []string{"temperature"}}
	got := d.strip(Request{Temperature: &temp, NumPredict: &n})
	if got.Temperature != nil || got.NumPredict == nil {
		t.Errorf("temperature should be dropped and num_predict kept: %+v", got)
	}
}
