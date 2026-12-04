package lsp

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func fileURI(path string) string {
	return (&url.URL{Scheme: "file", Path: filepath.ToSlash(path)}).String()
}

func request(method, uri string, line, character int, include bool) string {
	return fmt.Sprintf(`{"jsonrpc":"2.0","id":2,"method":%q,"params":{"textDocument":{"uri":%q},"position":{"line":%d,"character":%d},"context":{"includeDeclaration":%t}}}`, method, uri, line, character, include)
}

func locations(t *testing.T, replies []Message) []Location {
	t.Helper()
	for _, reply := range replies {
		if string(reply.ID) != "2" {
			continue
		}
		if reply.Error != nil {
			t.Fatalf("request failed: %+v", reply.Error)
		}
		var found []Location
		if err := json.Unmarshal(reply.Result, &found); err != nil {
			t.Fatal(err)
		}
		return found
	}
	t.Fatal("no response")
	return nil
}

func TestReferencesResolveUnopenedUnionMembers(t *testing.T) {
	root := t.TempDir()
	sources := map[string]string{
		"types.chik":   "types {\n  Post = { id: id }\n}\n",
		"union.chik":   "types {\n  Result = union(kind) {\n    post: Post\n    fallback: Post\n  }\n}\n",
		"api.chik":     "services {\n  posts {\n    operations {\n      get() -> { post: Post }\n    }\n  }\n}\n",
		"literal.chik": "// Post\nproject { name: \"Post\" }\n",
	}
	for name, source := range sources {
		if err := os.WriteFile(filepath.Join(root, name), []byte(source), 0600); err != nil {
			t.Fatal(err)
		}
	}
	init := fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"workspaceFolders":[{"uri":%q,"name":"project"}]}}`, fileURI(root))
	target := Location{URI: fileURI(filepath.Join(root, "types.chik")), Range: Range{Start: Position{Line: 1, Character: 2}, End: Position{Line: 1, Character: 6}}}
	unionURI := fileURI(filepath.Join(root, "union.chik"))
	gotDefinition := locations(t, run(t, init, request("textDocument/definition", unionURI, 2, 10, false)))
	if !reflect.DeepEqual(gotDefinition, []Location{target}) {
		t.Fatalf("union definition = %+v", gotDefinition)
	}
	want := []Location{
		{URI: fileURI(filepath.Join(root, "api.chik")), Range: Range{Start: Position{Line: 3, Character: 23}, End: Position{Line: 3, Character: 27}}},
		{URI: unionURI, Range: Range{Start: Position{Line: 2, Character: 10}, End: Position{Line: 2, Character: 14}}},
		{URI: unionURI, Range: Range{Start: Position{Line: 3, Character: 14}, End: Position{Line: 3, Character: 18}}},
	}
	got := locations(t, run(t, init, request("textDocument/references", target.URI, 1, 2, false)))
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("references = %+v, want %+v", got, want)
	}
	withDeclaration := locations(t, run(t, init, request("textDocument/references", unionURI, 2, 10, true)))
	want = append(want[:1], append([]Location{target}, want[1:]...)...)
	if !reflect.DeepEqual(withDeclaration, want) {
		t.Fatalf("including declaration = %+v, want %+v", withDeclaration, want)
	}
}

func TestReferencesSeparateSameNameDeclarations(t *testing.T) {
	root := t.TempDir()
	source := "types {\n  Post = { id: id }\n  Alias = Post\n}\n"
	for _, name := range []string{"a.chik", "b.chik"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(source), 0600); err != nil {
			t.Fatal(err)
		}
	}
	init := fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"rootUri":%q}}`, fileURI(root))
	for _, name := range []string{"a.chik", "b.chik"} {
		uri := fileURI(filepath.Join(root, name))
		found := locations(t, run(t, init, request("textDocument/references", uri, 1, 2, true)))
		if len(found) != 2 {
			t.Fatalf("%s references = %+v", name, found)
		}
		for _, location := range found {
			if location.URI != uri {
				t.Fatalf("crossed declaration identities: %+v", found)
			}
		}
	}
	ambiguous := fileURI(filepath.Join(root, "use.chik"))
	if err := os.WriteFile(filepath.Join(root, "use.chik"), []byte("types { Alias = Post }"), 0600); err != nil {
		t.Fatal(err)
	}
	if found := locations(t, run(t, init, request("textDocument/definition", ambiguous, 0, 16, false))); len(found) != 0 {
		t.Fatalf("ambiguous reference resolved: %+v", found)
	}
}

func TestReferencesUseOverlayThenDiskAfterClose(t *testing.T) {
	root := t.TempDir()
	uri := fileURI(filepath.Join(root, "api.chik"))
	source := "types {\n  Post = { id: id }\n  Alias = Post\n}\n"
	if err := os.WriteFile(filepath.Join(root, "api.chik"), []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
	init := fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"rootUri":%q}}`, fileURI(root))
	open := fmt.Sprintf(`{"jsonrpc":"2.0","method":"textDocument/didOpen","params":{"textDocument":{"uri":%q,"version":1,"text":%q}}}`, uri, source)
	change := fmt.Sprintf(`{"jsonrpc":"2.0","method":"textDocument/didChange","params":{"textDocument":{"uri":%q,"version":2},"contentChanges":[{"text":"types {\n  Post = { id: id }\n}\n"}]}}`, uri)
	close := fmt.Sprintf(`{"jsonrpc":"2.0","method":"textDocument/didClose","params":{"textDocument":{"uri":%q}}}`, uri)
	refs := request("textDocument/references", uri, 1, 2, false)
	if found := locations(t, run(t, init, open, change, refs)); len(found) != 0 {
		t.Fatalf("stale overlay references: %+v", found)
	}
	if found := locations(t, run(t, init, open, change, close, refs)); len(found) != 1 {
		t.Fatalf("closed file references: %+v", found)
	}
}

func TestReferencesReportUnreadableWorkspace(t *testing.T) {
	root := filepath.Join(t.TempDir(), "missing")
	init := fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"rootUri":%q}}`, fileURI(root))
	replies := run(t, init, request("textDocument/references", fileURI(filepath.Join(root, "api.chik")), 0, 0, false))
	if len(replies) != 2 || replies[1].Error == nil || replies[1].Error.Code != -32603 {
		t.Fatalf("unreadable workspace was not reported: %+v", replies)
	}
}
