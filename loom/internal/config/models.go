package config

// file-kw: model profile config json openai claude apikey apikeyenv baseurl numctx openrouter ollama xdg

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Model is one configured model profile. The shape is StoaGraph's: a flat array of profiles, each
// naming its provider, its model and where its key comes from.
//
// NumCtx is loom's addition. Ollama's OpenAI-compatible /v1 endpoint accepts an options block and
// ignores it (measured 2026-09-22), so the window cannot be negotiated per call - and the fit stage
// needs a number to size context against. Configuring it makes the value visible and explicit,
// which is also how a hosted provider behaves.
type Model struct {
	Name      string `json:"name"`
	Kind      string `json:"kind"` // "openai" | "claude"
	BaseURL   string `json:"baseUrl,omitempty"`
	ModelID   string `json:"model"`
	APIKey    string `json:"apiKey,omitempty"`
	APIKeyEnv string `json:"apiKeyEnv,omitempty"`
	NumCtx    int    `json:"numCtx,omitempty"`
	Timeout   int    `json:"timeoutSeconds,omitempty"`

	// DropOptions names recipe options this model refuses (some hosted models reject temperature
	// outright). They are left out of its requests, so one recipe runs on any profile unchanged.
	DropOptions []string `json:"dropOptions,omitempty"`
}

// Droppable is what DropOptions may name: the sampling options a recipe can set per call.
var Droppable = map[string]bool{"temperature": true, "num_predict": true, "think": true}

// Key resolves the usable secret: stored directly, else the named environment variable.
func (m Model) Key(getenv func(string) string) string {
	if m.APIKey != "" {
		return m.APIKey
	}
	if m.APIKeyEnv != "" {
		return getenv(m.APIKeyEnv)
	}
	return ""
}

const (
	KindOpenAI = "openai"
	KindClaude = "claude"

	DefaultNumCtx  = 16384
	DefaultTimeout = 120
)

// Models is the configured set.
type Models struct {
	Profiles []Model
	Path     string // where it was read from, for messages
}

// Find returns a profile by name.
func (m *Models) Find(name string) (Model, bool) {
	for _, p := range m.Profiles {
		if p.Name == name {
			return p, true
		}
	}
	return Model{}, false
}

// Names lists the configured profile names.
func (m *Models) Names() []string {
	out := make([]string, 0, len(m.Profiles))
	for _, p := range m.Profiles {
		out = append(out, p.Name)
	}
	return out
}

// ModelsPath returns where models.json is looked for, in order.
func ModelsPath(root string, getenv func(string) string) []string {
	var out []string
	if p := getenv("LOOM_MODELS"); p != "" {
		out = append(out, p)
	}
	out = append(out, filepath.Join(root, "models.json"))
	out = append(out, filepath.Join(root, ".config", "models.json"))
	// XDG, not %APPDATA%: this is the Linux port.
	if x := getenv("XDG_CONFIG_HOME"); x != "" {
		out = append(out, filepath.Join(x, "loom", "models.json"))
	} else if home := getenv("HOME"); home != "" {
		out = append(out, filepath.Join(home, ".config", "loom", "models.json"))
	}
	return out
}

// LoadModels reads the first models.json that exists. A missing file is not an error: a root that
// only lints needs no model at all.
func LoadModels(root string, getenv func(string) string) (*Models, error) {
	for _, p := range ModelsPath(root, getenv) {
		b, err := os.ReadFile(p)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %v", p, err)
		}
		m := &Models{Path: p}
		if len(strings.TrimSpace(string(b))) == 0 {
			return m, nil
		}
		if err := json.Unmarshal(b, &m.Profiles); err != nil {
			return nil, fmt.Errorf("%s: %v", p, err)
		}
		if err := m.check(); err != nil {
			return nil, fmt.Errorf("%s: %v", p, err)
		}
		return m, nil
	}
	return &Models{}, nil
}

// check applies the defaults and refuses a profile that could not be used.
func (m *Models) check() error {
	seen := map[string]bool{}
	for i := range m.Profiles {
		p := &m.Profiles[i]
		if p.Name == "" {
			return fmt.Errorf("a model profile needs a name")
		}
		if seen[p.Name] {
			return fmt.Errorf("two model profiles named %q", p.Name)
		}
		seen[p.Name] = true
		if p.Kind == "" {
			p.Kind = KindOpenAI
		}
		if p.Kind != KindOpenAI && p.Kind != KindClaude {
			return fmt.Errorf("model %q: kind is %s or %s, not %q", p.Name, KindOpenAI, KindClaude, p.Kind)
		}
		if p.ModelID == "" {
			return fmt.Errorf("model %q: a model id is required", p.Name)
		}
		for _, o := range p.DropOptions {
			if !Droppable[o] {
				return fmt.Errorf("model %q: dropOptions can name temperature, num_predict or think, not %q", p.Name, o)
			}
		}
		if p.Kind == KindOpenAI && p.BaseURL == "" {
			return fmt.Errorf("model %q: an openai profile needs a baseUrl", p.Name)
		}
		if p.NumCtx == 0 {
			p.NumCtx = DefaultNumCtx
		}
		if p.Timeout == 0 {
			p.Timeout = DefaultTimeout
		}
	}
	return nil
}
