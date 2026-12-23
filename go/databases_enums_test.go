package chiklang

import (
	"strings"
	"testing"
)

func TestDatabasesValidation(t *testing.T) {
	t.Run("no databases block is allowed", func(t *testing.T) {
		file := Parse("chik/project.chik", "project {\n  name: \"demo\"\n}\n")
		if len(file.Diagnostics) != 0 {
			t.Fatalf("unexpected diagnostics: %+v", file.Diagnostics)
		}
	})

	t.Run("databases main is allowed and renders database YAML", func(t *testing.T) {
		src := "databases {\n  main {\n    profile: postgresql\n    tables {\n      notes {\n        columns {\n          id: { type: id, primary_key: true }\n        }\n      }\n    }\n  }\n}\n"
		file := Parse("chik/schema.chik", src)
		if len(file.Diagnostics) != 0 {
			t.Fatalf("unexpected diagnostics: %+v", file.Diagnostics)
		}
		yamlBytes, err := ToYAML(file)
		if err != nil {
			t.Fatalf("ToYAML failed: %v", err)
		}
		got := string(yamlBytes)
		if !strings.HasPrefix(got, "database:\n") {
			t.Fatalf("expected legacy database: YAML shape, got:\n%s", got)
		}
	})

	t.Run("empty databases rejects missing main", func(t *testing.T) {
		file := Parse("chik/schema.chik", "databases {}\n")
		if len(file.Diagnostics) != 1 || file.Diagnostics[0].Code != CodeExpectedName ||
			file.Diagnostics[0].Path != "databases" || file.Diagnostics[0].Range.Start.Line != 1 ||
			!strings.Contains(file.Diagnostics[0].Message, "main") {
			t.Fatalf("diagnostics = %+v", file.Diagnostics)
		}
	})

	t.Run("extra database beside main is rejected with line", func(t *testing.T) {
		src := "databases {\n  main {\n    profile: postgresql\n  }\n  analytics {\n    profile: postgresql\n  }\n}\n"
		file := Parse("chik/schema.chik", src)
		if len(file.Diagnostics) != 1 || file.Diagnostics[0].Code != CodeOutsideBeta ||
			file.Diagnostics[0].Path != "databases.analytics" || file.Diagnostics[0].Range.Start.Line != 5 ||
			!strings.Contains(file.Diagnostics[0].Message, "only one database (main)") {
			t.Fatalf("diagnostics = %+v", file.Diagnostics)
		}
	})

	t.Run("only non-main database reports extra and missing main", func(t *testing.T) {
		src := "databases {\n  analytics {\n    profile: postgresql\n  }\n}\n"
		file := Parse("chik/schema.chik", src)
		if findDiagnostic(file, CodeOutsideBeta) == nil || findDiagnostic(file, CodeExpectedName) == nil {
			t.Fatalf("expected both extra-database and missing-main errors, got %+v", file.Diagnostics)
		}
	})

	t.Run("duplicate main is rejected", func(t *testing.T) {
		src := "databases {\n  main {\n    profile: postgresql\n  }\n  main {\n    profile: postgresql\n  }\n}\n"
		file := Parse("chik/schema.chik", src)
		if len(file.Diagnostics) != 1 || file.Diagnostics[0].Code != CodeDuplicateName ||
			file.Diagnostics[0].Path != "databases.main" || file.Diagnostics[0].Range.Start.Line != 5 {
			t.Fatalf("diagnostics = %+v", file.Diagnostics)
		}
	})

	t.Run("old database block is rejected with replacement hint", func(t *testing.T) {
		src := "database {\n  profile: postgresql\n}\n"
		file := Parse("chik/schema.chik", src)
		if len(file.Diagnostics) != 1 || file.Diagnostics[0].Code != CodeExpectedName ||
			file.Diagnostics[0].Path != "database" ||
			!strings.Contains(file.Diagnostics[0].Message, "databases { main { ... } }") {
			t.Fatalf("diagnostics = %+v", file.Diagnostics)
		}
	})
}

func TestQuotedAndUnknownEnums(t *testing.T) {
	cases := []struct {
		name, path, src, wantSubstr string
	}{
		{"project server quoted", "chik/project.chik", "project {\n  server: \"typescript\"\n}\n", "write typescript instead of \"typescript\""},
		{"project clients quoted", "chik/project.chik", "project {\n  clients: [\"go\", typescript]\n}\n", "write go instead of \"go\""},
		{"project storage quoted", "chik/project.chik", "project {\n  storage: { assets: \"s3\" }\n}\n", "write s3 instead of \"s3\""},
		{"project kv quoted", "chik/project.chik", "project {\n  kv: { menu: \"results\" }\n}\n", "write results instead of \"results\""},
		{"project vault quoted", "chik/project.chik", "project {\n  vault: \"chickinfry\"\n}\n", "write chickinfry instead of \"chickinfry\""},
		{"project vault map quoted", "chik/project.chik", "project {\n  vault: { primary: \"chickinfry\" }\n}\n", "write chickinfry instead of \"chickinfry\""},
		{"project realtime quoted", "chik/project.chik", "project {\n  realtime: \"chickinfry\"\n}\n", "write chickinfry instead of \"chickinfry\""},
		{"schema profile quoted", "chik/schema.chik", "databases {\n  main {\n    profile: \"postgresql\"\n  }\n}\n", "write postgresql instead of \"postgresql\""},
		{"schema profile unknown", "chik/schema.chik", "databases {\n  main {\n    profile: mysql\n  }\n}\n", `unknown profile "mysql"; expected one of: postgresql`},
		{"schema profile unknown quoted", "chik/schema.chik", "databases {\n  main {\n    profile: \"mysql\"\n  }\n}\n", `unknown profile "mysql"; expected one of, without quotes: postgresql`},
		{"project server csharp quoted", "chik/project.chik", "project {\n  server: \"csharp\"\n}\n", `write csharp instead of "csharp"`},
		{"clients template quoted", "chik/clients.chik", "clients {\n  web: { template: \"web-typescript\", api: full }\n}\n", "write web-typescript instead of \"web-typescript\""},
		{"clients api quoted", "chik/clients.chik", "clients {\n  web: { template: typescript, api: \"none\" }\n}\n", "write none instead of \"none\""},
		{"auth methods quoted", "chik/auth.chik", "auth {\n  methods: [\"email-password\"]\n}\n", "write email-password instead of \"email-password\""},
		{"auth account_linking quoted", "chik/auth.chik", "auth {\n  account_linking: \"manual\"\n}\n", "write manual instead of \"manual\""},
		{"auth signup quoted", "chik/auth.chik", "auth {\n  signup: \"invite-only\"\n}\n", "write invite-only instead of \"invite-only\""},
		{"auth email verification quoted", "chik/auth.chik", "auth {\n  email: { verification: \"off\" }\n}\n", "write off instead of \"off\""},
		{"auth email transport quoted", "chik/auth.chik", "auth {\n  email: { transport: \"custom\" }\n}\n", "write custom instead of \"custom\""},
		{"auth rate_limits off quoted", "chik/auth.chik", "auth {\n  rate_limits: { signup: \"off\" }\n}\n", "write off instead of \"off\""},
		{"auth rate_limits signal quoted", "chik/auth.chik", "auth {\n  rate_limits: { signup: { signal: \"global\", max: 5, window_seconds: 60 } }\n}\n", "write global instead of \"global\""},
		{"analytics consent quoted", "chik/analytics.chik", "analytics {\n  collection {\n    consent: \"granted\"\n  }\n}\n", "write granted instead of \"granted\""},
		{"survey type quoted", "chik/surveys.chik", "surveys {\n  s {\n    locales: [\"en\"]\n    questions {\n      q {\n        type: \"score\"\n        question: { en: \"Hi\" }\n      }\n    }\n  }\n}\n", "write score instead of \"score\""},
		{"job preset quoted", "chik/jobs.chik", "jobs {\n  j {\n    operation: \"a.b\"\n    schedule: { preset: \"hourly\" }\n  }\n}\n", "write hourly instead of \"hourly\""},
		{"job preset unknown", "chik/jobs.chik", "jobs {\n  j {\n    operation: \"a.b\"\n    schedule: { preset: yearly }\n  }\n}\n", `unknown preset "yearly"; expected one of: every_minute, hourly, daily, weekly, monthly`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			file := Parse(tc.path, tc.src)
			if len(file.Diagnostics) == 0 {
				t.Fatalf("expected diagnostic, got none")
			}
			d := file.Diagnostics[0]
			if d.Code != CodeInvalidModifier || !strings.Contains(d.Message, tc.wantSubstr) {
				t.Fatalf("got %s %q, want %s containing %q", d.Code, d.Message, CodeInvalidModifier, tc.wantSubstr)
			}
		})
	}
}

func TestHyphenatedValuesAndEdgeCases(t *testing.T) {
	t.Run("valid hyphenated values parse and format", func(t *testing.T) {
		src := "auth {\n  methods: [email-password, google]\n  signup: invite-only\n}\n"
		file := Parse("chik/auth.chik", src)
		if len(file.Diagnostics) != 0 {
			t.Fatalf("unexpected diagnostics: %+v", file.Diagnostics)
		}
		if got := Format(file); got != src {
			t.Fatalf("Format changed hyphenated values:\nwant:\n%s\ngot:\n%s", src, got)
		}
		if got := Serialize(file); got != src {
			t.Fatalf("Serialize changed source:\nwant:\n%s\ngot:\n%s", src, got)
		}
	})

	t.Run("array end of line and comments", func(t *testing.T) {
		src := "auth {\n  methods: [\n    email-password,\n    google,\n  ]\n  signup: invite-only // comment\n}\n"
		file := Parse("chik/auth.chik", src)
		if len(file.Diagnostics) != 0 {
			t.Fatalf("unexpected diagnostics: %+v", file.Diagnostics)
		}
		if got := Format(file); got != src {
			t.Fatalf("Format mismatch:\nwant:\n%s\ngot:\n%s", src, got)
		}
		for _, tight := range []string{
			"auth {\n  signup: invite-only// comment\n}\n",
			"auth {\n  signup: invite-only/* comment */\n}\n",
			"auth {\n  methods: [email-password]\n}\n",
		} {
			f := Parse("chik/auth.chik", tight)
			if len(f.Diagnostics) != 0 {
				t.Fatalf("%q failed: %+v", tight, f.Diagnostics)
			}
		}
	})

	t.Run("web-typescript client template", func(t *testing.T) {
		src := "clients {\n  web: { template: web-typescript, api: full }\n}\n"
		file := Parse("chik/clients.chik", src)
		if len(file.Diagnostics) != 0 {
			t.Fatalf("unexpected diagnostics: %+v", file.Diagnostics)
		}
		if got := Format(file); got != src {
			t.Fatalf("Format mismatch:\nwant:\n%s\ngot:\n%s", src, got)
		}
	})

	t.Run("negative numbers stay numbers", func(t *testing.T) {
		src := "databases {\n  main {\n    profile: postgresql\n    tables {\n      t {\n        columns { n: { type: integer } }\n        checks { c { column: \"n\", in: [-1, 1] } }\n      }\n    }\n  }\n}\n"
		file := Parse("chik/schema.chik", src)
		if len(file.Diagnostics) != 0 {
			t.Fatalf("unexpected diagnostics: %+v", file.Diagnostics)
		}
		rendered, err := ToYAML(file)
		if err != nil {
			t.Fatalf("ToYAML failed: %v", err)
		}
		if !strings.Contains(string(rendered), "in: [-1, 1]") {
			t.Fatalf("negative integer corrupted:\n%s", rendered)
		}
	})

	t.Run("hyphen followed by digit joins as single value token", func(t *testing.T) {
		for _, input := range []string{"example-1", "example-1-bar", "example-1a"} {
			src := "auth {\n  signup: " + input + "\n}\n"
			file := Parse("chik/auth.chik", src)
			if len(file.Diagnostics) != 1 || !strings.Contains(file.Diagnostics[0].Message, `unknown signup "`+input+`"`) {
				t.Fatalf("%s: diagnostics = %+v", input, file.Diagnostics)
			}
			if got := Format(file); got != src {
				t.Fatalf("%s: Format changed token:\nwant: %q\ngot:  %q", input, src, got)
			}
		}
	})

	t.Run("malformed hyphen forms fail", func(t *testing.T) {
		for _, tc := range []struct{ name, input string }{
			{"spaced hyphen", "email - password"},
			{"spaced minus digit", "example -1"},
			{"trailing hyphen", "invite-only-"},
			{"double hyphen", "email--password"},
			{"digit start", "1-example"},
			{"block comment inside", "invite-/*c*/only"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				file := Parse("chik/auth.chik", "auth {\n  signup: "+tc.input+"\n}\n")
				if len(file.Diagnostics) == 0 {
					t.Fatalf("%s unexpectedly passed", tc.name)
				}
			})
		}
	})

	t.Run("vault map form renders to YAML", func(t *testing.T) {
		src := "project {\n  name: \"demo\"\n  vault: { secrets: chickinfry }\n}\n"
		file := Parse("chik/project.chik", src)
		if len(file.Diagnostics) != 0 {
			t.Fatalf("diagnostics: %+v", file.Diagnostics)
		}
		out, err := ToYAML(file)
		if err != nil {
			t.Fatalf("ToYAML failed: %v", err)
		}
		if !strings.Contains(string(out), "vault:\n  secrets: \"chickinfry\"\n") {
			t.Fatalf("rendered:\n%s", out)
		}
	})

	t.Run("project server csharp is accepted but hidden from public list", func(t *testing.T) {
		src := "project {\n  name: \"demo\"\n  server: csharp\n}\n"
		file := Parse("chik/project.chik", src)
		if len(file.Diagnostics) != 0 {
			t.Fatalf("diagnostics: %+v", file.Diagnostics)
		}
		out, err := ToYAML(file)
		if err != nil {
			t.Fatalf("ToYAML failed: %v", err)
		}
		if !strings.Contains(string(out), "language: \"csharp\"\n") {
			t.Fatalf("rendered:\n%s", out)
		}
		values, ok := EnumValues("project.server")
		if !ok {
			t.Fatal("missing project.server enum values")
		}
		for _, value := range values {
			if value == "csharp" {
				t.Fatalf("csharp must not appear in EnumValues: %v", values)
			}
		}
		bad := Parse("chik/project.chik", "project {\n  server: ruby\n}\n")
		if len(bad.Diagnostics) != 1 || strings.Contains(bad.Diagnostics[0].Message, "csharp") {
			t.Fatalf("error message must not list hidden csharp: %+v", bad.Diagnostics)
		}
	})

	t.Run("project capabilities control-plane is unquoted and hidden", func(t *testing.T) {
		src := "project {\n  name: \"demo\"\n  capabilities: { control_plane: control-plane }\n}\n"
		file := Parse("chik/project.chik", src)
		if len(file.Diagnostics) != 0 {
			t.Fatalf("diagnostics: %+v", file.Diagnostics)
		}
		if got := Format(file); got != src {
			t.Fatalf("Format mismatch:\nwant:\n%s\ngot:\n%s", src, got)
		}
		out, err := ToYAML(file)
		if err != nil {
			t.Fatalf("ToYAML failed: %v", err)
		}
		if !strings.Contains(string(out), "capabilities:\n  control_plane: \"control-plane\"\n") {
			t.Fatalf("rendered:\n%s", out)
		}
		if _, ok := EnumValues("project.capabilities"); ok {
			t.Fatal("project.capabilities must not appear in EnumValues")
		}
		for _, bad := range []struct{ input, forbid string }{
			{`project { name: "demo", capabilities: { control_plane: "control-plane" } }`, ""},
			{`project { name: "demo", capabilities: { control_plane: "platform/control-plane" } }`, "control-plane"},
			{`project { name: "demo", capabilities: { control_plane: platform/control-plane } }`, "control-plane"},
			{`project { name: "demo", capabilities: { control_plane: other } }`, "control-plane"},
		} {
			parsed := Parse("chik/project.chik", bad.input+"\n")
			if len(parsed.Diagnostics) == 0 {
				t.Fatalf("%q unexpectedly passed", bad.input)
			}
			if bad.forbid != "" && strings.Contains(parsed.Diagnostics[0].Message, bad.forbid) {
				t.Fatalf("%q error leaked hidden value: %+v", bad.input, parsed.Diagnostics[0])
			}
		}
	})
}
