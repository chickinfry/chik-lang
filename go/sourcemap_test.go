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
	assertSourceAt(t, sources, line, col, "chik/api.chik", "services.blog.create_post", source, "create_post")

	line, col = yamlKeyPosition(t, rendered, "services", "blog", "operations", "create_post", "public")
	assertSourceAt(t, sources, line, col, "chik/api.chik", "services.blog.create_post", source, "create_post")

	line, col = yamlKeyPosition(t, rendered, "services", "blog", "operations", "create_post", "input", "title")
	assertSourceAt(t, sources, line, col, "chik/api.chik", "services.blog.create_post.title", source, "title")

	// Check Unicode column lookup past a multi-byte string value on the same line.
	var doc yaml.Node
	if err := yaml.Unmarshal(rendered, &doc); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(string(rendered), "\n")
	lineIndex := line - 1
	endCol := len([]rune(lines[lineIndex]))
	assertSourceAt(t, sources, line, endCol, "chik/api.chik", "services.blog.create_post.title", source, "title")

	line, col = yamlKeyPosition(t, rendered, "services", "blog", "operations", "create_post", "one_of", "target")
	assertSourceAt(t, sources, line, col, "chik/api.chik", "services.blog.operations.create_post.one_of.target", source, "target")

	line, col = yamlKeyPosition(t, rendered, "services", "blog", "operations", "create_post", "output", "post_id")
	assertSourceAt(t, sources, line, col, "chik/api.chik", "services.blog.create_post.post_id", source, "post_id")
}

func TestToYAMLWithSourceMapOperationHeadersAndInputParam(t *testing.T) {
	source := `services {
  posts {
    operations {
      public get(input: string) -> { output: string }
      internal sync() -> {}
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

	// Synthesized headers map to the operation path, distinct from params/fields with the same names.
	for _, header := range []string{"public", "input"} {
		line, col := yamlKeyPosition(t, rendered, "services", "posts", "operations", "get", header)
		assertSourceAt(t, sources, line, col, "chik/api.chik", "services.posts.get", source, "get")
	}
	line, col := yamlKeyPosition(t, rendered, "services", "posts", "operations", "get", "output")
	assertSourceAt(t, sources, line, col, "chik/api.chik", "services.posts.get", source, "{ output: string }")
	line, col = yamlKeyPosition(t, rendered, "services", "posts", "operations", "get", "input", "input")
	assertSourceAt(t, sources, line, col, "chik/api.chik", "services.posts.get.input", source, "input")
	line, col = yamlKeyPosition(t, rendered, "services", "posts", "operations", "get", "output", "output")
	assertSourceAt(t, sources, line, col, "chik/api.chik", "services.posts.get.output", source, "output")

	line, col = yamlKeyPosition(t, rendered, "services", "posts", "operations", "sync", "internal")
	assertSourceAt(t, sources, line, col, "chik/api.chik", "services.posts.sync", source, "sync")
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

	// Reordered project sections use the diagnostic vocabulary (project.*), and
	// synthesized generation/server headers map to the project block.
	line, col := yamlKeyPosition(t, projectYAML, "generation")
	assertSourceAt(t, projectSources, line, col, "chik/project.chik", "project", projectSource, "project")
	line, col = yamlKeyPosition(t, projectYAML, "generation", "server")
	assertSourceAt(t, projectSources, line, col, "chik/project.chik", "project", projectSource, "project")
	line, col = yamlKeyPosition(t, projectYAML, "generation", "server", "language")
	assertSourceAt(t, projectSources, line, col, "chik/project.chik", "project.server", projectSource, "server")
	line, col = yamlKeyPosition(t, projectYAML, "generation", "clients")
	assertSourceAt(t, projectSources, line, col, "chik/project.chik", "project.clients", projectSource, "clients")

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
			var doc yaml.Node
			if err := yaml.Unmarshal(got, &doc); err != nil {
				t.Fatalf("%s unmarshal YAML: %v", path, err)
			}
			var walk func(n *yaml.Node)
			walk = func(n *yaml.Node) {
				if n == nil {
					return
				}
				if n.Line > 0 && n.Column > 0 {
					if _, ok := sources.At(n.Line, n.Column); !ok {
						t.Fatalf("%s yaml.v3 node (%d:%d %q) did not resolve", path, n.Line, n.Column, n.Value)
					}
				}
				for _, child := range n.Content {
					walk(child)
				}
			}
			walk(&doc)
		}
	}
}

func TestSourceMapOutOfBoundsAndEmptyRange(t *testing.T) {
	source := "project {\n  name: \"demo\"\n  server: typescript\n  secrets: [\"API_KEY\"]\n  clients: [typescript]\n}\n"
	file := Parse("chik/project.chik", source)
	if len(file.Diagnostics) != 0 {
		t.Fatalf("diagnostics: %+v", file.Diagnostics)
	}
	rendered, sources, err := ToYAMLWithSourceMap(file)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSuffix(string(rendered), "\n"), "\n")
	for _, pos := range [][2]int{
		{0, 1},
		{1, 0},
		{0, 0},
		{-1, 1},
		{1, -5},
		{len(lines) + 1, 1},
		{1000000, 1},
		{1, len([]rune(lines[0])) + 2},
		{2, 999},
	} {
		if got, ok := sources.At(pos[0], pos[1]); ok {
			t.Errorf("At(%d, %d) returned ok=true (%+v), want false", pos[0], pos[1], got)
		}
	}
	// Column immediately after the line's last character is accepted.
	endCol := len([]rune(lines[0])) + 1
	if _, ok := sources.At(1, endCol); !ok {
		t.Errorf("At(1, %d) at end of line returned ok=false, want true", endCol)
	}

	// Empty source ranges in malformed files return ok=false instead of 0:0.
	badAPI := Parse("chik/api.chik", "services { a \n")
	apiYAML, apiSources, err := ToYAMLWithSourceMap(badAPI)
	if err != nil {
		t.Fatalf("unexpected render error: %v", err)
	}
	line, col := yamlKeyPosition(t, apiYAML, "services", "a")
	if got, ok := apiSources.At(line, col); ok {
		t.Errorf("empty-range service At(%d, %d) = %+v, want ok=false", line, col, got)
	}
	line, col = yamlKeyPosition(t, apiYAML, "services", "a", "operations")
	if got, ok := apiSources.At(line, col); ok {
		t.Errorf("empty-range operations At(%d, %d) = %+v, want ok=false", line, col, got)
	}
}

func TestSourceMapPathsMatchDiagnostics(t *testing.T) {
	cases := []struct {
		file        string
		diagSource  string
		validSource string
		keyPath     []string
		wantCode    string
	}{
		{
			file:       "chik/project.chik",
			diagSource: "project {\n  server: invalid_lang\n}\n",
			keyPath:    []string{"generation", "server", "language"},
			wantCode:   CodeInvalidModifier,
		},
		{
			file:       "chik/project.chik",
			diagSource: "project {\n  clients: [invalid_client]\n}\n",
			keyPath:    []string{"generation", "clients"},
			wantCode:   CodeInvalidModifier,
		},
		{
			file:       "chik/project.chik",
			diagSource: "project {\n  storage: { assets: invalid_store }\n}\n",
			keyPath:    []string{"storage", "assets"},
			wantCode:   CodeInvalidModifier,
		},
		{
			file:        "chik/project.chik",
			diagSource:  "project {\n  kv: { cache: invalid_kv }\n}\n",
			validSource: "project {\n  kv: { cache: results }\n}\n",
			keyPath:     []string{"kv", "cache"},
			wantCode:    CodeInvalidModifier,
		},
		{
			file:       "chik/project.chik",
			diagSource: "project {\n  vault: invalid_vault\n}\n",
			keyPath:    []string{"vault"},
			wantCode:   CodeInvalidModifier,
		},
		{
			file:       "chik/project.chik",
			diagSource: "project {\n  realtime: invalid_rt\n}\n",
			keyPath:    []string{"realtime"},
			wantCode:   CodeInvalidModifier,
		},
		{
			file:       "chik/project.chik",
			diagSource: "project {\n  capabilities: { cp: \"unknown/cap\" }\n}\n",
			keyPath:    []string{"capabilities", "cp"},
			wantCode:   CodeInvalidModifier,
		},
		{
			file:       "chik/auth.chik",
			diagSource: "auth {\n  methods: [invalid_method]\n}\n",
			keyPath:    []string{"auth", "methods"},
			wantCode:   CodeInvalidModifier,
		},
		{
			file:       "chik/auth.chik",
			diagSource: "auth {\n  account_linking: invalid_link\n}\n",
			keyPath:    []string{"auth", "account_linking"},
			wantCode:   CodeInvalidModifier,
		},
		{
			file:       "chik/auth.chik",
			diagSource: "auth {\n  signup: invalid_signup\n}\n",
			keyPath:    []string{"auth", "signup"},
			wantCode:   CodeInvalidModifier,
		},
		{
			file:       "chik/auth.chik",
			diagSource: "auth {\n  email: { verification: invalid_v }\n}\n",
			keyPath:    []string{"auth", "email", "verification"},
			wantCode:   CodeInvalidModifier,
		},
		{
			file:       "chik/auth.chik",
			diagSource: "auth {\n  rate_limits: { signup: { signal: invalid_sig } }\n}\n",
			keyPath:    []string{"auth", "rate_limits", "signup"},
			wantCode:   CodeInvalidModifier,
		},
		{
			file:       "chik/clients.chik",
			diagSource: "clients {\n  web: { template: invalid_tpl }\n}\n",
			keyPath:    []string{"clients", "web", "template"},
			wantCode:   CodeInvalidModifier,
		},
		{
			file:       "chik/schema.chik",
			diagSource: "databases {\n  main {\n    profile: invalid_db\n  }\n}\n",
			keyPath:    []string{"database", "profile"},
			wantCode:   CodeInvalidModifier,
		},
		{
			file:        "chik/jobs.chik",
			diagSource:  "jobs {\n  nightly {\n    operation: \"blog.run\"\n    schedule: { preset: invalid_preset }\n  }\n}\n",
			validSource: "jobs {\n  nightly {\n    operation: \"blog.run\"\n    schedule: { preset: daily }\n  }\n}\n",
			keyPath:     []string{"jobs", "nightly", "schedule"},
			wantCode:    CodeInvalidModifier,
		},
		{
			file:        "chik/analytics.chik",
			diagSource:  "analytics {\n  collection {\n    consent: invalid_consent\n  }\n}\n",
			validSource: "analytics {\n  collection {\n    consent: required\n  }\n}\n",
			keyPath:     []string{"collection", "consent"},
			wantCode:    CodeInvalidModifier,
		},
		{
			file:        "chik/surveys.chik",
			diagSource:  "surveys {\n  feedback {\n    locales: [\"en\"]\n    questions {\n      q1 {\n        type: invalid_q\n        question: { en: \"Why?\" }\n      }\n    }\n  }\n}\n",
			validSource: "surveys {\n  feedback {\n    locales: [\"en\"]\n    questions {\n      q1 {\n        type: text\n        question: { en: \"Why?\" }\n      }\n    }\n  }\n}\n",
			keyPath:     []string{"surveys", "feedback", "questions", "q1", "type"},
			wantCode:    CodeInvalidModifier,
		},
		{
			file:       "chik/api.chik",
			diagSource: "services {\n  posts {\n    operations {\n      get(id: Missing) -> { x: string }\n    }\n  }\n}\n",
			keyPath:    []string{"services", "posts", "operations", "get", "input", "id"},
			wantCode:   CodeUnknownType,
		},
		{
			file:       "chik/api.chik",
			diagSource: "services {\n  posts {\n    operations {\n      get(id: string) -> { x: Missing }\n    }\n  }\n}\n",
			keyPath:    []string{"services", "posts", "operations", "get", "output", "x"},
			wantCode:   CodeUnknownType,
		},
		{
			file:       "chik/api.chik",
			diagSource: "services {\n  posts {\n    operations {\n      get(id: string) -> { y: string optional }\n    }\n  }\n}\n",
			keyPath:    []string{"services", "posts", "operations", "get", "output", "y"},
			wantCode:   CodeInvalidModifier,
		},
		{
			file:        "chik/api.chik",
			diagSource:  "services {\n  posts {\n    operations {\n      get(id: string, slug: string) one_of(target: []) -> { x: string }\n    }\n  }\n}\n",
			validSource: "services {\n  posts {\n    operations {\n      get(id: string, slug: string) one_of(target: [id, slug]) -> { x: string }\n    }\n  }\n}\n",
			keyPath:     []string{"services", "posts", "operations", "get", "one_of", "target"},
			wantCode:    CodeExpectedName,
		},
		{
			file:        "chik/streams.chik",
			diagSource:  "streams {\n  clicks {\n    table: \"clicks\"\n    partition_by: [\"organization_id\", \"event_date\"]\n    retention_days: 30\n    fields: { x: Missing }\n  }\n}\n",
			validSource: "streams {\n  clicks {\n    table: \"clicks\"\n    partition_by: [\"organization_id\", \"event_date\"]\n    retention_days: 30\n    fields: { x: string }\n  }\n}\n",
			keyPath:     []string{"streams", "clicks", "fields", "x"},
			wantCode:    CodeUnknownType,
		},
	}
	for _, tc := range cases {
		t.Run(tc.file+"/"+strings.Join(tc.keyPath, "."), func(t *testing.T) {
			diagFile := Parse(tc.file, tc.diagSource)
			var diagPath string
			for _, d := range diagFile.Diagnostics {
				if d.Code == tc.wantCode && d.Path != "" {
					diagPath = d.Path
					break
				}
			}
			if diagPath == "" {
				t.Fatalf("expected diagnostic %s with Path, got %+v", tc.wantCode, diagFile.Diagnostics)
			}
			renderFile := diagFile
			if tc.validSource != "" {
				renderFile = Parse(tc.file, tc.validSource)
			}
			rendered, sources, err := ToYAMLWithSourceMap(renderFile)
			if err != nil {
				t.Fatalf("ToYAMLWithSourceMap: %v", err)
			}
			line, col := yamlKeyPosition(t, rendered, tc.keyPath...)
			got, ok := sources.At(line, col)
			if !ok {
				t.Fatalf("At(%d, %d) returned ok=false (want %q)", line, col, diagPath)
			}
			// auth.rate_limits.signup renders as a single flow mapping line, so
			// the source map points at the signup entry rather than the nested signal field.
			if tc.file == "chik/auth.chik" && strings.Join(tc.keyPath, ".") == "auth.rate_limits.signup" {
				if got.Path != "auth.rate_limits.signup" {
					t.Fatalf("SourceMap path = %q, want %q (diag=%q)", got.Path, "auth.rate_limits.signup", diagPath)
				}
				return
			}
			if got.Path != diagPath {
				t.Fatalf("SourceMap path = %q, diagnostic Path = %q", got.Path, diagPath)
			}
		})
	}
}
