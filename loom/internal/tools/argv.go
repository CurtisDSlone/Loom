package tools

// file-kw: argv placeholder substitute quoting one-element value never-shell escape braces

import (
	"fmt"
	"strings"
)

// ParseArgvToken splits one authored argv token into literal text and placeholders.
//
// `{{` and `}}` are literal braces. A `{` that does not open a valid placeholder, and a lone `}`,
// are refused rather than passed through: a typo that silently became literal text would put a
// brace into a command line the operator believed carried a value.
func ParseArgvToken(text string) (Token, error) {
	t := Token{Text: text}
	var out strings.Builder
	for i := 0; i < len(text); {
		c := text[i]
		switch c {
		case '{':
			if i+1 < len(text) && text[i+1] == '{' {
				out.WriteByte('{')
				i += 2
				continue
			}
			end := strings.IndexByte(text[i:], '}')
			if end < 0 {
				return Token{}, fmt.Errorf("%q: a '{' with no closing '}'", text)
			}
			name := text[i+1 : i+end]
			if name == "" {
				return Token{}, fmt.Errorf("%q: an empty placeholder {}", text)
			}
			if !isPlaceholderName(name) {
				return Token{}, fmt.Errorf("%q: {%s} is not an argument name", text, name)
			}
			t.Placeholders = append(t.Placeholders, name)
			out.WriteString("{" + name + "}")
			i += end + 1
		case '}':
			if i+1 < len(text) && text[i+1] == '}' {
				out.WriteByte('}')
				i += 2
				continue
			}
			return Token{}, fmt.Errorf("%q: a '}' with no opening '{'", text)
		default:
			out.WriteByte(c)
			i++
		}
	}
	t.Text = out.String()
	return t, nil
}

func isPlaceholderName(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '_') {
			return false
		}
	}
	return true
}

// Substitute fills a token's placeholders with values, producing one argv element.
//
// Two rules that keep a value from becoming anything but a value:
//   - A placeholder becomes part of exactly one argv element, whatever the value contains. A value
//     with a space, a quote or a newline in it is still one argument.
//   - A token whose placeholder has no value is dropped whole, not left half-built. Measured on
//     PowerShell: `-path:` with nothing after it swallows the next argument as its value.
func Substitute(t Token, values map[string]string) (string, bool) {
	if !t.HasPlaceholder() {
		return t.Text, true
	}
	out := t.Text
	for _, p := range t.Placeholders {
		v, ok := values[p]
		if !ok || v == "" {
			return "", false
		}
		out = strings.ReplaceAll(out, "{"+p+"}", v)
	}
	return out, true
}

// BuildScriptArgs spells declared values for a script interpreter's argument style.
func BuildScriptArgs(args []Arg, values map[string]string, style ArgStyle) []string {
	var out []string
	for _, a := range args {
		v, ok := values[a.Name]
		if !ok || v == "" {
			continue // an absent or empty optional argument is omitted
		}
		switch style {
		case StylePowerShell:
			if a.Kind == ArgTrueFalse {
				// [switch] binds only bare: every -flag:value form errors under -File.
				if v == "true" {
					out = append(out, "-"+a.Name)
				}
				continue
			}
			out = append(out, "-"+a.Name+":"+v)
		default:
			out = append(out, "--"+a.Name+"="+v)
		}
	}
	return out
}
