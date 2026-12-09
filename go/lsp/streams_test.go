package lsp

import (
	"encoding/json"
	"fmt"
	"testing"
)

func TestStreamsNamedTypeDefinitionAndReferences(t *testing.T) {
	source := "types {\n  Customer = { email: string }\n}\n\nstreams {\n  orders {\n    retention_days: 90\n    fields: {\n      customer: Customer,\n    }\n  }\n  audits {\n    retention_days: 30\n    fields: Customer\n  }\n}\n"
	uri := "file:///p/chik/streams.chik"
	open := fmt.Sprintf(`{"jsonrpc":"2.0","method":"textDocument/didOpen","params":{"textDocument":{"uri":%q,"version":1,"text":%q}}}`, uri, source)
	// Definition from `customer: Customer` (line 8, col 16)
	defField := fmt.Sprintf(`{"jsonrpc":"2.0","id":2,"method":"textDocument/definition","params":{"textDocument":{"uri":%q},"position":{"line":8,"character":16}}}`, uri)
	// Definition from `fields: Customer` (line 13, col 12)
	defTop := fmt.Sprintf(`{"jsonrpc":"2.0","id":3,"method":"textDocument/definition","params":{"textDocument":{"uri":%q},"position":{"line":13,"character":12}}}`, uri)
	// References from `Customer = ...` declaration (line 1, col 2)
	refs := fmt.Sprintf(`{"jsonrpc":"2.0","id":4,"method":"textDocument/references","params":{"textDocument":{"uri":%q},"position":{"line":1,"character":2},"context":{"includeDeclaration":true}}}`, uri)

	replies := run(t, open, defField, defTop, refs)
	byID := map[string]json.RawMessage{}
	for _, r := range replies {
		if len(r.ID) != 0 {
			byID[string(r.ID)] = r.Result
		}
	}
	for _, id := range []string{"2", "3"} {
		var locs []Location
		if err := json.Unmarshal(byID[id], &locs); err != nil {
			t.Fatalf("id %s decode: %v (%s)", id, err, byID[id])
		}
		if len(locs) != 1 || locs[0].Range.Start.Line != 1 {
			t.Fatalf("id %s definition = %+v, want line 1", id, locs)
		}
	}
	var allRefs []Location
	if err := json.Unmarshal(byID["4"], &allRefs); err != nil {
		t.Fatalf("references decode: %v (%s)", err, byID["4"])
	}
	if len(allRefs) != 3 {
		t.Fatalf("references count = %d, want 3 (declaration + 2 stream uses): %+v", len(allRefs), allRefs)
	}
}

func TestStreamsLSPPublishesStreamRuleDiagnostics(t *testing.T) {
	source := "streams {\n  orders {\n    partition_by: [\"organization_id\", \"order_id\"]\n    retention_days: 30\n    fields: { order_id: id, event_date: string, note: string optional = \"x\" }\n  }\n}\n"
	uri := "file:///p/chik/streams.chik"
	open := fmt.Sprintf(`{"jsonrpc":"2.0","method":"textDocument/didOpen","params":{"textDocument":{"uri":%q,"version":1,"text":%q}}}`, uri, source)
	replies := run(t, open)
	var codes []string
	for _, r := range replies {
		if r.Method != "textDocument/publishDiagnostics" {
			continue
		}
		var params struct {
			Diagnostics []struct {
				Code string `json:"code"`
			} `json:"diagnostics"`
		}
		if err := json.Unmarshal(r.Params, &params); err != nil {
			t.Fatalf("decode publishDiagnostics: %v", err)
		}
		for _, d := range params.Diagnostics {
			codes = append(codes, d.Code)
		}
	}
	want := map[string]bool{"CHK0601": false, "CHK0203": false, "CHK0303": false}
	for _, c := range codes {
		if _, ok := want[c]; ok {
			want[c] = true
		}
	}
	for code, seen := range want {
		if !seen {
			t.Fatalf("LSP publishDiagnostics missing %s; got codes %v", code, codes)
		}
	}
}
