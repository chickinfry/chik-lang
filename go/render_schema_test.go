package chiklang

import (
	"strings"
	"testing"
)

// TestSchemaTableKeysSurviveRendering proves a table's list and block keys keep
// their shape. Writing them as nested maps lost the key name and produced YAML
// the compiler could not parse.
func TestSchemaTableKeysSurviveRendering(t *testing.T) {
	source := `database {
  profile: "postgresql"
  tables {
    posts {
      columns {
        id: { type: id }
        title: { type: string }
      }
      primary_key: ["id"]
      unique {
        by_title { columns: ["title"] }
      }
      indexes {
        recent { columns: ["title"], unique: false }
      }
    }
  }
}
`
	file := Parse("chik/schema.chik", source)
	if len(file.Diagnostics) != 0 {
		t.Fatalf("diagnostics: %+v", file.Diagnostics)
	}
	rendered, err := ToYAML(file)
	if err != nil {
		t.Fatal(err)
	}
	text := string(rendered)
	// Each key must keep its members, not only its name. A name-only check let a
	// rendering that wrote `by_title: columns` pass.
	for _, want := range []string{
		"primary_key: [\"id\"]",
		"by_title:\n          columns: [\"title\"]",
		"recent:\n          columns: [\"title\"]",
		"unique: false",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("rendered YAML lacks %q:\n%s", want, text)
		}
	}
	// The broken form wrote a key with no name before the list.
	if strings.Contains(text, "\n        : ") {
		t.Fatalf("table key lost its name:\n%s", text)
	}
}

// TestSchemaNestedChecksSurviveRendering covers the lists a check holds. all
// and any hold predicates, and rendering every item of a list as a quoted
// string turned them into lists of empty strings that the compiler rejects.
func TestSchemaNestedChecksSurviveRendering(t *testing.T) {
	source := `database {
  profile: "postgresql"
  tables {
    ledger {
      columns {
        id: { type: id }
        direction: { type: integer }
        status: { type: string }
        closed_at: { type: timestamp }
      }
      checks {
        direction_values { column: "direction", in: [-1, 1] }
        direction_valid {
          any: [
            { column: "direction", eq: { value: -1 } },
            { all: [{ column: "direction", eq: { value: 1 } }, { column: "status", non_blank: true }] },
          ],
        }
        period {
          when: { column: "status", ne: { value: "closed" } }
          then: { all: [{ column: "closed_at", is_null: true }] }
        }
      }
    }
  }
}
`
	file := Parse("chik/schema.chik", source)
	if len(file.Diagnostics) != 0 {
		t.Fatalf("diagnostics: %+v", file.Diagnostics)
	}
	// Conversion writes a predicate list one item per line, so the layout has
	// to be one the formatter leaves alone.
	if got := Format(file); got != source {
		t.Fatalf("format changed the nested checks\nwant:\n%s\ngot:\n%s", source, got)
	}
	assertRenderedYAML(t, "schema", source, []byte(`database:
  profile: postgresql
  tables:
    ledger:
      columns:
        id: {type: id}
        direction: {type: integer}
        status: {type: string}
        closed_at: {type: timestamp}
      checks:
        direction_values: {column: direction, in: [-1, 1]}
        direction_valid:
          any:
            - {column: direction, eq: {value: -1}}
            - all:
                - {column: direction, eq: {value: 1}}
                - {column: status, non_blank: true}
        period:
          when: {column: status, ne: {value: closed}}
          then: {all: [{column: closed_at, is_null: true}]}
`))
}
