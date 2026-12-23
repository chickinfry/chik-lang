package lsp

import (
	"reflect"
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
