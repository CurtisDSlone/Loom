package engine

// file-kw: tool process run argv exec timeout kill process-group pgid grandchild stdin encoding utf16 export

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/CurtisDSlone/loom/internal/tools"
)

// ToolResult is what a tool run produced.
type ToolResult struct {
	Stdout   string
	Stderr   string
	ExitCode int
	Argv     []string
	TimedOut bool
	Exports  map[string]string
}

// Output is what becomes the step's output: stdout, with stderr appended under a marker so a tool
// that says something useful on stderr is not silently discarded.
func (r ToolResult) Output() string {
	if strings.TrimSpace(r.Stderr) == "" {
		return r.Stdout
	}
	return strings.TrimRight(r.Stdout, "\n") + "\n[stderr]\n" + r.Stderr
}

// ToolError is a tool that could not be run or did not succeed.
type ToolError struct{ Message string }

func (e *ToolError) Error() string { return e.Message }

// RunTool starts a declared tool and waits for it.
//
// Every value has already been checked against its argument's type, enum and pattern; this is
// where the process actually starts, with an argv array and never a shell.
func RunTool(ctx context.Context, t *tools.Tool, cat *tools.Catalog, values map[string]string,
	stdin string, env *EnvTable, root string) (ToolResult, error) {

	argv, err := BuildArgv(t, cat, values, root)
	if err != nil {
		return ToolResult{}, err
	}
	res := ToolResult{Argv: argv}

	timeout := t.Timeout
	if timeout <= 0 {
		timeout = tools.DefaultToolTimeout
	}
	runCtx, cancel := context.WithTimeout(ctx, time.Duration(timeout)*time.Second)
	defer cancel()

	cmd := exec.CommandContext(runCtx, argv[0], argv[1:]...)
	cmd.Dir = root
	cmd.Env = env.Environ()
	if t.Stdin {
		cmd.Stdin = strings.NewReader(stdin)
	}
	var out, errb bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errb

	// Its own process group, so a timeout or Ctrl+C kills the whole tree rather than only the
	// process loom started. This is the Linux answer to a Windows job object, and a better one:
	// a grandchild that outlived its parent is still in the group.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}

	start := time.Now()
	err = cmd.Run()
	_ = start

	res.Stdout = decode(out.Bytes(), t.Encoding)
	res.Stderr = decode(errb.Bytes(), t.Encoding)

	if runCtx.Err() == context.DeadlineExceeded {
		res.TimedOut = true
		return res, &ToolError{Message: fmt.Sprintf("tool %q did not finish within %ds", t.Name, timeout)}
	}
	if ctx.Err() != nil {
		return res, ctx.Err()
	}
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			res.ExitCode = ee.ExitCode()
			return res, &ToolError{Message: fmt.Sprintf("tool %q exited %d", t.Name, res.ExitCode)}
		}
		return res, &ToolError{Message: fmt.Sprintf("tool %q could not run: %v", t.Name, err)}
	}
	return res, nil
}

// BuildArgv turns a declaration and a set of values into the argv that will be run.
func BuildArgv(t *tools.Tool, cat *tools.Catalog, values map[string]string, root string) ([]string, error) {
	// Re-check every value here, whoever supplied it. Constrained decoding makes the model's
	// values likely to be valid; this makes them certainly valid.
	for _, a := range t.Args {
		v, given := values[a.Name]
		if !given || v == "" {
			if a.Required && !a.HasDefault {
				return nil, &ToolError{Message: fmt.Sprintf("tool %q: argument %q has no value", t.Name, a.Name)}
			}
			if a.HasDefault {
				values[a.Name] = a.Default
			}
			continue
		}
		if strings.ContainsRune(v, 0) {
			return nil, &ToolError{Message: fmt.Sprintf("tool %q: argument %q contains a NUL", t.Name, a.Name)}
		}
		if !a.Matches(v) {
			return nil, &ToolError{Message: fmt.Sprintf(
				"tool %q: %q is not a valid value for %q", t.Name, v, a.Name)}
		}
	}

	if len(t.Command) > 0 {
		var argv []string
		for _, tok := range t.Command {
			s, ok := tools.Substitute(tok, values)
			if !ok {
				continue // a token whose placeholder has no value is dropped whole
			}
			argv = append(argv, s)
		}
		if len(argv) == 0 {
			return nil, &ToolError{Message: fmt.Sprintf("tool %q: nothing left to run", t.Name)}
		}
		return argv, nil
	}

	ext := strings.ToLower(filepath.Ext(t.Script))
	interp, ok := cat.Interpreters[ext]
	if !ok {
		return nil, &ToolError{Message: fmt.Sprintf("tool %q: no interpreter for %q", t.Name, ext)}
	}
	argv := append([]string{}, interp.Command...)
	argv = append(argv, filepath.Join(root, t.Script))
	argv = append(argv, tools.BuildScriptArgs(t.Args, values, interp.Style)...)
	return argv, nil
}

// decode turns a tool's bytes into text, stripping a byte-order mark.
//
// .NET detects a mark for free; in Go this is by hand. UTF-16 is declared rather than sniffed,
// because a tool that writes it without a mark cannot be told from one that writes UTF-8.
func decode(b []byte, enc tools.Encoding) string {
	if enc == tools.EncodingUTF16 {
		return decodeUTF16(b)
	}
	return strings.TrimPrefix(string(b), "\uFEFF")
}

func decodeUTF16(b []byte) string {
	if len(b) < 2 {
		return string(b)
	}
	big := false
	switch {
	case b[0] == 0xFF && b[1] == 0xFE:
		b = b[2:]
	case b[0] == 0xFE && b[1] == 0xFF:
		b, big = b[2:], true
	}
	u := make([]uint16, 0, len(b)/2)
	for i := 0; i+1 < len(b); i += 2 {
		if big {
			u = append(u, uint16(b[i])<<8|uint16(b[i+1]))
		} else {
			u = append(u, uint16(b[i+1])<<8|uint16(b[i]))
		}
	}
	return string(utf16.Decode(u))
}

// ExportFile is the file a tool writes NAME=value lines to, for values a later tool needs.
type ExportFile struct{ Path string }

// NewExportFile makes one, mode 0600: it may carry values the operator would not want readable.
func NewExportFile(dir, runID, stepID string) (*ExportFile, error) {
	f, err := os.CreateTemp(dir, "loom-"+runID+"-"+stepID+"-*.env")
	if err != nil {
		return nil, err
	}
	name := f.Name()
	f.Close()
	if err := os.Chmod(name, 0o600); err != nil {
		return nil, err
	}
	return &ExportFile{Path: name}, nil
}

// Read parses the NAME=value lines a tool wrote.
//
// Single-line values only, and a line that is not NAME=value is skipped rather than failing the
// tool: a script that echoes something extra into the file should not lose the run.
func (e *ExportFile) Read() (map[string]string, error) {
	b, err := os.ReadFile(e.Path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	text := decodeExport(b)
	out := map[string]string{}
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimRight(line, "\r")
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		eq := strings.IndexByte(line, '=')
		if eq <= 0 {
			continue
		}
		name := strings.TrimSpace(line[:eq])
		if name == "" || strings.HasPrefix(strings.ToUpper(name), "LOOM_") {
			continue
		}
		out[name] = line[eq+1:]
	}
	return out, nil
}

// Remove deletes the file. Exports never outlive the run that made them.
func (e *ExportFile) Remove() { _ = os.Remove(e.Path) }

// decodeExport reads an export file written by any of the encodings a script might use.
func decodeExport(b []byte) string {
	if len(b) >= 2 && (b[0] == 0xFF && b[1] == 0xFE || b[0] == 0xFE && b[1] == 0xFF) {
		return decodeUTF16(b)
	}
	s := strings.TrimPrefix(string(b), "\uFEFF")
	if utf8.ValidString(s) {
		return s
	}
	// Not valid UTF-8: treat it as Latin-1 rather than losing the file.
	r := make([]rune, 0, len(b))
	for _, c := range b {
		r = append(r, rune(c))
	}
	return string(r)
}
