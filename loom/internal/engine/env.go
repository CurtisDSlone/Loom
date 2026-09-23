package engine

// file-kw: environment table layer tool inherit allow reserved loom_root workspace export platform-base

import (
	"os"
	"sort"
	"strings"
)

// Reserved names the engine sets. A tool cannot override one, because a tool that could lie about
// the root, the workspace or the run id could mislead every other tool in the run.
const (
	EnvRoot      = "LOOM_ROOT"
	EnvWorkspace = "LOOM_WORKSPACE"
	EnvRunID     = "LOOM_RUN_ID"
	EnvExport    = "LOOM_ENV"
)

// UnixBase is what a tool process starts with from the operator's shell. Nothing else is
// inherited: a tool sees what it was given, so what it depends on is visible in tools.yaml rather
// than in whoever happened to run it.
var UnixBase = []string{"PATH", "HOME", "LANG", "TMPDIR", "USER"}

// EnvTable is a tool's environment, built in layers. Later layers win.
type EnvTable struct {
	values map[string]string
	layers map[string]string // where each value came from, for the trace
}

const (
	LayerPlatform = "platform"
	LayerAllow    = "env_allow"
	LayerRecipe   = "recipe"
	LayerExports  = "exports"
	LayerStep     = "step"
	LayerReserved = "reserved"
)

// NewEnvTable builds the base: the platform set and env_allow, copied from the operator's
// environment.
func NewEnvTable(getenv func(string) (string, bool), allow []string) *EnvTable {
	t := &EnvTable{values: map[string]string{}, layers: map[string]string{}}
	for _, n := range UnixBase {
		if v, ok := getenv(n); ok {
			t.set(n, v, LayerPlatform)
		}
	}
	for _, n := range allow {
		if v, ok := getenv(n); ok {
			t.set(n, v, LayerAllow)
		}
	}
	return t
}

// set records a value and which layer put it there. Names compare case-sensitively: this is Linux,
// where FOO and foo are two variables.
func (t *EnvTable) set(name, value, layer string) {
	t.values[name] = value
	t.layers[name] = layer
}

// With returns a copy with more values layered on.
func (t *EnvTable) With(layer string, entries map[string]string) *EnvTable {
	out := &EnvTable{values: map[string]string{}, layers: map[string]string{}}
	for k, v := range t.values {
		out.values[k] = v
		out.layers[k] = t.layers[k]
	}
	for k, v := range entries {
		// LOOM_* belongs to the engine wherever it is written.
		if strings.HasPrefix(strings.ToUpper(k), "LOOM_") {
			continue
		}
		out.set(k, v, layer)
	}
	return out
}

// WithReserved layers the engine's own names, which nothing else can override.
func (t *EnvTable) WithReserved(root, workspace, runID, exportFile string) *EnvTable {
	out := t.With(LayerReserved, nil)
	out.set(EnvRoot, root, LayerReserved)
	out.set(EnvWorkspace, workspace, LayerReserved)
	out.set(EnvRunID, runID, LayerReserved)
	if exportFile != "" {
		out.set(EnvExport, exportFile, LayerReserved)
	}
	return out
}

// Get reads one value.
func (t *EnvTable) Get(name string) (string, bool) {
	v, ok := t.values[name]
	return v, ok
}

// Environ renders the table as a process environment, sorted so a trace is reproducible.
func (t *EnvTable) Environ() []string {
	out := make([]string, 0, len(t.values))
	for k, v := range t.values {
		out = append(out, k+"="+v)
	}
	sort.Strings(out)
	return out
}

// Names lists the variable names, sorted. The trace records names, never values.
func (t *EnvTable) Names() []string {
	out := make([]string, 0, len(t.values))
	for k := range t.values {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// OsGetenv is the operator's own environment.
func OsGetenv(name string) (string, bool) { return os.LookupEnv(name) }
