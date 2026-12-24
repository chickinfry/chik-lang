package chiklang

import (
	"errors"
	"fmt"
	"reflect"
	"runtime/debug"
	"strings"
	"testing"
)

const (
	stringStream = "streams {\n  s {\n    retention_days: 1\n    fields: { note: %s }\n  }\n}\n"
	stringEvent  = "analytics {\n  events {\n    ev {\n      from: [\"app\"]\n      fields: { note: %s }\n    }\n  }\n}\n"
	stringOp     = "services { s { operations { op(note: %s) -> {} } } }\n"
)

// onlyRefusal returns the one diagnostic ToYAML refuses a file with.
func onlyRefusal(t *testing.T, file *File) Diagnostic {
	t.Helper()
	data, err := ToYAML(file)
	var chikErr *Error
	if !errors.As(err, &chikErr) || len(chikErr.Diagnostics) != 1 {
		t.Fatalf("want one diagnostic, got %v and:\n%s", err, data)
	}
	return chikErr.Diagnostics[0]
}

// A name the language keeps never stands for a declaration, so the checks,
// the sizes, and the converter read it the same way and the declaration is
// refused where it is written. These files once ran the converter into itself.
func TestToYAMLRefusesLanguageTypeNames(t *testing.T) {
	defer debug.SetMaxStack(debug.SetMaxStack(8 << 20))
	for _, name := range []string{"string", "id", "timestamp", "json", "map", "union"} {
		for _, types := range []string{
			// A cycle through the name itself, directly and through an alias.
			"types {\n  " + name + " = { a: " + name + " }\n}\n",
			"types {\n  A = " + name + "\n  " + name + " = { a: A }\n}\n",
			"types {\n  " + name + " = " + name + "\n}\n",
			// No cycle, and fields a stream may not have.
			"types {\n  " + name + " = { bad_default: id optional = \"x\", constructor: json }\n}\n",
		} {
			for _, use := range []string{stringStream, stringEvent, stringOp} {
				for _, typ := range []string{name, "A"} {
					if typ == "A" && !strings.Contains(types, "A = ") {
						continue
					}
					source := types + fmt.Sprintf(use, typ)
					file := Parse("chik/api.chik", source)
					d := onlyRefusal(t, file)
					line := strings.Split(source, "\n")[d.Range.Start.Line-1]
					if d.Code != CodeInvalidName || d.Path != "types."+name || !strings.Contains(line, name+" = ") {
						t.Fatalf("%q: diagnostic = %+v, want %s at the declaration", source, d, CodeInvalidName)
					}
				}
			}
		}
	}
}

// Page may be declared. An operation reads the declaration; a stream or event
// field refuses the name, also through an alias.
func TestToYAMLDeclaredPage(t *testing.T) {
	types := "types { Page = { a: id }\n A = Page }\n"
	data, err := ToYAML(parseClean(t, types+fmt.Sprintf(stringOp, "A")))
	if err != nil || !strings.Contains(string(data), "note: {type: object, fields: {a: {type: id}}}") {
		t.Fatalf("an operation reads the declared Page: %v\n%s", err, data)
	}
	for _, use := range []string{stringStream, stringEvent} {
		for _, typ := range []string{"Page", "A", "A[]", "{ inner: A }"} {
			d := onlyRefusal(t, Parse("chik/api.chik", types+fmt.Sprintf(use, typ)))
			if d.Code != CodeOutsideBeta {
				t.Errorf("%s: diagnostic = %+v, want %s", typ, d, CodeOutsideBeta)
			}
		}
	}
}

// What a check reports comes from the declaration, so it is reported once, at
// the path of the first use in the source, however many paths lead there. Both
// Parse and ToYAML say the same.
func TestCheckReportsEachDeclarationOnce(t *testing.T) {
	var streams strings.Builder
	streams.WriteString("types {\n  R = { in: B }\n  B = { Bad: string }\n}\nstreams {\n")
	for i := 0; i < 64; i++ {
		fmt.Fprintf(&streams, "  s%d { retention_days: 1; fields: R }\n", i)
	}
	streams.WriteString("}\n")
	leaf := "{ Bad: string }"
	first := "events.ev.fields" + strings.Repeat(".f_0.fields", 7)
	event := "analytics { events { ev { from: [\"app\"]; fields: T0 } } }\n"
	for _, tc := range []struct {
		name, source string
		paths        []string
	}{
		{"event tower", "types {\n" + branchingTower(6, leaf) + "}\n" + event, []string{first + ".Bad"}},
		{"two problems in a leaf", "types {\n" + branchingTower(5, "{ Bad: string, Worse: string }") + "}\n" + event,
			[]string{first + ".Bad", first + ".Worse"}},
		{"two events naming one record", "types { R = { Bad: string } }\n" +
			"analytics { events { b { from: [\"app\"]; fields: R }\n a { from: [\"app\"]; fields: R } } }\n",
			[]string{"events.b.fields.Bad"}},
		{"many streams naming one record", streams.String(), []string{"streams.s0.fields.in.fields.Bad"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var file *File
			if used := allocated(func() { file = Parse("chik/api.chik", tc.source) }); used > 1<<20 {
				t.Errorf("Parse allocated %d bytes, want under 1 MiB", used)
			}
			paths := func(diagnostics []Diagnostic) []string {
				var out []string
				for _, d := range diagnostics {
					out = append(out, d.Path)
				}
				return out
			}
			if got := paths(file.Diagnostics); !reflect.DeepEqual(got, tc.paths) {
				t.Errorf("Parse paths = %v, want %v", got, tc.paths)
			}
			var err error
			used := allocated(func() { _, err = ToYAML(file) })
			var chikErr *Error
			if !errors.As(err, &chikErr) {
				t.Fatalf("ToYAML = %v, want diagnostics", err)
			}
			if got := paths(chikErr.Diagnostics); !reflect.DeepEqual(got, tc.paths) {
				t.Errorf("ToYAML paths = %v, want %v", got, tc.paths)
			}
			if used > 1<<20 {
				t.Errorf("ToYAML allocated %d bytes, want under 1 MiB", used)
			}
		})
	}
}

// A record checked near the top is checked again where it is used deeper, since
// only there does what it holds pass the nesting limit.
func TestCheckFindsNestingThroughSharedRecord(t *testing.T) {
	var types strings.Builder
	types.WriteString("types {\n  R = { shallow: S, deep: D1 }\n")
	for i := 1; i < 6; i++ {
		next := i + 1
		fmt.Fprintf(&types, "  D%d = { n: D%d }\n", i, next)
	}
	types.WriteString("  D6 = { n: S }\n  S = { inner: U }\n  U = { x: string }\n}\n")
	for _, use := range []string{
		"analytics { events { ev { from: [\"app\"]; fields: R } } }\n",
		"streams { s { retention_days: 1; fields: R } }\n",
	} {
		file := Parse("chik/api.chik", types.String()+use)
		if len(file.Diagnostics) != 1 || file.Diagnostics[0].Message != fmt.Sprintf("nesting depth exceeds %d", maxStreamFieldDepth) {
			t.Fatalf("diagnostics = %+v, want the nesting limit", file.Diagnostics)
		}
		if path := file.Diagnostics[0].Path; !strings.Contains(path, ".deep.") {
			t.Errorf("path = %q, want the deep use", path)
		}
	}
}

// A list holds itself only when its element leads back to the field's own
// aliases before any nullable marker or name of the language. Otherwise the
// element is simply not an object, and Parse says so.
func TestParseSeparatesNonObjectItemsFromSelfReference(t *testing.T) {
	for _, tc := range []struct {
		types, field string
		notObject    bool
	}{
		{"A = X[]\n  X = A?", "A", true},
		{"A = X[]\n  X = Y?\n  Y = A", "A", true},
		{"B = Page[]\n  Page = B?", "B", true},
		{"A = B?\n  B = X[]\n  X = A", "A", false},
		{"A = B\n  B = X[]\n  X = A", "A", false},
		{"A = X[]\n  X = A", "A", false},
	} {
		source := "types {\n  " + tc.types + "\n}\nanalytics {\n  events {\n    ev { from: [\"app\"]; fields: { d: " + tc.field + " } }\n  }\n}\n"
		file := Parse("chik/api.chik", source)
		found := false
		for _, diagnostic := range file.Diagnostics {
			found = found || diagnostic.Code == CodeOutsideBeta && diagnostic.Path == "events.ev.fields.d"
		}
		if found != tc.notObject {
			t.Errorf("%q: non-object item reported = %v, want %v: %v", tc.types, found, tc.notObject, file.Diagnostics)
		}
		if _, err := ToYAML(file); err == nil {
			t.Errorf("%q: ToYAML accepted it", tc.types)
		}
	}
}

// A record first read too deep to be checked to the bottom is checked again by
// a shallower use, which still reaches the problem the limit hid.
func TestCheckReadsPastAnEarlierTruncatedUse(t *testing.T) {
	declarations := "types {\n  Leaf = { bad: Missing }\n  Mid = { m: { n: { leaf: Leaf } } }\n  Deep = { a: { b: { c: { d: { e: { f: { mid: Mid } } } } } } }\n}\n"
	for _, use := range []string{
		"streams {\n  s { retention_days: 1; fields: { deep: Deep, mid: Mid } }\n}\n",
		"analytics {\n  events {\n    ev { from: [\"app\"]; fields: { deep: Deep, mid: Mid } }\n  }\n}\n",
	} {
		_, err := ToYAML(Parse("chik/api.chik", declarations+use))
		var refused *Error
		if !errors.As(err, &refused) {
			t.Fatalf("%q: %v", use, err)
		}
		var limit, hidden bool
		for _, diagnostic := range refused.Diagnostics {
			limit = limit || strings.Contains(diagnostic.Message, "nesting depth exceeds")
			hidden = hidden || diagnostic.Code == CodeUnknownType
		}
		if !limit || !hidden {
			t.Errorf("%q: depth limit %v, hidden problem %v: %v", use, limit, hidden, refused.Diagnostics)
		}
	}
}
