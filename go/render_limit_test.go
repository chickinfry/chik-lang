package chiklang

import (
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// typeTower returns a types block where every level but the last has two
// fields of the next one, so a use of T0 grows four times per level.
func typeTower(levels int) string {
	var b strings.Builder
	b.WriteString("types {\n")
	for i := 0; i+1 < levels; i++ {
		fmt.Fprintf(&b, "  T%d = { a: T%d, b: T%d }\n", i, i+1, i+1)
	}
	top := levels
	top--
	fmt.Fprintf(&b, "  T%d = { x: string, y: string }\n", top)
	b.WriteString("}\n")
	return b.String()
}

// towerOperations returns the tower followed by count operations that each
// take T0 as their only input.
func towerOperations(levels, count int) string {
	var b strings.Builder
	b.WriteString(typeTower(levels))
	b.WriteString("services {\n  s {\n    operations {\n")
	for i := 0; i < count; i++ {
		fmt.Fprintf(&b, "      op%d(value: T0) -> { ok: string }\n", i)
	}
	b.WriteString("    }\n  }\n}\n")
	return b.String()
}

// wideInput returns the tower of 8 levels with one operation whose input
// names a record of count T0 fields.
func wideInput(count int) string {
	var b strings.Builder
	b.WriteString(typeTower(8)[:len(typeTower(8))-2])
	b.WriteString("  Wide = {")
	for i := 0; i < count; i++ {
		fmt.Fprintf(&b, " f%d: T0,", i)
	}
	b.WriteString(" }\n}\n")
	b.WriteString("services {\n  s {\n    operations {\n      op(value: Wide) -> { ok: string }\n    }\n  }\n}\n")
	return b.String()
}

func expansionError(t *testing.T, err error) Diagnostic {
	t.Helper()
	var chikErr *Error
	if !errors.As(err, &chikErr) || len(chikErr.Diagnostics) != 1 {
		t.Fatalf("want one diagnostic, got %v", err)
	}
	d := chikErr.Diagnostics[0]
	if d.Code != CodeTypeExpansionTooLarge {
		t.Fatalf("code = %s, want %s (%s)", d.Code, CodeTypeExpansionTooLarge, d.Message)
	}
	return d
}

func parseClean(t *testing.T, source string) *File {
	t.Helper()
	file := Parse("chik/api.chik", source)
	if len(file.Diagnostics) != 0 {
		t.Fatalf("diagnostics: %+v", file.Diagnostics)
	}
	return file
}

// expandedFields renders the first parameter of the first operation and
// returns the fields its expansion wrote.
func expandedFields(t *testing.T, source string) int {
	t.Helper()
	file := parseClean(t, source)
	operation := child(child(file.Root.Children[1], 0), 0)
	budget := &typeBudget{limit: math.MaxInt}
	if _, err := fieldYAML(file, child(operation, 0), "value", declaredTypes(file), budget); err != nil {
		t.Fatal(err)
	}
	return budget.used
}

// A type tower that doubles at every level must stop early, before the
// fields are built. Without the limit, 22 levels took about 20 seconds and
// 300 MB for an input of 625 bytes. At this limit refusing takes about
// 0.3 s and 17 MB.
func TestToYAMLStopsLargeTypeExpansion(t *testing.T) {
	file := parseClean(t, towerOperations(22, 1))

	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	start := time.Now()
	data, err := ToYAML(file)
	elapsed := time.Since(start)
	runtime.ReadMemStats(&after)

	if err == nil {
		t.Fatalf("ToYAML returned %d bytes, want an error", len(data))
	}
	if allocated := after.TotalAlloc - before.TotalAlloc; allocated > 64<<20 {
		t.Errorf("refusing allocated %d bytes, want under 64 MiB", allocated)
	}
	if elapsed > 5*time.Second {
		t.Errorf("refusing took %s, want well under 5s", elapsed)
	}

	d := expansionError(t, err)
	if d.File != "chik/api.chik" {
		t.Errorf("file = %q", d.File)
	}
	if want := "services.s.op0.value"; d.Path != want {
		t.Errorf("path = %q, want %q", d.Path, want)
	}
	if d.Severity != "error" || !validRange(d.Range) {
		t.Errorf("diagnostic = %+v, want an error with a one-based range", d)
	}
	if want := fmt.Sprintf("the types in this file expand to more than %d fields", maxExpandedTypeFields); d.Message != want {
		t.Errorf("message = %q, want %q", d.Message, want)
	}
	if _, ok := LookupExplanation(d.Code); !ok {
		t.Errorf("%s has no explanation", d.Code)
	}
}

func TestToYAMLWithSourceMapStopsLargeTypeExpansion(t *testing.T) {
	file := parseClean(t, towerOperations(22, 1))
	data, sources, err := ToYAMLWithSourceMap(file)
	if err == nil {
		t.Fatalf("ToYAMLWithSourceMap returned %d bytes, want an error", len(data))
	}
	expansionError(t, err)
	if data != nil {
		t.Errorf("document = %d bytes, want nil", len(data))
	}
	if _, ok := sources.At(1, 1); ok {
		t.Errorf("a refused document still resolves positions")
	}
}

// Each operation is small enough on its own. The limit is for the whole
// file, so spreading the same types over operations must not get through.
func TestToYAMLTypeExpansionLimitIsPerFile(t *testing.T) {
	perUse := expandedFields(t, towerOperations(8, 1))
	data, err := ToYAML(parseClean(t, towerOperations(8, 1)))
	if err != nil || len(data) > 1<<20 {
		t.Fatalf("one operation must render small: %d bytes, %v", len(data), err)
	}

	uses := maxExpandedTypeFields/perUse + 1
	if uses*perUse <= maxExpandedTypeFields {
		t.Fatalf("the fixture must exceed the limit")
	}
	_, err = ToYAML(parseClean(t, towerOperations(8, uses)))
	if err == nil {
		t.Fatalf("%d operations of %d fields each must exceed %d fields", uses, perUse, maxExpandedTypeFields)
	}
	last := uses
	last--
	d := expansionError(t, err)
	if want := fmt.Sprintf("services.s.op%d.value", last); d.Path != want {
		t.Errorf("path = %q, want the last operation %q", d.Path, want)
	}
}

// A file whose expanded types stay under the limit renders, and one more
// use of the same type does not.
func TestToYAMLTypeExpansionLimitBoundary(t *testing.T) {
	perField := expandedFields(t, wideInput(1))
	fits := maxExpandedTypeFields / perField
	if (fits+1)*perField <= maxExpandedTypeFields {
		t.Fatalf("%d uses of %d fields do not straddle the limit", fits, perField)
	}

	data, err := ToYAML(parseClean(t, wideInput(fits)))
	if err != nil {
		t.Fatalf("%d uses of %d fields fit under %d, want success: %v", fits, perField, maxExpandedTypeFields, err)
	}
	if fields := strings.Count(string(data), "{type: ") - fits; fields > maxExpandedTypeFields {
		t.Errorf("rendered %d expanded fields, want at most %d", fields, maxExpandedTypeFields)
	}
	_, err = ToYAML(parseClean(t, wideInput(fits+1)))
	if err == nil {
		t.Fatalf("%d uses of %d fields exceed %d, want an error", fits+1, perField, maxExpandedTypeFields)
	}
	d := expansionError(t, err)
	if want := "services.s.op.value"; d.Path != want {
		t.Errorf("path = %q, want %q", d.Path, want)
	}
}

// Parse and Format never expand a type, so the same file is ordinary work
// for them.
func TestParseAndFormatIgnoreTypeExpansion(t *testing.T) {
	source := towerOperations(22, 1)
	start := time.Now()
	file := Parse("chik/api.chik", source)
	formatted := Format(file)
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Errorf("Parse and Format took %s", elapsed)
	}
	if len(file.Diagnostics) != 0 {
		t.Fatalf("diagnostics: %+v", file.Diagnostics)
	}
	if !strings.Contains(formatted, "T21 = { x: string, y: string }") {
		t.Fatalf("Format lost the types:\n%s", formatted)
	}
}

// bigOperations returns count operations whose input is a record of fields
// fields. With named, one declared type holds the record and every operation
// names it. Without, every operation writes the record out itself. With
// defaults, every field also has a short default.
func bigOperations(count, fields int, named, defaults bool) string {
	var b strings.Builder
	var record strings.Builder
	record.WriteString("{")
	for i := 0; i < fields; i++ {
		if defaults {
			fmt.Fprintf(&record, " f%d: string optional = \"set\",", i)
		} else {
			fmt.Fprintf(&record, " f%d: string,", i)
		}
	}
	record.WriteString(" }")
	if named {
		b.WriteString("types {\n  Big = " + record.String() + "\n}\n")
	}
	b.WriteString("services {\n  s {\n    operations {\n")
	for i := 0; i < count; i++ {
		value := record.String()
		if named {
			value = "Big"
		}
		fmt.Fprintf(&b, "      op%d(value: %s) -> { ok: string }\n", i, value)
	}
	b.WriteString("    }\n  }\n}\n")
	return b.String()
}

// A large project puts every operation of a service in one file and reaches
// the limit without reusing a type inside another: a thousand operations that
// each take a record of a hundred fields are 101000 fields. Both ways of
// writing it must render, and so does the same file with a short default on
// every field, which must stay at one field each. All cases finish in a few
// seconds together, most of it in the unnamed one, whose source is 1.3 MB.
func TestToYAMLRendersLargeProjects(t *testing.T) {
	for _, tc := range []struct {
		name     string
		named    bool
		defaults bool
		fields   int
	}{
		{"one named type used by many operations", true, false, 101000},
		{"unnamed records in many operations", false, false, 101000},
		{"every field has a short default", true, true, 101000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := bigOperations(1000, 100, tc.named, tc.defaults)
			file := parseClean(t, source)
			start := time.Now()
			data, err := ToYAML(file)
			if elapsed := time.Since(start); elapsed > 5*time.Second {
				t.Errorf("rendering took %s", elapsed)
			}
			if err != nil {
				t.Fatalf("a large ordinary file was refused: %v", err)
			}
			if got := strings.Count(string(data), "{type: string"); got != tc.fields {
				t.Errorf("rendered %d string fields, want %d", got, tc.fields)
			}
		})
	}
}

// A field name or default counts one field more for each fieldCharsPerField
// characters past the first fieldCharsPerField, so long text written at every
// use of a type is bounded together with the number of fields.
func TestToYAMLCountsLongFieldText(t *testing.T) {
	long := strings.Repeat("a", 3*fieldCharsPerField)
	var b strings.Builder
	b.WriteString("types {\n  Note = { text: string optional = \"" + long + "\" }\n}\n")
	b.WriteString("services {\n  s {\n    operations {\n")
	for i := 0; i < 4; i++ {
		b.WriteString("      op(value: Note) -> { ok: string }\n")
	}
	b.WriteString("    }\n  }\n}\n")
	file := parseClean(t, b.String())
	types := declaredTypes(file)
	operation := child(child(file.Root.Children[1], 0), 0)
	// One field, and a default two field lengths past the first once quoted:
	// three fields per use.
	budget := &typeBudget{limit: 9}
	for i := 0; i < 3; i++ {
		if _, err := fieldYAML(file, child(operation, 0), "value", types, budget); err != nil {
			t.Fatalf("use %d must fit: %v", i+1, err)
		}
	}
	if budget.used != 9 {
		t.Fatalf("three uses charged %d, want 9", budget.used)
	}
	_, err := fieldYAML(file, child(operation, 0), "value", types, budget)
	expansionError(t, err)
}

// A short default adds nothing: the field is still one field.
func TestToYAMLCountsAShortDefaultAsPartOfItsField(t *testing.T) {
	source := "types {\n  Note = { text: string optional = \"set\" }\n}\n" +
		"services {\n  s {\n    operations {\n" +
		strings.Repeat("      op(value: Note) -> { ok: string }\n", 4) +
		"    }\n  }\n}\n"
	file := parseClean(t, source)
	types := declaredTypes(file)
	operation := child(child(file.Root.Children[1], 0), 0)
	budget := &typeBudget{limit: 3}
	for i := 0; i < 3; i++ {
		if _, err := fieldYAML(file, child(operation, 0), "value", types, budget); err != nil {
			t.Fatalf("use %d must fit: %v", i+1, err)
		}
	}
	if budget.used != 3 {
		t.Fatalf("three fields with a short default charged %d, want 3", budget.used)
	}
	_, err := fieldYAML(file, child(operation, 0), "value", types, budget)
	expansionError(t, err)
}

// Sharing a type between several fields is ordinary and must keep rendering
// the same document: every .chik file in the corpus and the examples that
// declares types renders exactly as it does with the limit removed, and the
// convert cases match their YAML byte for byte.
func TestToYAMLSharedTypesRenderUnchanged(t *testing.T) {
	root := corpusRoot(t)
	cases, err := filepath.Glob(filepath.Join(root, "conformance", "*", "*", "*.chik"))
	if err != nil || len(cases) == 0 {
		t.Fatalf("no corpus cases: %v", err)
	}
	rendered := 0
	for _, path := range cases {
		source, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(source), "types {") {
			continue
		}
		file := Parse(filepath.ToSlash(path), string(source))
		if len(file.Diagnostics) != 0 {
			continue
		}
		got, err := ToYAML(file)
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		if want, err := os.ReadFile(filepath.Join(filepath.Dir(filepath.Dir(path)), "input.yml")); err == nil {
			if string(got) != string(want) {
				t.Errorf("%s differs from its YAML\nwant:\n%s\ngot:\n%s", path, want, got)
			}
		}
		if unlimited := renderUnlimited(t, file); unlimited != string(got) {
			t.Errorf("%s changed under the limit\nwant:\n%s\ngot:\n%s", path, unlimited, got)
		}
		rendered++
	}
	if rendered == 0 {
		t.Fatal("no file declares types")
	}
}

// renderUnlimited renders the whole document the way ToYAML does, with the
// limit removed.
func renderUnlimited(t *testing.T, file *File) string {
	t.Helper()
	types := declaredTypes(file)
	out := &yamlOut{}
	for _, block := range file.Root.Children {
		budget := &typeBudget{limit: math.MaxInt}
		switch block.Kind {
		case NodeServicesBlock:
			if err := renderServices(file, out, block, types, budget); err != nil {
				t.Fatal(err)
			}
		case NodeStreamsBlock:
			if err := renderStreams(file, out, block, types, budget); err != nil {
				t.Fatal(err)
			}
		case NodeAnalyticsBlock:
			if err := renderAnalytics(file, out, block, types, budget); err != nil {
				t.Fatal(err)
			}
		}
	}
	return out.String()
}
