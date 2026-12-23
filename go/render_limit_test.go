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

func expansionErrorDiag(t *testing.T, err error) Diagnostic {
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

// expandedChars returns the byte count the expansion remembers for the first
// parameter of the first operation, and checks it equals the characters that
// parameter's metadata map actually writes.
func expandedChars(t *testing.T, source string) int64 {
	t.Helper()
	file := parseClean(t, source)
	operation := child(child(file.Root.Children[1], 0), 0)
	field := child(operation, 0)
	e := newExpansion(file)
	size := e.fieldSize(field)
	if size.cyclic {
		t.Fatal("test type is cyclic")
	}
	value, err := fieldYAML(file, field, "value", e)
	if err != nil {
		t.Fatal(err)
	}
	if int64(len(value)) != size.chars {
		t.Fatalf("rendered %d chars, the remembered size says %d", len(value), size.chars)
	}
	return size.chars
}

// operationChars returns the total expansion bytes the first operation's
// fields and result charge: its parameters and its result fields.
func operationChars(t *testing.T, source string) int64 {
	t.Helper()
	file := parseClean(t, source)
	operation := child(child(file.Root.Children[1], 0), 0)
	e := newExpansion(file)
	var total int64
	for _, part := range operation.Children {
		if part.Kind == NodeParam {
			total += e.fieldSize(part).chars
		}
		if part.Kind == NodeResult {
			for _, field := range part.Children {
				total += e.fieldSize(field).chars
			}
		}
	}
	return total
}

var expansionLimitMessage = fmt.Sprintf(
	"the types in this file expand to more than %d MiB of YAML",
	maxExpandedTypeChars>>20)

// A type tower that doubles at every level must stop before the fields are
// built: the size is computed once and the use is refused against it.
func TestToYAMLStopsLargeTypeExpansion(t *testing.T) {
	file := parseClean(t, towerOperations(22, 1))

	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	data, err := ToYAML(file)
	runtime.ReadMemStats(&after)

	if err == nil {
		t.Fatalf("ToYAML returned %d bytes, want an error", len(data))
	}
	if allocated := after.TotalAlloc - before.TotalAlloc; allocated > 64<<20 {
		t.Errorf("refusing allocated %d bytes, want under 64 MiB", allocated)
	}

	d := expansionErrorDiag(t, err)
	if d.File != "chik/api.chik" {
		t.Errorf("file = %q", d.File)
	}
	if want := "services.s.op0.value"; d.Path != want {
		t.Errorf("path = %q, want %q", d.Path, want)
	}
	if d.Severity != "error" || !validRange(d.Range) {
		t.Errorf("diagnostic = %+v, want an error with a one-based range", d)
	}
	if d.Message != expansionLimitMessage {
		t.Errorf("message = %q, want %q", d.Message, expansionLimitMessage)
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
	expansionErrorDiag(t, err)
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
	expandedChars(t, towerOperations(8, 1))
	perOp := operationChars(t, towerOperations(8, 1))
	data, err := ToYAML(parseClean(t, towerOperations(8, 1)))
	if err != nil || len(data) > 1<<20 {
		t.Fatalf("one operation must render small: %d bytes, %v", len(data), err)
	}

	uses := int(maxExpandedTypeChars/perOp) + 1
	if int64(uses)*perOp <= maxExpandedTypeChars {
		t.Fatalf("the fixture must exceed the limit")
	}
	_, err = ToYAML(parseClean(t, towerOperations(8, uses)))
	if err == nil {
		t.Fatalf("%d operations of %d chars each must exceed %d chars", uses, perOp, maxExpandedTypeChars)
	}
	last := uses
	last--
	d := expansionErrorDiag(t, err)
	if want := fmt.Sprintf("services.s.op%d.", last); !strings.HasPrefix(d.Path, want) {
		t.Errorf("path = %q, want the last operation %q", d.Path, want)
	}
}

// A file whose expanded types stay under the limit renders, and one more
// use of the same type does not.
func TestToYAMLTypeExpansionLimitBoundary(t *testing.T) {
	// The widest record that still renders, found exactly: the remembered
	// size of one use is the charge, so a count whose size sits under the
	// limit renders and one field more does not.
	perField := operationChars(t, wideInput(2)) - operationChars(t, wideInput(1))
	size := func(count int) int64 {
		return operationChars(t, wideInput(count))
	}
	lo, hi := int64(1), maxExpandedTypeChars/perField+2
	for lo+1 < hi {
		mid := (lo + hi) / 2
		if size(int(mid)) <= maxExpandedTypeChars {
			lo = mid
		} else {
			hi = mid
		}
	}
	fits := int(lo)

	if _, err := ToYAML(parseClean(t, wideInput(fits))); err != nil {
		t.Fatalf("%d uses fit under %d, want success: %v", fits, maxExpandedTypeChars, err)
	}
	_, err := ToYAML(parseClean(t, wideInput(fits+1)))
	if err == nil {
		t.Fatalf("%d uses exceed %d, want an error", fits+1, maxExpandedTypeChars)
	}
	d := expansionErrorDiag(t, err)
	if want := "services.s.op.value"; d.Path != want {
		t.Errorf("path = %q, want %q", d.Path, want)
	}
}

// Parse and Format never expand a type, so the same file is ordinary work
// for them.
func TestParseAndFormatIgnoreTypeExpansion(t *testing.T) {
	source := towerOperations(22, 1)
	file := Parse("chik/api.chik", source)
	formatted := Format(file)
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
// defaults, every field also has a short default. With output, the result is
// a copy of the record too.
func bigOperations(count, fields int, named, defaults, output bool) string {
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
		result := "{ ok: string }"
		if output {
			result = record.String()
		}
		fmt.Fprintf(&b, "      op%d(value: %s) -> %s\n", i, value, result)
	}
	b.WriteString("    }\n  }\n}\n")
	return b.String()
}

// A large project puts every operation of a service in one file and reaches
// hundreds of thousands of expanded fields without reusing a type inside
// another: a thousand operations that each take and return a record of a
// hundred fields are 200,000 fields. Both ways of writing it must render,
// and so does the same file with a short default on every field.
func TestToYAMLRendersLargeProjects(t *testing.T) {
	for _, tc := range []struct {
		name     string
		named    bool
		defaults bool
		output   bool
		fields   int
	}{
		{"one named type used by many operations", true, false, false, 101000},
		{"unnamed records in many operations", false, false, false, 101000},
		{"every field has a short default", true, true, false, 101000},
		{"input and output use the type", true, false, true, 200000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := bigOperations(1000, 100, tc.named, tc.defaults, tc.output)
			file := parseClean(t, source)
			data, err := ToYAML(file)
			if err != nil {
				t.Fatalf("a large ordinary file was refused: %v", err)
			}
			if got := strings.Count(string(data), "{type: string"); got != tc.fields {
				t.Errorf("rendered %d string fields, want %d", got, tc.fields)
			}
		})
	}
}

// A long default is written out at every use of its type, so its characters
// count toward the limit like every other part of the expansion.
func TestToYAMLCountsDefaultText(t *testing.T) {
	long := strings.Repeat("a", 300)
	var b strings.Builder
	b.WriteString("types {\n  Note = { text: string optional = \"" + long + "\" }\n}\n")
	b.WriteString("services {\n  s {\n    operations {\n      op(value: Note) -> { ok: string }\n    }\n  }\n}\n")
	file := parseClean(t, b.String())
	operation := child(child(file.Root.Children[1], 0), 0)
	field := child(operation, 0)
	e := newExpansion(file)
	size := e.fieldSize(field)
	value, err := fieldYAML(file, field, "value", e)
	if err != nil {
		t.Fatal(err)
	}
	if int64(len(value)) != size.chars {
		t.Fatalf("rendered %d chars, the remembered size says %d", len(value), size.chars)
	}
	// Three uses fit inside a limit of exactly three sizes; a fourth does not.
	e = newExpansion(file)
	e.limit = 3 * size.chars
	for i := 0; i < 3; i++ {
		if _, err := fieldYAML(file, field, "value", e); err != nil {
			t.Fatalf("use %d must fit: %v", i+1, err)
		}
	}
	_, err = fieldYAML(file, field, "value", e)
	expansionErrorDiag(t, err)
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
	e := newExpansion(file)
	e.limit = math.MaxInt64
	out := &yamlOut{}
	for _, block := range file.Root.Children {
		switch block.Kind {
		case NodeServicesBlock:
			if err := renderServices(file, out, block, e); err != nil {
				t.Fatal(err)
			}
		case NodeStreamsBlock:
			if err := renderStreams(file, out, block, e); err != nil {
				t.Fatal(err)
			}
		case NodeAnalyticsBlock:
			if err := renderAnalytics(file, out, block, e); err != nil {
				t.Fatal(err)
			}
		}
	}
	return out.String()
}

// chainDecls returns count alias declarations for inside a types block,
// each naming the next, optionally with the nullable marker on every link,
// and a final type expression. chainDecls(3, "string", true) is the lines
// `A0 = A1?; A1 = A2?; A2 = string?`.
func chainDecls(count int, final string, nullable bool) string {
	var b strings.Builder
	for i := 0; i < count - 1; i++ {
		if nullable {
			fmt.Fprintf(&b, "  A%d = A%d?\n", i, i+1)
		} else {
			fmt.Fprintf(&b, "  A%d = A%d\n", i, i+1)
		}
	}
	fmt.Fprintf(&b, "  A%d = %s\n", count - 1, final)
	return b.String()
}

// A nullable marker on every link of an alias chain is still one nullable
// marker in the YAML: the chain resolves once, so a leaf used by every field
// of a tower costs the same as writing `string?` there.
func TestToYAMLResolvesAliasChainsOnce(t *testing.T) {
	var b strings.Builder
	b.WriteString("types {\n")
	b.WriteString(chainDecls(200, "string?", true))
	for i := 0; i+1 < 15; i++ {
		fmt.Fprintf(&b, "  T%d = { a: T%d, b: T%d }\n", i, i+1, i+1)
	}
	b.WriteString("  T14 = { x: A0, y: A0 }\n}\n")
	b.WriteString("services {\n  s {\n    operations {\n      op(v: T0) -> { ok: string }\n    }\n  }\n}\n")
	file := parseClean(t, b.String())

	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	data, err := ToYAML(file)
	runtime.ReadMemStats(&after)
	if err != nil {
		t.Fatalf("a chain of aliases must render: %v", err)
	}
	if allocated := after.TotalAlloc - before.TotalAlloc; allocated > 64<<20 {
		t.Errorf("rendering allocated %d bytes, want under 64 MiB", allocated)
	}
	if got, want := strings.Count(string(data), "nullable: true"), 1<<15; got != want {
		t.Errorf("rendered %d nullable markers, want %d (one per leaf field)", got, want)
	}
	if len(data) > 8<<20 {
		t.Errorf("rendered %d bytes, want a small document", len(data))
	}
}

// A list element named through an alias chain resolves once; the expansion
// is identical to naming the record directly.
func TestToYAMLListAliasChainRendersIdentically(t *testing.T) {
	direct := "types {\n  Elem = { z: string }\n  Wrap = { x: Elem[], y: Elem[] }\n}\n" +
		"services {\n  s {\n    operations {\n      op(v: Wrap) -> { ok: string }\n    }\n  }\n}\n"
	chained := "types {\n" + chainDecls(60, "Elem", false) +
		"  Elem = { z: string }\n  Wrap = { x: A0[], y: A0[] }\n}\n" +
		"services {\n  s {\n    operations {\n      op(v: Wrap) -> { ok: string }\n    }\n  }\n}\n"
	want, err := ToYAML(parseClean(t, direct))
	if err != nil {
		t.Fatal(err)
	}
	got, err := ToYAML(parseClean(t, chained))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(want) {
		t.Errorf("an alias chain changed the document\nwant:\n%s\ngot:\n%s", want, got)
	}
}

// wideEvents returns count analytics events that each use the same
// 500-field named record for their fields.
func wideEvents(count int) string {
	var b strings.Builder
	var record strings.Builder
	record.WriteString("{")
	for i := 0; i < 500; i++ {
		fmt.Fprintf(&record, " f_%d: string,", i)
	}
	record.WriteString(" }")
	b.WriteString("types {\n  Big = " + record.String() + "\n}\n")
	b.WriteString("analytics {\n  events {\n")
	for i := 0; i < count; i++ {
		fmt.Fprintf(&b, "    ev_%d { from: [\"app\"]; fields: Big }\n", i)
	}
	b.WriteString("  }\n}\n")
	return b.String()
}

// Analytics events have no event or field limit of their own; the file's
// expansion limit covers them, and the refusal names the event's fields
// entry, the place the author wrote the use.
func TestToYAMLLimitsAnalyticsExpansion(t *testing.T) {
	file := parseClean(t, wideEvents(1))
	data, err := ToYAML(file)
	if err != nil {
		t.Fatalf("one event must render: %v", err)
	}
	if got := strings.Count(string(data), "{type: string"); got != 500 {
		t.Fatalf("one event rendered %d string fields, want 500", got)
	}

	// Events enough to pass the limit are refused at the event that crosses
	// it, never at the type's own declaration. Parse reports the refusal too,
	// so this file is parsed with its diagnostic expected.
	over := int(maxExpandedTypeChars/newExpansion(file).entryChars(mustRecord(t, file, "Big"))) + 1
	_, err = ToYAML(Parse("chik/api.chik", wideEvents(over)))
	d := expansionErrorDiag(t, err)
	if !strings.HasPrefix(d.Path, "events.ev_") || !strings.HasSuffix(d.Path, ".fields") {
		t.Errorf("path = %q, want the event's fields entry", d.Path)
	}
	if strings.HasPrefix(d.Path, "types.") {
		t.Errorf("path = %q must not point at the type declaration", d.Path)
	}
	if d.Range.Start.Line < 4 {
		t.Errorf("range = %+v, want a line inside the analytics block", d.Range)
	}
}

// mustRecord returns the declared record a name stands for.
func mustRecord(t *testing.T, file *File, name string) *Node {
	t.Helper()
	declared := declaredTypes(file)
	if declared[name] == nil {
		t.Fatalf("type %q is not declared", name)
	}
	return innerType(declared[name])
}

// A stream's fields entry that names a type wider than a stream may hold is
// refused with the one field-count error at the entry, before its fields are
// walked. This file is 465 bytes; before the check the walk it stood in for
// took seconds and hundreds of megabytes in Parse alone.
func TestParseLimitsStreamFieldExpansion(t *testing.T) {
	var b strings.Builder
	b.WriteString("types {\n")
	for i := 0; i+1 < 8; i++ {
		fmt.Fprintf(&b, "  T%d = { f_0: T%d, f_1: T%d, f_2: T%d, f_3: T%d, f_4: T%d }\n", i, i+1, i+1, i+1, i+1, i+1)
	}
	b.WriteString("  T7 = { x: string }\n}\n")
	b.WriteString("streams { s { retention_days: 1; fields: T0 } }\n")

	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	file := Parse("chik/api.chik", b.String())
	runtime.ReadMemStats(&after)

	if allocated := after.TotalAlloc - before.TotalAlloc; allocated > 16<<20 {
		t.Errorf("Parse allocated %d bytes, want under 16 MiB", allocated)
	}
	var streamDiags int
	for _, d := range file.Diagnostics {
		if strings.HasPrefix(d.Path, "streams.") {
			streamDiags++
			if d.Path != "streams.s.fields" {
				t.Errorf("path = %q, want the fields entry", d.Path)
			}
			if want := fmt.Sprintf("total field count exceeds %d", maxStreamFields); d.Message != want {
				t.Errorf("message = %q, want %q", d.Message, want)
			}
		}
	}
	if streamDiags != 1 {
		t.Errorf("stream produced %d diagnostics, want the one field-count error", streamDiags)
	}
}

// An analytics event's fields entry that names a type too large for the file
// is refused in Parse the same way: the check sees the remembered size and
// reports the expansion error at the entry without walking the fields.
func TestParseLimitsAnalyticsExpansion(t *testing.T) {
	var b strings.Builder
	b.WriteString("types {\n")
	for i := 0; i+1 < 8; i++ {
		fmt.Fprintf(&b, "  T%d = { a: T%d, b: T%d, c: T%d, d: T%d, e: T%d, f: T%d, g: T%d, h: T%d, i: T%d, j: T%d }\n",
			i, i+1, i+1, i+1, i+1, i+1, i+1, i+1, i+1, i+1, i+1)
	}
	b.WriteString("  T7 = { x: string }\n}\n")
	b.WriteString("analytics { events { ev { from: [\"app\"]; fields: T0 } } }\n")

	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	file := Parse("chik/api.chik", b.String())
	runtime.ReadMemStats(&after)

	if allocated := after.TotalAlloc - before.TotalAlloc; allocated > 16<<20 {
		t.Errorf("Parse allocated %d bytes, want under 16 MiB", allocated)
	}
	var expansionDiags int
	for _, d := range file.Diagnostics {
		if d.Code == CodeTypeExpansionTooLarge {
			expansionDiags++
			if d.Path != "events.ev.fields" {
				t.Errorf("path = %q, want the event's fields entry", d.Path)
			}
		}
	}
	if expansionDiags != 1 {
		t.Errorf("got %d expansion diagnostics, want one", expansionDiags)
	}
}

// When a services block has nearly spent the limit, a streams fields entry
// that pushes past it reports the refusal at the entry, the place the author
// wrote the use, not inside the types block.
func TestToYAMLStreamExpansionErrorPointsAtUse(t *testing.T) {
	var b strings.Builder
	var record, streamRecord strings.Builder
	record.WriteString("{")
	for i := 0; i < 100; i++ {
		fmt.Fprintf(&record, " f_%d: string,", i)
	}
	record.WriteString(" }")
	streamRecord.WriteString("{")
	for i := 0; i < maxStreamFields; i++ {
		fmt.Fprintf(&streamRecord, " g_%d: string,", i)
	}
	streamRecord.WriteString(" }")
	b.WriteString("types {\n  Wide = " + record.String() + "\n  Payload = " + streamRecord.String() + "\n}\n")
	oneOp := b.String() + "services {\n  s {\n    operations {\n      op(value: Wide) -> { ok: string }\n    }\n  }\n}\n"
	perOp := operationChars(t, oneOp)
	// The operations fit under the limit exactly. What remains is smaller
	// than one operation's charge, which is smaller than the stream's
	// 128-field entry, so the entry is the use refused.
	fits := int(maxExpandedTypeChars / perOp)
	b.WriteString("services {\n  s {\n    operations {\n")
	for i := 0; i < fits; i++ {
		fmt.Fprintf(&b, "      op%d(value: Wide) -> { ok: string }\n", i)
	}
	b.WriteString("    }\n  }\n}\n")
	b.WriteString("streams { my_stream { retention_days: 7; fields: Payload } }\n")

	_, err := ToYAML(parseClean(t, b.String()))
	d := expansionErrorDiag(t, err)
	if want := "streams.my_stream.fields"; d.Path != want {
		t.Errorf("path = %q, want %q", d.Path, want)
	}
	if strings.HasPrefix(d.Path, "types.") {
		t.Errorf("path = %q must not point at the type declaration", d.Path)
	}
}
