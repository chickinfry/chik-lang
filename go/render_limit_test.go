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

// allocated returns the bytes run allocates. Bounds on it stand in for bounds
// on time, which a loaded machine would not keep.
func allocated(run func()) uint64 {
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	run()
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc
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

	var data []byte
	var err error
	used := allocated(func() { data, err = ToYAML(file) })
	if err == nil {
		t.Fatalf("ToYAML returned %d bytes, want an error", len(data))
	}
	if used > 8<<20 {
		t.Errorf("refusing allocated %d bytes, want under 8 MiB", used)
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
// the same document: the convert cases match their YAML byte for byte, and
// every corpus file renders as it does with the limit removed.
func TestToYAMLSharedTypesRenderUnchanged(t *testing.T) {
	rendered := 0
	for path, file := range cleanCorpusFiles(t) {
		got, err := ToYAML(file)
		if err != nil {
			continue
		}
		if want, err := os.ReadFile(filepath.Join(filepath.Dir(filepath.Dir(path)), "input.yml")); err == nil {
			if string(got) != string(want) {
				t.Errorf("%s differs from its YAML\nwant:\n%s\ngot:\n%s", path, want, got)
			}
		}
		if unlimited, _ := renderUnlimited(t, file); unlimited != string(got) {
			t.Errorf("%s changed under the limit\nwant:\n%s\ngot:\n%s", path, unlimited, got)
		}
		rendered++
	}
	if rendered == 0 {
		t.Fatal("no corpus file rendered")
	}
}

// The size the limit is checked against is remembered, not measured from the
// output, so it must equal the characters the expansion really writes.
func TestToYAMLChargesWhatItWrites(t *testing.T) {
	check := func(name string, file *File) int64 {
		document, charged := renderUnlimited(t, file)
		if written := expandedText(document); written != charged {
			t.Errorf("%s: charged %d characters, wrote %d", name, charged, written)
		}
		return charged
	}
	var corpus int64
	for path, file := range cleanCorpusFiles(t) {
		if _, err := ToYAML(file); err == nil {
			corpus += check(path, file)
		}
	}
	if corpus == 0 {
		t.Fatal("no corpus file expands a type")
	}
	for name, source := range map[string]string{
		"many operations":  bigOperations(1000, 100, true, true, false),
		"input and output": bigOperations(1000, 100, true, false, true),
		"nullable chain":   towerOfAliases(200, "string?", "?", "A0"),
		"list chain":       towerOfAliases(500, "{ z: string }", "", "A0[]"),
		"wide events":      wideEvents(400),
		"modifiers": "types {\n  Leaf = { a: string optional = \"q\\\"uote\", b: string? }\n" +
			"  Out = { c: string? }\n  Wrap = { one: Leaf?, many: Leaf[], inline: { d: Leaf } }\n}\n" +
			"services { s { operations { op(v: Wrap optional) -> { out: Out[]? } } } }\n" +
			"streams { s { retention_days: 1; fields: { leaf: { d: string? }, list: { e: string }[] } } }\n",
	} {
		check(name, parseClean(t, source))
	}
}

// cleanCorpusFiles parses every corpus case that has no diagnostics.
func cleanCorpusFiles(t *testing.T) map[string]*File {
	t.Helper()
	cases, err := filepath.Glob(filepath.Join(corpusRoot(t), "conformance", "*", "*", "*.chik"))
	if err != nil || len(cases) == 0 {
		t.Fatalf("no corpus cases: %v", err)
	}
	files := map[string]*File{}
	for _, path := range cases {
		source, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if file := Parse(filepath.ToSlash(path), string(source)); len(file.Diagnostics) == 0 {
			files[path] = file
		}
	}
	return files
}

// renderUnlimited renders the whole document with the limit removed and
// returns the characters charged for it.
func renderUnlimited(t *testing.T, file *File) (string, int64) {
	t.Helper()
	e := newExpansion(file)
	e.limit = math.MaxInt64
	out := &yamlOut{}
	for _, block := range file.Root.Children {
		if err := renderBlock(file, out, block, e); err != nil {
			t.Fatal(err)
		}
	}
	return out.String(), e.used
}

// expandedText counts the characters of a document that the limit covers: the
// metadata of operation fields, and the field lines of streams and events.
func expandedText(document string) int64 {
	var total int64
	block, inFields := "", false
	for _, line := range strings.SplitAfter(document, "\n") {
		if !strings.HasPrefix(line, " ") {
			block = line
		}
		switch {
		case strings.HasPrefix(block, "services:"):
			if strings.HasPrefix(line, "          ") {
				if _, value, found := strings.Cut(line, ": "); found && strings.HasPrefix(value, "{type: ") {
					total += int64(len(value) - len("\n"))
				}
			}
		case strings.HasPrefix(block, "streams:"), strings.HasPrefix(block, "events:"):
			if inFields && strings.HasPrefix(line, "      ") {
				total += int64(len(line))
				continue
			}
			inFields = line == "    fields:\n"
		}
	}
	return total
}

// chainDecls returns count alias declarations for inside a types block, each
// naming the next with suffix after it, and a final type expression.
// chainDecls(3, "string", "?") is `A0 = A1?`, `A1 = A2?`, `A2 = string`.
func chainDecls(count int, final, suffix string) string {
	var b strings.Builder
	for i := 0; i < count; i++ {
		if next := i + 1; next < count {
			fmt.Fprintf(&b, "  A%d = A%d%s\n", i, next, suffix)
		} else {
			fmt.Fprintf(&b, "  A%d = %s\n", i, final)
		}
	}
	return b.String()
}

// towerOfAliases returns a chain of count aliases used by both fields at the
// bottom of a tower, so one operation reaches the chain 32768 times.
func towerOfAliases(count int, final, suffix, use string) string {
	var b strings.Builder
	b.WriteString("types {\n" + chainDecls(count, final, suffix))
	for i := 0; i < 14; i++ {
		fmt.Fprintf(&b, "  T%d = { a: T%d, b: T%d }\n", i, i+1, i+1)
	}
	fmt.Fprintf(&b, "  T14 = { x: %s, y: %s }\n}\n", use, use)
	b.WriteString("services {\n  s {\n    operations {\n      op(v: T0) -> { ok: string }\n    }\n  }\n}\n")
	return b.String()
}

// An alias chain is followed once, however many fields end in it, and any
// number of nullable markers on the way make one in the YAML.
func TestToYAMLResolvesAliasChainsOnce(t *testing.T) {
	for _, tc := range []struct {
		name          string
		final, suffix string
		links         int
		use, direct   string
	}{
		{"nullable marker on every link", "string?", "?", 200, "A0", "string?"},
		{"list elements", "{ z: string }", "", 500, "A0[]", "{ z: string }[]"},
		{"scalar", "string", "", 500, "A0", "string"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			want, err := ToYAML(parseClean(t, towerOfAliases(1, "string", "", tc.direct)))
			if err != nil {
				t.Fatal(err)
			}
			file := parseClean(t, towerOfAliases(tc.links, tc.final, tc.suffix, tc.use))
			var got []byte
			used := allocated(func() { got, err = ToYAML(file) })
			if err != nil {
				t.Fatalf("a chain of aliases must render: %v", err)
			}
			if string(got) != string(want) {
				t.Errorf("the chain rendered %d bytes, writing the type directly renders %d", len(got), len(want))
			}
			if used > 32<<20 {
				t.Errorf("rendering allocated %d bytes, want under 32 MiB", used)
			}
			// The aliases and the fifteen records of the tower, each once,
			// though 32768 fields end in the chain.
			e := newExpansion(file)
			for _, block := range file.Root.Children {
				if err := renderBlock(file, &yamlOut{}, block, e); err != nil {
					t.Fatal(err)
				}
			}
			if want := tc.links + 15; e.followed != want {
				t.Errorf("walked %d declarations, want %d", e.followed, want)
			}
		})
	}
}

// Many list elements named through one long chain share the answer too.
func TestToYAMLListAliasChainAtManyFields(t *testing.T) {
	var b strings.Builder
	b.WriteString("types {\n" + chainDecls(1000, "{ z: string }", "") + "  W = {")
	for i := 0; i < 1000; i++ {
		fmt.Fprintf(&b, " f%d: A0[],", i)
	}
	b.WriteString(" }\n}\nservices { s { operations { op(v: W) -> { ok: string } } } }\n")
	file := parseClean(t, b.String())
	var err error
	used := allocated(func() { _, err = ToYAML(file) })
	if err != nil {
		t.Fatal(err)
	}
	if used > 8<<20 {
		t.Errorf("rendering allocated %d bytes, want under 8 MiB", used)
	}
}

// wideEvents returns count analytics events that each use the same 500 field
// named record for their fields.
func wideEvents(count int) string {
	var b strings.Builder
	b.WriteString("types {\n  Big = {")
	for i := 0; i < 500; i++ {
		fmt.Fprintf(&b, " f_%d: string,", i)
	}
	b.WriteString(" }\n}\nanalytics {\n  events {\n")
	for i := 0; i < count; i++ {
		fmt.Fprintf(&b, "    ev_%d { from: [\"app\"]; fields: Big }\n", i)
	}
	b.WriteString("  }\n}\n")
	return b.String()
}

// sharedPayloadEvents returns count events whose named fields record holds a
// hundred fields two records down.
func sharedPayloadEvents(count int) string {
	var b strings.Builder
	record := func(name, prefix, typ string) {
		fmt.Fprintf(&b, "  %s = {", name)
		for i := 0; i < 10; i++ {
			fmt.Fprintf(&b, " %s_%d: %s,", prefix, i, typ)
		}
		b.WriteString(" }\n")
	}
	b.WriteString("types {\n")
	record("L2", "c", "string")
	record("L1", "b", "L2")
	b.WriteString("  SharedPayload = {\n    wrapper: L1\n  }\n}\nanalytics {\n  events {\n")
	for i := 0; i < count; i++ {
		fmt.Fprintf(&b, "    ev_%04d { from: [\"app\"]; fields: SharedPayload }\n", i)
	}
	b.WriteString("  }\n}\n")
	return b.String()
}

// Analytics events have no event or field count of their own; the file's
// expansion limit covers them, and the refusal names the event's fields entry,
// the place the author wrote the use, once for the file.
func TestToYAMLLimitsAnalyticsExpansion(t *testing.T) {
	for _, tc := range []struct {
		name         string
		source       func(int) string
		fits, over   int
		fieldsInEach int
	}{
		{"500 top level fields", wideEvents, 400, 1400, 500},
		{"fields below a named record", sharedPayloadEvents, 1300, 8000, 100},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data, err := ToYAML(parseClean(t, tc.source(tc.fits)))
			if err != nil {
				t.Fatalf("%d events are under the limit: %v", tc.fits, err)
			}
			if got, want := strings.Count(string(data), "{type: string"), tc.fits*tc.fieldsInEach; got != want {
				t.Fatalf("rendered %d string fields, want %d", got, want)
			}

			// Parse reports the refusal too, so this file is parsed with its
			// diagnostic expected.
			file := Parse("chik/api.chik", tc.source(tc.over))
			if len(file.Diagnostics) != 1 {
				t.Fatalf("Parse reported %d diagnostics, want one", len(file.Diagnostics))
			}
			_, err = ToYAML(file)
			d := expansionErrorDiag(t, err)
			if !strings.HasPrefix(d.Path, "events.ev_") || !strings.HasSuffix(d.Path, ".fields") {
				t.Errorf("path = %q, want an event's fields entry", d.Path)
			}
			line := strings.Split(file.Source, "\n")[d.Range.Start.Line-1]
			if !strings.Contains(line, "fields: ") || !strings.HasPrefix(strings.TrimSpace(line), "ev_") {
				t.Errorf("line %d = %q, want the event that crossed the limit", d.Range.Start.Line, line)
			}
		})
	}
}

// towerAndStream returns operations that take a tower of 65532 fields and a
// stream whose named record holds five more one level down.
func towerAndStream(operations int) string {
	var b strings.Builder
	b.WriteString("types {\n  Leaf = { x: string, y: string }\n")
	for i := 0; i < 13; i++ {
		fmt.Fprintf(&b, "  T%d = { a: T%d, b: T%d }\n", i, i+1, i+1)
	}
	b.WriteString("  T13 = { a: Leaf, b: Leaf }\n")
	b.WriteString("  Five = { f1: string, f2: string, f3: string, f4: string, f5: string }\n")
	b.WriteString("  StreamPayload = {\n    sub: Five\n  }\n}\n")
	b.WriteString("services {\n  s {\n    operations {\n")
	for i := 0; i < operations; i++ {
		fmt.Fprintf(&b, "      op%d(a: T0) -> { ok: string }\n", i)
	}
	b.WriteString("    }\n  }\n}\nstreams { my_stream { retention_days: 7; fields: StreamPayload } }\n")
	return b.String()
}

// When operations have nearly spent the limit, a stream that pushes past it is
// reported at its own fields entry, not inside the types block.
func TestToYAMLStreamExpansionErrorPointsAtUse(t *testing.T) {
	file := parseClean(t, towerAndStream(2))
	if _, err := ToYAML(file); err != nil {
		t.Fatalf("two operations and the stream are under the limit: %v", err)
	}

	// Room for the operations and not one character more.
	_, charged := renderUnlimited(t, file)
	streamChars := newExpansion(file).entryChars(mustRecord(t, file, "StreamPayload"))
	e := newExpansion(file)
	e.limit = charged - streamChars
	var err error
	for _, block := range file.Root.Children {
		if err = renderBlock(file, &yamlOut{}, block, e); err != nil {
			break
		}
	}
	d := expansionErrorDiag(t, err)
	if want := "streams.my_stream.fields"; d.Path != want {
		t.Errorf("path = %q, want %q", d.Path, want)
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

// branchingTower returns eight levels of records, each holding branches fields
// of the next, ending in last.
func branchingTower(branches int, last string) string {
	var b strings.Builder
	for i := 0; i < 7; i++ {
		fmt.Fprintf(&b, "  T%d = {", i)
		for j := 0; j < branches; j++ {
			fmt.Fprintf(&b, " f_%d: T%d,", j, i+1)
		}
		b.WriteString(" }\n")
	}
	fmt.Fprintf(&b, "  T7 = %s\n", last)
	return b.String()
}

// The stream and event checks run in Parse, and so in the editor server. A
// small file whose types branch at every level must not make them walk the
// whole expansion, whether the types are cyclic or not.
func TestParseBoundsBranchingTypes(t *testing.T) {
	const (
		stream = "streams { s { retention_days: 1; fields: %s } }\n"
		event  = "analytics { events { ev { from: [\"app\"]; fields: %s } } }\n"
		cycle  = "  R = { big: T0, loop: R }\n"
	)
	for _, tc := range []struct {
		name   string
		source string
		code   string
		path   string
	}{
		{"stream wider than a stream may be", "types {\n" + branchingTower(5, "{ x: string }") + "}\n" + fmt.Sprintf(stream, "T0"), CodeOutsideBeta, "streams.s.fields"},
		{"event under the limit", "types {\n" + branchingTower(6, "{ x: string }") + "}\n" + fmt.Sprintf(event, "T0"), "", ""},
		{"event over the limit", "types {\n" + branchingTower(10, "{ x: string }") + "}\n" + fmt.Sprintf(event, "T0"), CodeTypeExpansionTooLarge, "events.ev.fields"},
		{"cyclic stream", "types {\n" + branchingTower(6, "{ x: string }") + cycle + "}\n" + fmt.Sprintf(stream, "R"), CodeOutsideBeta, ""},
		{"cyclic event", "types {\n" + branchingTower(6, "{ x: string }") + cycle + "}\n" + fmt.Sprintf(event, "R"), CodeCyclicType, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var file *File
			if used := allocated(func() { file = Parse("chik/api.chik", tc.source) }); used > 8<<20 {
				t.Errorf("Parse allocated %d bytes, want under 8 MiB", used)
			}
			if tc.code == "" {
				if len(file.Diagnostics) != 0 {
					t.Fatalf("diagnostics: %+v", file.Diagnostics)
				}
				return
			}
			found := findDiagnostic(file, tc.code)
			if found == nil {
				t.Fatalf("no %s in %+v", tc.code, file.Diagnostics)
			}
			if tc.path != "" && (found.Path != tc.path || len(file.Diagnostics) != 1) {
				t.Errorf("diagnostics = %+v, want one at %s", file.Diagnostics, tc.path)
			}
			if len(file.Diagnostics) > 4 {
				t.Errorf("got %d diagnostics", len(file.Diagnostics))
			}
		})
	}
}

// Many events naming one record measure and walk it once.
func TestParseSharesEventRecords(t *testing.T) {
	var b strings.Builder
	b.WriteString("types {\n  Big = {")
	for i := 0; i < 2000; i++ {
		fmt.Fprintf(&b, " f_%d: string,", i)
	}
	b.WriteString(" }\n}\nanalytics {\n  events {\n")
	for i := 0; i < 2000; i++ {
		fmt.Fprintf(&b, "    ev_%d { from: [\"app\"]; fields: Big }\n", i)
	}
	b.WriteString("  }\n}\n")
	var file *File
	used := allocated(func() { file = Parse("chik/api.chik", b.String()) })
	if len(file.Diagnostics) != 1 || file.Diagnostics[0].Code != CodeTypeExpansionTooLarge {
		t.Fatalf("want one expansion diagnostic, got %d", len(file.Diagnostics))
	}
	if used > 48<<20 {
		t.Errorf("Parse allocated %d bytes, want under 48 MiB", used)
	}
}

// A cyclic type has no size, so its refusal is found by walking it. What the
// walk already passed is not walked again, so a large type before the cycle
// costs no more than its declarations.
func TestToYAMLRefusesCycleAfterLargeType(t *testing.T) {
	source := typeTower(21)
	source = source[:len(source)-len("}\n")] + "  R = { big: T0, loop: R }\n}\n" +
		"services { s { operations { op(v: R) -> { ok: string } } } }\n"
	file := Parse("chik/api.chik", source)
	var err error
	used := allocated(func() { _, err = ToYAML(file) })
	var chikErr *Error
	if !errors.As(err, &chikErr) || len(chikErr.Diagnostics) != 1 {
		t.Fatalf("want one diagnostic, got %v", err)
	}
	if d := chikErr.Diagnostics[0]; d.Code != CodeConvertUnsupported || d.Message != `cyclic type "R" has no YAML form` {
		t.Errorf("diagnostic = %+v", d)
	}
	if used > 8<<20 {
		t.Errorf("refusing allocated %d bytes, want under 8 MiB", used)
	}
}
