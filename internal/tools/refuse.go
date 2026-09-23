// Package tools loads tools.yaml: every command a recipe may run.
//
// The guardrail this package exists to hold: a tool's command is written by the operator, never by
// the model. The model supplies argument values, the engine inserts them, and the process starts
// with an argv array - never through a shell. Everything below refuses a declaration that would
// let a value become code, or let a value choose the program.
package tools

// file-kw: refuse injection shell inline-code launcher powershell placeholder argv security guardrail cmd bat sudo env xargs

import (
	"fmt"
	"path"
	"strings"
)

// Launchers run whatever follows them as a program, so a placeholder anywhere in their argv could
// name the program instead of an argument to it. On Linux `env`, `sudo`, `xargs`, `nohup`,
// `timeout` and `ssh` are the ones that matter; the Windows names are kept because a tools.yaml
// may be authored on Windows and carried here.
var launchers = map[string]bool{
	"env": true, "xargs": true, "sudo": true, "doas": true, "runas": true, "nohup": true,
	"time": true, "timeout": true, "nice": true, "start": true, "call": true, "exec": true,
	"ssh": true, "wsl": true, "psexec": true, "schtasks": true, "at": true,
	"rundll32": true, "regsvr32": true, "forfiles": true,
}

// codeFlags are the flags that make an interpreter read the next token, or the rest of the token,
// as code rather than as a file to run. Single-dash clusters count: -ec and -pe reach them too.
var codeFlags = map[string][]string{
	"bash": {"c"}, "sh": {"c"}, "zsh": {"c"}, "dash": {"c"}, "ksh": {"c"},
	"fish":   {"c", "C"},
	"python": {"c", "m"}, "python3": {"c", "m"}, "pythonw": {"c", "m"}, "py": {"c", "m"},
	"node":    {"e", "p", "r", "c", "i"},
	"deno":    {"e", "p", "r", "c", "i"},
	"bun":     {"e", "p", "r", "c", "i"},
	"perl":    {"e", "E", "m", "M", "I"},
	"ruby":    {"e", "E", "r", "I"},
	"php":     {"r", "B", "R", "F", "E", "d", "z"},
	"lua":     {"e", "l"},
	"rscript": {"e"},
}

// longCodeFlags are the spelled-out forms of the same thing.
var longCodeFlags = map[string][]string{
	"bash":    {"--rcfile", "--init-file"},
	"fish":    {"--command", "--init-command"},
	"node":    {"--eval", "--print", "--require", "--import", "--loader"},
	"deno":    {"--eval", "--print", "--require", "--import", "--loader"},
	"bun":     {"--eval", "--print", "--require", "--import", "--loader"},
	"rscript": {"--expr"},
}

// ProgramName reduces argv[0] to the name the refusals compare: lower-cased, no directory, and
// without a .exe suffix, so "C:\Windows\System32\cmd.exe" and "cmd" are the same program.
func ProgramName(arg0 string) string {
	s := strings.ToLower(arg0)
	s = strings.ReplaceAll(s, "\\", "/")
	s = path.Base(s)
	return strings.TrimSuffix(s, ".exe")
}

// IsCmdScript reports whether a name is a .cmd or .bat file. cmd.exe re-parses its arguments after
// the engine has built them, so no argument form is safe.
func IsCmdScript(name string) bool {
	l := strings.ToLower(name)
	return strings.HasSuffix(l, ".cmd") || strings.HasSuffix(l, ".bat")
}

// Token is one argv token: literal text, or text with placeholders in it.
type Token struct {
	Text         string
	Placeholders []string // the {name}s in it, in order
}

func (t Token) HasPlaceholder() bool { return len(t.Placeholders) > 0 }

// IsWholePlaceholder reports whether the token is exactly one placeholder and nothing else.
func (t Token) IsWholePlaceholder() bool {
	return len(t.Placeholders) == 1 && t.Text == "{"+t.Placeholders[0]+"}"
}

// IsInlineCodeRunner reports whether this argv, with placeholders where they are, could run a
// value as code or let a value choose the program.
//
// The check is by position, not by a flag list alone: a value before the script is as dangerous as
// a -c, because it could be read as a flag or as the script itself.
func IsInlineCodeRunner(argv []Token) bool {
	if len(argv) == 0 {
		return false
	}
	anyPlaceholder := false
	for _, t := range argv {
		if t.HasPlaceholder() {
			anyPlaceholder = true
			break
		}
	}
	if !anyPlaceholder {
		return false
	}

	prog := ProgramName(argv[0].Text)
	if prog == "cmd" || IsCmdScript(argv[0].Text) {
		return true
	}
	if launchers[prog] {
		return true
	}
	if prog == "powershell" || prog == "pwsh" {
		return PowerShellRunsValues(argv)
	}
	// These read their argument as script in ways no allowlist makes safe.
	if prog == "cscript" || prog == "wscript" || prog == "mshta" {
		return true
	}

	short, known := codeFlags[prog]
	long := longCodeFlags[prog]
	if !known && len(long) == 0 {
		return false
	}
	// Walk the tokens up to the script: a placeholder there could be a flag or the script itself,
	// and a code flag in any attached form runs what follows as code.
	for _, t := range argv[1:] {
		if t.HasPlaceholder() {
			return true
		}
		text := t.Text
		if !strings.HasPrefix(text, "-") {
			return false // the script; anything after it is an argument to it
		}
		if hasCodeFlag(text, short, long) {
			return true
		}
	}
	return false
}

func hasCodeFlag(text string, short, long []string) bool {
	lower := strings.ToLower(text)
	for _, l := range long {
		if lower == l || strings.HasPrefix(lower, l+"=") {
			return true
		}
	}
	if strings.HasPrefix(text, "--") {
		return false
	}
	// -X... is python's, and it changes how code loads.
	if strings.HasPrefix(text, "-X") || strings.HasPrefix(text, "-x") {
		return true
	}
	// A single-dash cluster: -ec reaches -c, -pe reaches -e.
	cluster := strings.TrimPrefix(text, "-")
	if i := strings.IndexAny(cluster, "= "); i >= 0 {
		cluster = cluster[:i]
	}
	for _, f := range short {
		if strings.Contains(cluster, f) {
			return true
		}
	}
	return false
}

// psSafeBeforeFile are the only switches allowed before -File. Measured on Windows PowerShell 5.1:
// -c, -co, -com, -e, -en, -ec and -enc all run the next token as code, and an unrecognised leading
// switch drops PowerShell into command mode - so this is an allowlist, never a denylist.
var psSafeBeforeFile = map[string]bool{
	"-noprofile": true, "-noninteractive": true, "-nologo": true, "-sta": true, "-mta": true,
}

// psSafeWithValue take a value that is not code.
var psSafeWithValue = map[string]bool{
	"-executionpolicy": true, "-ep": true, "-ex": true, "-windowstyle": true,
}

// PowerShellRunsValues reports whether a powershell/pwsh argv could run a value as code.
func PowerShellRunsValues(argv []Token) bool {
	for _, t := range argv[1:] {
		if isPsCommandFlag(t.Text) {
			return true
		}
	}
	for i := 1; i < len(argv); i++ {
		t := argv[i]
		if t.HasPlaceholder() {
			return true
		}
		lower := strings.ToLower(t.Text)
		if isPsFileFlag(lower) {
			// -File is safe only when a literal script path follows it.
			return i+1 >= len(argv) || argv[i+1].HasPlaceholder()
		}
		if psSafeBeforeFile[lower] {
			continue
		}
		if psSafeWithValue[lower] {
			i++ // its value, which is not code
			continue
		}
		return true // an unknown switch drops PowerShell into command mode
	}
	return true // nothing but the program: a bare first token runs as a command
}

// isPsCommandFlag matches -Command and -EncodedCommand down to their shortest running prefixes.
func isPsCommandFlag(text string) bool {
	lower := strings.ToLower(text)
	if i := strings.IndexByte(lower, ':'); i >= 0 {
		lower = lower[:i]
	}
	switch lower {
	case "-ec", "-cwa", "-commandwithargs":
		return true
	}
	if !strings.HasPrefix(lower, "-") {
		return false
	}
	body := lower[1:]
	if body == "" {
		return false
	}
	return strings.HasPrefix("command", body) || strings.HasPrefix("encodedcommand", body)
}

// isPsFileFlag matches -File down to -f.
func isPsFileFlag(lower string) bool {
	if !strings.HasPrefix(lower, "-") {
		return false
	}
	body := lower[1:]
	return body != "" && strings.HasPrefix("file", body)
}

// CommandProblems returns why this declared command may not be used, or nil.
func CommandProblems(name string, argv []Token, declared map[string]bool) []string {
	var out []string
	if len(argv) == 0 {
		return []string{fmt.Sprintf("tool %q: command is empty", name)}
	}
	if argv[0].HasPlaceholder() {
		out = append(out, fmt.Sprintf(
			"tool %q: the program is chosen by a value; write the program out and pass the value as an argument", name))
	}
	if IsCmdScript(argv[0].Text) {
		out = append(out, fmt.Sprintf(
			"tool %q: cmd.exe re-parses its arguments, so no value is safe", name))
	}
	if IsInlineCodeRunner(argv) {
		out = append(out, fmt.Sprintf(
			"tool %q: `%s` could run a value as code or as a program. Give the capability its own script with the value as a named argument",
			name, argv[0].Text))
	}
	used := map[string]bool{}
	for _, t := range argv {
		for _, p := range t.Placeholders {
			used[p] = true
			if !declared[p] {
				out = append(out, fmt.Sprintf("tool %q: placeholder {%s} is not declared under args", name, p))
			}
		}
	}
	for d := range declared {
		if !used[d] {
			out = append(out, fmt.Sprintf("tool %q: arg %q is declared but the command never uses it", name, d))
		}
	}
	return out
}
