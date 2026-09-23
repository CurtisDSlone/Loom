// Package model is the one way a step reaches a language model.
//
// A profile selects a provider, not an agent loop. The model fills a slot the recipe declared and
// the engine decides what happens with the value; nothing here can run a tool or pick a route.
package model

// file-kw: model interface request reply schema client error truncated thinking token

import (
	"context"
	"errors"
	"fmt"
)

// Request is one call: a System slot the operator wrote, an Input slot the engine assembled, and
// the settings that apply.
type Request struct {
	System string
	Input  string

	Model       string
	NumCtx      int
	Temperature *float64
	NumPredict  *int

	// Think asks a model that reasons separately to do so. Not every model or endpoint supports
	// it; a provider that cannot sends nothing rather than failing the call, and says so once.
	Think *bool

	// Schema constrains the reply to JSON of this shape. It is what makes `fills` and `choose`
	// return something the engine can act on rather than something it has to parse hopefully.
	Schema *Schema
}

// Schema is a JSON Schema for a constrained reply.
type Schema struct {
	Name   string
	Strict bool
	Body   map[string]any
}

// Reply is what came back.
type Reply struct {
	Text         string
	PromptTokens int
	ReplyTokens  int
	FinishReason string
	Thinking     string
}

// Truncated reports whether the model stopped because it ran out of room rather than because it
// was done. A reply cut off mid-stream is an error, not a shorter answer.
func (r Reply) Truncated() bool {
	return r.FinishReason == "length"
}

// Client is a provider. Two exist: openai (which also serves Ollama through its /v1 endpoint) and
// claude.
type Client interface {
	Generate(ctx context.Context, req Request) (Reply, error)
	Name() string
}

// Error is a model call that failed, with enough to tell the operator what to do.
type Error struct {
	Model   string
	Status  int
	Message string
}

func (e *Error) Error() string {
	if e.Status != 0 {
		return fmt.Sprintf("model %s: %s (HTTP %d)", e.Model, e.Message, e.Status)
	}
	return fmt.Sprintf("model %s: %s", e.Model, e.Message)
}

// ErrTruncated is returned when a reply stopped for lack of room. It is an error rather than a
// short answer because acting on half a value is worse than failing the step.
var ErrTruncated = errors.New("the reply was cut off before it finished")
