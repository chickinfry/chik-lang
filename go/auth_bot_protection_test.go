package chiklang

import "testing"

// TestAuthBotProtectionRendersToYAML covers auth.bot_protection matching the
// signup and browser_session siblings in both directions.
func TestAuthBotProtectionRendersToYAML(t *testing.T) {
	source := `auth {
  methods: ["email-password"]
  bot_protection: "custom"
  email: { verification: "off" }
}`

	file := Parse("chik/auth.chik", source)
	if len(file.Diagnostics) != 0 {
		t.Fatalf("diagnostics: %+v", file.Diagnostics)
	}
	rendered, err := ToYAML(file)
	if err != nil {
		t.Fatal(err)
	}
	want := `auth:
  methods: ["email-password"]
  bot_protection: "custom"
  email:
    verification: "off"
`
	if string(rendered) != want {
		t.Fatalf("rendered mismatch:\ngot:\n%s", rendered)
	}
	converted, diags := Convert("auth", rendered)
	if len(diags) != 0 {
		t.Fatalf("convert diagnostics: %+v", diags)
	}
	if converted == "" {
		t.Fatal("converted form is empty")
	}
}
