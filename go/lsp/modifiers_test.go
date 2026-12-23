package lsp

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

// A document with a long run of markers must get its diagnostic: the server
// answers one message at a time, so a parse that does not end stops the editor.
func TestOpenEndsOnRepeatedMarkers(t *testing.T) {
	source := "types { N = string" + strings.Repeat("?", 60) + " }\n"
	open := fmt.Sprintf(`{"jsonrpc":"2.0","method":"textDocument/didOpen","params":{"textDocument":{"uri":"file:///p/chik/api.chik","version":1,"text":%q}}}`, source)
	replies := run(t, open)
	if len(replies) != 1 || replies[0].Method != "textDocument/publishDiagnostics" {
		t.Fatalf("replies = %+v", replies)
	}
	var params struct {
		Diagnostics []Diagnostic `json:"diagnostics"`
	}
	if err := json.Unmarshal(replies[0].Params, &params); err != nil {
		t.Fatal(err)
	}
	if len(params.Diagnostics) != 1 || params.Diagnostics[0].Code != "CHK0303" {
		t.Fatalf("diagnostics = %+v, want one CHK0303", params.Diagnostics)
	}
}
