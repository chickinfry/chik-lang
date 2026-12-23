package lsp

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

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
		"union.chik":   "types {\n  Post = { id: id }\n  Result = union(kind) {\n    post: Post\n    fallback: Post\n  }\n}\n",
		"api.chik":     "services {\n  posts {\n    operations {\n      get() -> { post: Post }\n    }\n  }\n}\n",
		"literal.chik": "// Post\nproject { name: \"Post\" }\n",
	}
	for name, source := range sources {
		if err := os.WriteFile(filepath.Join(root, name), []byte(source), 0600); err != nil {
			t.Fatal(err)
		}
	}
	init := fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"workspaceFolders":[{"uri":%q,"name":"project"}]}}`, fileURI(root))
	target := Location{URI: fileURI(filepath.Join(root, "union.chik")), Range: Range{Start: Position{Line: 1, Character: 2}, End: Position{Line: 1, Character: 6}}}
	unionURI := fileURI(filepath.Join(root, "union.chik"))
	gotDefinition := locations(t, run(t, init, request("textDocument/definition", unionURI, 3, 10, false)))
	if !reflect.DeepEqual(gotDefinition, []Location{target}) {
		t.Fatalf("union definition = %+v", gotDefinition)
	}
	apiURI := fileURI(filepath.Join(root, "api.chik"))
	if found := locations(t, run(t, init, request("textDocument/definition", apiURI, 3, 23, false))); len(found) != 0 {
		t.Fatalf("resolved an out-of-scope type: %+v", found)
	}
	want := []Location{
		{URI: unionURI, Range: Range{Start: Position{Line: 3, Character: 10}, End: Position{Line: 3, Character: 14}}},
		{URI: unionURI, Range: Range{Start: Position{Line: 4, Character: 14}, End: Position{Line: 4, Character: 18}}},
	}
	got := locations(t, run(t, init, request("textDocument/references", target.URI, 1, 2, false)))
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("references = %+v, want %+v", got, want)
	}
	withDeclaration := locations(t, run(t, init, request("textDocument/references", unionURI, 3, 10, true)))
	want = append([]Location{target}, want...)
	if !reflect.DeepEqual(withDeclaration, want) {
		t.Fatalf("including declaration = %+v, want %+v", withDeclaration, want)
	}
}

func TestReferencesSeparateSameNameDeclarations(t *testing.T) {
	first, second := t.TempDir(), t.TempDir()
	source := "types {\n  Post = { id: id }\n  Alias = Post\n}\n"
	init := fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"workspaceFolders":[{"uri":%q,"name":"first"},{"uri":%q,"name":"second"}]}}`, fileURI(first), fileURI(second))
	path := filepath.Join(second, "api.chik")
	if err := os.WriteFile(path, []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
	declaredURI := fileURI(path)
	found := locations(t, run(t, init, request("textDocument/references", declaredURI, 1, 2, true)))
	if len(found) != 2 || found[0].URI != declaredURI || found[1].URI != declaredURI {
		t.Fatalf("local references = %+v", found)
	}

	useURI := fileURI(filepath.Join(first, "api.chik"))
	open := fmt.Sprintf(`{"jsonrpc":"2.0","method":"textDocument/didOpen","params":{"textDocument":{"uri":%q,"version":1,"text":"types { Alias = Post }"}}}`, useURI)
	for _, method := range []string{"textDocument/definition", "textDocument/references"} {
		replies := run(t, init, open, request(method, useURI, 0, 16, false))
		if len(replies) != 3 || !strings.Contains(string(replies[1].Params), "CHK0301") {
			t.Fatalf("expected unknown type diagnostic: %+v", replies)
		}
		if found := locations(t, replies); len(found) != 0 {
			t.Errorf("%s resolved a type in another project: %+v", method, found)
		}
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
	openURI := strings.Replace(uri, "file://", "file://localhost", 1)
	open := fmt.Sprintf(`{"jsonrpc":"2.0","method":"textDocument/didOpen","params":{"textDocument":{"uri":%q,"version":1,"text":%q}}}`, openURI, source)
	change := fmt.Sprintf(`{"jsonrpc":"2.0","method":"textDocument/didChange","params":{"textDocument":{"uri":%q,"version":2},"contentChanges":[{"text":"types {\n  Post = { id: id }\n}\n"}]}}`, uri)
	close := fmt.Sprintf(`{"jsonrpc":"2.0","method":"textDocument/didClose","params":{"textDocument":{"uri":%q}}}`, uri)
	refs := request("textDocument/references", uri, 1, 2, false)
	if found := locations(t, run(t, init, open, refs)); len(found) != 1 || found[0].URI != openURI {
		t.Fatalf("overlay URI not retained: %+v", found)
	}
	if found := locations(t, run(t, init, open, change, refs)); len(found) != 0 {
		t.Fatalf("stale overlay references: %+v", found)
	}
	if found := locations(t, run(t, init, open, change, close, refs)); len(found) != 1 || found[0].URI != uri {
		t.Fatalf("closed file references: %+v", found)
	}
}

func TestReferencesReportUnreadableRequestedFile(t *testing.T) {
	root := t.TempDir()
	init := fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"rootUri":%q}}`, fileURI(root))
	replies := run(t, init, request("textDocument/references", fileURI(filepath.Join(root, "api.chik")), 0, 0, false))
	if len(replies) != 2 || replies[1].Error == nil || replies[1].Error.Code != -32603 {
		t.Fatalf("unreadable file was not reported: %+v", replies)
	}
}

func TestDefinitionIgnoresUnrelatedUnreadableFile(t *testing.T) {
	root := t.TempDir()
	if err := os.Symlink(filepath.Join(root, "missing"), filepath.Join(root, "unrelated.chik")); err != nil {
		t.Skipf("cannot create dangling symlink: %s", err)
	}
	path := filepath.Join(root, "local.chik")
	source := "types {\n  Post = { id: id }\n  Alias = Post\n}\n"
	if err := os.WriteFile(path, []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
	uri := fileURI(path)
	init := fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"rootUri":%q}}`, fileURI(root))
	if found := locations(t, run(t, init, request("textDocument/definition", uri, 2, 10, false))); len(found) != 1 || found[0].Range.Start.Line != 1 {
		t.Fatalf("definition = %+v", found)
	}
}

func TestDefinitionRejectsWorkspaceSymlinkEscape(t *testing.T) {
	root := t.TempDir()
	outside := filepath.Join(t.TempDir(), "outside.chik")
	if err := os.WriteFile(outside, []byte("types { Post = { id: id } }"), 0600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "outside.chik")
	if err := os.Symlink(outside, path); err != nil {
		t.Skipf("cannot create a symlink: %s", err)
	}
	init := fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"rootUri":%q}}`, fileURI(root))
	replies := run(t, init, request("textDocument/definition", fileURI(path), 0, 8, false))
	if len(replies) != 2 || replies[1].Error == nil || replies[1].Error.Code != -32603 {
		t.Fatalf("file outside workspace was not rejected: %+v", replies)
	}
}

func TestReferencesResolveForeignKeyTable(t *testing.T) {
	uri := "file:///schema.chik"
	source := "project { name: \"posts\" }\ndatabases {\n  main {\n    tables {\n      posts {\n        columns: { id: id }\n        foreign_keys: { parent: { references: { table: \"posts\", columns: [\"id\"] } } }\n      }\n    }\n  }\n}\n"
	open := fmt.Sprintf(`{"jsonrpc":"2.0","method":"textDocument/didOpen","params":{"textDocument":{"uri":%q,"version":1,"text":%q}}}`, uri, source)
	column := strings.Index(strings.Split(source, "\n")[6], "\"posts\"")
	definition := locations(t, run(t, open, request("textDocument/definition", uri, 6, column+1, false)))
	target := Location{URI: uri, Range: Range{Start: Position{Line: 4, Character: 6}, End: Position{Line: 4, Character: 11}}}
	if !reflect.DeepEqual(definition, []Location{target}) {
		t.Fatalf("table definition = %+v, want %+v", definition, target)
	}
	found := locations(t, run(t, open, request("textDocument/references", uri, 4, 6, false)))
	want := Location{URI: uri, Range: Range{Start: Position{Line: 6, Character: column}, End: Position{Line: 6, Character: column + len("\"posts\"")}}}
	if !reflect.DeepEqual(found, []Location{want}) {
		t.Fatalf("table references = %+v, want %+v", found, want)
	}
}

func TestReferencesResolveForeignKeyColumns(t *testing.T) {
	const uri = "file:///schema.chik"
	const source = `databases {
  main {
    profile: postgresql
    tables {
      parents {
        columns { id: { type: id }, region: { type: string } }
        primary_key: ["id", "region"]
      }
      children {
        columns { id: { type: id }, parent_region: { type: string } }
        foreign_keys {
          parent { columns: ["id", "parent_region"], references: { columns: ["id", "region"], table: "parents" } }
        }
      }
    }
  }
}
`
	open := fmt.Sprintf(`{"jsonrpc":"2.0","method":"textDocument/didOpen","params":{"textDocument":{"uri":%q,"version":1,"text":%q}}}`, uri, source)
	lines := strings.Split(source, "\n")
	fkLine := lines[11]
	for _, tc := range []struct {
		name       string
		declLine   int
		declColumn int
		useColumn  int
	}{
		{"id", 5, strings.Index(lines[5], "id:"), strings.LastIndex(fkLine, `"id"`)},
		{"region", 5, strings.Index(lines[5], "region:"), strings.Index(fkLine, `"region"`)},
		{"id", 9, strings.Index(lines[9], "id:"), strings.Index(fkLine, `"id"`)},
		{"parent_region", 9, strings.Index(lines[9], "parent_region:"), strings.Index(fkLine, `"parent_region"`)},
	} {
		declaration := Location{URI: uri, Range: Range{
			Start: Position{Line: tc.declLine, Character: tc.declColumn},
			End:   Position{Line: tc.declLine, Character: tc.declColumn + len(tc.name)},
		}}
		use := Location{URI: uri, Range: Range{
			Start: Position{Line: 11, Character: tc.useColumn},
			End:   Position{Line: 11, Character: tc.useColumn + len(tc.name) + 2},
		}}
		definition := locations(t, run(t, open, request("textDocument/definition", uri, 11, tc.useColumn+1, false)))
		if !reflect.DeepEqual(definition, []Location{declaration}) {
			t.Errorf("column definition at %+v = %+v, want %+v", use.Range.Start, definition, declaration)
		}
		found := locations(t, run(t, open, request("textDocument/references", uri, tc.declLine, tc.declColumn, false)))
		want := []Location{use}
		if tc.declLine == 5 {
			primaryKeyColumn := strings.Index(lines[6], `"`+tc.name+`"`)
			want = append([]Location{{URI: uri, Range: Range{
				Start: Position{Line: 6, Character: primaryKeyColumn},
				End:   Position{Line: 6, Character: primaryKeyColumn + len(tc.name) + 2},
			}}}, want...)
		}
		if !reflect.DeepEqual(found, want) {
			t.Errorf("column references at %+v = %+v, want %+v", declaration.Range.Start, found, want)
		}
	}
}

func TestReferencesResolveSchemaConstraintColumns(t *testing.T) {
	const uri = "file:///schema.chik"
	const source = `databases {
  main {
    profile: postgresql
    tables {
      other { columns { title: { type: string } } }
      posts {
        columns {
          id: { type: id }
          slug: { type: string }
          parent: { type: id }
          title: { type: string, default: { kind: string, literal: "title" } }
          note: { type: string }
        }
        primary_key: ["id"]
        unique { by_slug { columns: ["slug"] } }
        indexes { by_parent { columns: ["parent"], unique: false } }
        checks {
          title_present { column: title, non_blank: true }
          note_present { all: [{ column: note, non_blank: true }] }
        }
      }
    }
  }
}
`
	open := fmt.Sprintf(`{"jsonrpc":"2.0","method":"textDocument/didOpen","params":{"textDocument":{"uri":%q,"version":1,"text":%q}}}`, uri, source)
	lines := strings.Split(source, "\n")
	for _, tc := range []struct {
		name     string
		declLine int
		useLine  int
		spelling string
	}{
		{"id", 7, 13, `"id"`},
		{"slug", 8, 14, `"slug"`},
		{"parent", 9, 15, `"parent"`},
		{"title", 10, 17, "title,"},
		{"note", 11, 18, "note,"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			declColumn := strings.Index(lines[tc.declLine], tc.name+":")
			useColumn := strings.Index(lines[tc.useLine], tc.spelling)
			declaration := Location{URI: uri, Range: Range{
				Start: Position{Line: tc.declLine, Character: declColumn},
				End:   Position{Line: tc.declLine, Character: declColumn + len(tc.name)},
			}}
			use := Location{URI: uri, Range: Range{
				Start: Position{Line: tc.useLine, Character: useColumn},
				End:   Position{Line: tc.useLine, Character: useColumn + len(strings.TrimSuffix(tc.spelling, ","))},
			}}
			for _, column := range []int{useColumn + 1, use.Range.End.Character} {
				definition := locations(t, run(t, open, request("textDocument/definition", uri, tc.useLine, column, false)))
				if !reflect.DeepEqual(definition, []Location{declaration}) {
					t.Errorf("definition at column %d = %+v, want %+v", column, definition, declaration)
				}
			}
			fromEnd := locations(t, run(t, open, request("textDocument/references", uri, tc.useLine, use.Range.End.Character, false)))
			if !reflect.DeepEqual(fromEnd, []Location{use}) {
				t.Errorf("references from end of use = %+v, want %+v", fromEnd, use)
			}
			found := locations(t, run(t, open, request("textDocument/references", uri, tc.declLine, declColumn, false)))
			if !reflect.DeepEqual(found, []Location{use}) {
				t.Errorf("references = %+v, want %+v", found, use)
			}
		})
	}
	literal := strings.Index(lines[10], `"title"`)
	if found := locations(t, run(t, open, request("textDocument/definition", uri, 10, literal+1, false))); len(found) != 0 {
		t.Errorf("default literal resolved to %+v", found)
	}
}
