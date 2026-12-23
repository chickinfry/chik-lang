package chiklang

import (
	"strings"
	"testing"
)

// TestConvertRefusesLoss covers the constructs with no .chik form. Dropping
// one would leave a converted file that looks complete but is not the same
// declaration.
func TestConvertRefusesLoss(t *testing.T) {
	cases := []struct{ name, role, source, want string }{
		{"unknown auth root", "auth", "auth: {}\nextra: true\n", "extra"},
		{"unknown auth policy", "auth", "auth: {other: {name: example}}\n", "other"},
		{"unknown vendor field", "auth", "auth: {vendor: {name: example, tenant: sample}}\n", "tenant"},
		{"invalid vendor", "auth", "auth: {vendor: example}\n", "vendor"},
		{"non-string audience", "auth", "auth: {vendor: {audience: 7}}\n", "audience"},
		{"repeated vendor", "auth", "auth: {vendor: {name: a}, vendor: {name: b}}\n", "vendor"},
		{"empty vendor", "auth", "auth: {vendor: {}}\n", "auth.vendor"},
		{"one_of group", "api", "services:\n  s:\n    operations:\n      o:\n        input:\n          rows:\n            type: list\n            optional: true\n            items:\n              a: {type: string, optional: true}\n              b: {type: string, optional: true}\n            one_of: {x: [a, b]}\n", "one_of"},
		{"default without optional", "api", "services:\n  s:\n    operations:\n      o:\n        input:\n          a: {type: string, default: \"x\"}\n", "default requires optional"},
		{"default that is not a literal", "api", "services:\n  s:\n    operations:\n      o:\n        input:\n          a: {type: string, optional: true, default: true}\n", "a default must be a string"},
		{"public that is not a boolean", "api", "services:\n  s:\n    operations:\n      o:\n        public: \"true\"\n", "public must be true or false"},
		{"one_of that is not a group map", "api", "services:\n  s:\n    operations:\n      o:\n        one_of: {target: a}\n", "one_of must map group names"},
		{"operation method", "api", "services:\n  s:\n    operations:\n      o:\n        method: GET\n", "method"},
		{name: "operation price", role: "api", source: "services:\n  s:\n    operations:\n      o:\n        price: { amount: 0.50, currency: usd }\n", want: "price"},
		{"not a mapping", "project", "- one\n", "not a mapping"},
		{"KV list", "project", "kv: [results]\n", "kv must map store names to kinds"},
		{"null KV name", "project", "kv: {null: results}\n", "kv store names must be strings"},
		{"non-string KV kind", "project", "kv: {menu: true}\n", "kv store kinds must be strings"},
		{"invalid generated string", "project", "project: {name: \"\\u0000\"}\n", "cannot express"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			output, diagnostics := Convert(test.role, []byte(test.source))
			if len(diagnostics) == 0 {
				t.Fatalf("converted without refusing:\n%s", output)
			}
			if output != "" {
				t.Fatalf("a refusal must not return a partial result: %q", output)
			}
			if diagnostics[0].Code != CodeConvertUnsupported {
				t.Fatalf("code = %q, want %q", diagnostics[0].Code, CodeConvertUnsupported)
			}
			if !strings.Contains(diagnostics[0].Message, test.want) {
				t.Fatalf("message = %q, want it to mention %q", diagnostics[0].Message, test.want)
			}
		})
	}
}

func TestConvertKeepsAuthVendor(t *testing.T) {
	source := []byte(`auth:
  vendor:
    name: example
    issuer: https://login.example.test
    audience: "007"
  origins: [https://app.example.test]
`)
	converted, diagnostics := Convert("auth", source)
	if len(diagnostics) != 0 {
		t.Fatalf("refused: %+v", diagnostics)
	}
	assertRenderedYAML(t, "auth", converted, source)
}

// TestConvertKeepsWholeNumbers keeps a whole number a number. Quoting every
// item of a list handed the compiler a list of strings for an integer column,
// and a hexadecimal or padded spelling is no token the .chik lexer reads back.
func TestConvertKeepsWholeNumbers(t *testing.T) {
	source := []byte("database:\n  profile: postgresql\n  tables:\n    readings:\n      columns:\n        id: {type: id}\n        value: {type: integer}\n      checks:\n        values: {column: value, in: [0x1F, 007, +5, -1]}\n        single: {column: value, eq: {value: 010}}\n")
	converted, diagnostics := Convert("schema", source)
	if len(diagnostics) != 0 {
		t.Fatalf("refused: %+v", diagnostics)
	}
	for _, want := range []string{"in: [31, 7, 5, -1]", "eq: { value: 8 }"} {
		if !strings.Contains(converted, want) {
			t.Fatalf("converted file lacks %q:\n%s", want, converted)
		}
	}
	// The compiler reads a check value by the column type, so the numbers have
	// to come back as the same integers the YAML spellings denote.
	assertRenderedYAML(t, "schema", converted, []byte("database:\n  profile: postgresql\n  tables:\n    readings:\n      columns:\n        id: {type: id}\n        value: {type: integer}\n      checks:\n        values: {column: value, in: [31, 7, 5, -1]}\n        single: {column: value, eq: {value: 8}}\n"))
}

// TestConvertKeepsColumnDefault keeps the other half: a database column
// default has a form, so it must convert rather than be refused.
func TestConvertKeepsColumnDefault(t *testing.T) {
	source := "database:\n  profile: postgresql\n  tables:\n    t:\n      columns:\n        id: {type: id, primary_key: true, default: {kind: uuid}}\n"
	output, diagnostics := Convert("schema", []byte(source))
	if len(diagnostics) != 0 {
		t.Fatalf("refused: %+v", diagnostics)
	}
	if !strings.Contains(output, "default: { kind: uuid }") {
		t.Fatalf("default lost:\n%s", output)
	}
}

func TestConvertKeepsKVSectionComments(t *testing.T) {
	for _, test := range []struct {
		name, source string
		comments     []string
	}{
		{"block", "kv: # section note\n  menu: results # store note\n", []string{"section note", "store note"}},
		{"flow", "kv: {menu: results} # section note\n", []string{"section note"}},
		{"empty", "kv: {} # section note\n", []string{"section note"}},
		{"mapping value", "kv:\n  # before mapping\n  {menu: results}\n", []string{"before mapping"}},
		{"store value", "kv:\n  menu:\n    # before value\n    results\n", []string{"before value"}},
		{"store key line", "kv:\n  menu: # after key\n    results\n", []string{"after key"}},
		{"foot", "kv:\n  menu: results\n  # after store\n# after section\n", []string{"after store", "after section"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			source := []byte("project: {name: demo}\n" + test.source)
			converted, diagnostics := Convert("project", source)
			if len(diagnostics) != 0 {
				t.Fatalf("refused: %+v", diagnostics)
			}
			for _, comment := range test.comments {
				if strings.Count(converted, "// "+comment) != 1 {
					t.Fatalf("expected comment %q once:\n%s", comment, converted)
				}
			}
			assertRenderedYAML(t, "project", converted, source)
		})
	}
}

func TestConvertRefusesDuplicateKV(t *testing.T) {
	for _, test := range []struct {
		name, source, path, message string
		span                        Range
	}{
		{"section", "project: {name: demo}\nkv: {menu: results}\nkv: {rate: counters}\n", "kv", "kv is declared twice",
			Range{Start: Pos{Line: 3, Column: 1}, End: Pos{Line: 3, Column: 3}}},
		{"store", "kv:\n  menu: results\n  menu: counters\n", "kv.menu", `kv store "menu" is declared twice`,
			Range{Start: Pos{Line: 3, Column: 3}, End: Pos{Line: 3, Column: 7}}},
		{"quoted section", "project: {name: demo}\nkv: {menu: results}\n\"kv\": {rate: counters}\n", "kv", "kv is declared twice",
			Range{Start: Pos{Line: 3, Column: 1}, End: Pos{Line: 3, Column: 5}}},
		{"escaped store", "project: {name: demo}\nkv:\n  menu: results\n  \"m\\u0065nu\": counters\n", "kv.menu", `kv store "menu" is declared twice`,
			Range{Start: Pos{Line: 4, Column: 3}, End: Pos{Line: 4, Column: 14}}},
		{"single-quoted store after a multibyte character", "kv: {menu: '🐣', 'menu': counters}\n", "kv.menu", `kv store "menu" is declared twice`,
			Range{Start: Pos{Line: 1, Column: 17}, End: Pos{Line: 1, Column: 23}}},
		{"multiline store with a tag", "kv:\r\n  menu: results\r\n  ? !!str\t\"m\\\r\n    enu\"\r\n  : counters\r\n", "kv.menu", `kv store "menu" is declared twice`,
			Range{Start: Pos{Line: 3, Column: 5}, End: Pos{Line: 4, Column: 9}}},
		{"block scalar store", "kv:\n  menu: results\n  ? |-\n    menu\n  : counters\n", "kv.menu", `kv store "menu" is declared twice`,
			Range{Start: Pos{Line: 3, Column: 5}, End: Pos{Line: 5, Column: 1}}},
	} {
		t.Run(test.name, func(t *testing.T) {
			output, diagnostics := Convert("project", []byte(test.source))
			if output != "" || len(diagnostics) != 1 {
				t.Fatalf("Convert = %q, %+v", output, diagnostics)
			}
			diagnostic := diagnostics[0]
			if diagnostic.Code != CodeConvertUnsupported || diagnostic.Path != test.path ||
				diagnostic.Range != test.span || diagnostic.Message != test.message {
				t.Fatalf("diagnostic does not identify the second %s: %+v", test.name, diagnostic)
			}
		})
	}
}

func TestConvertRefusesNonEnumKVKinds(t *testing.T) {
	source := []byte(`project: {name: demo}
kv: {menu: "\u0000\a\v\n\"\\\u2028🐣", rate: "true"}
`)
	converted, diagnostics := Convert("project", source)
	if converted != "" || len(diagnostics) == 0 {
		t.Fatalf("expected refusal for non-enum kv kinds, got %q, %+v", converted, diagnostics)
	}
}

func TestConvertKeepsNamesThatMatchSettings(t *testing.T) {
	for _, test := range []struct {
		role   string
		source string
	}{
		{"api", `services:
  public:
    operations:
      offline:
        input:
          default: {type: string}
          payload:
            type: object
            fields:
              method: {type: string}
              one_of: {type: string}
        output:
          public: {type: string}
          rows:
            type: list
            items:
              offline: {type: string}
              default: {type: string}
              payload: {type: object, fields: {public: {type: string}}}
`},
		{"project", `project:
  name: demo
generation:
  server:
    language: typescript
  clients: [go, typescript]
storage:
  method: s3
kv:
  menu: results
  "null": counters
vault: chickinfry
`},
	} {
		t.Run(test.role, func(t *testing.T) {
			source := []byte(test.source)
			converted, diagnostics := Convert(test.role, source)
			if len(diagnostics) != 0 {
				t.Fatalf("refused: %+v", diagnostics)
			}
			assertRenderedYAML(t, test.role, converted, source)
		})
	}
}
