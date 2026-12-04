package lsp

import (
	"testing"
)

// Local declarations disambiguate identical type names in different files.
func TestDefinitionPrefersLocalDeclaration(t *testing.T) {
	declaration := "types {\n  Post = { id: id }\n}\n"
	use := "services {\n  posts {\n    operations {\n      get() -> { post: Post }\n    }\n  }\n}\n"

	s := &server{documents: map[string]*document{}}
	// The alphabetically later URI is the current one, so a plain sort would
	// return the wrong document first.
	s.documents["file:///p/a-extra.chik"] = newDocument("file:///p/a-extra.chik", 1, declaration)
	s.documents["file:///p/z-main.chik"] = newDocument("file:///p/z-main.chik", 1, declaration+use)

	uri := "file:///p/z-main.chik"
	current := s.documents[uri]
	position := current.position(7, 24)
	word := current.wordAt(position)
	if word != "Post" {
		t.Fatalf("word at the cursor = %q, want Post", word)
	}

	semantic, err := s.semanticDocument(uri)
	if err != nil {
		t.Fatal(err)
	}
	found := semantic.resolve(position)
	if len(found) != 1 {
		t.Fatalf("found %d targets, want 1: %+v", len(found), found)
	}
	if found[0].URI != "file:///p/z-main.chik" {
		t.Errorf("first target is %s, want the current document", found[0].URI)
	}
}

// With one declaration the array has one entry, which is what the corpus
// gate checks.
func TestDefinitionWithOneTarget(t *testing.T) {
	source := "types {\n  Post = { id: id }\n}\nservices {\n  posts {\n    operations {\n      get() -> { post: Post }\n    }\n  }\n}\n"
	uri := "file:///p/chik/api.chik"
	s := &server{documents: map[string]*document{}}
	s.documents[uri] = newDocument(uri, 1, source)
	doc := s.documents[uri]
	semantic, err := s.semanticDocument(uri)
	if err != nil {
		t.Fatal(err)
	}
	found := semantic.resolve(doc.position(7, 24))
	if len(found) != 1 {
		t.Fatalf("found %d targets, want 1: %+v", len(found), found)
	}
	if found[0].Range.Start.Line != 1 {
		t.Errorf("target line = %d, want 1 (zero-based, the Post declaration)", found[0].Range.Start.Line)
	}
}
