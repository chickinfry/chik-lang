package chiklang

import (
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"
)

// SourcePosition is where a part of the YAML document was declared in the
// .chik file. File, Range, and Path are the same fields a Diagnostic carries,
// so a caller can report a YAML position as the .chik position it came from.
type SourcePosition struct {
	// File is the path the .chik file was parsed with.
	File string
	// Range covers the declared name, or the whole declaration when it has
	// no name to point at. Both Start and End are one-based and non-empty.
	Range Range
	// Path uses the diagnostic declaration vocabulary: "project.server",
	// "project.clients", "project.storage.<name>", "project.vault",
	// "databases.main.tables.<name>", "services.<service>.<op>.<field>"
	// (with ".operations.<op>.one_of" for one_of diagnostics),
	// "clients.<name>", "auth.<key>", "streams.<name>", "collection.<key>",
	// "events.<name>", "surveys.<name>", and "jobs.<name>". Synthesized YAML
	// headers report the enclosing declaration (such as "project" for
	// generation and generation.server, or "services.<service>.<op>" for
	// input, output, public, and internal). Nested record fields rendered on
	// one line report the outer field path. Project paths cannot be passed
	// directly to RoleForPath, and returned paths cannot be passed directly to
	// Edit.
	Path string
}

// SourceMap relates a position in the YAML that ToYAML renders to the .chik
// declaration that produced it. Positions are one-based, the way a YAML reader
// numbers them. A position on a line the renderer wrote for a declaration,
// such as the input or output key of an operation, resolves to that
// declaration.
//
// Positions outside the rendered document (line or column less than 1, line
// past the last rendered line, or column more than one past the line's last
// character) return ok=false. A declaration whose source range is empty also
// returns ok=false. The zero value and nil resolve nothing.
type SourceMap struct {
	file  string
	text  string
	lines []int
	spans []sourceSpan
}

// sourceSpan is one piece of the rendered text and the node it was written
// from. The span runs until the next span starts, or the end of the text.
type sourceSpan struct {
	start int
	node  *Node
	path  string
}

// ToYAMLWithSourceMap renders the YAML document and returns the map from its
// positions to the .chik declarations. The document is the one ToYAML returns.
// When the file cannot be rendered, the error is the one ToYAML returns, the
// document is nil, and the map is empty.
//
//	yaml, sources, err := chiklang.ToYAMLWithSourceMap(file)
//	if err != nil {
//		return err
//	}
//	if at, ok := sources.At(line, column); ok {
//		log.Printf("%s:%d:%d: %s", at.File, at.Range.Start.Line, at.Range.Start.Column, at.Path)
//	}
func ToYAMLWithSourceMap(file *File) ([]byte, *SourceMap, error) {
	out := &yamlOut{}
	budget := newTypeBudget()
	for _, block := range file.Root.Children {
		if err := renderBlock(file, out, block, budget); err != nil {
			return nil, &SourceMap{file: file.Path}, err
		}
	}
	return []byte(out.String()), out.sourceMap(file.Path), nil
}

// At returns the .chik declaration a one-based YAML line and column came from.
// It returns ok=false when the map is nil or empty, when the position falls
// outside the rendered document, or when the matched declaration has an empty
// source range.
func (m *SourceMap) At(line, column int) (SourcePosition, bool) {
	if m == nil || len(m.spans) == 0 || len(m.lines) == 0 {
		return SourcePosition{}, false
	}
	offset, ok := m.offset(line, column)
	if !ok {
		return SourcePosition{}, false
	}
	index := sort.Search(len(m.spans), func(i int) bool { return m.spans[i].start > offset }) - 1
	if index < 0 {
		return SourcePosition{}, false
	}
	span := m.spans[index]
	r := declaredRange(span.node)
	if !validRange(r) {
		return SourcePosition{}, false
	}
	return SourcePosition{File: m.file, Range: r, Path: span.path}, true
}

// validRange reports whether r has one-based positive coordinates and covers at
// least one position.
func validRange(r Range) bool {
	if r.Start.Line < 1 || r.Start.Column < 1 || r.End.Line < 1 || r.End.Column < 1 {
		return false
	}
	return r.Start != r.End
}

// offset converts a one-based line and Unicode column to a byte offset, matching
// yaml.v3's line and column numbering. It reports false when line or column is
// outside the rendered document. Column runeCount+1 (immediately after the
// line's last character) is accepted because parsers may report end-of-line
// positions there.
func (m *SourceMap) offset(line, column int) (int, bool) {
	if line < 1 || column < 1 || line > len(m.lines) {
		return 0, false
	}
	lineIndex := line - 1
	start := m.lines[lineIndex]
	end := len(m.text)
	if line < len(m.lines) {
		end = m.lines[line]
	}
	if start >= end {
		return 0, false
	}
	content := strings.TrimSuffix(m.text[start:end], "\n")
	runeCount := utf8.RuneCountInString(content)
	if column > runeCount+1 {
		return 0, false
	}
	byteOffset := 0
	for col := 1; col < column && byteOffset < len(content); col++ {
		_, size := utf8.DecodeRuneInString(content[byteOffset:])
		byteOffset += size
	}
	if start+byteOffset < end {
		return start + byteOffset, true
	}
	return end - 1, true
}

// sourceMap indexes where each line begins.
func (w *yamlOut) sourceMap(file string) *SourceMap {
	text := w.String()
	m := &SourceMap{file: file, text: text, spans: w.spans}
	for index := 0; index <= len(m.text); index++ {
		if index == 0 {
			m.lines = append(m.lines, index)
			continue
		}
		previous := index - 1
		if m.text[previous] == '\n' {
			m.lines = append(m.lines, index)
		}
	}
	return m
}

// declaredRange is the range to point at: the declared name when the node has
// one, and otherwise the whole node.
func declaredRange(node *Node) Range {
	if node == nil {
		return Range{}
	}
	if node.NameRange.End.Line != 0 {
		return node.NameRange
	}
	if node.Name != "" && node.Range.Start.Line != 0 {
		return Range{
			Start: node.Range.Start,
			End:   Pos{Line: node.Range.Start.Line, Column: node.Range.Start.Column + len([]rune(node.Name))},
		}
	}
	return node.Range
}

// yamlOut is the text of a rendered YAML document. Every write records the node
// and declaration path it was written from. The builder is not embedded so no
// caller can write directly and silently drop a source span.
type yamlOut struct {
	buf   strings.Builder
	spans []sourceSpan
}

// Len returns the number of bytes written so far.
func (w *yamlOut) Len() int { return w.buf.Len() }

// String returns the rendered YAML text.
func (w *yamlOut) String() string { return w.buf.String() }

// begin marks where the next text starts and the declaration it comes from.
// A nil node keeps the text with the declaration begun before it.
func (w *yamlOut) begin(node *Node, path string) {
	if node == nil {
		return
	}
	w.spans = append(w.spans, sourceSpan{start: w.buf.Len(), node: node, path: path})
}

// printf writes text from a declaration.
func (w *yamlOut) printf(node *Node, path, format string, args ...any) {
	w.begin(node, path)
	fmt.Fprintf(&w.buf, format, args...)
}

// write writes text from a declaration.
func (w *yamlOut) write(node *Node, path, text string) {
	w.begin(node, path)
	w.buf.WriteString(text)
}

// add appends another writer's text with the declarations it remembers.
func (w *yamlOut) add(other *yamlOut) {
	if other.Len() == 0 {
		return
	}
	start := w.buf.Len()
	w.buf.WriteString(other.String())
	for _, span := range other.spans {
		span.start += start
		w.spans = append(w.spans, span)
	}
}
