package chiklang

import (
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestToYAMLRejectsMalformedEntriesWithoutPanicking(t *testing.T) {
	cases := []struct {
		name   string
		role   string
		source string
	}{
		{"clients empty value", "chik/clients.chik", "clients { a: }\n"},
		{"clients scalar value", "chik/clients.chik", "clients { a: web }\n"},
		{"project storage empty value", "chik/project.chik", "project { storage: }\n"},
		{"project storage scalar value", "chik/project.chik", "project { storage: s3 }\n"},
		{"project capabilities empty value", "chik/project.chik", "project { capabilities: }\n"},
		{"project capabilities comma value", "chik/project.chik", "project { capabilities: , }\n"},
		{"project capabilities eof", "chik/project.chik", "project { capabilities:"},
		{"cyclic alias", "chik/api.chik", "types { A = A }\nservices { s { operations { op(x: A) -> {} } } }\n"},
		{"mutual alias cycle", "chik/api.chik", "types { A = B\n B = A }\nservices { s { operations { op(x: A) -> {} } } }\n"},
		{"record field cycle", "chik/api.chik", "types { A = { b: B }\n B = { a: A } }\nservices { s { operations { op(x: A) -> {} } } }\n"},
		{"nullable cycle", "chik/api.chik", "types { A = A? }\nservices { s { operations { op(x: A) -> {} } } }\n"},
		{"list element cycle", "chik/api.chik", "types { A = { items: A[] } }\nservices { s { operations { op(x: A[]) -> {} } } }\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			file := Parse(tc.role, tc.source)
			data, err := ToYAML(file)
			if err == nil {
				t.Fatalf("ToYAML succeeded (%q), want error", data)
			}
		})
	}
}

func TestToYAMLPermitsSharedNonCyclicTypes(t *testing.T) {
	source := `types {
  Addr = { city: string }
  User = { home: Addr, work: Addr }
}
services {
  users {
    operations {
      get(u: User) -> { primary: Addr, backup: Addr }
    }
  }
}
`
	file := Parse("chik/api.chik", source)
	if len(file.Diagnostics) != 0 {
		t.Fatalf("diagnostics: %+v", file.Diagnostics)
	}
	data, err := ToYAML(file)
	if err != nil {
		t.Fatalf("ToYAML failed on non-cyclic shared type: %v", err)
	}
	if strings.Count(string(data), "city: {type: string}") != 4 {
		t.Fatalf("expected shared type expanded four times:\n%s", data)
	}
}

func TestToYAMLRandomizedMutationsDoNotPanic(t *testing.T) {
	seeds := []string{
		"clients { a: }\n",
		"project { storage: }\n",
		"project { capabilities: { cp: control-plane } }\n",
		"types { A = A }\nservices { s { operations { op(x: A) -> {} } } }\n",
		"types { A = { next: B }\n B = { next: A[] } }\nservices { s { operations { op(x: A) -> { out: B } } } }\n",
		"auth { methods: [email-password] vendor: {} }\n",
		"jobs { j { operation: \"s.op\" schedule: { preset: daily } } }\n",
		"databases { main { profile: postgresql tables { t { columns { id: { type: id } } } } } }\n",
	}
	examples, err := filepath.Glob(filepath.Join("examples", "*.chik"))
	if err != nil || len(examples) == 0 {
		t.Fatalf("glob examples: %v", err)
	}
	for _, path := range examples {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		seeds = append(seeds, string(data))
	}

	// Structural mutation: clear the value after each `key:` in every seed.
	for seedIndex, seed := range seeds {
		for offset := 0; offset < len(seed); offset++ {
			if seed[offset] != ':' {
				continue
			}
			// Find end of value (newline, comma, semicolon, or closing brace).
			end := offset + 1
			for end < len(seed) && (seed[end] == ' ' || seed[end] == '\t') {
				end++
			}
			depth := 0
			for end < len(seed) {
				ch := seed[end]
				if ch == '{' || ch == '[' {
					depth++
				} else if ch == '}' || ch == ']' {
					if depth == 0 {
						break
					}
					depth--
				} else if depth == 0 && (ch == '\n' || ch == ',' || ch == ';') {
					break
				}
				end++
			}
			mutated := seed[:offset+1] + " " + seed[end:]
			func() {
				defer func() {
					if r := recover(); r != nil {
						t.Fatalf("seed %d offset %d panicked (%v) on %q", seedIndex, offset, r, mutated)
					}
				}()
				file := Parse("chik/mutated.chik", mutated)
				_, _ = ToYAML(file)
			}()
		}
	}

	fragments := []string{":", "{", "}", "[", "]", "\"", "?", "=", ",", "\n", " ", "null", "A", "B", "storage:", "clients"}
	rng := rand.New(rand.NewSource(42))
	for i := range 2000 {
		base := []rune(seeds[rng.Intn(len(seeds))])
		if len(base) == 0 {
			continue
		}
		var mutated string
		switch rng.Intn(4) {
		case 0:
			// Truncate at a random rune boundary.
			mutated = string(base[:rng.Intn(len(base)+1)])
		case 1:
			// Delete a random slice.
			start := rng.Intn(len(base))
			end := start + rng.Intn(len(base)-start+1)
			mutated = string(base[:start]) + string(base[end:])
		case 2:
			// Insert a syntax fragment.
			at := rng.Intn(len(base) + 1)
			frag := fragments[rng.Intn(len(fragments))]
			mutated = string(base[:at]) + frag + string(base[at:])
		case 3:
			// Replace a slice with a syntax fragment.
			start := rng.Intn(len(base))
			end := start + rng.Intn(len(base)-start+1)
			frag := fragments[rng.Intn(len(fragments))]
			mutated = string(base[:start]) + frag + string(base[end:])
		}
		func() {
			defer func() {
				if r := recover(); r != nil {
					t.Fatalf("iteration %d panicked (%v) on %q", i, r, mutated)
				}
			}()
			file := Parse("chik/mutated.chik", mutated)
			_, _ = ToYAML(file)
		}()
	}
}
