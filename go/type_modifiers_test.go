package chiklang

import (
	"strings"
	"testing"
)

// Sixty markers are far past what a parser that revisits earlier modifiers at
// every new one can finish.
func TestParseEndsOnLongModifierChains(t *testing.T) {
	const (
		types     = "types { N = %s }\n"
		operation = "services { s { operations { op(x: %s) -> {} } } }\n"
		stream    = "streams { s { retention_days: 1; fields: { note: %s } } }\n"
		event     = "analytics { events { ev { from: [\"app\"]; fields: { note: %s } } } }\n"
	)
	optional := strings.Repeat("?", 60)
	for _, tc := range []struct {
		name, source, typ, code, path string
	}{
		{"named type", types, "string" + optional, CodeInvalidModifier, "types.N"},
		{"operation input", operation, "string" + optional, CodeInvalidModifier, "services.s.op.x"},
		{"stream field", stream, "string" + optional, CodeOutsideBeta, "streams.s.fields.note"},
		{"event field", event, "string" + optional, CodeOutsideBeta, "events.ev.fields.note"},
		{"list markers", operation, "{ a: string }" + strings.Repeat("[]", 60), "", ""},
		{"alternating markers", operation, "{ a: string }" + strings.Repeat("[]?", 60), "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			file := Parse("chik/api.chik", strings.Replace(tc.source, "%s", tc.typ, 1))
			if tc.code == "" {
				if len(file.Diagnostics) != 0 {
					t.Fatalf("diagnostics: %+v", file.Diagnostics)
				}
				return
			}
			if len(file.Diagnostics) != 1 || file.Diagnostics[0].Code != tc.code {
				t.Fatalf("want one %s, got %+v", tc.code, file.Diagnostics)
			}
			if got := file.Diagnostics[0].Path; got != tc.path {
				t.Errorf("path = %q, want %q", got, tc.path)
			}
		})
	}
}

// A list may hold nullable items and be nullable itself; only a marker written
// twice in a row is refused, at the second one.
func TestRepeatedNullableMarker(t *testing.T) {
	if file := Parse("chik/api.chik", "types { N = { a: string?[]?, b: { c: string? }[]? } }\n"); len(file.Diagnostics) != 0 {
		t.Fatalf("diagnostics: %+v", file.Diagnostics)
	}
	for _, source := range []string{
		"types { N = { a: string?? } }\n",
		"types { N = { a: string??[] } }\n",
		"types { N = { a: string[]?? } }\n",
	} {
		file := Parse("chik/api.chik", source)
		if len(file.Diagnostics) != 1 {
			t.Fatalf("%q: diagnostics: %+v", source, file.Diagnostics)
		}
		d := file.Diagnostics[0]
		second := strings.Index(source, "??") + 2
		if d.Code != CodeInvalidModifier || d.Range.Start.Column != second || d.Range.End.Column != second+1 {
			t.Errorf("%q: diagnostic = %+v, want %s at column %d", source, d, CodeInvalidModifier, second)
		}
	}
}
