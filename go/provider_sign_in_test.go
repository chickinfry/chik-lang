package chiklang

import "testing"

func TestProviderSignInKeysSurviveBothDirections(t *testing.T) {
	for _, test := range []struct{ role, yaml, chik string }{
		{
			role: "auth",
			yaml: "auth:\n  methods: [\"google\"]\n  account_linking: \"manual\"\n",
			chik: "auth {\n  methods: [\"google\"]\n  account_linking: \"manual\"\n}\n",
		},
		{
			role: "clients",
			yaml: "clients:\n  web:\n    template: \"typescript\"\n    auth: {redirect_uris: [\"https://app.example.test/done\", \"myapp://auth/callback\"]}\n",
			chik: "clients {\n  web: { template: \"typescript\", auth: { redirect_uris: [\"https://app.example.test/done\", \"myapp://auth/callback\"] } }\n}\n",
		},
	} {
		t.Run(test.role, func(t *testing.T) {
			converted, diagnostics := Convert(test.role, []byte(test.yaml))
			if len(diagnostics) != 0 || converted != test.chik {
				t.Fatalf("Convert = %q, %+v\nwant %q", converted, diagnostics, test.chik)
			}
			file := Parse("chik/"+test.role+".chik", converted)
			if len(file.Diagnostics) != 0 {
				t.Fatalf("diagnostics: %+v", file.Diagnostics)
			}
			rendered, err := ToYAML(file)
			if err != nil || string(rendered) != test.yaml {
				t.Fatalf("ToYAML = %q, %v\nwant %q", rendered, err, test.yaml)
			}
		})
	}
}

func TestEditAddsAnAuthEntry(t *testing.T) {
	for _, test := range []struct{ name, source, want string }{
		{"several lines", "auth {\n  // Keep this note\n  methods: [\"google\"]\n}\n", "auth {\n  // Keep this note\n  methods: [\"google\"]\n  account_linking: \"manual\"\n}\n"},
		{"trailing note", "auth {\n  methods: [\"google\"] // Keep this note\n}\n", "auth {\n  methods: [\"google\"] // Keep this note\n  account_linking: \"manual\"\n}\n"},
		{"nested record last", "auth {\n  methods: [\"google\"]\n  email: {\n    verification: \"off\",\n  }\n}\n", "auth {\n  methods: [\"google\"]\n  email: {\n    verification: \"off\",\n  }\n  account_linking: \"manual\"\n}\n"},
	} {
		t.Run(test.name, func(t *testing.T) {
			result := Edit(Parse("chik/auth.chik", test.source), []Change{{Path: "auth.account_linking", Text: "account_linking: \"manual\""}})
			if len(result.Diagnostics) != 0 || result.Source != test.want {
				t.Fatalf("Edit = %q, %+v\nwant %q", result.Source, result.Diagnostics, test.want)
			}
		})
	}
}

func TestEditReplacesTheLastEntryInOneCall(t *testing.T) {
	linking := Change{Path: "auth.account_linking", Text: "account_linking: \"manual\""}
	for _, test := range []struct {
		name, source, want string
		changes            []Change
	}{
		{
			name:    "last entry",
			source:  "auth {\n  methods: [\"google\"]\n  session: { idle_timeout_seconds: 86400 }\n}\n",
			want:    "auth {\n  methods: [\"google\"]\n  account_linking: \"manual\"\n}\n",
			changes: []Change{{Path: "auth.session"}, linking},
		},
		{
			name:    "only entry",
			source:  "auth {\n  session: { idle_timeout_seconds: 86400 }\n}\n",
			want:    "auth {\n  account_linking: \"manual\"\n}\n",
			changes: []Change{{Path: "auth.session"}, linking},
		},
		{
			name:    "last entry on several lines",
			source:  "auth {\n  methods: [\"google\"]\n  email: {\n    verification: \"off\",\n  }\n}\n",
			want:    "auth {\n  methods: [\"google\"]\n  account_linking: \"manual\"\n}\n",
			changes: []Change{{Path: "auth.email"}, linking},
		},
		{
			name:    "two additions",
			source:  "auth {\n  methods: [\"google\"]\n  session: { idle_timeout_seconds: 86400 }\n}\n",
			want:    "auth {\n  methods: [\"google\"]\n  account_linking: \"manual\"\n  signup: \"open\"\n}\n",
			changes: []Change{{Path: "auth.session"}, linking, {Path: "auth.signup", Text: "signup: \"open\""}},
		},
		{
			name:    "block on one line",
			source:  "auth { methods: [\"google\"]; session: { idle_timeout_seconds: 86400 } }\n",
			want:    "auth { methods: [\"google\"]\n  account_linking: \"manual\" }\n",
			changes: []Change{{Path: "auth.session"}, linking},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			result := Edit(Parse("chik/auth.chik", test.source), test.changes)
			if len(result.Diagnostics) != 0 || result.Source != test.want {
				t.Fatalf("Edit = %q, %+v\nwant %q", result.Source, result.Diagnostics, test.want)
			}
		})
	}
}
