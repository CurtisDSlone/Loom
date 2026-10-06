package model

// file-kw: router profile client resolve kind default window key openai claude

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/CurtisDSlone/loom/internal/config"
)

// Clients resolves a profile name to a client and its window. Router is the real one; a test
// supplies its own rather than reaching the network.
type Clients interface {
	For(name string) (Client, int, error)
	// Default is the profile used when nothing names one: the first configured, or "".
	Default() string
}

// Router turns a configured profile into a client. A name with no profile is an error rather than
// a guess: silently talking to a different model than the recipe named would make a run
// unreproducible in a way no trace could show.
type Router struct {
	Models *config.Models
	Getenv func(string) string
}

// For returns the client for a profile name, and the window that profile is configured with.
func (r Router) For(name string) (Client, int, error) {
	if r.Models == nil || len(r.Models.Profiles) == 0 {
		return nil, 0, fmt.Errorf("no models are configured; write models.json (see loom help)")
	}
	p, ok := r.Models.Find(name)
	if !ok {
		return nil, 0, fmt.Errorf("no model profile named %q (configured: %s)", name, join(r.Models.Names()))
	}
	getenv := r.Getenv
	if getenv == nil {
		getenv = func(string) string { return "" }
	}
	key := p.Key(getenv)
	httpClient := &http.Client{Timeout: time.Duration(p.Timeout) * time.Second}

	var c Client
	switch p.Kind {
	case config.KindOpenAI:
		c = OpenAI{BaseURL: p.BaseURL, APIKey: key, Model: p.ModelID, HTTP: httpClient}
	case config.KindClaude:
		if key == "" {
			return nil, 0, fmt.Errorf("model %q: no API key; set %s or apiKey", p.Name, p.APIKeyEnv)
		}
		c = Claude{BaseURL: p.BaseURL, APIKey: key, Model: p.ModelID, HTTP: httpClient}
	default:
		return nil, 0, fmt.Errorf("model %q: unknown kind %q", p.Name, p.Kind)
	}
	if len(p.DropOptions) > 0 {
		c = dropping{Client: c, drop: p.DropOptions}
	}
	return c, p.NumCtx, nil
}

// dropping leaves out the options a profile says its model refuses.
type dropping struct {
	Client
	drop []string
}

func (d dropping) strip(req Request) Request {
	for _, o := range d.drop {
		switch o {
		case "temperature":
			req.Temperature = nil
		case "num_predict":
			req.NumPredict = nil
		case "think":
			req.Think = nil
		}
	}
	return req
}

func (d dropping) Generate(ctx context.Context, req Request) (Reply, error) {
	return d.Client.Generate(ctx, d.strip(req))
}

func (d dropping) GenerateStream(ctx context.Context, req Request, onChunk Stream) (Reply, error) {
	return d.Client.GenerateStream(ctx, d.strip(req), onChunk)
}

// Default is the first configured profile, so a root with one model needs no model: line anywhere.
func (r Router) Default() string {
	if r.Models == nil || len(r.Models.Profiles) == 0 {
		return ""
	}
	return r.Models.Profiles[0].Name
}

func join(names []string) string {
	out := ""
	for i, n := range names {
		if i > 0 {
			out += ", "
		}
		out += n
	}
	if out == "" {
		return "none"
	}
	return out
}
