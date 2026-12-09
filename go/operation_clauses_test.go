package chiklang

import (
	"strings"
	"testing"
)

// TestConvertRefusesLossyOperationClauses covers input that would convert to a
// valid file saying something else: a key dropped, split into two names, or
// overwritten by its repeat.
func TestConvertRefusesLossyOperationClauses(t *testing.T) {
	input := func(field string) string { return "      o:\n        input:\n          " + field }
	groups := func(clause string) string {
		return "      o:\n        input:\n          a: {type: string, optional: true}\n        " + clause
	}
	record := func(value string) string {
		return input("m: {type: object, optional: true, fields: {a: {type: string}}, default: " + value + "}")
	}
	cases := map[string]string{
		"default on an output field":   "      o:\n        output:\n          a: {type: string, optional: true, default: x}",
		"optional on an output field":  "      o:\n        output:\n          a: {type: string, optional: true}",
		"optional false on an output":  "      o:\n        output:\n          a: {type: string, optional: false}",
		"optional text on an output":   "      o:\n        output:\n          a: {type: string, optional: \"false\"}",
		"public on an input field":     input("a: {type: string, public: true}"),
		"public on an output field":    "      o:\n        output:\n          a: {type: string, public: false}",
		"public twice":                 "      o:\n        public: true\n        public: false",
		"one_of twice":                 groups("one_of: {t: [a]}\n        one_of: {u: [a]}"),
		"group name twice":             groups("one_of: {t: [a], t: [a]}"),
		"group name with a separator":  groups("one_of: {\"t: [a], u\": [a]}"),
		"member with a separator":      groups("one_of: {t: [\"a, b\"]}"),
		"default key with separator":   record("{'a: \"x\", b': y}"),
		"default key twice":            record("{a: x, a: y}"),
		"default key that is not text": record("{1: x}"),
		"default twice":                input("a: {type: string, optional: true, default: x, default: y}"),
	}
	for name, source := range cases {
		t.Run(name, func(t *testing.T) {
			chik, diagnostics := Convert("api", []byte(yamlOperations+source))
			if len(diagnostics) == 0 || diagnostics[0].Code != CodeConvertUnsupported || chik != "" {
				t.Fatalf("converted = %q, %+v", chik, diagnostics)
			}
		})
	}
}

// TestParserRejectsMalformedGroups covers clauses the specification and the
// tree-sitter grammar do not allow.
func TestParserRejectsMalformedGroups(t *testing.T) {
	for clause, code := range map[string]string{
		"one_of()":               CodeExpectedName,
		"one_of(t: [])":          CodeExpectedName,
		"one_of(t: [a], t: [a])": CodeDuplicateName,
	} {
		file := Parse("chik/api.chik", chikOperations+"      o(a: string optional) "+clause+" -> {}\n    }\n  }\n}\n")
		if len(file.Diagnostics) != 1 || file.Diagnostics[0].Code != code {
			t.Errorf("%s: diagnostics = %+v, want one %s", clause, file.Diagnostics, code)
		}
	}
}

// TestDefaultKeepsCommentsListsAndNames covers the comment before a default,
// the spacing of nested lists, names YAML would read as other values, and a
// string whose escapes differ between Go and .chik.
func TestDefaultKeepsCommentsListsAndNames(t *testing.T) {
	commented := chikOperations + "      o(a: string /* note */ optional = \"x\") -> {}\n    }\n  }\n}\n"
	if formatted := Format(Parse("chik/api.chik", commented)); !strings.Contains(formatted, "string /* note */ optional = \"x\"") {
		t.Errorf("comment moved: %q", formatted)
	}
	nested := chikOperations + "      o(a: string[][] optional = [[\"a\"], [\"b\"]]) -> {}\n    }\n  }\n}\n"
	if formatted := Format(Parse("chik/api.chik", nested)); !strings.Contains(formatted, "= [[\"a\"], [\"b\"]]") {
		t.Errorf("nested list: %q", formatted)
	}
	names := chikOperations + "      o(m: { null: string } optional = { null: \"x\" }) one_of(null: [m]) -> {}\n    }\n  }\n}\n"
	data, err := ToYAML(Parse("chik/api.chik", names))
	if err != nil || !strings.Contains(string(data), `{"null": "x"}`) || !strings.Contains(string(data), `"null": ["m"]`) {
		t.Errorf("rendered = %q, %v", data, err)
	}
	source := yamlOperations + "      o:\n        input:\n          a: {type: string, optional: true, default: \"\\a\\v\\0\"}"
	if _, diagnostics := Convert("api", []byte(source)); len(diagnostics) != 0 {
		t.Errorf("control characters: %+v", diagnostics)
	}
}
