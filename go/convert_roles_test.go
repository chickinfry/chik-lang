package chiklang

import (
	"strings"
	"testing"
)

// TestConvertEveryRoleParses converts a realistic document per role and checks
// the result parses. A converter that emits something the language rejects is
// worse than one that refuses, because the failure surfaces later.
func TestConvertEveryRoleParses(t *testing.T) {
	cases := map[string]string{
		"schema": `database:
  profile: postgresql
  tables:
    posts:
      columns:
        id: {type: id, default: {kind: uuid}}
        title: {type: string}
      primary_key: [id]
      indexes:
        by_title: {columns: [title]}
`,
		"auth": `auth:
  methods: [email-password]
  origins: ["https://app.example.test"]
  signup: open
  browser_session: false
  session:
    idle_timeout_seconds: 2592000
`,
		"clients": `clients:
  web:
    template: typescript
    api: full
`,
		"streams": `streams:
  orders:
    table: order_events
    partition_by: [organization_id, event_date]
    retention_days: 90
    fields:
      order_id: {type: id}
      note: {type: string, nullable: true, optional: true}
      customer: {type: object, fields: {email: {type: string}}}
`,
		"analytics": `collection:
  events: true
  consent: required
events:
  order_paid:
    from: [server]
    fields:
      order_id: {type: id}
      plan: {type: string}
      note: {type: string, nullable: true, optional: true}
`,
		"surveys": `surveys:
  referral_score:
    locales: [en]
    show_after: order_paid
    share: 25
    once: true
    stop_after: 500
    questions:
      recommend:
        type: score
        question: {en: "How likely are you to recommend this product?"}
        labels: [{en: "Not likely"}, {en: "Very likely"}]
`,
	}
	// Legacy extensions are migrated into project.chik as capabilities.
	if _, diagnostics := Convert("extensions", []byte("extensions:\n  - id: control-plane\n")); len(diagnostics) == 0 {
		t.Fatal("Convert accepted the retired extensions role")
	}
	newFragment, diagnostics := ConvertExtensions([]byte("extensions:\n  - id: control-plane\n"))
	if len(diagnostics) != 0 || newFragment != "  capabilities: { control_plane: control-plane }\n" {
		t.Fatalf("ConvertExtensions(control-plane) = %q, %+v", newFragment, diagnostics)
	}
	for _, bad := range []struct{ name, yaml, want string }{
		{"old name", "extensions:\n  - id: platform/control-plane\n", `unknown capability "platform/control-plane"`},
		{"unknown slash id", "extensions:\n  - id: other/thing\n", `unknown capability "other/thing"`},
		{"spaces in id", "extensions:\n  - id: bad value\n", `unknown capability "bad value"`},
		{"missing id", "extensions:\n  - {}\n", `unknown capability ""`},
	} {
		t.Run("reject_"+bad.name, func(t *testing.T) {
			fragment, diagnostics := ConvertExtensions([]byte(bad.yaml))
			if fragment != "" || len(diagnostics) != 1 || diagnostics[0].Code != CodeConvertUnsupported || diagnostics[0].Message != bad.want {
				t.Fatalf("ConvertExtensions(%s) = %q, %+v, want empty and %q", bad.name, fragment, diagnostics, bad.want)
			}
		})
	}

	for role, source := range cases {
		t.Run(role, func(t *testing.T) {
			converted, diagnostics := Convert(role, []byte(source))
			if len(diagnostics) != 0 {
				t.Fatalf("refused: %+v", diagnostics)
			}
			file := Parse("chik/"+role+".chik", converted)
			if len(file.Diagnostics) != 0 {
				t.Fatalf("converted output does not parse: %+v\n%s", file.Diagnostics, converted)
			}
			if !strings.HasPrefix(converted, blockName(role)+" {") {
				t.Fatalf("unexpected opening: %s", converted)
			}
		})
	}
}

func blockName(role string) string {
	if role == "schema" {
		return "databases"
	}
	return role
}
