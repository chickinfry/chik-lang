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
			{`project { name: "demo", capabilities: { control_plane: other } }`, "control-plane"},
			{`project { name: "demo", capabilities: { control_plane: "other" } }`, "control-plane"},
		} {
			parsed := Parse("chik/project.chik", bad.input+"\n")
			if len(parsed.Diagnostics) == 0 {
				t.Fatalf("%q unexpectedly passed", bad.input)
			}
			if bad.forbid != "" && strings.Contains(parsed.Diagnostics[0].Message, bad.forbid) {
				t.Fatalf("%q error leaked hidden value: %+v", bad.input, parsed.Diagnostics[0])
			}
			if strings.Contains(parsed.Diagnostics[0].Help, "remove any double quotes") {
				t.Fatalf("%q help told user to remove quotes on unknown capability: %+v", bad.input, parsed.Diagnostics[0])
			}
		}

		// Legacy platform/control-plane (quoted and unquoted) is rejected,
		// guides the user directly to control-plane in the first error, and
		// following that guidance produces a valid declaration.
		for _, tc := range []struct {
			name, input, wantHelp string
		}{
			{
				name:     "quoted legacy value",
				input:    "project {\n  name: \"demo\"\n  capabilities: { control_plane: \"platform/control-plane\" }\n}\n",
				wantHelp: `replace "platform/control-plane" with control-plane`,
			},
			{
				name:     "unquoted legacy value",
				input:    "project {\n  name: \"demo\"\n  capabilities: { control_plane: platform/control-plane }\n}\n",
				wantHelp: "replace platform/control-plane with control-plane",
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				parsed := Parse("chik/project.chik", tc.input)
				if len(parsed.Diagnostics) == 0 {
					t.Fatalf("%s unexpectedly passed", tc.name)
				}
				first := parsed.Diagnostics[0]
				if first.Code != CodeInvalidModifier || !strings.Contains(first.Message, "control-plane") || first.Help != tc.wantHelp {
					t.Fatalf("first diagnostic = %+v, want CHK0303 guiding to control-plane with help %q", first, tc.wantHelp)
				}
				if strings.Contains(first.Help, "remove any double quotes") || strings.Contains(first.Help, "remove the double quotes") {
					t.Fatalf("first diagnostic must not tell user to only remove quotes: %+v", first)
				}
				if _, ok := EnumValues("project.capabilities"); ok {
					t.Fatal("project.capabilities must stay hidden from EnumValues")
				}
				fixed := strings.Replace(tc.input, `"platform/control-plane"`, "control-plane", 1)
				fixed = strings.Replace(fixed, "platform/control-plane", "control-plane", 1)
				reparsed := Parse("chik/project.chik", fixed)
				if len(reparsed.Diagnostics) != 0 {
					t.Fatalf("fixed declaration failed:\n%s\ndiags: %+v", fixed, reparsed.Diagnostics)
				}
				if _, err := ToYAML(reparsed); err != nil {
					t.Fatalf("fixed declaration ToYAML failed: %v", err)
				}
			})
		}

		// Quoted unknown value with non-bare characters lists allowed values
		// without telling the user to remove quotes.
		nonBare := Parse("chik/project.chik", "project {\n  server: \"foo/bar\"\n}\n")
		if len(nonBare.Diagnostics) == 0 {
			t.Fatal(`server: "foo/bar" unexpectedly passed`)
		}
		if strings.Contains(nonBare.Diagnostics[0].Message, "without quotes") ||
			strings.Contains(nonBare.Diagnostics[0].Help, "remove the double quotes") ||
			!strings.Contains(nonBare.Diagnostics[0].Help, "choose one of: typescript") {
			t.Fatalf("unexpected diagnostic for non-bare quoted enum value: %+v", nonBare.Diagnostics[0])
		}
	})
}

func TestEveryEnumKeyIsCheckedByChecker(t *testing.T) {
	fixtures := map[string]struct {
		path, quoted, bogus string
	}{
		"project.server":                 {"chik/project.chik", `project { server: "typescript" }`, `project { server: bogus }`},
		"project.clients":                {"chik/project.chik", `project { clients: ["go"] }`, `project { clients: [bogus] }`},
		"project.storage":                {"chik/project.chik", `project { storage: { a: "s3" } }`, `project { storage: { a: bogus } }`},
		"project.kv":                     {"chik/project.chik", `project { kv: { a: "results" } }`, `project { kv: { a: bogus } }`},
		"project.vault":                  {"chik/project.chik", `project { vault: "chickinfry" }`, `project { vault: bogus }`},
		"project.realtime":               {"chik/project.chik", `project { realtime: "chickinfry" }`, `project { realtime: bogus }`},
		"project.capabilities":           {"chik/project.chik", `project { capabilities: { c: "control-plane" } }`, `project { capabilities: { c: bogus } }`},
		"databases.profile":              {"chik/schema.chik", `databases { main { profile: "postgresql" } }`, `databases { main { profile: bogus } }`},
		"databases.column.type":          {"chik/schema.chik", `databases { main { tables { t { columns { id: { type: "id" } } } } } }`, `databases { main { tables { t { columns { id: { type: bogus } } } } } }`},
		"databases.default.kind":         {"chik/schema.chik", `databases { main { tables { t { columns { id: { type: id, default: { kind: "uuid" } } } } } } }`, `databases { main { tables { t { columns { id: { type: id, default: { kind: bogus } } } } } } }`},
		"databases.references.auth":      {"chik/schema.chik", `databases { main { tables { t { columns { author: { type: id, references: { auth: "user" } } } } } } }`, `databases { main { tables { t { columns { author: { type: id, references: { auth: bogus } } } } } } }`},
		"clients.template":               {"chik/clients.chik", `clients { w: { template: "typescript" } }`, `clients { w: { template: bogus } }`},
		"clients.api":                    {"chik/clients.chik", `clients { w: { api: "full" } }`, `clients { w: { api: bogus } }`},
		"auth.methods":                   {"chik/auth.chik", `auth { methods: ["email-password"] }`, `auth { methods: [bogus] }`},
		"auth.account_linking":           {"chik/auth.chik", `auth { account_linking: "manual" }`, `auth { account_linking: bogus }`},
		"auth.signup":                    {"chik/auth.chik", `auth { signup: "open" }`, `auth { signup: bogus }`},
		"auth.email.verification":        {"chik/auth.chik", `auth { email: { verification: "off" } }`, `auth { email: { verification: bogus } }`},
		"auth.email.transport":           {"chik/auth.chik", `auth { email: { transport: "platform" } }`, `auth { email: { transport: bogus } }`},
		"auth.rate_limits.signup":        {"chik/auth.chik", `auth { rate_limits: { signup: "off" } }`, `auth { rate_limits: { signup: bogus } }`},
		"auth.rate_limits.signup.signal": {"chik/auth.chik", `auth { rate_limits: { signup: { signal: "email" } } }`, `auth { rate_limits: { signup: { signal: bogus } } }`},
		"analytics.collection.consent":   {"chik/analytics.chik", `analytics { collection { consent: "required" } }`, `analytics { collection { consent: bogus } }`},
		"surveys.question.type":          {"chik/surveys.chik", `surveys { s { locales: ["en"], questions { q { type: "score", question: { en: "Q" } } } } }`, `surveys { s { locales: ["en"], questions { q { type: bogus, question: { en: "Q" } } } } }`},
		"jobs.schedule.preset":           {"chik/jobs.chik", `jobs { j { operation: "a.b"; schedule: { preset: "hourly" } } }`, `jobs { j { operation: "a.b"; schedule: { preset: bogus } } }`},
	}

	allKeys := map[string]bool{}
	for k := range enumValues {
		allKeys[k] = true
	}
	for k := range hiddenEnumValues {
		allKeys[k] = true
	}
	for key := range allKeys {
		tc, ok := fixtures[key]
		if !ok {
			t.Errorf("enum key %q has no checker coverage test fixture", key)
			continue
		}
		t.Run(key, func(t *testing.T) {
			quoted := Parse(tc.path, tc.quoted+"\n")
			if findDiagnostic(quoted, CodeInvalidModifier) == nil {
				t.Errorf("%s quoted value was not rejected with CHK0303: %+v", key, quoted.Diagnostics)
			}
			bogus := Parse(tc.path, tc.bogus+"\n")
			if findDiagnostic(bogus, CodeInvalidModifier) == nil {
				t.Errorf("%s bogus value was not rejected with CHK0303: %+v", key, bogus.Diagnostics)
			}
		})
	}
}

func TestScalarInListOrRecordIsRejected(t *testing.T) {
	cases := []struct{ name, path, src string }{
		{"project clients scalar", "chik/project.chik", `project { clients: "go" }`},
		{"project secrets scalar", "chik/project.chik", `project { secrets: "API_KEY" }`},
		{"project storage scalar", "chik/project.chik", `project { storage: "s3" }`},
		{"project kv scalar", "chik/project.chik", `project { kv: "results" }`},
		{"project ai scalar", "chik/project.chik", `project { ai: "gateway" }`},
		{"project capabilities scalar", "chik/project.chik", `project { capabilities: "control-plane" }`},
		{"clients app scalar", "chik/clients.chik", `clients { web: "typescript" }`},
		{"clients auth scalar", "chik/clients.chik", `clients { web: { template: typescript, auth: "x" } }`},
		{"clients redirect_uris scalar", "chik/clients.chik", `clients { web: { template: typescript, auth: { redirect_uris: "https://a.test" } } }`},
		{"auth methods scalar", "chik/auth.chik", `auth { methods: "email-password" }`},
		{"auth origins scalar", "chik/auth.chik", `auth { origins: "https://a.test" }`},
		{"auth session scalar", "chik/auth.chik", `auth { session: 10 }`},
		{"auth email scalar", "chik/auth.chik", `auth { email: "off" }`},
		{"auth rate_limits scalar", "chik/auth.chik", `auth { rate_limits: "off" }`},
		{"auth vendor scalar", "chik/auth.chik", `auth { vendor: "clerk" }`},
		{"jobs schedule scalar", "chik/jobs.chik", `jobs { j { operation: "a.b"; schedule: "hourly" } }`},
		{"jobs input scalar", "chik/jobs.chik", `jobs { j { operation: "a.b"; schedule: { preset: hourly }; input: "x" } }`},
		{"schema column scalar", "chik/schema.chik", `databases { main { tables { t { columns { id: id } } } } }`},
		{"schema default scalar", "chik/schema.chik", `databases { main { tables { t { columns { id: { type: id, default: uuid } } } } } }`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			file := Parse(tc.path, tc.src+"\n")
			if findDiagnostic(file, CodeInvalidModifier) == nil {
				t.Fatalf("expected CHK0303 for %q, got %+v", tc.src, file.Diagnostics)
			}
		})
	}
}

func TestJobsInputHyphenatedAndFormatSpacedMinus(t *testing.T) {
	src := "jobs {\n  j {\n    operation: \"a.b\"\n    schedule: { preset: hourly }\n    input: { mode: email-password }\n  }\n}\n"
	file := Parse("chik/jobs.chik", src)
	if len(file.Diagnostics) != 0 {
		t.Fatalf("Parse diagnostics: %+v", file.Diagnostics)
	}
	out, err := ToYAML(file)
	if err != nil {
		t.Fatalf("ToYAML failed: %v", err)
	}
	if !strings.Contains(string(out), `"mode": "email-password"`) {
		t.Fatalf("expected hyphenated input as string, got:\n%s", out)
	}

	spaced := "auth {\n  signup: a - b\n}\n"
	if got := Format(Parse("chik/auth.chik", spaced)); got != spaced {
		t.Fatalf("Format glued spaced minus:\nwant: %q\ngot:  %q", spaced, got)
	}
}

func TestConvertProjectRejectsLegacyCapabilityClearly(t *testing.T) {
	yaml := "project:\n  name: demo\ncapabilities:\n  control_plane: platform/control-plane\n"
	out, diags := Convert("project", []byte(yaml))
	if out != "" || len(diags) == 0 {
		t.Fatalf("expected refusal, got %q, %+v", out, diags)
	}
	if !strings.Contains(diags[0].Message, `"platform/control-plane"`) {
		t.Fatalf("truncated error message: %+v", diags[0])
	}
}

func TestContextualDiagnosticHelp(t *testing.T) {
	cases := []struct {
		name, path, src, wantHelp string
	}{
		{"old database block", "chik/schema.chik", "database {}\n", "databases { main { ... } }"},
		{"missing main", "chik/schema.chik", "databases {}\n", "main"},
		{"quoted enum", "chik/project.chik", "project {\n  server: \"typescript\"\n}\n", "remove the double quotes"},
		{"unknown enum", "chik/project.chik", "project {\n  server: ruby\n}\n", "choose one of"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rendered := Render(Parse(tc.path, tc.src))
			if !strings.Contains(rendered, tc.wantHelp) {
				t.Fatalf("rendered output missing help %q:\n%s", tc.wantHelp, rendered)
			}
			if strings.Contains(rendered, "remove the modifier") || strings.Contains(rendered, "write an identifier") {
				t.Fatalf("rendered output still has misleading catalog help:\n%s", rendered)
			}
		})
	}
}
