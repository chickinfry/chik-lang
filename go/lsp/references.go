package lsp

import (
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	chiklang "github.com/chickinfry/chik-lang/go"
)

type semanticName struct {
	kind  chiklang.NodeKind
	name  string
	table string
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
		if node.Kind == chiklang.NodeEntry && strings.HasPrefix(node.Path, "surveys.") && node.Name == "show_after" && len(node.Children) == 1 {
			value := node.Children[0]
			if len(value.Tokens) == 1 && value.Tokens[0].Kind == chiklang.String && value.Tokens[0].Text != "" {
				parsed.uses[value.Range.Start] = semanticName{kind: chiklang.NodeAnalyticsEvent, name: value.Tokens[0].Text}
			}
		}
		if node.Kind == chiklang.NodeEntry && strings.HasPrefix(node.Path, "database.tables.") {
			parsed.schemaUses(node, strings.Split(node.Path, "."))
		}
		for _, child := range node.Children {
			visit(child)
		}
	}
	visit(parsed.file.Root)
	return parsed
}

func (d *semanticDocument) schemaUses(node *chiklang.Node, parts []string) {
	switch {
	case len(parts) == 4 && parts[3] == "primary_key":
		d.columnUses(node, parts[2])
	case len(parts) == 5 && parts[3] == "foreign_keys":
		d.foreignKeyUses(node, parts[2])
	case len(parts) == 5 && (parts[3] == "unique" || parts[3] == "indexes"):
		d.columnUses(entryField(node, "columns"), parts[2])
	case len(parts) >= 6 && parts[3] == "checks" && node.Name == "column" && len(node.Children) == 1:
		for _, field := range parts[5 : len(parts)-1] {
			switch field {
			case "all", "any", "not", "when", "then":
			default:
				return
			}
		}
		d.columnUse(node.Children[0], parts[2])
	}
}

func (d *semanticDocument) foreignKeyUses(key *chiklang.Node, sourceTable string) {
	d.columnUses(entryField(key, "columns"), sourceTable)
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
		d.uses[value.Range.Start] = semanticName{kind: chiklang.NodeTable, name: token.Text}
		d.columnUses(entryField(reference, "columns"), token.Text)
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

func (d *semanticDocument) columnUses(entry *chiklang.Node, table string) {
	if entry == nil || len(entry.Children) != 1 || entry.Children[0].Kind != chiklang.NodeTypeList {
		return
	}
	for _, value := range entry.Children[0].Children {
		d.columnUse(value, table)
	}
}

func (d *semanticDocument) columnUse(value *chiklang.Node, table string) {
	if len(value.Tokens) != 1 {
		return
	}
	token := value.Tokens[0]
	if token.Kind == chiklang.String || token.Kind == chiklang.Ident {
		d.uses[value.Range.Start] = semanticName{kind: chiklang.NodeColumn, name: token.Text, table: table}
	}
}

func (d *semanticDocument) declare(node *chiklang.Node, at chiklang.Pos, token chiklang.Token) {
	if _, seen := d.declarations[at]; seen {
		return
	}
	location := d.location(token)
	d.declarations[at] = location
	name := semanticName{kind: node.Kind, name: node.Name}
	if strings.HasPrefix(node.Path, "database.tables.") {
		parts := strings.Split(node.Path, ".")
		switch {
		case len(parts) == 3:
			name.kind = chiklang.NodeTable
		case len(parts) == 5 && parts[3] == "columns":
			name.kind = chiklang.NodeColumn
			name.table = parts[2]
		}
	}
	if name.kind == chiklang.NodeTypeRef || name.kind == chiklang.NodeTable || name.kind == chiklang.NodeColumn || name.kind == chiklang.NodeAnalyticsEvent {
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

func sameChikDir(a, b string) bool {
	pathA, okA := localFilePath(a)
	pathB, okB := localFilePath(b)
	return okA && okB && filepath.Dir(pathA) == filepath.Dir(pathB)
}

func resolveAnalyticsEventAcross(docs []*semanticDocument, use semanticName) (Location, bool) {
	if use.kind != chiklang.NodeAnalyticsEvent {
		return Location{}, false
	}
	var matches []Location
	for _, other := range docs {
		matches = append(matches, other.targets[use]...)
	}
	if len(matches) != 1 {
		return Location{}, false
	}
	return matches[0], true
}

func (s *server) sameDirDocs(doc *semanticDocument) []*semanticDocument {
	seen := map[string]*semanticDocument{documentKey(doc.doc.uri): doc}
	for key, openDoc := range s.documents {
		if !sameChikDir(doc.doc.uri, openDoc.uri) {
			continue
		}
		if _, ok := seen[key]; !ok {
			seen[key] = newSemanticDocument(openDoc)
		}
	}
	if docPath, ok := localFilePath(doc.doc.uri); ok {
		dir := filepath.Dir(docPath)
		for _, sibling := range []string{"analytics.chik", "surveys.chik"} {
			siblingURI := fileURI(filepath.Join(dir, sibling))
			key := documentKey(siblingURI)
			if _, exists := seen[key]; exists {
				continue
			}
			if loaded, err := s.semanticDocument(siblingURI); err == nil && loaded != nil {
				seen[key] = loaded
			}
		}
	}
	ordered := make([]*semanticDocument, 0, len(seen))
	for _, key := range slices.Sorted(maps.Keys(seen)) {
		ordered = append(ordered, seen[key])
	}
	return ordered
}

func (s *server) resolveInWorkspace(doc *semanticDocument, position Position) []Location {
	if doc == nil {
		return nil
	}
	if locs := doc.resolve(position); len(locs) != 0 {
		return locs
	}
	offset := doc.doc.offset(position)
	docs := s.sameDirDocs(doc)
	for _, token := range doc.file.Tokens {
		if token.Start > offset {
			break
		}
		if token.End < offset {
			continue
		}
		use, ok := doc.uses[chiklang.Pos{Line: token.Line, Column: token.Column}]
		if !ok {
			continue
		}
		if target, ok := resolveAnalyticsEventAcross(docs, use); ok {
			return []Location{target}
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
	targets := s.resolveInWorkspace(doc, params.Position)
	found := []Location{}
	if len(targets) == 1 {
		docs := s.sameDirDocs(doc)
		for _, candidate := range docs {
			for _, token := range candidate.file.Tokens {
				target, ok := candidate.resolveToken(token)
				if !ok {
					if use, hasUse := candidate.uses[chiklang.Pos{Line: token.Line, Column: token.Column}]; hasUse {
						target, ok = resolveAnalyticsEventAcross(docs, use)
					}
				}
				if !ok || target != targets[0] {
					continue
				}
				location := candidate.location(token)
				if params.Context.IncludeDeclaration || location != target {
					found = append(found, location)
				}
			}
		}
	}
	return s.reply(out, message.ID, found)
}
