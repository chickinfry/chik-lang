package chiklang

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestAgentGateExpectedFilesParse verifies every expected .chik answer under
// agent-gate/tasks/ matches the current grammar and checks. Running this in
// go test keeps agent-gate fixtures from drifting during CI.
func TestAgentGateExpectedFilesParse(t *testing.T) {
	root := filepath.Join(corpusRoot(t), "agent-gate", "tasks")
	entries, err := os.ReadDir(root)
	if err != nil || len(entries) == 0 {
		t.Fatalf("read agent-gate tasks: %v", err)
	}
	checked := 0
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		dir := filepath.Join(root, entry.Name())
		checkData, err := os.ReadFile(filepath.Join(dir, "check.json"))
		if err != nil {
			t.Fatalf("%s: read check.json: %v", entry.Name(), err)
		}
		var spec struct {
			Files []string `json:"files"`
			Error string   `json:"error"`
		}
		if err := json.Unmarshal(checkData, &spec); err != nil {
			t.Fatalf("%s: parse check.json: %v", entry.Name(), err)
		}
		var files []*File
		for _, rel := range spec.Files {
			path := filepath.Join(dir, "expected", rel)
			source, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("%s: read %s: %v", entry.Name(), rel, err)
			}
			files = append(files, Parse(rel, string(source)))
			checked++
		}
		if spec.Error != "" {
			found := false
			for _, f := range files {
				if findDiagnostic(f, spec.Error) != nil {
					found = true
					break
				}
			}
			if !found {
				t.Errorf("%s: expected error %s not reported", entry.Name(), spec.Error)
			}
			continue
		}
		for _, f := range files {
			if len(f.Diagnostics) != 0 {
				t.Errorf("%s/%s: unexpected diagnostics: %+v", entry.Name(), f.Path, f.Diagnostics)
			}
			if _, ok := FormatChecked(f); !ok {
				t.Errorf("%s/%s: FormatChecked failed", entry.Name(), f.Path)
			}
		}
	}
	if checked == 0 || !strings.Contains(root, "agent-gate") {
		t.Fatal("no agent-gate files checked")
	}
}
