package cli

// file-kw: context buffer session pin block marker label drop clear edit shared operator scratch

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/CurtisDSlone/loom/internal/engine"
)

// The buffer is a plain markdown file you and the model share. A pin appends a labelled block; the
// operator types whatever else they like between them.
const (
	// Marker is what a pin writes above a block. An editor may move it; nothing breaks if it does.
	Marker    = "<!-- loom block: "
	MarkerEnd = " -->"

	// DefaultPinMax is where a pinned block is cut. You read the whole output on your terminal;
	// the model gets a bounded slice, because a 200 KB build log is not worth a window.
	DefaultPinMax = 4000

	// DefaultBufferPath is the buffer under the root when no session overrides it.
	DefaultBufferPath = ".session/context.md"
)

// Block is one labelled section of the buffer, and exactly where it sits in the file's text.
type Block struct {
	Label  string
	Text   string
	Marked bool // false for the operator's own text before the first pin
	Start  int  // includes the one blank line a pin wrote before its marker
	End    int
}

// Chars is what this block costs.
func (b Block) Chars() int { return len(b.Text) }

// Buffer is the file, its text, and where it came from.
type Buffer struct {
	Path     string
	Text     string
	Override bool // true when LOOM_SESSION pointed at it
}

// ParseBlocks returns the blocks in order.
//
// Text before the first marker is a block called "notes", so something typed straight into the
// file is never invisible. Text typed after a pinned block belongs to that block - there is no way
// to tell it apart - and is dropped with it.
func ParseBlocks(raw string) []Block {
	lines := lineSpans(raw)
	var markers []int
	for i, ln := range lines {
		if isMarker(raw[ln.start:ln.end]) {
			markers = append(markers, i)
		}
	}

	// One blank line directly above a marker is the block's own: the pin wrote it. Owning it is
	// what lets a drop give the file back byte for byte.
	starts := make([]int, len(markers))
	for k, m := range markers {
		if m > 0 && strings.TrimRight(raw[lines[m-1].start:lines[m-1].end], "\r") == "" {
			starts[k] = lines[m-1].start
		} else {
			starts[k] = lines[m].start
		}
	}

	var blocks []Block
	firstStart := len(raw)
	if len(starts) > 0 {
		firstStart = starts[0]
	}
	if lead := raw[:firstStart]; strings.TrimSpace(lead) != "" {
		blocks = append(blocks, Block{Label: "notes", Text: normalize(lead), Start: 0, End: firstStart})
	}
	for k, m := range markers {
		end := len(raw)
		if k+1 < len(markers) {
			end = starts[k+1]
		}
		body := ""
		if lines[m].next < end {
			body = normalize(raw[lines[m].next:end])
		}
		content := raw[lines[m].start:lines[m].end]
		label := strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(content), Marker), MarkerEnd))
		blocks = append(blocks, Block{Label: label, Text: body, Marked: true, Start: starts[k], End: end})
	}
	return blocks
}

type span struct{ start, end, next int }

// lineSpans indexes the lines without copying, so a block's span is an offset into the original
// text and nothing outside it is ever rewritten.
func lineSpans(raw string) []span {
	var out []span
	i := 0
	for i <= len(raw) {
		j := strings.IndexByte(raw[i:], '\n')
		if j < 0 {
			out = append(out, span{i, len(raw), len(raw)})
			break
		}
		end := i + j
		if end > i && raw[end-1] == '\r' {
			end--
		}
		out = append(out, span{i, end, i + j + 1})
		i += j + 1
		if i == len(raw) {
			break
		}
	}
	return out
}

func isMarker(line string) bool {
	t := strings.TrimSpace(line)
	return strings.HasPrefix(t, Marker) && strings.HasSuffix(t, MarkerEnd)
}

func normalize(s string) string { return strings.Trim(s, "\r\n") }

// newlineOf keeps the file's own line endings, so pinning into a CRLF file does not mix them.
func newlineOf(raw string) string {
	if i := strings.IndexByte(raw, '\n'); i > 0 && raw[i-1] == '\r' {
		return "\r\n"
	}
	return "\n"
}

// pinSuffix is what a pin appends: one blank line, the marker, and the body - in the file's own
// line endings.
//
// It assumes raw already ends in a newline. A file that did not is given one BEFORE the pin, as a
// separate change, so that what a pin appends is always exactly the span a drop removes. Inferring
// afterwards which newline the pin had added and which was the operator's is guesswork, and it got
// this wrong in both directions.
func pinSuffix(raw, label, body string) string {
	nl := newlineOf(raw)
	var b strings.Builder
	if len(raw) > 0 {
		b.WriteString(nl)
	}
	b.WriteString(Marker + label + MarkerEnd + nl)
	b.WriteString(strings.ReplaceAll(normalize(body), "\n", nl))
	b.WriteString(nl)
	return b.String()
}

// cutForPin trims a pinned block and says so, so the operator can see the model got less than they
// did. max 0 means pin all of it.
func cutForPin(text string, max int) string {
	if max <= 0 || len(text) <= max {
		return text
	}
	return text[:max] + fmt.Sprintf("\n\n[cut at %d characters of %d]", max, len(text))
}

// OpenBuffer resolves which file the buffer is, without creating it.
//
// LOOM_SESSION points pin, ctx and ask at a project's own file. The checks below run before
// anything is written, so a path that cannot be used leaves the current session exactly as it was.
func OpenBuffer(root string, getenv func(string) string) (*Buffer, error) {
	path := filepath.Join(root, DefaultBufferPath)
	override := false
	if s := strings.TrimSpace(getenv("LOOM_SESSION")); s != "" {
		abs, err := filepath.Abs(s)
		if err != nil {
			return nil, fmt.Errorf("LOOM_SESSION is not a usable path: %v", err)
		}
		// A session file must be text an operator would open in an editor, so a mistyped name
		// cannot aim pin and clear at source code or a binary.
		switch strings.ToLower(filepath.Ext(abs)) {
		case ".md", ".markdown", ".txt", ".text":
		default:
			return nil, fmt.Errorf("LOOM_SESSION must end in .md, .markdown, .txt or .text: %s", abs)
		}
		dir := filepath.Dir(abs)
		if st, err := os.Stat(dir); err != nil || !st.IsDir() {
			return nil, fmt.Errorf("no such folder for LOOM_SESSION: %s", dir)
		}
		path, override = abs, true
	}
	b := &Buffer{Path: path, Override: override}
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return b, nil // not written until the first pin
		}
		return nil, err
	}
	b.Text = string(raw)
	return b, nil
}

// Add appends a labelled block.
func (b *Buffer) Add(label, text string, max int) error {
	label = strings.TrimSpace(label)
	if label == "" {
		label = "pin"
	}
	if strings.ContainsAny(label, "\r\n") || strings.Contains(label, MarkerEnd) {
		return fmt.Errorf("a label is one line and cannot contain %q", MarkerEnd)
	}
	if strings.TrimSpace(text) == "" {
		return fmt.Errorf("there is nothing to pin")
	}
	if err := os.MkdirAll(filepath.Dir(b.Path), 0o755); err != nil {
		return err
	}
	// End the file properly first, as its own change. After this the pin appends exactly what a
	// drop will remove.
	if len(b.Text) > 0 && !strings.HasSuffix(b.Text, "\n") {
		b.Text += newlineOf(b.Text)
	}
	b.Text += pinSuffix(b.Text, label, cutForPin(text, max))
	return b.save()
}

// Drop removes one block by its number, as `loom ctx` prints them.
//
// Only the block's own span is removed, so everything else in the file - the operator's text, blank
// lines, a BOM, CRLF endings - survives byte for byte.
func (b *Buffer) Drop(n int) error {
	blocks := ParseBlocks(b.Text)
	if n < 1 || n > len(blocks) {
		return fmt.Errorf("there is no block %d; `loom ctx` lists them", n)
	}
	blk := blocks[n-1]
	b.Text = b.Text[:blk.Start] + b.Text[blk.End:]
	return b.save()
}

// Clear empties the buffer without deleting the file.
func (b *Buffer) Clear() error {
	b.Text = ""
	return b.save()
}

func (b *Buffer) save() error {
	if err := os.MkdirAll(filepath.Dir(b.Path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(b.Path, []byte(b.Text), 0o644)
}

// Tokens estimates what the whole buffer costs, with the same estimate the budget uses.
func (b *Buffer) Tokens() int { return engine.EstimateTokens(b.Text) }
