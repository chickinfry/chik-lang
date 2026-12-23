package chiklang

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// fieldDiagnostics lists what Parse reports inside streams and events, as path
// and message.
func fieldDiagnostics(file *File) []string {
	var out []string
	for _, d := range file.Diagnostics {
		if strings.HasPrefix(d.Path, "streams.") || strings.HasPrefix(d.Path, "events.") {
			out = append(out, d.Path+": "+d.Message)
		}
	}
	return out
}

func numberedFields(count int, typ string) string {
	fields := make([]string, count)
	for i := range fields {
		fields[i] = fmt.Sprintf("f_%d: %s", i, typ)
	}
	return "{ " + strings.Join(fields, ", ") + " }"
}

// The stream and event checks refuse the name Page, so nothing they report may
// depend on what a declared Page holds: not its own errors, not those of its
// siblings, and not those of the streams and events around it. Half is about
// 10 MiB of YAML for one event, and Whole is more than the limit.
func TestChecksIgnoreWhatPageDeclares(t *testing.T) {
	const (
		uses  = "{ p: Page, list: Page[], alias: A, alias_list: A[] }"
		after = "streams {\n  s { retention_days: 1; fields: { p: Page, list: Page[], alias: A, alias_list: A[], BadName: string } }\n}\n" +
			"analytics {\n  events {\n" +
			"    ev1 { from: [\"app\"]; fields: " + uses + " }\n" +
			"    ev2 { from: [\"app\"]; fields: Half }\n" +
			"    ev3 { from: [\"app\"]; fields: { Bad: string } }\n  }\n}\n"
	)
	var want []string
	for _, at := range []struct{ path, kind string }{{"streams.s.fields", "stream"}, {"events.ev1.fields", "analytics event"}} {
		for _, field := range []struct{ name, list string }{{"p", ""}, {"list", "list"}, {"alias", ""}, {"alias_list", "list"}} {
			message := fmt.Sprintf("unsupported %s field type %q", at.kind, "Page")
			if field.list != "" {
				message = at.kind + " list fields must declare object items"
			}
			want = append(want, at.path+"."+field.name+": "+message)
		}
	}
	want = append(want,
		"streams.s.fields.BadName: field name \"BadName\" must be a lower_snake_case identifier of at most 32 characters",
		"events.ev3.fields.Bad: field name \"Bad\" must be a lower_snake_case identifier")

	tower := branchingTower(6, "{ x: string }") +
		"  Half = { f_0: T1, f_1: T1, f_2: T1, f_3: T1 }\n" +
		"  Whole = { f_0: T1, f_1: T1, f_2: T1, f_3: T1, f_4: T1, f_5: T1, f_6: T1 }\n"
	for _, page := range []string{
		"{ a: id }",
		numberedFields(129, "string"),
		"Half",
		"Whole",
		"{ a: Page }",
		"{ a: Page, big: Whole }",
		"A",
	} {
		source := "types {\n" + tower + "  A = Page\n  Page = " + page + "\n}\n" + after
		got := fieldDiagnostics(Parse("chik/api.chik", source))
		if !reflect.DeepEqual(sorted(got), sorted(want)) {
			t.Errorf("Page = %.40s:\n got %s\nwant %s", page, strings.Join(sorted(got), "\n     "), strings.Join(sorted(want), "\n     "))
		}
	}
}

func sorted(lines []string) []string {
	out := slices.Clone(lines)
	slices.Sort(out)
	return out
}

// The nullable markers in front of Page count as in any other chain, also when
// the chain goes round.
func TestParseCountsMarkersInFrontOfPage(t *testing.T) {
	for _, tc := range []struct{ types, field string }{
		{"A = Page?\n  Page = A", "A?"},
		{"A = B?\n  B = Page?\n  Page = A", "A"},
		{"A = B?\n  B = Page?\n  Page = { x: string }", "A"},
	} {
		source := "types {\n  " + tc.types + "\n}\nstreams { s { retention_days: 1; fields: { x: " + tc.field + " } } }\n"
		got := fieldDiagnostics(Parse("chik/api.chik", source))
		want := []string{"streams.s.fields.x: unsupported stream field type"}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%q: got %v, want %v", tc.types, got, want)
		}
	}
}

// Services write a declared Page like any other type, and refuse one that goes
// round rather than following it for ever.
func TestToYAMLRefusesCyclicPage(t *testing.T) {
	for _, types := range []string{
		"Page = Page",
		"Page = A\n  A = Page",
		"Page = A?\n  A = B\n  B = Page",
		"Page = Page[]",
		"A = Page\n  Page = A[]",
		"Page = { a: Page }",
		"Page = { a: A }\n  A = Page",
	} {
		source := "types {\n  " + types + "\n}\nservices { s { operations { op(v: Page) -> { ok: string } } } }\n"
		_, err := ToYAML(Parse("chik/api.chik", source))
		var refused *Error
		if !errors.As(err, &refused) || refused.Diagnostics[0].Code != CodeConvertUnsupported {
			t.Errorf("%q: err = %v", types, err)
		}
	}
}

// A stream with more fields than one may have is still checked to the end, so a
// record it shares is not taken as checked before all of it was read.
func TestCheckReadsSharedRecordPastTheFieldLimit(t *testing.T) {
	shared := numberedFields(50, "string")
	source := "types {\n  Shared = " + strings.TrimSuffix(shared, " }") + ", Bad: string }\n" +
		"  Wide = " + numberedFields(100, "string") + "\n  Loop = { again: Loop }\n}\n" +
		"streams {\n  s1 { retention_days: 1; fields: { pad: Wide, shared: Shared, loop: Loop } }\n" +
		"  s2 { retention_days: 1; fields: { shared: Shared } }\n}\n"
	got := fieldDiagnostics(Parse("chik/api.chik", source))
	want := []string{
		"streams.s1.fields.shared.fields.Bad: field name \"Bad\" must be a lower_snake_case identifier of at most 32 characters",
		"streams.s1.fields: total field count exceeds 128",
	}
	if !reflect.DeepEqual(sorted(got), sorted(want)) {
		t.Errorf("got %v, want %v", got, want)
	}
}

// Only fields that may be written count toward the file limit, so a stream or
// event with an error, however much it names, changes nothing about the others.
func TestChecksLeaveRefusedFieldsOutOfTheLimit(t *testing.T) {
	// Half is about 10 MiB of YAML for one event: two of them pass the limit.
	types := "types {\n" + branchingTower(6, "{ x: string }") + "  Half = { f_0: T1, f_1: T1, f_2: T1, f_3: T1 }\n}\n"
	for _, refused := range []string{
		"{ big: Half, Bad: string }",
		"{ big: Half, missing: Missing }",
		"{ big: Half, again: Missing[] }",
	} {
		source := types + "analytics {\n  events {\n    ev1 { from: [\"app\"]; fields: " + refused + " }\n    ev2 { from: [\"app\"]; fields: Half }\n  }\n}\n"
		for _, d := range Parse("chik/api.chik", source).Diagnostics {
			if d.Code == CodeTypeExpansionTooLarge || strings.HasPrefix(d.Path, "events.ev2") {
				t.Errorf("%s: %s: %s", refused, d.Path, d.Message)
			}
		}
	}
}
