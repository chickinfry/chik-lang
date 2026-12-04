package lsp

import (
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"sort"

	chiklang "github.com/chickinfry/chik-lang/go"
)

type semanticDocument struct {
	doc          *document
	file         *chiklang.File
	declarations map[chiklang.Pos]Location
	uses         map[chiklang.Pos]string
	types        map[string][]Location
}

type semanticIndex struct {
	documents map[string]*semanticDocument
	uris      []string
}

func (s *server) semanticIndex() (*semanticIndex, error) {
	docs := make(map[string]*document)
	for _, root := range s.roots {
		err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if entry.IsDir() {
				if entry.Name() == ".git" {
					return filepath.SkipDir
				}
				return nil
			}
			if filepath.Ext(path) != ".chik" {
				return nil
			}
			uri := (&url.URL{Scheme: "file", Path: filepath.ToSlash(path)}).String()
			if doc := s.documents[uri]; doc != nil {
				docs[uri] = doc
				return nil
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			docs[uri] = newDocument(uri, 0, string(data))
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	for uri, doc := range s.documents {
		docs[uri] = doc
	}
	index := &semanticIndex{documents: make(map[string]*semanticDocument)}
	for uri, doc := range docs {
		parsed := &semanticDocument{doc: doc, file: chiklang.Parse(pathOf(uri), doc.text),
			declarations: make(map[chiklang.Pos]Location), uses: make(map[chiklang.Pos]string),
			types: make(map[string][]Location)}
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
					if _, seen := parsed.declarations[at]; !seen {
						location := parsed.location(token)
						parsed.declarations[at] = location
						if node.Kind == chiklang.NodeTypeRef {
							parsed.types[node.Name] = append(parsed.types[node.Name], location)
						}
					}
				}
			} else if node.Kind == chiklang.NodeTypeRef && node.Path != "" {
				parsed.uses[node.Range.Start] = node.Name
			}
			for _, child := range node.Children {
				visit(child)
			}
		}
		visit(parsed.file.Root)
		index.documents[uri] = parsed
		index.uris = append(index.uris, uri)
	}
	sort.Strings(index.uris)
	return index, nil
}

func (d *semanticDocument) location(token chiklang.Token) Location {
	return Location{URI: d.doc.uri, Range: Range{
		Start: d.doc.position(token.Line, token.Column),
		End:   d.doc.position(token.Line, token.Column+len([]rune(token.Text))),
	}}
}

// resolveToken is shared by definition and the reverse reference index.
func (index *semanticIndex) resolveToken(uri string, token chiklang.Token) (Location, bool) {
	doc := index.documents[uri]
	at := chiklang.Pos{Line: token.Line, Column: token.Column}
	if target, ok := doc.declarations[at]; ok {
		return target, true
	}
	name, ok := doc.uses[at]
	if !ok {
		return Location{}, false
	}
	targets := doc.types[name]
	if len(targets) == 0 {
		for _, other := range index.uris {
			targets = append(targets, index.documents[other].types[name]...)
		}
	}
	// Ambiguous declarations cannot establish a semantic reference.
	if len(targets) != 1 {
		return Location{}, false
	}
	return targets[0], true
}

func (index *semanticIndex) resolve(uri string, position Position) []Location {
	doc := index.documents[uri]
	if doc == nil {
		return nil
	}
	offset := doc.doc.offset(position)
	for _, token := range doc.file.Tokens {
		if token.Kind == chiklang.Ident && token.Start <= offset && offset < token.End {
			if target, ok := index.resolveToken(uri, token); ok {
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
	index, err := s.semanticIndex()
	if err != nil {
		return s.replyError(out, message.ID, -32603, err.Error())
	}
	targets := index.resolve(params.TextDocument.URI, params.Position)
	found := []Location{}
	if len(targets) == 1 {
		for _, uri := range index.uris {
			doc := index.documents[uri]
			for _, token := range doc.file.Tokens {
				if token.Kind != chiklang.Ident {
					continue
				}
				target, ok := index.resolveToken(uri, token)
				if !ok || target != targets[0] {
					continue
				}
				location := doc.location(token)
				if params.Context.IncludeDeclaration || location != target {
					found = append(found, location)
				}
			}
		}
	}
	return s.reply(out, message.ID, found)
}
