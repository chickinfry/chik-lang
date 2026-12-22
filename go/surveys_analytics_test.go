package chiklang

import (
	"reflect"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

func TestParseAndRenderAnalyticsAndSurveys(t *testing.T) {
	analyticsSrc := `types {
  OrderMeta = { sku: string, note: string? optional }
}

analytics {
  collection {
    events: true
    consent: "required"
  }
  events {
    order_paid {
      from: ["server", "web"]
      fields: {
        order_id: id,
        meta: OrderMeta,
      }
    }
  }
}
`
	file := Parse("chik/analytics.chik", analyticsSrc)
	if len(file.Diagnostics) != 0 {
		t.Fatalf("unexpected analytics diagnostics: %+v", file.Diagnostics)
	}
	if diags := Check(file); len(diags) != 0 {
		t.Fatalf("unexpected analytics check diagnostics: %+v", diags)
	}
	out, err := ToYAML(file)
	if err != nil {
		t.Fatalf("ToYAML analytics failed: %v", err)
	}
	var parsed map[string]any
	if err := yaml.Unmarshal(out, &parsed); err != nil {
		t.Fatalf("rendered analytics YAML invalid: %v\n%s", err, out)
	}
	collection, _ := parsed["collection"].(map[string]any)
	if collection["events"] != true || collection["consent"] != "required" {
		t.Fatalf("unexpected collection: %+v", collection)
	}
	events, _ := parsed["events"].(map[string]any)
	orderPaid, _ := events["order_paid"].(map[string]any)
	fields, _ := orderPaid["fields"].(map[string]any)
	if _, ok := fields["order_id"]; !ok {
		t.Fatalf("missing order_id field in %s", out)
	}
	if _, ok := fields["meta"]; !ok {
		t.Fatalf("missing expanded meta field in %s", out)
	}

	surveysSrc := `surveys {
  referral_score {
    locales: ["en", "fr"]
    show_after: "order_paid"
    share: 25
    stop_after: 500
    questions {
      recommend {
        type: "score"
        question: {en: "Would you recommend this?", fr: "Le recommanderiez-vous ?"}
        labels: [{en: "No", fr: "Non"}, {en: "Yes", fr: "Oui"}]
      }
    }
  }
  first_visit {
    locales: ["en"]
    once: false
    questions {
      source {
        type: "choice"
        required: true
        question: {en: "How did you first hear about us?"}
        choices: [
          {value: "friend", label: {en: "Friend"}},
          {value: "2_10", label: {en: "Two to ten"}},
          {value: "other", label: {en: "Other"}, other: true},
        ]
      }
    }
  }
}
`
	sFile := Parse("chik/surveys.chik", surveysSrc)
	if len(sFile.Diagnostics) != 0 {
		t.Fatalf("unexpected surveys diagnostics: %+v", sFile.Diagnostics)
	}
	if diags := Check(sFile); len(diags) != 0 {
		t.Fatalf("unexpected surveys check diagnostics: %+v", diags)
	}
	sOut, err := ToYAML(sFile)
	if err != nil {
		t.Fatalf("ToYAML surveys failed: %v", err)
	}
	var sParsed map[string]any
	if err := yaml.Unmarshal(sOut, &sParsed); err != nil {
		t.Fatalf("rendered surveys YAML invalid: %v\n%s", err, sOut)
	}
	surveysMap, _ := sParsed["surveys"].(map[string]any)
	if len(surveysMap) != 2 {
		t.Fatalf("expected 2 surveys, got %d:\n%s", len(surveysMap), sOut)
	}
}

func TestIncompleteBlocksNeverHangParser(t *testing.T) {
	cases := []struct {
		name   string
		path   string
		source string
	}{
		{name: "bare survey name", path: "chik/surveys.chik", source: "surveys {\n  nps\n}\n"},
		{name: "bare setting in survey", path: "chik/surveys.chik", source: "surveys {\n  nps {\n    question\n  }\n}\n"},
		{name: "bare analytics section", path: "chik/analytics.chik", source: "analytics {\n  events\n}\n"},
		{name: "bare event name", path: "chik/analytics.chik", source: "analytics {\n  events {\n    order_paid\n  }\n}\n"},
		{name: "bare collection setting", path: "chik/analytics.chik", source: "analytics {\n  collection {\n    events\n  }\n}\n"},
		{name: "bare schema ident", path: "chik/schema.chik", source: "database {\n  tables\n}\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			file := Parse(tc.path, tc.source)
			if len(file.Diagnostics) == 0 {
				t.Fatalf("expected parse diagnostic for incomplete input %q", tc.source)
			}
		})
	}
}

func TestAllowEmptyOptionalAnalyticsAndSurveysFiles(t *testing.T) {
	for _, path := range []string{"chik/analytics.chik", "chik/surveys.chik"} {
		file := Parse(path, "// Notes only\n")
		if len(file.Diagnostics) != 0 {
			t.Fatalf("%s: expected empty comment-only file to parse cleanly, got %+v", path, file.Diagnostics)
		}
	}
}

func TestCheckAnalyticsAndSurveysDiagnostics(t *testing.T) {
	cases := []struct {
		name     string
		path     string
		source   string
		wantCode string
	}{
		{
			name:     "duplicate survey name",
			path:     "chik/surveys.chik",
			source:   "surveys {\n  nps { locales: [\"en\"] questions { q { type: \"text\" question: {en: \"Q\"} } } }\n  nps { locales: [\"en\"] questions { q { type: \"text\" question: {en: \"Q\"} } } }\n}\n",
			wantCode: CodeDuplicateName,
		},
		{
			name:     "non-snake survey name",
			path:     "chik/surveys.chik",
			source:   "surveys {\n  BadName { locales: [\"en\"] questions { q { type: \"text\" question: {en: \"Q\"} } } }\n}\n",
			wantCode: CodeInvalidName,
		},
		{
			name:     "duplicate question name",
			path:     "chik/surveys.chik",
			source:   "surveys {\n  nps { locales: [\"en\"] questions { q { type: \"text\" question: {en: \"Q\"} } q { type: \"text\" question: {en: \"Q\"} } } }\n}\n",
			wantCode: CodeDuplicateName,
		},
		{
			name:     "invalid question type",
			path:     "chik/surveys.chik",
			source:   "surveys {\n  nps { locales: [\"en\"] questions { q { type: \"bogus\" question: {en: \"Q\"} } } }\n}\n",
			wantCode: CodeInvalidModifier,
		},
		{
			name:     "missing locale text",
			path:     "chik/surveys.chik",
			source:   "surveys {\n  nps { locales: [\"en\"] questions { q { type: \"text\" question: {fr: \"Q\"} } } }\n}\n",
			wantCode: CodeInvalidModifier,
		},
		{
			name:     "plain string question",
			path:     "chik/surveys.chik",
			source:   "surveys {\n  nps { locales: [\"en\"] questions { q { type: \"text\" question: \"Q\" } } }\n}\n",
			wantCode: CodeInvalidModifier,
		},
		{
			name:     "regional locale",
			path:     "chik/surveys.chik",
			source:   "surveys {\n  nps { locales: [\"en-US\"] questions { q { type: \"text\" question: {en: \"Q\"} } } }\n}\n",
			wantCode: CodeInvalidModifier,
		},
		{
			name:     "share above 100",
			path:     "chik/surveys.chik",
			source:   "surveys {\n  nps { locales: [\"en\"] share: 500 questions { q { type: \"text\" question: {en: \"Q\"} } } }\n}\n",
			wantCode: CodeInvalidModifier,
		},
		{
			name:     "share float rejected",
			path:     "chik/surveys.chik",
			source:   "surveys {\n  nps { locales: [\"en\"] share: 1.5 questions { q { type: \"text\" question: {en: \"Q\"} } } }\n}\n",
			wantCode: CodeInvalidModifier,
		},
		{
			name:     "stop_after negative rejected",
			path:     "chik/surveys.chik",
			source:   "surveys {\n  nps { locales: [\"en\"] stop_after: -1 questions { q { type: \"text\" question: {en: \"Q\"} } } }\n}\n",
			wantCode: CodeInvalidModifier,
		},
		{
			name:     "once string rejected",
			path:     "chik/surveys.chik",
			source:   "surveys {\n  nps { locales: [\"en\"] once: \"yes\" questions { q { type: \"text\" question: {en: \"Q\"} } } }\n}\n",
			wantCode: CodeInvalidModifier,
		},
		{
			name:     "required question with share",
			path:     "chik/surveys.chik",
			source:   "surveys {\n  nps { locales: [\"en\"] share: 50 questions { q { type: \"text\" question: {en: \"Q\"} required: true } } }\n}\n",
			wantCode: CodeInvalidModifier,
		},
		{
			name:     "required question with stop_after",
			path:     "chik/surveys.chik",
			source:   "surveys {\n  nps { locales: [\"en\"] stop_after: 5 questions { q { type: \"text\" question: {en: \"Q\"} required: true } } }\n}\n",
			wantCode: CodeInvalidModifier,
		},
		{
			name:     "empty survey missing required keys",
			path:     "chik/surveys.chik",
			source:   "surveys {\n  nps {}\n}\n",
			wantCode: CodeInvalidModifier,
		},
		{
			name:     "choice question missing choices",
			path:     "chik/surveys.chik",
			source:   "surveys {\n  nps { locales: [\"en\"] questions { q { type: \"choice\" question: {en: \"Q\"}  } } }\n}\n",
			wantCode: CodeInvalidModifier,
		},
		{
			name:     "single choice",
			path:     "chik/surveys.chik",
			source:   "surveys {\n  nps { locales: [\"en\"] questions { q { type: \"choice\" question: {en: \"Q\"} choices: [{value: \"a\", label: {en: \"A\"}}] } } }\n}\n",
			wantCode: CodeInvalidModifier,
		},
		{
			name:     "duplicate choice value",
			path:     "chik/surveys.chik",
			source:   "surveys {\n  nps { locales: [\"en\"] questions { q { type: \"choice\" question: {en: \"Q\"} choices: [{value: \"a\", label: {en: \"A\"}}, {value: \"a\", label: {en: \"B\"}}] } } }\n}\n",
			wantCode: CodeInvalidModifier,
		},
		{
			name:     "two other choices",
			path:     "chik/surveys.chik",
			source:   "surveys {\n  nps { locales: [\"en\"] questions { q { type: \"choice\" question: {en: \"Q\"} choices: [{value: \"a\", label: {en: \"A\"}, other: true}, {value: \"b\", label: {en: \"B\"}, other: true}] } } }\n}\n",
			wantCode: CodeInvalidModifier,
		},
		{
			name:     "labels on a text question",
			path:     "chik/surveys.chik",
			source:   "surveys {\n  nps { locales: [\"en\"] questions { q { type: \"text\" question: {en: \"Q\"} labels: [{en: \"A\"}, {en: \"B\"}] } } }\n}\n",
			wantCode: CodeInvalidModifier,
		},
		{
			name:     "form text without a locale",
			path:     "chik/surveys.chik",
			source:   "surveys {\n  nps { locales: [\"en\", \"fr\"] text: {send: {en: \"Go\"}} questions { q { type: \"text\" question: {en: \"Q\", fr: \"Q\"} } } }\n}\n",
			wantCode: CodeInvalidModifier,
		},
		{
			name:     "form text with an extra locale",
			path:     "chik/surveys.chik",
			source:   "surveys {\n  nps { locales: [\"en\", \"fr\"] text: {send: {en: \"Go\", fr: \"Oui\", de: \"Los\"}} questions { q { type: \"text\" question: {en: \"Q\", fr: \"Q\"} } } }\n}\n",
			wantCode: CodeInvalidModifier,
		},
		{
			name:     "blank form text",
			path:     "chik/surveys.chik",
			source:   "surveys {\n  nps { locales: [\"en\", \"fr\"] text: {dismiss: {en: \" \", fr: \"Non\"}} questions { q { type: \"text\" question: {en: \"Q\", fr: \"Q\"} } } }\n}\n",
			wantCode: CodeInvalidModifier,
		},
		{
			name:     "form text as a string",
			path:     "chik/surveys.chik",
			source:   "surveys {\n  nps { locales: [\"en\", \"fr\"] text: {send: \"Go\"} questions { q { type: \"text\" question: {en: \"Q\", fr: \"Q\"} } } }\n}\n",
			wantCode: CodeInvalidModifier,
		},
		{
			name:     "unknown form text",
			path:     "chik/surveys.chik",
			source:   "surveys {\n  nps { locales: [\"en\", \"fr\"] text: {cancel: {en: \"No\", fr: \"Non\"}} questions { q { type: \"text\" question: {en: \"Q\", fr: \"Q\"} } } }\n}\n",
			wantCode: CodeInvalidModifier,
		},
		{
			name:     "text that is not a record",
			path:     "chik/surveys.chik",
			source:   "surveys {\n  nps { locales: [\"en\", \"fr\"] text: \"Go\" questions { q { type: \"text\" question: {en: \"Q\", fr: \"Q\"} } } }\n}\n",
			wantCode: CodeInvalidModifier,
		},
		{
			name:     "old single-question form",
			path:     "chik/surveys.chik",
			source:   "surveys {\n  nps { type: \"text\" question: \"Q\" show_after: \"e\" }\n}\n",
			wantCode: CodeInvalidModifier,
		},
		{
			name:     "analytics event missing from",
			path:     "chik/analytics.chik",
			source:   "analytics {\n  events {\n    order_paid {}\n  }\n}\n",
			wantCode: CodeInvalidModifier,
		},
		{
			name:     "stream missing retention_days checked in Check",
			path:     "chik/streams.chik",
			source:   "streams {\n  orders {\n    fields: { order_id: id }\n  }\n}\n",
			wantCode: CodeExpectedName,
		},
		{
			name:     "unknown field type in analytics event",
			path:     "chik/analytics.chik",
			source:   "analytics {\n  events {\n    order_paid {\n      from: [\"server\"]\n      fields: { item: MissingType }\n    }\n  }\n}\n",
			wantCode: CodeUnknownType,
		},
		{
			name:     "non-snake analytics event name",
			path:     "chik/analytics.chik",
			source:   "analytics {\n  events {\n    BadEvent { from: [\"server\"] }\n  }\n}\n",
			wantCode: CodeInvalidName,
		},
		{
			name:     "invalid collection consent",
			path:     "chik/analytics.chik",
			source:   "analytics {\n  collection {\n    events: true\n    consent: \"always\"\n  }\n}\n",
			wantCode: CodeInvalidModifier,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			file := Parse(tc.path, tc.source)
			diags := file.Diagnostics
			found := false
			for _, d := range diags {
				if d.Code == tc.wantCode {
					found = true
					break
				}
			}
			if !found {
				t.Fatalf("expected diagnostic %s, got %+v", tc.wantCode, diags)
			}
		})
	}
}

func TestToYAMLRejectsMalformedAnalyticsAndSurveys(t *testing.T) {
	cases := []struct {
		name   string
		path   string
		source string
	}{
		{
			name:   "non-scalar in from list",
			path:   "chik/analytics.chik",
			source: "analytics {\n  events {\n    e { from: [\"server\", { a: \"b\" }] }\n  }\n}\n",
		},
		{
			name:   "non-record in survey choices",
			path:   "chik/surveys.chik",
			source: "surveys {\n  nps { locales: [\"en\"] questions { q { type: \"choice\" question: {en: \"Q\"} choices: [\"a\", \"b\"] } } }\n}\n",
		},
		{
			name:   "nested value in question text",
			path:   "chik/surveys.chik",
			source: "surveys {\n  nps { locales: [\"en\"] questions { q { type: \"text\" question: {en: {a: \"b\"}} } } }\n}\n",
		},
		{
			name:   "unknown survey key",
			path:   "chik/surveys.chik",
			source: "surveys {\n  nps { locales: [\"en\"] bogus: 1 questions { q { type: \"text\" question: {en: \"Q\"} } } }\n}\n",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			file := Parse(tc.path, tc.source)
			if _, err := ToYAML(file); err == nil {
				t.Fatalf("expected ToYAML error for %s", tc.name)
			}
		})
	}
}

func TestConvertAnalyticsAndSurveysStrictAndRoundTrip(t *testing.T) {
	roundTrips := []struct {
		role string
		yaml string
	}{
		{
			role: "analytics",
			yaml: "collection:\n  events: True\n  consent: required\n",
		},
		{
			role: "surveys",
			yaml: "surveys:\n  quick:\n    once: FALSE\n    show_after: order_paid\n    locales: [en]\n    questions:\n      q:\n        type: text\n        question: {en: \"Any thoughts?\"}\n",
		},
		{
			role: "analytics",
			yaml: "collection:\n  events: true\n  consent: required\nevents:\n  order_paid:\n    from: [server, web]\n    fields:\n      order_id: {type: id}\n      plan: {type: string}\n      note: {type: string, nullable: true, optional: true}\n",
		},
		{
			role: "surveys",
			yaml: "surveys:\n  referral_score:\n    locales: [en, fr]\n    share: 25\n    once: true\n    stop_after: 500\n    questions:\n      recommend:\n        type: score\n        question: {en: \"Recommend?\", fr: \"Recommander ?\"}\n        labels: [{en: \"No\", fr: \"Non\"}, {en: \"Yes\", fr: \"Oui\"}]\n      source:\n        type: choice\n        question: {en: \"Source?\", fr: \"Source ?\"}\n        choices:\n          - {value: \"2_10\", label: {en: \"A\", fr: \"Un\"}}\n          - {value: other, label: {en: \"Other\", fr: \"Autre\"}, other: true}\n",
		},
		{
			role: "surveys",
			yaml: "surveys:\n  quick:\n    locales: [en, fr]\n    text:\n      send: {en: Go, fr: Envoyer}\n      failed: {en: \"Not sent.\", fr: \"Non envoyé.\"}\n    questions:\n      q:\n        type: text\n        question: {en: \"Any thoughts?\", fr: \"Un avis ?\"}\n",
		},
	}
	for _, tc := range roundTrips {
		t.Run("roundtrip/"+tc.role, func(t *testing.T) {
			converted, diags := Convert(tc.role, []byte(tc.yaml))
			if len(diags) != 0 {
				t.Fatalf("Convert(%s) diagnostics: %+v", tc.role, diags)
			}
			file := Parse("chik/"+tc.role+".chik", converted)
			if len(file.Diagnostics) != 0 {
				t.Fatalf("Parse(%s) diagnostics: %+v\n%s", tc.role, file.Diagnostics, converted)
			}
			if checkDiags := Check(file); len(checkDiags) != 0 {
				t.Fatalf("Check(%s) diagnostics: %+v", tc.role, checkDiags)
			}
			rendered, err := ToYAML(file)
			if err != nil {
				t.Fatalf("ToYAML(%s) failed: %v", tc.role, err)
			}
			var want, got any
			if err := yaml.Unmarshal([]byte(tc.yaml), &want); err != nil {
				t.Fatal(err)
			}
			if err := yaml.Unmarshal(rendered, &got); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(want, got) {
				t.Fatalf("YAML round-trip mismatch:\nwant: %#v\ngot:  %#v\nrendered:\n%s", want, got, rendered)
			}
		})
	}

	refusals := []struct {
		name string
		role string
		yaml string
	}{
		{name: "analytics extra top-level key", role: "analytics", yaml: "version: 1\nevents:\n  order_paid:\n    from: [server]\n"},
		{name: "surveys extra top-level key", role: "surveys", yaml: "version: 2\nsurveys:\n  nps:\n    type: score\n"},
		{name: "analytics unknown event key", role: "analytics", yaml: "events:\n  order_paid:\n    description: hi\n"},
		{name: "analytics from not list", role: "analytics", yaml: "events:\n  order_paid:\n    from: server\n"},
		{name: "analytics non-mapping event", role: "analytics", yaml: "events:\n  order_paid: bad\n"},
		{name: "surveys unknown key", role: "surveys", yaml: "surveys:\n  nps:\n    bogus: 1\n"},
		{name: "surveys old single-question key", role: "surveys", yaml: "surveys:\n  nps:\n    type: text\n    question: \"Q\"\n"},
		{name: "surveys questions list", role: "surveys", yaml: "surveys:\n  nps:\n    locales: [en]\n    questions: [1]\n"},
		{name: "surveys non-mapping entry", role: "surveys", yaml: "surveys:\n  nps: [1, 2]\n"},
		{name: "surveys null show_after", role: "surveys", yaml: "surveys:\n  nps:\n    show_after:\n"},
		{name: "surveys empty missing required", role: "surveys", yaml: "surveys:\n  nps: {}\n"},
		{name: "surveys choice missing choices", role: "surveys", yaml: "surveys:\n  nps:\n    locales: [en]\n    questions:\n      q:\n        type: choice\n        question: {en: \"Q\"}\n"},
		{name: "analytics event missing from", role: "analytics", yaml: "events:\n  order_paid: {}\n"},
		{name: "streams duplicate retention_days", role: "streams", yaml: "streams:\n  orders:\n    retention_days: 9\n    retention_days: 10\n    fields:\n      order_id: {type: id}\n"},
		{name: "streams zero retention_days", role: "streams", yaml: "streams:\n  orders:\n    retention_days: 0\n    fields:\n      order_id: {type: id}\n"},
	}
	for _, tc := range refusals {
		t.Run("refuse/"+tc.name, func(t *testing.T) {
			if _, diags := Convert(tc.role, []byte(tc.yaml)); len(diags) == 0 {
				t.Fatalf("expected CHK0501 refusal for %s", tc.name)
			}
		})
	}
}

func TestUnitTextAndEditForAnalyticsAndSurveys(t *testing.T) {
	if got := RoleForPath("events"); got != "analytics" {
		t.Fatalf("RoleForPath(events) = %q, want analytics", got)
	}
	if got := RoleForPath("events.order_paid"); got != "analytics" {
		t.Fatalf("RoleForPath(events.order_paid) = %q, want analytics", got)
	}
	if got := RoleForPath("collection.events"); got != "analytics" {
		t.Fatalf("RoleForPath(collection.events) = %q, want analytics", got)
	}
	if got := RoleForPath("surveys"); got != "surveys" {
		t.Fatalf("RoleForPath(surveys) = %q, want surveys", got)
	}
	if got := RoleForPath("surveys.referral_score"); got != "surveys" {
		t.Fatalf("RoleForPath(surveys.referral_score) = %q, want surveys", got)
	}

	analyticsYAML := []byte("events:\n  order_paid:\n    from: [server]\n    fields:\n      order_id: {type: id}\n")
	units, diags := UnitText("analytics", analyticsYAML, []string{"events.order_paid", "events", "analytics"})
	if len(diags) != 0 {
		t.Fatalf("UnitText(analytics) diagnostics: %+v", diags)
	}
	for _, path := range []string{"events.order_paid", "events", "analytics"} {
		if strings.TrimSpace(units[path]) == "" {
			t.Fatalf("UnitText(analytics) missing unit for %q: %+v", path, units)
		}
	}

	// Insert a second analytics event using Edit.
	newEventYAML := []byte("events:\n  checkout_started:\n    from: [web]\n")
	newEventUnits, diags := UnitText("analytics", newEventYAML, []string{"events.checkout_started"})
	if len(diags) != 0 || newEventUnits["events.checkout_started"] == "" {
		t.Fatalf("UnitText(new event) failed: %+v %+v", newEventUnits, diags)
	}
	analyticsFile := Parse("chik/analytics.chik", units["analytics"]+"\n")
	editedAnalytics := Edit(analyticsFile, []Change{{
		Path: "events.checkout_started",
		Text: newEventUnits["events.checkout_started"],
	}})
	if len(editedAnalytics.Diagnostics) != 0 {
		t.Fatalf("Edit(analytics) diagnostics: %+v", editedAnalytics.Diagnostics)
	}
	if !strings.Contains(editedAnalytics.Source, "checkout_started") || !strings.Contains(editedAnalytics.Source, "order_paid") {
		t.Fatalf("edited analytics missing expected events:\n%s", editedAnalytics.Source)
	}

	// Insert collection section into events-only analytics, and collection.consent into collection.
	colUnits, diags := UnitText("analytics", []byte("collection:\n  events: true\n"), []string{"collection"})
	if len(diags) != 0 || colUnits["collection"] == "" {
		t.Fatalf("UnitText(collection) failed: %+v %+v", colUnits, diags)
	}
	withCollection := Edit(Parse("chik/analytics.chik", editedAnalytics.Source), []Change{{
		Path: "collection",
		Text: colUnits["collection"],
	}})
	if len(withCollection.Diagnostics) != 0 || !strings.Contains(withCollection.Source, "collection") {
		t.Fatalf("Edit(insert collection) failed: %+v\n%s", withCollection.Diagnostics, withCollection.Source)
	}
	consentUnits, diags := UnitText("analytics", []byte("collection:\n  events: true\n  consent: granted\n"), []string{"collection.consent"})
	if len(diags) != 0 || consentUnits["collection.consent"] == "" {
		t.Fatalf("UnitText(collection.consent) failed: %+v %+v", consentUnits, diags)
	}
	withConsent := Edit(Parse("chik/analytics.chik", withCollection.Source), []Change{{
		Path: "collection.consent",
		Text: consentUnits["collection.consent"],
	}})
	if len(withConsent.Diagnostics) != 0 || !strings.Contains(withConsent.Source, `consent: "granted"`) {
		t.Fatalf("Edit(insert collection.consent) failed: %+v\n%s", withConsent.Diagnostics, withConsent.Source)
	}

	surveysYAML := []byte("surveys:\n  referral_score:\n    show_after: order_paid\n    locales: [en]\n    questions:\n      q:\n        type: text\n        question: {en: \"Any thoughts?\"}\n")
	sUnits, diags := UnitText("surveys", surveysYAML, []string{"surveys.referral_score", "surveys"})
	if len(diags) != 0 {
		t.Fatalf("UnitText(surveys) diagnostics: %+v", diags)
	}
	if strings.TrimSpace(sUnits["surveys.referral_score"]) == "" || strings.TrimSpace(sUnits["surveys"]) == "" {
		t.Fatalf("UnitText(surveys) missing units: %+v", sUnits)
	}

	// Insert a second survey using Edit.
	newSurveyYAML := []byte("surveys:\n  csat:\n    locales: [en]\n    questions:\n      q:\n        type: text\n        question: {en: \"Any thoughts?\"}\n")
	newSurveyUnits, diags := UnitText("surveys", newSurveyYAML, []string{"surveys.csat"})
	if len(diags) != 0 || newSurveyUnits["surveys.csat"] == "" {
		t.Fatalf("UnitText(new survey) failed: %+v %+v", newSurveyUnits, diags)
	}
	surveysFile := Parse("chik/surveys.chik", sUnits["surveys"]+"\n")
	editedSurveys := Edit(surveysFile, []Change{{
		Path: "surveys.csat",
		Text: newSurveyUnits["surveys.csat"],
	}})
	if len(editedSurveys.Diagnostics) != 0 {
		t.Fatalf("Edit(surveys) diagnostics: %+v", editedSurveys.Diagnostics)
	}
	if !strings.Contains(editedSurveys.Source, "csat") || !strings.Contains(editedSurveys.Source, "referral_score") {
		t.Fatalf("edited surveys missing expected surveys:\n%s", editedSurveys.Source)
	}
}

func TestToYAMLMatchesCheckOnAnalyticsAndSurveysErrors(t *testing.T) {
	cases := []struct {
		name   string
		path   string
		source string
	}{
		{
			name:   "non-snake event name",
			path:   "chik/analytics.chik",
			source: "analytics {\n  events {\n    BadEvent { from: [\"server\"] }\n  }\n}\n",
		},
		{
			name:   "non-snake survey name",
			path:   "chik/surveys.chik",
			source: "surveys {\n  BadSurvey { type: \"text\" question: \"Q\" show_after: \"e\" }\n}\n",
		},
		{
			name:   "unknown type in analytics event fields",
			path:   "chik/analytics.chik",
			source: "analytics {\n  events {\n    order_paid {\n      from: [\"server\"]\n      fields: { item: MissingType }\n    }\n  }\n}\n",
		},
		{
			name:   "default value in analytics event field",
			path:   "chik/analytics.chik",
			source: "analytics {\n  events {\n    order_paid {\n      from: [\"server\"]\n      fields: { plan: string optional = \"pro\" }\n    }\n  }\n}\n",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			file := Parse(tc.path, tc.source)
			if len(file.Diagnostics) == 0 {
				t.Fatalf("expected Check diagnostics for %s", tc.name)
			}
			if _, err := ToYAML(file); err == nil {
				t.Fatalf("expected ToYAML to reject %s, got nil", tc.name)
			}
		})
	}
}

func TestConvertAnalyticsFieldLosslessAndYAML12Booleans(t *testing.T) {
	// YAML 1.2 uppercase booleans for nullable and optional must preserve ? and optional.
	validYAML := []byte("events:\n  order_paid:\n    from: [server]\n    fields:\n      note:\n        type: string\n        nullable: True\n        optional: TRUE\n")
	converted, diags := Convert("analytics", validYAML)
	if len(diags) != 0 {
		t.Fatalf("Convert(analytics YAML 1.2 bools) failed: %+v", diags)
	}
	if !strings.Contains(converted, "note: string? optional") {
		t.Fatalf("expected note: string? optional in converted output:\n%s", converted)
	}

	// Refusals: unknown field key, non-mapping field, default, non-bool nullable.
	badCases := []struct {
		name string
		yaml string
	}{
		{
			name: "unknown field key",
			yaml: "events:\n  order_paid:\n    from: [server]\n    fields:\n      plan:\n        type: string\n        description: \"ignored\"\n",
		},
		{
			name: "non-mapping field",
			yaml: "events:\n  order_paid:\n    from: [server]\n    fields:\n      plan: 123\n",
		},
		{
			name: "default on analytics field",
			yaml: "events:\n  order_paid:\n    from: [server]\n    fields:\n      plan:\n        type: string\n        optional: true\n        default: \"pro\"\n",
		},
		{
			name: "non-boolean nullable",
			yaml: "events:\n  order_paid:\n    from: [server]\n    fields:\n      plan:\n        type: string\n        nullable: \"yes\"\n",
		},
		{
			name: "missing type",
			yaml: "events:\n  order_paid:\n    from: [server]\n    fields:\n      note:\n        optional: true\n",
		},
		{
			name: "fields on scalar",
			yaml: "events:\n  order_paid:\n    from: [server]\n    fields:\n      plan:\n        type: string\n        fields:\n          dropped:\n            type: string\n",
		},
		{
			name: "items on scalar",
			yaml: "events:\n  order_paid:\n    from: [server]\n    fields:\n      plan:\n        type: string\n        items:\n          dropped:\n            type: string\n",
		},
		{
			name: "items on object",
			yaml: "events:\n  order_paid:\n    from: [server]\n    fields:\n      meta:\n        type: object\n        fields:\n          a:\n            type: string\n        items:\n          dropped:\n            type: string\n",
		},
		{
			name: "fields on list",
			yaml: "events:\n  order_paid:\n    from: [server]\n    fields:\n      entries:\n        type: list\n        items:\n          a:\n            type: string\n        fields:\n          dropped:\n            type: string\n",
		},
		{
			name: "list missing items",
			yaml: "events:\n  order_paid:\n    from: [server]\n    fields:\n      tags:\n        type: list\n",
		},
		{
			name: "list empty items",
			yaml: "events:\n  order_paid:\n    from: [server]\n    fields:\n      tags:\n        type: list\n        items: {}\n",
		},
		{
			name: "object missing fields",
			yaml: "events:\n  order_paid:\n    from: [server]\n    fields:\n      meta:\n        type: object\n",
		},
		{
			name: "object empty fields",
			yaml: "events:\n  order_paid:\n    from: [server]\n    fields:\n      meta:\n        type: object\n        fields: {}\n",
		},
		{
			name: "unsupported keyword type Page",
			yaml: "events:\n  order_paid:\n    from: [server]\n    fields:\n      page:\n        type: Page\n",
		},
		{
			name: "malformed type with modifiers",
			yaml: "events:\n  order_paid:\n    from: [server]\n    fields:\n      note:\n        type: \"string??\"\n",
		},
		{
			name: "non-snake field name",
			yaml: "events:\n  order_paid:\n    from: [server]\n    fields:\n      OrderId:\n        type: id\n",
		},
		{
			name: "nested non-snake field name",
			yaml: "events:\n  order_paid:\n    from: [server]\n    fields:\n      meta:\n        type: object\n        fields:\n          SubKey:\n            type: string\n",
		},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			if _, diags := Convert("analytics", []byte(tc.yaml)); len(diags) == 0 {
				t.Fatalf("expected Convert refusal for %s", tc.name)
			}
		})
	}

	// Valid json, nested object, and object-list fields must convert losslessly.
	richYAML := []byte("events:\n  order_paid:\n    from: [server]\n    fields:\n      payload:\n        type: json\n        optional: true\n      meta:\n        type: object\n        fields:\n          source:\n            type: string\n      items:\n        type: list\n        nullable: true\n        items:\n          sku:\n            type: string\n")
	richChik, richDiags := Convert("analytics", richYAML)
	if len(richDiags) != 0 {
		t.Fatalf("Convert(analytics rich fields) failed: %+v", richDiags)
	}
	if _, err := ToYAML(Parse("chik/analytics.chik", richChik)); err != nil {
		t.Fatalf("ToYAML(converted analytics rich fields) failed: %v\n%s", err, richChik)
	}

	// Missing required key should report exactly one diagnostic, not duplicated by double Check.
	_, missingDiags := Convert("analytics", []byte("events:\n  order_paid: {}\n"))
	if len(missingDiags) != 1 {
		t.Fatalf("expected exactly 1 diagnostic for missing from, got %d: %+v", len(missingDiags), missingDiags)
	}
}

func TestAnalyticsStrictTypedFieldContract(t *testing.T) {
	badCases := []struct {
		name     string
		source   string
		wantCode string
	}{
		{
			name: "double nullable",
			source: `analytics {
  events {
    signup {
      from: ["web"]
      fields: { note: string?? }
    }
  }
}
`,
			wantCode: CodeOutsideBeta,
		},
		{
			name: "scalar list",
			source: `analytics {
  events {
    signup {
      from: ["web"]
      fields: { tags: string[] }
    }
  }
}
`,
			wantCode: CodeOutsideBeta,
		},
		{
			name: "nullable scalar list",
			source: `analytics {
  events {
    signup {
      from: ["web"]
      fields: { tags: string[]? }
    }
  }
}
`,
			wantCode: CodeOutsideBeta,
		},
		{
			name: "nested list",
			source: `analytics {
  events {
    signup {
      from: ["web"]
      fields: { grid: { a: string }[][] }
    }
  }
}
`,
			wantCode: CodeOutsideBeta,
		},
		{
			name: "nullable list item",
			source: `analytics {
  events {
    signup {
      from: ["web"]
      fields: { items: { a: string }?[] }
    }
  }
}
`,
			wantCode: CodeOutsideBeta,
		},
		{
			name: "non-record list type alias",
			source: `types {
  Tags = string[]
}

analytics {
  events {
    signup {
      from: ["web"]
      fields: { tags: Tags }
    }
  }
}
`,
			wantCode: CodeOutsideBeta,
		},
		{
			name: "keyword type Page",
			source: `analytics {
  events {
    signup {
      from: ["web"]
      fields: { page: Page }
    }
  }
}
`,
			wantCode: CodeOutsideBeta,
		},
		{
			name: "keyword type map",
			source: `analytics {
  events {
    signup {
      from: ["web"]
      fields: { extra: map }
    }
  }
}
`,
			wantCode: CodeOutsideBeta,
		},
		{
			name: "keyword type union",
			source: `analytics {
  events {
    signup {
      from: ["web"]
      fields: { choice: union }
    }
  }
}
`,
			wantCode: CodeOutsideBeta,
		},
		{
			name: "nullable record alias hiding default",
			source: `types {
  Bad = { a: string optional = "x" }?
}

analytics {
  events {
    signup {
      from: ["web"]
      fields: { meta: Bad }
    }
  }
}
`,
			wantCode: CodeInvalidModifier,
		},
		{
			name: "empty nested record",
			source: `analytics {
  events {
    signup {
      from: ["web"]
      fields: { meta: {} }
    }
  }
}
`,
			wantCode: CodeEmptyRecord,
		},
		{
			name: "non-snake field name",
			source: `analytics {
  events {
    signup {
      from: ["web"]
      fields: { OrderId: id }
    }
  }
}
`,
			wantCode: CodeInvalidName,
		},
		{
			name: "nested non-snake field name",
			source: `analytics {
  events {
    signup {
      from: ["web"]
      fields: { meta: { SubKey: string } }
    }
  }
}
`,
			wantCode: CodeInvalidName,
		},
	}

	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			file := Parse("chik/analytics.chik", tc.source)
			if len(file.Diagnostics) == 0 {
				t.Fatalf("Parse accepted invalid analytics fields for %s", tc.name)
			}
			found := false
			for _, d := range file.Diagnostics {
				if d.Code == tc.wantCode {
					found = true
					break
				}
			}
			if !found {
				t.Fatalf("expected diagnostic %s for %s, got %+v", tc.wantCode, tc.name, file.Diagnostics)
			}
			if _, err := ToYAML(file); err == nil {
				t.Fatalf("ToYAML accepted invalid analytics fields for %s", tc.name)
			}
		})
	}

	valid := `types {
  LineItem = {
    sku: string,
    payload: json? optional,
  }
}

analytics {
  events {
    checkout_done {
      from: ["web", "server"]
      fields: {
        order_id: id,
        created_at: timestamp,
        raw: json? optional,
        meta: { source: string }?,
        items: LineItem[]? optional,
      }
    }
  }
}
`
	file := Parse("chik/analytics.chik", valid)
	if len(file.Diagnostics) != 0 {
		t.Fatalf("valid analytics fields rejected by Parse: %+v", file.Diagnostics)
	}
	yml, err := ToYAML(file)
	if err != nil {
		t.Fatalf("valid analytics fields rejected by ToYAML: %v", err)
	}
	if _, diags := Convert("analytics", []byte(yml)); len(diags) != 0 {
		t.Fatalf("valid analytics YAML round-trip rejected by Convert: %+v\n%s", diags, yml)
	}
}

func TestTypedFieldRecordCyclesAndSiblingReuse(t *testing.T) {
	cycleCases := []struct {
		name      string
		path      string
		source    string
		wantCount int
	}{
		{
			name: "analytics self cycle",
			path: "chik/analytics.chik",
			source: `types {
  Node = { next: Node? }
}

analytics {
  events {
    signup {
      from: ["web"]
      fields: { root: Node }
    }
  }
}
`,
			wantCount: 1,
		},
		{
			name: "analytics top-level fields self cycle",
			path: "chik/analytics.chik",
			source: `types {
  Node = { next: Node? }
}

analytics {
  events {
    signup {
      from: ["web"]
      fields: Node
    }
  }
}
`,
			wantCount: 1,
		},
		{
			name: "analytics list cycle",
			path: "chik/analytics.chik",
			source: `types {
  Node = { items: Node[] }
}

analytics {
  events {
    signup {
      from: ["web"]
      fields: { root: Node }
    }
  }
}
`,
			wantCount: 1,
		},
		{
			name: "analytics mutual cycle",
			path: "chik/analytics.chik",
			source: `types {
  A = { b: B }
  B = { a: A }
}

analytics {
  events {
    signup {
      from: ["web"]
      fields: { root: A }
    }
  }
}
`,
			wantCount: 2,
		},
		{
			name: "analytics inline-wrapped self cycle",
			path: "chik/analytics.chik",
			source: `types {
  Node = { wrap: { next: Node? } }
}

analytics {
  events {
    signup {
      from: ["web"]
      fields: { root: Node }
    }
  }
}
`,
			wantCount: 1,
		},
		{
			name: "stream self cycle",
			path: "chik/streams.chik",
			source: `types {
  Node = { next: Node? }
}

streams {
  orders {
    retention_days: 30
    fields: { root: Node }
  }
}
`,
			wantCount: 1,
		},
		{
			name: "stream list cycle",
			path: "chik/streams.chik",
			source: `types {
  Node = { items: Node[] }
}

streams {
  orders {
    retention_days: 30
    fields: { root: Node }
  }
}
`,
			wantCount: 1,
		},
		{
			name: "stream mutual cycle",
			path: "chik/streams.chik",
			source: `types {
  A = { b: B }
  B = { a: A }
}

streams {
  orders {
    retention_days: 30
    fields: { root: A }
  }
}
`,
			wantCount: 2,
		},
	}

	for _, tc := range cycleCases {
		t.Run(tc.name, func(t *testing.T) {
			file := Parse(tc.path, tc.source)
			if len(file.Diagnostics) != tc.wantCount {
				t.Fatalf("got %d diagnostics, want %d: %+v", len(file.Diagnostics), tc.wantCount, file.Diagnostics)
			}
			for _, d := range file.Diagnostics {
				if d.Code != CodeCyclicType {
					t.Fatalf("expected only %s diagnostics, got %+v", CodeCyclicType, file.Diagnostics)
				}
			}
			if _, err := ToYAML(file); err == nil {
				t.Fatalf("ToYAML accepted cyclic record for %s", tc.name)
			}
		})
	}

	// Sibling fields reusing the same non-cyclic record type must both validate cleanly.
	siblingValid := `types {
  Leaf = {
    code: string,
    extra: json? optional,
  }
}

analytics {
  events {
    compared {
      from: ["web"]
      fields: {
        left: Leaf,
        right: Leaf?,
        history: Leaf[],
      }
    }
  }
}
`
	siblingFile := Parse("chik/analytics.chik", siblingValid)
	if len(siblingFile.Diagnostics) != 0 {
		t.Fatalf("valid sibling record reuse rejected: %+v", siblingFile.Diagnostics)
	}
	if _, err := ToYAML(siblingFile); err != nil {
		t.Fatalf("ToYAML rejected valid sibling record reuse: %v", err)
	}

	// Non-cyclic nesting past maxStreamFieldDepth is bounded for analytics as well.
	deepNesting := `analytics {
  events {
    deep {
      from: ["web"]
      fields: {
        a: { b: { c: { d: { e: { f: { g: { h: { i: string } } } } } } } }
      }
    }
  }
}
`
	deepFile := Parse("chik/analytics.chik", deepNesting)
	if len(deepFile.Diagnostics) == 0 || deepFile.Diagnostics[0].Code != CodeOutsideBeta {
		t.Fatalf("expected %s for excessive analytics nesting depth, got %+v", CodeOutsideBeta, deepFile.Diagnostics)
	}
	if _, err := ToYAML(deepFile); err == nil {
		t.Fatalf("ToYAML accepted excessive analytics nesting depth")
	}

	// Non-mapping analytics field in Convert must point at the field key span.
	_, nonMapDiags := Convert("analytics", []byte("events:\n  order_paid:\n    from: [server]\n    fields:\n      plan: 123\n"))
	if len(nonMapDiags) == 0 || nonMapDiags[0].Range.Start.Line != 5 || nonMapDiags[0].Range.Start.Column != 7 {
		t.Fatalf("expected key span 5:7 for non-mapping analytics field, got %+v", nonMapDiags)
	}
}

func TestTypedFieldAliasResolutionAndDiagnosticCodes(t *testing.T) {
	// Valid scalar alias, alias-of-alias, nullable alias, nullable record alias,
	// list-of-record alias, and alias in list element for analytics.
	analyticsValid := `types {
  BasePlan = string
  Plan = BasePlan
  OptionalNote = string?
  Payload = json
  Meta = { source: BasePlan }?
  Row = { sku: Plan, note: OptionalNote }
  RowAlias = Row
  Rows = RowAlias[]
}

analytics {
  collection {
    events: true
    consent: "required"
  }
  events {
    order_paid {
      from: ["server"]
      fields: {
        plan: Plan,
        optional_plan: Plan?,
        note: OptionalNote,
        payload: Payload,
        meta: Meta,
        items: RowAlias[],
        more_items: Rows?,
      }
    }
  }
}
`
	aFile := Parse("chik/analytics.chik", analyticsValid)
	if len(aFile.Diagnostics) != 0 {
		t.Fatalf("valid analytics aliases rejected by Parse: %+v", aFile.Diagnostics)
	}
	aYAML, err := ToYAML(aFile)
	if err != nil {
		t.Fatalf("valid analytics aliases rejected by ToYAML: %v", err)
	}
	for _, want := range []string{
		"plan: {type: string}",
		"optional_plan: {type: string, nullable: true}",
		"note: {type: string, nullable: true}",
		"payload: {type: json}",
		"meta: {type: object, fields: {source: {type: string}}, nullable: true}",
		"items: {type: list, items: {sku: {type: string}, note: {type: string, nullable: true}}}",
		"more_items: {type: list, items: {sku: {type: string}, note: {type: string, nullable: true}}, nullable: true}",
	} {
		if !strings.Contains(string(aYAML), want) {
			t.Fatalf("expected %q in analytics YAML:\n%s", want, aYAML)
		}
	}

	// Valid scalar alias, alias-of-alias, nullable alias, nullable record alias,
	// and alias in list element for streams.
	streamsValid := `types {
  BaseCode = string
  Code = BaseCode
  OptionalTag = string?
  Meta = { source: BaseCode }?
  Row = { sku: Code, tag: OptionalTag }
  RowAlias = Row
  Rows = RowAlias[]
}

streams {
  orders {
    retention_days: 30
    fields: {
      code: Code,
      optional_code: Code?,
      tag: OptionalTag,
      meta: Meta,
      items: RowAlias[],
      more_items: Rows?,
    }
  }
}
`
	sFile := Parse("chik/streams.chik", streamsValid)
	if len(sFile.Diagnostics) != 0 {
		t.Fatalf("valid stream aliases rejected by Parse: %+v", sFile.Diagnostics)
	}
	sYAML, err := ToYAML(sFile)
	if err != nil {
		t.Fatalf("valid stream aliases rejected by ToYAML: %v", err)
	}
	for _, want := range []string{
		"code: {type: string}",
		"optional_code: {type: string, nullable: true}",
		"tag: {type: string, nullable: true}",
		"meta: {type: object, fields: {source: {type: string}}, nullable: true}",
		"items: {type: list, items: {sku: {type: string}, tag: {type: string, nullable: true}}}",
		"more_items: {type: list, items: {sku: {type: string}, tag: {type: string, nullable: true}}, nullable: true}",
	} {
		if !strings.Contains(string(sYAML), want) {
			t.Fatalf("expected %q in streams YAML:\n%s", want, sYAML)
		}
	}

	// Invalid alias combinations must be rejected by both Parse and ToYAML.
	invalidAliases := []struct {
		name   string
		path   string
		source string
	}{
		{
			name:   "analytics double nullable scalar alias",
			path:   "chik/analytics.chik",
			source: "types {\n  Opt = string?\n}\nanalytics {\n  events {\n    e {\n      from: [\"web\"]\n      fields: { note: Opt? }\n    }\n  }\n}\n",
		},
		{
			name:   "analytics double nullable record alias",
			path:   "chik/analytics.chik",
			source: "types {\n  Maybe = { a: string }?\n}\nanalytics {\n  events {\n    e {\n      from: [\"web\"]\n      fields: { meta: Maybe? }\n    }\n  }\n}\n",
		},
		{
			name:   "analytics scalar alias in list",
			path:   "chik/analytics.chik",
			source: "types {\n  Tag = string\n}\nanalytics {\n  events {\n    e {\n      from: [\"web\"]\n      fields: { tags: Tag[] }\n    }\n  }\n}\n",
		},
		{
			name:   "analytics nullable record alias in list",
			path:   "chik/analytics.chik",
			source: "types {\n  MaybeRow = { a: string }?\n}\nanalytics {\n  events {\n    e {\n      from: [\"web\"]\n      fields: { items: MaybeRow[] }\n    }\n  }\n}\n",
		},
		{
			name:   "analytics nested list through alias",
			path:   "chik/analytics.chik",
			source: "types {\n  Rows = { a: string }[]\n}\nanalytics {\n  events {\n    e {\n      from: [\"web\"]\n      fields: { grid: Rows[] }\n    }\n  }\n}\n",
		},
		{
			name:   "analytics keyword alias",
			path:   "chik/analytics.chik",
			source: "types {\n  P = Page\n}\nanalytics {\n  events {\n    e {\n      from: [\"web\"]\n      fields: { p: P }\n    }\n  }\n}\n",
		},
		{
			name:   "stream json scalar alias",
			path:   "chik/streams.chik",
			source: "types {\n  Payload = json\n}\nstreams {\n  orders {\n    retention_days: 30\n    fields: { payload: Payload }\n  }\n}\n",
		},
		{
			name:   "stream double nullable scalar alias",
			path:   "chik/streams.chik",
			source: "types {\n  Opt = string?\n}\nstreams {\n  orders {\n    retention_days: 30\n    fields: { note: Opt? }\n  }\n}\n",
		},
	}
	for _, tc := range invalidAliases {
		t.Run(tc.name, func(t *testing.T) {
			f := Parse(tc.path, tc.source)
			if len(f.Diagnostics) == 0 || f.Diagnostics[0].Code != CodeOutsideBeta {
				t.Fatalf("expected %s from Parse, got %+v", CodeOutsideBeta, f.Diagnostics)
			}
			if _, err := ToYAML(f); err == nil {
				t.Fatalf("expected ToYAML error for %s", tc.name)
			}
		})
	}

	// Unknown and cyclic types must keep CodeUnknownType / CodeCyclicType
	// on both Parse and ToYAML (never downgraded to CodeOutsideBeta, even
	// across multiple nullable layers, and never emitting duplicate CHK0301).
	codeCases := []struct {
		name      string
		path      string
		source    string
		wantCode  string
		wantCount int
	}{
		{
			name:      "analytics unknown field ref",
			path:      "chik/analytics.chik",
			source:    "analytics {\n  events {\n    e {\n      from: [\"web\"]\n      fields: { x: Nope }\n    }\n  }\n}\n",
			wantCode:  CodeUnknownType,
			wantCount: 1,
		},
		{
			name:      "analytics unknown list element",
			path:      "chik/analytics.chik",
			source:    "analytics {\n  events {\n    e {\n      from: [\"web\"]\n      fields: { items: Nope[] }\n    }\n  }\n}\n",
			wantCode:  CodeUnknownType,
			wantCount: 1,
		},
		{
			name:      "analytics unknown alias chain",
			path:      "chik/analytics.chik",
			source:    "types {\n  Alias = Nope\n}\nanalytics {\n  events {\n    e {\n      from: [\"web\"]\n      fields: { x: Alias }\n    }\n  }\n}\n",
			wantCode:  CodeUnknownType,
			wantCount: 1,
		},
		{
			name:      "analytics unknown behind double nullable alias",
			path:      "chik/analytics.chik",
			source:    "types {\n  A = Nope?\n}\nanalytics {\n  events {\n    e {\n      from: [\"web\"]\n      fields: { x: A? }\n    }\n  }\n}\n",
			wantCode:  CodeUnknownType,
			wantCount: 1,
		},
		{
			name:      "analytics direct cyclic alias",
			path:      "chik/analytics.chik",
			source:    "types {\n  A = B\n  B = A\n}\nanalytics {\n  events {\n    e {\n      from: [\"web\"]\n      fields: { x: A }\n    }\n  }\n}\n",
			wantCode:  CodeCyclicType,
			wantCount: 2,
		},
		{
			name:      "analytics cyclic nullable alias chain",
			path:      "chik/analytics.chik",
			source:    "types {\n  A = B?\n  B = A?\n}\nanalytics {\n  events {\n    e {\n      from: [\"web\"]\n      fields: { x: A }\n    }\n  }\n}\n",
			wantCode:  CodeCyclicType,
			wantCount: 2,
		},
		{
			name:      "analytics cyclic alias with field nullable",
			path:      "chik/analytics.chik",
			source:    "types {\n  A = B?\n  B = A\n}\nanalytics {\n  events {\n    e {\n      from: [\"web\"]\n      fields: { x: A? }\n    }\n  }\n}\n",
			wantCode:  CodeCyclicType,
			wantCount: 2,
		},
		{
			name:      "analytics cyclic alias in list",
			path:      "chik/analytics.chik",
			source:    "types {\n  A = B\n  B = A\n}\nanalytics {\n  events {\n    e {\n      from: [\"web\"]\n      fields: { items: A[] }\n    }\n  }\n}\n",
			wantCode:  CodeCyclicType,
			wantCount: 2,
		},
		{
			name:      "analytics direct list alias cycle",
			path:      "chik/analytics.chik",
			source:    "types {\n  A = A[]\n}\nanalytics {\n  events {\n    e {\n      from: [\"web\"]\n      fields: { items: A }\n    }\n  }\n}\n",
			wantCode:  CodeCyclicType,
			wantCount: 1,
		},
		{
			name:      "stream unknown field ref",
			path:      "chik/streams.chik",
			source:    "streams {\n  orders {\n    retention_days: 30\n    fields: { x: Nope }\n  }\n}\n",
			wantCode:  CodeUnknownType,
			wantCount: 1,
		},
		{
			name:      "stream unknown list element",
			path:      "chik/streams.chik",
			source:    "streams {\n  orders {\n    retention_days: 30\n    fields: { items: Nope[] }\n  }\n}\n",
			wantCode:  CodeUnknownType,
			wantCount: 1,
		},
		{
			name:      "stream unknown behind double nullable alias",
			path:      "chik/streams.chik",
			source:    "types {\n  A = Nope?\n}\nstreams {\n  orders {\n    retention_days: 30\n    fields: { x: A? }\n  }\n}\n",
			wantCode:  CodeUnknownType,
			wantCount: 1,
		},
		{
			name:      "stream direct cyclic alias",
			path:      "chik/streams.chik",
			source:    "types {\n  A = B\n  B = A\n}\nstreams {\n  orders {\n    retention_days: 30\n    fields: { x: A }\n  }\n}\n",
			wantCode:  CodeCyclicType,
			wantCount: 2,
		},
		{
			name:      "stream cyclic nullable alias chain",
			path:      "chik/streams.chik",
			source:    "types {\n  A = B?\n  B = A?\n}\nstreams {\n  orders {\n    retention_days: 30\n    fields: { x: A }\n  }\n}\n",
			wantCode:  CodeCyclicType,
			wantCount: 2,
		},
		{
			name:      "stream direct list alias cycle",
			path:      "chik/streams.chik",
			source:    "types {\n  A = A[]\n}\nstreams {\n  orders {\n    retention_days: 30\n    fields: { items: A }\n  }\n}\n",
			wantCode:  CodeCyclicType,
			wantCount: 1,
		},
	}
	for _, tc := range codeCases {
		t.Run(tc.name, func(t *testing.T) {
			f := Parse(tc.path, tc.source)
			if len(f.Diagnostics) != tc.wantCount {
				t.Fatalf("expected %d %s diagnostics from Parse, got %d: %+v", tc.wantCount, tc.wantCode, len(f.Diagnostics), f.Diagnostics)
			}
			for _, d := range f.Diagnostics {
				if d.Code != tc.wantCode {
					t.Fatalf("expected only %s from Parse, got %+v", tc.wantCode, f.Diagnostics)
				}
			}
			_, err := ToYAML(f)
			if err == nil {
				t.Fatalf("expected ToYAML error for %s", tc.name)
			}
			renderErr, ok := err.(*Error)
			if !ok || len(renderErr.Diagnostics) == 0 || renderErr.Diagnostics[0].Code != tc.wantCode {
				t.Fatalf("expected ToYAML diagnostic %s, got %#v", tc.wantCode, err)
			}
		})
	}
}
