package chiklang

import (
	"fmt"
	"slices"
	"strings"
)

// enumValues maps each fixed-choice declaration field key to its allowed
// unquoted values in canonical order. Both the checker and LSP completion read
// from this table so accepted values and offered completions stay in sync.
var enumValues = map[string][]string{
	// project.chik
	"project.server":   {"typescript", "rust", "python", "go", "kotlin", "dart", "swift"},
	"project.clients":  {"dart", "go", "kotlin", "python", "rust", "swift", "typescript"},
	"project.storage":  {"s3"},
	"project.kv":       {"results", "counters"},
	"project.vault":    {"chickinfry"},
	"project.realtime": {"chickinfry"},

	// schema.chik
	"databases.profile":         {"postgresql"},
	"databases.column.type":     {"id", "string", "integer", "date", "timestamp"},
	"databases.default.kind":    {"uuid", "now", "today", "string", "integer"},
	"databases.references.auth": {"user"},

	// clients.chik
	"clients.template": {"typescript", "react", "expo", "web-typescript"},
	"clients.api":      {"none", "full"},

	// auth.chik
	"auth.methods":                   {"email-password", "identity", "device", "github", "google"},
	"auth.account_linking":           {"automatic", "manual"},
	"auth.signup":                    {"open", "invite-only"},
	"auth.email.verification":        {"required", "off"},
	"auth.email.transport":           {"platform", "custom"},
	"auth.rate_limits.signup":        {"off"},
	"auth.rate_limits.signup.signal": {"email", "global"},

	// analytics.chik
	"analytics.collection.consent": {"required", "granted"},

	// surveys.chik
	"surveys.question.type": {"score", "choice", "text"},

	// jobs.chik
	"jobs.schedule.preset": {"every_minute", "hourly", "daily", "weekly", "monthly"},
}

// hiddenEnumValues holds values the compiler accepts even though they are
// omitted from the published value list. They pass validation without appearing
// in completions or in the allowed list shown by diagnostics.
var hiddenEnumValues = map[string][]string{
	"project.server":       {"csharp"},
	"project.capabilities": {"control-plane"},
}

// EnumValues returns a copy of the published allowed unquoted values for key.
func EnumValues(key string) ([]string, bool) {
	values, ok := enumValues[key]
	if !ok {
		return nil, false
	}
	return slices.Clone(values), true
}

// IsEnumValue reports whether value is an allowed unquoted value for key,
// including hidden compatibility values accepted by the compiler.
func IsEnumValue(key, value string) bool {
	if values, ok := enumValues[key]; ok && slices.Contains(values, value) {
		return true
	}
	if hidden, ok := hiddenEnumValues[key]; ok && slices.Contains(hidden, value) {
		return true
	}
	return false
}

// enumValue returns the text of a bare enum value (an identifier, optionally
// joined with adjacent hyphens such as email-password). A quoted string is
// rejected so callers can report the unquoted replacement.
func enumValue(node *Node) (string, bool) {
	if node == nil || node.Kind != NodeTypeRef || len(node.Tokens) == 0 {
		return "", false
	}
	if node.Tokens[0].Kind != Ident || node.Name == "" {
		return "", false
	}
	return node.Name, true
}

const (
	legacyControlPlaneValue = "platform/control-plane"
	controlPlaneValue       = "control-plane"
)

// isBareEnumSyntax reports whether s can be written unquoted as an enum value
// (an identifier, optionally joined with adjacent hyphens).
func isBareEnumSyntax(s string) bool {
	if s == "" || s[len(s)-len("-")] == '-' {
		return false
	}
	for i, r := range s {
		if i == 0 {
			if !isIdentStart(r) {
				return false
			}
		} else if !isIdentPart(r) && r != '-' {
			return false
		}
	}
	return true
}

// checkCapabilityValue validates a capabilities map value. The retired
// platform/control-plane name gets a direct migration diagnostic in both its
// quoted form and its unquoted form without adding '/' to the grammar or
// exposing control-plane for unrelated unknown values.
func checkCapabilityValue(path string, node *Node, tokens []Token) *Diagnostic {
	if quoted, ok := stringValue(node); ok && quoted == legacyControlPlaneValue {
		return &Diagnostic{
			Code: CodeInvalidModifier, Severity: "error", Path: path, Range: node.Range,
			Message: fmt.Sprintf("capabilities value %q has been renamed; write %s without quotes", legacyControlPlaneValue, controlPlaneValue),
			Help:    fmt.Sprintf("replace %q with %s", legacyControlPlaneValue, controlPlaneValue),
		}
	}
	if legacyRange, ok := legacyUnquotedCapabilityRange(node, tokens); ok {
		return &Diagnostic{
			Code: CodeInvalidModifier, Severity: "error", Path: path, Range: legacyRange,
			Message: fmt.Sprintf("capabilities value %q has been renamed; write %s without quotes", legacyControlPlaneValue, controlPlaneValue),
			Help:    fmt.Sprintf("replace %s with %s", legacyControlPlaneValue, controlPlaneValue),
		}
	}
	return checkEnumValue("project.capabilities", "capabilities", path, node)
}

func legacyUnquotedCapabilityRange(node *Node, tokens []Token) (Range, bool) {
	if node == nil || node.Kind != NodeTypeRef || len(node.Tokens) != 1 {
		return Range{}, false
	}
	first := node.Tokens[0]
	if first.Kind != Ident || first.Text != "platform" {
		return Range{}, false
	}
	want := []struct {
		kind Kind
		text string
	}{
		{Punct, "/"},
		{Ident, "control"},
		{Punct, "-"},
		{Ident, "plane"},
	}
	for i := 0; i < len(tokens); i++ {
		if tokens[i].Start != first.Start || tokens[i].End != first.End {
			continue
		}
		if i+len(want) >= len(tokens) {
			return Range{}, false
		}
		prev := first
		for j, w := range want {
			tok := tokens[i+1+j]
			if tok.Kind != w.kind || tok.Text != w.text || tok.Start != prev.End {
				return Range{}, false
			}
			prev = tok
		}
		return nodeRange(first, prev), true
	}
	return Range{}, false
}

// checkEnumValue validates a single fixed-choice declaration value and returns
// a diagnostic whose message shows the unquoted form when quotes are used.
func checkEnumValue(key, fieldName, path string, node *Node) *Diagnostic {
	values := enumValues[key]
	allowed := strings.Join(values, ", ")
	at := Range{}
	if node != nil {
		at = node.Range
	}
	if quoted, ok := stringValue(node); ok {
		var message, help string
		switch {
		case IsEnumValue(key, quoted):
			message = fmt.Sprintf("%s values are written without quotes; write %s instead of %q", fieldName, quoted, quoted)
			help = fmt.Sprintf("remove the double quotes around %s", quoted)
		case len(values) == 0:
			message = fmt.Sprintf("unknown %s %q", fieldName, quoted)
			help = "check the value"
		case isBareEnumSyntax(quoted):
			message = fmt.Sprintf("unknown %s %q; expected one of, without quotes: %s", fieldName, quoted, allowed)
			help = fmt.Sprintf("remove the double quotes and choose one of: %s", allowed)
		default:
			message = fmt.Sprintf("unknown %s %q; expected one of: %s", fieldName, quoted, allowed)
			help = fmt.Sprintf("choose one of: %s", allowed)
		}
		return &Diagnostic{Code: CodeInvalidModifier, Severity: "error", Path: path, Range: at, Message: message, Help: help}
	}
	if value, ok := enumValue(node); ok {
		if IsEnumValue(key, value) {
			return nil
		}
		if len(values) == 0 {
			return &Diagnostic{
				Code: CodeInvalidModifier, Severity: "error", Path: path, Range: at,
				Message: fmt.Sprintf("unknown %s %q", fieldName, value),
				Help:    "check the value",
			}
		}
		return &Diagnostic{
			Code: CodeInvalidModifier, Severity: "error", Path: path, Range: at,
			Message: fmt.Sprintf("unknown %s %q; expected one of: %s", fieldName, value, allowed),
			Help:    fmt.Sprintf("choose one of: %s", allowed),
		}
	}
	if len(values) == 0 {
		return &Diagnostic{
			Code: CodeInvalidModifier, Severity: "error", Path: path, Range: at,
			Message: fmt.Sprintf("%s must be written without quotes", fieldName),
			Help:    "write the value without quotes",
		}
	}
	return &Diagnostic{
		Code: CodeInvalidModifier, Severity: "error", Path: path, Range: at,
		Message: fmt.Sprintf("%s must be one of: %s", fieldName, allowed),
		Help:    fmt.Sprintf("choose one of: %s", allowed),
	}
}

// checkEnumList validates every element in a list of fixed-choice values.
func checkEnumList(key, fieldName, path string, list *Node) []Diagnostic {
	if list == nil || list.Kind != NodeTypeList {
		return nil
	}
	var diags []Diagnostic
	for _, item := range list.Children {
		if diag := checkEnumValue(key, fieldName, path, item); diag != nil {
			diags = append(diags, *diag)
		}
	}
	return diags
}
