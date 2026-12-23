package lsp

import (
	"go/ast"
	"go/parser"
	"go/token"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	chiklang "github.com/chickinfry/chik-lang/go"
)

func TestContextualCompletion(t *testing.T) {
	mustEnum := func(key string) []string {
		t.Helper()
		values, ok := chiklang.EnumValues(key)
		if !ok {
			t.Fatalf("missing enum key %q", key)
		}
		return values
	}

	cases := []struct {
		name string
		text string // contains '|' marking the cursor
		want []string
	}{
		{
			name: "databases block offers only main",
			text: "databases {\n  |\n}\n",
			want: []string{"main"},
		},
		{
			name: "databases block typing main in incomplete file",
			text: "databases {\n  m|",
			want: []string{"main"},
		},
		{
			name: "database profile right after colon",
			text: "databases {\n  main {\n    profile:|\n  }\n}\n",
			want: mustEnum("databases.profile"),
		},
		{
			name: "database profile typing incomplete value",
			text: "databases {\n  main {\n    profile: post|",
			want: mustEnum("databases.profile"),
		},
		{
			name: "database column type",
			text: "databases {\n  main {\n    tables {\n      posts {\n        columns {\n          id: { type: |",
			want: mustEnum("databases.column.type"),
		},
		{
			name: "database references auth",
			text: "databases {\n  main {\n    tables {\n      posts {\n        columns {\n          author: { type: id, references: { auth: | } }\n        }\n      }\n    }\n  }\n}\n",
			want: mustEnum("databases.references.auth"),
		},
		{
			name: "database default kind",
			text: "databases {\n  main {\n    tables {\n      posts {\n        columns {\n          id: { type: id, default: { kind: | } }",
			want: mustEnum("databases.default.kind"),
		},
		{
			name: "project server right after colon",
			text: "project {\n  server:|",
			want: mustEnum("project.server"),
		},
		{
			name: "project server typing partial word",
			text: "project {\n  server: ty|",
			want: mustEnum("project.server"),
		},
		{
			name: "project clients inside empty array",
			text: "project {\n  clients: [|]",
			want: mustEnum("project.clients"),
		},
		{
			name: "project clients inside array after comma",
			text: "project {\n  clients: [go, |",
			want: mustEnum("project.clients"),
		},
		{
			name: "project clients multiline array",
			text: "project {\n  clients: [\n    go,\n    |\n  ]\n}",
			want: mustEnum("project.clients"),
		},
		{
			name: "project storage map value",
			text: "project {\n  storage: { assets: | }",
			want: mustEnum("project.storage"),
		},
		{
			name: "project kv map value",
			text: "project {\n  kv: { menu: |",
			want: mustEnum("project.kv"),
		},
		{
			name: "project vault scalar",
			text: "project {\n  vault: |",
			want: mustEnum("project.vault"),
		},
		{
			name: "project vault map",
			text: "project {\n  vault: { primary: |",
			want: mustEnum("project.vault"),
		},
		{
			name: "project realtime",
			text: "project {\n  realtime: |",
			want: mustEnum("project.realtime"),
		},
		{
			name: "clients template",
			text: "clients {\n  web: { template: |, api: full }\n}",
			want: mustEnum("clients.template"),
		},
		{
			name: "clients api",
			text: "clients {\n  web: { template: web-typescript, api: |",
			want: mustEnum("clients.api"),
		},
		{
			name: "auth methods inside array typing hyphenated value",
			text: "auth {\n  methods: [email-p|",
			want: mustEnum("auth.methods"),
		},
		{
			name: "auth methods after comma",
			text: "auth {\n  methods: [email-password, |]",
			want: mustEnum("auth.methods"),
		},
		{
			name: "auth account_linking",
			text: "auth {\n  account_linking: |",
			want: mustEnum("auth.account_linking"),
		},
		{
			name: "auth signup typing hyphenated value",
			text: "auth {\n  signup: inv|",
			want: mustEnum("auth.signup"),
		},
		{
			name: "auth email verification",
			text: "auth {\n  email: { verification: |",
			want: mustEnum("auth.email.verification"),
		},
		{
			name: "auth email transport",
			text: "auth {\n  email: { verification: required, transport: |",
			want: mustEnum("auth.email.transport"),
		},
		{
			name: "auth rate_limits signup scalar",
			text: "auth {\n  rate_limits: { signup: |",
			want: mustEnum("auth.rate_limits.signup"),
		},
		{
			name: "auth rate_limits signup signal",
			text: "auth {\n  rate_limits: { signup: { signal: |",
			want: mustEnum("auth.rate_limits.signup.signal"),
		},
		{
			name: "analytics collection consent",
			text: "analytics {\n  collection {\n    consent: |",
			want: mustEnum("analytics.collection.consent"),
		},
		{
			name: "survey question type",
			text: "surveys {\n  s {\n    questions {\n      q {\n        type: |",
			want: mustEnum("surveys.question.type"),
		},
		{
			name: "job schedule preset",
			text: "jobs {\n  daily {\n    schedule: { preset: |",
			want: mustEnum("jobs.schedule.preset"),
		},
		{
			name: "inside string returns nothing",
			text: "project {\n  server: \"type|script\"\n}",
			want: []string{},
		},
		{
			name: "inside string in array returns nothing",
			text: "auth {\n  methods: [\"email-|\"]",
			want: []string{},
		},
		{
			name: "inside line comment returns nothing",
			text: "project {\n  // server: |\n}",
			want: []string{},
		},
		{
			name: "inside block comment returns nothing",
			text: "project {\n  /* server: | */\n}",
			want: []string{},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			offset := strings.IndexByte(tc.text, '|')
			if offset < 0 {
				t.Fatalf("test fixture missing cursor '|': %q", tc.text)
			}
			source := tc.text[:offset] + tc.text[offset+1:]
			uri := "file:///project/chik/test.chik"
			doc := newDocument(uri, 1, source)
			s := &server{documents: map[string]*document{uri: doc}}

			// Convert byte offset to 1-based line and rune column.
			line, col := 1, 1
			for _, r := range source[:offset] {
				if r == '\n' {
					line++
					col = 1
				} else {
					col++
				}
			}
			items := s.completionItems(doc, doc.position(line, col))
			got := make([]string, 0, len(items))
			for _, item := range items {
				got = append(got, item.Label)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("completion = %v, want %v", got, tc.want)
			}
		})
	}

	t.Run("project server completion excludes hidden csharp", func(t *testing.T) {
		source := "project {\n  server: \n}\n"
		uri := "file:///project/chik/project.chik"
		doc := newDocument(uri, 1, source)
		s := &server{documents: map[string]*document{uri: doc}}
		items := s.completionItems(doc, doc.position(2, 11))
		for _, item := range items {
			if item.Label == "csharp" {
				t.Fatalf("csharp must not appear in project.server completions: %+v", items)
			}
		}
	})

	t.Run("project capabilities completion excludes hidden control-plane", func(t *testing.T) {
		source := "project {\n  capabilities: { cap:  }\n}\n"
		uri := "file:///project/chik/project.chik"
		doc := newDocument(uri, 1, source)
		s := &server{documents: map[string]*document{uri: doc}}
		items := s.completionItems(doc, doc.position(2, 24))
		for _, item := range items {
			if item.Label == "control-plane" || item.Label == "platform/control-plane" {
				t.Fatalf("control-plane must not appear in capabilities completions: %+v", items)
			}
		}
	})

	t.Run("review regression cases", func(t *testing.T) {
		cases := []struct {
			name string
			text string
			want []string // nil means completionGeneral (not exact/empty)
		}{
			{"newline after server colon", "project {\n  server:\n    |\n}\n", mustEnum("project.server")},
			{"newline after record colon", "auth {\n  email:\n  {\n    verification: |\n  }\n}\n", mustEnum("auth.email.verification")},
			{"newline before array", "project {\n  clients:\n    [|]\n}\n", mustEnum("project.clients")},
			{"newline after profile colon", "databases {\n  main {\n    profile:\n      |\n  }\n}\n", mustEnum("databases.profile")},
			{"comment after colon then newline", "project {\n  server: // comment\n    |\n}\n", mustEnum("project.server")},
			{"unclosed bracket recovers next key auth", "auth {\n  methods: [email-password\n  signup: |\n}\n", mustEnum("auth.signup")},
			{"unclosed bracket recovers next key project", "project {\n  clients: [go\n  server: |\n}\n", mustEnum("project.server")},
			{"extra closing bracket does not pop outer block", "auth {\n  methods: [email-password]]\n  signup: |\n}\n", mustEnum("auth.signup")},
			{"backslash newline ends broken string", "project {\n  name: \"foo\\\n  server: |\n}\n", mustEnum("project.server")},
			{"completed record suppresses value completion vault", "project {\n  vault: { primary: chickinfry } |\n}\n", nil},
			{"completed record suppresses value completion rate_limits", "auth {\n  rate_limits: { signup: { signal: email, max: 5 } | }\n}\n", nil},
			{"completed scalar suppresses value completion server", "project {\n  server: typescript |\n}\n", nil},
			{"databases with existing main does not suggest duplicate main", "databases {\n  main {\n    profile: postgresql\n  }\n  |\n}\n", []string{}},
			{"cursor inside existing server value", "project {\n  server: ty|pescript\n}\n", mustEnum("project.server")},
			{"cursor inside existing profile value", "databases {\n  main {\n    profile: post|gresql\n  }\n}\n", mustEnum("databases.profile")},
			{"cursor inside existing hyphenated signup value", "auth {\n  signup: invite-o|nly\n}\n", mustEnum("auth.signup")},
			{"cursor inside hyphenated value before hyphen", "auth {\n  signup: invite|-only\n}\n", mustEnum("auth.signup")},
			{"cursor inside hyphenated value after hyphen", "auth {\n  signup: invite-|only\n}\n", mustEnum("auth.signup")},
			{"cursor at EOF of unterminated block comment", "project {\n  server: /* typing comment|", []string{}},
			{"cursor inside nested outer block comment", "project {\n  server: /* outer | /* inner */\n}", []string{}},
			{"cursor before invalid escape in string", "project {\n  server: \"type|script\\q\"\n}\n", []string{}},
			{"cursor before invalid escape in unicode string", "project {\n  server: \"\ud55c|\uae00\\q\"\n}\n", []string{}},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				offset := strings.IndexByte(tc.text, '|')
				if offset < 0 {
					t.Fatalf("missing cursor in %q", tc.text)
				}
				source := tc.text[:offset] + tc.text[offset+1:]
				ctx := cursorCompletion(source, offset)
				if tc.want == nil {
					if ctx.kind != completionGeneral {
						t.Fatalf("got kind=%d items=%+v, want completionGeneral", ctx.kind, ctx.items)
					}
					return
				}
				if len(tc.want) == 0 {
					if ctx.kind != completionNone {
						t.Fatalf("got kind=%d items=%+v, want completionNone", ctx.kind, ctx.items)
					}
					return
				}
				got := make([]string, 0, len(ctx.items))
				for _, item := range ctx.items {
					got = append(got, item.Label)
				}
				if ctx.kind != completionExact || !reflect.DeepEqual(got, tc.want) {
					t.Fatalf("got kind=%d items=%v, want exact %v", ctx.kind, got, tc.want)
				}
			})
		}
	})

	t.Run("completion agrees with checker enum path at every probe site", func(t *testing.T) {
		// Insert a bogus value probe at '|' and confirm the checker's CHK0303
		// diagnostic path matches the enum key completion offers at '|'.
		cases := []struct {
			path    string
			text    string
			wantKey string
		}{
			{"chik/project.chik", "project {\n  server: |\n}\n", "project.server"},
			{"chik/project.chik", "project {\n  server:\n    |\n}\n", "project.server"},
			{"chik/project.chik", "project {\n  clients: [|]\n}\n", "project.clients"},
			{"chik/project.chik", "project {\n  clients:\n    [|]\n}\n", "project.clients"},
			{"chik/project.chik", "project {\n  storage: { assets: | }\n}\n", "project.storage"},
			{"chik/project.chik", "project {\n  kv: { menu: | }\n}\n", "project.kv"},
			{"chik/project.chik", "project {\n  vault: |\n}\n", "project.vault"},
			{"chik/project.chik", "project {\n  realtime: |\n}\n", "project.realtime"},
			{"chik/schema.chik", "databases {\n  main {\n    profile: |\n  }\n}\n", "databases.profile"},
			{"chik/schema.chik", "databases {\n  main {\n    tables {\n      t {\n        columns { id: { type: | } }\n      }\n    }\n  }\n}\n", "databases.column.type"},
			{"chik/schema.chik", "databases {\n  main {\n    tables {\n      t {\n        columns { id: { type: id, default: { kind: | } } }\n      }\n    }\n  }\n}\n", "databases.default.kind"},
			{"chik/schema.chik", "databases {\n  main {\n    tables {\n      t {\n        columns { author: { type: id, references: { auth: | } } }\n      }\n    }\n  }\n}\n", "databases.references.auth"},
			{"chik/clients.chik", "clients {\n  web: { template: | }\n}\n", "clients.template"},
			{"chik/clients.chik", "clients {\n  web: { template: typescript, api: | }\n}\n", "clients.api"},
			{"chik/auth.chik", "auth {\n  methods: [|]\n}\n", "auth.methods"},
			{"chik/auth.chik", "auth {\n  methods: [email-password\n  signup: |\n}\n", "auth.signup"},
			{"chik/auth.chik", "auth {\n  email:\n  {\n    verification: |\n  }\n}\n", "auth.email.verification"},
			{"chik/auth.chik", "auth {\n  email: { transport: | }\n}\n", "auth.email.transport"},
			{"chik/auth.chik", "auth {\n  rate_limits: { signup: | }\n}\n", "auth.rate_limits.signup"},
			{"chik/auth.chik", "auth {\n  rate_limits: { signup: { signal: | } }\n}\n", "auth.rate_limits.signup.signal"},
			{"chik/analytics.chik", "analytics {\n  collection {\n    consent: |\n  }\n}\n", "analytics.collection.consent"},
			{"chik/surveys.chik", "surveys {\n  s {\n    locales: [\"en\"]\n    questions {\n      q {\n        type: |\n        question: { en: \"Q\" }\n      }\n    }\n  }\n}\n", "surveys.question.type"},
			{"chik/jobs.chik", "jobs {\n  j {\n    operation: \"a.b\"\n    schedule: { preset: | }\n  }\n}\n", "jobs.schedule.preset"},
		}
		for _, tc := range cases {
			t.Run(tc.wantKey+"_"+tc.path, func(t *testing.T) {
				offset := strings.IndexByte(tc.text, '|')
				source := tc.text[:offset] + tc.text[offset+1:]
				ctx := cursorCompletion(source, offset)
				if ctx.kind != completionExact || len(ctx.items) == 0 || ctx.items[0].Detail != tc.wantKey {
					t.Fatalf("completion = kind:%d items:%+v, want key %q", ctx.kind, ctx.items, tc.wantKey)
				}
				probed := tc.text[:offset] + "bogus_probe_value" + tc.text[offset+1:]
				file := chiklang.Parse(tc.path, probed)
				found := false
				for _, d := range file.Diagnostics {
					if d.Code == chiklang.CodeInvalidModifier && strings.Contains(d.Message, "bogus_probe_value") {
						found = true
						break
					}
				}
				if !found {
					t.Fatalf("checker did not reject bogus probe with CHK0303 for %s: %+v", tc.wantKey, file.Diagnostics)
				}
			})
		}
	})
}

func TestEveryPublishedEnumKeyHasCompletionSite(t *testing.T) {
	fset := token.NewFileSet()
	astFile, err := parser.ParseFile(fset, "../enums.go", nil, 0)
	if err != nil {
		t.Fatalf("parse ../enums.go: %v", err)
	}
	var keys []string
	for _, decl := range astFile.Decls {
		gen, ok := decl.(*ast.GenDecl)
		if !ok {
			continue
		}
		for _, spec := range gen.Specs {
			vs, ok := spec.(*ast.ValueSpec)
			if !ok || len(vs.Names) == 0 || vs.Names[0].Name != "enumValues" || len(vs.Values) == 0 {
				continue
			}
			comp, ok := vs.Values[0].(*ast.CompositeLit)
			if !ok {
				continue
			}
			for _, elt := range comp.Elts {
				kv, ok := elt.(*ast.KeyValueExpr)
				if !ok {
					continue
				}
				lit, ok := kv.Key.(*ast.BasicLit)
				if !ok || lit.Kind != token.STRING {
					continue
				}
				key, err := strconv.Unquote(lit.Value)
				if err != nil {
					t.Fatalf("unquote key %s: %v", lit.Value, err)
				}
				keys = append(keys, key)
			}
		}
	}
	if len(keys) == 0 {
		t.Fatal("found no keys in enumValues in ../enums.go")
	}

	sites := map[string]string{
		"project.server":                 "project {\n  server: |\n}\n",
		"project.clients":                "project {\n  clients: [|]\n}\n",
		"project.storage":                "project {\n  storage: { assets: | }\n}\n",
		"project.kv":                     "project {\n  kv: { menu: | }\n}\n",
		"project.vault":                  "project {\n  vault: |\n}\n",
		"project.realtime":               "project {\n  realtime: |\n}\n",
		"databases.profile":              "databases {\n  main {\n    profile: |\n  }\n}\n",
		"databases.column.type":          "databases {\n  main {\n    tables {\n      t {\n        columns { id: { type: | } }\n      }\n    }\n  }\n}\n",
		"databases.default.kind":         "databases {\n  main {\n    tables {\n      t {\n        columns { id: { type: id, default: { kind: | } } }\n      }\n    }\n  }\n}\n",
		"databases.references.auth":      "databases {\n  main {\n    tables {\n      t {\n        columns { author: { type: id, references: { auth: | } } }\n      }\n    }\n  }\n}\n",
		"clients.template":               "clients {\n  web: { template: | }\n}\n",
		"clients.api":                    "clients {\n  web: { template: typescript, api: | }\n}\n",
		"auth.methods":                   "auth {\n  methods: [|]\n}\n",
		"auth.account_linking":           "auth {\n  account_linking: |\n}\n",
		"auth.signup":                    "auth {\n  signup: |\n}\n",
		"auth.email.verification":        "auth {\n  email: { verification: | }\n}\n",
		"auth.email.transport":           "auth {\n  email: { transport: | }\n}\n",
		"auth.rate_limits.signup":        "auth {\n  rate_limits: { signup: | }\n}\n",
		"auth.rate_limits.signup.signal": "auth {\n  rate_limits: { signup: { signal: | } }\n}\n",
		"analytics.collection.consent":   "analytics {\n  collection {\n    consent: |\n  }\n}\n",
		"surveys.question.type":          "surveys {\n  s {\n    questions {\n      q {\n        type: |\n      }\n    }\n  }\n}\n",
		"jobs.schedule.preset":           "jobs {\n  j {\n    schedule: { preset: | }\n  }\n}\n",
	}

	slices.Sort(keys)
	for _, key := range keys {
		text, ok := sites[key]
		if !ok {
			t.Errorf("enum key %q from go/enums.go has no completion site test", key)
			continue
		}
		offset := strings.IndexByte(text, '|')
		source := text[:offset] + text[offset+1:]
		ctx := cursorCompletion(source, offset)
		want, _ := chiklang.EnumValues(key)
		got := make([]string, 0, len(ctx.items))
		for _, item := range ctx.items {
			got = append(got, item.Label)
		}
		if ctx.kind != completionExact || !reflect.DeepEqual(got, want) {
			t.Errorf("key %q: got kind=%d items=%v, want exact %v", key, ctx.kind, got, want)
		}
	}
	for key := range sites {
		if _, ok := chiklang.EnumValues(key); !ok {
			t.Errorf("site map contains unknown or hidden enum key %q", key)
		}
	}
}

type sweepSpan struct {
	start int
	end   int
	key   string
}

// parseSweepDoc strips «key:value» markers and records inclusive byte ranges
// [start, end] covering the value token (directly before, inside, and at its
// end). Empty value «key:» marks the exact cursor offset.
func parseSweepDoc(marked string) (string, []sweepSpan) {
	var out strings.Builder
	var spans []sweepSpan
	i := 0
	for i < len(marked) {
		openIdx := strings.Index(marked[i:], "«")
		if openIdx < 0 {
			out.WriteString(marked[i:])
			break
		}
		out.WriteString(marked[i : i+openIdx])
		i += openIdx + len("«")
		closeIdx := strings.Index(marked[i:], "»")
		if closeIdx < 0 {
			panic("unclosed « in sweep doc")
		}
		body := marked[i : i+closeIdx]
		i += closeIdx + len("»")
		colon := strings.IndexByte(body, ':')
		if colon < 0 {
			panic("missing ':' in sweep marker " + body)
		}
		key := body[:colon]
		val := body[colon+1:]
		start := out.Len()
		out.WriteString(val)
		end := out.Len()
		spans = append(spans, sweepSpan{start: start, end: end, key: key})
	}
	return out.String(), spans
}

func sweepExpectation(spans []sweepSpan, offset int) string {
	for _, sp := range spans {
		if sp.start <= offset && offset <= sp.end {
			return sp.key
		}
	}
	return ""
}

func TestCompletionSweepAllOffsets(t *testing.T) {
	docs := []struct {
		name   string
		path   string
		marked string
		// allowGeneralOutside allows non-enum positions to stay general;
		// strictEnumCheck enforces exact matches inside marked spans and
		// forbids exact enum lists outside them.
	}{
		{
			name: "valid_project_lf",
			path: "chik/project.chik",
			marked: "project {\n" +
				"  name: \"demo\" // server: ignored\n" +
				"  server: «project.server:typescript»\n" +
				"  /* clients: [go] */\n" +
				"  clients: [«project.clients:go», «project.clients:typescript»]\n" +
				"  storage: { assets: «project.storage:s3» }\n" +
				"  kv: { menu: «project.kv:results» }\n" +
				"  vault: «project.vault:»{ primary: «project.vault:chickinfry» }\n" +
				"  realtime: «project.realtime:chickinfry»\n" +
				"}\n",
		},
		{
			name: "valid_databases_lf",
			path: "chik/schema.chik",
			marked: "databases {\n" +
				"  «__db_main__:main» {\n" +
				"    profile: «databases.profile:postgresql»\n" +
				"    tables {\n" +
				"      posts {\n" +
				"        columns {\n" +
				"          id: { type: «databases.column.type:id», primary_key: true, default: { kind: «databases.default.kind:uuid» } }\n" +
				"          author: { type: «databases.column.type:id», references: { auth: «databases.references.auth:user» } }\n" +
				"        }\n" +
				"      }\n" +
				"    }\n" +
				"  }\n" +
				"}\n",
		},
		{
			name: "valid_auth_crlf",
			path: "chik/auth.chik",
			marked: "auth {\r\n" +
				"  methods: [«auth.methods:email-password», «auth.methods:google»]\r\n" +
				"  account_linking: «auth.account_linking:automatic»\r\n" +
				"  signup: «auth.signup:invite-only»\r\n" +
				"  email:\r\n" +
				"  {\r\n" +
				"    verification: «auth.email.verification:required»\r\n" +
				"    transport: «auth.email.transport:platform»\r\n" +
				"  }\r\n" +
				"  rate_limits: { signup: «auth.rate_limits.signup:»{ signal: «auth.rate_limits.signup.signal:email», max: 5 } }\r\n" +
				"}\r\n",
		},
		{
			name: "valid_analytics_surveys_jobs_comments_unicode",
			path: "chik/extra.chik",
			marked: "analytics {\n" +
				"  // \ud55c\uae00 \uc8fc\uc11d consent: required\n" +
				"  collection {\n" +
				"    consent: «analytics.collection.consent:granted»\n" +
				"  }\n" +
				"}\n" +
				"surveys {\n" +
				"  s {\n" +
				"    /* \ube14\ub85d \uc8fc\uc11d type: score */\n" +
				"    questions {\n" +
				"      q {\n" +
				"        type: «surveys.question.type:choice»\n" +
				"        question: { en: \"\ud55c\uae00 😀 type: score\" }\n" +
				"      }\n" +
				"    }\n" +
				"  }\n" +
				"}\n" +
				"jobs {\n" +
				"  j {\n" +
				"    operation: \"a.b\"\n" +
				"    schedule: { preset: «jobs.schedule.preset:hourly» }\n" +
				"  }\n" +
				"}\n",
		},
		{
			name: "unclosed_list_and_invalid_escapes",
			path: "chik/broken.chik",
			marked: "auth {\n" +
				"  methods: [«auth.methods:email-password»\n" +
				"  signup: «auth.signup:invite-only»\n" +
				"  bad: \"\ud55c\uae00\\q\"\n" +
				"  eol: \"foo\\\n" +
				"  account_linking: «auth.account_linking:manual»\n" +
				"}\n",
		},
		{
			name: "unclosed_block_comment_eof",
			path: "chik/comment.chik",
			marked: "project {\n" +
				"  server: «project.server:typescript»\n" +
				"  name: /* unclosed comment \ud55c\uae00",
		},
		{
			name: "nested_block_comment",
			path: "chik/nested.chik",
			marked: "project {\n" +
				"  server: «project.server:»/* outer /* inner */«project.server:»\n" +
				"  realtime: «project.realtime:chickinfry»\n" +
				"}\n",
		},
		{
			name: "unclosed_string_crlf",
			path: "chik/str_crlf.chik",
			marked: "project {\r\n" +
				"  name: \"foo\\\r\n" +
				"  server: «project.server:go»\r\n" +
				"  clients: [«project.clients:rust»]\r\n" +
				"}\r\n",
		},
	}

	// Collect rune-boundary offsets including len(source).
	runeOffsets := func(src string) []int {
		offsets := make([]int, 0, len(src)+1)
		for i := range src {
			offsets = append(offsets, i)
		}
		return append(offsets, len(src))
	}

	// Independent lexical oracle from chiklang.Parse output: returns true if
	// offset is strictly inside a comment or string (including broken ones).
	isHiddenByLexer := func(src string, file *chiklang.File, offset int) bool {
		for _, tr := range file.Trivia {
			if tr.Kind != chiklang.Comment {
				continue
			}
			if tr.Block {
				if tr.Start < offset && offset < tr.End {
					return true
				}
			} else if tr.Start < offset && offset <= tr.End {
				return true
			}
		}
		for _, tok := range file.Tokens {
			if tok.Kind == chiklang.EOF || tok.Start >= offset {
				break
			}
			if tok.Kind == chiklang.String && tok.Start < offset && offset < tok.End {
				return true
			}
		}
		for i, d := range file.Diagnostics {
			start := posOffset(src, d.Range.Start)
			end := posOffset(src, d.Range.End)
			switch d.Code {
			case chiklang.CodeUnterminatedString, chiklang.CodeUnterminatedComment:
				if start < offset && offset <= end {
					return true
				}
			case chiklang.CodeInvalidEscape:
				gapStart := oraclePrevLexedEnd(src, file, start, i)
				if idx := strings.IndexByte(src[gapStart:start], '"'); idx >= 0 {
					strStart := gapStart + idx
					endsWithNewline := end > 0 && end <= len(src) && src[end-len("\n")] == '\n'
					if strStart < offset && (offset < end || (offset == end && !endsWithNewline)) {
						return true
					}
				}
			case chiklang.CodeNestedComment:
				gapStart := oraclePrevLexedEnd(src, file, start, i)
				if idx := strings.Index(src[gapStart:start], "/*"); idx >= 0 {
					outerStart := gapStart + idx
					if outerStart < offset && offset <= start {
						return true
					}
				}
			}
		}
		return false
	}

	for _, doc := range docs {
		t.Run(doc.name, func(t *testing.T) {
			source, spans := parseSweepDoc(doc.marked)
			file := chiklang.Parse(doc.path, source)

			for _, offset := range runeOffsets(source) {
				ctx := cursorCompletion(source, offset)
				hidden := isHiddenByLexer(source, file, offset)
				wantKey := sweepExpectation(spans, offset)

				if hidden {
					if ctx.kind != completionNone {
						t.Errorf("offset %d (after %q | before %q): inside comment/string, got kind=%d items=%+v, want completionNone",
							offset, tailSnippet(source[:offset]), headSnippet(source[offset:]), ctx.kind, ctx.items)
					}
					continue
				}

				if wantKey == "__db_main__" {
					if ctx.kind != completionExact || len(ctx.items) != 1 || ctx.items[0].Label != "main" {
						t.Errorf("offset %d (after %q | before %q): expected main completion, got kind=%d items=%+v",
							offset, tailSnippet(source[:offset]), headSnippet(source[offset:]), ctx.kind, ctx.items)
					}
					continue
				}

				if wantKey != "" {
					wantVals, ok := chiklang.EnumValues(wantKey)
					if !ok {
						t.Fatalf("bad marker key %q", wantKey)
					}
					got := make([]string, 0, len(ctx.items))
					for _, item := range ctx.items {
						got = append(got, item.Label)
					}
					if ctx.kind != completionExact || !reflect.DeepEqual(got, wantVals) {
						t.Errorf("offset %d (after %q | before %q): want enum %s %v, got kind=%d items=%v",
							offset, tailSnippet(source[:offset]), headSnippet(source[offset:]), wantKey, wantVals, ctx.kind, got)
					}
					continue
				}

				// Outside any marked enum value (and outside comment/string):
				// completion must not offer a specific enum list unless it's
				// directly after ':' or ',' in a value slot (which our test
				// fixtures place right at a space/bracket edge only when inside
				// the marked span or at the preceding whitespace).
				if ctx.kind == completionExact {
					// Whitespace right before a marked span is still the value slot.
					inLeadingSpace := false
					for _, sp := range spans {
						if offset < sp.start && strings.Trim(source[offset:sp.start], " \t\r\n") == "" {
							// Confirm the span's key matches what completion returned.
							if len(ctx.items) > 0 && ctx.items[0].Detail == sp.key {
								inLeadingSpace = true
								break
							}
							if sp.key == "__db_main__" && len(ctx.items) == 1 && ctx.items[0].Label == "main" {
								inLeadingSpace = true
								break
							}
						}
					}
					if inLeadingSpace {
						continue
					}
					// Inside `databases { ... }` before `main {` opens.
					if doc.name == "valid_databases_lf" && len(ctx.items) == 1 && ctx.items[0].Label == "main" {
						continue
					}
					// Wait: right after `:` or `,` or `[` with optional trailing whitespace before a non-enum token isn't in these docs; flag any unexpected exact list.
					t.Errorf("offset %d (after %q | before %q): unexpected exact completion outside enum value: %+v",
						offset, tailSnippet(source[:offset]), headSnippet(source[offset:]), ctx.items)
				}
			}
		})
	}
}

func tailSnippet(s string) string {
	if len(s) > 16 {
		return s[len(s)-16:]
	}
	return s
}

func headSnippet(s string) string {
	if len(s) > 16 {
		return s[:16]
	}
	return s
}

func oraclePrevLexedEnd(src string, file *chiklang.File, limit, skipDiag int) int {
	best := 0
	for _, tok := range file.Tokens {
		if tok.Kind == chiklang.EOF || tok.End > limit {
			continue
		}
		if tok.End > best {
			best = tok.End
		}
	}
	for _, tr := range file.Trivia {
		if tr.End > limit {
			continue
		}
		if tr.End > best {
			best = tr.End
		}
	}
	for i, d := range file.Diagnostics {
		if i == skipDiag {
			continue
		}
		end := posOffset(src, d.Range.End)
		if end <= limit && end > best {
			best = end
		}
	}
	return best
}
