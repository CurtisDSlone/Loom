package engine

// file-kw: trace event sink jsonl console emit scope step render terminal-clean control-character

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"
	"unicode"
)

// Event is one thing that happened. Every unit emits; this file is the only one that writes.
type Event struct {
	Seq    int            `json:"seq"`
	At     time.Time      `json:"at"`
	Scope  string         `json:"scope"`
	Depth  int            `json:"depth"`
	Name   string         `json:"event"`
	Fields map[string]any `json:"fields,omitempty"`
}

// Sink is somewhere events go.
type Sink interface {
	Emit(Event)
}

// Hub stamps events with a sequence number and a time, and fans them out. A sink that fails is
// dropped rather than stopping the run: losing the trace is better than losing the work.
// Live receives streamed text. Thinking is always shown; a reply only under --verbose, because a
// recipe's result belongs on stdout once, not twice.
type Live interface {
	Thinking(scope, delta string)
	Reply(scope, delta string)
	EndBlock(scope string)
}

type Hub struct {
	mu     sync.Mutex
	seq    int
	sinks  []Sink
	live   Live
	Now    func() time.Time
	OnFail func(string)
}

// WithLive attaches the writer streamed text goes to.
func (h *Hub) WithLive(l Live) *Hub { h.live = l; return h }

func NewHub(sinks ...Sink) *Hub {
	return &Hub{sinks: sinks, Now: time.Now}
}

func (h *Hub) emit(scope string, depth int, name string, fields map[string]any) {
	h.mu.Lock()
	h.seq++
	e := Event{Seq: h.seq, At: h.Now(), Scope: scope, Depth: depth, Name: name, Fields: fields}
	sinks := append([]Sink{}, h.sinks...)
	h.mu.Unlock()
	for _, s := range sinks {
		s.Emit(e)
	}
}

// Scope is what a unit holds: it knows where it is, so callers do not pass it around.
type TraceScope struct {
	hub   *Hub
	scope string
	depth int
}

// Root returns the scope a run starts from.
func (h *Hub) Root() TraceScope { return TraceScope{hub: h} }

// Live is where a unit sends streamed text, or nil when nothing is watching.
func (s TraceScope) Live() Live {
	if s.hub == nil {
		return nil
	}
	return s.hub.live
}

// Enter nests into a called recipe: "triage/route > csharp".
func (s TraceScope) Enter(recipe string) TraceScope {
	next := recipe
	if s.scope != "" {
		next = s.scope + " > " + recipe
	}
	return TraceScope{hub: s.hub, scope: next, depth: s.depth + 1}
}

// ForStep names the step within the current recipe.
func (s TraceScope) ForStep(id string) TraceScope {
	next := id
	if s.scope != "" {
		next = s.scope + "/" + id
	}
	return TraceScope{hub: s.hub, scope: next, depth: s.depth}
}

// Emit records one event.
func (s TraceScope) Emit(name string, fields map[string]any) {
	if s.hub == nil {
		return
	}
	s.hub.emit(s.scope, s.depth, name, fields)
}

func (s TraceScope) Scope() string { return s.scope }

// JSONLSink writes one event per line, flushed, so a run that is interrupted still leaves a
// readable file.
type JSONLSink struct {
	mu sync.Mutex
	w  io.WriteCloser
}

func NewJSONLSink(path string) (*JSONLSink, error) {
	f, err := os.Create(path)
	if err != nil {
		return nil, err
	}
	return &JSONLSink{w: f}, nil
}

func (s *JSONLSink) Emit(e Event) {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, err := json.Marshal(e)
	if err != nil {
		return
	}
	s.w.Write(append(b, '\n'))
}

func (s *JSONLSink) Close() error { return s.w.Close() }

// MemorySink keeps events for tests and for the totals.
type MemorySink struct {
	mu     sync.Mutex
	Events []Event
}

func (s *MemorySink) Emit(e Event) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Events = append(s.Events, e)
}

// Named returns the events with this name.
func (s *MemorySink) Named(name string) []Event {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Event
	for _, e := range s.Events {
		if e.Name == name {
			out = append(out, e)
		}
	}
	return out
}

// Verbosity is how much the console shows.
type Verbosity int

const (
	Quiet Verbosity = iota
	Normal
	Verbose
)

// ConsoleSink writes progress to stderr, so `loom run ... > out.go` still captures only the result.
type ConsoleSink struct {
	mu        sync.Mutex
	W         io.Writer
	Verbosity Verbosity
	streaming bool // a live block is open, so the next event line needs a newline first
}

// Thinking streams a model's reasoning. It goes to stderr and never becomes output or context, so
// `loom run ... > main.go` still captures only the code.
func (s *ConsoleSink) Thinking(scope, delta string) {
	if s.Verbosity == Quiet {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.open()
	fmt.Fprint(s.W, CleanTerminal(delta))
}

// Reply streams the answer itself, under --verbose only: the result is already printed once, and
// printing it twice makes a redirect look wrong.
func (s *ConsoleSink) Reply(scope, delta string) {
	if s.Verbosity < Verbose {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.open()
	fmt.Fprint(s.W, CleanTerminal(delta))
}

// EndBlock closes a live block so the next step line starts on its own.
func (s *ConsoleSink) EndBlock(scope string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.streaming {
		fmt.Fprintln(s.W)
		s.streaming = false
	}
}

func (s *ConsoleSink) open() {
	if !s.streaming {
		fmt.Fprint(s.W, "      ")
		s.streaming = true
	}
}

func (s *ConsoleSink) Emit(e Event) {
	if s.Verbosity == Quiet {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	line := renderEvent(e, s.Verbosity)
	if line == "" {
		return
	}
	// A line printed while text is streaming would land mid-word.
	if s.streaming {
		fmt.Fprintln(s.W)
		s.streaming = false
	}
	fmt.Fprintln(s.W, line)
}

func renderEvent(e Event, v Verbosity) string {
	f := e.Fields
	indent := strings.Repeat("  ", e.Depth)
	switch e.Name {
	case "run.started":
		return fmt.Sprintf("run %s: %s", str(f["runId"]), str(f["recipe"]))
	case "step.started":
		return fmt.Sprintf("%s- %s (%s)", indent, str(f["step"]), str(f["kind"]))
	case "context.bound":
		return fmt.Sprintf("%s    context %s: %v chars, ~%v tokens%s",
			indent, str(f["name"]), f["chars"], f["tokens"], cutNote(f))
	case "fit.planned":
		return fmt.Sprintf("%s    fit: %v -> %v tokens (%s)", indent, f["before"], f["after"], str(f["actions"]))
	case "model.called":
		return fmt.Sprintf("%s    model %s: %v prompt tokens, window %v",
			indent, str(f["model"]), f["promptTokens"], f["window"])
	case "model.replied":
		return fmt.Sprintf("%s    replied: %v tokens in %vms", indent, f["replyTokens"], f["ms"])
	case "check.result":
		status := "passed"
		if f["passed"] != true {
			status = "failed"
		}
		return fmt.Sprintf("%s    check %s: %s", indent, str(f["tool"]), status)
	case "repair.started":
		return fmt.Sprintf("%s    repair %v of %v", indent, f["attempt"], f["of"])
	case "repair.repeated":
		return fmt.Sprintf("%s    repair %v repeated the attempt: stopped", indent, f["attempt"])
	case "tool.ran":
		return fmt.Sprintf("%s    tool %s: exit %v in %vms", indent, str(f["tool"]), f["exit"], f["ms"])
	case "choice.made":
		return fmt.Sprintf("%s    chose %s: %s", indent, str(f["choice"]), str(f["reason"]))
	case "branch.taken":
		return fmt.Sprintf("%s    branch %s -> %s", indent, str(f["value"]), str(f["case"]))
	case "find.ranked":
		return fmt.Sprintf("%s    find %s: %v documents", indent, str(f["dir"]), f["hits"])
	case "step.finished":
		msg := ""
		if m := str(f["message"]); m != "" {
			msg = ": " + m
		}
		return fmt.Sprintf("%s  %s %s%s", indent, str(f["result"]), str(f["step"]), msg)
	case "engine.notice":
		return fmt.Sprintf("%s! %s", indent, str(f["message"]))
	case "run.finished":
		return fmt.Sprintf("%s: %s", str(f["status"]), summaryOf(f))
	case "prompt.assembled":
		if v < Verbose {
			return ""
		}
		return fmt.Sprintf("%s    --- system ---\n%s\n%s    --- input ---\n%s",
			indent, str(f["system"]), indent, str(f["input"]))
	}
	return ""
}

func cutNote(f map[string]any) string {
	if f["truncated"] == true {
		return " (cut)"
	}
	return ""
}

func summaryOf(f map[string]any) string {
	parts := []string{}
	if m := str(f["message"]); m != "" {
		parts = append(parts, m)
	}
	parts = append(parts, fmt.Sprintf("%v steps, %v model calls, %v tokens",
		f["steps"], f["modelCalls"], f["tokens"]))
	return strings.Join(parts, " · ")
}

func str(v any) string {
	if v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	return fmt.Sprint(v)
}

// CleanTerminal makes control and bidi characters visible.
//
// Text from a model or a tool reaches the operator's terminal. A bidi override can make output
// read as something other than what it says, and a stray escape can move the cursor or clear the
// screen; neither should be possible from a document a recipe happened to search up.
func CleanTerminal(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == '\n' || r == '\t':
			b.WriteRune(r)
		case r == '\r':
			// A lone CR would overwrite the line already written.
			continue
		case unicode.Is(unicode.Cf, r) || (r < 0x20) || r == 0x7f:
			fmt.Fprintf(&b, "\\u%04x", r)
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}
