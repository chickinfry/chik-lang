package chiklang

import (
	"errors"
	"strings"
	"testing"
)

func TestRenderStreamsBlockAndRoundTrip(t *testing.T) {
	source := `types {
  Customer = { email: string, tier: string? optional }
  Buyer = Customer
}

streams {
  orders {
    table: "order_events"
    partition_by: ["organization_id", "event_date"]
    retention_days: 90
    fields: {
      order_id: id,
      fields: string,
      streams: string,
      note: string? optional,
      customer: Customer,
      buyers: Buyer[],
      meta: {
        source: string,
      }
    }
  }
  audits {
    retention_days: 30
    fields: Buyer
  }
}
`
	file := Parse("chik/streams.chik", source)
	if len(file.Diagnostics) != 0 {
		t.Fatalf("unexpected diagnostics: %+v", file.Diagnostics)
	}
	rendered, err := ToYAML(file)
	if err != nil {
		t.Fatalf("ToYAML failed: %v", err)
	}
	want := `streams:
  "orders":
    table: "order_events"
    partition_by: ["organization_id", "event_date"]
    retention_days: 90
    fields:
      order_id: {type: id}
      fields: {type: string}
      streams: {type: string}
      note: {type: string, nullable: true, optional: true}
      customer: {type: object, fields: {email: {type: string}, tier: {type: string, nullable: true, optional: true}}}
      buyers: {type: list, items: {email: {type: string}, tier: {type: string, nullable: true, optional: true}}}
      meta: {type: object, fields: {source: {type: string}}}
  "audits":
    retention_days: 30
    fields:
      email: {type: string}
      tier: {type: string, nullable: true, optional: true}
`
	if string(rendered) != want {
		t.Fatalf("rendered YAML mismatch:\ngot:\n%s\nwant:\n%s", rendered, want)
	}

	formatted, ok := FormatChecked(file)
	if !ok {
		t.Fatal("FormatChecked returned false for valid streams.chik")
	}
	if Format(Parse("chik/streams.chik", formatted)) != formatted {
		t.Fatal("Format is not idempotent on streams.chik")
	}

	// ToYAML -> Convert("streams", ...) round-trips back to valid canonical .chik with identical YAML.
	converted, diagnostics := Convert("streams", rendered)
	if len(diagnostics) != 0 {
		t.Fatalf("Convert(streams) failed: %+v", diagnostics)
	}
	reparsed := Parse("chik/streams.chik", converted)
	if len(reparsed.Diagnostics) != 0 {
		t.Fatalf("converted streams.chik diagnostics: %+v\n%s", reparsed.Diagnostics, converted)
	}
	rerendered, err := ToYAML(reparsed)
	if err != nil {
		t.Fatalf("ToYAML after Convert failed: %v", err)
	}
	if string(rerendered) != want {
		t.Fatalf("round-trip YAML mismatch:\ngot:\n%s\nwant:\n%s", rerendered, want)
	}

	// RoleForPath and UnitText work end-to-end for streams.<name>.
	if role := RoleForPath("streams.orders"); role != "streams" {
		t.Fatalf("RoleForPath(streams.orders) = %q, want streams", role)
	}
	units, unitDiags := UnitText("streams", rendered, []string{"streams.orders", "streams.audits"})
	if len(unitDiags) != 0 {
		t.Fatalf("UnitText(streams) failed: %+v", unitDiags)
	}
	if !strings.HasPrefix(units["streams.orders"], "orders {") || !strings.HasPrefix(units["streams.audits"], "audits {") {
		t.Fatalf("unexpected UnitText output: %+v", units)
	}

	// Duplicate stream field reports a non-empty Diagnostic.Path and renders the .chik source line.
	dupFile := Parse("chik/streams.chik", "streams {\n  orders {\n    retention_days: 30\n    fields: { order_id: id, order_id: string }\n  }\n}\n")
	_, dupErr := ToYAML(dupFile)
	var langErr *Error
	if !errors.As(dupErr, &langErr) || len(langErr.Diagnostics) == 0 || langErr.Diagnostics[0].Path != "streams.orders.fields.order_id" {
		t.Fatalf("duplicate field error = %+v, want Diagnostic.Path = streams.orders.fields.order_id", dupErr)
	}
	if !strings.Contains(dupErr.Error(), "fields: { order_id: id, order_id: string }") {
		t.Fatalf("ToYAML error missing .chik source line:\n%s", dupErr.Error())
	}

	// insertionPoint supports inserting a new stream inside streams { ... }.
	if _, ok := insertionPoint(file, "streams.payments"); !ok {
		t.Fatal("insertionPoint failed for streams.payments")
	}
}

func TestRenderStreamsEmptyBlock(t *testing.T) {
	file := Parse("chik/streams.chik", "streams {\n}\n")
	if len(file.Diagnostics) != 0 {
		t.Fatalf("unexpected diagnostics: %+v", file.Diagnostics)
	}
	rendered, err := ToYAML(file)
	if err != nil {
		t.Fatalf("ToYAML failed: %v", err)
	}
	if string(rendered) != "streams: {}\n" {
		t.Fatalf("got %q, want %q", rendered, "streams: {}\n")
	}
}

func TestStreamsRejectsInvalidDeclarations(t *testing.T) {
	cases := []struct {
		name     string
		source   string
		wantCode string
		wantPath string
		wantMsg  string
	}{
		{
			name:     "unknown type in fields",
			source:   "streams {\n  orders {\n    retention_days: 30\n    fields: { customer: MissingType }\n  }\n}\n",
			wantCode: CodeUnknownType,
			wantPath: "streams.orders.fields.customer",
		},
		{
			name:     "duplicate stream name",
			source:   "streams {\n  orders {\n    retention_days: 30\n    fields: { order_id: id }\n  }\n  orders {\n    retention_days: 30\n    fields: { order_id: id }\n  }\n}\n",
			wantCode: CodeDuplicateName,
			wantPath: "streams.orders",
		},
		{
			name:     "uppercase stream name",
			source:   "streams {\n  Orders {\n    retention_days: 30\n    fields: { order_id: id }\n  }\n}\n",
			wantCode: CodeInvalidName,
			wantPath: "streams.Orders",
		},
		{
			name:     "invalid table identifier",
			source:   "streams {\n  orders {\n    table: \"Order Events; drop\"\n    retention_days: 30\n    fields: { order_id: id }\n  }\n}\n",
			wantCode: CodeInvalidName,
			wantPath: "streams.orders.table",
			wantMsg:  "lower_snake_case",
		},
		{
			name:     "duplicate explicit table",
			source:   "streams {\n  a {\n    table: \"shared\"\n    retention_days: 30\n    fields: { order_id: id }\n  }\n  b {\n    table: \"shared\"\n    retention_days: 30\n    fields: { order_id: id }\n  }\n}\n",
			wantCode: CodeDuplicateName,
			wantPath: "streams.b.table",
			wantMsg:  "already used",
		},
		{
			name:     "duplicate implicit table",
			source:   "streams {\n  orders {\n    retention_days: 30\n    fields: { order_id: id }\n  }\n  orders_v2 {\n    table: \"orders\"\n    retention_days: 30\n    fields: { order_id: id }\n  }\n}\n",
			wantCode: CodeDuplicateName,
			wantPath: "streams.orders_v2.table",
			wantMsg:  "already used",
		},
		{
			name:     "partition_by declared field rejected",
			source:   "streams {\n  orders {\n    partition_by: [\"organization_id\", \"order_id\"]\n    retention_days: 30\n    fields: { order_id: id }\n  }\n}\n",
			wantCode: CodeOutsideBeta,
			wantPath: "streams.orders.partition_by",
			wantMsg:  `["organization_id", "event_date"]`,
		},
		{
			name:     "partition_by reversed order rejected",
			source:   "streams {\n  orders {\n    partition_by: [\"event_date\", \"organization_id\"]\n    retention_days: 30\n    fields: { order_id: id }\n  }\n}\n",
			wantCode: CodeOutsideBeta,
			wantPath: "streams.orders.partition_by",
			wantMsg:  `["organization_id", "event_date"]`,
		},
		{
			name:     "reserved envelope field rejected",
			source:   "streams {\n  orders {\n    retention_days: 30\n    fields: { event_date: string, organization_id: id }\n  }\n}\n",
			wantCode: CodeReservedName,
			wantPath: "streams.orders.fields.event_date",
			wantMsg:  "reserved for the stream envelope",
		},
		{
			name:     "field default rejected",
			source:   "streams {\n  orders {\n    retention_days: 30\n    fields: { note: string optional = \"x\" }\n  }\n}\n",
			wantCode: CodeInvalidModifier,
			wantPath: "streams.orders.fields.note",
			wantMsg:  "default values are not allowed",
		},
		{
			name:     "scalar list rejected",
			source:   "streams {\n  orders {\n    retention_days: 30\n    fields: { tags: string[] }\n  }\n}\n",
			wantCode: CodeOutsideBeta,
			wantPath: "streams.orders.fields.tags",
			wantMsg:  "object items",
		},
		{
			name:     "nullable scalar list rejected",
			source:   "streams {\n  orders {\n    retention_days: 30\n    fields: { tags: string[]? }\n  }\n}\n",
			wantCode: CodeOutsideBeta,
			wantPath: "streams.orders.fields.tags",
			wantMsg:  "object items",
		},
		{
			name:     "nullable object list inner error keeps items path",
			source:   "streams {\n  orders {\n    retention_days: 30\n    fields: { items: { bad: json }[]? }\n  }\n}\n",
			wantCode: CodeOutsideBeta,
			wantPath: "streams.orders.fields.items.items.bad",
			wantMsg:  "unsupported stream field type",
		},
		{
			name:     "nested object list rejected",
			source:   "streams {\n  orders {\n    retention_days: 30\n    fields: { grid: { a: string }[][] }\n  }\n}\n",
			wantCode: CodeOutsideBeta,
			wantPath: "streams.orders.fields.grid",
			wantMsg:  "object items",
		},
		{
			name:     "nullable list item rejected",
			source:   "streams {\n  orders {\n    retention_days: 30\n    fields: { items: { a: string }?[] }\n  }\n}\n",
			wantCode: CodeOutsideBeta,
			wantPath: "streams.orders.fields.items",
			wantMsg:  "object items",
		},
		{
			name:     "double nullable rejected",
			source:   "streams {\n  orders {\n    retention_days: 30\n    fields: { note: string?? }\n  }\n}\n",
			wantCode: CodeOutsideBeta,
			wantPath: "streams.orders.fields.note",
			wantMsg:  "unsupported stream field type",
		},
		{
			name:     "missing retention_days",
			source:   "streams {\n  orders {\n    fields: { order_id: id }\n  }\n}\n",
			wantCode: CodeExpectedName,
			wantPath: "streams.orders.retention_days",
			wantMsg:  "retention_days is required",
		},
		{
			name:     "missing fields",
			source:   "streams {\n  orders {\n    retention_days: 30\n  }\n}\n",
			wantCode: CodeExpectedName,
			wantPath: "streams.orders.fields",
			wantMsg:  "fields is required",
		},
		{
			name:     "unknown setting",
			source:   "streams {\n  orders {\n    retention_days: 30\n    extra: \"nope\"\n    fields: { order_id: id }\n  }\n}\n",
			wantCode: CodeInvalidName,
			wantPath: "streams.orders.extra",
			wantMsg:  "unknown stream setting",
		},
		{
			name:     "non-record fields",
			source:   "streams {\n  orders {\n    retention_days: 30\n    fields: string\n  }\n}\n",
			wantCode: CodeEmptyRecord,
			wantPath: "streams.orders.fields",
			wantMsg:  "fields must be a non-empty record type",
		},
		{
			name:     "empty fields record",
			source:   "streams {\n  orders {\n    retention_days: 30\n    fields: {}\n  }\n}\n",
			wantCode: CodeEmptyRecord,
			wantPath: "streams.orders.fields",
			wantMsg:  "fields must be a non-empty record type",
		},
		{
			name:     "retention out of range",
			source:   "streams {\n  orders {\n    retention_days: 0\n    fields: { order_id: id }\n  }\n}\n",
			wantCode: CodeOutsideBeta,
			wantPath: "streams.orders.retention_days",
			wantMsg:  "retention_days must be an integer between 1 and 3650",
		},
		{
			name:     "duplicate field in fields",
			source:   "streams {\n  orders {\n    retention_days: 30\n    fields: { order_id: id, order_id: string }\n  }\n}\n",
			wantCode: CodeDuplicateName,
			wantPath: "streams.orders.fields.order_id",
			wantMsg:  "declared twice",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			file := Parse("chik/streams.chik", tc.source)
			found := false
			for _, d := range file.Diagnostics {
				if d.Code == tc.wantCode && (tc.wantPath == "" || d.Path == tc.wantPath) && (tc.wantMsg == "" || strings.Contains(d.Message, tc.wantMsg)) {
					found = true
				}
			}
			if !found {
				t.Fatalf("Parse diagnostics = %+v, want code=%s path=%q msg~=%q", file.Diagnostics, tc.wantCode, tc.wantPath, tc.wantMsg)
			}
			// ToYAML must also reject the invalid declaration.
			if _, err := ToYAML(file); err == nil {
				t.Fatal("expected ToYAML error, got nil")
			}
		})
	}
}

func TestConvertStreamsRefusesUnknownKeysAndUnsupportedClauses(t *testing.T) {
	cases := []struct {
		name    string
		yaml    string
		wantMsg string
	}{
		{
			name:    "unknown top-level key",
			yaml:    "streams:\n  orders:\n    retention_days: 30\n    fields:\n      order_id: {type: id}\nother: 1\n",
			wantMsg: "unknown top-level key",
		},
		{
			name:    "unknown stream setting",
			yaml:    "streams:\n  orders:\n    retention_days: 30\n    bogus: 1\n    fields:\n      order_id: {type: id}\n",
			wantMsg: "unknown stream key",
		},
		{
			name:    "unknown stream field key",
			yaml:    "streams:\n  orders:\n    retention_days: 30\n    fields:\n      order_id: {type: id, bogus: 1}\n",
			wantMsg: "unknown stream field key",
		},
		{
			name:    "one_of on stream field",
			yaml:    "streams:\n  orders:\n    retention_days: 30\n    fields:\n      order_id: {type: id, one_of: {a: [order_id]}}\n",
			wantMsg: "one_of is not allowed on stream fields",
		},
		{
			name:    "default on stream field",
			yaml:    "streams:\n  orders:\n    retention_days: 30\n    fields:\n      note: {type: string, optional: true, default: \"x\"}\n",
			wantMsg: "default is not allowed on stream fields",
		},
		{
			name:    "non-string table",
			yaml:    "streams:\n  orders:\n    table: 123\n    retention_days: 30\n    fields:\n      order_id: {type: id}\n",
			wantMsg: "table must be a string",
		},
		{
			name:    "non-string partition_by entry",
			yaml:    "streams:\n  orders:\n    partition_by: [123]\n    retention_days: 30\n    fields:\n      order_id: {type: id}\n",
			wantMsg: "partition_by entries must be strings",
		},
		{
			name:    "duplicate retention_days key",
			yaml:    "streams:\n  orders:\n    retention_days: 30\n    retention_days: 60\n    fields:\n      order_id: {type: id}\n",
			wantMsg: "retention_days is declared twice",
		},
		{
			name:    "missing field type",
			yaml:    "streams:\n  orders:\n    retention_days: 30\n    fields:\n      order_id: {optional: true}\n",
			wantMsg: "stream field requires type",
		},
		{
			name:    "non-mapping field",
			yaml:    "streams:\n  orders:\n    retention_days: 30\n    fields:\n      order_id: 123\n",
			wantMsg: "stream field must be a mapping",
		},
		{
			name:    "misplaced fields on scalar",
			yaml:    "streams:\n  orders:\n    retention_days: 30\n    fields:\n      order_id: {type: id, fields: {secret: {type: string}}}\n",
			wantMsg: "fields is only allowed on object fields",
		},
		{
			name:    "misplaced items on object",
			yaml:    "streams:\n  orders:\n    retention_days: 30\n    fields:\n      customer: {type: object, fields: {email: {type: string}}, items: {x: {type: string}}}\n",
			wantMsg: "items is only allowed on list fields",
		},
		{
			name:    "list missing items",
			yaml:    "streams:\n  orders:\n    retention_days: 30\n    fields:\n      tags: {type: list, nullable: true}\n",
			wantMsg: "list field requires a non-empty items mapping",
		},
		{
			name:    "non-boolean optional",
			yaml:    "streams:\n  orders:\n    retention_days: 30\n    fields:\n      note: {type: string, optional: \"yes\"}\n",
			wantMsg: "optional must be true or false",
		},
		{
			name:    "non-boolean nullable",
			yaml:    "streams:\n  orders:\n    retention_days: 30\n    fields:\n      note: {type: string, nullable: \"true\"}\n",
			wantMsg: "nullable must be true or false",
		},
		{
			name:    "duplicate type key in field",
			yaml:    "streams:\n  orders:\n    retention_days: 30\n    fields:\n      note: {type: id, type: string}\n",
			wantMsg: "type is declared twice",
		},
		{
			name:    "duplicate field name in YAML carries path",
			yaml:    "streams:\n  orders:\n    retention_days: 30\n    fields:\n      order_id: {type: id}\n      order_id: {type: string}\n",
			wantMsg: "declared twice",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, diags := Convert("streams", []byte(tc.yaml))
			if len(diags) == 0 {
				t.Fatalf("Convert(%s) unexpectedly succeeded", tc.name)
			}
			found := false
			for _, d := range diags {
				if strings.Contains(d.Message, tc.wantMsg) {
					found = true
				}
			}
			if !found {
				t.Fatalf("diagnostics = %+v, want substring %q", diags, tc.wantMsg)
			}
		})
	}
}

func TestStreamTransactionImplicitAndExplicitTable(t *testing.T) {
	implicit := Parse("chik/streams.chik", "streams {\n  transaction {\n    retention_days: 30\n    fields: { id: id }\n  }\n}\n")
	if len(implicit.Diagnostics) != 1 || implicit.Diagnostics[0].Code != CodeReservedName || implicit.Diagnostics[0].Path != "streams.transaction" {
		t.Fatalf("implicit transaction table should fail with CHK0203: %+v", implicit.Diagnostics)
	}
	if _, err := ToYAML(implicit); err == nil {
		t.Fatal("ToYAML must reject implicit transaction table")
	}

	explicit := Parse("chik/streams.chik", "streams {\n  transaction {\n    table: \"tx_events\"\n    retention_days: 30\n    fields: { id: id }\n  }\n}\n")
	if len(explicit.Diagnostics) != 0 {
		t.Fatalf("stream named transaction with explicit table should pass: %+v", explicit.Diagnostics)
	}
	if _, err := ToYAML(explicit); err != nil {
		t.Fatalf("ToYAML rejected explicit table override: %v", err)
	}

	schema := Parse("chik/schema.chik", "databases {\n  main {\n    profile: postgresql\n    tables {\n      transaction {\n        columns { id: { type: id, primary_key: true } }\n      }\n    }\n  }\n}\n")
	if _, err := ToYAML(schema); err == nil || !strings.Contains(err.Error(), `table name "transaction" is reserved`) {
		t.Fatalf("renderSchema must reject reserved table name transaction: %v", err)
	}
}
