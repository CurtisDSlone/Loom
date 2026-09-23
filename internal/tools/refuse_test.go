package tools

import "testing"

// tok builds an argv from text, treating "{name}" spans as placeholders.
func tok(parts ...string) []Token {
	out := make([]Token, 0, len(parts))
	for _, p := range parts {
		t := Token{Text: p}
		rest := p
		for {
			i := indexByte(rest, '{')
			if i < 0 {
				break
			}
			j := indexByte(rest[i:], '}')
			if j < 0 {
				break
			}
			t.Placeholders = append(t.Placeholders, rest[i+1:i+j])
			rest = rest[i+j+1:]
		}
		out = append(out, t)
	}
	return out
}

func indexByte(s string, b byte) int {
	for i := 0; i < len(s); i++ {
		if s[i] == b {
			return i
		}
	}
	return -1
}

func TestProgramName(t *testing.T) {
	cases := map[string]string{
		`C:\Windows\System32\cmd.exe`: "cmd",
		"/usr/bin/bash":               "bash",
		"BASH":                        "bash",
		"powershell.exe":              "powershell",
		"bash":                        "bash",
	}
	for in, want := range cases {
		if got := ProgramName(in); got != want {
			t.Errorf("ProgramName(%q) = %q, want %q", in, got, want)
		}
	}
}

// Everything here would let a value become code, or choose the program.
func TestRefusedAsInlineCodeRunner(t *testing.T) {
	cases := []struct {
		name string
		argv []Token
	}{
		{"cmd", tok("cmd", "/c", "{x}")},
		{"cmd.exe path", tok(`C:\Windows\cmd.exe`, "{x}")},
		{"bat script", tok("run.bat", "{x}")},
		{"bash -c", tok("bash", "-c", "{x}")},
		{"sh -c", tok("sh", "-c", "{x}")},
		{"bash placeholder before script", tok("bash", "{x}")},
		{"python -c", tok("python3", "-c", "{x}")},
		{"python -m", tok("python", "-m", "{x}")},
		{"python -X", tok("python", "-X", "{x}", "s.py")},
		{"node -e", tok("node", "-e", "{x}")},
		{"node --eval", tok("node", "--eval", "{x}")},
		{"node cluster -pe", tok("node", "-pe", "{x}")},
		{"perl -e", tok("perl", "-e", "{x}")},
		{"ruby -e", tok("ruby", "-e", "{x}")},
		{"php -r", tok("php", "-r", "{x}")},
		{"lua -e", tok("lua", "-e", "{x}")},
		{"env launcher", tok("env", "FOO=1", "{x}")},
		{"sudo launcher", tok("sudo", "ls", "{x}")},
		{"xargs launcher", tok("xargs", "{x}")},
		{"nohup launcher", tok("nohup", "{x}")},
		{"timeout launcher", tok("timeout", "5", "{x}")},
		{"ssh launcher", tok("ssh", "host", "{x}")},
		{"exec launcher", tok("exec", "{x}")},
		{"cscript", tok("cscript", "//nologo", "{x}")},
		{"mshta", tok("mshta", "{x}")},
		{"ps -Command", tok("powershell", "-Command", "{x}")},
		{"ps -c abbrev", tok("powershell", "-c", "{x}")},
		{"ps -e abbrev", tok("powershell", "-e", "{x}")},
		{"ps -ec", tok("powershell", "-ec", "{x}")},
		{"ps -enc", tok("powershell", "-enc", "{x}")},
		{"ps -EncodedCommand", tok("pwsh", "-EncodedCommand", "{x}")},
		{"ps bare token", tok("powershell", "{x}")},
		{"ps -File then placeholder script", tok("powershell", "-File", "{x}")},
		{"ps unknown switch", tok("powershell", "-Weird", "-File", "s.ps1", "-a:{x}")},
		{"ps nothing but program", tok("powershell", "{x}")},
	}
	for _, c := range cases {
		if !IsInlineCodeRunner(c.argv) {
			t.Errorf("%s: should be refused as an inline code runner", c.name)
		}
	}
}

// Everything here is a declaration an operator should be able to write.
func TestAllowedCommands(t *testing.T) {
	cases := []struct {
		name string
		argv []Token
	}{
		{"plain program", tok("gofmt", "-e", "{path}")},
		{"git", tok("git", "log", "--", "{path}")},
		{"go vet", tok("go", "vet", "{pkg}")},
		{"bash with script then args", tok("bash", "tools/build.sh", "--name={name}")},
		{"python with script", tok("python3", "tools/x.py", "--name={name}")},
		{"node with script", tok("node", "tools/x.js", "{arg}")},
		{"ps -File with literal script", tok("powershell", "-NoProfile", "-File", "tools/x.ps1", "-name:{n}")},
		{"ps -File plain", tok("powershell", "-File", "tools/x.ps1", "-n:{v}")},
		{"ps with policy then File", tok("pwsh", "-NoProfile", "-ExecutionPolicy", "Bypass", "-File", "x.ps1", "-a:{v}")},
		{"no placeholders at all", tok("bash", "-c", "echo hi")},
		{"cmd without placeholders", tok("cmd", "/c", "dir")},
	}
	for _, c := range cases {
		if IsInlineCodeRunner(c.argv) {
			t.Errorf("%s: should be allowed", c.name)
		}
	}
}

func TestCommandProblems(t *testing.T) {
	declared := map[string]bool{"path": true}

	// argv[0] chosen by a value.
	if got := CommandProblems("t", tok("{prog}", "x"), map[string]bool{"prog": true}); len(got) == 0 {
		t.Error("a placeholder in argv[0] must be refused")
	}
	// An undeclared placeholder.
	got := CommandProblems("t", tok("gofmt", "{nope}"), declared)
	if len(got) == 0 {
		t.Error("an undeclared placeholder must be refused")
	}
	// A declared arg the command never uses.
	got = CommandProblems("t", tok("gofmt", "-l"), declared)
	if len(got) == 0 {
		t.Error("an unused declared arg must be reported")
	}
	// A clean declaration.
	if got := CommandProblems("t", tok("gofmt", "-e", "{path}"), declared); len(got) != 0 {
		t.Errorf("a clean command should have no problems, got %v", got)
	}
}

func TestIsWholePlaceholder(t *testing.T) {
	if !tok("{x}")[0].IsWholePlaceholder() {
		t.Error("{x} is a whole placeholder")
	}
	if tok("-Path:{x}")[0].IsWholePlaceholder() {
		t.Error("-Path:{x} is not a whole placeholder")
	}
}
