package lsp

import (
	"fmt"
	"testing"
)

func TestInvalidFilesDoNotPanicOrHang(t *testing.T) {
	cases := []struct {
		name   string
		uri    string
		source string
	}{
		{"clients empty value", "file:///p/chik/clients.chik", "clients { a: }\n"},
		{"project storage empty value", "file:///p/chik/project.chik", "project { storage: }\n"},
		{"project capabilities empty value", "file:///p/chik/project.chik", "project { capabilities: }\n"},
		{"project capabilities eof", "file:///p/chik/project.chik", "project { capabilities:"},
		{"cyclic alias", "file:///p/chik/api.chik", "types { A = A }\nservices { s { operations { op(x: A) -> {} } } }\n"},
		{"mutual record cycle", "file:///p/chik/api.chik", "types { A = { b: B }\n B = { a: A } }\nservices { s { operations { op(x: A) -> {} } } }\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			initMsg := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`
			openMsg := fmt.Sprintf(`{"jsonrpc":"2.0","method":"textDocument/didOpen","params":{"textDocument":{"uri":%q,"languageId":"chik","version":1,"text":%q}}}`, tc.uri, tc.source)
			compMsg := fmt.Sprintf(`{"jsonrpc":"2.0","id":2,"method":"textDocument/completion","params":{"textDocument":{"uri":%q},"position":{"line":0,"character":10}}}`, tc.uri)
			defMsg := request("textDocument/definition", tc.uri, 0, 10, false)
			replies := run(t, initMsg, openMsg, compMsg, defMsg)
			if len(replies) == 0 || replies[0].Error != nil {
				t.Fatalf("unexpected replies: %+v", replies)
			}
		})
	}
}
