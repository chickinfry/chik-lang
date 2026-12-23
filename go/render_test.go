package chiklang

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// TestUnknownEntryIsRefusedNotDropped keeps a misspelled or unsupported field
// from compiling into a project that means something else. The YAML form
// rejects an unknown field, so the .chik form must not lose it quietly.
func TestUnknownEntryIsRefusedNotDropped(t *testing.T) {
	for _, test := range []struct {
		name, source, want string
	}{
		{"project", "project {\n  name: \"demo\"\n  nonsense: \"x\"\n}\n", "nonsense"},
		{"database", "databases {\n  main {\n    profile: postgresql\n    nonsense: \"x\"\n  }\n}\n", "nonsense"},
		{"auth", "auth {\n  methods: [email-password]\n  nonsense: \"x\"\n}\n", "nonsense"},
		{"auth", "auth { vendor: { name: \"example\", tenant: \"sample\" } }\n", "tenant"},
		{"auth", "auth { vendor: { name: \"a\", name: \"b\" } }\n", "declared twice"},
		{"auth", "auth { methods: [email-password]\n  methods: [device] }\n", "declared twice"},
		{"auth", "auth { vendor: {} }\n", "auth.vendor"},
	} {
		t.Run(test.name, func(t *testing.T) {
			file := Parse("chik/"+test.name+".chik", test.source)
			if len(file.Diagnostics) != 0 {
				t.Fatalf("the file should parse: %+v", file.Diagnostics)
			}
			_, err := ToYAML(file)
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("unknown entry was accepted: %v", err)
			}
			if !strings.Contains(err.Error(), "chik/"+test.name+".chik:") {
				t.Fatalf("error has no file and position:\n%v", err)
			}
		})
	}
}

// TestKnownEntriesStillConvert keeps the refusal from swallowing the entries
// the beta does map.
func TestKnownEntriesStillConvert(t *testing.T) {
	source := "project {\n  name: \"demo\"\n  server: typescript\n  clients: [typescript]\n}\n"
	file := Parse("chik/project.chik", source)
	data, err := ToYAML(file)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"project:", "name: \"demo\"", "language: \"typescript\"", "clients: [\"typescript\"]"} {
		if !strings.Contains(string(data), want) {
			t.Fatalf("converted YAML lacks %q:\n%s", want, data)
		}
	}
}

// TestProjectStorageAndVaultRenderAtTheTopLevel pins the corpus project form.
// Storage and vault are top-level YAML keys and the server block stays under
// generation; the first gate measurement failed the storage and vault tasks
// because the conversion wrote them where the compiler does not read them.
func TestProjectStorageAndVaultRenderAtTheTopLevel(t *testing.T) {
	source := "project {\n  name: \"files\"\n  server: typescript\n  clients: [typescript]\n  storage: { assets: s3 }\n  vault: chickinfry\n}\n"
	file := Parse("chik/project.chik", source)
	if len(file.Diagnostics) != 0 {
		t.Fatalf("diagnostics: %+v", file.Diagnostics)
	}
	data, err := ToYAML(file)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"project:\n  name: \"files\"\n",
		"storage:\n  assets: \"s3\"\n",
		"generation:\n  server:\n    language: \"typescript\"\n",
		"vault: \"chickinfry\"\n",
	} {
		if !strings.Contains(string(data), want) {
			t.Fatalf("converted YAML lacks %q:\n%s", want, data)
		}
	}
}

func TestProjectWebPushRoundTrips(t *testing.T) {
	for _, value := range []string{"true", "false"} {
		yaml := "project: {}\n# Browser notifications\nweb_push: " + value + "\n"
		text, diagnostics := Convert("project", []byte(yaml))
		if len(diagnostics) != 0 || !strings.Contains(text, "// Browser notifications\n  web_push: "+value) {
			t.Fatalf("converted = %q, %+v", text, diagnostics)
		}
		data, err := ToYAML(Parse("chik/project.chik", text))
		if err != nil || !strings.Contains(string(data), "\nweb_push: "+value+"\n") {
			t.Fatalf("rendered = %q, %v", data, err)
		}
	}
	for _, value := range []string{`"true"`, "null", "[]"} {
		if _, diagnostics := Convert("project", []byte("web_push: "+value)); len(diagnostics) == 0 {
			t.Fatalf("converted invalid value %q", value)
		}
		if _, err := ToYAML(Parse("chik/project.chik", "project { web_push: "+value+" }")); err == nil {
			t.Fatalf("rendered invalid value %q", value)
		}
	}
	for _, value := range []string{`true { extra: "ignored" }`, "false {}"} {
		if _, err := ToYAML(Parse("chik/project.chik", "project { web_push: "+value+" }")); err == nil {
			t.Errorf("rendered invalid value %q", value)
		}
	}
}

func TestInternalOperationRoundTrips(t *testing.T) {
	const prefix = "services:\n  jobs:\n    operations:\n      digest:\n"
	source := prefix + "        internal: true\n        input:\n          topic_name: string\n      internal:\n        input:\n          topic_name: string\n"
	chik, diagnostics := Convert("api", []byte(source))
	if len(diagnostics) != 0 || !strings.Contains(chik, "internal digest(") || !strings.Contains(chik, "      internal(") {
		t.Fatalf("converted = %q, %+v", chik, diagnostics)
	}
	data, err := ToYAML(Parse("chik/api.chik", chik))
	if err != nil || !strings.Contains(string(data), "      digest:\n        internal: true\n") || strings.Count(string(data), "internal: true") != 1 {
		t.Fatalf("rendered = %q, %v", data, err)
	}
	for _, content := range []string{`internal: "true"`, "internal: true\n        path: /digest", "internal: true\n        internal: false"} {
		if _, diagnostics := Convert("api", []byte(prefix+"        "+content+"\n")); len(diagnostics) == 0 {
			t.Fatalf("converted invalid operation %q", content)
		}
	}
}

func TestProjectRefusesNonMapKV(t *testing.T) {
	file := Parse("chik/project.chik", "project { kv: [results] }")
	if findDiagnostic(file, CodeInvalidModifier) == nil {
		t.Fatalf("expected CHK0303 for non-map kv, got %+v", file.Diagnostics)
	}
	data, err := ToYAML(file)
	if len(data) != 0 || err == nil || !strings.Contains(err.Error(), "kv must map store names to kinds") {
		t.Fatalf("ToYAML = %q, %v", data, err)
	}
}

func TestProjectRefusesInvalidKV(t *testing.T) {
	for _, test := range []struct {
		name, stores, message string
		line                  int
	}{
		{"duplicate", "    menu: results,\n    menu: counters", `kv store "menu" is declared twice`, 4},
	} {
		t.Run(test.name, func(t *testing.T) {
			file := Parse("chik/project.chik", "project {\n  kv: {\n"+test.stores+"\n  }\n}\n")
			if len(file.Diagnostics) != 0 {
				t.Fatalf("diagnostics: %+v", file.Diagnostics)
			}
			data, err := ToYAML(file)
			renderError, ok := errors.AsType[*Error](err)
			if len(data) != 0 || !ok || len(renderError.Diagnostics) != 1 {
				t.Fatalf("ToYAML = %q, %v", data, err)
			}
			diagnostic := renderError.Diagnostics[0]
			if diagnostic.Range.Start != (Pos{Line: test.line, Column: 5}) || diagnostic.Message != test.message {
				t.Fatalf("diagnostic does not identify the invalid store: %+v", diagnostic)
			}
		})
	}
	for _, test := range []struct {
		name, stores, message string
	}{
		{"true", "    menu: true", "unknown kv \"true\"; expected one of: results, counters"},
		{"false", "    menu: false", "unknown kv \"false\"; expected one of: results, counters"},
		{"number", "    menu: 42", "kv must be one of: results, counters"},
		{"null", "    menu: null", "unknown kv \"null\"; expected one of: results, counters"},
		{"quoted", `    menu: "results"`, `kv values are written without quotes; write results instead of "results"`},
	} {
		t.Run(test.name, func(t *testing.T) {
			file := Parse("chik/project.chik", "project {\n  kv: {\n"+test.stores+"\n  }\n}\n")
			if len(file.Diagnostics) != 1 || file.Diagnostics[0].Message != test.message {
				t.Fatalf("diagnostics = %+v, want %q", file.Diagnostics, test.message)
			}
		})
	}
}

func TestProjectRendersKVKindsAsStrings(t *testing.T) {
	assertRenderedYAML(t, "project", `project { name: demo; kv: { menu: results, rate: counters } }`,
		[]byte("project: {name: demo}\nkv: {menu: results, rate: counters}\n"))
}

func TestProjectRendersNamedAIConnection(t *testing.T) {
	source := `project {
  name: "demo"
  ai: { primary: { provider: "gateway", snapshot: "chik/ai/model\udb40\udc01.json" } }
  capabilities: { control_plane: control-plane }
}`
	file := Parse("chik/project.chik", source)
	if len(file.Diagnostics) != 0 {
		t.Fatalf("diagnostics: %+v", file.Diagnostics)
	}
	data, err := ToYAML(file)
	if err != nil {
		t.Fatal(err)
	}
	want := "ai:\n  \"primary\":\n    provider: \"gateway\"\n    snapshot: \"chik/ai/model\\U000e0001.json\"\n"
	if !strings.Contains(string(data), want) {
		t.Fatalf("converted YAML lacks %q:\n%s", want, data)
	}
	converted, diagnostics := Convert("project", data)
	if len(diagnostics) != 0 {
		t.Fatalf("convert diagnostics: %+v", diagnostics)
	}
	again, err := ToYAML(Parse("chik/project.chik", converted))
	if err != nil || string(again) != string(data) {
		t.Fatalf("project round trip = %q, %v", again, err)
	}
}

func TestProjectConvertPreservesMappingComments(t *testing.T) {
	for _, declaration := range []string{
		"capabilities: {control_plane: control-plane} # Whole mapping.\n",
		"capabilities: # Whole mapping.\n  control_plane: control-plane\n",
		"ai:\n  primary: {provider: gateway, snapshot: chik/ai/primary.json} # Whole mapping.\n",
	} {
		source, diagnostics := Convert("project", []byte("project: {name: demo}\n"+declaration))
		if len(diagnostics) != 0 {
			t.Fatalf("convert %q: %+v", declaration, diagnostics)
		}
		if strings.Count(source, "// Whole mapping.") != 1 {
			t.Errorf("comment from %q was not preserved:\n%s", declaration, source)
		}
	}
}

func TestProjectRefusesInvalidAIConnection(t *testing.T) {
	for _, source := range []string{
		`project { ai: ["gateway"] }`,
		`project { ai: { primary: "gateway" } }`,
		`project { ai: { primary: { snapshot: "x", provider: ["gateway"] } } }`,
		`project { ai: { primary: { snapshot: "x", provider: "gateway", credential: "example" } } }`,
		`project { ai: { primary: { snapshot: "x", snapshot: "y", provider: "gateway" } } }`,
		`project { ai: { primary: { provider: "gateway" } } }`,
	} {
		file := Parse("chik/project.chik", source)
		if data, err := ToYAML(file); len(data) != 0 || err == nil {
			t.Fatalf("ToYAML(%q) = %q, %v", source, data, err)
		}
	}
}

// TestJobsRenderToYAML pins the YAML a jobs block renders to: one jobs key, the
// keys the author wrote in that order, no defaults, and values that keep their
// type on the way through the YAML reader.
func TestJobsRenderToYAML(t *testing.T) {
	source := "jobs {\n" +
		"  daily_digest {\n" +
		"    operation: \"posts.digest\"\n" +
		"    input: { value: \"scheduled\", port: 080, ratio: 1.50, whole: 2.0, flag: true, note: null, mode: fast, tags: [\"a\", 2] }\n" +
		"    schedule: { cron: \"  30   9 * * * \" }\n" +
		"    time_zone: \"Asia/Seoul\"\n" +
		"    timeout_seconds: 600\n" +
		"  }\n" +
		"  cleanup {\n" +
		"    operation: \"posts.prune\"\n" +
		"    schedule: { preset: daily }\n" +
		"    retries: 0\n" +
		"    checkin_margin: 3\n" +
		"    failure_threshold: 2\n" +
		"    recovery_threshold: 4\n" +
		"  }\n" +
		"}\n"
	file := Parse("chik/jobs.chik", source)
	if len(file.Diagnostics) != 0 {
		t.Fatalf("diagnostics: %+v", file.Diagnostics)
	}
	data, err := ToYAML(file)
	if err != nil {
		t.Fatal(err)
	}
	want := "jobs:\n" +
		"  \"daily_digest\":\n" +
		"    operation: \"posts.digest\"\n" +
		"    input: {\"value\": \"scheduled\", \"port\": 80, \"ratio\": 1.5, \"whole\": 2.0, \"flag\": true, \"note\": null, \"mode\": \"fast\", \"tags\": [\"a\", 2]}\n" +
		"    schedule: {cron: \"30 9 * * *\"}\n" +
		"    time_zone: \"Asia/Seoul\"\n" +
		"    timeout_seconds: 600\n" +
		"  \"cleanup\":\n" +
		"    operation: \"posts.prune\"\n" +
		"    schedule: {preset: \"daily\"}\n" +
		"    retries: 0\n" +
		"    checkin_margin: 3\n" +
		"    failure_threshold: 2\n" +
		"    recovery_threshold: 4\n"
	if string(data) != want {
		t.Fatalf("rendered YAML differs\nwant:\n%s\ngot:\n%s", want, data)
	}
	// The input is written as a flow mapping, so it is YAML and the reader has
	// to see the values the file spells.
	var decoded struct {
		Jobs map[string]struct {
			Input map[string]any `yaml:"input"`
		} `yaml:"jobs"`
	}
	if err := yaml.Unmarshal(data, &decoded); err != nil {
		t.Fatalf("rendered YAML does not decode: %v", err)
	}
	input := decoded.Jobs["daily_digest"].Input
	if input["port"] != 80 || input["ratio"] != 1.5 || input["whole"] != float64(2) ||
		input["flag"] != true || input["note"] != nil || input["mode"] != "fast" {
		t.Fatalf("input decoded as %#v", input)
	}
}

// TestEmptyJobsBlockRendersAnEmptyMapping keeps an empty block from becoming a
// null jobs key, which the YAML form reads as a broken declaration.
func TestEmptyJobsBlockRendersAnEmptyMapping(t *testing.T) {
	data, err := ToYAML(Parse("chik/jobs.chik", "jobs {\n}\n"))
	if err != nil || string(data) != "jobs: {}\n" {
		t.Fatalf("rendered = %q, %v", data, err)
	}
}

// TestJobsRefuseBrokenRules covers each rule the text of a jobs file can
// break. The refusal names the job and the key, so a reader finds the line
// without compiling the project.
func TestJobsRefuseBrokenRules(t *testing.T) {
	const operation, schedule = `operation: "posts.digest"`, `schedule: { preset: daily }`
	// A job is valid until a line after the two it needs breaks a rule.
	job := func(lines ...string) string {
		return "jobs {\n  a {\n    " + strings.Join(lines, "\n    ") + "\n  }\n}\n"
	}
	with := func(lines ...string) string {
		return job(append([]string{operation, schedule}, lines...)...)
	}
	// refuse checks that a syntactically valid file is refused at its path with
	// the rule it broke, and that the refusal carries a file and position.
	refuse := func(t *testing.T, source, path, want string) {
		t.Helper()
		file := Parse("chik/jobs.chik", source)
		if len(file.Diagnostics) != 0 {
			t.Fatalf("the source should parse: %+v", file.Diagnostics)
		}
		data, err := ToYAML(file)
		var declaration *Error
		if data != nil || !errors.As(err, &declaration) {
			t.Fatalf("ToYAML = %q, %v", data, err)
		}
		diagnostic := declaration.Diagnostics[0]
		if diagnostic.Code != CodeConvertUnsupported || diagnostic.Path != path || !strings.Contains(err.Error(), want) {
			t.Fatalf("refusal = %+v, want %s at %s mentioning %q", diagnostic, CodeConvertUnsupported, path, want)
		}
		if !strings.Contains(err.Error(), "chik/jobs.chik:") {
			t.Fatalf("refusal has no file and position:\n%v", err)
		}
	}
	for _, test := range []struct{ name, source, path, want string }{
		{"unknown key", with(`timezone: "UTC"`), "jobs.a.timezone", "timezone has no YAML form"},
		{"key declared twice", with(`retries: 1`, `retries: 2`), "jobs.a.retries", "retries is declared twice"},
		{"fractional check-in margin", with(`checkin_margin: 1.5`), "jobs.a.checkin_margin", "checkin_margin must be a whole number between 1 and 40320"},
		{"time zone as a name", with(`time_zone: daily`), "jobs.a.time_zone", "time_zone must be a string"},
		{"missing operation", job(schedule), "jobs.a", "a job needs operation"},
		{"missing schedule", job(operation), "jobs.a", "a job needs schedule"},
		{"unqualified operation", job(`operation: "digest"`, schedule), "jobs.a.operation", `operation must name an operation as "service.operation"`},
		{"operation in the wrong case", job(`operation: "Posts.digest"`, schedule), "jobs.a.operation", `operation must name an operation as "service.operation"`},
		{"schedule with neither", job(operation, `schedule: {}`), "jobs.a.schedule", "schedule must specify exactly one of cron or preset"},
		{"schedule with both", job(operation, `schedule: { cron: "0 0 * * *", preset: daily }`), "jobs.a.schedule", "schedule must specify exactly one of cron or preset"},
		{"cron with four fields", job(operation, `schedule: { cron: "0 0 * *" }`), "jobs.a.schedule.cron", "cron must contain five fields with a one-minute minimum interval"},
		{"cron descriptor", job(operation, `schedule: { cron: "@daily" }`), "jobs.a.schedule.cron", "cron must contain five fields with a one-minute minimum interval"},
		{"cron with a time zone prefix", job(operation, `schedule: { cron: "CRON_TZ=UTC 0 0 * * *" }`), "jobs.a.schedule.cron", "cron must contain five fields with a one-minute minimum interval"},
		{"input value with no form", with(`input: { a: 1.2.3 }`), "jobs.a.input", "input must hold only strings, numbers, booleans, null, lists, and mappings"},
		{"input key declared twice", with(`input: { a: 1, a: 2 }`), "jobs.a.input", "input must hold only strings, numbers, booleans, null, lists, and mappings"},
		{"integer too large for 64 bits", with(`input: { a: 99999999999999999999 }`), "jobs.a.input", "input must hold only strings, numbers, booleans, null, lists, and mappings"},
		{"input above the size limit", with(`input: { text: "` + strings.Repeat("a", 4<<20) + `" }`), "jobs.a.input", "input must be no larger than 4 MiB"},
		{"job name in the wrong case", "jobs {\n  Daily {\n    " + operation + "\n    " + schedule + "\n  }\n}\n", "jobs.Daily", "job names use lower_snake_case"},
		{"job name declared twice", "jobs {\n  a {\n    " + operation + "\n    " + schedule + "\n  }\n  a {\n    " + operation + "\n    " + schedule + "\n  }\n}\n", "jobs.a", `job "a" is declared twice`},
	} {
		t.Run(test.name, func(t *testing.T) {
			refuse(t, test.source, test.path, test.want)
		})
	}
	t.Run("input that is not a mapping", func(t *testing.T) {
		file := Parse("chik/jobs.chik", with(`input: []`))
		if findDiagnostic(file, CodeInvalidModifier) == nil {
			t.Fatalf("expected CHK0303 for non-record input, got %+v", file.Diagnostics)
		}
		if data, err := ToYAML(file); data != nil || err == nil || !strings.Contains(err.Error(), "input must be a mapping") {
			t.Fatalf("ToYAML = %q, %v", data, err)
		}
	})
	t.Run("unknown preset", func(t *testing.T) {
		file := Parse("chik/jobs.chik", job(operation, `schedule: { preset: hourley }`))
		if len(file.Diagnostics) != 1 || file.Diagnostics[0].Code != CodeInvalidModifier || file.Diagnostics[0].Path != "jobs.a.schedule.preset" ||
			!strings.Contains(file.Diagnostics[0].Message, `unknown preset "hourley"`) {
			t.Fatalf("unknown preset diagnostic = %+v", file.Diagnostics)
		}
	})
	t.Run("quoted preset", func(t *testing.T) {
		file := Parse("chik/jobs.chik", job(operation, `schedule: { preset: "daily" }`))
		if len(file.Diagnostics) != 1 || file.Diagnostics[0].Code != CodeInvalidModifier ||
			!strings.Contains(file.Diagnostics[0].Message, "without quotes; write daily") {
			t.Fatalf("quoted preset diagnostic = %+v", file.Diagnostics)
		}
	})
	// Each whole-number key keeps its own bounds, so each is pinned on both ends.
	for key, bounds := range map[string][2]int{
		"timeout_seconds": {1, 600}, "retries": {0, 10}, "checkin_margin": {1, 40320},
		"failure_threshold": {1, 720}, "recovery_threshold": {1, 720},
	} {
		for _, value := range []int{bounds[0] - 1, bounds[1] + 1} {
			t.Run(key+" "+strconv.Itoa(value), func(t *testing.T) {
				refuse(t, with(key+": "+strconv.Itoa(value)), "jobs.a."+key,
					fmt.Sprintf("%s must be a whole number between %d and %d", key, bounds[0], bounds[1]))
			})
		}
	}
}

// TestJobsInputSizeCountsStoredJSON pins the 4 MiB input limit to the bytes
// the compiler stores: the JSON encoding of the decoded mapping. The YAML
// flow spelling adds a space after each colon, so measuring the YAML text
// refuses an input whose stored JSON is exactly 4 MiB. Characters the
// compiler encoder escapes differently from a stock encoder must also count
// as the compiler counts them, so an input at the limit passes and one byte
// over the limit is refused.
func TestJobsInputSizeCountsStoredJSON(t *testing.T) {
	const operation, schedule = `operation: "posts.digest"`, `schedule: { preset: daily }`
	job := func(fill string) string {
		return "jobs {\n  a {\n    " + operation + "\n    " + schedule + "\n    input: { x: \"" + fill + "\" }\n  }\n}\n"
	}
	// The stored JSON is {"x":"..."}: eight bytes around the fill, so a fill
	// of 4 MiB minus eight letters lands exactly on the limit.
	for _, fill := range []string{strings.Repeat("a", 4<<20-8), strings.Repeat("&", 4<<20-8)} {
		file := Parse("chik/jobs.chik", job(fill))
		if len(file.Diagnostics) != 0 {
			t.Fatalf("the source should parse: %+v", file.Diagnostics)
		}
		if _, err := ToYAML(file); err != nil {
			t.Fatalf("an input whose stored JSON is exactly 4 MiB must render: %v", err)
		}
	}
	for _, fill := range []string{strings.Repeat("a", 4<<20-7), strings.Repeat("&", 4<<20-7)} {
		file := Parse("chik/jobs.chik", job(fill))
		if len(file.Diagnostics) != 0 {
			t.Fatalf("the source should parse: %+v", file.Diagnostics)
		}
		if _, err := ToYAML(file); err == nil {
			t.Fatalf("an input whose stored JSON is one byte over 4 MiB must be refused")
		}
	}
}

// TestOperationParametersShareOneInputMapping pins the YAML input shape: one
// input mapping per operation no matter how many parameters it takes. Opening
// the mapping per parameter repeats the key, which YAML rejects.
func TestOperationParametersShareOneInputMapping(t *testing.T) {
	source := "services {\n  posts {\n    operations {\n      create(title: string, subtitle: string) -> { id: id }\n    }\n  }\n}\n"
	file := Parse("chik/api.chik", source)
	if len(file.Diagnostics) != 0 {
		t.Fatalf("diagnostics: %+v", file.Diagnostics)
	}
	data, err := ToYAML(file)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(data), "input:") != 1 {
		t.Fatalf("an operation with two parameters must open one input mapping:\n%s", data)
	}
	for _, want := range []string{"title: {type: string}", "subtitle: {type: string}"} {
		if !strings.Contains(string(data), want) {
			t.Fatalf("converted YAML lacks %q:\n%s", want, data)
		}
	}
}

// TestObjectListRendersItemListFields pins the corpus list form: the element
// record becomes the list's item fields. Reading the element without its
// list modifier used to render the record bare, which the compiler refuses
// with unknown field.
func TestObjectListRendersItemListFields(t *testing.T) {
	source := "services {\n  posts {\n    operations {\n      list() -> { rows: { id: id, title: string }[] }\n    }\n  }\n}\n"
	file := Parse("chik/api.chik", source)
	if len(file.Diagnostics) != 0 {
		t.Fatalf("diagnostics: %+v", file.Diagnostics)
	}
	data, err := ToYAML(file)
	if err != nil {
		t.Fatal(err)
	}
	want := "rows: {type: list, items: {id: {type: id}, title: {type: string}}}"
	if !strings.Contains(string(data), want) {
		t.Fatalf("converted YAML lacks %q:\n%s", want, data)
	}
}

// TestNullableObjectListInputRenders keeps the nullable marker with the list
// it modifies instead of narrowing the field to a nullable scalar.
func TestNullableObjectListInputRenders(t *testing.T) {
	source := "services {\n  posts {\n    operations {\n      create(tags: { name: string }[]?) -> { id: id }\n    }\n  }\n}\n"
	file := Parse("chik/api.chik", source)
	if len(file.Diagnostics) != 0 {
		t.Fatalf("diagnostics: %+v", file.Diagnostics)
	}
	data, err := ToYAML(file)
	if err != nil {
		t.Fatal(err)
	}
	want := "tags: {type: list, items: {name: {type: string}}, nullable: true}"
	if !strings.Contains(string(data), want) {
		t.Fatalf("converted YAML lacks %q:\n%s", want, data)
	}
}

// TestScalarListIsRefusedNotNarrowed keeps a list of scalars from compiling
// as the scalar alone: the YAML surface declares object lists only, so the
// refusal names the list the author wrote.
func TestScalarListIsRefusedNotNarrowed(t *testing.T) {
	source := "services {\n  posts {\n    operations {\n      list() -> { rows: string[] }\n    }\n  }\n}\n"
	file := Parse("chik/api.chik", source)
	if len(file.Diagnostics) != 0 {
		t.Fatalf("diagnostics: %+v", file.Diagnostics)
	}
	_, err := ToYAML(file)
	if err == nil || !strings.Contains(err.Error(), "object lists only") {
		t.Fatalf("a list of scalars must be refused, not narrowed: %v", err)
	}
	if !strings.Contains(err.Error(), "chik/api.chik:") {
		t.Fatalf("error has no file and position:\n%v", err)
	}
}

func TestRecordsRenderAsYAML(t *testing.T) {
	root := filepath.Join(corpusRoot(t), "conformance")
	want, err := os.ReadFile(filepath.Join(root, "convert", "api_records", "input.yml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name string
		path string
	}{
		{"inline", filepath.Join(root, "convert", "api_records", "expected", "api.chik")},
		{"named", filepath.Join(root, "roundtrip", "named_records", "input.chik")},
	} {
		t.Run(test.name, func(t *testing.T) {
			source, err := os.ReadFile(test.path)
			if err != nil {
				t.Fatal(err)
			}
			assertRenderedYAML(t, "api", string(source), want)
		})
	}
}

func assertRenderedYAML(t *testing.T, role, source string, want []byte) {
	t.Helper()
	file := Parse("chik/"+role+".chik", source)
	if len(file.Diagnostics) != 0 {
		t.Fatalf("diagnostics: %+v", file.Diagnostics)
	}
	got, err := ToYAML(file)
	if err != nil {
		t.Fatal(err)
	}
	var gotValue, wantValue any
	if err := yaml.Unmarshal(got, &gotValue); err != nil {
		t.Fatal(err)
	}
	if err := yaml.Unmarshal(want, &wantValue); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(gotValue, wantValue) {
		t.Fatalf("rendered YAML differs\nwant:\n%s\ngot:\n%s", want, got)
	}
}

// TestTypesOnlyFileRendersNothing pins the absent-role semantics of a file
// that only names records: nothing it declares reaches the YAML form, so the
// check treats the role as absent instead of handing the compiler an empty
// file it can only refuse with EOF.
func TestTypesOnlyFileRendersNothing(t *testing.T) {
	source := "types {\n  Post = { id: id }\n}\n"
	file := Parse("chik/api.chik", source)
	if len(file.Diagnostics) != 0 {
		t.Fatalf("diagnostics: %+v", file.Diagnostics)
	}
	data, err := ToYAML(file)
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(data)) != "" {
		t.Fatalf("a types-only file must render to nothing:\n%s", data)
	}
}

// TestCapabilitiesConvertToTheProjectKey keeps the .chik form the beta scope
// documents reaching the compiler. The retired extensions list is not an
// equivalent: it has no author handle, and the compiler no longer reads it.
func TestCapabilitiesConvertToTheProjectKey(t *testing.T) {
	source := "project {\n  name: \"acme\"\n  server: typescript\n  capabilities: { control_plane: control-plane }\n}\n"
	file := Parse("chik/project.chik", source)
	if len(file.Diagnostics) != 0 {
		t.Fatalf("diagnostics: %+v", file.Diagnostics)
	}
	data, err := ToYAML(file)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "capabilities:\n  control_plane: \"control-plane\"\n") {
		t.Fatalf("converted YAML lacks the capability map:\n%s", data)
	}
	if strings.Contains(string(data), "extensions:") {
		t.Fatalf("converted YAML uses the retired extensions key:\n%s", data)
	}
	// Formatting must not change what the file means.
	formatted := Format(file)
	again, err := ToYAML(Parse("chik/project.chik", formatted))
	if err != nil || string(again) != string(data) {
		t.Fatalf("format changed the converted YAML: %v\n%s", err, again)
	}
}

// TestDuplicateCapabilityPointsAtTheSource keeps a duplicate from reaching the
// YAML decoder, which would report a line the .chik file does not have.
func TestDuplicateCapabilityPointsAtTheSource(t *testing.T) {
	source := "project {\n  name: \"acme\"\n  capabilities: { control_plane: control-plane, control_plane: control-plane }\n}\n"
	file := Parse("chik/project.chik", source)
	_, err := ToYAML(file)
	if err == nil {
		t.Fatal("a duplicate capability was accepted")
	}
	if !strings.Contains(err.Error(), "chik/project.chik:3:") {
		t.Fatalf("error does not point at the source line:\n%v", err)
	}
}

// TestCapabilitiesMustBeANamedMap keeps a list from being read as a map. The
// name is the author's handle, and a list has none.
func TestCapabilitiesMustBeANamedMap(t *testing.T) {
	source := "project {\n  name: \"acme\"\n  capabilities: [control-plane]\n}\n"
	file := Parse("chik/project.chik", source)
	_, err := ToYAML(file)
	if err == nil || !strings.Contains(err.Error(), "name-keyed map") {
		t.Fatalf("a capability list was accepted: %v", err)
	}
}

func TestToYAMLRefusesUnreleasedOperationPrice(t *testing.T) {
	file := Parse("api.chik", "services { catalog { operations { search() -> {} price 0.50 usd } } }")
	if output, err := ToYAML(file); err == nil || !strings.Contains(err.Error(), "price") || len(output) != 0 {
		t.Fatalf("priced operation must not render as a free one: output=%q, error=%v", output, err)
	}
}
