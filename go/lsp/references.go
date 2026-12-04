package lsp

import (
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	chiklang "github.com/chickinfry/chik-lang/go"
)

type semanticName struct {
	kind chiklang.NodeKind
	name string
}

type semanticDocument struct {
	doc          *document
	file         *chiklang.File
	declarations map[chiklang.Pos]Location
	uses         map[chiklang.Pos]semanticName
	targets      map[semanticName][]Location
}

func (s *server) semanticDocument(uri string) (*semanticDocument, error) {
	if doc := s.documents[documentKey(uri)]; doc != nil {
		return newSemanticDocument(doc), nil
	}
	path, ok := localFilePath(uri)
	if !ok || filepath.Ext(path) != ".chik" {
		return nil, nil
	}
	for _, directory := range s.roots {
		relative, err := filepath.Rel(directory, path)
		if err != nil || !filepath.IsLocal(relative) || slices.Contains(strings.Split(relative, string(filepath.Separator)), ".git") {
			continue
		}
		root, err := os.OpenRoot(directory)
		if err != nil {
			return nil, err
		}
		defer root.Close()
		data, err := root.ReadFile(relative)
		if err != nil {
			return nil, err
		}
		return newSemanticDocument(newDocument(fileURI(path), 0, string(data))), nil
	}
	return nil, nil
}

func newSemanticDocument(doc *document) *semanticDocument {
	parsed := &semanticDocument{
		doc:          doc,
		file:         chiklang.Parse(pathOf(doc.uri), doc.text),
		declarations: make(map[chiklang.Pos]Location),
		uses:         make(map[chiklang.Pos]semanticName),
		targets:      make(map[semanticName][]Location),
	}
	tokens := make(map[chiklang.Pos]chiklang.Token)
	for _, token := range parsed.file.Tokens {
		if token.Kind == chiklang.Ident {
			tokens[chiklang.Pos{Line: token.Line, Column: token.Column}] = token
		}
	}

	var visit func(*chiklang.Node)
	visit = func(node *chiklang.Node) {
		if node == nil {
			return
		}
		at := node.NameRange.Start
		if at.Line == 0 {
			at = node.Range.Start
		}
		if navigable(node.Kind) && isDeclaration(node) && node.Name != "" {
			if token, ok := tokens[at]; ok && token.Text == node.Name {
				parsed.declare(node, at, token)
			}
		} else if node.Kind == chiklang.NodeTypeRef &&
			(strings.HasPrefix(node.Path, "types.") || strings.HasPrefix(node.Path, "services.")) {
			parsed.uses[node.Range.Start] = semanticName{kind: chiklang.NodeTypeRef, name: node.Name}
		}
		if node.Kind == chiklang.NodeEntry && strings.HasPrefix(node.Path, "database.tables.") {
			parts := strings.Split(node.Path, ".")
			if len(parts) == 7 && parts[3] == "foreign_keys" && parts[5] == "references" && parts[6] == "table" &&
				len(node.Children) == 1 && len(node.Children[0].Tokens) == 1 {
				token := node.Children[0].Tokens[0]
				if token.Kind == chiklang.String || token.Kind == chiklang.Ident {
					parsed.uses[node.Children[0].Range.Start] = semanticName{kind: chiklang.NodeTable, name: token.Text}
				}
			}
		}
		for _, child := range node.Children {
			visit(child)
		}
	}
	visit(parsed.file.Root)
	return parsed
}

func (d *semanticDocument) declare(node *chiklang.Node, at chiklang.Pos, token chiklang.Token) {
	if _, seen := d.declarations[at]; seen {
		return
	}
	location := d.location(token)
	d.declarations[at] = location
	kind := node.Kind
	if kind == chiklang.NodeEntry && strings.HasPrefix(node.Path, "database.tables.") && strings.Count(node.Path, ".") == 2 {
		kind = chiklang.NodeTable
	}
	if kind == chiklang.NodeTypeRef || kind == chiklang.NodeTable {
		name := semanticName{kind: kind, name: node.Name}
		d.targets[name] = append(d.targets[name], location)
	}
}

func (d *semanticDocument) location(token chiklang.Token) Location {
	width := utf8.RuneCountInString(d.doc.text[token.Start:token.End])
	return Location{URI: d.doc.uri, Range: Range{
		Start: d.doc.position(token.Line, token.Column),
		End:   d.doc.position(token.Line, token.Column+width),
	}}
}

// resolveToken is shared by definition and the reverse reference lookup.
func (d *semanticDocument) resolveToken(token chiklang.Token) (Location, bool) {
	at := chiklang.Pos{Line: token.Line, Column: token.Column}
	if target, ok := d.declarations[at]; ok {
		return target, true
	}
	targets := d.targets[d.uses[at]]
	if len(targets) != 1 {
		return Location{}, false
	}
	return targets[0], true
}

func (d *semanticDocument) resolve(position Position) []Location {
	if d == nil {
		return nil
	}
	offset := d.doc.offset(position)
	for _, token := range d.file.Tokens {
		if token.Start <= offset && offset < token.End {
			if target, ok := d.resolveToken(token); ok {
				return []Location{target}
			}
			break
		}
	}
	return nil
}

func (s *server) references(out io.Writer, message *Message) error {
	var params struct {
		documentPosition
		Context struct {
			IncludeDeclaration bool `json:"includeDeclaration"`
		} `json:"context"`
	}
	if err := mustMessage(message, &params); err != nil {
		return s.badParams(out, message)
	}
	doc, err := s.semanticDocument(params.TextDocument.URI)
	if err != nil {
		return s.replyError(out, message.ID, -32603, err.Error())
	}
	targets := doc.resolve(params.Position)
	found := []Location{}
	if len(targets) == 1 {
		for _, token := range doc.file.Tokens {
			target, ok := doc.resolveToken(token)
			if !ok || target != targets[0] {
				continue
			}
			location := doc.location(token)
			if params.Context.IncludeDeclaration || location != target {
				found = append(found, location)
			}
		}
	}
	return s.reply(out, message.ID, found)
}
