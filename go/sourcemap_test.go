package chiklang

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// yamlKeyPosition finds the one-based line and column of a mapping key at the
// given key path in rendered YAML using yaml.v3, matching how the compiler
// locates declaration errors.
func yamlKeyPosition(t *testing.T, data []byte, keyPath ...string) (int, int) {
	t.Helper()
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		t.Fatalf("unmarshal rendered YAML: %v\n%s", err, data)
	}
	if len(doc.Content) == 0 {
		t.Fatalf("rendered YAML is empty:\n%s", data)
	}
	current := doc.Content[0]
	for index, want := range keyPath {
		if current.Kind != yaml.MappingNode {
			t.Fatalf("expected mapping at %v, got kind %d:\n%s", keyPath[:index], current.Kind, data)
		}
		var matched bool
		for i := 0; i+1 < len(current.Content); i += 2 {
			key, value := current.Content[i], current.Content[i+1]
			if key.Value != want {
				continue
			}
			if index == len(keyPath)-1 {
				return key.Line, key.Column
			}
			current = value
			matched = true
			break
		}
		if !matched {
			t.Fatalf("missing key path %v in YAML:\n%s", keyPath, data)
		}
	}
	t.Fatalf("empty key path")
	return 0, 0
}

// chikPosition returns the one-based line and Unicode column of needle's first
// occurrence in source.
func chikPosition(t *testing.T, source, needle string) (int, int) {
	t.Helper()
	index := strings.Index(source, needle)
	if index < 0 {
		t.Fatalf("needle %q not found in source:\n%s", needle, source)
	}
	prefix := source[:index]
	line := strings.Count(prefix, "\n") + 1
	lastNewline := strings.LastIndex(prefix, "\n")
	col := len([]rune(prefix[lastNewline+1:])) + 1
	return line, col
}

func assertSourceAt(t *testing.T, sources *SourceMap, yamlLine, yamlCol int, wantFile, wantPath string, source, wantToken string) {
	t.Helper()
	got, ok := sources.At(yamlLine, yamlCol)
	if !ok {
		t.Fatalf("At(%d, %d) returned ok=false (want %s %s)", yamlLine, yamlCol, wantFile, wantPath)
	}
	wantLine, wantCol := chikPosition(t, source, wantToken)
	wantEndCol := wantCol + len([]rune(wantToken))
	if got.File != wantFile || got.Path != wantPath {
		t.Fatalf("At(%d, %d) = {File:%q Path:%q}, want {File:%q Path:%q}", yamlLine, yamlCol, got.File, got.Path, wantFile, wantPath)
	}
	if got.Range.Start.Line != wantLine || got.Range.Start.Column != wantCol || got.Range.End.Line != wantLine || got.Range.End.Column != wantEndCol {
		t.Fatalf("At(%d, %d) range = %+v, want %d:%d-%d:%d (%q)", yamlLine, yamlCol, got.Range, wantLine, wantCol, wantLine, wantEndCol, wantToken)
	}
}

func TestToYAMLWithSourceMapSchema(t *testing.T) {
	source := `databases {
  main {
    profile: postgresql
    tables {
      connection {
        columns {
          id: {
            type: id,
            primary_key: true
          }
          title: { type: string }
        }
        indexes {
          recent {
            columns: ["title"]
            unique: false
          }
        }
        checks {
          title_present { column: "title", non_blank: true }
        }
      }
    }
  }
}
`
	file := Parse("chik/schema.chik", source)
	if len(file.Diagnostics) != 0 {
		t.Fatalf("diagnostics: %+v", file.Diagnostics)
	}
	rendered, sources, err := ToYAMLWithSourceMap(file)
	if err != nil {
		t.Fatal(err)
	}

	line, col := yamlKeyPosition(t, rendered, "database", "tables", "connection")
	assertSourceAt(t, sources, line, col, "chik/schema.chik", "databases.main.tables.connection", source, "connection")

	line, col = yamlKeyPosition(t, rendered, "database", "tables", "connection", "columns", "id")
	assertSourceAt(t, sources, line, col, "chik/schema.chik", "databases.main.tables.connection.columns.id", source, "id")

	line, col = yamlKeyPosition(t, rendered, "database", "tables", "connection", "columns", "title")
	assertSourceAt(t, sources, line, col, "chik/schema.chik", "databases.main.tables.connection.columns.title", source, "title")

	line, col = yamlKeyPosition(t, rendered, "database", "tables", "connection", "indexes", "recent")
	assertSourceAt(t, sources, line, col, "chik/schema.chik", "databases.main.tables.connection.indexes.recent", source, "recent")

	line, col = yamlKeyPosition(t, rendered, "database", "tables", "connection", "indexes", "recent", "columns")
	got, ok := sources.At(line, col)
	if !ok || got.File != "chik/schema.chik" || got.Path != "databases.main.tables.connection.indexes.recent.columns" {
		t.Fatalf("At(%d, %d) = %+v, %v", line, col, got, ok)
	}
	wantLine, wantCol := chikPosition(t, source, `columns: ["title"]`)
	if got.Range != (Range{Start: Pos{Line: wantLine, Column: wantCol}, End: Pos{Line: wantLine, Column: wantCol + len("columns")}}) {
		t.Fatalf("At(%d, %d) range = %+v, want %d:%d-%d:%d", line, col, got.Range, wantLine, wantCol, wantLine, wantCol+len("columns"))
	}

	line, col = yamlKeyPosition(t, rendered, "database", "tables", "connection", "checks", "title_present")
	assertSourceAt(t, sources, line, col, "chik/schema.chik", "databases.main.tables.connection.checks.title_present", source, "title_present")
}

func TestToYAMLWithSourceMapAPI(t *testing.T) {
	source := `services {
  blog {
    operations {
      public create_post(
        title: string optional = "café",
        slug: string optional
      ) one_of(target: [title, slug]) -> {
        post_id: string
      }
    }
  }
}
`
	file := Parse("chik/api.chik", source)
	if len(file.Diagnostics) != 0 {
		t.Fatalf("diagnostics: %+v", file.Diagnostics)
	}
	rendered, sources, err := ToYAMLWithSourceMap(file)
	if err != nil {
		t.Fatal(err)
	}

	line, col := yamlKeyPosition(t, rendered, "services", "blog")
	assertSourceAt(t, sources, line, col, "chik/api.chik", "services.blog", source, "blog")

	line, col = yamlKeyPosition(t, rendered, "services", "blog", "operations")
	assertSourceAt(t, sources, line, col, "chik/api.chik", "services.blog.operations", source, "blog")

	line, col = yamlKeyPosition(t, rendered, "services", "blog", "operations", "create_post")
	assertSourceAt(t, sources, line, col, "chik/api.chik", "services.blog.operations.create_post", source, "create_post")

	line, col = yamlKeyPosition(t, rendered, "services", "blog", "operations", "create_post", "public")
	assertSourceAt(t, sources, line, col, "chik/api.chik", "services.blog.operations.create_post.public", source, "create_post")

	line, col = yamlKeyPosition(t, rendered, "services", "blog", "operations", "create_post", "input", "title")
	assertSourceAt(t, sources, line, col, "chik/api.chik", "services.blog.operations.create_post.input.title", source, "title")

	// Check Unicode column lookup past a multi-byte string value on the same line.
	var doc yaml.Node
	if err := yaml.Unmarshal(rendered, &doc); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(string(rendered), "\n")
	lineIndex := line - 1
	endCol := len([]rune(lines[lineIndex]))
	assertSourceAt(t, sources, line, endCol, "chik/api.chik", "services.blog.operations.create_post.input.title", source, "title")

	line, col = yamlKeyPosition(t, rendered, "services", "blog", "operations", "create_post", "one_of", "target")
	assertSourceAt(t, sources, line, col, "chik/api.chik", "services.blog.operations.create_post.one_of.target", source, "target")

	line, col = yamlKeyPosition(t, rendered, "services", "blog", "operations", "create_post", "output", "post_id")
	assertSourceAt(t, sources, line, col, "chik/api.chik", "services.blog.operations.create_post.output.post_id", source, "post_id")
}

func TestToYAMLWithSourceMapJobs(t *testing.T) {
	source := `jobs {
  daily_digest {
    operation: "blog.send_digest"
    schedule: { preset: daily }
    retries: 3
  }
}
`
	file := Parse("chik/jobs.chik", source)
	if len(file.Diagnostics) != 0 {
		t.Fatalf("diagnostics: %+v", file.Diagnostics)
	}
	rendered, sources, err := ToYAMLWithSourceMap(file)
	if err != nil {
		t.Fatal(err)
	}

	line, col := yamlKeyPosition(t, rendered, "jobs", "daily_digest")
	assertSourceAt(t, sources, line, col, "chik/jobs.chik", "jobs.daily_digest", source, "daily_digest")

	line, col = yamlKeyPosition(t, rendered, "jobs", "daily_digest", "operation")
	assertSourceAt(t, sources, line, col, "chik/jobs.chik", "jobs.daily_digest.operation", source, "operation")

	line, col = yamlKeyPosition(t, rendered, "jobs", "daily_digest", "schedule")
	assertSourceAt(t, sources, line, col, "chik/jobs.chik", "jobs.daily_digest.schedule.preset", source, "preset")

	line, col = yamlKeyPosition(t, rendered, "jobs", "daily_digest", "retries")
	assertSourceAt(t, sources, line, col, "chik/jobs.chik", "jobs.daily_digest.retries", source, "retries")
}

func TestToYAMLWithSourceMapProjectAuthAnalyticsAndMultiFile(t *testing.T) {
	projectSource := `project {
  name: "demo"
  server: kotlin
  clients: [typescript]
}
`
	authSource := `auth {
  methods: [email-password]
  account_linking: manual
  signup: invite-only
}
`
	analyticsSource := `analytics {
  collection {
    events: true
    consent: required
  }
  events {
    signup_completed {
      from: ["auth.signup"]
    }
  }
}
`
	projectFile := Parse("chik/project.chik", projectSource)
	authFile := Parse("chik/auth.chik", authSource)
	analyticsFile := Parse("chik/analytics.chik", analyticsSource)
	for _, f := range []*File{projectFile, authFile, analyticsFile} {
		if len(f.Diagnostics) != 0 {
			t.Fatalf("%s diagnostics: %+v", f.Path, f.Diagnostics)
		}
	}

	projectYAML, projectSources, err := ToYAMLWithSourceMap(projectFile)
	if err != nil {
		t.Fatal(err)
	}
	authYAML, authSources, err := ToYAMLWithSourceMap(authFile)
	if err != nil {
		t.Fatal(err)
	}
	analyticsYAML, analyticsSources, err := ToYAMLWithSourceMap(analyticsFile)
	if err != nil {
		t.Fatal(err)
	}

	// Reordered project sections and synthesized generation/server headers.
	line, col := yamlKeyPosition(t, projectYAML, "generation")
	assertSourceAt(t, projectSources, line, col, "chik/project.chik", "generation", projectSource, "project")
	line, col = yamlKeyPosition(t, projectYAML, "generation", "server")
	assertSourceAt(t, projectSources, line, col, "chik/project.chik", "generation.server", projectSource, "project")
	line, col = yamlKeyPosition(t, projectYAML, "generation", "server", "language")
	assertSourceAt(t, projectSources, line, col, "chik/project.chik", "generation.server.language", projectSource, "server")
	line, col = yamlKeyPosition(t, projectYAML, "generation", "clients")
	assertSourceAt(t, projectSources, line, col, "chik/project.chik", "generation.clients", projectSource, "clients")

	// Auth enum entries previously bypassed yamlOut.
	line, col = yamlKeyPosition(t, authYAML, "auth", "account_linking")
	assertSourceAt(t, authSources, line, col, "chik/auth.chik", "auth.account_linking", authSource, "account_linking")
	line, col = yamlKeyPosition(t, authYAML, "auth", "signup")
	assertSourceAt(t, authSources, line, col, "chik/auth.chik", "auth.signup", authSource, "signup")

	// Analytics collection and event entries previously bypassed yamlOut.
	line, col = yamlKeyPosition(t, analyticsYAML, "collection", "events")
	assertSourceAt(t, analyticsSources, line, col, "chik/analytics.chik", "collection.events", analyticsSource, "events")
	line, col = yamlKeyPosition(t, analyticsYAML, "collection", "consent")
	assertSourceAt(t, analyticsSources, line, col, "chik/analytics.chik", "collection.consent", analyticsSource, "consent")
	line, col = yamlKeyPosition(t, analyticsYAML, "events", "signup_completed")
	assertSourceAt(t, analyticsSources, line, col, "chik/analytics.chik", "events.signup_completed", analyticsSource, "signup_completed")
	line, col = yamlKeyPosition(t, analyticsYAML, "events", "signup_completed", "from")
	assertSourceAt(t, analyticsSources, line, col, "chik/analytics.chik", "events.signup_completed.from", analyticsSource, "from")

	// Multi-file lookup keeps each file's SourceMap independent.
	maps := map[string]*SourceMap{
		"chik/project.yml":   projectSources,
		"chik/auth.yml":      authSources,
		"chik/analytics.yml": analyticsSources,
	}
	if at, ok := maps["chik/project.yml"].At(1, 1); !ok || at.File != "chik/project.chik" {
		t.Fatalf("unexpected project lookup: %+v, %v", at, ok)
	}
	if at, ok := maps["chik/auth.yml"].At(1, 1); !ok || at.File != "chik/auth.chik" {
		t.Fatalf("unexpected auth lookup: %+v, %v", at, ok)
	}
	if at, ok := maps["chik/analytics.yml"].At(1, 1); !ok || at.File != "chik/analytics.chik" {
		t.Fatalf("unexpected analytics lookup: %+v, %v", at, ok)
	}
}

func TestSourceMapEdgeCasesAndExamplesMatchToYAML(t *testing.T) {
	var nilMap *SourceMap
	if _, ok := nilMap.At(1, 1); ok {
		t.Fatal("nil SourceMap resolved a position")
	}
	var empty SourceMap
	if _, ok := empty.At(1, 1); ok {
		t.Fatal("zero SourceMap resolved a position")
	}

	typesOnly := Parse("chik/types.chik", "types { Post { id: string } }\n")
	rendered, sources, err := ToYAMLWithSourceMap(typesOnly)
	if err != nil || len(rendered) != 0 {
		t.Fatalf("types-only = %q, %v", rendered, err)
	}
	if _, ok := sources.At(1, 1); ok {
		t.Fatal("empty YAML resolved a position")
	}

	bad := Parse("chik/project.chik", "project { nonsense: \"x\" }\n")
	wantErr := func() error { _, err := ToYAML(bad); return err }()
	rendered, sources, err = ToYAMLWithSourceMap(bad)
	if rendered != nil || err == nil || wantErr == nil || err.Error() != wantErr.Error() {
		t.Fatalf("error case = %q, %v (want %v)", rendered, err, wantErr)
	}
	if _, ok := sources.At(1, 1); ok {
		t.Fatal("error SourceMap resolved a position")
	}

	examples, err := filepath.Glob(filepath.Join("examples", "*.chik"))
	if err != nil || len(examples) == 0 {
		t.Fatalf("no examples: %v", err)
	}
	for _, path := range examples {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		file := Parse(filepath.ToSlash(path), string(data))
		want, err := ToYAML(file)
		if err != nil {
			t.Fatalf("%s ToYAML: %v", path, err)
		}
		got, sources, err := ToYAMLWithSourceMap(file)
		if err != nil {
			t.Fatalf("%s ToYAMLWithSourceMap: %v", path, err)
		}
		if !bytes.Equal(got, want) {
			t.Fatalf("%s YAML mismatch", path)
		}
		if len(got) > 0 {
			if _, ok := sources.At(1, 1); !ok {
				t.Fatalf("%s did not resolve line 1 col 1", path)
			}
		}
	}
}
