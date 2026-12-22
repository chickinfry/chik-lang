package lsp

import (
	"encoding/json"
	"fmt"
	"testing"
)

func TestAnalyticsNamedTypeDefinition(t *testing.T) {
	analyticsSrc := "types {\n  OrderMeta = { sku: string }\n}\n\nanalytics {\n  events {\n    order_paid {\n      from: [\"server\"]\n      fields: {\n        meta: OrderMeta,\n      }\n    }\n  }\n}\n"
	analyticsURI := "file:///p/chik/analytics.chik"
	openAnalytics := fmt.Sprintf(`{"jsonrpc":"2.0","method":"textDocument/didOpen","params":{"textDocument":{"uri":%q,"version":1,"text":%q}}}`, analyticsURI, analyticsSrc)

	// Definition of OrderMeta from analytics.chik line 9 (0-based), col 14.
	typeDef := fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"textDocument/definition","params":{"textDocument":{"uri":%q},"position":{"line":9,"character":14}}}`, analyticsURI)

	var got []Location
	for _, msg := range run(t, openAnalytics, typeDef) {
		if string(msg.ID) == "1" {
			if err := json.Unmarshal(msg.Result, &got); err != nil {
				t.Fatalf("unmarshal type def: %v (%s)", err, msg.Result)
			}
		}
	}
	if len(got) != 1 || got[0].URI != analyticsURI || got[0].Range.Start.Line != 1 {
		t.Fatalf("OrderMeta definition = %+v, want %s line 1", got, analyticsURI)
	}
}
