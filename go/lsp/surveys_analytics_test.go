package lsp

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestAnalyticsNamedTypeAndSurveyShowAfterDefinitionAndReferences(t *testing.T) {
	analyticsSrc := "types {\n  OrderMeta = { sku: string }\n}\n\nanalytics {\n  events {\n    order_paid {\n      from: [\"server\"]\n      fields: {\n        meta: OrderMeta,\n      }\n    }\n  }\n}\n"
	surveysSrc := "surveys {\n  referral_score {\n    type: \"score\"\n    question: \"How likely are you to recommend this product?\"\n    show_after: \"order_paid\"\n  }\n}\n"
	analyticsURI := "file:///p/chik/analytics.chik"
	surveysURI := "file:///p/chik/surveys.chik"

	openAnalytics := fmt.Sprintf(`{"jsonrpc":"2.0","method":"textDocument/didOpen","params":{"textDocument":{"uri":%q,"version":1,"text":%q}}}`, analyticsURI, analyticsSrc)
	openSurveys := fmt.Sprintf(`{"jsonrpc":"2.0","method":"textDocument/didOpen","params":{"textDocument":{"uri":%q,"version":1,"text":%q}}}`, surveysURI, surveysSrc)

	// Definition of OrderMeta from analytics.chik line 9 (0-based), col 14.
	typeDef := fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"textDocument/definition","params":{"textDocument":{"uri":%q},"position":{"line":9,"character":14}}}`, analyticsURI)
	// Definition of show_after: "order_paid" from surveys.chik line 4 (0-based), col 17.
	eventDef := fmt.Sprintf(`{"jsonrpc":"2.0","id":2,"method":"textDocument/definition","params":{"textDocument":{"uri":%q},"position":{"line":4,"character":17}}}`, surveysURI)
	// References to order_paid from analytics.chik line 6 (0-based), col 5.
	eventRefs := fmt.Sprintf(`{"jsonrpc":"2.0","id":3,"method":"textDocument/references","params":{"textDocument":{"uri":%q},"position":{"line":6,"character":5},"context":{"includeDeclaration":true}}}`, analyticsURI)

	replies := run(t, openAnalytics, openSurveys, typeDef, eventDef, eventRefs)
	byID := map[string]json.RawMessage{}
	for _, msg := range replies {
		if len(msg.ID) != 0 {
			byID[string(msg.ID)] = msg.Result
		}
	}

	var gotTypeDef, gotEventDef, gotEventRefs []Location
	if err := json.Unmarshal(byID["1"], &gotTypeDef); err != nil {
		t.Fatalf("unmarshal type def: %v (%s)", err, byID["1"])
	}
	if err := json.Unmarshal(byID["2"], &gotEventDef); err != nil {
		t.Fatalf("unmarshal event def: %v (%s)", err, byID["2"])
	}
	if err := json.Unmarshal(byID["3"], &gotEventRefs); err != nil {
		t.Fatalf("unmarshal event refs: %v (%s)", err, byID["3"])
	}
	if len(gotTypeDef) != 1 || gotTypeDef[0].URI != analyticsURI || gotTypeDef[0].Range.Start.Line != 1 {
		t.Fatalf("OrderMeta definition = %+v, want %s line 1", gotTypeDef, analyticsURI)
	}
	if len(gotEventDef) != 1 || gotEventDef[0].URI != analyticsURI || gotEventDef[0].Range.Start.Line != 6 {
		t.Fatalf("show_after definition = %+v, want %s line 6", gotEventDef, analyticsURI)
	}
	if len(gotEventRefs) != 2 {
		t.Fatalf("expected 2 references for order_paid (declaration + show_after), got %+v", gotEventRefs)
	}
}

func TestSurveyShowAfterResolvesUnopenedSiblingAndIgnoresNonFileURIs(t *testing.T) {
	dir := t.TempDir()
	chikDir := filepath.Join(dir, "chik")
	if err := os.MkdirAll(chikDir, 0o755); err != nil {
		t.Fatal(err)
	}
	analyticsPath := filepath.Join(chikDir, "analytics.chik")
	surveysPath := filepath.Join(chikDir, "surveys.chik")
	analyticsSrc := "analytics {\n  events {\n    order_paid {\n      from: [\"server\"]\n    }\n  }\n}\n"
	surveysSrc := "surveys {\n  referral_score {\n    type: \"score\"\n    question: \"How likely?\"\n    show_after: \"order_paid\"\n  }\n}\n"
	if err := os.WriteFile(analyticsPath, []byte(analyticsSrc), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(surveysPath, []byte(surveysSrc), 0o644); err != nil {
		t.Fatal(err)
	}

	rootURI := fileURI(dir)
	analyticsURI := fileURI(analyticsPath)
	surveysURI := fileURI(surveysPath)

	// Open ONLY surveys.chik; Go to Definition on show_after must find unopened analytics.chik.
	initReq := fmt.Sprintf(`{"jsonrpc":"2.0","id":0,"method":"initialize","params":{"rootUri":%q}}`, rootURI)
	openSurveys := fmt.Sprintf(`{"jsonrpc":"2.0","method":"textDocument/didOpen","params":{"textDocument":{"uri":%q,"version":1,"text":%q}}}`, surveysURI, surveysSrc)
	eventDef := fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"textDocument/definition","params":{"textDocument":{"uri":%q},"position":{"line":4,"character":17}}}`, surveysURI)
	replies := run(t, initReq, openSurveys, eventDef)
	var gotDef []Location
	for _, msg := range replies {
		if string(msg.ID) == "1" {
			if err := json.Unmarshal(msg.Result, &gotDef); err != nil {
				t.Fatalf("unmarshal def: %v", err)
			}
		}
	}
	if len(gotDef) != 1 || gotDef[0].URI != analyticsURI || gotDef[0].Range.Start.Line != 2 {
		t.Fatalf("unopened sibling definition = %+v, want %s line 2", gotDef, analyticsURI)
	}

	// Open ONLY analytics.chik; Find References must include unopened surveys.chik.
	openAnalytics := fmt.Sprintf(`{"jsonrpc":"2.0","method":"textDocument/didOpen","params":{"textDocument":{"uri":%q,"version":1,"text":%q}}}`, analyticsURI, analyticsSrc)
	eventRefs := fmt.Sprintf(`{"jsonrpc":"2.0","id":2,"method":"textDocument/references","params":{"textDocument":{"uri":%q},"position":{"line":2,"character":5},"context":{"includeDeclaration":true}}}`, analyticsURI)
	replies2 := run(t, initReq, openAnalytics, eventRefs)
	var gotRefs []Location
	for _, msg := range replies2 {
		if string(msg.ID) == "2" {
			if err := json.Unmarshal(msg.Result, &gotRefs); err != nil {
				t.Fatalf("unmarshal refs: %v", err)
			}
		}
	}
	if len(gotRefs) != 2 {
		t.Fatalf("expected 2 refs including unopened surveys.chik, got %+v", gotRefs)
	}

	// Non-file URIs (untitled:...) must not be treated as sharing a directory.
	if sameChikDir("untitled:surveys.chik", "untitled:analytics.chik") {
		t.Fatal("sameChikDir must not match non-file URIs")
	}
}
