package chiklang

import (
	"strings"
	"testing"
)

// yamlOperations opens a YAML api document with one service, so each case
// states only the operations it is about.
const yamlOperations = "services:\n  s:\n    operations:\n"

// chikOperations is the same opening in .chik form.
const chikOperations = "services {\n  s {\n    operations {\n"

// TestPublicOperationRoundTrips covers the public selector in both
// directions. An operation named public stays a name, and public: false is
// the default, so it has no prefix to write.
func TestPublicOperationRoundTrips(t *testing.T) {
	source := yamlOperations + "      o:\n        public: true\n        output:\n          id: {type: id}\n      public:\n        output:\n          id: {type: id}"
	chik, diagnostics := Convert("api", []byte(source))
	if len(diagnostics) != 0 || !strings.Contains(chik, "public o(") || !strings.Contains(chik, "      public(") {
		t.Fatalf("converted = %q, %+v", chik, diagnostics)
	}
	data, err := ToYAML(Parse("chik/api.chik", chik))
	if err != nil || !strings.Contains(string(data), "      o:\n        public: true\n") || strings.Count(string(data), "public: true") != 1 {
		t.Fatalf("rendered = %q, %v", data, err)
	}
	assertRenderedYAML(t, "api", chik, []byte(source))

	off, diagnostics := Convert("api", []byte(yamlOperations+"      o:\n        public: false"))
	if len(diagnostics) != 0 || strings.Contains(off, "public o(") {
		t.Fatalf("converted = %q, %+v", off, diagnostics)
	}
	data, err = ToYAML(Parse("chik/api.chik", off))
	if err != nil || strings.Contains(string(data), "public:") {
		t.Fatalf("rendered = %q, %v", data, err)
	}
	if _, diagnostics := Convert("api", []byte(yamlOperations+"      o:\n        internal: true\n        public: true")); len(diagnostics) == 0 {
		t.Fatal("converted a server-only operation that is also public")
	}
}

// TestInputDefaultRoundTrips covers each literal a default can be. The .chik
// form must render the same document the YAML form states, or a conversion
// would change what the compiler reads.
func TestInputDefaultRoundTrips(t *testing.T) {
	cases := []struct{ name, field, want string }{
		{"string", "a: {type: string, optional: true, default: \"x\"}", "a: string optional = \"x\""},
		{"empty string", "a: {type: string, optional: true, default: \"\"}", "a: string optional = \"\""},
		{"null", "a: {type: string, nullable: true, optional: true, default: null}", "a: string? optional = null"},
		{"id", "a: {type: id, optional: true, default: \"0195a5a6-5f4b-7cc6-b6a9-4a4c9a0d8f7e\"}", "a: id optional = \"0195a5a6-5f4b-7cc6-b6a9-4a4c9a0d8f7e\""},
		{"empty list", "rows: {type: list, optional: true, items: {a: {type: string}}, default: []}", "rows: { a: string }[] optional = []"},
		{"list of records", "rows: {type: list, optional: true, items: {a: {type: string, optional: true, default: \"x\"}}, default: [{a: \"y\"}]}", "rows: { a: string optional = \"x\" }[] optional = [{ a: \"y\" }]"},
		{"record", "meta: {type: object, optional: true, fields: {a: {type: string}}, default: {a: \"x\"}}", "meta: { a: string } optional = { a: \"x\" }"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			source := yamlOperations + "      o:\n        input:\n          " + test.field + ""
			chik, diagnostics := Convert("api", []byte(source))
			if len(diagnostics) != 0 {
				t.Fatalf("refused: %+v", diagnostics)
			}
			if !strings.Contains(chik, test.want) {
				t.Fatalf("converted lacks %q:\n%s", test.want, chik)
			}
			assertRenderedYAML(t, "api", chik, []byte(source))
		})
	}
}

// TestOneOfGroupsRoundTrips covers the group clause. It sits between the
// parameters and the arrow, groups are written in name order, and each keeps
// the member order of its YAML list.
func TestOneOfGroupsRoundTrips(t *testing.T) {
	source := yamlOperations + "      o:\n        input:\n          a: {type: string, optional: true}\n          b: {type: string, optional: true}\n          c: {type: string, optional: true}\n        output: {}\n        one_of:\n          target: [b, a]\n          other: [b, c]"
	chik, diagnostics := Convert("api", []byte(source))
	if len(diagnostics) != 0 {
		t.Fatalf("refused: %+v", diagnostics)
	}
	if want := ") one_of(other: [b, c], target: [b, a]) -> {}"; !strings.Contains(chik, want) {
		t.Fatalf("converted lacks %q:\n%s", want, chik)
	}
	// An empty result renders no output key, which reads the same to the
	// compiler as `output: {}`.
	assertRenderedYAML(t, "api", chik, []byte(strings.Replace(source, "        output: {}\n", "", 1)))
}

// TestOperationNamedOneOfStaysAName keeps the word usable as a name. It is not
// reserved, so an operation called one_of is an ordinary operation, and only
// the clause between the parameters and the arrow is a group.
func TestOperationNamedOneOfStaysAName(t *testing.T) {
	file := Parse("chik/api.chik", chikOperations+
		"      a() -> {}\n      one_of(x: string) -> {}\n      one_of(x: string) one_of(x: [x, y]) -> {}\n    }\n  }\n}\n")
	if len(file.Diagnostics) != 0 {
		t.Fatalf("diagnostics: %+v", file.Diagnostics)
	}
	operations := file.Root.Children[0].Children[0].Children
	if len(operations) != 3 {
		t.Fatalf("operations = %+v", operations)
	}
	for index, operation := range operations {
		var groups int
		for _, part := range operation.Children {
			if part.Kind == NodeOperationOneOf {
				groups++
			}
		}
		wantName, wantGroups := "one_of", 0
		if index == 0 {
			wantName = "a"
		}
		if index == 2 {
			wantGroups = 1
		}
		if operation.Name != wantName || groups != wantGroups {
			t.Fatalf("operation %q has %d group clauses, want name %q with %d", operation.Name, groups, wantName, wantGroups)
		}
	}
	// A result that spans lines keeps the header on the line it was written.
	multiline := chikOperations + "      pick(a: string optional, b: string optional) one_of(target: [a, b]) -> {\n        ok: string,\n      }\n    }\n  }\n}\n"
	formatted := Format(Parse("chik/api.chik", multiline))
	if formatted != multiline {
		t.Fatalf("format changed a group header\nwant:\n%s\ngot:\n%s", multiline, formatted)
	}
}

// TestDefaultIsRefusedWhereWritten pins the two rules the compiler also
// enforces, and the literal rule, at the token the author wrote. The compiler
// would report them on rendered YAML, where no position matches the file.
func TestDefaultIsRefusedWhereWritten(t *testing.T) {
	cases := []struct{ name, line, at, code, message string }{
		{"output", "      o() -> { a: string = \"x\" }", "=", CodeInvalidModifier, "a default is allowed only on input fields"},
		{"not optional", "      o(a: string = \"x\") -> {}", "=", CodeInvalidModifier, "a default requires optional"},
		{"not a literal", "      o(a: string optional = b) -> {}", "b", CodeInvalidDefault, "a default is a string, null, a list, or a record of those"},
		{"number", "      o(a: string optional = 3) -> {}", "3", CodeInvalidDefault, "a default is a string, null, a list, or a record of those"},
		{"literal inside a list", "      o(a: { b: string }[] optional = [{ b: c }]) -> {}", "c", CodeInvalidDefault, "a default is a string, null, a list, or a record of those"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			file := Parse("chik/api.chik", chikOperations+test.line+"\n    }\n  }\n}\n")
			if len(file.Diagnostics) != 1 {
				t.Fatalf("diagnostics = %+v, want one %s", file.Diagnostics, test.code)
			}
			diagnostic := file.Diagnostics[0]
			column := strings.Index(test.line, test.at) + 1
			wantRange := Range{
				Start: Pos{Line: 4, Column: column},
				End:   Pos{Line: 4, Column: column + len(test.at)},
			}
			if diagnostic.Code != test.code || diagnostic.Path != "services.s.o.a" || diagnostic.Message != test.message || diagnostic.Range != wantRange {
				t.Fatalf("diagnostic = %+v, want %s %q at %+v", diagnostic, test.code, test.message, wantRange)
			}
		})
	}
}

// TestFormatSpacesDefaultLiterals keeps a default literal readable. A list or
// a record after `=` is spaced like every other value instead of gluing to
// the sign the way a type's `[]` does.
func TestFormatSpacesDefaultLiterals(t *testing.T) {
	source := chikOperations + "      o(a: string optional=[], b: { c: string }[] optional=[]) -> {}\n    }\n  }\n}\n"
	want := chikOperations + "      o(a: string optional = [], b: { c: string }[] optional = []) -> {}\n    }\n  }\n}\n"
	file := Parse("chik/api.chik", source)
	if got := Format(file); len(file.Diagnostics) != 0 || got != want {
		t.Fatalf("formatted = %q, %+v\nwant %q", got, file.Diagnostics, want)
	}
	multiline := chikOperations + "      o(a: string optional = {\n        b: \"x\",\n      }, c: { d: string }[] optional = [\n        { d: \"y\" },\n      ]) -> {}\n    }\n  }\n}\n"
	formatted := Format(Parse("chik/api.chik", multiline))
	if again := Format(Parse("chik/api.chik", formatted)); again != formatted {
		t.Fatalf("format is not a fixed point on a multiline default\nfirst:\n%s\nsecond:\n%s", formatted, again)
	}
	chik, diagnostics := Convert("api", []byte(yamlOperations+"      o:\n        input:\n          a: {type: string, optional: true, default: \"x\"}\n          b: {type: string}"))
	if formatted := Format(Parse("chik/api.chik", chik)); len(diagnostics) != 0 || formatted != chik {
		t.Fatalf("conversion is not canonical:\n%s\n%s", chik, formatted)
	}
}
