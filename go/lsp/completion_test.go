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
}
