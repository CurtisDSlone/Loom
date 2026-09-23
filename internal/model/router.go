package model

import (
	"fmt"
	"net/http"
	"time"

	"github.com/CurtisDSlone/loom/internal/config"
)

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

	switch p.Kind {
	case config.KindOpenAI:
		return OpenAI{BaseURL: p.BaseURL, APIKey: key, Model: p.ModelID, HTTP: httpClient}, p.NumCtx, nil
	case config.KindClaude:
		if key == "" {
			return nil, 0, fmt.Errorf("model %q: no API key; set %s or apiKey", p.Name, p.APIKeyEnv)
		}
		return Claude{BaseURL: p.BaseURL, APIKey: key, Model: p.ModelID, HTTP: httpClient}, p.NumCtx, nil
	default:
		return nil, 0, fmt.Errorf("model %q: unknown kind %q", p.Name, p.Kind)
	}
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
