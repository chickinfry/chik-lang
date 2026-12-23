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
	kind     chiklang.NodeKind
	name     string
	database string
	table    string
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
			(strings.HasPrefix(node.Path, "types.") || strings.HasPrefix(node.Path, "services.") || strings.HasPrefix(node.Path, "streams.") || strings.HasPrefix(node.Path, "events.")) {
			parsed.uses[node.Range.Start] = semanticName{kind: chiklang.NodeTypeRef, name: node.Name}
		}
		if node.Kind == chiklang.NodeEntry {
			if db, parts, ok := schemaTablePath(node.Path); ok {
				parsed.schemaUses(node, db, parts)
			}
		}
		for _, child := range node.Children {
			visit(child)
		}
	}
	visit(parsed.file.Root)
	return parsed
}

// schemaTablePath splits "databases.<db>.tables.<rest...>" into the database
// name and the trailing segments starting with "tables".
func schemaTablePath(path string) (string, []string, bool) {
	parts := strings.Split(path, ".")
	if len(parts) < 4 || parts[0] != "databases" || parts[2] != "tables" {
		return "", nil, false
	}
	return parts[1], parts[2:], true
}

func (d *semanticDocument) schemaUses(node *chiklang.Node, db string, parts []string) {
	switch {
	case len(parts) == 3 && parts[2] == "primary_key":
		d.columnUses(node, db, parts[1])
	case len(parts) == 4 && parts[2] == "foreign_keys":
		d.foreignKeyUses(node, db, parts[1])
	case len(parts) == 4 && (parts[2] == "unique" || parts[2] == "indexes"):
		d.columnUses(entryField(node, "columns"), db, parts[1])
	case len(parts) >= 5 && parts[2] == "checks" && node.Name == "column" && len(node.Children) == 1:
		for _, field := range parts[4 : len(parts)-1] {
			switch field {
			case "all", "any", "not", "when", "then":
			default:
				return
			}
		}
		d.columnUse(node.Children[0], db, parts[1])
	}
}

func (d *semanticDocument) foreignKeyUses(key *chiklang.Node, db, sourceTable string) {
	d.columnUses(entryField(key, "columns"), db, sourceTable)
	reference := entryField(key, "references")
	table := entryField(reference, "table")
	if table == nil || len(table.Children) != 1 {
		return
	}
	value := table.Children[0]
	if len(value.Tokens) != 1 {
		return
	}
	token := value.Tokens[0]
	if token.Kind == chiklang.String || token.Kind == chiklang.Ident {
		d.uses[value.Range.Start] = semanticName{kind: chiklang.NodeTable, name: token.Text, database: db}
		d.columnUses(entryField(reference, "columns"), db, token.Text)
	}
}

func entryField(entry *chiklang.Node, name string) *chiklang.Node {
	if entry == nil {
		return nil
	}
	if len(entry.Children) == 1 && entry.Children[0].Kind == chiklang.NodeTypeRecord {
		entry = entry.Children[0]
	}
	for _, field := range entry.Children {
		if field.Kind == chiklang.NodeEntry && field.Name == name {
			return field
		}
	}
	return nil
}

func (d *semanticDocument) columnUses(entry *chiklang.Node, db, table string) {
	if entry == nil || len(entry.Children) != 1 || entry.Children[0].Kind != chiklang.NodeTypeList {
		return
	}
	for _, value := range entry.Children[0].Children {
		d.columnUse(value, db, table)
	}
}

func (d *semanticDocument) columnUse(value *chiklang.Node, db, table string) {
	if len(value.Tokens) != 1 {
		return
	}
	token := value.Tokens[0]
	if token.Kind == chiklang.String || token.Kind == chiklang.Ident {
		d.uses[value.Range.Start] = semanticName{kind: chiklang.NodeColumn, name: token.Text, database: db, table: table}
	}
}

func (d *semanticDocument) declare(node *chiklang.Node, at chiklang.Pos, token chiklang.Token) {
	if _, seen := d.declarations[at]; seen {
		return
	}
	location := d.location(token)
	d.declarations[at] = location
	name := semanticName{kind: node.Kind, name: node.Name}
	if db, parts, ok := schemaTablePath(node.Path); ok {
		switch {
		case len(parts) == 2:
			name.kind = chiklang.NodeTable
			name.database = db
		case len(parts) == 4 && parts[2] == "columns":
			name.kind = chiklang.NodeColumn
			name.database = db
			name.table = parts[1]
		}
	}
	if name.kind == chiklang.NodeTypeRef || name.kind == chiklang.NodeTable || name.kind == chiklang.NodeColumn {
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
	var left []Location
	for _, token := range d.file.Tokens {
		if token.Start > offset {
			break
		}
		if token.End < offset {
			continue
		}
		if target, ok := d.resolveToken(token); ok {
			if offset < token.End {
				return []Location{target}
			}
			left = []Location{target}
		}
	}
	return left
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
