package chiklang

import "testing"

// TestAuthMfaRendersToYAML covers auth.mfa matching the browser_session sibling.
func TestAuthMfaRendersToYAML(t *testing.T) {
	source := `auth {
  methods: ["email-password"]
  browser_session: false
  mfa: true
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
  browser_session: false
  mfa: true
  email:
    verification: "off"
`

	if string(rendered) != want {
		t.Fatalf("rendered mismatch")
	}
	converted, diags := Convert("auth", rendered)
	if len(diags) != 0 {
		t.Fatalf("convert diagnostics: %+v", diags)
	}
	if converted == "" {
		t.Fatal("converted form is empty")
	}
}
